package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// pausedByHand has a used sandbox that somebody paused. No save has looked at its work since.
func pausedByHand(t *testing.T) (*env, *countingSaver, db.CloudSandboxRow) {
	t.Helper()
	e, sv := newEnv(t, func(c *sandbox.Config) { sevenDays(c); c.CircuitAfter = 20 }, "a"), &countingSaver{} // one failed call doesn't stop the next
	sv.works()
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	e.pauseByHand(r.ID)
	if r = e.get(r.ID); r.State != protocol.CloudSandboxPaused || r.SaveOutcome != db.CloudSaveNoResult || !e.svc.View(r).SavesFirst {
		t.Fatalf("sandbox %s, %q", r.State, r.SaveOutcome)
	}
	return e, sv, r
}

// end is the End of a person who sees the sandbox as it is now.
func (e *env) end(id string) (db.CloudSandboxRow, error) {
	e.t.Helper()
	r := e.get(id)
	return e.svc.Kill(context.Background(), id, sandbox.Seen{Disk: r.Disk(), NoSave: !e.svc.View(r).SavesFirst}, person, protocol.CloudEndRequest)
}

// wantKeptAsleep checks that End kept the disk and said why, and that the next End deletes it without a wake or a save.
func (e *env) wantKeptAsleep(sv *countingSaver, r db.CloudSandboxRow, err error, why string) {
	e.t.Helper()
	d, got := e.drivers[r.ServiceID], e.get(r.ID)
	var kept *sandbox.KeptError
	if !errors.As(err, &kept) || !strings.Contains(err.Error(), why) || !strings.Contains(err.Error(), "End it again to delete it") {
		e.t.Fatalf("End = %v, want why it is kept: %s", err, why)
	}
	if got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused || !strings.Contains(got.Error, why) || !got.KeepUntil.Equal(*r.KeepUntil) {
		e.t.Fatalf("sandbox %s, provider %q, error %q, date %v, want it asleep until %v", got.State, d.State(r.ProviderRef), got.Error, got.KeepUntil, r.KeepUntil)
	}
	var changed *sandbox.DisksInUseError
	if _, err := e.svc.Kill(context.Background(), r.ID, sandbox.Seen{Disk: got.Disk()}, person, protocol.CloudEndRequest); !errors.As(err, &changed) || d.State(r.ProviderRef) == "" {
		e.t.Fatalf("End of somebody who still counts on a save = %v", err)
	}
	saves := sv.count()
	if out, err := e.end(r.ID); err != nil || out.State != protocol.CloudSandboxKilled || d.State(r.ProviderRef) != "" || sv.count() != saves || out.ExecutionSeq != got.ExecutionSeq {
		e.t.Fatalf("the second End: %s, %d more saves, woken %d times, %v", out.State, sv.count()-saves, out.ExecutionSeq-got.ExecutionSeq, err)
	}
}

// Work can be in a paused sandbox that no save has seen: a person's End wakes it, saves, and only then ends it (TON-451).
func TestEndSavesAPausedSandboxFirst(t *testing.T) {
	for name, asleep := range map[string]func(*testing.T) (*env, *countingSaver, db.CloudSandboxRow){
		"paused by hand": pausedByHand,
		"saved, woken and paused again": func(t *testing.T) (*env, *countingSaver, db.CloudSandboxRow) {
			e, sv, r := savedAndAsleep(t)
			e.wake(r.ID)
			e.pauseByHand(r.ID)
			return e, sv, e.get(r.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := asleep(t)
			saves := sv.count()
			out, err := e.end(r.ID)
			if err != nil || out.State != protocol.CloudSandboxKilled || sv.count() != saves+1 || out.ExecutionSeq != r.ExecutionSeq+1 || e.drivers[r.ServiceID].State(r.ProviderRef) != "" {
				t.Fatalf("%s, %d saves, woken %d times, %v", out.State, sv.count()-saves, out.ExecutionSeq-r.ExecutionSeq, err)
			}
		})
	}
}

// The save before its pause says what the remote had then. It can have lost the branch since (TON-467).
func TestEndSavesAgainAfterAnOldSave(t *testing.T) {
	e, sv, r := savedAndAsleep(t)
	saves := sv.count()
	if out, err := e.end(r.ID); err != nil || out.State != protocol.CloudSandboxKilled || sv.count() != saves+1 || out.ExecutionSeq != r.ExecutionSeq+1 {
		t.Fatalf("%s, %d saves, woken %d times, %v", out.State, sv.count()-saves, out.ExecutionSeq-r.ExecutionSeq, err)
	}
	for name, spoil := range map[string]func(sv *countingSaver){
		"the branch is gone": func(sv *countingSaver) {
			sv.saved = sandbox.SavedWork{Branch: "own", Doubt: "the branch is gone there"}
		},
		"no answer": func(sv *countingSaver) { sv.err = errors.New("the branch is gone there, or the host is away") },
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := savedAndAsleep(t)
			sv.mu.Lock()
			spoil(sv)
			sv.mu.Unlock()
			_, err := e.end(r.ID)
			e.wantKeptAsleep(sv, r, err, "the branch is gone there")
		})
	}
}

