package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// apartDriver is a provider like Agent37: no terminal of its own, and a sandbox user that can't become root. It runs nothing.
// Like there, a connection is only a reference, and asking for one wakes the sandbox.
type apartDriver struct {
	*fake.Driver
	canBeRoot *atomic.Bool
	connects  *atomic.Int32
}

func (d apartDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Isolation, c.RootApart = sandbox.IsolationGVisor, !d.canBeRoot.Load()
	return c
}
func (d apartDriver) Create(ctx context.Context, m sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	c, i, r, err := d.Driver.Create(ctx, m, spec)
	i.SettingsVersion = 1
	return sandbox.Conn{Ref: c.Ref}, i, r, err
}
func (d apartDriver) Connect(ctx context.Context, m sandbox.CallMeta, ref string, ttl time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.connects.Add(1)
	c, i, r, err := d.Driver.Connect(ctx, m, ref, ttl)
	return sandbox.Conn{Ref: c.Ref}, i, r, err
}
func (d apartDriver) Exec(context.Context, sandbox.CallMeta, sandbox.Conn, sandbox.ExecSpec) (sandbox.ExecResult, error) {
	return sandbox.ExecResult{}, nil
}

// terminalAgents are the agents of all sandboxes, with a shell that only remembers what it got.
type terminalAgents struct {
	mu     sync.Mutex
	old    bool
	shells []*rememberingShell
}

func (*terminalAgents) Connected(string) bool { return true }
func (*terminalAgents) Disconnect(string)     {}
func (*terminalAgents) Drop(string, string)   {}
func (a *terminalAgents) HasTerminal(string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.old
}
func (a *terminalAgents) StartTerminal(_ context.Context, _ string, spec sandbox.PTYSpec) (sandbox.PTYSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := &rememberingShell{pid: uint32(100 + len(a.shells)), spec: spec, events: make(chan sandbox.PTYEvent, 16)}
	a.shells = append(a.shells, s)
	return s, nil
}
func (a *terminalAgents) shell(n int) *rememberingShell {
	a.mu.Lock()
	defer a.mu.Unlock()
	if n >= len(a.shells) {
		return nil
	}
	return a.shells[n]
}

type rememberingShell struct {
	pid    uint32
	spec   sandbox.PTYSpec
	events chan sandbox.PTYEvent
	once   sync.Once
	mu     sync.Mutex
	got    string
}

func (s *rememberingShell) PID() uint32                        { return s.pid }
func (s *rememberingShell) Events() <-chan sandbox.PTYEvent    { return s.events }
func (*rememberingShell) Err() error                           { return nil }
func (*rememberingShell) Signal(context.Context, string) error { return nil }
func (s *rememberingShell) Close() error                       { s.once.Do(func() { close(s.events) }); return nil }
func (s *rememberingShell) add(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got += text
	return nil
}
func (s *rememberingShell) Write(_ context.Context, data []byte) error   { return s.add(string(data)) }
func (s *rememberingShell) Resize(context.Context, uint32, uint32) error { return s.add("<resize>") }
func (s *rememberingShell) read() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got
}

type terminalFixture struct {
	*sharingFixture
	agents *terminalAgents
	url    string
	thread protocol.Thread
	box    protocol.CloudSandbox

	canBeRoot atomic.Bool
	connects  atomic.Int32
	driver    *fake.Driver
}

