// Package e2b is the E2B provider: the standard E2B REST control plane plus envd (Connect-RPC on
// port 49983) against whatever endpoint the service config names (e2b.dev or any self-hosted
// E2B-compatible deployment). Endpoint settings follow the official SDK variables
// (docs/cloud/CONTRACT.md "Configuration"). Clean-room: written from the public OpenAPI spec
// and docs, no SDK code.
package e2b

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// EnvdPort is envd's port inside every sandbox.
const EnvdPort = sandbox.EnvdPort

const templateCacheTTL = 5 * time.Minute

type templateProbe struct {
	os          string
	pty         *bool
	desktop     *bool
	ports       *bool
	desktopPort int
	diskMB      int
	fetchedAt   time.Time
}

// Config is one e2b service's endpoint config.
type Config struct {
	APIKey string
	// APIURL defaults to https://api.<Domain>.
	APIURL string
	// SandboxURL, when set, receives all envd and port traffic, routed by the E2b-Sandbox-Id /
	// E2b-Sandbox-Port headers. Unset: https://<port>-<id>.<Domain>.
	SandboxURL string
	// Domain defaults to e2b.app.
	Domain string
	// MemorySnapshots: auto | true | false (filesystem-only endpoint).
	MemorySnapshots string
	// Desktop: auto (detect from template alias metadata) | true | false.
	Desktop string
	// DesktopPort is the VNC WebSocket port inside sandboxes (default 6080).
	DesktopPort int
	// CAPEM / CAFile add a private CA.
	CAPEM  string
	CAFile string
	// Template is the base template ("ton618-agent").
	Template string
	// HTTPClient overrides the transport (tests).
	HTTPClient *http.Client
	// UserAgent sent on every call.
	UserAgent string
}

// Driver talks to one E2B-compatible endpoint.
type Driver struct {
	cfg         Config
	api         string
	sandbox     string // "" = host routing
	domain      string
	desktopMode string // auto | true | false
	client      *http.Client
	tlsConfig   *tls.Config

	mu   sync.Mutex
	caps sandbox.Capabilities
	// detectedFSOnly: a pause/resume showed the endpoint keeps no memory.
	detectedFSOnly bool
	// keepsPaused: /health says that no timer deletes a paused sandbox.
	keepsPaused bool
	// detected template metadata from GET /templates/aliases/{template}.
	detectedPTY         *bool
	detectedDesktop     *bool
	detectedPorts       *bool
	detectedDesktopPort int
	detectedOS          string
	detectedDiskMB      int
	// unsupported marks optional routes the endpoint answered 404/501 on.
	unsupported map[string]bool
	// templateCache caches per-template alias probes for non-default templates (e.g. per-size
	// Size.Template overrides or legacy sandboxes from an older default template).
	templateCache map[string]templateProbe
}

