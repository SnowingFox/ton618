package agent37

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type newInstance struct {
	Template    string            `json:"template"`
	Name        string            `json:"name"`
	Resources   resources         `json:"resources"`
	MountPath   string            `json:"mount_path"`
	Metadata    map[string]string `json:"metadata"`
	Env         map[string]string `json:"env"`
	Budget      map[string]int64  `json:"budget"`
	AutoSleep   bool              `json:"auto_sleep"`
	IdleTimeout int               `json:"idle_timeout_seconds"`
	AutoWake    bool              `json:"auto_wake"`
	AutoDelete  *int              `json:"auto_delete_seconds"` // always null: only Kill deletes
}

// settingsVersion counts the changes of the settings that Create makes a sandbox with, see sandboxEnv.
const settingsVersion = 1

// sandboxEnv is the environment of a new sandbox: a PATH without the user's own folders (systemPath), and nothing of what
// Agent37 puts into every sandbox to spend our balance on models, search and other paid services: the token under all its
// names, and the addresses.
func sandboxEnv(env map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range env {
		out[k] = v
	}
	out["PATH"] = systemPath
	for _, k := range []string{"AGENT37_MANAGED_TOKEN", "AGENT37_STARTER_TOKEN", "OPENCLAW_STARTER_TOKEN"} {
		out[k] = "off"
	}
	for _, k := range []string{"AGENT37_LLM_PROXY_URL", "AGENT37_BRAVE_PROXY_URL", "AGENT37_COMPOSIO_MCP_URL", "AGENT37_PERFLO_MCP_URL"} {
		out[k] = "http://127.0.0.1:9"
	}
	for _, k := range []string{"BRAVE", "COMPOSIO", "PERFLO"} {
		out["AGENT37_MANAGED_PLUGIN_"+k+"_ENABLED"] = "false"
	}
	return out
}

// Create implements sandbox.Driver. The key makes a repeat safe: Agent37 answers with the same sandbox.
func (d *Driver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	if err := d.checkKey(ctx, meta); err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, err
	}
	body := newInstance{Template: spec.Template, Name: d.cfg.NamePrefix + spec.Key, MountPath: workspaceDir, Metadata: spec.Metadata, Env: sandboxEnv(spec.Env),
		Resources: resources{CPU: spec.Size.VCPU, Memory: spec.Size.MemoryMB / 1024, Disk: spec.Size.DiskMB / 1024},
		Budget:    map[string]int64{"monthly_cap_micros": 0, "credit_micros": 0}, AutoSleep: true, IdleTimeout: int(sleepNet / time.Second)}
	if body.Template == "" {
		body.Template = d.cfg.Template
	}
	if spec.FromSnapshot != "" { // a template of our own. The environment and the settings above are not in it
		body.Template = spec.FromSnapshot
	}
	var made instance
	res, _, err := d.send(ctx, meta, call{op: "create sandbox", method: http.MethodPost, url: d.api + "/instances", body: body, idem: spec.Key, out: &made}, 20*d.retryGap)
	if err != nil && spec.FromSnapshot != "" {
		err = d.whySnapshotRefused(ctx, meta, spec.FromSnapshot, err)
	}
	if err == nil && made.ID == "" {
		err = &sandbox.ProviderError{Op: "create sandbox", Message: "the answer names no sandbox", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrRetryable}
	}
	if err == nil && made.Status != "running" {
		made, err = d.waitRunning(ctx, meta, "create sandbox", made.ID)
	}
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	d.wokeUp(made.ID)
	info, err := d.info(made)
	info.SettingsVersion = settingsVersion
	return sandbox.Conn{Ref: made.ID}, info, res, err
}

