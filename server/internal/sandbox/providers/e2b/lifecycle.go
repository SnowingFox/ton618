package e2b

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type newSandboxReq struct {
	TemplateID             string            `json:"templateID"`
	Timeout                int               `json:"timeout"`
	CPUCount               int               `json:"cpuCount,omitempty"`
	MemoryMB               int               `json:"memoryMB,omitempty"`
	AutoPause              bool              `json:"autoPause"`
	AutoPauseMemory        *bool             `json:"autoPauseMemory,omitempty"`
	AutoResume             *autoResume       `json:"autoResume,omitempty"`
	PausedRetentionSeconds int64             `json:"pausedRetentionSeconds"` // 0 = no end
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
	// Always: without it the provider would delete the sandbox at its timeout.
	mem := caps.MemoryPause
	body.AutoPause, body.AutoPauseMemory, body.AutoResume = true, &mem, &autoResume{Enabled: false}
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

// Attach implements sandbox.Attacher: it only reads.
func (d *Driver) Attach(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Conn, sandbox.Info, error) {
	det, err := d.detail(ctx, meta, ref)
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, err
	}
	return sandbox.Conn{Ref: firstNonEmpty(det.SandboxID, ref), Domain: det.Domain, AccessToken: det.EnvdAccessToken, TrafficAccessToken: det.TrafficAccessToken}, det.info(), nil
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

// StartFresh implements sandbox.FreshStarter. An endpoint that paused only the disk has no memory to wake up. With memory
// there is no call that drops it.
func (d *Driver) StartFresh(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	const op = "start sandbox without its memory"
	info, err := d.Info(ctx, meta, ref)
	switch {
	case err != nil:
	case info.State == sandbox.ProviderGone:
		err = &sandbox.ProviderError{Op: op, Status: http.StatusNotFound, Message: "it no longer exists", Kind: sandbox.ErrNotFound}
	case info.State != sandbox.ProviderPaused:
		err = &sandbox.ProviderError{Op: op, Status: http.StatusConflict, Message: "it is not paused", Kind: sandbox.ErrConflict}
	case info.PauseMode != "filesystem":
		err = &sandbox.ProviderError{Op: op, Message: "it was paused with its memory", Kind: sandbox.ErrUnsupported}
	}
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, sandbox.NotAsked(err)
	}
	return d.Connect(ctx, meta, ref, timeout)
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
func (d *Driver) Kill(ctx context.Context, meta sandbox.CallMeta, permit sandbox.EndPermit) (sandbox.CallResult, error) {
	res, _, err := d.do(ctx, meta, "kill sandbox", http.MethodDelete, "/sandboxes/"+url.PathEscape(permit.Ref()), nil, nil, "", nil)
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
			if scope == "" || w.Metadata["ton618.scope"] != scope {
				continue // fail closed: never return sandboxes missing or mismatching ton618.scope (TON-273)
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
