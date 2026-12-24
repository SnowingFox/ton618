package sandbox_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// hookSaver runs during, once, while a save looks at the work.
type hookSaver struct {
	*countingSaver
	during func()
}

func (s *hookSaver) SaveWork(ctx context.Context, st *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	if f := s.during; f != nil {
		s.during = nil
		f()
	}
	return s.countingSaver.SaveWork(ctx, st, thread)
}

// savedAndAsleep has a used sandbox whose work was saved before it went to sleep.
func savedAndAsleep(t *testing.T) (*env, *countingSaver, db.CloudSandboxRow) {
	t.Helper()
	e, sv, r := savedAt(t, false)
	return e, sv, r
}

// savedAt is savedAndAsleep, or runsOn: the provider refused the pause after the save, so the result went at once.
func savedAt(t *testing.T, runsOn bool) (*env, *countingSaver, db.CloudSandboxRow) {
	t.Helper()
	want := protocol.CloudSandboxPaused
	e, sv := newEnv(t, sevenDays, "a"), &countingSaver{}
	sv.works()
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	if runsOn {
		e.drivers[r.ServiceID].FailNext("pause", errors.New("too many paused"))
		want = protocol.CloudSandboxRunning
	}
	e.idle(r.ID)
	e.svc.Reconcile(context.Background())
	if r = e.get(r.ID); r.State != want || (r.SaveOutcome == db.CloudSaveSaved) == runsOn {
		t.Fatalf("sandbox %s, %q", r.State, r.SaveOutcome)
	}
	return e, sv, r
}

func (e *env) wake(id string) {
	e.t.Helper()
	if _, err := e.svc.Resume(context.Background(), id, person); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) pauseByHand(id string) {
	e.t.Helper()
	if _, err := e.svc.Pause(context.Background(), id, person, "user"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) pauseByProvider(r db.CloudSandboxRow) {
	e.t.Helper()
	if _, _, err := e.drivers[r.ServiceID].Pause(context.Background(), sandbox.CallMeta{}, r.ProviderRef); err != nil {
		e.t.Fatal(err)
	}
	e.svc.Reconcile(context.Background())
}

// A program goes on after a wake, and an app writes when somebody uses its preview (TON-451). Neither is a use. The date
// stays, but the sandbox ends only after another save.
func TestWorkAfterASaveIsSavedBeforeTheEnd(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		runsOn bool
		change func(e *env, r db.CloudSandboxRow)
	}{
		"woken, paused by hand":             {false, func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByHand(r.ID) }},
		"woken, paused by the provider":     {false, func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByProvider(r) }},
		"it ran on, paused by hand":         {true, func(e *env, r db.CloudSandboxRow) { e.pauseByHand(r.ID) }},
		"it ran on, paused by the provider": {true, func(e *env, r db.CloudSandboxRow) { e.pauseByProvider(r) }},
		"woken, and the answer is lost": {false, func(e *env, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("connect", errors.New("no answer"))
			if _, err := e.svc.Resume(ctx, r.ID, person); err == nil {
				e.t.Fatal("the wake worked")
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAt(t, tc.runsOn)
			saves := sv.count()
			tc.change(e, r)
			got := e.get(r.ID)
			if got.SaveOutcome != db.CloudSaveNoResult || got.UseCount != r.UseCount || !got.KeepUntil.Equal(*r.KeepUntil) {
				t.Fatalf("the result is %q, use %d, date %v, want none, %d and %v", got.SaveOutcome, got.UseCount, got.KeepUntil, r.UseCount, r.KeepUntil)
			}
			e.setDate(r.ID, "-1 day")
			passes(e.svc, 4)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() <= saves {
				t.Errorf("after its date: %s, %d more saves", got.State, sv.count()-saves)
			}
		})
	}
}

