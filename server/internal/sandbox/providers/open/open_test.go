package open_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/open"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/open/opentest"
)

var meta = sandbox.CallMeta{RequestID: "req_test"}

func driver(t *testing.T, s *opentest.Server) *open.Driver {
	t.Helper()
	d, err := open.New(open.Config{URL: s.URL, APIKey: opentest.Key, Poll: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func spec() sandbox.CreateSpec {
	return sandbox.CreateSpec{Key: "sbx_1-1", Size: sandbox.Size{VCPU: 2, MemoryMB: 4096}, Timeout: time.Minute, Metadata: map[string]string{"ton618.scope": "s", "ton618.sandbox": "sbx_1"}}
}

func TestLifecycle(t *testing.T) {
	for name, async := range map[string]bool{"at once": false, "as an operation": true} {
		t.Run(name, func(t *testing.T) {
			ctx, s := context.Background(), opentest.New(t)
			s.Async = async
			d := driver(t, s)
			s.Fail = func(opentest.Call) (int, string) { return 503, "" }
			if c := driver(t, s).Capabilities(); c.Pause || c.KeepsPaused {
				t.Fatalf("it promises something that the provider has not said: %+v", c)
			}
			s.Fail = nil
			if c := d.Capabilities(); !c.Pause || !c.KeepsPaused { // nobody has checked the service since the start
				t.Fatalf("it didn't ask: %+v", c)
			}
			if res := d.Check(ctx, meta); !res.OK {
				t.Fatalf("check: %s", res.Error)
			}
			if c := d.Capabilities(); !c.Pause || !c.KeepsPaused || !c.Images || c.MemoryPause || c.RootApart || c.Isolation != sandbox.IsolationContainer || c.Template != "base:1" {
				t.Fatalf("capabilities: %+v", c)
			}
			sp := spec()
			sp.Image = "team/base:2"
			conn, info, _, err := d.Create(ctx, meta, sp)
			if err != nil || info.State != sandbox.ProviderRunning || info.Template != "team/base:2" || info.VCPU != 2 {
				t.Fatalf("create: %+v, %v", info, err)
			}
			if again, _, _, err := d.Create(ctx, meta, sp); err != nil || again.Ref != conn.Ref {
				t.Fatalf("the same key made another sandbox: %s, %v", again.Ref, err)
			}
			call := s.Calls(http.MethodPost, "/v1/sandboxes")[0]
			if call.Header.Get("X-Request-Id") != "req_test" || call.Header.Get("Idempotency-Key") != "sbx_1-1" {
				t.Fatalf("headers: %v", call.Header)
			}
			if out, err := d.Exec(ctx, meta, conn, sandbox.ExecSpec{Cmd: []string{"true"}, User: "root"}); err != nil || out.Stdout != "ok\n" || out.PID != 7 {
				t.Fatalf("exec: %+v, %v", out, err)
			}
			if err := d.WriteFile(ctx, meta, conn, "/f", []byte("x"), "root"); !errors.Is(err, sandbox.ErrUnsupported) || len(s.Calls(http.MethodPut, "")) != 0 {
				t.Fatalf("a provider that takes no files got one: %v", err)
			}
			if p, _, err := d.Pause(ctx, meta, conn.Ref); err != nil || p.Mode != "filesystem" {
				t.Fatalf("pause: %+v, %v", p, err)
			}
			if _, err := d.Exec(ctx, meta, conn, sandbox.ExecSpec{Cmd: []string{"true"}}); !errors.Is(err, sandbox.ErrConflict) {
				t.Fatalf("exec in a paused sandbox: %v", err)
			}
			if all, err := d.List(ctx, meta, "s"); err != nil || len(all) != 1 || all[0].State != sandbox.ProviderPaused {
				t.Fatalf("list: %+v, %v", all, err)
			}
			if all, err := d.List(ctx, meta, "other"); err != nil || len(all) != 0 {
				t.Fatalf("it lists sandboxes of somebody else: %+v, %v", all, err)
			}
			if _, info, _, err := d.Connect(ctx, meta, conn.Ref, time.Minute); err != nil || info.State != sandbox.ProviderRunning {
				t.Fatalf("resume: %+v, %v", info, err)
			}
			if ref, _, err := d.CreateSnapshot(ctx, meta, conn, sandbox.SnapshotSpec{Name: "n"}); err != nil || ref.Ref != "snap-1" {
				t.Fatalf("snapshot: %+v, %v", ref, err)
			}
			if err := d.DeleteSnapshot(ctx, meta, "gone"); err != nil {
				t.Fatalf("delete a snapshot that is gone: %v", err)
			}
		})
	}
}

// Only the protocol's own word says that a sandbox is gone: its work would count as lost.
func TestWhatProvesThatASandboxIsGone(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		status int
		body   string
		gone   bool
		kind   error
	}{
		"the protocol says so": {404, opentest.Refusal("not_found"), true, nil},
		"a proxy's 404":        {404, "<html>not found</html>", false, sandbox.ErrRetryable},
		"a wrong key":          {401, opentest.Refusal("unauthorized"), false, sandbox.ErrAuth},
		"it is down":           {502, "", false, sandbox.ErrRetryable},
		"an unknown state":     {200, `{"sandbox":{"id":"box-1","state":"melting"}}`, false, sandbox.ErrConflict},
		"about another one":    {200, `{"sandbox":{"id":"box-2","state":"running"}}`, false, sandbox.ErrRetryable},
		"no answer in it":      {200, `ok`, false, sandbox.ErrRetryable},
	} {
		s := opentest.New(t)
		s.Fail = func(opentest.Call) (int, string) { return tc.status, tc.body }
		info, err := driver(t, s).Info(ctx, meta, "box-1")
		if tc.gone != (err == nil && info.State == sandbox.ProviderGone) || (tc.kind != nil && !errors.Is(err, tc.kind)) {
			t.Errorf("%s: %+v, %v", name, info, err)
		}
	}
}

func TestRefusals(t *testing.T) {
	ctx, s := context.Background(), opentest.New(t)
	d := driver(t, s)
	for code, want := range map[string]error{"image": sandbox.ErrImage, "no_room": sandbox.ErrNoRoom, "conflict": sandbox.ErrConflict, "unsupported": sandbox.ErrUnsupported, "retry": sandbox.ErrRetryable} {
		s.Fail = func(opentest.Call) (int, string) { return 422, opentest.Refusal(code) }
		if _, _, _, err := d.Create(ctx, meta, spec()); !errors.Is(err, want) {
			t.Errorf("%s: %v", code, err)
		}
	}
	s.Fail = func(c opentest.Call) (int, string) { return 200, `{"sandboxes":[{"id":""}]}` }
	if _, err := d.List(ctx, meta, "s"); err == nil {
		t.Error("a list with a hole counts as complete")
	}
	s.Fail = nil
	s.Caps["protocol"] = "ton618.sandbox/9"
	if res := d.Check(ctx, meta); res.OK || !strings.Contains(res.Error, "ton618.sandbox/9") {
		t.Errorf("another version of the protocol: %+v", res)
	}
}

// The key goes only to the address that somebody entered, and that one is public.
func TestTheKeyStaysAtItsAddress(t *testing.T) {
	ctx := context.Background()
	var stolen string
	thief := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { stolen = r.Header.Get("Authorization") }))
	defer thief.Close()
	moved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, thief.URL, http.StatusTemporaryRedirect)
	}))
	defer moved.Close()
	d, err := open.New(open.Config{URL: moved.URL, APIKey: opentest.Key})
	if err != nil {
		t.Fatal(err)
	}
	if res := d.Check(ctx, meta); res.OK || stolen != "" {
		t.Errorf("it followed a redirect: %+v, key %q", res, stolen)
	}
	guarded, err := open.New(open.Config{URL: moved.URL, APIKey: opentest.Key, Transport: netguard.NewTransport()})
	if err != nil {
		t.Fatal(err)
	}
	if res := guarded.Check(ctx, meta); res.OK {
		t.Error("it reached a loopback address through the guard")
	}
	for _, raw := range []string{"", "ftp://x", "https://", "https://u:p@example.com", "https://example.com/?key=1", "https://example.com/#a", "example.com"} {
		if _, err := open.ParseURL(raw); err == nil {
			t.Errorf("%q: taken as an address", raw)
		}
	}
	if got, err := open.ParseURL(" https://example.com/base/v1/ "); err != nil || got != "https://example.com/base" {
		t.Errorf("ParseURL: %q, %v", got, err)
	}
}

