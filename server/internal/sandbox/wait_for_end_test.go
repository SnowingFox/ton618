package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// lastPlace has a person whose only place is taken by a paused, saved sandbox past its date. sweep is another server that
// cleans up, and hook is its provider.
func lastPlace(t *testing.T) (e *env, sweep *sandbox.Service, hook *passHookDriver, r db.CloudSandboxRow, start func() (*sandbox.Started, error)) {
	t.Helper()
	ctx := context.Background()
	e = newEnv(t, func(c *sandbox.Config) { longLived(c); c.MaxKeptPerson, c.CircuitAfter = 1, 100 }, "a")
	e.svc.SetWorkSaver(proven)
	start = func() (*sandbox.Started, error) {
		return e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, OwnerUserID: "ada", ThreadID: e.thread.ID, TurnID: "trn_next"})
	}
	st, err := start()
	if err != nil {
		t.Fatal(err)
	}
	r = e.use(st)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	if r = e.get(r.ID); r.State != protocol.CloudSandboxPaused || r.SaveOutcome != db.CloudSaveSaved {
		t.Fatalf("setup: %s, %q", r.State, r.SaveOutcome)
	}
	e.setDate(r.ID, "-1 day")
	sweep, hook = e.sweeper(e.store)
	sweep.SetWorkSaver(proven)
	return e, sweep, hook, r, start
}

// A message and the clean-up at the same moment, and the message comes first: it goes on in the old disk, the date starts
// new, and the decision of the clean-up from before holds no more.
func TestAMessageBeforeTheCleanUpKeepsTheDisk(t *testing.T) {
	ctx := context.Background()
	e, sweep, hook, r, start := lastPlace(t)
	// The clean-up has read the row and is about to decide.
	hook.afterInfo = func() {
		st, err := start()
		if err != nil || st.Row.ID != r.ID {
			t.Errorf("the message got %+v, %v, want the old sandbox", st, err)
			return
		}
		if _, err := e.svc.HoldChecked(ctx, st, "trn_next", "trn_next"); err != nil {
			t.Error(err)
		}
	}
	sweep.Reconcile(ctx)
	if got := e.get(r.ID); got.UseCount != r.UseCount+1 || !got.KeepUntil.After(time.Now()) {
		t.Fatalf("%d uses, date %v", got.UseCount, got.KeepUntil)
	}
	e.assertWorking(sweep, hook, r.ID)
}

// The clean-up comes first, and its provider gives no clear answer. The message waits without an error, the old disk is
// not used any more and still holds its place. When the answer is there, the message starts once, in a fresh sandbox.
func TestAMessageDuringTheCleanUpWaits(t *testing.T) {
	ctx := context.Background()
	lost := &sandbox.ProviderError{Op: "kill", Message: "timed out", Kind: sandbox.ErrRetryable}
	for name, deletes := range map[string]bool{"the answer is lost, the disk is gone": true, "nothing happened": false} {
		t.Run(name, func(t *testing.T) {
			e, sweep, hook, r, start := lastPlace(t)
			d := e.drivers[r.ServiceID]
			var once sync.Once
			hook.onKill = func(del func()) error {
				if deletes {
					once.Do(del)
				}
				return lost
			}
			sweep.Reconcile(ctx)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilling || got.EndPermit != db.CloudPermitDate {
				t.Fatalf("the clean-up holds %s, permit %q", got.State, got.EndPermit)
			}
			// The message's own server gets no answer either, for a while.
			var mine *passHookDriver
			e.svc, mine = e.sweeper(e.store)
			var answers atomic.Bool
			mine.onKill = func(del func()) error {
				if !answers.Load() {
					return lost
				}
				del()
				return nil
			}
			before := len(d.Refs())
			got := make(chan *sandbox.Started, 1)
			go func() {
				st, err := start()
				if err != nil {
					t.Errorf("the message = %v, want no error", err)
				}
				got <- st
			}()
			select {
			case st := <-got:
				t.Fatalf("the message did not wait: %+v", st)
			case <-time.After(700 * time.Millisecond):
			}
			if n := len(d.Refs()); n != before || e.get(r.ID).State != protocol.CloudSandboxKilling {
				t.Fatalf("while it waits: %d disks, want %d, and the old one %s", n, before, e.get(r.ID).State)
			}
			answers.Store(true)
			var st *sandbox.Started
			select {
			case st = <-got:
			case <-time.After(15 * time.Second):
				t.Fatal("it never started")
			}
			if st == nil || st.Row.ID == r.ID {
				t.Fatalf("the message got %+v, want a fresh sandbox", st)
			}
			if old := e.get(r.ID); old.State != protocol.CloudSandboxKilled || old.UseCount != r.UseCount || old.EndReason != protocol.CloudEndRetention {
				t.Fatalf("the old one = %s (%s), %d uses", old.State, old.EndReason, old.UseCount)
			}
			rows, _, err := e.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: e.thread.ID, Limit: 10})
			if err != nil || len(rows) != 2 || len(d.Refs()) != 1 {
				t.Fatalf("%d rows and %d disks, %v, want the old row, the new one, and one disk", len(rows), len(d.Refs()), err)
			}
		})
	}
}

