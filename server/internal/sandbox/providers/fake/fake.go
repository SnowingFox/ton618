// Package fake is the local test sandbox provider: a sandbox is a directory under Root and its
// commands are child processes of the server. No containers, no isolation (Isolation "none").
// It exists only for local auth mode dev and tests; the server refuses it in jwt mode or with a
// public URL.
package fake

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Options configure the fake provider.
type Options struct {
	Root string // default ~/.ton618/fake-sandboxes
	// BootHooks: like Agent37, a start can run what somebody wrote in the sandbox (Capabilities.CleanStart).
	BootHooks bool
	// Record (tests): never spawn; record commands and report exit 0.
	Record bool
	// Clock overrides time.Now.
	Clock func() time.Time
	// TickEvery enforces timeouts/retention (default 200ms).
	TickEvery time.Duration
	// MemoryPause: pretend pause keeps memory (default false: filesystem-only like a stop).
	MemoryPause bool
	// Retention (tests): a provider that deletes a paused sandbox by itself after that long. 0 = it keeps it.
	Retention time.Duration
	// Path is the only PATH sandbox processes see (TON618_FAKE_SANDBOX_PATH; "" = the server's).
	// The fake runs harnesses on this host: point it at stub CLIs so no real claude/codex/opencode
	// (and no login of yours) is reachable. See docs/cloud/LOCAL.md.
	Path string
	// Optional interactive/template capability overrides for tests (default false / 0 / "").
	PTY         bool
	Desktop     bool
	Ports       bool
	DesktopPort int
	Template    string
	OS          string
}

type box struct {
	ref      string
	dir      string
	state    sandbox.ProviderState
	endAt    time.Time
	pausedAt time.Time
	meta     map[string]string
	size     sandbox.Size
	template string
	procs    []*exec.Cmd
	execs    [][]string
	snapshot string
	vnc      *FakeVNCServer
}

// Driver is the fake provider.
type Driver struct {
	opts Options
	mu   sync.Mutex
	seq  int
	idem map[string]string
	box  map[string]*box
	snap map[string]string // snapshot ref → dir copy
	fail map[string][]error
	stop chan struct{}
}

// New starts the fake provider (its timeout loop runs until Close).
func New(opts Options) *Driver {
	if opts.Root == "" {
		home, _ := os.UserHomeDir()
		opts.Root = filepath.Join(home, ".ton618", "fake-sandboxes")
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.TickEvery <= 0 {
		opts.TickEvery = 200 * time.Millisecond
	}
	d := &Driver{opts: opts, idem: map[string]string{}, box: map[string]*box{}, snap: map[string]string{}, fail: map[string][]error{}, stop: make(chan struct{})}
	go d.loop()
	return d
}

// Close stops the loop and kills every child process.
func (d *Driver) Close() {
	select {
	case <-d.stop:
	default:
		close(d.stop)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, b := range d.box {
		killAll(b)
	}
}

// FailNext makes the next call of op ("create", "connect", "pause", "kill", "snapshot",
// "deleteSnapshot", "check") return err (tests).
func (d *Driver) FailNext(op string, errs ...error) {
	d.mu.Lock()
	d.fail[op] = append(d.fail[op], errs...)
	d.mu.Unlock()
}

func (d *Driver) failed(op string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if q := d.fail[op]; len(q) > 0 {
		d.fail[op] = q[1:]
		return q[0]
	}
	return nil
}

// Expire makes a sandbox's TTL fire on the next tick (a missed heartbeat).
func (d *Driver) Expire(ref string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.box[ref]; ok {
		b.endAt = d.opts.Clock().Add(-time.Millisecond)
	}
}

// Forget drops a sandbox (the provider lost it).
func (d *Driver) Forget(ref string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.box[ref]; ok {
		killAll(b)
		delete(d.box, ref)
	}
}

// Inject adds a sandbox ton618 did not create (orphan tests).
func (d *Driver) Inject(ref string, meta map[string]string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.box[ref] = &box{ref: ref, state: sandbox.ProviderRunning, endAt: d.opts.Clock().Add(time.Hour), meta: meta}
}

// Execs returns the commands a sandbox ran.
func (d *Driver) Execs(ref string) [][]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.box[ref]; ok {
		return append([][]string(nil), b.execs...)
	}
	return nil
}

// State returns a sandbox's state ("" = unknown).
func (d *Driver) State(ref string) sandbox.ProviderState {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.box[ref]; ok {
		return b.state
	}
	return ""
}

// Snapshots returns stored snapshot refs.
func (d *Driver) Snapshots() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for r := range d.snap {
		out = append(out, r)
	}
	return out
}