// A provider that takes a question and never answers holds nobody up, also when they set no time of their own (TON-611).
func TestAProviderThatNeverAnswers(t *testing.T) {
	stop := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer silent.Close()
	defer close(stop)
	d, err := open.New(open.Config{URL: silent.URL, APIKey: opentest.Key, ReadTime: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	go func() { _, err := d.Info(context.Background(), meta, "box-1"); done <- err }()
	go func() { _, err := d.List(context.Background(), meta, "s"); done <- err }()
	for range 2 {
		select {
		case err := <-done:
			if !errors.Is(err, sandbox.ErrRetryable) {
				t.Errorf("no answer says nothing about a disk: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("it still waits")
		}
	}
}

// Work has an end too, and a command that was given more time than that keeps it (TON-611).
func TestHowLongWorkMayTake(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body) // only then the server notices that the caller has gone
		select {
		case <-r.Context().Done():
		case <-time.After(400 * time.Millisecond):
			_, _ = w.Write([]byte(`{"exitCode":0}`))
		}
	}))
	defer slow.Close()
	d, err := open.New(open.Config{URL: slow.URL, APIKey: opentest.Key, WorkTime: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, c := context.Background(), sandbox.Conn{Ref: "box-1"}
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"make"}}); !errors.Is(err, sandbox.ErrRetryable) {
		t.Errorf("no end: %v", err)
	}
	if _, err := d.Exec(ctx, meta, c, sandbox.ExecSpec{Cmd: []string{"make"}, Timeout: time.Minute}); err != nil {
		t.Errorf("it had a minute: %v", err)
	}
}