func TestEndKeepsAPausedSandboxThatCannotBeSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		saved sandbox.SavedWork
		err   error
		why   string
	}{
		"the save fails":    {err: errors.New("no network"), why: "no network"},
		"refused":           {err: sandbox.ErrProtectedBranch, why: sandbox.ErrProtectedBranch.Error()},
		"files left out":    {saved: sandbox.SavedWork{Branch: "own", NotSaved: []string{"local-file"}, Complete: true}, why: "local-file"},
		"nothing proves it": {saved: sandbox.SavedWork{Branch: "own", Doubt: "one folder can't be read"}, why: "one folder can't be read"},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := pausedByHand(t)
			sv.mu.Lock()
			sv.saved, sv.err = tc.saved, tc.err
			sv.mu.Unlock()
			_, err := e.end(r.ID)
			if sv.count() == 0 {
				t.Fatal("no save ran")
			}
			e.wantKeptAsleep(sv, r, err, tc.why)
		})
	}
}

func TestEndKeepsAPausedSandboxThatCannotBeWoken(t *testing.T) {
	for name, tc := range map[string]struct {
		stop func(e *env, r db.CloudSandboxRow)
		why  string
	}{
		"no credits": {func(e *env, _ db.CloudSandboxRow) { e.bill.deny = true }, "Out of credits"},
		"no room": {func(e *env, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("connect", &sandbox.ProviderError{Op: "connect", Status: 429, Kind: sandbox.ErrNoRoom})
		}, "can't be woken to save its work"},
		"refused by the provider": {func(e *env, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("connect", &sandbox.ProviderError{Op: "connect", Status: 400, Kind: sandbox.ErrUnsupported})
		}, "can't be woken to save its work"},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := pausedByHand(t)
			tc.stop(e, r)
			_, err := e.end(r.ID)
			if sv.count() != 0 {
				t.Fatal("a save ran")
			}
			e.wantKeptAsleep(sv, r, err, tc.why)
		})
	}
}

// Nobody knows whether it woke up. It is kept, and the person can still end it.
func TestEndAfterAWakeWithoutAnAnswer(t *testing.T) {
	e, sv, r := pausedByHand(t)
	d := e.drivers[r.ServiceID]
	d.FailNext("connect", errors.Join(sandbox.ErrRetryable, context.DeadlineExceeded))
	_, err := e.end(r.ID)
	var kept *sandbox.KeptError
	if got := e.get(r.ID); !errors.As(err, &kept) || strings.Contains(err.Error(), "stays paused") || d.State(r.ProviderRef) == "" || got.State != protocol.CloudSandboxResuming {
		t.Fatalf("sandbox %s, provider %q, %v", got.State, d.State(r.ProviderRef), err)
	}
	if out, err := e.end(r.ID); err != nil || out.State != protocol.CloudSandboxKilled || sv.count() != 0 {
		t.Fatalf("the second End: %s, %d saves, %v", out.State, sv.count(), err)
	}
}

