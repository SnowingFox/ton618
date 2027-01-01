package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ledger "github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// payer is a Billing whose answers a test sets.
type payer struct {
	mu      sync.Mutex
	refuse  string // the code, "" = it admits
	free    bool
	freeErr error
	asked   int
}

func (p *payer) set(fn func(*payer)) { p.mu.Lock(); fn(p); p.mu.Unlock() }

func (p *payer) AdmitSandbox(context.Context, string, string) (bool, string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked++
	return p.refuse == "", p.refuse, "no: " + p.refuse
}
func (p *payer) RecordSandboxUsage(context.Context, sandbox.SandboxUsage) error { return nil }
func (p *payer) OnFreeTime(context.Context, string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.free, p.freeErr
}

// ender records whose turns were ended.
type ender struct{ got chan sandbox.RunLimit }

func (e ender) EndTurns(_ string, limit sandbox.RunLimit) {
	select {
	case e.got <- limit:
	default:
	}
}

type runEnv struct {
	*env
	elapsed atomic.Int64
	base    time.Time
	ended   chan sandbox.RunLimit
}

func (e *runEnv) now() time.Time { return e.base.Add(time.Duration(e.elapsed.Load())) }

// awayFromMonthEnd is now, or 12 hours earlier on the last day of a month (UTC): free minutes start again with the month, and
// a run of some hours must not cross into it.
func awayFromMonthEnd(now time.Time) time.Time {
	if now.Add(12*time.Hour).Month() != now.Month() {
		return now.Add(-12 * time.Hour)
	}
	return now
}

// newRunEnv is newEnv with a clock that the test moves, the public settings and another Billing.
func newRunEnv(t *testing.T, bill func(*runEnv) sandbox.Billing) *runEnv {
	t.Helper()
	e := &runEnv{base: awayFromMonthEnd(time.Now().UTC().Truncate(time.Microsecond)), ended: make(chan sandbox.RunLimit, 1)}
	e.env = newEnv(t, func(c *sandbox.Config) {
		c.IdleAfter, c.PausedRetention = 5*time.Minute, 7*24*time.Hour
		c.TurnLeaseTTL, c.TurnLeaseHeartbeat = 3*time.Minute, 20*time.Millisecond
		c.MaxRun, c.MaxKeptPerson = 24*time.Hour, 2
		c.Person = sandbox.PersonLimits{Running: 1, FreeMinutes: 1200, FreeMaxRun: 2 * time.Hour}
		c.Sizes, c.DefaultSize = []sandbox.Size{{ID: "small", Label: "Small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}}, "small"
	}, "a")
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Clock: e.now,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if d := e.drivers[r.ID]; d != nil {
				return d, nil
			}
			return nil, errors.New("not a test service")
		}},
		Billing: bill(e), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes"})
	if err := e.svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.svc.SetWorkSaver(proven)
	e.svc.SetTurnEnder(ender{e.ended})
	return e
}

func (e *runEnv) start(turnID string) (*sandbox.Started, error) {
	return e.svc.Ensure(context.Background(), sandbox.StartRequest{WorkspaceID: e.ws, OwnerUserID: "usr-" + e.ws, ThreadID: e.thread.ID, TurnID: turnID, Kind: protocol.CloudSandboxKindThread})
}

func (e *runEnv) turn(turnID string) (*sandbox.Started, func(context.Context)) {
	e.t.Helper()
	st, err := e.start(turnID)
	if err != nil {
		e.t.Fatal(err)
	}
	release, err := e.svc.HoldChecked(context.Background(), st, turnID, turnID)
	if err != nil {
		e.t.Fatal(err)
	}
	return st, release
}

// wantEnded waits for a few heartbeats.
func (e *runEnv) wantEnded(when string, want *sandbox.RunLimit) {
	e.t.Helper()
	limit := 300 * time.Millisecond // nothing may come
	if want != nil {
		limit = 30 * time.Second // it has to come, on a busy computer too
	}
	select {
	case got := <-e.ended:
		if want == nil || got != *want {
			e.t.Fatalf("%s: turns ended for %+v, want %+v", when, got, want)
		}
	case <-time.After(limit):
		if want != nil {
			e.t.Fatalf("%s: the turn goes on", when)
		}
	}
}