func newTerminalFixture(t *testing.T) *terminalFixture {
	t.Helper()
	f := &terminalFixture{sharingFixture: newSharingFixture(t), agents: &terminalAgents{}}
	env := map[string]string{"TON618_CLOUD_PROVIDER": "agent37", "TON618_AGENT37_API_KEY": "none", "TON618_CLOUD_ONLY_USERS": "*"}
	cfg, err := sandbox.LoadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	drv := fake.New(fake.Options{Record: true, MemoryPause: true})
	t.Cleanup(drv.Close)
	f.driver = drv
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "terminal-test", Nodes: f.agents,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderAgent37: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != sandbox.EnvAgent37ServiceID {
				return nil, errors.New("another service")
			}
			return apartDriver{drv, &f.canBeRoot, &f.connects}, nil
		}}})
	if err := svc.LoadServices(f.ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, sandbox.EnvAgent37ServiceID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, sandbox.EnvAgent37ServiceID)
	})
	f.srv.SetCloud(svc)
	ts := httptest.NewServer(f.srv.Router())
	t.Cleanup(ts.Close)
	f.url, f.thread = ts.URL, f.sharingFixture.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+f.thread.ID, map[string]any{"runOn": "cloud", "editorUserIds": []string{f.editor.ID}}); rec.Code != http.StatusOK {
		t.Fatalf("a cloud thread with an editor: %d %s", rec.Code, rec.Body)
	}
	return f
}

// wake asks for a wake as the page does, and returns the status and the error's code.
func (f *terminalFixture) wake(source string) (int, string) {
	f.t.Helper()
	var body any
	if source != "" {
		body = map[string]string{"source": source}
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+f.thread.ID+"/sandbox/wake", body)
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &f.box); err != nil {
			f.t.Fatal(err)
		}
	}
	for _, code := range []string{"nothing_to_open", "no_terminal"} {
		if strings.Contains(rec.Body.String(), `"`+code+`"`) {
			return rec.Code, code
		}
	}
	return rec.Code, ""
}

func (f *terminalFixture) dial(token, query string) *websocket.Conn {
	f.t.Helper()
	c, _, err := dialShellWS(f.t, f.url, "/ws/cloud/sandboxes/"+f.box.ID+"/shell"+query, token, f.teamWS.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = c.Close() })
	return c
}

// open dials and returns what the server says at the end of it: ready, or an error.
func (f *terminalFixture) open(token, query string) (*websocket.Conn, shellControlMsg) {
	f.t.Helper()
	c := f.dial(token, query)
	_, ctrls := readShellUntil(f.t, c, "", 5*time.Second)
	return c, ctrls[len(ctrls)-1]
}

// viewOnlyKey is a key of the thread's own creator that may only view.
func (f *sharingFixture) viewOnlyKey() string {
	f.t.Helper()
	k, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: "owner",
		Scopes: []auth.Scope{auth.ScopeRead, auth.ScopeThreads, auth.ScopeAdmin}}, auth.CreateAPIKeyInput{Name: "view only", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		f.t.Fatal(err)
	}
	return k.Secret
}

// refuses checks that nobody without the right to write gets a shell: a reader, an admin who isn't an editor, a key that may
// only view.
func (f *terminalFixture) refuses(when string) {
	f.t.Helper()
	before := f.row()
	for who, token := range map[string]string{"a reader": f.viewerTok, "an admin": f.adminTok, "a view-only key": f.viewOnlyKey()} {
		for _, query := range []string{"", "?pid=100", "?tag=x"} {
			c := f.dial(token, query)
			out, ctrls := readShellUntil(f.t, c, "", 5*time.Second)
			if len(ctrls) != 1 || ctrls[0].Type != "error" || ctrls[0].Code != "read_only" || !strings.Contains(ctrls[0].Message, "can edit this thread") || out != "" {
				f.t.Errorf("%s, %s %q: %q %+v", when, who, query, out, ctrls)
			}
		}
	}
	if after := f.row(); after.State != before.State || after.UseCount != before.UseCount {
		f.t.Errorf("%s: it is %s with %d uses, was %s with %d", when, after.State, after.UseCount, before.State, before.UseCount)
	}
}