// The sweep finds out that the provider has nothing any more: that settles a lost answer, and no work was lost.
func TestReconcileSettlesALostDeletion(t *testing.T) {
	ctx := context.Background()
	e, sweep, hook, r, start := lastPlace(t)
	hook.onKill = func(del func()) error {
		del()
		return &sandbox.ProviderError{Op: "kill", Message: "timed out", Kind: sandbox.ErrRetryable}
	}
	sweep.Reconcile(ctx)
	hook.onKill = nil
	sweep.Reconcile(ctx)
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxKilled || got.EndReason != protocol.CloudEndRetention || e.svc.View(got).WorkLost {
		t.Fatalf("sandbox %s (%s), work lost %v", got.State, got.EndReason, e.svc.View(got).WorkLost)
	}
	if st, err := start(); err != nil || st.Row.ID == r.ID {
		t.Fatalf("the next message got %+v, %v", st, err)
	}
}

// A connection test takes its place at the service before the provider hears of it. Without an answer it keeps it, and the
// sweep ends what is left. Nobody works in it, so nobody is asked.
func TestConnectionTestReservesItsPlace(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.MaxKeptService, c.CircuitAfter = 1, 100 }, "a")
	var hook *passHookDriver
	e.svc, hook = e.sweeper(e.store)
	hook.isolated = true
	views, _ := e.svc.ServiceViews(ctx)
	id := views[0].ID
	d := e.drivers[id]
	d.FailNext("create", &sandbox.ProviderError{Op: "create", Message: "timed out", Kind: sandbox.ErrRetryable})
	if out, err := e.svc.TestService(ctx, id); err != nil || out.OK {
		t.Fatalf("a test without an answer = %+v, %v", out, err)
	}
	rows, _, err := e.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{Kind: "test", ServiceID: id, Limit: 10})
	if err != nil || len(rows) != 1 || rows[0].State != protocol.CloudSandboxCreating {
		t.Fatalf("its place = %+v, %v", rows, err)
	}
	t.Cleanup(func() { e.sql(`DELETE FROM cloud_sandboxes WHERE service_id = $1`, id) })
	if _, err := e.ensure(); gateCode(err) != protocol.CloudErrFull {
		t.Fatalf("a start beside it = %v, want the service full", err)
	}
	// It was made after all.
	d.Inject("probe", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.sandbox": rows[0].ID, "ton618.kind": "test"})
	e.sql(`UPDATE cloud_sandboxes SET updated_at = NOW() - INTERVAL '1 hour', requested_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, rows[0].ID)
	passes(e.svc, 4)
	if got := e.get(rows[0].ID); got.State != protocol.CloudSandboxKilled || got.EndPermit != db.CloudPermitUnused || d.State("probe") != "" {
		t.Fatalf("after the sweep: %s, permit %q, provider %q", got.State, got.EndPermit, d.State("probe"))
	}
	if _, err := e.ensure(); err != nil {
		t.Fatalf("a start after it = %v", err)
	}
}

// A connection test is refused at a full service, before the provider hears of it (TH-2784).
func TestConnectionTestCountsInTheLimit(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.MaxKeptService = 1 }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	d := &probeDriver{}
	var id string
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerBaseURL: "http://sandbox-test.invalid", ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			f, ok := e.drivers[row.ID]
			if !ok {
				return nil, errors.New("another test's service")
			}
			d.Driver, id = f, row.ID
			return d, nil
		}}})
	defer svc.Stop()
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	if id == "" || st.Row.ServiceID != id {
		t.Fatalf("wrong service %s", id)
	}
	out, err := svc.TestService(ctx, id)
	if err != nil || d.starts.Load() != 0 || out.OK {
		t.Errorf("test on full service got %+v, %v, %d provider creates", out, err, d.starts.Load())
	}
}

// An older server left a used sandbox 'killing' without a permit. That says nothing about the disk, so a message doesn't
// lose it: the disk is looked at, kept, and the message goes on in it.
func TestAMessageRescuesASandboxThatEndsWithoutAPermit(t *testing.T) {
	e, d, r := newUsedEnv(t, sandbox.IdlePause, proven)
	e.sql(`UPDATE cloud_sandboxes SET use_count = 0, state = 'killing' WHERE id = $1`, r.ID)
	e.sql(`UPDATE cloud_sandboxes SET use_count = 1 WHERE id = $1`, r.ID)
	st, err := e.ensure()
	if err != nil || st.Row.ID != r.ID || d.State(r.ProviderRef) != sandbox.ProviderRunning {
		t.Fatalf("the message got %+v, %v, provider %q, want the old sandbox", st, err, d.State(r.ProviderRef))
	}
}

// A person ends a sandbox on one server while another one wakes it, and the answer to the deletion is lost. The other one
// hears that the provider has nothing. That was their decision, so nothing is reported as lost.
func TestAnEndDuringAWakeIsNoLostWork(t *testing.T) {
	ctx := context.Background()
	e, _, r := newUsedEnv(t, sandbox.IdlePause, proven)
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	other, ending := e.sweeper(e.store)
	ending.onKill = func(del func()) error {
		del()
		return &sandbox.ProviderError{Op: "kill", Message: "timed out", Kind: sandbox.ErrRetryable}
	}
	waker, waking := e.sweeper(e.store)
	waking.onConnect = func() {
		_, _ = other.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk(), NoSave: true}, person, protocol.CloudEndRequest)
	}
	if _, err := waker.Resume(ctx, r.ID, person); err == nil {
		t.Fatal("it was woken")
	}
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxKilled || got.EndReason != protocol.CloudEndRequest || got.EndPermit != db.CloudPermitPerson || e.svc.View(got).WorkLost {
		t.Fatalf("sandbox %s (%s), permit %q, work lost %v", got.State, got.EndReason, got.EndPermit, e.svc.View(got).WorkLost)
	}
}
