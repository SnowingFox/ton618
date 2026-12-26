package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// oneBoxHost answers the real E2B driver for one sandbox, like our own service. The hooks run under its lock.
type oneBoxHost struct {
	mu              sync.Mutex
	ref, state      string
	started, paused time.Time
	connect, pause  func(h *oneBoxHost, w http.ResponseWriter) // nil: it works
	look            func(h *oneBoxHost, w http.ResponseWriter) (answered bool)
	starts, pauses  int
}

func (h *oneBoxHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	path := "/sandboxes/" + h.ref
	switch r.URL.Path {
	case "/health":
		fmt.Fprint(w, `{"keepsPaused":true,"capacity":{"diskFreePct":90}}`)
	case "/v2/sandboxes", "/sandboxes":
		fmt.Fprint(w, "[]")
	case path:
		if h.look != nil && h.look(h, w) {
			return
		}
		h.describe(w, true)
	case "/v2" + path + "/connect":
		if h.starts++; h.connect != nil {
			h.connect(h, w)
			return
		}
		h.run()
		fmt.Fprintf(w, `{"sandboxID":%q,"state":"running"}`, h.ref)
	case path + "/pause":
		if h.pauses++; h.pause != nil {
			h.pause(h, w)
			return
		}
		if h.state == "paused" {
			w.WriteHeader(409)
			return
		}
		h.sleep()
		w.WriteHeader(204)
	default:
		if strings.HasPrefix(r.URL.Path, "/templates/") || strings.HasSuffix(r.URL.Path, "/timeout") {
			fmt.Fprint(w, "{}")
			return
		}
		http.NotFound(w, r)
	}
}

func (h *oneBoxHost) run()   { h.state, h.started = "running", time.Now() }
func (h *oneBoxHost) sleep() { h.state, h.paused = "paused", time.Now() }

func (h *oneBoxHost) describe(w http.ResponseWriter, since bool) {
	at := ""
	if h.state == "paused" {
		if at = `,"pauseMode":"filesystem"`; since {
			at += fmt.Sprintf(`,"pausedAt":%q`, h.paused.UTC().Format(time.RFC3339Nano))
		}
	}
	fmt.Fprintf(w, `{"sandboxID":%q,"state":%q,"startedAt":%q%s}`, h.ref, h.state, h.started.UTC().Format(time.RFC3339Nano), at)
}

// ownRows is a database in which a pass finds only the sandboxes of one service. Without it, tests that run beside each other mark
// each other's sandboxes as unavailable, because every server here knows only its own service, and then no copy starts.
type ownRows struct {
	*db.DB
	service string
}

func (o ownRows) ListLiveCloudSandboxes(ctx context.Context) ([]db.CloudSandboxRow, error) {
	all, err := o.DB.ListLiveCloudSandboxes(ctx)
	return slices.DeleteFunc(all, func(r db.CloudSandboxRow) bool { return r.ServiceID != o.service }), err
}

// noAgent runs no command: a copy starts ton618's agent in the sandbox, and here is none.
type noAgent struct{ *e2b.Driver }

func (noAgent) Exec(context.Context, sandbox.CallMeta, sandbox.Conn, sandbox.ExecSpec) (sandbox.ExecResult, error) {
	return sandbox.ExecResult{}, nil
}

