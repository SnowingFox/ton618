package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// oneBoxHost answers the real E2B driver for one sandbox, like our own service.
type oneBoxHost struct {
	mu                    sync.Mutex
	ref, state            string
	started, paused       time.Time
	lookFails             bool // the first look at it
	quiet                 bool // it says nothing about the sandbox once it was asked for a pause
	connect               func(h *oneBoxHost, w http.ResponseWriter)
	looks, starts, pauses int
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
		if h.looks++; h.looks == 1 && h.lookFails {
			time.Sleep(1250 * time.Millisecond)
			w.WriteHeader(503)
			return
		}
		if h.quiet && h.pauses > 0 {
			w.WriteHeader(503)
			return
		}
		at := ""
		if h.state == "paused" {
			at = fmt.Sprintf(`,"pauseMode":"filesystem","pausedAt":%q`, h.paused.UTC().Format(time.RFC3339Nano))
		}
		fmt.Fprintf(w, `{"sandboxID":%q,"state":%q,"startedAt":%q%s}`, h.ref, h.state, h.started.UTC().Format(time.RFC3339Nano), at)
	case "/v2" + path + "/connect":
		h.starts++
		h.connect(h, w)
	case path + "/pause":
		if h.pauses++; h.state == "paused" {
			w.WriteHeader(409)
			return
		}
		h.state, h.paused = "paused", time.Now()
	default:
		if strings.HasPrefix(r.URL.Path, "/templates/") {
			fmt.Fprint(w, "{}")
			return
		}
		http.NotFound(w, r)
	}
}

// A start for a copy that fails costs nothing, unless the provider itself says that the sandbox ran, and then only that time.
// The first two cases are by TH-2784, from the review of #459.
func TestAFailedStartForACopyCostsOnlyWhatRan(t *testing.T) {
	refuse := func(status int, body string) func(*oneBoxHost, http.ResponseWriter) {
		return func(_ *oneBoxHost, w http.ResponseWriter) {
			time.Sleep(1250 * time.Millisecond)
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}
	}
	for name, tc := range map[string]struct {
		host           *oneBoxHost
		starts, pauses int
		ran            bool
		stopped        bool // somebody needs the sandbox during the start
	}{
		"no room":                        {&oneBoxHost{state: "paused", connect: refuse(503, `{"error_code":"sandbox_capacity_unavailable","reason":"memory"}`)}, 1, 0, false, false},
		"the look before it fails":       {&oneBoxHost{state: "paused", lookFails: true}, 0, 0, false, false},
		"refused, and nobody knows more": {&oneBoxHost{state: "paused", connect: refuse(500, `{}`)}, 1, 1, false, false},
		"it ran, and the answer is lost": {&oneBoxHost{state: "paused", connect: func(h *oneBoxHost, w http.ResponseWriter) {
			h.state, h.started = "running", time.Now()
			refuse(500, `{}`)(h, w)
		}}, 1, 1, true, false},
		"it ran, and nobody knew since when it ran before": {&oneBoxHost{state: "paused", connect: func(h *oneBoxHost, w http.ResponseWriter) {
			h.state, h.started = "running", time.Now()
			refuse(500, `{}`)(h, w)
		}}, 1, 1, true, false},
		"stopped while it starts": {&oneBoxHost{state: "paused", connect: func(_ *oneBoxHost, w http.ResponseWriter) {
			time.Sleep(2500 * time.Millisecond) // the copy looks every second whether it is still wanted
			w.WriteHeader(500)
		}}, 1, 1, false, true},
		"somebody else has started it": {&oneBoxHost{state: "running"}, 0, 1, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e, c, r := newCopyEnv(t)
			h := tc.host
			h.ref, h.started, h.paused = r.ProviderRef, time.Now().Add(-6*time.Hour), *r.PausedAt
			srv := httptest.NewServer(h)
			defer srv.Close()
			driver, err := e2b.New(e2b.Config{APIURL: srv.URL, APIKey: "test-only", Template: "base", HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			if driver.Check(ctx, sandbox.CallMeta{}); !driver.Capabilities().CleanStart {
				t.Fatal("setup: it needs a clean start")
			}
			svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != r.ServiceID {
						return nil, errors.New("not this test's service")
					}
					return driver, nil
				}}})
			if err := svc.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			svc.SetDiskCopier(c)
			if tc.stopped {
				answer := h.connect
				h.connect = func(h *oneBoxHost, w http.ResponseWriter) {
					if _, err := e.store.StopCloudCopies(ctx, r.ID); err != nil {
						t.Error(err)
					}
					answer(h, w)
				}
			}
			if strings.Contains(name, "nobody knew") { // a wake before the pause got no answer
				e.sql(`UPDATE cloud_sandboxes SET metered_unknown = TRUE WHERE id = $1`, r.ID)
			}
			before, cost := e.billed(r.ID)
			svc.CopyDisks(ctx)
			first := e.get(r.ID)
			svc.Reconcile(ctx)
			got := e.get(r.ID)
			if h.starts != tc.starts || h.pauses != tc.pauses || h.state != "paused" || c.begun.Load() != 0 || first.State != protocol.CloudSandboxPaused || first.OpOpen || got.State != protocol.CloudSandboxPaused {
				t.Fatalf("%d starts, %d pauses, provider %s, %d copies begun, sandbox %s then %s", h.starts, h.pauses, h.state, c.begun.Load(), first.State, got.State)
			}
			if s, err := e.store.GetCloudService(ctx, r.ServiceID); err != nil || tc.stopped && (s.ConsecutiveFailures != 0 || hasEvent(e.events(r.ID), protocol.CloudEventCopyFailed, nil)) {
				t.Errorf("a stopped start counts as a failure: %d of the service, %v", s.ConsecutiveFailures, err)
			}
			after, price := e.billed(r.ID)
			if seconds := after - before; got.RunSeconds-r.RunSeconds != seconds || (seconds > 0) != tc.ran || (price > cost) != tc.ran || seconds > 5 {
				t.Errorf("%d seconds on the row, %d billed for %d micros, want some: %v", got.RunSeconds-r.RunSeconds, seconds, price-cost, tc.ran)
			}
		})
	}
}