// waitRunning asks until ref runs. Their status can be a few seconds behind. Without a clear end the answer stays open,
// and the service looks again later.
func (d *Driver) waitRunning(ctx context.Context, meta sandbox.CallMeta, op, ref string) (instance, error) {
	onItsWay := false // what it said last
	for try := 0; ; try++ {
		i, err := d.get(ctx, meta, ref)
		cut := err != nil && ctx.Err() != nil // our time ended during the question
		if err != nil && !errors.Is(err, sandbox.ErrRetryable) {
			if yes, gerr := d.gone(ctx, meta, ref, err); yes {
				return i, &sandbox.ProviderError{Op: op, Message: "it no longer exists", Kind: sandbox.ErrNotFound}
			} else if gerr != nil {
				err = gerr
			}
			return i, err
		}
		if err == nil && i.Status == "running" {
			return i, nil
		}
		if err == nil && (i.Status == "failed" || try > 10 && (i.Status == "sleeping" || i.Status == "stopped")) {
			return i, &sandbox.ProviderError{Op: op, Message: "it did not start", Kind: sandbox.ErrRetryable}
		}
		select {
		case <-ctx.Done():
			if err == nil || (cut && onItsWay) { // it says that it is on its way, from their cold storage for example: no fault of the service
				return i, &sandbox.ProviderError{Op: op, Status: http.StatusGatewayTimeout, Message: "it is still starting", Kind: sandbox.ErrConflict}
			}
			return i, &sandbox.ProviderError{Op: op, Message: "timed out", Kind: sandbox.ErrRetryable}
		case <-time.After(d.retryGap):
		}
		onItsWay = err == nil
	}
}

func (d *Driver) wokeUp(ref string) {
	now := time.Now()
	d.mu.Lock()
	delete(d.asleep, ref)
	d.woken[ref], d.lastUsed[ref] = now, now
	d.mu.Unlock()
}