// New builds a driver. It fails only on unusable config (bad URL, unreadable CA).
func New(cfg Config) (*Driver, error) {
	d := &Driver{cfg: cfg, unsupported: map[string]bool{}, templateCache: map[string]templateProbe{}}
	d.domain = strings.TrimSpace(cfg.Domain)
	if d.domain == "" {
		d.domain = "e2b.app"
	}
	d.api = sandbox.E2BAddress(cfg.APIURL, cfg.Domain)
	if err := checkURL("E2B_API_URL", d.api); err != nil {
		return nil, err
	}
	d.sandbox = strings.TrimRight(strings.TrimSpace(cfg.SandboxURL), "/")
	if d.sandbox != "" {
		if err := checkURL("E2B_SANDBOX_URL", d.sandbox); err != nil {
			return nil, err
		}
	}
	client := cfg.HTTPClient
	if client == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		pem := []byte(strings.TrimSpace(cfg.CAPEM))
		if f := strings.TrimSpace(cfg.CAFile); f != "" {
			b, err := os.ReadFile(f)
			if err != nil {
				return nil, fmt.Errorf("read CA file: %w", err)
			}
			pem = append(append(pem, '\n'), b...)
		}
		if len(bytes.TrimSpace(pem)) > 0 {
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM(pem) {
				return nil, errors.New("CA bundle has no usable PEM certificates")
			}
			tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
			d.tlsConfig = tr.TLSClientConfig
		}
		client = &http.Client{Transport: tr}
	} else if tr, ok := client.Transport.(*http.Transport); ok && tr.TLSClientConfig != nil {
		d.tlsConfig = tr.TLSClientConfig
	}
	d.client = client
	if cfg.DesktopPort < 0 || cfg.DesktopPort > 65535 {
		return nil, fmt.Errorf("desktopPort %d must be between 1 and 65535", cfg.DesktopPort)
	}
	if cfg.DesktopPort == EnvdPort {
		return nil, fmt.Errorf("desktopPort cannot use reserved envd port %d", EnvdPort)
	}
	desktopMode := strings.ToLower(strings.TrimSpace(cfg.Desktop))
	if desktopMode == "" {
		desktopMode = "auto"
	}
	switch desktopMode {
	case "auto", "true", "false":
	default:
		return nil, fmt.Errorf("desktop mode %q: want auto, true or false", cfg.Desktop)
	}
	d.desktopMode = desktopMode
	desktopPort := cfg.DesktopPort
	if desktopPort <= 0 {
		desktopPort = sandbox.DefaultDesktopPort
	}
	d.caps = sandbox.Capabilities{
		Pause:          true,
		MemoryPause:    true,
		TimeoutAction:  true,
		Isolation:      sandbox.IsolationMicroVM,
		Snapshots:      true,
		MemorySnapshot: true,
		Metrics:        true,
		Logs:           true,
		PTY:            true,
		Desktop:        desktopMode == "true",
		Ports:          true,
		DesktopPort:    desktopPort,
		Template:       strings.TrimSpace(cfg.Template),
	}
	switch strings.ToLower(strings.TrimSpace(cfg.MemorySnapshots)) {
	case "false":
		d.caps.MemoryPause = false
		d.caps.MemorySnapshot = false
		d.caps.Isolation = sandbox.IsolationContainer
	}
	if !strings.HasSuffix(d.domain, "e2b.app") && !strings.HasSuffix(d.domain, "e2b.dev") {
		// A self-hosted endpoint: isolation depends on its backend; don't claim microVM.
		if d.caps.Isolation == sandbox.IsolationMicroVM {
			d.caps.Isolation = sandbox.IsolationContainer
		}
	}
	return d, nil
}

func checkURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s=%q is not an http(s) URL", name, raw)
	}
	return nil
}

// Provider implements sandbox.Driver.
func (d *Driver) Provider() sandbox.ProviderID { return sandbox.ProviderE2B }

// UsesTrafficAccessToken reports that E2B non-envd port routing requires TrafficAccessToken
// on private sandboxes (allowPublicTraffic: false).
func (d *Driver) UsesTrafficAccessToken() bool { return true }

func (d *Driver) defaultTemplate() string {
	return firstNonEmpty(strings.TrimSpace(d.cfg.Template), "base")
}

func (d *Driver) memorySnapshotsMode() string {
	switch strings.ToLower(strings.TrimSpace(d.cfg.MemorySnapshots)) {
	case "true":
		return "true"
	case "false":
		return "false"
	default:
		return "auto"
	}
}

