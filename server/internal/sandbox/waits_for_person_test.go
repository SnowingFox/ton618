package sandbox_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// onlyThePerson is a saver for a Git host where only person can push (TON-505).
type onlyThePerson struct {
	*countingSaver
	mayPush func(ctx context.Context) bool
	asked   int
}

const onlyYou = "Only you can push there"

func (o *onlyThePerson) WaitsForPerson(ctx context.Context, _ []string) error {
	o.asked++
	if o.mayPush(ctx) {
		return nil
	}
	return sandbox.WaitsForPerson(onlyYou, sandbox.PushedUnknown, nil)
}

func (o *onlyThePerson) SaveWork(ctx context.Context, st *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	if !o.mayPush(ctx) {
		_, _ = o.countingSaver.SaveWork(ctx, st, thread)
		return sandbox.SavedWork{}, sandbox.WaitsForPerson(onlyYou, sandbox.PushedNot, nil)
	}
	return o.countingSaver.SaveWork(ctx, st, thread)
}

func newWaitingEnv(t *testing.T) (*env, *onlyThePerson, *fake.Driver, db.CloudSandboxRow) {
	t.Helper()
	e, sv, d, r := newFailingSaves(t, nil)
	sv.works()
	o := &onlyThePerson{countingSaver: sv, mayPush: func(ctx context.Context) bool { by, _ := sandbox.SaveBy(ctx); return by == person.ID }}
	e.svc.SetWorkSaver(o)
	e.idle(r.ID)
	e.svc.Reconcile(context.Background())
	return e, o, d, r
}

func (e *env) wantWaiting(d *fake.Driver, r db.CloudSandboxRow, runs int, when string) db.CloudSandboxRow {
	e.t.Helper()
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxPaused || got.SaveOutcome != db.CloudSaveWaits || got.StateReason != protocol.CloudStateWaits ||
		got.Error != "Work in it isn't pushed. "+onlyYou || got.ExecutionSeq != runs || d.State(r.ProviderRef) == "" {
		e.t.Fatalf("%s: sandbox %s, outcome %q, %s %q, woken %d times", when, got.State, got.SaveOutcome, got.StateReason, got.Error, got.ExecutionSeq-runs)
	}
	return got
}

// Nobody but the person can push. That is no failure: no second try, no wake, no alarm. The sandbox has the usual end: its
// date, and 72 hours after they first saw it.
func TestWorkThatWaitsForItsPersonEndsAtTheDate(t *testing.T) {
	e, sv, d, r := newWaitingEnv(t)
	runs := e.get(r.ID).ExecutionSeq
	first := e.wantWaiting(d, r, runs, "after the pause")
	if events := eventTypes(e.events(r.ID)); slices.Contains(events, protocol.CloudEventWIPFailed) {
		t.Errorf("a save that nobody could make is a failed one: %v", events)
	}
	e.wantTries(sv.countingSaver, 1, "no other try")
	e.setDate(r.ID, "-20 days")
	passes(e.svc, 4)
	e.wantWaiting(d, r, runs, "after its date, and nobody saw it")
	if e.needsOperator(r.ID) {
		t.Error("an operator is asked to look")
	}
	if ok, err := e.svc.PersonWarned(context.Background(), e.get(r.ID).Disk()); err != nil || !ok {
		t.Fatalf("their look doesn't count: %v, %v", ok, err)
	}
	e.sql(`UPDATE cloud_sandboxes SET warned_at = NOW() - INTERVAL '71 hours' WHERE id = $1`, r.ID)
	passes(e.svc, 3)
	if got := e.wantWaiting(d, r, runs, "71 hours after their look"); got.WarnedAt == nil || got.SaveFailure != first.SaveFailure {
		t.Errorf("their look is forgotten: %v, failure %d", got.WarnedAt, got.SaveFailure)
	}
	e.sql(`UPDATE cloud_sandboxes SET warned_at = NOW() - INTERVAL '73 hours' WHERE id = $1`, r.ID)
	passes(e.svc, 2)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.EndPermit != db.CloudPermitDate || got.ExecutionSeq != runs || d.State(r.ProviderRef) != "" {
		t.Errorf("73 hours after their look: sandbox %s, permit %q, woken %d times", got.State, got.EndPermit, got.ExecutionSeq-runs)
	}
	e.wantTries(sv.countingSaver, 1, "no save before the end")
}

// 72 hours after a look, but before the date.
func TestWorkThatWaitsIsKeptUntilItsDate(t *testing.T) {
	e, _, d, r := newWaitingEnv(t)
	runs := e.get(r.ID).ExecutionSeq
	e.setDate(r.ID, "5 minutes") // the usual last save would run now
	e.warned(r.ID)
	passes(e.svc, 3)
	e.wantWaiting(d, r, runs, "before its date")
}