// Refs returns live sandbox refs.
func (d *Driver) Refs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for r := range d.box {
		out = append(out, r)
	}
	return out
}

func (d *Driver) loop() {
	t := time.NewTicker(d.opts.TickEvery)
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-t.C:
			d.tick()
		}
	}
}

func (d *Driver) tick() {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.opts.Clock()
	for ref, b := range d.box {
		switch b.state {
		case sandbox.ProviderRunning:
			if !b.endAt.IsZero() && now.After(b.endAt) {
				killAll(b)
				b.state, b.pausedAt = sandbox.ProviderPaused, now
			}
		case sandbox.ProviderPaused:
			if d.opts.Retention > 0 && now.Sub(b.pausedAt) > d.opts.Retention {
				d.removeDir(b)
				delete(d.box, ref)
			}
		}
	}
}

func (d *Driver) removeDir(b *box) {
	if b.dir != "" && strings.HasPrefix(b.dir, d.opts.Root) {
		_ = os.RemoveAll(b.dir)
	}
}

func killAll(b *box) {
	for _, c := range b.procs {
		if c.Process != nil {
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
		}
	}
	b.procs = nil
	if b.vnc != nil {
		b.vnc.Close()
		b.vnc = nil
	}
}

// Provider implements sandbox.Driver.
func (d *Driver) Provider() sandbox.ProviderID { return sandbox.ProviderFake }

// Capabilities implements sandbox.Driver.
func (d *Driver) Capabilities() sandbox.Capabilities {
	desktopPort := 0
	if d.opts.Desktop {
		desktopPort = d.opts.DesktopPort
		if desktopPort <= 0 {
			desktopPort = sandbox.DefaultDesktopPort
		}
	}
	return sandbox.Capabilities{
		Pause:          true,
		MemoryPause:    d.opts.MemoryPause,
		TimeoutAction:  true,
		KeepsPaused:    d.opts.Retention == 0,
		CleanStart:     !d.opts.BootHooks,
		Isolation:      sandbox.IsolationNone,
		Snapshots:      true,
		MemorySnapshot: false,
		PTY:            d.opts.PTY,
		Desktop:        d.opts.Desktop,
		Ports:          d.opts.Ports || d.opts.Desktop,
		DesktopPort:    desktopPort,
		Template:       d.opts.Template,
		OS:             d.opts.OS,
	}
}

// Check implements sandbox.Driver.
func (d *Driver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	if err := d.failed("check"); err != nil {
		return sandbox.CheckResult{OK: false, Error: err.Error(), Steps: []sandbox.CheckStep{{Name: "health", OK: false, Error: err.Error()}}}
	}
	return sandbox.CheckResult{OK: true, Steps: []sandbox.CheckStep{{Name: "health", OK: true}}}
}

