// Package e2b is the E2B provider: the standard E2B REST control plane plus envd (Connect-RPC on
// port 49983) against whatever endpoint the service config names (e2b.dev or any self-hosted
// E2B-compatible deployment). Endpoint settings follow the official SDK variables
// (docs/cloud/CONTRACT.md "Configuration"). Clean-room: written from the public OpenAPI spec
// and docs, no SDK code.
package e2b

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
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
	// detected template metadata from GET /templates/aliases/{template}.
	detectedPTY         *bool
	detectedDesktop     *bool
	detectedPorts       *bool
	detectedDesktopPort int
	detectedOS          string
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
	d.api = strings.TrimRight(strings.TrimSpace(cfg.APIURL), "/")
	if d.api == "" {
		d.api = "https://api." + d.domain
	}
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
		Pause:           true,
		MemoryPause:     true,
		TimeoutAction:   true,
		PausedRetention: true,
		Isolation:       sandbox.IsolationMicroVM,
		Snapshots:       true,
		MemorySnapshot:  true,
		Metrics:         true,
		Logs:            true,
		PTY:             true,
		Desktop:         desktopMode == "true",
		Ports:           true,
		DesktopPort:     desktopPort,
		Template:        strings.TrimSpace(cfg.Template),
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
	if d.unsupported["pause"] {
		c.Pause, c.MemoryPause, c.TimeoutAction = false, false, false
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

// ---------------------------------------------------------------------------
// HTTP plumbing
// ---------------------------------------------------------------------------

// providerRequestIDHeaders are response headers that may carry the provider's own id.
var providerRequestIDHeaders = []string{"X-Request-Id", "X-Trace-Id", "Traceparent", "X-Amzn-Trace-Id", "Cf-Ray"}

func providerRequestID(h http.Header, sent string) string {
	for _, k := range providerRequestIDHeaders {
		if v := strings.TrimSpace(h.Get(k)); v != "" && v != sent {
			return v
		}
	}
	return ""
}

type apiError struct {
	Code    any    `json:"code"`
	Message string `json:"message"`
}

func (d *Driver) do(ctx context.Context, meta sandbox.CallMeta, op, method, path string, query url.Values, body any, idem string, out any) (sandbox.CallResult, int, error) {
	u := d.api + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return sandbox.CallResult{}, 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return sandbox.CallResult{}, 0, err
	}
	req.Header.Set("X-API-KEY", d.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if meta.RequestID != "" {
		req.Header.Set("X-Request-Id", meta.RequestID)
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	if d.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", d.cfg.UserAgent)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		kind := sandbox.ErrRetryable
		return sandbox.CallResult{}, 0, &sandbox.ProviderError{Op: op, Message: transportMessage(err), Kind: kind}
	}
	defer resp.Body.Close()
	res := sandbox.CallResult{ProviderRequestID: providerRequestID(resp.Header, meta.RequestID)}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out != nil && len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return res, resp.StatusCode, &sandbox.ProviderError{Op: op, Status: resp.StatusCode, Message: "unreadable response: " + err.Error(), ProviderRequestID: res.ProviderRequestID}
			}
		}
		return res, resp.StatusCode, nil
	}
	var ae apiError
	_ = json.Unmarshal(raw, &ae)
	msg := strings.TrimSpace(ae.Message)
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
		if len(msg) > 200 {
			msg = msg[:200]
		}
	}
	pe := &sandbox.ProviderError{Op: op, Status: resp.StatusCode, Message: msg, ProviderRequestID: res.ProviderRequestID}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		pe.Kind = sandbox.ErrAuth
	case resp.StatusCode == http.StatusNotFound:
		pe.Kind = sandbox.ErrNotFound
	case resp.StatusCode == http.StatusNotImplemented || resp.StatusCode == http.StatusMethodNotAllowed:
		pe.Kind = sandbox.ErrUnsupported
	case resp.StatusCode == http.StatusConflict:
		pe.Kind = sandbox.ErrConflict
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		pe.Kind = sandbox.ErrRetryable
	}
	if sr := resp.Header.Get("Should-Retry"); sr == "true" {
		pe.Kind = sandbox.ErrRetryable
	}
	return res, resp.StatusCode, pe
}