func (e *env) copySeconds(id string) (n int64) {
	e.t.Helper()
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT copy_seconds FROM cloud_sandboxes WHERE id = $1`, id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// Nobody asked for a copy, so nobody pays for one, whatever happens in it: no run time, no cost, no word to the billing. Our
// own cost is a number of its own (TH-74). The sandbox runs for more than a second wherever it runs at all.
func TestACopyCostsThePersonNothing(t *testing.T) {
	const ran = 1200 * time.Millisecond
	lost := func(h *oneBoxHost, w http.ResponseWriter) {
		h.run()
		time.Sleep(ran)
		w.WriteHeader(502)
	}
	refuse := func(status int, body string) func(*oneBoxHost, http.ResponseWriter) {
		return func(_ *oneBoxHost, w http.ResponseWriter) {
			time.Sleep(ran)
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}
	}
	afterPause := func(do func(h *oneBoxHost, w http.ResponseWriter) bool) func(*oneBoxHost, http.ResponseWriter) bool {
		return func(h *oneBoxHost, w http.ResponseWriter) bool { return h.pauses > 0 && do(h, w) }
	}
	for name, tc := range map[string]struct {
		host         *oneBoxHost
		during       func(e *env, h *oneBoxHost, r db.CloudSandboxRow) // while the files are copied
		before       string                                            // a change of the row before the copy
		copied, ours bool                                              // there is a copy; it cost us time
		state        protocol.CloudSandboxState                        // in the end, "" = paused
	}{
		"it works": {host: &oneBoxHost{}, copied: true, ours: true},
		"the look after the pause is slow": {host: &oneBoxHost{look: afterPause(func(*oneBoxHost, http.ResponseWriter) bool {
			time.Sleep(ran)
			return false
		})}, copied: true, ours: true},
		"the pause has no time": {host: &oneBoxHost{look: afterPause(func(h *oneBoxHost, w http.ResponseWriter) bool {
			h.describe(w, false)
			return true
		})}, copied: true, ours: true},
		"nobody knew since when it ran before": {host: &oneBoxHost{}, before: `metered_unknown = TRUE`, copied: true, ours: true},
		"it was metered long ago":              {host: &oneBoxHost{}, before: `metered_at = NOW() - INTERVAL '5 hours', last_running_at = NOW() - INTERVAL '6 hours'`, copied: true, ours: true},
		"no room for the start":                {host: &oneBoxHost{connect: refuse(503, `{"error_code":"sandbox_capacity_unavailable","reason":"memory"}`)}},
		"the look before the start fails": {host: &oneBoxHost{look: func(h *oneBoxHost, w http.ResponseWriter) bool {
			if h.pauses == 0 && h.starts == 0 {
				h.look = nil
				time.Sleep(ran)
				w.WriteHeader(503)
				return true
			}
			return false
		}}},
		"the start is refused without a clear answer": {host: &oneBoxHost{connect: refuse(500, `{}`)}, ours: true},
		"the answer to the start is lost":             {host: &oneBoxHost{connect: lost}, ours: true},
		"that, and the pause has no time": {host: &oneBoxHost{connect: lost, look: afterPause(func(h *oneBoxHost, w http.ResponseWriter) bool {
			h.describe(w, false)
			return true
		})}, ours: true},
		"that, and the service is away until the next pass": {host: &oneBoxHost{connect: lost, look: afterPause(func(h *oneBoxHost, w http.ResponseWriter) bool {
			w.WriteHeader(503)
			return true
		})}, ours: true},
		"the answer to the last pause is lost": {host: &oneBoxHost{pause: func(h *oneBoxHost, w http.ResponseWriter) {
			h.sleep()
			w.WriteHeader(502)
		}}, ours: true},
		"the last pause is refused": {host: &oneBoxHost{pause: refuse(400, `{"message":"no"}`)}, state: protocol.CloudSandboxRunning}, // its time is noted when it sleeps
		"somebody needs the sandbox": {host: &oneBoxHost{}, during: func(e *env, _ *oneBoxHost, r db.CloudSandboxRow) {
			if _, err := e.store.StopCloudCopies(context.Background(), r.ID); err != nil {
				e.t.Error(err)
			}
		}, ours: true},
		"its server is gone, and the provider pauses it": {host: &oneBoxHost{}, during: func(e *env, h *oneBoxHost, r db.CloudSandboxRow) {
			h.mu.Lock()
			h.sleep()
			h.mu.Unlock()
			e.expireOperation(r.ID)
			e.svc.Reconcile(context.Background())
		}, ours: true},
		"its thread is deleted": {host: &oneBoxHost{}, during: func(e *env, _ *oneBoxHost, r db.CloudSandboxRow) {
			gone, err := e.store.DeleteThreadTree(context.Background(), r.ThreadID, []db.CloudDiskUse{e.get(r.ID).Disk()})
			if err != nil {
				e.t.Error(err)
			}
			e.svc.EndDeletedThreads(context.Background(), gone.Sandboxes)
		}, ours: true, state: protocol.CloudSandboxKilled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each has passes of its own (ownRows)
			ctx := context.Background()
			e, c, r := newCopyEnv(t)
			h := tc.host
			h.ref, h.state, h.started, h.paused = r.ProviderRef, "paused", time.Now().Add(-6*time.Hour), *r.PausedAt
			srv := httptest.NewServer(h)
			defer srv.Close()
			driver, err := e2b.New(e2b.Config{APIURL: srv.URL, APIKey: "test-only", Template: "base", HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			if driver.Check(ctx, sandbox.CallMeta{}); !driver.Capabilities().CleanStart {
				t.Fatal("setup: it needs a clean start")
			}
			e.svc = sandbox.New(sandbox.Options{Store: ownRows{e.store, r.ServiceID}, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope(), ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != r.ServiceID {
						return nil, sandbox.ErrUnsupported
					}
					return noAgent{driver}, nil
				}}})
			if err := e.svc.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			e.svc.SetWorkSaver(proven)
			e.svc.SetDiskCopier(c)
			if tc.before != "" {
				e.sql(`UPDATE cloud_sandboxes SET `+tc.before+` WHERE id = $1`, r.ID)
			}
			c.during = func(ctx context.Context) error {
				time.Sleep(ran)
				if tc.during == nil {
					return nil
				}
				tc.during(e, h, r)
				select { // the copy looks every second whether it is still wanted
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
				return ctx.Err()
			}
			e.bill.mu.Lock()
			words := len(e.bill.usages)
			e.bill.mu.Unlock()
			before, told := e.get(r.ID), len(e.events(r.ID))

			e.svc.CopyDisks(ctx)
			copied := len(e.copies(r.ID)) == 1
			if tc.state == "" { // the service answers again, and passes settle what is open
				h.mu.Lock()
				h.look = nil
				h.mu.Unlock()
			}
			e.expireOperation(r.ID)
			for range 2 {
				e.svc.Reconcile(ctx)
			}
			if err := e.store.SettleCloudCopyRuns(ctx); err != nil {
				t.Fatal(err)
			}
			got, want := e.get(r.ID), tc.state
			if want == "" {
				want = protocol.CloudSandboxPaused
			}
			if got.State != want || copied != tc.copied {
				t.Fatalf("setup: sandbox %s, want %s; copied: %v; %d starts, %d pauses", got.State, want, copied, h.starts, h.pauses)
			}
			e.bill.mu.Lock()
			said := len(e.bill.usages) - words
			e.bill.mu.Unlock()
			if got.RunSeconds != before.RunSeconds || got.CostMicros != before.CostMicros || said != 0 {
				t.Errorf("the person has %d more seconds and %d more micros, and the billing heard of %d", got.RunSeconds-before.RunSeconds, got.CostMicros-before.CostMicros, said)
			}
			if ours := e.copySeconds(r.ID); (ours > 0) != tc.ours || ours > 60 {
				t.Errorf("our own number says %d seconds, want some: %v", ours, tc.ours)
			}
			for _, ev := range e.events(r.ID)[told:] {
				if ms, _ := ev.Data["run_ms"].(float64); ms > 0 {
					t.Errorf("the timeline says that it ran for %v ms (%s)", ms, ev.Type)
				}
			}
		})
	}
}

// A copy left the sandbox running, because its last pause was refused. Whoever uses it then pays from their own start on.
func TestWhoeverTakesASandboxOverPaysFromTheirOwnStart(t *testing.T) {
	ctx := context.Background()
	for name, take := range map[string]func(e *env, r db.CloudSandboxRow) error{
		"a turn": func(e *env, r db.CloudSandboxRow) error {
			st, err := e.ensure()
			if err == nil {
				_, err = e.svc.HoldChecked(ctx, st, "turn", "")
			}
			return err
		},
		"a turn that only holds it": func(e *env, r db.CloudSandboxRow) error {
			_, err := e.svc.HoldChecked(ctx, &sandbox.Started{Row: r}, "turn", "")
			return err
		},
		"somebody opens the thread": func(e *env, r db.CloudSandboxRow) error {
			_, err := e.svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}, person)
			return err
		},
		"a terminal": func(e *env, r db.CloudSandboxRow) error { return e.svc.Use(ctx, r.ID) },
		"a person saves it": func(e *env, r db.CloudSandboxRow) error {
			if _, err := e.store.UseCloudSandboxAlone(ctx, r.ID); !errors.Is(err, db.ErrCloudAwakeAfterCopy) {
				return fmt.Errorf("used without a place: %w", err)
			}
			if _, _, err := e.store.TakeOverCloudCopy(ctx, r.ID, db.CloudLimits{}); err != nil {
				return err
			}
			_, err := e.store.UseCloudSandboxAlone(ctx, r.ID)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, r := newCopyEnv(t)
			d := e.drivers[r.ServiceID]
			d.FailNext("pause", &sandbox.ProviderError{Op: "pause sandbox", Status: 400, Message: "no"}, &sandbox.ProviderError{Op: "pause sandbox", Status: 400, Message: "no"})
			e.svc.CopyDisks(ctx)
			e.expireOperation(r.ID)
			e.svc.Reconcile(ctx)
			left := e.get(r.ID)
			if left.State != protocol.CloudSandboxRunning || left.CopyOp == 0 {
				t.Fatalf("setup: %s, copy %d", left.State, left.CopyOp)
			}
			// It has run on for three hours, and nobody used it.
			e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '3 hours', last_running_at = NOW() - INTERVAL '3 hours', expires_at = NOW() + INTERVAL '1 hour' WHERE id = $1`, r.ID)
			if since, err := time.Parse(time.RFC3339, e.svc.View(e.get(r.ID)).MeteredAt); err != nil || time.Since(since) > time.Minute {
				t.Errorf("the clock in the app counts the time of the copy since %v: %v", since, err)
			}
			e.svc.Reconcile(ctx)
			before, _ := e.billed(r.ID)
			if err := take(e, e.get(r.ID)); err != nil {
				t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
			if after, _ := e.billed(r.ID); after-before > 30 {
				t.Errorf("%d seconds were billed for the time before", after-before)
			}
			if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.CopyOp != 0 || got.UseCount != r.UseCount && name == "somebody opens the thread" {
				t.Fatalf("%s, copy %d, use %d", got.State, got.CopyOp, got.UseCount)
			}
			e.sql(`UPDATE cloud_sandboxes SET metered_at = metered_at - INTERVAL '2 minutes' WHERE id = $1`, r.ID) // so long it runs now
			before, _ = e.billed(r.ID)
			e.svc.Reconcile(ctx)
			if after, _ := e.billed(r.ID); after-before < 119 || after-before > 150 {
				t.Errorf("%d seconds were billed for two minutes of their own", after-before)
			}
		})
	}
}

