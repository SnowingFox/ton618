package open

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type wireSandbox struct {
	ID        string            `json:"id"`
	State     string            `json:"state"` // starting | running | pausing | paused | gone
	Image     string            `json:"image"`
	VCPU      int               `json:"vcpu"`
	MemoryMB  int               `json:"memoryMb"`
	DiskMB    int               `json:"diskMb"`
	StartedAt *time.Time        `json:"startedAt"`
	ExpiresAt *time.Time        `json:"expiresAt"`
	PausedAt  *time.Time        `json:"pausedAt"`
	DeletesAt *time.Time        `json:"deletesAt"`
	PauseMode string            `json:"pauseMode"` // full | filesystem
	Metadata  map[string]string `json:"metadata"`
}

type oneSandbox struct {
	Sandbox wireSandbox `json:"sandbox"`
}

func at(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// info is a sandbox as the service sees it. A state that this version doesn't know is an error: it proves nothing.
func (w wireSandbox) info() (sandbox.Info, error) {
	out := sandbox.Info{Ref: w.ID, StartedAt: at(w.StartedAt), EndAt: at(w.ExpiresAt), PausedAt: at(w.PausedAt), DeletesAt: at(w.DeletesAt),
		VCPU: w.VCPU, MemoryMB: w.MemoryMB, DiskMB: w.DiskMB, Template: w.Image, Metadata: w.Metadata}
	switch w.State {
	case "starting", "running":
		out.State = sandbox.ProviderRunning
	case "pausing":
		out.State = sandbox.ProviderPausing
	case "paused":
		out.State, out.PauseMode = sandbox.ProviderPaused, "filesystem"
		if w.PauseMode == "full" {
			out.PauseMode = "full"
		}
	case "gone":
		out.State = sandbox.ProviderGone
	default:
		return sandbox.Info{}, &sandbox.ProviderError{Op: "read sandbox", Message: "it is in a state that says nothing about its disk", Kind: sandbox.ErrConflict}
	}
	return out, nil
}

func seconds(d time.Duration) int64 { return max(1, int64((d+time.Second-1)/time.Second)) }

func sandboxPath(ref, action string) string {
	p := "/v1/sandboxes/" + url.PathEscape(ref)
	if action != "" {
		p += "/" + action
	}
	return p
}

// about checks that an answer is about ref.
func (w wireSandbox) about(op, ref string) error {
	if w.ID == "" || (ref != "" && w.ID != ref) {
		return &sandbox.ProviderError{Op: op, Message: "the answer is about something else", Kind: sandbox.ErrRetryable}
	}
	return nil
}

// Create implements sandbox.Driver. The same key again gives the same sandbox.
func (d *Driver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	const op = "create sandbox"
	body := map[string]any{"vcpu": spec.Size.VCPU, "memoryMb": spec.Size.MemoryMB, "diskMb": spec.Size.DiskMB, "timeoutSeconds": seconds(spec.Timeout),
		"metadata": spec.Metadata, "hostname": spec.Hostname}
	if len(spec.Env) > 0 {
		body["env"] = spec.Env
	}
	if spec.FromSnapshot != "" {
		body["snapshotId"] = spec.FromSnapshot
	} else if image := firstNonEmpty(spec.Image, spec.Template, d.cfg.Image); image != "" {
		body["image"] = image
	}
	var out oneSandbox
	res, err := d.do(ctx, meta, call{op: op, method: http.MethodPost, path: "/v1/sandboxes", body: body, idem: spec.Key, out: &out})
	if err == nil {
		err = out.Sandbox.about(op, "")
	}
	if err == nil {
		err = d.untilStarted(ctx, meta, op, &out)
	}
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	info, err := out.Sandbox.info()
	info.SettingsVersion = settingsVersion
	return sandbox.Conn{Ref: out.Sandbox.ID}, info, res, err
}

// Connect implements sandbox.Driver: it wakes a paused sandbox and extends its time.
func (d *Driver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	const op = "resume sandbox"
	var out oneSandbox
	res, err := d.do(ctx, meta, call{op: op, method: http.MethodPost, path: sandboxPath(ref, "resume"), body: map[string]any{"timeoutSeconds": seconds(timeout)}, out: &out})
	if err == nil {
		err = out.Sandbox.about(op, ref)
	}
	if err == nil {
		err = d.untilStarted(ctx, meta, op, &out)
	}
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, res, err
	}
	info, err := out.Sandbox.info()
	return sandbox.Conn{Ref: ref}, info, res, err
}