// The provider says nothing until the reconciler asks. Then its own times decide too, and the time that it needed for the
// start is free (TH-2784, second review of #459).
func TestTheReconcilerSettlesTheStartOfACopy(t *testing.T) {
	for name, ran := range map[string]bool{"it ran": true, "it never ran": false} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e, c, r := newCopyEnv(t)
			h := &oneBoxHost{ref: r.ProviderRef, state: "paused", quiet: true, started: time.Now().Add(-6 * time.Hour), paused: *r.PausedAt}
			h.connect = func(h *oneBoxHost, w http.ResponseWriter) {
				time.Sleep(2100 * time.Millisecond)
				if ran {
					h.state, h.started = "running", time.Now()
					time.Sleep(1150 * time.Millisecond)
				}
				w.WriteHeader(502)
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			driver, err := e2b.New(e2b.Config{APIURL: srv.URL, APIKey: "test-only", Template: "base", HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			driver.Check(ctx, sandbox.CallMeta{})
			svc := e.serves(func(*fake.Driver) sandbox.Driver { return driver })
			svc.SetDiskCopier(c)
			before, _ := e.billed(r.ID)
			svc.CopyDisks(ctx)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxResuming || h.starts != 1 || h.pauses != 1 {
				t.Fatalf("setup: %s, %d starts, %d pauses", got.State, h.starts, h.pauses)
			}
			h.mu.Lock()
			h.quiet = false
			h.mu.Unlock()
			svc.Reconcile(ctx)
			got := e.get(r.ID)
			after, _ := e.billed(r.ID)
			if want := map[bool]int64{true: 1}[ran]; got.State != protocol.CloudSandboxPaused || after-before != want || got.RunSeconds-r.RunSeconds != want {
				t.Errorf("%s, %d seconds were billed and %d are on the row, want %d", got.State, after-before, got.RunSeconds-r.RunSeconds, want)
			}
		})
	}
}

// The last pause of a copy has no answer, so it can still come. A turn that needs the sandbox settles that first (TH-2784).
func TestATurnAfterTheLostPauseOfACopy(t *testing.T) {
	ctx := context.Background()
	for name, lost := range map[string]int{"one answer is lost": 1, "the next one too": 2} {
		t.Run(name, func(t *testing.T) {
			e, c, r := newCopyEnv(t)
			svc, h := e.sweeper(e.store)
			svc.SetDiskCopier(c)
			d := e.drivers[r.ServiceID]
			h.pauseAnswer = noAnswer
			svc.CopyDisks(ctx)
			if left := e.get(r.ID); !left.CopyLeft() || c.begun.Load() != 1 || len(e.copies(r.ID)) != 0 || d.State(r.ProviderRef) != sandbox.ProviderRunning {
				t.Fatalf("setup: %+v", left)
			}
			other, seen := e.sweeper(e.store)
			if lost > 1 {
				seen.pauseAnswer = noAnswer
			}
			before := sandbox.ProviderState("no start")
			seen.onConnect = func() { before = d.State(r.ProviderRef) }
			st, err := other.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "turn-after-copy"})
			if err != nil {
				t.Fatal(err)
			}
			if before != sandbox.ProviderPaused || st.Row.ID != r.ID || e.get(r.ID).CopyOp != 0 {
				t.Errorf("the turn started it while it was %s; mark %d", before, e.get(r.ID).CopyOp)
			}
		})
	}
}

// A claim that runs out while its server waits for the row is lost, whatever the time was when it began to wait (TH-2784).
func TestTheClaimOfACopyRunsOutWhileItWaits(t *testing.T) {
	for _, op := range []string{"last", "keep"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			e, _, r := newCopyEnv(t)
			out, err := e.store.AdmitCloudCopy(ctx, r, db.CloudServiceAdmission{ServiceID: r.ServiceID}, db.CloudLimits{})
			if err != nil || out.RefusedCode != "" {
				t.Fatal(err, out.RefusedCode)
			}
			call := e.store.LastClaimOfCopy
			if op == "keep" {
				call = e.store.KeepCloudCopy
			}
			if ours, err := call(ctx, r.ID, out.Row.OpSeq); err != nil || !ours {
				t.Fatalf("while it holds: %v, %v", ours, err)
			}
			e.sql(`UPDATE cloud_sandboxes SET op_until = clock_timestamp() + INTERVAL '1.5 seconds' WHERE id = $1`, r.ID)
			tx, err := e.store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			var pid int
			if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, r.ID).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			type answer struct {
				ours bool
				err  error
			}
			done := make(chan answer, 1)
			go func() { ours, err := call(ctx, r.ID, out.Row.OpSeq); done <- answer{ours, err} }()
			waited := false
			for open := true; open; time.Sleep(20 * time.Millisecond) {
				var waits bool
				if err := e.store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))), op_until > clock_timestamp() FROM cloud_sandboxes WHERE id = $2`, pid, r.ID).Scan(&waits, &open); err != nil {
					t.Fatal(err)
				}
				waited = waited || waits && open
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if a := <-done; a.err != nil || a.ours || !waited {
				t.Errorf("it waited: %v; still ours: %v, %v", waited, a.ours, a.err)
			}
		})
	}
}
