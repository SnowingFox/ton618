package sandbox_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// A reconcile pass reads the live rows once, then works through them with slow provider calls, and
// lists the provider's sandboxes last. Whatever turns and people do meanwhile, the pass must not end
// a sandbox because of what its row said earlier (TON-362).

// passHookDriver runs a hook once at a chosen moment of a pass: before a provider Info call, after
// it answered, before the provider lists its sandboxes, or after it answered a pause.
type passHookDriver struct {
	*fake.Driver
	onInfo, afterInfo, onList, onConnect, afterPause func()
	// onKill replaces a deletion while it is set: it decides what happens and what the answer is.
	onKill func(del func()) error
	// pauseAnswer replaces the next pause: it decides what happens and what the answer is.
	pauseAnswer func() error
	noPause     bool // a provider without pause
	deletes     bool // a provider that does not confirm that it keeps paused sandboxes
	diskFree    *float64
	isolated    bool // a connection test starts a sandbox there
}

func once(fn *func()) {
	if f := *fn; f != nil {
		*fn = nil
		f()
	}
}

func (d *passHookDriver) Info(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Info, error) {
	once(&d.onInfo)
	info, err := d.Driver.Info(ctx, meta, ref)
	once(&d.afterInfo)
	return info, err
}

func (d *passHookDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Pause = c.Pause && !d.noPause
	c.KeepsPaused = c.KeepsPaused && !d.deletes
	if d.isolated {
		c.Isolation = sandbox.IsolationMicroVM
	}
	return c
}

func (d *passHookDriver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	res := d.Driver.Check(ctx, meta)
	res.DiskFree = d.diskFree
	return res
}

func (d *passHookDriver) Kill(ctx context.Context, meta sandbox.CallMeta, permit sandbox.EndPermit) (sandbox.CallResult, error) {
	if d.onKill != nil {
		return sandbox.CallResult{}, d.onKill(func() { _, _ = d.Driver.Kill(ctx, meta, permit) })
	}
	return d.Driver.Kill(ctx, meta, permit)
}

func (d *passHookDriver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	once(&d.onConnect)
	return d.Driver.Connect(ctx, meta, ref, timeout)
}

func (d *passHookDriver) List(ctx context.Context, meta sandbox.CallMeta, scope string) ([]sandbox.Info, error) {
	once(&d.onList)
	return d.Driver.List(ctx, meta, scope)
}

func (d *passHookDriver) Pause(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.PauseResult, sandbox.CallResult, error) {
	if answer := d.pauseAnswer; answer != nil {
		d.pauseAnswer = nil
		err := answer()
		return sandbox.PauseResult{Mode: "full"}, sandbox.CallResult{}, err
	}
	pr, res, err := d.Driver.Pause(ctx, meta, ref)
	once(&d.afterPause)
	return pr, res, err
}

// sweeper is a second service on e's database, provider and scope that only reconciles, so a test
// can start and end sandboxes through e.svc in the middle of its pass.
func (e *env) sweeper(store sandbox.Store) (*sandbox.Service, *passHookDriver) {
	e.t.Helper()
	hook := &passHookDriver{}
	cfg := e.cfg
	cfg.StuckAfter = time.Hour
	svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{},
		Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "http://test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			d, ok := e.drivers[row.ID]
			if !ok {
				return nil, errors.New("not a test service")
			}
			hook.Driver = d
			return hook, nil
		}}})
	if err := svc.LoadServices(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	return svc, hook
}

func longLived(c *sandbox.Config) {
	c.IdleAfter, c.TurnLeaseTTL, c.PausedRetention = time.Hour, time.Hour, time.Hour
}

// work starts (or resumes) the thread's sandbox and holds it for a turn.
func (e *env) work() *sandbox.Started {
	st, err := e.ensure()
	if err != nil {
		e.t.Errorf("ensure: %v", err)
		return nil
	}
	if _, err := e.svc.HoldChecked(context.Background(), st, "trn_active", "trn_active"); err != nil {
		e.t.Errorf("hold: %v", err)
	}
	return st
}

// assertWorking runs more passes and checks that the turn's sandbox is untouched.
func (e *env) assertWorking(sweep *sandbox.Service, hook *passHookDriver, id string) {
	e.t.Helper()
	if e.t.Failed() {
		e.t.FailNow()
	}
	for pass := 1; pass <= 3; pass++ {
		r := e.get(id)
		if got := hook.State(r.ProviderRef); r.State != protocol.CloudSandboxRunning || r.BusyHolder == "" || got != sandbox.ProviderRunning || !e.svc.Busy(id) {
			e.t.Fatalf("pass %d: a sandbox with a running turn was taken away: row %s (%s), busy %q, provider %q", pass, r.State, r.EndReason, r.BusyHolder, got)
		}
		sweep.Reconcile(context.Background())
	}
}