// untilStarted asks until a sandbox that is still starting runs: the first command follows at once.
func (d *Driver) untilStarted(ctx context.Context, meta sandbox.CallMeta, op string, out *oneSandbox) error {
	ctx, cancel := d.limited(ctx)
	defer cancel()
	ref := out.Sandbox.ID
	for wait := d.poll; out.Sandbox.State == "starting"; wait = min(2*wait, pollLonger) {
		select {
		case <-ctx.Done():
			return &sandbox.ProviderError{Op: op, Message: "it is still starting", Kind: sandbox.ErrRetryable}
		case <-time.After(wait):
		}
		var next oneSandbox
		_, err := d.do(ctx, meta, call{op: op, method: http.MethodGet, path: sandboxPath(ref, ""), out: &next})
		if err == nil {
			err = next.Sandbox.about(op, ref)
		}
		switch {
		case err == nil:
			*out = next
		case errors.Is(err, sandbox.ErrNotFound):
			return &sandbox.ProviderError{Op: op, Message: "it was gone before it ran", Kind: sandbox.ErrRetryable}
		case !errors.Is(err, sandbox.ErrRetryable):
			return err
		}
	}
	return nil
}

// SetTimeout implements sandbox.Driver. It never wakes a sandbox.
func (d *Driver) SetTimeout(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.CallResult, error) {
	return d.do(ctx, meta, call{op: "renew sandbox", method: http.MethodPost, path: sandboxPath(ref, "renew"), body: map[string]any{"timeoutSeconds": seconds(timeout)}})
}

// Pause implements sandbox.Driver.
func (d *Driver) Pause(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.PauseResult, sandbox.CallResult, error) {
	const op = "pause sandbox"
	var out oneSandbox
	res, err := d.do(ctx, meta, call{op: op, method: http.MethodPost, path: sandboxPath(ref, "pause"), body: map[string]any{}, out: &out})
	if err == nil {
		err = out.Sandbox.about(op, ref)
	}
	if err != nil {
		return sandbox.PauseResult{}, res, err
	}
	if out.Sandbox.State != "paused" {
		return sandbox.PauseResult{}, res, &sandbox.ProviderError{Op: op, Message: "the answer doesn't confirm it", Kind: sandbox.ErrRetryable}
	}
	info, _ := out.Sandbox.info()
	return sandbox.PauseResult{Mode: info.PauseMode}, res, nil
}

// Kill implements sandbox.Driver. It is the only place that deletes a disk.
func (d *Driver) Kill(ctx context.Context, meta sandbox.CallMeta, permit sandbox.EndPermit) (sandbox.CallResult, error) {
	res, err := d.do(ctx, meta, call{op: "delete sandbox", method: http.MethodDelete, path: sandboxPath(permit.Ref(), "")})
	if errors.Is(err, sandbox.ErrNotFound) {
		return res, nil
	}
	return res, err
}

// Info implements sandbox.Driver.
func (d *Driver) Info(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Info, error) {
	const op = "read sandbox"
	var out oneSandbox
	_, err := d.do(ctx, meta, call{op: op, method: http.MethodGet, path: sandboxPath(ref, ""), out: &out})
	if errors.Is(err, sandbox.ErrNotFound) {
		return sandbox.Info{Ref: ref, State: sandbox.ProviderGone}, nil
	}
	if err == nil {
		err = out.Sandbox.about(op, ref)
	}
	if err != nil {
		return sandbox.Info{}, err
	}
	return out.Sandbox.info()
}