// A copy has run. Then a person's wake gets no answer, and it never reached the service, whose last run is still that of the
// copy. When the wake did get through, they pay for their own run only.
func TestALostWakeAfterACopy(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		started, paused time.Duration // from the wake on, as the service says
		want            int64
	}{
		"it never got through": {-10 * time.Minute, -5 * time.Minute, 0},
		"it got through":       {time.Minute, 3 * time.Minute, 120},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, r := newCopyEnv(t)
			e.copyOnce(r.ID)
			e.sql(`UPDATE cloud_sandboxes SET paused_at = NOW() - INTERVAL '1 hour', metered_at = NOW() - INTERVAL '1 hour', last_running_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, r.ID)
			e.drivers[r.ServiceID].FailNext("connect", noAnswer())
			if _, err := e.ensure(); err == nil {
				t.Fatal("setup: it woke up")
			}
			e.sql(`UPDATE cloud_sandboxes SET metered_at = metered_at - INTERVAL '4 minutes', paused_at = paused_at - INTERVAL '4 minutes' WHERE id = $1`, r.ID) // so long ago
			asked := time.Now().Add(-4 * time.Minute)
			svc := e.serves(func(d *fake.Driver) sandbox.Driver {
				return timedDriver{d, asked.Add(tc.started), asked.Add(tc.paused), false}
			})
			before, _ := e.billed(r.ID)
			told := len(e.events(r.ID))
			e.expireOperation(r.ID)
			svc.Reconcile(ctx)
			after, _ := e.billed(r.ID)
			got := e.get(r.ID)
			if billed := after - before; got.State != protocol.CloudSandboxPaused || billed < tc.want-1 || billed > tc.want {
				t.Errorf("%s, %d seconds were billed, want %d", got.State, billed, tc.want)
			}
			for _, ev := range e.events(r.ID)[told:] {
				if ms, _ := ev.Data["run_ms"].(float64); (ms > 0) != (tc.want > 0) {
					t.Errorf("the timeline says %v ms", ms)
				}
			}
		})
	}
}

// brokeBilling pays for nobody.
type brokeBilling struct{ sandbox.Billing }

func (brokeBilling) AdmitSandbox(context.Context, string, string) (bool, string, string) {
	return false, protocol.CloudErrOutOfCredits, "no credits"
}

// Who has no credits left still gets the copy: it costs them nothing.
func TestACopyNeedsNoCredits(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Billing: brokeBilling{e.bill}, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope(), ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d := e.drivers[row.ID]; d != nil {
				return d, nil
			}
			return nil, sandbox.ErrUnsupported
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetDiskCopier(c)
	svc.CopyDisks(ctx)
	if len(e.copies(r.ID)) != 1 {
		t.Error("no copy")
	}
}