// A person's free time ends while a turn runs: the turn finishes, and the next one is refused although the sandbox still
// runs (TH-2784).
func TestNoNewTurnAfterFreeTime(t *testing.T) {
	ctx := context.Background()
	var l *ledger.Ledger
	e := newRunEnv(t, func(e *runEnv) sandbox.Billing {
		l = ledger.NewLedger(e.store, ledger.Options{Now: e.now})
		l.SetCloudFree(10)
		return ledger.NewCloudBilling(l)
	})
	user := "usr-" + e.ws
	t.Cleanup(func() { e.sql(`DELETE FROM cloud_free_use WHERE user_id = $1`, user) })
	st, release := e.turn("trn_first")
	e.elapsed.Store(int64(10 * time.Minute)) // 20 of the 10
	e.svc.Reconcile(ctx)
	if got := e.get(st.Row.ID); got.State != protocol.CloudSandboxRunning || got.BusyHolder != "trn_first" {
		t.Fatalf("the turn that runs was stopped: %s, holder %q", got.State, got.BusyHolder)
	}
	release(ctx)
	if free, err := l.CloudFree(ctx, user); err != nil || free.Left != 0 {
		t.Fatalf("free time left: %+v %v", free, err)
	}
	_, err := e.start("trn_second")
	if code, _ := codeAndText(err); code != protocol.CloudErrOutOfCredits {
		t.Fatalf("a new turn without free time: %v", err)
	}
	if got := e.get(st.Row.ID); got.State != protocol.CloudSandboxRunning || got.BusyHolder != "" {
		t.Errorf("sandbox %s, holder %q", got.State, got.BusyHolder)
	}
}

// Every turn asks billing, also one that joins a sandbox that another turn holds. A refusal says nothing against the
// sandbox, not even when billing itself is away.
func TestEveryNewTurnAsksBilling(t *testing.T) {
	p := &payer{}
	e := newRunEnv(t, func(*runEnv) sandbox.Billing { return p })
	st, release := e.turn("trn_main")
	defer release(context.Background())
	for _, code := range []string{protocol.CloudErrOutOfCredits, protocol.CloudErrUnavailable} {
		p.set(func(p *payer) { p.refuse = code })
		_, err := e.start("trn_side")
		if got, _ := codeAndText(err); got != code {
			t.Errorf("a side turn while billing says %s: %v", code, err)
		}
		if got := e.get(st.Row.ID); got.State != protocol.CloudSandboxRunning || got.BusyHolder != "trn_main" || !e.svc.Busy(st.Row.ID) {
			t.Errorf("%s: the turn that runs lost its sandbox: %s, holder %q", code, got.State, got.BusyHolder)
		}
	}
	p.set(func(p *payer) { p.refuse, p.asked = "", 0 })
	if again, err := e.start("trn_side"); err != nil || again.Row.ID != st.Row.ID || !again.Reused {
		t.Fatalf("a side turn: %+v %v", again, err)
	}
	if p.asked != 1 {
		t.Errorf("billing was asked %d times", p.asked)
	}
	// Billing is away while nobody ever used the sandbox: it is not thrown away for that.
	fresh := newRunEnv(t, func(*runEnv) sandbox.Billing { return p })
	unused, err := fresh.start("trn_first")
	if err != nil {
		t.Fatal(err)
	}
	p.set(func(p *payer) { p.refuse = protocol.CloudErrUnavailable })
	if _, err := fresh.start("trn_second"); err == nil {
		t.Fatal("a turn without an answer from billing")
	}
	if got := fresh.get(unused.Row.ID); got.State != protocol.CloudSandboxRunning {
		t.Errorf("the sandbox is %s (%s)", got.State, got.EndReason)
	}
}

// On free time a sandbox runs for at most 2 hours without a pause, for others for 24.
func TestLongestRun(t *testing.T) {
	ctx := context.Background()
	free, all := &sandbox.RunLimit{Max: 2 * time.Hour, Free: true}, &sandbox.RunLimit{Max: 24 * time.Hour}
	for name, tc := range map[string]struct {
		pay     func(*payer)
		early   time.Duration // the turn goes on
		at      time.Duration
		want    *sandbox.RunLimit
		waiting bool // the turn doesn't end by itself
	}{
		"free time":                  {pay: func(p *payer) { p.free = true }, early: 2*time.Hour - time.Second, at: 2 * time.Hour, want: free},
		"free time, turn never ends": {pay: func(p *payer) { p.free = true }, early: time.Hour, at: 2 * time.Hour, want: free, waiting: true},
		"a plan":                     {pay: func(*payer) {}, early: 23 * time.Hour, at: 24 * time.Hour, want: all},
		"billing can't say it":       {pay: func(p *payer) { p.free, p.freeErr = true, errors.New("away") }, early: 3 * time.Hour, at: 24 * time.Hour, want: all},
	} {
		t.Run(name, func(t *testing.T) {
			p := &payer{}
			tc.pay(p)
			e := newRunEnv(t, func(*runEnv) sandbox.Billing { return p })
			st, release := e.turn("trn_long")
			id, d := st.Row.ID, e.drivers[st.Row.ServiceID]
			e.elapsed.Store(int64(tc.early))
			e.svc.Reconcile(ctx)
			e.wantEnded("before the limit", nil)
			e.elapsed.Store(int64(tc.at) + int64(time.Second))
			e.wantEnded("at the limit", tc.want)
			e.svc.Reconcile(ctx)
			if got := e.get(id); got.State != protocol.CloudSandboxRunning || got.BusyHolder != "trn_long" {
				t.Fatalf("the turn had no time to end: %s, holder %q", got.State, got.BusyHolder)
			}
			if tc.waiting {
				e.elapsed.Add(int64(5 * time.Minute))
			} else {
				release(ctx)
			}
			got := e.get(id)
			for i := 0; i < 50 && got.State == protocol.CloudSandboxRunning; i++ { // a heartbeat during the save puts it off to the next pass
				e.svc.Reconcile(ctx)
				got = e.get(id)
			}
			if got.State != protocol.CloudSandboxPaused || d.State(got.ProviderRef) != sandbox.ProviderPaused {
				t.Fatalf("sandbox %s, provider %q", got.State, d.State(got.ProviderRef))
			}
			release(ctx)
			// The next message wakes the same one, and the clock starts again.
			next, release := e.turn("trn_next")
			defer release(ctx)
			if next.Row.ID != id || !next.Resumed {
				t.Errorf("the next turn: sandbox %s, resumed %v", next.Row.ID, next.Resumed)
			}
			select { // a heartbeat of the old turn may have been under way
			case <-e.ended:
			default:
			}
			e.wantEnded("after the pause", nil)
		})
	}
}

