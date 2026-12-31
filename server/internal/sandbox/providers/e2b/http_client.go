package e2b

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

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
	// ErrorCode and Reason: our own service says that it has no room (reason disk, memory, cpu or count).
	ErrorCode string `json:"error_code"`
	Reason    string `json:"reason"`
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
		msg = textcut.Start(strings.TrimSpace(string(raw)), 200)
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
	case ae.ErrorCode == "sandbox_capacity_unavailable":
		pe.Kind, pe.Reason = sandbox.ErrNoRoom, ae.Reason
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		pe.Kind = sandbox.ErrRetryable
	}
	if sr := resp.Header.Get("Should-Retry"); sr == "true" && pe.Kind != sandbox.ErrNoRoom {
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
	PausedAt           *time.Time        `json:"pausedAt"`
	ExpiresAt          *time.Time        `json:"expiresAt"`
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
	at := func(t *time.Time) time.Time {
		if t == nil {
			return time.Time{}
		}
		return *t
	}
	return sandbox.Info{
		PausedAt: at(w.PausedAt), DeletesAt: at(w.ExpiresAt),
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
// Health & template alias discovery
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
		var h struct {
			KeepsPaused bool `json:"keepsPaused"`
			Capacity    struct {
				DiskFreePct *float64 `json:"diskFreePct"`
			} `json:"capacity"`
		}
		_, _, err := d.do(ctx, meta, "GET /health", http.MethodGet, "/health", nil, nil, "", &h)
		var other *sandbox.ProviderError
		if err == nil || (errors.As(err, &other) && other.Status == http.StatusNotFound) {
			d.mu.Lock()
			d.keepsPaused = h.KeepsPaused
			d.mu.Unlock()
			res.DiskFree = h.Capacity.DiskFreePct
		}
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
	DiskSizeMB   int    `json:"diskSizeMB,omitempty"`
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
		os: strings.TrimSpace(out.OS), diskMB: max(0, out.DiskSizeMB),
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
		d.detectedOS, d.detectedDiskMB = "", 0
		d.detectedPTY = nil
		d.detectedDesktop = nil
		d.detectedPorts = nil
		d.detectedDesktopPort = 0
		d.mu.Unlock()
		return
	}
	d.detectedOS, d.detectedDiskMB = probe.os, probe.diskMB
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