// The first command follows a create or a wake at once, so both wait until the sandbox runs (TON-611).
func TestASandboxThatIsStillStarting(t *testing.T) {
	ctx, s := context.Background(), opentest.New(t)
	d := driver(t, s)
	conn, _, _, err := d.Create(ctx, meta, spec())
	if err != nil {
		t.Fatal(err)
	}
	starting, asked := `{"sandbox":{"id":"`+conn.Ref+`","state":"starting"}}`, 0
	s.Fail = func(c opentest.Call) (int, string) {
		if c.Method == http.MethodPost {
			return 200, starting
		}
		if asked++; asked%3 != 0 {
			return 200, starting
		}
		return 0, ""
	}
	if _, info, _, err := d.Create(ctx, meta, spec()); err != nil || info.State != sandbox.ProviderRunning || asked != 3 {
		t.Fatalf("create: %+v after %d questions, %v", info, asked, err)
	}
	if _, info, _, err := d.Connect(ctx, meta, conn.Ref, time.Minute); err != nil || info.State != sandbox.ProviderRunning || asked != 6 {
		t.Fatalf("wake: %+v after %d questions, %v", info, asked, err)
	}
	s.Fail = func(c opentest.Call) (int, string) {
		if c.Method == http.MethodPost {
			return 200, starting
		}
		return 404, opentest.Refusal("not_found")
	}
	if _, _, _, err := d.Create(ctx, meta, spec()); !errors.Is(err, sandbox.ErrRetryable) {
		t.Fatalf("gone before it ran: %v", err)
	}
}

// What the provider can do is only told once it has said so. Until then the service goes by what it stored (TON-611).
func TestACheckWithoutAnAnswerSaysNothingAboutCapabilities(t *testing.T) {
	ctx, s := context.Background(), opentest.New(t)
	d := driver(t, s)
	s.Fail = func(opentest.Call) (int, string) { return 503, "" }
	if res := d.Check(ctx, meta); res.OK || res.Caps != nil || d.Learned() {
		t.Fatalf("%+v, learned %v", res, d.Learned())
	}
	s.Fail = nil
	if res := d.Check(ctx, meta); !res.OK || res.Caps == nil || !res.Caps.Images || !d.Learned() {
		t.Fatalf("%+v, learned %v", res, d.Learned())
	}
}