func (d *Driver) page(ctx context.Context, meta sandbox.CallMeta, scope, cursor string) ([]wireSandbox, string, error) {
	q := url.Values{"scope": {scope}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out struct {
		Sandboxes *[]wireSandbox `json:"sandboxes"`
		Next      string         `json:"nextCursor"`
	}
	_, err := d.do(ctx, meta, call{op: "list sandboxes", method: http.MethodGet, path: "/v1/sandboxes", query: q, out: &out})
	if err == nil && out.Sandboxes == nil {
		err = &sandbox.ProviderError{Op: "list sandboxes", Message: "the answer has no list", Kind: sandbox.ErrRetryable}
	}
	if err != nil {
		return nil, "", err
	}
	return *out.Sandboxes, out.Next, nil
}

// List implements sandbox.Driver. A list that isn't complete is an error: what is missing in it would count as gone.
func (d *Driver) List(ctx context.Context, meta sandbox.CallMeta, scope string) ([]sandbox.Info, error) {
	incomplete := &sandbox.ProviderError{Op: "list sandboxes", Message: "the list is not complete", Kind: sandbox.ErrRetryable}
	var all []sandbox.Info
	cursor := ""
	for range 200 {
		page, next, err := d.page(ctx, meta, scope, cursor)
		if err != nil {
			return nil, err
		}
		for _, w := range page {
			if w.ID == "" {
				return nil, incomplete
			}
			if scope == "" || w.Metadata["ton618.scope"] != scope || w.State == "gone" {
				continue // never one that isn't ours
			}
			info, err := w.info()
			if err != nil {
				w.State = "paused" // there is a disk
				info, _ = w.info()
			}
			all = append(all, info)
		}
		if next == "" {
			return all, nil
		}
		if next == cursor {
			return nil, incomplete
		}
		cursor = next
	}
	return nil, incomplete
}

// Exec implements sandbox.Driver.
func (d *Driver) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if len(spec.Cmd) == 0 {
		return sandbox.ExecResult{}, errors.New("exec: empty command")
	}
	body := map[string]any{"command": spec.Cmd, "background": spec.Background, "user": "sandbox"}
	if spec.User == "root" {
		body["user"] = "root"
		if spec.UserEnv {
			body["userEnv"] = true
		}
	}
	if spec.Cwd != "" {
		body["cwd"] = spec.Cwd
	}
	if len(spec.Env) > 0 {
		body["env"] = spec.Env
	}
	if spec.Timeout > 0 {
		body["timeoutSeconds"] = seconds(spec.Timeout)
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout+10*time.Second)
		defer cancel()
	}
	var out struct {
		ExitCode *int   `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		PID      int    `json:"pid"`
	}
	if _, err := d.do(ctx, meta, call{op: "exec", method: http.MethodPost, path: sandboxPath(c.Ref, "exec"), body: body, out: &out}); err != nil {
		return sandbox.ExecResult{}, err
	}
	if out.ExitCode == nil {
		return sandbox.ExecResult{}, &sandbox.ProviderError{Op: "exec", Message: "the answer has no exit code", Kind: sandbox.ErrRetryable}
	}
	return sandbox.ExecResult{ExitCode: *out.ExitCode, Stdout: out.Stdout, Stderr: out.Stderr, PID: out.PID}, nil
}

// WriteFile implements sandbox.FileWriter, for a provider that takes files.
func (d *Driver) WriteFile(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, path string, data []byte, user string) error {
	const op = "write file"
	d.mu.Lock()
	can := d.caps.Files
	d.mu.Unlock()
	if !can {
		return &sandbox.ProviderError{Op: op, Message: "this provider takes no files", Kind: sandbox.ErrUnsupported}
	}
	if user != "root" {
		user = "sandbox"
	}
	_, err := d.do(ctx, meta, call{op: op, method: http.MethodPut, path: sandboxPath(c.Ref, "files"), query: url.Values{"path": {path}, "user": {user}}, raw: data})
	return err
}

// CreateSnapshot implements sandbox.Snapshotter.
func (d *Driver) CreateSnapshot(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.SnapshotSpec) (sandbox.SnapshotRef, sandbox.CallResult, error) {
	var out struct {
		Snapshot struct {
			ID        string     `json:"id"`
			SizeBytes int64      `json:"sizeBytes"`
			CreatedAt *time.Time `json:"createdAt"`
		} `json:"snapshot"`
	}
	res, err := d.do(ctx, meta, call{op: "create snapshot", method: http.MethodPost, path: "/v1/snapshots", body: map[string]any{"sandboxId": c.Ref, "name": spec.Name}, idem: spec.Name, out: &out})
	if err == nil && out.Snapshot.ID == "" {
		err = &sandbox.ProviderError{Op: "create snapshot", Message: "the answer has no snapshot", Kind: sandbox.ErrRetryable}
	}
	if err != nil {
		return sandbox.SnapshotRef{}, res, err
	}
	return sandbox.SnapshotRef{Ref: out.Snapshot.ID, SizeBytes: out.Snapshot.SizeBytes, CreatedAt: at(out.Snapshot.CreatedAt)}, res, nil
}

// DeleteSnapshot implements sandbox.Snapshotter.
func (d *Driver) DeleteSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	_, err := d.do(ctx, meta, call{op: "delete snapshot", method: http.MethodDelete, path: "/v1/snapshots/" + url.PathEscape(ref)})
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	return err
}