func (e *env) sql(q string, args ...any) {
	e.t.Helper()
	if _, err := e.store.Pool().Exec(context.Background(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func TestOrphanSweepSparesSandboxStartedDuringThePass(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	sweep, hook := e.sweeper(e.store)
	var st *sandbox.Started
	hook.onList = func() { st = e.work() } // after the pass read the rows
	sweep.Reconcile(ctx)
	if st == nil {
		t.FailNow()
	}
	e.assertWorking(sweep, hook, st.Row.ID)
}

// A create slower than StuckAfter is in the pass's rows as "creating", then finishes and takes a turn
// while the pass waits for another sandbox's provider.
func TestStuckCreateThatFinishedDuringThePassIsKept(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	other, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: "earlier", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), other.ID) })
	if _, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: other.ID}); err != nil {
		t.Fatal(err)
	}
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE cloud_sandboxes SET state = 'creating', updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, st.Row.ID)

	sweep, hook := e.sweeper(e.store)
	hook.onInfo = func() {
		if _, err := e.store.TransitionCloudSandbox(ctx, st.Row.ID, -1, protocol.CloudSandboxRunning, db.CloudSandboxPatch{}, nil); err != nil {
			t.Error(err)
		}
		e.work()
	}
	sweep.Reconcile(ctx)
	e.assertWorking(sweep, hook, st.Row.ID)
}

// Its paused retention is over in the pass's rows, but a turn resumed it meanwhile.
func TestRetentionKillSparesSandboxResumedDuringThePass(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction = sandbox.IdlePause }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "user"); err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE cloud_sandboxes SET paused_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, st.Row.ID)
	sweep, hook := e.sweeper(e.store)
	hook.onInfo = func() { e.work() }
	sweep.Reconcile(ctx)
	e.assertWorking(sweep, hook, st.Row.ID)
}

// The provider said "paused", then a turn woke it before the pass wrote that down.
func TestProviderPauseIsNotRecordedOverAResume(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	sweep, hook := e.sweeper(e.store)
	if _, _, err := hook.Pause(ctx, sandbox.CallMeta{}, st.Row.ProviderRef); err != nil {
		t.Fatal(err)
	}
	hook.afterInfo = func() { e.work() }
	sweep.Reconcile(ctx)
	e.assertWorking(sweep, hook, st.Row.ID)
}

// Its idle time (or longest run) is over in the pass's rows, but it isn't any more.
func TestIdleAndMaxRunKillsLookAgain(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		due       string
		meanwhile func(e *env, id string)
	}{
		"kept awake by a person": {`expires_at = NOW() - INTERVAL '1 minute'`, func(e *env, id string) {
			if _, err := e.svc.Extend(ctx, id, 60, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}); err != nil {
				t.Error(err)
			}
		}},
		"paused and resumed": {`last_running_at = NOW() - INTERVAL '25 hours'`, func(e *env, id string) {
			if _, err := e.svc.Pause(ctx, id, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "user"); err != nil {
				t.Error(err)
			}
			e.work()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, longLived, "a")
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			e.sql(`UPDATE cloud_sandboxes SET `+tc.due+` WHERE id = $1`, st.Row.ID)
			sweep, hook := e.sweeper(e.store)
			hook.onInfo = func() { tc.meanwhile(e, st.Row.ID) }
			sweep.Reconcile(ctx)
			if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxRunning || hook.State(r.ProviderRef) != sandbox.ProviderRunning {
				t.Fatalf("ended for what its row said before: %s (%s)", r.State, r.EndReason)
			}
		})
	}
}

// reconcileTwice is what it takes to remove an orphan.
func reconcileTwice(ctx context.Context, svc *sandbox.Service) {
	svc.Reconcile(ctx)
	svc.Reconcile(ctx)
}

// blindStore lists no live rows and can't read a single one: a database in trouble.
type blindStore struct{ sandbox.Store }

func (blindStore) ListLiveCloudSandboxes(context.Context) ([]db.CloudSandboxRow, error) {
	return nil, nil
}
func (blindStore) GetCloudSandbox(context.Context, string) (db.CloudSandboxRow, error) {
	return db.CloudSandboxRow{}, errors.New("connection reset by peer")
}

func TestOrphanSweepNeedsAReadableRow(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	sweep, hook := e.sweeper(blindStore{e.store})
	for pass := 1; pass <= 3; pass++ {
		sweep.Reconcile(ctx)
		if got := hook.State(st.Row.ProviderRef); got != sandbox.ProviderRunning {
			t.Fatalf("pass %d: killed without knowing whether its row is live (provider state %q)", pass, got)
		}
	}
}