func transportMessage(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timed out"
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && strings.Contains(msg, "dial") {
		return "connect: " + msg[i+2:]
	}
	return msg
}

// ---------------------------------------------------------------------------
// Wire shapes (subset of spec/openapi.yml)
// ---------------------------------------------------------------------------

type wireSandbox struct {
	TemplateID         string `json:"templateID"`
	SandboxID          string `json:"sandboxID"`
	Alias              string `json:"alias,omitempty"`
	EnvdVersion        string `json:"envdVersion"`
	EnvdAccessToken    string `json:"envdAccessToken,omitempty"`
	TrafficAccessToken string `json:"trafficAccessToken,omitempty"`
	Domain             string `json:"domain,omitempty"`
	CPUCount           int    `json:"cpuCount,omitempty"`
	MemoryMB           int    `json:"memoryMB,omitempty"`
}

type wireDetail struct {
	TemplateID         string            `json:"templateID"`
	Alias              string            `json:"alias,omitempty"`
	SandboxID          string            `json:"sandboxID"`
	StartedAt          time.Time         `json:"startedAt"`
	EndAt              time.Time         `json:"endAt"`
	EnvdVersion        string            `json:"envdVersion"`
	EnvdAccessToken    string            `json:"envdAccessToken,omitempty"`
	TrafficAccessToken string            `json:"trafficAccessToken,omitempty"`
	Domain             string            `json:"domain,omitempty"`
	CPUCount           int               `json:"cpuCount"`
	MemoryMB           int               `json:"memoryMB"`
	DiskSizeMB         int               `json:"diskSizeMB"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	State              string            `json:"state"`
	PauseMode          string            `json:"pauseMode,omitempty"`
}

func (w wireDetail) info() sandbox.Info {
	st := sandbox.ProviderRunning
	switch w.State {
	case "paused":
		st = sandbox.ProviderPaused
	case "pausing":
		st = sandbox.ProviderPausing
	}
	tpl := w.TemplateID
	if w.Alias != "" {
		tpl = w.Alias
	}
	return sandbox.Info{
		Ref: w.SandboxID, State: st, StartedAt: w.StartedAt, EndAt: w.EndAt, VCPU: w.CPUCount, MemoryMB: w.MemoryMB,
		DiskMB: w.DiskSizeMB, Template: tpl, AgentVersion: w.EnvdVersion, PauseMode: w.PauseMode, Metadata: w.Metadata,
	}
}

func secondsCeil(d time.Duration) int {
	if d <= 0 {
		return 1
	}
	s := int((d + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}

// ---------------------------------------------------------------------------
// Verbs
// ---------------------------------------------------------------------------

// Check implements sandbox.Driver: health (no auth), auth + list.
func (d *Driver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	var res sandbox.CheckResult
	t0 := time.Now()
	step := func(name string, fn func() error) bool {
		s := time.Now()
		err := fn()
		cs := sandbox.CheckStep{Name: name, OK: err == nil, MS: time.Since(s).Milliseconds()}
		if err != nil {
			cs.Error = err.Error()
			if res.Error == "" {
				res.Error = name + ": " + err.Error()
			}
		}
		res.Steps = append(res.Steps, cs)
		return err == nil
	}
	ok := step("health", func() error {
		_, _, err := d.do(ctx, meta, "GET /health", http.MethodGet, "/health", nil, nil, "", nil)
		var pe *sandbox.ProviderError
		if errors.As(err, &pe) && pe.Status == http.StatusNotFound {
			return nil // some compatible servers have no /health; the list call below decides
		}
		return err
	})
	if ok {
		ok = step("auth", func() error {
			q := url.Values{"limit": {"1"}}
			_, _, err := d.do(ctx, meta, "GET /v2/sandboxes", http.MethodGet, "/v2/sandboxes", q, nil, "", nil)
			return err
		})
	}
	if ok {
		d.mu.Lock()
		d.templateCache = map[string]templateProbe{}
		d.mu.Unlock()
		if tpl := d.defaultTemplate(); tpl != "" {
			d.probeTemplate(ctx, meta, tpl, &res)
		}
	}
	res.OK = ok
	res.LatencyMS = time.Since(t0).Milliseconds()
	caps := d.Capabilities()
	res.Caps = &caps
	return res
}

type wireTemplateAlias struct {
	TemplateID   string `json:"templateID"`
	OS           string `json:"os,omitempty"`
	Capabilities *struct {
		PTY         *bool `json:"pty,omitempty"`
		Desktop     *bool `json:"desktop,omitempty"`
		Ports       *bool `json:"ports,omitempty"`
		DesktopPort int   `json:"desktopPort,omitempty"`
	} `json:"capabilities,omitempty"`
}

func (d *Driver) fetchTemplateAlias(ctx context.Context, meta sandbox.CallMeta, tpl string) (templateProbe, bool, error) {
	var out wireTemplateAlias
	_, _, err := d.do(ctx, meta, "GET /templates/aliases", http.MethodGet, "/templates/aliases/"+url.PathEscape(tpl), nil, nil, "", &out)
	if err != nil {
		if errors.Is(err, sandbox.ErrNotFound) || errors.Is(err, sandbox.ErrUnsupported) {
			return templateProbe{}, true, nil
		}
		return templateProbe{}, false, err
	}
	probe := templateProbe{
		os: strings.TrimSpace(out.OS),
	}
	if out.Capabilities != nil {
		probe.pty = out.Capabilities.PTY
		probe.desktop = out.Capabilities.Desktop
		probe.ports = out.Capabilities.Ports
		if out.Capabilities.DesktopPort > 0 && out.Capabilities.DesktopPort <= 65535 && out.Capabilities.DesktopPort != EnvdPort {
			probe.desktopPort = out.Capabilities.DesktopPort
		}
	}
	return probe, false, nil
}

// probeTemplate asks GET /templates/aliases/{tpl} for optional template metadata and capabilities
// (pty, desktop, ports, desktopPort, os). Endpoints without alias metadata are ignored cleanly so
// standard E2B services stay healthy without extra configuration.
func (d *Driver) probeTemplate(ctx context.Context, meta sandbox.CallMeta, tpl string, res *sandbox.CheckResult) {
	s := time.Now()
	probe, notFound, err := d.fetchTemplateAlias(ctx, meta, tpl)
	if err != nil {
		return
	}
	d.mu.Lock()
	if notFound {
		d.detectedOS = ""
		d.detectedPTY = nil
		d.detectedDesktop = nil
		d.detectedPorts = nil
		d.detectedDesktopPort = 0
		d.mu.Unlock()
		return
	}
	d.detectedOS = probe.os
	d.detectedPTY = probe.pty
	d.detectedDesktop = probe.desktop
	d.detectedPorts = probe.ports
	d.detectedDesktopPort = probe.desktopPort
	if probe.desktop != nil && *probe.desktop {
		// A fresh trusted template probe reporting Desktop: true recovers any transient
		// or stale unsupported["desktop"] mark.
		delete(d.unsupported, "desktop")
	}
	d.mu.Unlock()
	res.Steps = append(res.Steps, sandbox.CheckStep{Name: "template", OK: true, MS: time.Since(s).Milliseconds()})
}

// TemplateCapabilities implements sandbox.TemplateCapabilitiesProvider. It resolves capabilities
// for the sandbox's actual template (probing and caching GET /templates/aliases/{template} when
// template differs from the service's default template) so per-size desktop overrides work under
// a headless default and legacy headless sandboxes are rejected under a new desktop default.
func (d *Driver) TemplateCapabilities(ctx context.Context, meta sandbox.CallMeta, template string) (sandbox.Capabilities, bool) {
	tpl := strings.TrimSpace(template)
	defaultTpl := strings.TrimSpace(d.cfg.Template)
	if tpl == "" || tpl == defaultTpl || (defaultTpl == "" && tpl == "base") {
		return d.Capabilities(), true
	}
	key := strings.ToLower(tpl)
	d.mu.Lock()
	if cached, ok := d.templateCache[key]; ok && time.Since(cached.fetchedAt) < templateCacheTTL {
		caps := d.capabilitiesForLocked(tpl, cached)
		d.mu.Unlock()
		return caps, true
	}
	d.mu.Unlock()

	probe, notFound, err := d.fetchTemplateAlias(ctx, meta, tpl)
	if err != nil {
		return sandbox.Capabilities{}, false
	}
	probe.fetchedAt = time.Now()
	d.mu.Lock()
	if !notFound && probe.desktop != nil && *probe.desktop {
		delete(d.unsupported, "desktop")
	}
	if d.templateCache == nil {
		d.templateCache = map[string]templateProbe{}
	}
	d.templateCache[key] = probe
	caps := d.capabilitiesForLocked(tpl, probe)
	d.mu.Unlock()
	return caps, true
}

type newSandboxReq struct {
	TemplateID             string            `json:"templateID"`
	Timeout                int               `json:"timeout"`
	CPUCount               int               `json:"cpuCount,omitempty"`
	MemoryMB               int               `json:"memoryMB,omitempty"`
	AutoPause              bool              `json:"autoPause"`
	AutoPauseMemory        *bool             `json:"autoPauseMemory,omitempty"`
	AutoResume             *autoResume       `json:"autoResume,omitempty"`
	PausedRetentionSeconds int64             `json:"pausedRetentionSeconds,omitempty"`
	Metadata               map[string]string `json:"metadata,omitempty"`
	EnvVars                map[string]string `json:"envVars,omitempty"`
	Network                *network          `json:"network,omitempty"`
}

type autoResume struct {
	Enabled bool `json:"enabled"`
}

type network struct {
	AllowPublicTraffic *bool `json:"allowPublicTraffic,omitempty"`
}

// Create implements sandbox.Driver.
func (d *Driver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	tpl := spec.FromSnapshot
	if tpl == "" {
		tpl = spec.Template
	}
	if tpl == "" {
		tpl = d.cfg.Template
	}
	caps := d.Capabilities()
	md := make(map[string]string, len(spec.Metadata)+1)
	for k, v := range spec.Metadata {
		md[k] = v
	}
	hostname := strings.ToLower(strings.TrimSpace(spec.Hostname))
	if !sandbox.ValidHostname(hostname) {
		hostname = sandbox.DefaultSandboxHostname
	}
	md["ton618.hostname"] = hostname
	body := newSandboxReq{
		TemplateID: tpl,
		Timeout:    secondsCeil(spec.Timeout),
		Metadata:   md,
		EnvVars:    spec.Env,
	}
	if spec.Size.Template == "" && spec.FromSnapshot == "" {
		// Only resizable templates take sizes; a fixed-size template rejects a mismatch, so send
		// them only when the ladder names no per-size template.
		body.CPUCount = spec.Size.VCPU
		body.MemoryMB = spec.Size.MemoryMB
	}
	if spec.OnTimeout == sandbox.OnTimeoutPause && caps.Pause {
		body.AutoPause = true
		mem := caps.MemoryPause
		body.AutoPauseMemory = &mem
		body.AutoResume = &autoResume{Enabled: false}
		if spec.PausedRetention > 0 {
			body.PausedRetentionSeconds = int64(spec.PausedRetention / time.Second)
			if body.PausedRetentionSeconds < 3600 {
				body.PausedRetentionSeconds = 3600 // E2B minimum; ton618 enforces shorter itself
			}
		}
	}
	f := false
	body.Network = &network{AllowPublicTraffic: &f}
	var out wireSandbox
	res, _, err := d.do(ctx, meta, "create sandbox", http.MethodPost, "/v2/sandboxes", nil, body, spec.Key, &out)
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	if out.SandboxID == "" {
		return sandbox.Conn{}, sandbox.Info{}, res, &sandbox.ProviderError{Op: "create sandbox", Message: "response has no sandboxID", ProviderRequestID: res.ProviderRequestID}
	}
	conn := sandbox.Conn{Ref: out.SandboxID, Domain: firstNonEmpty(out.Domain, ""), AccessToken: out.EnvdAccessToken, TrafficAccessToken: out.TrafficAccessToken}
	conn = d.fillMissingTokens(ctx, meta, conn)
	info := sandbox.Info{Ref: out.SandboxID, State: sandbox.ProviderRunning, VCPU: out.CPUCount, MemoryMB: out.MemoryMB, Template: tpl, AgentVersion: out.EnvdVersion, StartedAt: time.Now()}
	if info.VCPU == 0 {
		info.VCPU = spec.Size.VCPU
	}
	if info.MemoryMB == 0 {
		info.MemoryMB = spec.Size.MemoryMB
	}
	info.DiskMB = spec.Size.DiskMB
	return conn, info, res, nil
}

func (d *Driver) fillMissingTokens(ctx context.Context, meta sandbox.CallMeta, conn sandbox.Conn) sandbox.Conn {
	if conn.Ref == "" || (conn.AccessToken != "" && conn.TrafficAccessToken != "") {
		return conn
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return conn
			case <-time.After(100 * time.Millisecond):
			}
		}
		det, err := d.detail(ctx, meta, conn.Ref)
		if err == nil {
			if conn.AccessToken == "" {
				conn.AccessToken = det.EnvdAccessToken
			}
			if conn.TrafficAccessToken == "" {
				conn.TrafficAccessToken = det.TrafficAccessToken
			}
			if conn.Domain == "" {
				conn.Domain = det.Domain
			}
			return conn
		}
		if !errors.Is(err, sandbox.ErrRetryable) {
			return conn
		}
	}
	return conn
}

// Connect implements sandbox.Driver (resumes a paused sandbox; only extends the TTL).
func (d *Driver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	var out wireSandbox
	res, _, err := d.do(ctx, meta, "connect sandbox", http.MethodPost, "/v2/sandboxes/"+url.PathEscape(ref)+"/connect", nil,
		map[string]any{"timeout": secondsCeil(timeout)}, "", &out)
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	conn := sandbox.Conn{Ref: firstNonEmpty(out.SandboxID, ref), Domain: out.Domain, AccessToken: out.EnvdAccessToken, TrafficAccessToken: out.TrafficAccessToken}
	info := sandbox.Info{Ref: conn.Ref, State: sandbox.ProviderRunning, VCPU: out.CPUCount, MemoryMB: out.MemoryMB, AgentVersion: out.EnvdVersion}
	// Older endpoints omit tokens on connect; read what we can from the detail (retrying once on retryable errors).
	conn = d.fillMissingTokens(ctx, meta, conn)
	return conn, info, res, nil
}

// SetTimeout implements sandbox.Driver.
func (d *Driver) SetTimeout(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.CallResult, error) {
	res, _, err := d.do(ctx, meta, "set timeout", http.MethodPost, "/sandboxes/"+url.PathEscape(ref)+"/timeout", nil,
		map[string]any{"timeout": secondsCeil(timeout)}, "", nil)
	return res, err
}

// Pause implements sandbox.Driver.
func (d *Driver) Pause(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.PauseResult, sandbox.CallResult, error) {
	caps := d.Capabilities()
	if !caps.Pause {
		return sandbox.PauseResult{}, sandbox.CallResult{}, &sandbox.ProviderError{Op: "pause sandbox", Message: "endpoint has no pause", Kind: sandbox.ErrUnsupported}
	}
	res, _, err := d.do(ctx, meta, "pause sandbox", http.MethodPost, "/sandboxes/"+url.PathEscape(ref)+"/pause", nil,
		map[string]any{"memory": caps.MemoryPause}, "", nil)
	if err != nil {
		var pe *sandbox.ProviderError
		if errors.As(err, &pe) && (pe.Status == http.StatusNotImplemented || pe.Status == http.StatusMethodNotAllowed) {
			d.markUnsupported("pause")
		}
		return sandbox.PauseResult{}, res, err
	}
	mode := "full"
	if !caps.MemoryPause {
		mode = "filesystem"
	}
	// Prefer what the endpoint reports.
	if det, err := d.detail(ctx, meta, ref); err == nil && det.PauseMode != "" {
		mode = det.PauseMode
		if mode == "filesystem" {
			d.markFSOnly()
		}
	}
	return sandbox.PauseResult{Mode: mode}, res, nil
}

// Kill implements sandbox.Driver (404 = already gone).
func (d *Driver) Kill(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.CallResult, error) {
	res, _, err := d.do(ctx, meta, "kill sandbox", http.MethodDelete, "/sandboxes/"+url.PathEscape(ref), nil, nil, "", nil)
	if errors.Is(err, sandbox.ErrNotFound) {
		return res, nil
	}
	return res, err
}

func (d *Driver) detail(ctx context.Context, meta sandbox.CallMeta, ref string) (wireDetail, error) {
	var out wireDetail
	_, _, err := d.do(ctx, meta, "get sandbox", http.MethodGet, "/sandboxes/"+url.PathEscape(ref), nil, nil, "", &out)
	return out, err
}

// Info implements sandbox.Driver. A sandbox the provider no longer knows is State Gone.
func (d *Driver) Info(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Info, error) {
	det, err := d.detail(ctx, meta, ref)
	if errors.Is(err, sandbox.ErrNotFound) {
		return sandbox.Info{Ref: ref, State: sandbox.ProviderGone}, nil
	}
	if err != nil {
		return sandbox.Info{}, err
	}
	if det.PauseMode == "filesystem" {
		d.markFSOnly()
	}
	return det.info(), nil
}

// List implements sandbox.Driver (running and paused sandboxes with ton618.scope = scope).
func (d *Driver) List(ctx context.Context, meta sandbox.CallMeta, scope string) ([]sandbox.Info, error) {
	var all []sandbox.Info
	next := ""
	for page := 0; page < 50; page++ {
		q := url.Values{"metadata": {"ton618.scope=" + scope}, "state": {"running,paused"}, "limit": {"100"}}
		if next != "" {
			q.Set("nextToken", next)
		}
		var out []wireDetail
		u := d.api + "/v2/sandboxes?" + q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-API-KEY", d.cfg.APIKey)
		if meta.RequestID != "" {
			req.Header.Set("X-Request-Id", meta.RequestID)
		}
		resp, err := d.client.Do(req)
		if err != nil {
			return nil, &sandbox.ProviderError{Op: "list sandboxes", Message: transportMessage(err), Kind: sandbox.ErrRetryable}
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, &sandbox.ProviderError{Op: "list sandboxes", Status: resp.StatusCode, Message: strings.TrimSpace(string(raw)), Kind: kindFor(resp.StatusCode)}
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, &sandbox.ProviderError{Op: "list sandboxes", Message: "unreadable response"}
		}
		for _, w := range out {
			if w.Metadata != nil && w.Metadata["ton618.scope"] != "" && w.Metadata["ton618.scope"] != scope {
				continue // a server that ignores the metadata filter
			}
			all = append(all, w.info())
		}
		next = resp.Header.Get("X-Next-Token")
		if next == "" {
			break
		}
	}
	return all, nil
}

func kindFor(status int) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return sandbox.ErrAuth
	case status == http.StatusNotFound:
		return sandbox.ErrNotFound
	case status == http.StatusTooManyRequests || status >= 500:
		return sandbox.ErrRetryable
	}
	return nil
}

// CreateSnapshot implements sandbox.Snapshotter (POST /sandboxes/{id}/snapshots).
func (d *Driver) CreateSnapshot(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.SnapshotSpec) (sandbox.SnapshotRef, sandbox.CallResult, error) {
	var out struct {
		SnapshotID string   `json:"snapshotID"`
		Names      []string `json:"names"`
	}
	body := map[string]any{"memory": spec.Memory && d.Capabilities().MemorySnapshot}
	if spec.Name != "" {
		body["name"] = spec.Name
	}
	res, _, err := d.do(ctx, meta, "create snapshot", http.MethodPost, "/sandboxes/"+url.PathEscape(c.Ref)+"/snapshots", nil, body, "", &out)
	if err != nil {
		var pe *sandbox.ProviderError
		if errors.As(err, &pe) && (pe.Status == http.StatusNotImplemented || pe.Status == http.StatusMethodNotAllowed) {
			d.markUnsupported("snapshots")
		}
		return sandbox.SnapshotRef{}, res, err
	}
	ref := out.SnapshotID
	if ref == "" && len(out.Names) > 0 {
		ref = out.Names[0]
	}
	if ref == "" {
		return sandbox.SnapshotRef{}, res, &sandbox.ProviderError{Op: "create snapshot", Message: "response has no snapshotID"}
	}
	return sandbox.SnapshotRef{Ref: ref, CreatedAt: time.Now()}, res, nil
}

// DeleteSnapshot is the standalone, single-ref operation. Prefer removing only the named tag
// when the caller has no inventory of sibling tags.
func (d *Driver) DeleteSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	name, tag, _ := strings.Cut(ref, ":")
	name, tag = strings.TrimSpace(name), strings.TrimSpace(tag)
	if name == "" {
		return nil
	}
	if tag != "" && !strings.EqualFold(tag, "default") {
		err := d.deleteTag(ctx, meta, name, tag)
		if !errors.Is(err, sandbox.ErrUnsupported) && !isRouteMissing(err, name) {
			return err
		}
	}
	return d.deleteTemplate(ctx, meta, ref)
}

// DeleteReleasedSnapshot uses the reconciler's inventory. When a legacy sibling still uses
// this template, even an endpoint without tag deletion must never fall back to deleting it.
func (d *Driver) DeleteReleasedSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string, shared bool) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	if !shared {
		return d.deleteTemplate(ctx, meta, ref)
	}
	name, tag, _ := strings.Cut(ref, ":")
	name, tag = strings.TrimSpace(name), strings.TrimSpace(tag)
	if name == "" {
		return nil
	}
	if tag == "" {
		tag = "default"
	}
	return d.deleteTag(ctx, meta, name, tag)
}

func (d *Driver) deleteTag(ctx context.Context, meta sandbox.CallMeta, name, tag string) error {
	_, _, err := d.do(ctx, meta, "delete snapshot tag", http.MethodDelete, "/templates/tags", nil,
		map[string]any{"name": name, "tags": []string{tag}}, "", nil)
	if errors.Is(err, sandbox.ErrNotFound) && !isRouteMissing(err, name) {
		return nil
	}
	return err
}

func (d *Driver) deleteTemplate(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	// DELETE /templates/{templateID} takes the template id or alias without :tag.
	target := strings.TrimSpace(ref)
	if name, _, found := strings.Cut(target, ":"); found {
		target = strings.TrimSpace(name)
	}
	if target == "" {
		return nil
	}
	_, _, err := d.do(ctx, meta, "delete snapshot", http.MethodDelete, "/templates/"+url.PathEscape(target), nil, nil, "", nil)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	return err
}

// isRouteMissing reports a 404 for the route itself (an endpoint without it) rather than for
// the snapshot: E2B's not-found body names the template ("template '<name>' not found"), a
// missing route doesn't.
func isRouteMissing(err error, name string) bool {
	var pe *sandbox.ProviderError
	if !errors.As(err, &pe) || pe.Status != http.StatusNotFound {
		return false
	}
	bare := name
	if i := strings.LastIndex(bare, "/"); i >= 0 {
		bare = bare[i+1:]
	}
	return bare == "" || !strings.Contains(strings.ToLower(pe.Message), strings.ToLower(bare))
}

// Metrics implements sandbox.MetricsReader.
func (d *Driver) Metrics(ctx context.Context, meta sandbox.CallMeta, ref string, from, to time.Time) ([]sandbox.Metric, error) {
	var out []struct {
		TimestampUnix int64   `json:"timestampUnix"`
		CPUCount      int     `json:"cpuCount"`
		CPUUsedPct    float64 `json:"cpuUsedPct"`
		MemUsed       int64   `json:"memUsed"`
		MemTotal      int64   `json:"memTotal"`
		DiskUsed      int64   `json:"diskUsed"`
		DiskTotal     int64   `json:"diskTotal"`
	}
	q := url.Values{"start": {strconv.FormatInt(from.Unix(), 10)}, "end": {strconv.FormatInt(to.Unix(), 10)}}
	_, _, err := d.do(ctx, meta, "metrics", http.MethodGet, "/sandboxes/"+url.PathEscape(ref)+"/metrics", q, nil, "", &out)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnsupported) {
			d.markUnsupported("metrics")
		}
		return nil, err
	}
	res := make([]sandbox.Metric, 0, len(out))
	for _, m := range out {
		res = append(res, sandbox.Metric{At: time.Unix(m.TimestampUnix, 0).UTC(), CPUCount: m.CPUCount, CPUUsedPct: m.CPUUsedPct,
			MemUsed: m.MemUsed, MemTotal: m.MemTotal, DiskUsed: m.DiskUsed, DiskTotal: m.DiskTotal})
	}
	return res, nil
}

// Logs implements sandbox.LogReader.
func (d *Driver) Logs(ctx context.Context, meta sandbox.CallMeta, ref, cursor, level string, limit int) (sandbox.LogPage, error) {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if level != "" {
		q.Set("level", strings.ToLower(level))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out struct {
		Logs []struct {
			Timestamp time.Time `json:"timestamp"`
			Level     string    `json:"level"`
			Message   string    `json:"message"`
		} `json:"logs"`
	}
	_, _, err := d.do(ctx, meta, "logs", http.MethodGet, "/v2/sandboxes/"+url.PathEscape(ref)+"/logs", q, nil, "", &out)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnsupported) {
			d.markUnsupported("logs")
		}
		return sandbox.LogPage{}, err
	}
	page := sandbox.LogPage{}
	for _, l := range out.Logs {
		page.Lines = append(page.Lines, sandbox.LogLine{At: l.Timestamp, Level: l.Level, Message: l.Message})
	}
	if n := len(out.Logs); n > 0 && limit > 0 && n >= limit {
		page.Next = strconv.FormatInt(out.Logs[n-1].Timestamp.UnixMilli()+1, 10)
	}
	return page, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// PortTarget implements sandbox.PortRouter: resolves the URL and headers to reach an arbitrary
// port inside a sandbox, supporting both single-endpoint SandboxURL header routing
// (E2b-Sandbox-Id + E2b-Sandbox-Port) and host-based routing (<port>-<id>.<domain>).
// When the sandbox requires private traffic auth (allowPublicTraffic: false), it attaches
// e2b-traffic-access-token so the browser never sees or handles provider tokens.
func (d *Driver) PortTarget(c sandbox.Conn, meta sandbox.CallMeta, port int, path string, websocket bool) (sandbox.PortTarget, error) {
	if strings.TrimSpace(c.Ref) == "" {
		return sandbox.PortTarget{}, errors.New("port route: empty sandbox ref")
	}
	if port <= 0 || port > 65535 {
		return sandbox.PortTarget{}, fmt.Errorf("port route: invalid port %d", port)
	}
	if port == EnvdPort {
		return sandbox.PortTarget{}, fmt.Errorf("port route: %w", sandbox.ErrReservedPort)
	}
	if path == "" {
		path = "/"
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var base string
	if d.sandbox != "" {
		base = d.sandbox
	} else {
		domain := firstNonEmpty(c.Domain, d.domain)
		base = fmt.Sprintf("https://%d-%s.%s", port, c.Ref, domain)
	}
	if websocket {
		switch {
		case strings.HasPrefix(base, "https://"):
			base = "wss://" + strings.TrimPrefix(base, "https://")
		case strings.HasPrefix(base, "http://"):
			base = "ws://" + strings.TrimPrefix(base, "http://")
		}
	}
	hdr := http.Header{}
	hdr.Set("E2b-Sandbox-Id", c.Ref)
	hdr.Set("E2b-Sandbox-Port", strconv.Itoa(port))
	if c.TrafficAccessToken != "" {
		hdr.Set("e2b-traffic-access-token", c.TrafficAccessToken)
	}
	if meta.RequestID != "" {
		hdr.Set("X-Request-Id", meta.RequestID)
	}
	if d.cfg.UserAgent != "" {
		hdr.Set("User-Agent", d.cfg.UserAgent)
	}
	var tlsCfg *tls.Config
	if d.tlsConfig != nil {
		tlsCfg = d.tlsConfig.Clone()
	}
	return sandbox.PortTarget{
		URL:       strings.TrimRight(base, "/") + path,
		Headers:   hdr,
		TLSConfig: tlsCfg,
	}, nil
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
