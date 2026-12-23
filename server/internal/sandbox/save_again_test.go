package sandbox_test

import (
	"context"
	"errors"
	"testing"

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

// savedAt is savedAndAsleep, or runsOn: the provider refused the pause after the save.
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
	if r = e.get(r.ID); r.State != want || r.SaveOutcome != db.CloudSaveSaved {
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

// Without a wake nothing can have changed: the result counts, and nothing wakes the sandbox for another save.
func TestASleepingSandboxKeepsItsResult(t *testing.T) {
	e, sv, r := savedAndAsleep(t)
	saves, runs := sv.count(), r.ExecutionSeq
	e.setDate(r.ID, "-1 day")
	passes(e.svc, 3)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() != saves || got.ExecutionSeq != runs {
		t.Errorf("%s, %d more saves, woken %d times", got.State, sv.count()-saves, got.ExecutionSeq-runs)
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

// What a server before TON-451 stored: only a result that something came after is set back, once, before anything ends.
func TestResultsOfOlderServersAreCheckedFirst(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		after func(e *env, r db.CloudSandboxRow)
		again bool
	}{
		"asleep since its save": {func(*env, db.CloudSandboxRow) {}, false},
		"woken before its save": {func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.idle(r.ID); e.svc.Reconcile(ctx) }, false},
		"woken after its save":  {func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByHand(r.ID) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAndAsleep(t)
			tc.after(e, r)
			e.sql(`UPDATE cloud_sandboxes SET save_outcome = 'saved' WHERE id = $1`, r.ID) // an older server left it
			e.setDate(r.ID, "-1 day")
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
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || (sv.count() > saves) != tc.again {
				t.Errorf("%s, %d more saves, want another one: %v", got.State, sv.count()-saves, tc.again)
			}
		})
	}
}