// A real orphan goes, but only when two passes in a row found its row ended (or gone).
func TestOrphanSweepKillsOnTheSecondPassInARow(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	sweep, hook := e.sweeper(e.store)
	pass := func(what string, wantAlive bool) {
		t.Helper()
		sweep.Reconcile(ctx)
		for _, ref := range hook.Refs() {
			if !wantAlive {
				t.Fatalf("%s: orphan %s is still there", what, ref)
			}
		}
		if wantAlive && len(hook.Refs()) != 1 {
			t.Fatalf("%s: the sandbox was killed too early", what)
		}
	}
	// Created after the pass read the rows, and its row already ended: not even a first sighting.
	hook.onList = func() {
		st, err := e.ensure()
		if err != nil {
			t.Errorf("ensure: %v", err)
			return
		}
		if _, err := e.store.TransitionCloudSandbox(ctx, st.Row.ID, -1, protocol.CloudSandboxKilled, db.CloudSandboxPatch{}, nil); err != nil {
			t.Error(err)
		}
	}
	pass("created during the pass", true)
	pass("first sighting", true)
	hook.FailNext("list", errors.New("503"))
	pass("provider didn't answer", true)
	pass("first sighting again", true)
	pass("second in a row: it gets a row", true)
	pass("nobody used it, so it ends", false)
}

// A second sandbox of a live row: nobody knows whether something ran in it, so it is paused and gets a row of its own.
// The one the row lives in stays as it is.
func TestSecondSandboxOfALiveRowIsKept(t *testing.T) {
	e := newEnv(t, longLived, "a")
	st := e.work()
	sweep, hook := e.sweeper(e.store)
	hook.Inject("leftover", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.sandbox": st.Row.ID})
	passes(sweep, 3)
	if got := hook.State("leftover"); got != sandbox.ProviderPaused {
		t.Fatalf("the leftover is %q, want it paused and kept", got)
	}
	e.assertWorking(sweep, hook, st.Row.ID)
}

// A create still waiting for its provider owns what the provider lists for it, however old it is.
func TestOrphanSweepSparesCreateInFlight(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	sweep, hook := e.sweeper(e.store)
	views, _ := e.svc.ServiceViews(ctx)
	const id = "sbx_in_flight"
	t.Cleanup(func() { e.sql(`DELETE FROM cloud_sandboxes WHERE id = $1`, id) })
	e.sql(`INSERT INTO cloud_sandboxes (id, request_id, workspace_id, thread_id, kind, service_id, state, use_count, requested_at) VALUES ($1, $1, $2, $3, 'thread', $4, 'creating', 0, NOW() - INTERVAL '20 minutes')`,
		id, e.ws, e.thread.ID, views[0].ID)
	hook.Inject("in-flight", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.sandbox": id})
	reconcileTwice(ctx, sweep)
	if got := hook.State("in-flight"); got != sandbox.ProviderRunning {
		t.Fatalf("provider sandbox %q, want it kept for the create in flight", got)
	}
}

// setDate moves the date of a used sandbox, the way time would: through its last use, or its first failed save.
func (e *env) setDate(id, in string) {
	e.sql(`UPDATE cloud_sandboxes SET last_used_at = NOW() + $2::interval - keep_for WHERE id = $1`, id, in)
}

// warned is a person who was warned four days ago about what is not saved now.
func (e *env) warned(id string) {
	if ok, err := e.store.CloudPersonWarned(context.Background(), e.get(id).Disk()); err != nil || !ok {
		e.t.Fatalf("the warning did not count: %v", err)
	}
	e.sql(`UPDATE cloud_sandboxes SET warned_at = warned_at - INTERVAL '4 days' WHERE id = $1`, id)
}

// passes runs that many reconcile passes.
func passes(svc *sandbox.Service, n int) {
	for range n {
		svc.Reconcile(context.Background())
	}
}

// A disk without a row, of a kind that this version does not know, may be somebody's (TH-2784).
func TestADiskOfAnUnknownKindIsKept(t *testing.T) {
	e := newEnv(t, longLived, "a")
	sweep, hook := e.sweeper(e.store)
	hook.Inject("unknown-kind", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.sandbox": "no-local-row", "ton618.kind": "unrecognized"})
	passes(sweep, 4)
	if got := hook.State("unknown-kind"); got != sandbox.ProviderPaused {
		t.Fatalf("unrecognized disk is %q, want paused and kept for an operator", got)
	}
}