// Why it couldn't be woken may pass: the last save before its date still runs, and not sooner than it would have.
func TestAnEndThatCouldNotSaveTakesNoLastSave(t *testing.T) {
	e, sv, r := pausedByHand(t)
	e.sql(`UPDATE cloud_sandboxes SET save_use = use_count, save_tries = 5, save_until = NOW() + INTERVAL '1 hour' WHERE id = $1`, r.ID)
	before := e.get(r.ID)
	e.bill.deny = true
	if _, err := e.end(r.ID); err == nil {
		t.Fatal("it ended")
	}
	e.bill.deny = false
	if got := e.get(r.ID); got.SaveTries != 5 || !got.SaveUntil.Equal(*before.SaveUntil) || got.SaveFailedAt == nil {
		t.Fatalf("%d tries, next after %v, failed %v, want 5 and %v", got.SaveTries, got.SaveUntil, got.SaveFailedAt, before.SaveUntil)
	}
	e.setDate(r.ID, "-1 day")
	passes(e.svc, 3)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || sv.count() != 0 {
		t.Fatalf("before its wait is over: %s, %d saves", got.State, sv.count())
	}
	e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() WHERE id = $1`, r.ID)
	passes(e.svc, 4)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || sv.count() != 1 {
		t.Fatalf("after its date: %s, %d saves", got.State, sv.count())
	}
}

// Starts are held for a few minutes while ton618 is updated. That says nothing about this sandbox.
func TestEndWhileStartsAreHeld(t *testing.T) {
	e, sv, r := pausedByHand(t)
	hold := holdStarts(t, e)
	hold(true)
	if _, err := e.end(r.ID); !errors.Is(err, sandbox.ErrStartsHeld) {
		t.Fatalf("End = %v", err)
	}
	if got := e.get(r.ID); got.StateVersion != r.StateVersion || got.SaveFailedAt != nil || !e.svc.View(got).SavesFirst {
		t.Fatalf("version %d, failed %v, want it untouched", got.StateVersion, got.SaveFailedAt)
	}
	hold(false)
	if out, err := e.end(r.ID); err != nil || out.State != protocol.CloudSandboxKilled || sv.count() != 1 {
		t.Fatalf("after the hold: %s, %d saves, %v", out.State, sv.count(), err)
	}
}

func TestEndOfAPausedSandboxThatIsGone(t *testing.T) {
	e, sv, r := pausedByHand(t)
	e.drivers[r.ServiceID].Forget(r.ProviderRef)
	if out, err := e.end(r.ID); err != nil || !out.State.Terminal() || sv.count() != 0 {
		t.Fatalf("%s, %d saves, %v", out.State, sv.count(), err)
	}
}

// The person closed the page, or a proxy gave up on the request. They have decided, and the sandbox is awake.
func TestEndGoesOnWithoutTheRequest(t *testing.T) {
	e, sv, r := pausedByHand(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.SetWorkSaver(&hookSaver{countingSaver: sv, during: cancel})
	if out, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest); err != nil || out.State != protocol.CloudSandboxKilled || ctx.Err() == nil {
		t.Fatalf("%s, %v", out.State, err)
	}
}

func TestEndLeavesASandboxThatSomebodyUsesMeanwhile(t *testing.T) {
	ctx := context.Background()
	e, sv, r := pausedByHand(t)
	e.svc.SetWorkSaver(&hookSaver{countingSaver: sv, during: func() {
		if err := e.svc.Use(ctx, r.ID); err != nil {
			t.Error(err)
		}
	}})
	if _, err := e.end(r.ID); !errors.Is(err, db.ErrCloudStateConflict) {
		t.Fatalf("End = %v", err)
	}
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.UseCount != r.UseCount+1 {
		t.Fatalf("%s, use %d", got.State, got.UseCount)
	}
}

// wakeBeforeEnd wakes the sandbox after End has read it and before the end is stored.
type wakeBeforeEnd struct {
	*db.DB
	wake func()
}

func (s *wakeBeforeEnd) PermitCloudSandboxEnd(ctx context.Context, id string, version int64, permit db.CloudEndPermit, confirmed db.CloudDiskUse, patch db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	once(&s.wake)
	return s.DB.PermitCloudSandboxEnd(ctx, id, version, permit, confirmed, patch, ev)
}

// changingSaver: an open preview writes during every save.
type changingSaver struct {
	*countingSaver
	e *env
}

func (s changingSaver) SaveWork(ctx context.Context, st *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	if err := s.e.svc.MayChange(ctx, st.Row); err != nil {
		s.e.t.Error(err)
	}
	return s.countingSaver.SaveWork(ctx, st, thread)
}

func TestEndOfASandboxThatChangesDuringEverySave(t *testing.T) {
	e, sv, r := pausedByHand(t)
	e.svc.SetWorkSaver(changingSaver{sv, e})
	_, err := e.end(r.ID)
	if n := sv.count(); n < 1 || n > db.CloudSaveTries {
		t.Fatalf("%d saves", n)
	}
	e.wantKeptAsleep(sv, r, err, "the work changed while it was being saved")
}

// afterSave runs then once a save has stored its result.
type afterSave struct {
	*db.DB
	then func()
}

func (s *afterSave) FinishCloudSave(ctx context.Context, id string, res db.CloudSaveResult) (db.CloudSandboxRow, error) {
	row, err := s.DB.FinishCloudSave(ctx, id, res)
	once(&s.then)
	return row, err
}

// A preview writes after the save and before the end. The save doesn't have that, and the database knows it (TH-2784).
func TestEndKeepsWhatAPreviewWroteAfterTheSave(t *testing.T) {
	ctx := context.Background()
	for name, running := range map[string]bool{"it was paused": false, "it was running": true} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := pausedByHand(t)
			if running {
				e.wake(r.ID)
				r = e.get(r.ID)
			}
			other, _ := e.sweeper(&wakeBeforeEnd{DB: e.store, wake: func() {
				if err := e.svc.MayChange(ctx, e.get(r.ID)); err != nil {
					t.Error(err)
				}
			}})
			other.SetWorkSaver(sv)
			_, err := other.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest)
			e.wantKeptAsleep(sv, r, err, "the work changed after it was saved")
		})
	}
}

// startTurn wakes the sandbox for a turn, which then holds it.
func (e *env) startTurn(r db.CloudSandboxRow) {
	e.work()
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.BusyHolder == "" || got.UseCount != r.UseCount+1 {
		e.t.Fatalf("no turn: %s, use %d, holder %q", got.State, got.UseCount, got.BusyHolder)
	}
}

// Somebody sends a message while an old End is on its way. Whatever its save does, it leaves that turn alone (TH-2784).
func TestEndLeavesATurnThatStartedMeanwhile(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		err    error
		before bool // the End wakes the sandbox; else the turn comes after the save
	}{
		"before the wake, the save fails":  {errors.New("offline"), true},
		"before the wake, it can be saved": {nil, true},
		"after a save that failed":         {errors.New("offline"), false},
		"after a save that was refused":    {sandbox.ErrProtectedBranch, false},
		"after a save that worked":         {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, r := pausedByHand(t)
			sv.mu.Lock()
			sv.err = tc.err
			sv.mu.Unlock()
			started := false
			turn := func() { e.startTurn(r); started = true }
			var store sandbox.Store = &afterSave{DB: e.store, then: turn}
			if tc.before {
				store = &beforeWake{DB: e.store, then: turn}
			}
			other, _ := e.sweeper(store)
			other.SetWorkSaver(sv)
			_, err := other.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest)
			got := e.get(r.ID)
			if !started || !errors.Is(err, db.ErrCloudStateConflict) || got.State != protocol.CloudSandboxRunning || got.BusyHolder == "" || got.UseCount != r.UseCount+1 ||
				e.drivers[r.ServiceID].State(r.ProviderRef) != sandbox.ProviderRunning {
				t.Fatalf("started %v, %v: %s, holder %q, use %d", started, err, got.State, got.BusyHolder, got.UseCount)
			}
			if got.SaveFailedAt != nil && tc.before {
				t.Errorf("the new use carries the failure of the old End: %q", got.Error)
			}
		})
	}
}

// beforeWake runs then after End has read the sandbox and before it wakes it.
type beforeWake struct {
	*db.DB
	then func()
}

func (s *beforeWake) GetCloudSandbox(ctx context.Context, id string) (db.CloudSandboxRow, error) {
	row, err := s.DB.GetCloudSandbox(ctx, id)
	once(&s.then)
	return row, err
}

// A heartbeat or the meter changes the row too. That says nothing about the work.
func TestEndGoesOnAfterAHeartbeat(t *testing.T) {
	ctx := context.Background()
	beat := func(e *env, id string) func() {
		return func() { e.sql(`UPDATE cloud_sandboxes SET state_version = state_version + 1 WHERE id = $1`, id) }
	}
	t.Run("before the end", func(t *testing.T) {
		e, sv, r := pausedByHand(t)
		other, _ := e.sweeper(&wakeBeforeEnd{DB: e.store, wake: beat(e, r.ID)})
		other.SetWorkSaver(sv)
		if out, err := other.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest); err != nil || out.State != protocol.CloudSandboxKilled || sv.count() != 1 {
			t.Fatalf("%s, %d saves, %v", out.State, sv.count(), err)
		}
	})
	t.Run("before the pause", func(t *testing.T) {
		e, sv, r := pausedByHand(t)
		sv.mu.Lock()
		sv.err = sandbox.ErrProtectedBranch
		sv.mu.Unlock()
		other, _ := e.sweeper(&afterSave{DB: e.store, then: beat(e, r.ID)})
		other.SetWorkSaver(sv)
		_, err := other.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest)
		e.wantKeptAsleep(sv, r, err, sandbox.ErrProtectedBranch.Error())
	})
}

// beforeReason runs then before End records why it could not save.
type beforeReason struct {
	*db.DB
	then func()
}

func (s *beforeReason) FinishCloudSave(ctx context.Context, id string, res db.CloudSaveResult) (db.CloudSandboxRow, error) {
	once(&s.then)
	return s.DB.FinishCloudSave(ctx, id, res)
}

// End couldn't wake it, and a turn could a moment later. The reason belongs to the use before that turn.
func TestAnEndThatCouldNotWakeSaysNothingAboutANewTurn(t *testing.T) {
	e, sv, r := pausedByHand(t)
	started := false
	other, _ := e.sweeper(&beforeReason{DB: e.store, then: func() {
		e.bill.deny = false
		e.startTurn(r)
		started = true
	}})
	other.SetWorkSaver(sv)
	e.bill.deny = true
	_, err := other.Kill(context.Background(), r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest)
	if got := e.get(r.ID); !started || !errors.Is(err, db.ErrCloudStateConflict) || got.State != protocol.CloudSandboxRunning || got.BusyHolder == "" || got.SaveFailedAt != nil || got.Error != "" {
		t.Fatalf("started %v, %v: %s, holder %q, failed %v, %q", started, err, got.State, got.BusyHolder, got.SaveFailedAt, got.Error)
	}
}