// Another use starts everything new: the date, and what the person has seen.
func TestAMessageKeepsWorkThatWaits(t *testing.T) {
	e, _, d, r := newWaitingEnv(t)
	e.setDate(r.ID, "-1 day")
	e.warned(r.ID)
	st, err := e.ensure()
	if err != nil || st.Row.ID != r.ID {
		t.Fatalf("the next message gets %v, %v", st, err)
	}
	e.use(st)
	e.idle(r.ID)
	passes(e.svc, 3)
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxPaused || got.SaveOutcome != db.CloudSaveWaits || got.WarnedAt != nil || !got.KeepUntil.After(*got.LastUsedAt) || d.State(r.ProviderRef) == "" {
		t.Errorf("sandbox %s, outcome %q, warned %v, date %v", got.State, got.SaveOutcome, got.WarnedAt, got.KeepUntil)
	}
}

// Save by the person pushes. Save by somebody else changes nothing: not the note, not the date, and nothing is woken.
func TestSaveOfWorkThatWaits(t *testing.T) {
	e, sv, d, r := newWaitingEnv(t)
	e.warned(r.ID)
	before := e.get(r.ID)
	for name, actor := range map[string]sandbox.Actor{
		"somebody else":             {Kind: protocol.CloudActorUser, ID: "somebody-else", Confirmed: true},
		"an agent on their machine": {Kind: protocol.CloudActorUser, ID: person.ID}, // it has their sign-in
		"an agent":                  {Kind: protocol.CloudActorTurn, ID: "th", Person: person.ID, Confirmed: true},
	} {
		_, err := e.svc.SaveNow(t.Context(), r.ID, actor)
		var kept *sandbox.KeptError
		if !errors.As(err, &kept) || !errors.Is(err, sandbox.ErrWaitsForPerson) || !strings.Contains(err.Error(), onlyYou) {
			t.Errorf("%s: %v", name, err)
		}
	}
	after := e.wantWaiting(d, r, before.ExecutionSeq, "after somebody else's Save")
	if after.UseCount != before.UseCount || after.WarnedAt == nil || !after.WarnedAt.Equal(*before.WarnedAt) || !after.KeepUntil.Equal(*before.KeepUntil) || after.SaveFailure != before.SaveFailure {
		t.Errorf("somebody else's Save changed it: %+v", after)
	}
	out, err := e.svc.SaveNow(t.Context(), r.ID, person)
	if err != nil || out.SaveOutcome != db.CloudSaveSaved || out.StateReason != "" || out.State != protocol.CloudSandboxPaused {
		t.Errorf("their own Save: %v, sandbox %s, outcome %q, %q", err, out.State, out.SaveOutcome, out.StateReason)
	}
	e.wantTries(sv.countingSaver, 2, "their own Save")
}

// The host lets ton618 push by the date. Then the usual last save looks, and only its proof ends the sandbox.
func TestWorkThatWaitedIsSavedOnceItCanBe(t *testing.T) {
	e, sv, _, r := newWaitingEnv(t)
	e.setDate(r.ID, "-20 days")
	e.warned(r.ID)
	sv.mayPush = func(context.Context) bool { return true }
	passes(e.svc, 3)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.SaveOutcome != db.CloudSaveSaved {
		t.Errorf("sandbox %s, outcome %q", got.State, got.SaveOutcome)
	}
	e.wantTries(sv.countingSaver, 2, "one save before the end")
}

// Nobody can tell whether it may push now: nothing ends.
func TestAHostThatCantBeAskedEndsNothing(t *testing.T) {
	e, _, d, r := newWaitingEnv(t)
	runs := e.get(r.ID).ExecutionSeq
	e.svc.SetWorkSaver(silentHost{})
	e.setDate(r.ID, "-20 days")
	e.warned(r.ID)
	passes(e.svc, 3)
	e.wantWaiting(d, r, runs, "while its host is away")
}

type silentHost struct{ fixedSaver }

func (silentHost) WaitsForPerson(context.Context, []string) error {
	return errors.New("the host didn't answer")
}

// A paused sandbox that has no result yet is not woken for a save that can't work.
func TestNoWakeForASaveThatCantWork(t *testing.T) {
	e, sv, d, r := newFailingSaves(t, nil)
	sv.works()
	o := &onlyThePerson{countingSaver: sv, mayPush: func(context.Context) bool { return false }}
	if _, err := e.svc.Pause(t.Context(), r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	e.svc.SetWorkSaver(o)
	runs := e.get(r.ID).ExecutionSeq
	e.setDate(r.ID, "5 minutes")
	passes(e.svc, 3)
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxPaused || got.ExecutionSeq != runs || got.SaveOutcome != db.CloudSaveWaits || d.State(r.ProviderRef) == "" ||
		got.Error != "ton618 can't tell whether everything in it is pushed. "+onlyYou {
		t.Errorf("sandbox %s, woken %d times, outcome %q, %q", got.State, got.ExecutionSeq-runs, got.SaveOutcome, got.Error)
	}
	e.wantTries(sv, 0, "no save")
}