// Create implements sandbox.Driver.
func (d *Driver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	if err := d.failed("create"); err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{ProviderRequestID: "fake-" + meta.RequestID}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if ref, ok := d.idem[spec.Key]; ok && spec.Key != "" {
		if b, ok := d.box[ref]; ok {
			return sandbox.Conn{Ref: ref, AccessToken: "fake"}, d.info(b), sandbox.CallResult{}, nil
		}
	}
	if spec.FromSnapshot != "" {
		if _, ok := d.snap[spec.FromSnapshot]; !ok {
			return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, &sandbox.ProviderError{Op: "create sandbox", Status: 404, Message: "snapshot not found", Kind: sandbox.ErrNotFound}
		}
	}
	d.seq++
	ref := fmt.Sprintf("fake%04d", d.seq)
	b := &box{ref: ref, state: sandbox.ProviderRunning, endAt: d.opts.Clock().Add(spec.Timeout), meta: spec.Metadata, size: spec.Size, template: firstNonEmpty(spec.FromSnapshot, spec.Template), snapshot: spec.FromSnapshot}
	if !d.opts.Record {
		b.dir = filepath.Join(d.opts.Root, ref)
		for _, sub := range []string{"workspace", "home"} {
			if err := os.MkdirAll(filepath.Join(b.dir, sub), 0o755); err != nil {
				return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, err
			}
		}
		if src, ok := d.snap[spec.FromSnapshot]; ok && src != "" {
			_ = copyDir(src, b.dir)
		}
	}
	d.box[ref] = b
	if spec.Key != "" {
		d.idem[spec.Key] = ref
	}
	return sandbox.Conn{Ref: ref, AccessToken: "fake"}, d.info(b), sandbox.CallResult{ProviderRequestID: "fake-" + meta.RequestID}, nil
}

func (d *Driver) info(b *box) sandbox.Info {
	mode := ""
	if b.state == sandbox.ProviderPaused {
		mode = "filesystem"
		if d.opts.MemoryPause {
			mode = "full"
		}
	}
	info := sandbox.Info{Ref: b.ref, State: b.state, EndAt: b.endAt, VCPU: b.size.VCPU, MemoryMB: b.size.MemoryMB, DiskMB: b.size.DiskMB,
		Template: b.template, AgentVersion: "fake", PauseMode: mode, Metadata: b.meta}
	if b.state == sandbox.ProviderPaused {
		info.PausedAt = b.pausedAt
		if d.opts.Retention > 0 {
			info.DeletesAt = b.pausedAt.Add(d.opts.Retention)
		}
	}
	return info
}

// Connect implements sandbox.Driver.
func (d *Driver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	if err := d.failed("connect"); err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[ref]
	if !ok {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, &sandbox.ProviderError{Op: "connect sandbox", Status: 404, Kind: sandbox.ErrNotFound}
	}
	now := d.opts.Clock()
	if b.state == sandbox.ProviderPaused {
		b.state = sandbox.ProviderRunning
		b.endAt = now.Add(timeout)
	} else if end := now.Add(timeout); end.After(b.endAt) {
		b.endAt = end
	}
	return sandbox.Conn{Ref: ref, AccessToken: "fake"}, d.info(b), sandbox.CallResult{}, nil
}

// Attach implements sandbox.Attacher.
func (d *Driver) Attach(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Conn, sandbox.Info, error) {
	info, err := d.Info(ctx, meta, ref)
	return sandbox.Conn{Ref: ref, AccessToken: "fake"}, info, err
}

// StartFresh implements sandbox.FreshStarter. A pause here ends every program, whatever MemoryPause says.
func (d *Driver) StartFresh(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	if st := d.State(ref); st != "" && st != sandbox.ProviderPaused {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, &sandbox.ProviderError{Op: "start sandbox without its memory", Status: 409, Message: "it is not paused", Kind: sandbox.ErrConflict}
	}
	return d.Connect(ctx, meta, ref, timeout)
}

// SetTimeout implements sandbox.Driver.
func (d *Driver) SetTimeout(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.CallResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[ref]
	if !ok {
		return sandbox.CallResult{}, &sandbox.ProviderError{Op: "set timeout", Status: 404, Kind: sandbox.ErrNotFound}
	}
	if b.state != sandbox.ProviderRunning {
		return sandbox.CallResult{}, &sandbox.ProviderError{Op: "set timeout", Status: 409, Kind: sandbox.ErrConflict}
	}
	b.endAt = d.opts.Clock().Add(timeout)
	return sandbox.CallResult{}, nil
}