// It runs with a result that counts, and then it sleeps without another save: the provider paused it, or a server died
// during its pause and nobody knows how long it ran on.
func TestAPauseThatNoSaveCameBefore(t *testing.T) {
	ctx := context.Background()
	for name, sleep := range map[string]func(e *env, r db.CloudSandboxRow){
		"by the provider": func(e *env, r db.CloudSandboxRow) { e.pauseByProvider(r) },
		"left by a server that died": func(e *env, r db.CloudSandboxRow) {
			e.sql(`UPDATE cloud_sandboxes SET state = 'pausing', op_seq = op_seq + 1, op_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
			e.svc.Reconcile(ctx)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAndAsleep(t)
			e.wake(r.ID)
			e.sql(`UPDATE cloud_sandboxes SET save_outcome = 'saved', save_use = use_count, save_until = NOW() WHERE id = $1`, r.ID)
			sleep(e, r)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.SaveOutcome != db.CloudSaveNoResult {
				t.Fatalf("%s, %q, want it asleep without a result", got.State, got.SaveOutcome)
			}
			saves := sv.count()
			e.setDate(r.ID, "-1 day")
			passes(e.svc, 4)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() <= saves {
				t.Errorf("after its date: %s, %d more saves", got.State, sv.count()-saves)
			}
		})
	}
}

// Nothing in the sandbox has changed since its save, but the remote can have lost the branch. So its date ends it only right
// after another save (TON-467).
func TestAnOldResultPermitsNoEndByDate(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil func(e *env, sv *countingSaver)
		ends  bool
		saves int
	}{
		"all is still there": {func(*env, *countingSaver) {}, true, 1},
		"the branch is gone": {func(_ *env, sv *countingSaver) {
			sv.saved = sandbox.SavedWork{Branch: "own", Doubt: "the branch is gone"}
		}, false, 1},
		"no answer":         {func(_ *env, sv *countingSaver) { sv.err = errors.New("the host is away") }, false, 1},
		"it can't be woken": {func(e *env, _ *countingSaver) { e.bill.deny = true }, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAndAsleep(t)
			sv.mu.Lock()
			tc.spoil(e, sv)
			sv.mu.Unlock()
			saves := sv.count()
			e.setDate(r.ID, "-1 day")
			passes(e.svc, 4)
			got, disk := e.get(r.ID), e.drivers[r.ServiceID].State(r.ProviderRef)
			if ended := got.State == protocol.CloudSandboxKilled && disk == ""; ended != tc.ends || sv.count() != saves+tc.saves || !tc.ends && (got.EndPermit != "" || disk != sandbox.ProviderPaused) {
				t.Errorf("%s, permit %q, disk %q, %d more saves", got.State, got.EndPermit, disk, sv.count()-saves)
			}
		})
	}
}

// Somebody uses a preview while a save looks at the work: the save says nothing about what the app writes then.
func TestAChangeDuringASaveTakesItsResult(t *testing.T) {
	ctx := context.Background()
	e, sv, r := savedAndAsleep(t)
	e.wake(r.ID)
	hook := &hookSaver{countingSaver: sv, during: func() {
		if err := e.svc.MayChange(ctx, e.get(r.ID)); err != nil {
			t.Error(err)
		}
	}}
	e.svc.SetWorkSaver(hook)
	saves := sv.count()
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	got := e.get(r.ID)
	if sv.count() == saves || hook.during != nil {
		t.Fatal("no save ran")
	}
	if got.SaveOutcome == db.CloudSaveSaved && sv.count() == saves+1 {
		t.Fatalf("one save, and it counts although the work changed: %s", got.State)
	}
	e.setDate(r.ID, "-1 day")
	passes(e.svc, 4)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.SaveOutcome != db.CloudSaveSaved {
		t.Errorf("after its date: %s, %q", got.State, got.SaveOutcome)
	}
}

// The person was warned, the last save said the same, and then a program went on after a wake. The old warning covers
// only the old reason. Without anything new it still counts, however often the server itself looks.
func TestAWarningCoversOnlyWhatItNamed(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		now  error
		ends bool
	}{
		"the same reason": {errNoAccount, true},
		"another file":    {sandbox.SecretsInCommits([]string{".env"}), false},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, d, r := newFailingSaves(t, errNoAccount)
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
			e.knownForDays(r.ID)
			e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 minute' WHERE id = $1`, r.ID) // looked again after the 72 hours
			warned := e.get(r.ID).WarnedAt
			sv.mu.Lock()
			sv.err = tc.now
			sv.mu.Unlock()
			e.wake(r.ID)
			e.pauseByHand(r.ID)
			if got := e.get(r.ID); got.SaveOutcome != db.CloudSaveNoResult || got.WarnedAt == nil || !got.WarnedAt.Equal(*warned) {
				t.Fatalf("after the wake: %q, warned %v, want no result and %v", got.SaveOutcome, got.WarnedAt, warned)
			}
			e.setDate(r.ID, "-20 days")
			passes(e.svc, 5)
			got := e.get(r.ID)
			if ended := got.State == protocol.CloudSandboxKilled; ended != tc.ends || (d.State(r.ProviderRef) == "") != tc.ends {
				t.Errorf("%s, outcome %q, warned %v, want an end: %v", got.State, got.SaveOutcome, got.WarnedAt, tc.ends)
			}
			if !tc.ends && got.WarnedAt != nil {
				t.Error("the new reason counts as warned")
			}
		})
	}
}