// A message that comes when the limit is reached waits for the turn that is ending, and gets a sandbox with a new clock.
func TestTurnAfterTheLongestRun(t *testing.T) {
	ctx := context.Background()
	p := &payer{free: true}
	e := newRunEnv(t, func(*runEnv) sandbox.Billing { return p })
	st, release := e.turn("trn_long")
	e.elapsed.Store(int64(2*time.Hour + time.Second))
	e.wantEnded("at the limit", &sandbox.RunLimit{Max: 2 * time.Hour, Free: true})
	type started struct {
		st  *sandbox.Started
		err error
	}
	got := make(chan started, 1)
	go func() {
		st, err := e.start("trn_next")
		got <- started{st, err}
	}()
	select {
	case r := <-got:
		t.Fatalf("it did not wait for the turn that is ending: %+v", r)
	case <-time.After(400 * time.Millisecond):
	}
	release(ctx)
	select {
	case r := <-got:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.st.Row.ID != st.Row.ID || !r.st.Resumed || !r.st.Row.LastRunningAt.Equal(e.now()) {
			t.Errorf("sandbox %s, resumed %v, running since %v", r.st.Row.ID, r.st.Resumed, r.st.Row.LastRunningAt)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it still waits")
	}
	if n := e.svc.ConfigView(ctx, e.ws).Limits.MaxRunSeconds; n != 7200 {
		t.Errorf("people read %d seconds", n)
	}
}

// The pause before a new turn meters the time that ran until then. When that was the last free minute, the turn doesn't
// start and the sandbox stays paused (TH-2784).
func TestNoWakeAfterThePauseSpentTheLastMinute(t *testing.T) {
	ctx := context.Background()
	var l *ledger.Ledger
	var cb *ledger.CloudBilling
	e := newRunEnv(t, func(e *runEnv) sandbox.Billing {
		l = ledger.NewLedger(e.store, ledger.Options{Now: e.now})
		l.SetCloudFree(1200)
		cb = ledger.NewCloudBilling(l)
		return cb
	})
	user := "usr-" + e.ws
	t.Cleanup(func() { e.sql(`DELETE FROM cloud_free_use WHERE user_id = $1`, user) })
	if err := cb.RecordSandboxUsage(ctx, sandbox.SandboxUsage{WorkspaceID: e.ws, OwnerUserID: user, SandboxID: "prior-" + e.ws, ThreadID: e.thread.ID,
		Seconds: 8 * 3600, VCPU: 2, MemoryMB: 4096, From: e.base.Add(-8 * time.Hour), To: e.base}); err != nil {
		t.Fatal(err)
	}
	st, release := e.turn("trn_first")
	e.elapsed.Store(int64(2*time.Hour - 30*time.Second))
	e.svc.Reconcile(ctx)
	e.elapsed.Store(int64(2*time.Hour - 5*time.Second))
	release(ctx)
	if free, err := l.CloudFree(ctx, user); err != nil || free.Left != 1 {
		t.Fatalf("before the pause: %+v %v", free, err)
	}
	e.elapsed.Store(int64(2 * time.Hour))
	runs := e.get(st.Row.ID).ExecutionSeq
	e.sql(`UPDATE cloud_sandboxes SET save_outcome = 'saved', save_use = use_count, save_until = NOW() WHERE id = $1`, st.Row.ID) // it ran on after a save
	for _, turn := range []string{"trn_next", "trn_again"} {
		_, err := e.start(turn)
		if code, _ := codeAndText(err); code != protocol.CloudErrOutOfCredits {
			t.Errorf("%s: %v", turn, err)
		}
		if got := e.get(st.Row.ID); got.State != protocol.CloudSandboxPaused || got.ExecutionSeq != runs || e.drivers[got.ServiceID].State(got.ProviderRef) != sandbox.ProviderPaused {
			t.Errorf("%s: sandbox %s, run %d, before %d", turn, got.State, got.ExecutionSeq, runs)
		}
	}
	if got := e.get(st.Row.ID); got.SaveOutcome != db.CloudSaveNoResult { // no save came before this pause (TON-451)
		t.Errorf("the old result %q still counts", got.SaveOutcome)
	}
}