// Connect implements sandbox.Driver: it wakes a sleeping sandbox and changes nothing about a running one.
func (d *Driver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, _ time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	res, _, err := d.send(ctx, meta, call{op: "wake sandbox", method: http.MethodPost, url: d.url(ref, "start")}, 90*d.retryGap)
	if err != nil {
		if yes, gerr := d.gone(ctx, meta, ref, err); yes {
			err = &sandbox.ProviderError{Op: "wake sandbox", Message: "it no longer exists", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrNotFound}
		} else {
			err = gerr
		}
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	i, err := d.waitRunning(ctx, meta, "wake sandbox", ref)
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	d.wokeUp(ref)
	info, err := d.info(i)
	return sandbox.Conn{Ref: ref}, info, res, err
}

// StartFresh implements sandbox.FreshStarter. A restart drops the memory of a sleeping sandbox and keeps its files. It would
// do the same to a running one, so every try looks first. When an answer got lost and the sandbox doesn't sleep any more,
// nobody knows what started it: that is an error, and no proof.
func (d *Driver) StartFresh(ctx context.Context, meta sandbox.CallMeta, ref string, _ time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	const op = "start sandbox without its memory"
	none := func(res sandbox.CallResult, err error) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	until, lost := time.Now().Add(90*d.retryGap), false
	for wait := d.retryGap; ; wait = min(2*wait, 8*time.Second) {
		i, err := d.get(ctx, meta, ref)
		if err != nil {
			if yes, gerr := d.gone(ctx, meta, ref, err); yes {
				err = &sandbox.ProviderError{Op: op, Message: "it no longer exists", Kind: sandbox.ErrNotFound}
			} else {
				err = gerr
			}
			return none(sandbox.CallResult{}, err)
		}
		if i.Status != "sleeping" {
			if lost {
				return none(sandbox.CallResult{}, &sandbox.ProviderError{Op: op, Message: "nobody knows how it started", Kind: sandbox.ErrRetryable})
			}
			return none(sandbox.CallResult{}, &sandbox.ProviderError{Op: op, Status: http.StatusConflict, Message: "it is not asleep", Kind: sandbox.ErrConflict})
		}
		res, _, err := d.once(ctx, meta, call{op: op, method: http.MethodPost, url: d.url(ref, "restart")})
		if err == nil {
			if i, err = d.waitRunning(ctx, meta, op, ref); err != nil {
				return none(res, err)
			}
			d.wokeUp(ref)
			info, err := d.info(i)
			return sandbox.Conn{Ref: ref}, info, res, err
		}
		var refused *apiError
		if !errors.As(err, &refused) || refused.status >= 500 {
			lost = true // it may have done it all the same
		}
		if !passing(err) || ctx.Err() != nil || time.Now().Add(wait).After(until) {
			return none(res, d.explain(op, res, err))
		}
		select {
		case <-ctx.Done():
			return none(res, d.explain(op, res, err))
		case <-time.After(wait):
		}
	}
}

// SetTimeout implements sandbox.Driver. There is no timeout to set: ton618 pauses by itself. It keeps their own timer
// from putting a sandbox to sleep in which somebody works.
func (d *Driver) SetTimeout(ctx context.Context, meta sandbox.CallMeta, ref string, _ time.Duration) (sandbox.CallResult, error) {
	if err := d.awake(ctx, meta, "keep sandbox awake", ref); err != nil {
		return sandbox.CallResult{}, err
	}
	d.mu.Lock()
	fresh := time.Since(d.lastUsed[ref]) < activityEvery
	d.mu.Unlock()
	if fresh {
		return sandbox.CallResult{}, nil
	}
	_, res, err := d.run(ctx, meta, "keep sandbox awake", ref, execRequest{Command: "true"})
	return res, err
}

// asleepFor is how long our own pause counts more than what their status says.
const asleepFor = 30 * time.Second

// awake fails when ref doesn't run now. A command would wake it, and nobody would put it to sleep again.
func (d *Driver) awake(ctx context.Context, meta sandbox.CallMeta, op, ref string) error {
	d.mu.Lock()
	asleep := time.Since(d.asleep[ref]) < asleepFor
	d.mu.Unlock()
	if !asleep {
		i, err := d.get(ctx, meta, ref)
		if err != nil {
			if yes, gerr := d.gone(ctx, meta, ref, err); !yes {
				return gerr
			}
			return &sandbox.ProviderError{Op: op, Message: "it no longer exists", Kind: sandbox.ErrNotFound}
		}
		if i.Status == "running" {
			return nil
		}
	}
	return &sandbox.ProviderError{Op: op, Message: "it is not running", Kind: sandbox.ErrConflict}
}

// Pause implements sandbox.Driver: it sleeps with its memory. When that can't be saved, it sleeps without: its files stay.
func (d *Driver) Pause(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.PauseResult, sandbox.CallResult, error) {
	d.mu.Lock()
	d.asleep[ref] = time.Now()
	d.mu.Unlock()
	var out instance
	res, _, err := d.once(ctx, meta, call{op: "pause sandbox", method: http.MethodPost, url: d.url(ref, "sleep"), out: &out})
	switch {
	case is(err, "memory_not_saved"), err == nil && out.reason() == "memory_not_saved":
		return sandbox.PauseResult{Mode: "filesystem"}, res, nil
	case err == nil:
		return sandbox.PauseResult{Mode: "full"}, res, nil
	}
	d.mu.Lock()
	delete(d.asleep, ref) // Exec asks Agent37 then
	d.mu.Unlock()
	var ae *apiError
	if errors.As(err, &ae) && (ae.status == http.StatusBadRequest || ae.status == http.StatusNotFound) {
		// It was not running. Info says what is true.
		return sandbox.PauseResult{}, res, &sandbox.ProviderError{Op: "pause sandbox", Status: http.StatusConflict, Message: "it is not running", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrConflict}
	}
	return sandbox.PauseResult{}, res, d.explain("pause sandbox", res, err)
}

// Kill implements sandbox.Driver. It is the only place that deletes.
func (d *Driver) Kill(ctx context.Context, meta sandbox.CallMeta, permit sandbox.EndPermit) (sandbox.CallResult, error) {
	ref := permit.Ref()
	var out struct {
		ID      string `json:"id"`
		Deleted bool   `json:"deleted"`
	}
	res, _, err := d.send(ctx, meta, call{op: "delete sandbox", method: http.MethodDelete, url: d.api + "/instances/" + url.PathEscape(ref), out: &out}, 10*d.retryGap)
	if err != nil {
		if yes, gerr := d.gone(ctx, meta, ref, err); !yes {
			return res, gerr
		}
	} else if !out.Deleted || out.ID != ref {
		return res, &sandbox.ProviderError{Op: "delete sandbox", Message: "the answer doesn't confirm it", Kind: sandbox.ErrRetryable}
	}
	d.mu.Lock()
	delete(d.asleep, ref)
	delete(d.lastUsed, ref)
	delete(d.woken, ref)
	d.mu.Unlock()
	return res, nil
}