func (f *terminalFixture) row() db.CloudSandboxRow {
	f.t.Helper()
	r, err := f.store.GetCloudSandbox(f.ctx, f.box.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *terminalFixture) sleep() {
	f.t.Helper()
	if _, err := f.srv.cloud.Pause(f.ctx, f.box.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, protocol.CloudEndRequest); err != nil {
		f.t.Fatal(err)
	}
	if r := f.row(); r.State != protocol.CloudSandboxPaused {
		f.t.Fatalf("it is %s", r.State)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

// Only a click starts or wakes a sandbox for a terminal. A page that is only loaded connects by itself, and wakes nothing.
func TestTerminalWakesOnlyByAClick(t *testing.T) {
	f := newTerminalFixture(t)
	for _, source := range []string{"", "auto"} {
		if code, why := f.wake(source); code != http.StatusConflict || why != "nothing_to_open" {
			t.Fatalf("source %q started one: %d %s", source, code, why)
		}
	}
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("a click: %d %s", code, why)
	}
	if f.row().SettingsVersion != 1 {
		t.Fatal("a new sandbox has no mark")
	}
	f.sleep()
	if _, m := f.open(f.creatorTok, ""); m.Type != "error" || m.Code != "sandbox_sleeping" {
		t.Errorf("a loaded page got %+v", m)
	}
	if code, _ := f.wake("auto"); code != http.StatusConflict {
		t.Errorf("a loaded page: %d", code)
	}
	if r := f.row(); r.State != protocol.CloudSandboxPaused || f.agents.shell(0) != nil {
		t.Fatalf("a loaded page woke it: %s", r.State)
	}
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("a click: %d %s", code, why)
	}
	if _, m := f.open(f.creatorTok, "?cwd=/workspace/app"); m.Type != "ready" || f.agents.shell(0).spec.Cwd != "/workspace/app" {
		t.Errorf("after a click: %+v", m)
	}
	if r := f.row(); r.SettingsVersion != 1 || r.State != protocol.CloudSandboxRunning {
		t.Errorf("after the wake: %s, mark %v", r.State, r.SettingsVersion)
	}
}

// A sandbox without the mark gets no terminal, whatever its state is, and nothing wakes it for one.
func TestNoTerminalWithoutTheMark(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE cloud_sandboxes SET settings_version = 0 WHERE id = $1`, f.box.ID); err != nil {
		t.Fatal(err)
	}
	refused := func(state protocol.CloudSandboxState) {
		t.Helper()
		if _, m := f.open(f.creatorTok, ""); m.Type != "error" || m.Code != "no_terminal" || m.Message != sandbox.ErrNoTerminalHere.Error() {
			t.Errorf("%s: %+v", state, m)
		}
		if code, why := f.wake("manual"); code != http.StatusConflict || why != "no_terminal" {
			t.Errorf("%s, a click: %d %s", state, code, why)
		}
		if _, err := f.srv.cloud.StartPTY(f.ctx, f.row(), sandbox.PTYSpec{}); !errors.Is(err, sandbox.ErrNoTerminalHere) {
			t.Errorf("%s, past the page: %v", state, err)
		}
		if r := f.row(); r.State != state || f.agents.shell(0) != nil || f.connects.Load() != 0 {
			t.Errorf("it is %s, want %s, and it was woken %d times", r.State, state, f.connects.Load())
		}
	}
	refused(protocol.CloudSandboxRunning)
	f.sleep()
	refused(protocol.CloudSandboxPaused)
}

// The provider put it to sleep, and nobody here knows it yet. A page that connects doesn't wake it, with a new shell or for an
// earlier one.
func TestTerminalLeavesASleepingProviderAlone(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	ref := f.row().ProviderRef
	if _, _, err := f.driver.Pause(f.ctx, sandbox.CallMeta{RequestID: "nap"}, ref); err != nil || f.row().State != protocol.CloudSandboxRunning {
		t.Fatalf("%v, it is %s", err, f.row().State)
	}
	for _, query := range []string{"", "?pid=100", "?pid=999"} {
		f.open(f.creatorTok, query)
		if f.connects.Load() != 0 || f.driver.State(ref) != sandbox.ProviderPaused {
			t.Fatalf("%q woke it: %d calls, it is %s", query, f.connects.Load(), f.driver.State(ref))
		}
	}
}

// Where the sandbox user can become root, the agent's terminal isn't offered, and nobody gets one past the page.
func TestTerminalNeedsAUserWithoutRoot(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	f.canBeRoot.Store(true)
	if _, resp, err := dialShellWS(t, f.url, "/ws/cloud/sandboxes/"+f.box.ID+"/shell", f.creatorTok, f.teamWS.ID); err == nil || resp == nil || resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("a shell: %v %v", resp, err)
	}
	if _, err := f.srv.cloud.StartPTY(f.ctx, f.row(), sandbox.PTYSpec{}); !errors.Is(err, sandbox.ErrNoPTY) || f.agents.shell(0) != nil {
		t.Errorf("past the page: %v", err)
	}
	if code, _ := f.wake("manual"); code != http.StatusConflict {
		t.Errorf("a wake for nothing: %d", code)
	}
}

func TestTerminalOfAnOldAgent(t *testing.T) {
	f := newTerminalFixture(t)
	f.agents.old = true
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	if _, m := f.open(f.creatorTok, ""); m.Type != "error" || m.Code != "old_agent" || m.Message != sandbox.ErrOldAgent.Error() {
		t.Errorf("%+v", m)
	}
}

// The thread's editors share one shell. Who may only read gets nothing of it (TON-458).
func TestTerminalIsShared(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	f.refuses("before there is a shell")
	if f.agents.shell(0) != nil {
		t.Error("a reader opened a shell")
	}
	first, m := f.open(f.creatorTok, "")
	if m.Type != "ready" || m.Reattached || m.Message != "" {
		t.Fatalf("%+v", m)
	}
	sh := f.agents.shell(0)
	sh.events <- sandbox.PTYEvent{PID: sh.pid, Data: []byte("early output")}
	readShellUntil(t, first, "early output", 5*time.Second)
	f.refuses("while a shell is open")
	other := f.dial(f.editorTok, "?pid=100")
	if _, ctrls := readShellUntil(t, other, "early output", 5*time.Second); !ctrls[len(ctrls)-1].Reattached {
		t.Errorf("another editor: %+v", ctrls)
	}
	again := f.dial(f.creatorTok, "?pid=100")
	if _, ctrls := readShellUntil(t, again, "early output", 5*time.Second); !ctrls[len(ctrls)-1].Reattached {
		t.Errorf("the page loaded again: %+v", ctrls)
	}
	if err := first.WriteJSON(shellClientMsg{Type: "resize", Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	for c, text := range map[*websocket.Conn]string{other: "from-another", first: "from-the-first", again: "from-the-second"} {
		if err := c.WriteMessage(websocket.BinaryMessage, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "all of them write", func() bool {
		return strings.Contains(sh.read(), "from-another") && strings.Contains(sh.read(), "<resize>") && strings.Contains(sh.read(), "from-the-first") && strings.Contains(sh.read(), "from-the-second")
	})
	// It ends for everybody, and whoever asks for it again gets a new one and is told so.
	sh.events <- sandbox.PTYEvent{PID: sh.pid, Exited: true, Status: "idle_timeout"}
	if _, ctrls := readShellUntil(t, first, "", 5*time.Second); ctrls[len(ctrls)-1].Code != "idle_timeout" {
		t.Errorf("the idle end: %+v", ctrls)
	}
	_ = sh.Close()
	eventually(t, "the shell is forgotten", func() bool {
		_, err := f.srv.cloud.ConnectPTY(f.ctx, f.row(), 100, "")
		return errors.Is(err, sandbox.ErrNotFound)
	})
	if _, m := f.open(f.creatorTok, "?pid=100"); m.Type != "ready" || m.Reattached || m.Message != newShellNote || m.PID != 101 {
		t.Errorf("after the end: %+v", m)
	}
}

// Somebody who comes later sees the end of what was there, and no more than the last 64 KiB.
func TestTerminalReplaysTheEnd(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	first, m := f.open(f.creatorTok, "")
	if m.Type != "ready" {
		t.Fatalf("%+v", m)
	}
	sh := f.agents.shell(0)
	for _, part := range []string{"FIRST" + strings.Repeat("a", 32<<10), strings.Repeat("b", 32<<10), strings.Repeat("c", 32<<10) + "LAST"} {
		sh.events <- sandbox.PTYEvent{PID: sh.pid, Data: []byte(part)}
	}
	readShellUntil(t, first, "LAST", 5*time.Second)
	if out, _ := readShellUntil(t, f.dial(f.editorTok, "?pid=100"), "LAST", 5*time.Second); len(out) != 64<<10 || strings.Contains(out, "FIRST") {
		t.Errorf("%d bytes", len(out))
	}
}

// A paused sandbox stays asleep for a reader, and with a deleted thread nobody gets in: not its creator, and no admin.
func TestNoTerminalWithoutTheRightToWrite(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	if _, m := f.open(f.creatorTok, ""); m.Type != "ready" {
		t.Fatalf("%+v", m)
	}
	f.sleep()
	f.refuses("while it sleeps")
	if _, err := f.store.Pool().Exec(f.ctx, `DELETE FROM threads WHERE id = $1`, f.thread.ID); err != nil {
		t.Fatal(err)
	}
	for who, token := range map[string]string{"its creator": f.creatorTok, "an editor": f.editorTok, "an admin": f.adminTok} {
		c, resp, err := dialShellWS(t, f.url, "/ws/cloud/sandboxes/"+f.box.ID+"/shell?pid=100", token, f.teamWS.ID)
		if err == nil {
			_ = c.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
			t.Errorf("a deleted thread, %s: %v %v", who, resp, err)
		}
		if rec := f.do(token, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+f.box.ID+"/desktop/start", map[string]any{}); rec.Code != http.StatusNotFound {
			t.Errorf("a deleted thread, the desktop, %s: %d", who, rec.Code)
		}
	}
}

// Whoever loses the right to write is cut off with the next key, also when nothing told this server about it.
func TestTerminalAccessIsAskedForInput(t *testing.T) {
	f := newTerminalFixture(t)
	if code, why := f.wake("manual"); code != http.StatusOK {
		t.Fatalf("%d %s", code, why)
	}
	theirs, m := f.open(f.editorTok, "")
	if m.Type != "ready" || m.ReadOnly {
		t.Fatalf("the editor: %+v", m)
	}
	mine, m := f.open(f.creatorTok, "?pid=100")
	if !m.Reattached {
		t.Fatalf("the creator: %+v", m)
	}
	sh := f.agents.shell(0)
	_ = theirs.WriteMessage(websocket.BinaryMessage, []byte("before"))
	eventually(t, "the editor writes", func() bool { return strings.Contains(sh.read(), "before") })
	if err := f.store.RemoveWorkspaceMember(f.ctx, f.teamWS.ID, f.editor.ID, f.creator.ID); err != nil { // as another server does it
		t.Fatal(err)
	}
	time.Sleep(inputAccessFor + 100*time.Millisecond)
	_ = theirs.WriteMessage(websocket.BinaryMessage, []byte("AFTER"))
	_ = theirs.SetReadDeadline(time.Now().Add(5 * time.Second))
	var err error
	for err == nil {
		_, _, err = theirs.ReadMessage()
	}
	if !websocket.IsCloseError(err, realtime.CloseAccessRevoked) {
		t.Errorf("closed with %v", err)
	}
	_ = mine.WriteMessage(websocket.BinaryMessage, []byte("mine"))
	eventually(t, "the others go on", func() bool { return strings.Contains(sh.read(), "mine") })
	if strings.Contains(sh.read(), "AFTER") {
		t.Error("input after the access was gone")
	}
}