// Whatever an older server stored: nothing ends on it before another save.
func TestResultsOfOlderServersAreCheckedFirst(t *testing.T) {
	ctx := context.Background()
	refused := func(e *env, r db.CloudSandboxRow, times int) {
		e.wake(r.ID)
		e.drivers[r.ServiceID].FailNext("pause", errors.New("too many paused"))
		for range times {
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
		}
	}
	for name, after := range map[string]func(e *env, r db.CloudSandboxRow){
		"asleep since its save": func(*env, db.CloudSandboxRow) {},
		"its pause was refused": func(e *env, r db.CloudSandboxRow) { refused(e, r, 1) },
		"paused later, after a refusal": func(e *env, r db.CloudSandboxRow) {
			refused(e, r, 2)
			e.sql(`UPDATE cloud_sandboxes s SET save_until = (SELECT MAX(at) FROM cloud_sandbox_events e WHERE e.sandbox_id = s.id AND e.type = 'pause_refused') - INTERVAL '1 millisecond' WHERE id = $1`, r.ID)
			e.sql(`DELETE FROM cloud_sandbox_events WHERE sandbox_id = $1 AND type IN ('resuming', 'resumed')`, r.ID)
		},
		"its pause had no answer": func(e *env, r db.CloudSandboxRow) {
			e.wake(r.ID)
			e.drivers[r.ServiceID].FailNext("pause", context.DeadlineExceeded)
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
		},
		"woken before its save": func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.idle(r.ID); e.svc.Reconcile(ctx) },
		"woken after its save":  func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByHand(r.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAndAsleep(t)
			after(e, r)
			e.sql(`UPDATE cloud_sandboxes SET save_outcome = 'saved' WHERE id = $1`, r.ID) // an older server left it
			e.setDate(r.ID, "-1 day")
			if e.get(r.ID).State == protocol.CloudSandboxRunning {
				e.idle(r.ID)
			}
			saves := sv.count()
			next := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{},
				Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if d, ok := e.drivers[row.ID]; ok {
						return d, nil
					}
					return nil, errors.New("not a test service")
				}}})
			next.SetWorkSaver(sv)
			if err := next.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			passes(next, 4)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() <= saves {
				t.Errorf("%s, %d more saves", got.State, sv.count()-saves)
			}
		})
	}
}

// The last save works, and then the pause does not (TH-2784): refused, or without an answer while the sandbox runs on. A
// program writes meanwhile, so that save doesn't count, and the sandbox is not woken for the next one again and again.
func TestAFailedPauseAfterTheLastSave(t *testing.T) {
	ctx := context.Background()
	for name, fail := range map[string]error{"refused": errors.New("too many paused"), "no answer": context.DeadlineExceeded} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAndAsleep(t)
			e.wake(r.ID)
			e.pauseByHand(r.ID)
			e.setDate(r.ID, "-1 minute")
			saves, runs := sv.count(), e.get(r.ID).ExecutionSeq
			e.drivers[r.ServiceID].FailNext("pause", fail)
			e.svc.Reconcile(ctx)
			if got := e.get(r.ID); got.SaveOutcome == db.CloudSaveSaved || got.State == protocol.CloudSandboxKilled || sv.count() != saves+1 {
				t.Fatalf("after the failed pause: %s, %q, %d saves", got.State, got.SaveOutcome, sv.count()-saves)
			}
			for range 6 {
				if got := e.get(r.ID); got.State == protocol.CloudSandboxRunning {
					e.idle(r.ID)
				}
				e.svc.Reconcile(ctx)
			}
			got := e.get(r.ID)
			if got.State == protocol.CloudSandboxKilled && sv.count() < saves+2 {
				t.Errorf("it ended on the save before the failed pause")
			}
			if woken := got.ExecutionSeq - runs; woken > 2 {
				t.Errorf("woken %d times", woken)
			}
			e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID) // the wait is over
			passes(e.svc, 4)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() < saves+2 {
				t.Errorf("in the end: %s, %d saves", got.State, sv.count()-saves)
			}
		})
	}
}