func (d *Driver) configFingerprint() string {
	b, _ := json.Marshal([]any{
		d.api,
		d.sandbox,
		d.domain,
		strings.TrimSpace(d.cfg.Template),
		d.memorySnapshotsMode(),
		d.desktopMode,
		d.cfg.DesktopPort,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (d *Driver) capabilitiesForLocked(template string, probe templateProbe) sandbox.Capabilities {
	c := d.caps
	if template != "" {
		c.Template = template
	}
	if d.detectedFSOnly {
		c.MemoryPause, c.MemorySnapshot = false, false
	}
	c.KeepsPaused = d.keepsPaused
	c.CleanStart = d.keepsPaused // our own service says that: a start there runs only its base program (TH-2662, TON-362)
	if d.unsupported["pause"] {
		c.Pause, c.MemoryPause, c.TimeoutAction, c.KeepsPaused, c.CleanStart = false, false, false, false, false
	}
	if d.unsupported["snapshots"] {
		c.Snapshots, c.MemorySnapshot = false, false
	}
	if d.unsupported["metrics"] {
		c.Metrics = false
	}
	if d.unsupported["logs"] {
		c.Logs = false
	}
	if probe.os != "" {
		c.OS = probe.os
	}
	c.DiskMB = probe.diskMB
	if probe.pty != nil {
		c.PTY = *probe.pty
	}
	if probe.ports != nil {
		c.Ports = *probe.ports
	}
	if d.desktopMode == "auto" {
		if probe.desktop != nil {
			c.Desktop = *probe.desktop
		} else {
			c.Desktop = false
		}
	}
	if d.unsupported["desktop"] {
		c.Desktop = false
	}
	if d.cfg.DesktopPort == 0 && probe.desktopPort > 0 && probe.desktopPort <= 65535 && probe.desktopPort != EnvdPort {
		c.DesktopPort = probe.desktopPort
	}
	if !c.Desktop {
		c.DesktopPort = 0
	} else if c.DesktopPort <= 0 || c.DesktopPort > 65535 || c.DesktopPort == EnvdPort {
		c.DesktopPort = sandbox.DefaultDesktopPort
	}
	return c
}

// Capabilities implements sandbox.Driver.
func (d *Driver) Capabilities() sandbox.Capabilities {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.capabilitiesForLocked(strings.TrimSpace(d.cfg.Template), templateProbe{
		os:          d.detectedOS,
		pty:         d.detectedPTY,
		desktop:     d.detectedDesktop,
		ports:       d.detectedPorts,
		desktopPort: d.detectedDesktopPort,
		diskMB:      d.detectedDiskMB,
	})
}

// MarkCapabilityUnsupported implements sandbox.CapabilityDisabler.
func (d *Driver) MarkCapabilityUnsupported(capability string) {
	d.markUnsupported(capability)
}

func (d *Driver) markUnsupported(route string) {
	d.mu.Lock()
	d.unsupported[route] = true
	d.mu.Unlock()
}

func (d *Driver) markFSOnly() {
	if d.memorySnapshotsMode() == "true" {
		return
	}
	d.mu.Lock()
	d.detectedFSOnly = true
	d.mu.Unlock()
}

// ExportCapabilityHints implements sandbox.CapabilityHintStore. It records only runtime-detected
// hints together with this driver's config fingerprint so explicit config flags (such as
// memorySnapshots="false") are never mistaken for runtime detection across config changes.
func (d *Driver) ExportCapabilityHints() sandbox.CapabilityHints {
	d.mu.Lock()
	defer d.mu.Unlock()
	h := sandbox.CapabilityHints{
		ConfigFingerprint: d.configFingerprint(),
		Template:          strings.TrimSpace(d.cfg.Template),
		OS:                d.detectedOS,
		DesktopPort:       d.detectedDesktopPort,
		DetectedFSOnly:    d.detectedFSOnly && d.memorySnapshotsMode() == "auto",
	}
	if d.detectedDesktop != nil && !d.unsupported["desktop"] {
		h.Desktop = *d.detectedDesktop
	}
	if h.DesktopPort == EnvdPort {
		h.DesktopPort = 0
	}
	return h
}

// SeedCapabilities implements sandbox.CapabilityHintStore. It restores previously detected runtime
// hints (e.g. from persisted DB state after a server restart or API-key rotation) ONLY when the
// snapshot was recorded for this driver's exact endpoint, template, and capability modes.
func (d *Driver) SeedCapabilities(h sandbox.CapabilityHints) {
	if h.ConfigFingerprint == "" || h.ConfigFingerprint != d.configFingerprint() {
		return
	}
	if h.Template != "" && strings.TrimSpace(d.cfg.Template) != "" && h.Template != strings.TrimSpace(d.cfg.Template) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if h.OS != "" && d.detectedOS == "" {
		d.detectedOS = h.OS
	}
	if d.desktopMode == "auto" && d.detectedDesktop == nil {
		v := h.Desktop
		d.detectedDesktop = &v
	}
	if d.cfg.DesktopPort == 0 && d.detectedDesktopPort == 0 && h.DesktopPort > 0 && h.DesktopPort <= 65535 && h.DesktopPort != EnvdPort {
		d.detectedDesktopPort = h.DesktopPort
	}
	if h.DetectedFSOnly && d.memorySnapshotsMode() == "auto" {
		d.detectedFSOnly = true
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

var (
	_ sandbox.Driver                       = (*Driver)(nil)
	_ sandbox.Snapshotter                  = (*Driver)(nil)
	_ sandbox.MetricsReader                = (*Driver)(nil)
	_ sandbox.LogReader                    = (*Driver)(nil)
	_ sandbox.PTYRunner                    = (*Driver)(nil)
	_ sandbox.PortRouter                   = (*Driver)(nil)
	_ sandbox.TemplateCapabilitiesProvider = (*Driver)(nil)
	_ sandbox.CapabilityHintStore          = (*Driver)(nil)
	_ sandbox.CapabilityDisabler           = (*Driver)(nil)
)