// Pause implements sandbox.Driver.
func (d *Driver) Pause(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.PauseResult, sandbox.CallResult, error) {
	if err := d.failed("pause"); err != nil {
		return sandbox.PauseResult{}, sandbox.CallResult{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[ref]
	if !ok {
		return sandbox.PauseResult{}, sandbox.CallResult{}, &sandbox.ProviderError{Op: "pause sandbox", Status: 404, Kind: sandbox.ErrNotFound}
	}
	killAll(b)
	b.state = sandbox.ProviderPaused
	b.pausedAt = d.opts.Clock()
	mode := "filesystem"
	if d.opts.MemoryPause {
		mode = "full"
	}
	return sandbox.PauseResult{Mode: mode}, sandbox.CallResult{}, nil
}

// Kill implements sandbox.Driver.
func (d *Driver) Kill(ctx context.Context, meta sandbox.CallMeta, permit sandbox.EndPermit) (sandbox.CallResult, error) {
	ref := permit.Ref()
	if err := d.failed("kill"); err != nil {
		return sandbox.CallResult{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.box[ref]; ok {
		killAll(b)
		d.removeDir(b)
		delete(d.box, ref)
	}
	return sandbox.CallResult{}, nil
}

// Info implements sandbox.Driver.
func (d *Driver) Info(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Info, error) {
	if err := d.failed("info"); err != nil {
		return sandbox.Info{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[ref]
	if !ok {
		return sandbox.Info{Ref: ref, State: sandbox.ProviderGone}, nil
	}
	return d.info(b), nil
}

// List implements sandbox.Driver.
func (d *Driver) List(ctx context.Context, meta sandbox.CallMeta, scope string) ([]sandbox.Info, error) {
	if err := d.failed("list"); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []sandbox.Info
	for _, b := range d.box {
		if scope != "" && b.meta["ton618.scope"] == scope {
			out = append(out, d.info(b))
		}
	}
	return out, nil
}

// Exec implements sandbox.Driver.
func (d *Driver) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	d.mu.Lock()
	b, ok := d.box[c.Ref]
	if ok {
		b.execs = append(b.execs, spec.Cmd)
	}
	record := d.opts.Record
	dir := ""
	if ok {
		dir = b.dir
	}
	d.mu.Unlock()
	if !ok {
		return sandbox.ExecResult{}, &sandbox.ProviderError{Op: "exec", Status: 404, Kind: sandbox.ErrNotFound}
	}
	if record || len(spec.Cmd) == 0 {
		return sandbox.ExecResult{ExitCode: 0}, nil
	}
	cmd := exec.Command(spec.Cmd[0], spec.Cmd[1:]...)
	cmd.Dir = filepath.Join(dir, "workspace")
	if spec.Cwd != "" {
		cmd.Dir = mapPath(dir, spec.Cwd)
	}
	_ = os.MkdirAll(cmd.Dir, 0o755)
	cmd.Env = sandboxEnv(dir, d.opts.Path)
	for k, v := range spec.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if spec.Background {
		logf, _ := os.OpenFile(filepath.Join(dir, "bg.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		cmd.Stdout, cmd.Stderr = logf, logf
		if err := cmd.Start(); err != nil {
			return sandbox.ExecResult{ExitCode: -1, Stderr: err.Error()}, nil
		}
		d.mu.Lock()
		if b, ok := d.box[c.Ref]; ok {
			b.procs = append(b.procs, cmd)
		}
		d.mu.Unlock()
		go func() { _ = cmd.Wait(); _ = logf.Close() }()
		return sandbox.ExecResult{PID: cmd.Process.Pid}, nil
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	if err := cmd.Start(); err != nil {
		return sandbox.ExecResult{ExitCode: -1, Stderr: err.Error()}, nil
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return sandbox.ExecResult{ExitCode: -1, Stdout: stdout.String(), Stderr: stderr.String()}, ctx.Err()
	}
	code := 0
	if werr != nil {
		code = -1
		if ee, ok := werr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return sandbox.ExecResult{ExitCode: code, Stdout: stdout.String(), Stderr: stderr.String(), PID: cmd.Process.Pid}, nil
}

// sandboxEnv is a fake sandbox process's environment: the server's, with HOME and every harness
// config dir inside the sandbox (no CLI reads the host user's ~/.claude, ~/.codex or login), and
// only Path on PATH when set.
func sandboxEnv(dir, path string) []string {
	home := filepath.Join(dir, "home")
	drop := map[string]bool{"HOME": true, "CLAUDE_CONFIG_DIR": true, "CODEX_HOME": true, "XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true}
	if path != "" {
		drop["PATH"] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+home, "TON618_SANDBOX_ROOT="+dir,
		"CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"), "CODEX_HOME="+filepath.Join(home, ".codex"),
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_DATA_HOME="+filepath.Join(home, ".local", "share"))
	if path != "" {
		env = append(env, "PATH="+path, "TON618_FAKE_SANDBOX_PATH_PINNED=1")
	}
	return env
}

func mapPath(dir, p string) string {
	switch {
	case strings.HasPrefix(p, "/workspace"):
		return filepath.Join(dir, p)
	case strings.HasPrefix(p, "/home/user"):
		return filepath.Join(dir, "home", strings.TrimPrefix(p, "/home/user"))
	}
	return p
}

// CreateSnapshot implements sandbox.Snapshotter: copies the sandbox dir.
func (d *Driver) CreateSnapshot(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.SnapshotSpec) (sandbox.SnapshotRef, sandbox.CallResult, error) {
	if err := d.failed("snapshot"); err != nil {
		return sandbox.SnapshotRef{}, sandbox.CallResult{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[c.Ref]
	if !ok {
		return sandbox.SnapshotRef{}, sandbox.CallResult{}, &sandbox.ProviderError{Op: "create snapshot", Status: 404, Kind: sandbox.ErrNotFound}
	}
	d.seq++
	ref := fmt.Sprintf("fakesnap-%s-%d", firstNonEmpty(spec.Name, "x"), d.seq)
	dst := ""
	if b.dir != "" {
		dst = filepath.Join(d.opts.Root, "snapshots", ref)
		if err := copyDir(b.dir, dst); err != nil {
			return sandbox.SnapshotRef{}, sandbox.CallResult{}, err
		}
	}
	d.snap[ref] = dst
	return sandbox.SnapshotRef{Ref: ref, CreatedAt: d.opts.Clock()}, sandbox.CallResult{}, nil
}

// DeleteSnapshot implements sandbox.Snapshotter.
func (d *Driver) DeleteSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	if err := d.failed("deleteSnapshot"); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if dir, ok := d.snap[ref]; ok {
		if dir != "" && strings.HasPrefix(dir, d.opts.Root) {
			_ = os.RemoveAll(dir)
		}
		delete(d.snap, ref)
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if fi.IsDir() {
			return os.MkdirAll(target, fi.Mode().Perm()|0o700)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		return os.WriteFile(target, b, fi.Mode().Perm())
	})
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// VNCServer returns the fake RFB server running for a sandbox (nil if desktop has not started).
func (d *Driver) VNCServer(ref string) *FakeVNCServer {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.box[ref]; ok {
		return b.vnc
	}
	return nil
}

// StartDesktop implements sandbox.DesktopStarter for the fake provider: starts an in-process
// RFB 3.8 WebSocket server on demand (idempotent).
func (d *Driver) StartDesktop(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, width, height int) (sandbox.DesktopStatus, error) {
	if !d.opts.Desktop {
		return sandbox.DesktopStatus{}, sandbox.ErrDesktopUnsupported
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[c.Ref]
	if !ok {
		return sandbox.DesktopStatus{}, &sandbox.ProviderError{Op: "start desktop", Status: 404, Kind: sandbox.ErrNotFound}
	}
	if b.vnc == nil {
		if width <= 0 {
			width = 1280
		}
		if height <= 0 {
			height = 800
		}
		b.vnc = NewFakeVNCServer(width, height)
	} else if width > 0 && height > 0 {
		b.vnc.Resize(width, height)
	}
	st := b.vnc.Stats()
	port := d.opts.DesktopPort
	if port <= 0 {
		port = sandbox.DefaultDesktopPort
	}
	return sandbox.DesktopStatus{
		Running: true,
		Display: ":1",
		VNCPort: 5900,
		WSPort:  port,
		WSPath:  sandbox.DefaultDesktopWSPath,
		Width:   st.Width,
		Height:  st.Height,
	}, nil
}

// PortTarget implements sandbox.PortRouter for the fake provider: routes the desktop port to
// the sandbox's in-process FakeVNCServer.
func (d *Driver) PortTarget(c sandbox.Conn, meta sandbox.CallMeta, port int, path string, websocket bool) (sandbox.PortTarget, error) {
	if !d.opts.Ports && !d.opts.Desktop {
		return sandbox.PortTarget{}, sandbox.ErrPortsUnsupported
	}
	d.mu.Lock()
	b, ok := d.box[c.Ref]
	var vncURL string
	if ok && b.vnc != nil {
		vncURL = b.vnc.URL()
	}
	d.mu.Unlock()
	if !ok {
		return sandbox.PortTarget{}, &sandbox.ProviderError{Op: "port route", Status: 404, Kind: sandbox.ErrNotFound}
	}
	if vncURL == "" {
		return sandbox.PortTarget{}, sandbox.ErrDesktopNotRunning
	}
	if path == "" {
		path = "/"
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	base := vncURL
	if websocket {
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	hdr := http.Header{}
	hdr.Set("E2b-Sandbox-Id", c.Ref)
	hdr.Set("E2b-Sandbox-Port", strconv.Itoa(port))
	if meta.RequestID != "" {
		hdr.Set("X-Request-Id", meta.RequestID)
	}
	return sandbox.PortTarget{URL: strings.TrimRight(base, "/") + path, Headers: hdr}, nil
}

// ResizeDesktop implements sandbox.DesktopResizer for the fake provider.
func (d *Driver) ResizeDesktop(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, width, height int) (sandbox.DesktopStatus, error) {
	if !d.opts.Desktop {
		return sandbox.DesktopStatus{}, sandbox.ErrDesktopUnsupported
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.box[c.Ref]
	if !ok {
		return sandbox.DesktopStatus{}, &sandbox.ProviderError{Op: "resize desktop", Status: 404, Kind: sandbox.ErrNotFound}
	}
	if b.vnc == nil {
		return sandbox.DesktopStatus{}, sandbox.ErrDesktopNotRunning
	}
	w, h := b.vnc.Resize(width, height)
	port := d.opts.DesktopPort
	if port <= 0 {
		port = sandbox.DefaultDesktopPort
	}
	return sandbox.DesktopStatus{
		Running: true,
		Display: ":1",
		VNCPort: 5900,
		WSPort:  port,
		WSPath:  sandbox.DefaultDesktopWSPath,
		Width:   w,
		Height:  h,
	}, nil
}

var (
	_ sandbox.Driver         = (*Driver)(nil)
	_ sandbox.Snapshotter    = (*Driver)(nil)
	_ sandbox.DesktopStarter = (*Driver)(nil)
	_ sandbox.DesktopResizer = (*Driver)(nil)
	_ sandbox.PortRouter     = (*Driver)(nil)
)