// An open preview polls while each last save runs, so none has a result. They wait like failed ones, and stop at ten.
func TestAPollingPreviewDoesNotWakeForEver(t *testing.T) {
	ctx := context.Background()
	e, sv, r := savedAndAsleep(t)
	e.wake(r.ID)
	e.pauseByHand(r.ID)
	e.setDate(r.ID, "-1 minute")
	before := e.get(r.ID)
	e.svc.SetWorkSaver(saverFunc(func() (sandbox.SavedWork, error) {
		_, _ = sv.SaveWork(ctx, nil, "")
		return sandbox.SavedWork{Complete: true}, e.svc.MayChange(ctx, before) // the row that the preview read may be old
	}))
	for n := 1; n <= 12; n++ {
		passes(e.svc, 3)
		got := e.get(r.ID)
		if woken := got.ExecutionSeq - before.ExecutionSeq; woken != min(n, 10) || got.State != protocol.CloudSandboxPaused || got.SaveOutcome != db.CloudSaveNoResult {
			t.Fatalf("round %d: woken %d times, %s, %q", n, woken, got.State, got.SaveOutcome)
		}
		e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
	}
	if !e.needsOperator(r.ID) {
		t.Error("no operator is asked")
	}
}

// Somebody pauses and wakes the sandbox while a save of the run before is still on its way: that save is too old.
func TestASaveOfAnEarlierRunDoesNotCount(t *testing.T) {
	e, sv, r := savedAndAsleep(t)
	e.wake(r.ID)
	saves := sv.count()
	hook := &hookSaver{countingSaver: sv, during: func() {
		e.pauseByHand(r.ID)
		e.wake(r.ID)
		e.pauseByHand(r.ID)
	}}
	e.svc.SetWorkSaver(hook)
	e.svc.EndThread(context.Background(), r.ThreadID, protocol.CloudEndMoved)
	if got := e.get(r.ID); hook.during != nil || got.SaveOutcome != db.CloudSaveNoResult {
		t.Fatalf("%s, %q", got.State, got.SaveOutcome)
	}
	e.setDate(r.ID, "-1 minute")
	passes(e.svc, 4)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() < saves+2 {
		t.Errorf("%s, %d saves", got.State, sv.count()-saves)
	}
}

// Somebody opens a preview while the sandbox is saved to make room for another one: it stays, and that save is old.
func TestAnOpenPreviewKeepsNoResult(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(4096))
	r, end := e.used("usr-a", "one")
	end()
	req := e.req("usr-a", "two")
	_, err := e.svc.Ensure(ctx, req)
	p := sandbox.FullPlace(err)
	if p == nil {
		t.Fatalf("there is room: %v", err)
	}
	w := e.svc.WaitForPlace(req, *p)
	defer w.Leave()
	var closed func()
	e.svc.SetWorkSaver(saverFunc(func() (sandbox.SavedWork, error) {
		closed = e.svc.Using(r.ID, time.Minute)
		return sandbox.SavedWork{Complete: true}, nil
	}))
	if w.MakeRoom(ctx) || closed == nil {
		t.Fatal("it was paused under the preview")
	}
	defer closed()
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.SaveOutcome != db.CloudSaveNoResult {
		t.Errorf("%s, %q", got.State, got.SaveOutcome)
	}
}
