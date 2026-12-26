package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

var person = sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1", Confirmed: true}

// newRefusedEnv has a running, idle sandbox whose branch ton618 refuses to push because of .env.
func newRefusedEnv(t *testing.T) (*env, *saver, *fake.Driver, db.CloudSandboxRow) {
	t.Helper()
	e := newEnv(t, longLived, "a")
	sv := &saver{branch: "ton/x", left: []string{".env"}, err: sandbox.SecretsInCommits([]string{".env"})}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	return e, sv, e.drivers[st.Row.ServiceID], e.use(st)
}

// use is a turn in the sandbox that has ended.
func (e *env) use(st *sandbox.Started) db.CloudSandboxRow {
	e.t.Helper()
	release, err := e.svc.HoldChecked(context.Background(), st, "turn", "")
	if err != nil {
		e.t.Fatal(err)
	}
	release(context.Background())
	return e.get(st.Row.ID)
}

func (e *env) idle(id string) {
	e.sql(`UPDATE cloud_sandboxes SET expires_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, id)
}

// wantKept checks that the sandbox and its disk are still there, paused, and say why.
func (e *env) wantKept(d *fake.Driver, id string) db.CloudSandboxRow {
	e.t.Helper()
	r := e.get(id)
	if r.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused {
		e.t.Fatalf("sandbox %s (%s), provider %q, want paused; events %v", r.State, r.EndReason, d.State(r.ProviderRef), eventTypes(e.events(id)))
	}
	if r.StateReason != protocol.CloudStateNotPushed || r.Error != "Not pushed: commits on this branch contain .env" {
		e.t.Fatalf("state reason %q, error %q", r.StateReason, r.Error)
	}
	if left := time.Until(*r.ExpiresAt); left < 50*time.Minute || left > time.Hour {
		e.t.Fatalf("kept for %s, want the paused retention (1h)", left)
	}
	if hasEvent(e.events(id), protocol.CloudEventKilling, nil) || !hasEvent(e.events(id), protocol.CloudEventWIPFailed, func(ev db.CloudEventRow) bool {
		names, _ := ev.Data["not_saved"].([]any)
		return len(names) == 1 && names[0] == ".env"
	}) {
		e.t.Fatalf("events %v, want wip_failed naming .env and no kill", eventTypes(e.events(id)))
	}
	return r
}

// Whatever would end a sandbox whose branch ton618 refused to push pauses it instead (TON-377).
func TestRefusedPushKeepsTheSandbox(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(e *env, id string) error{
		"idle": func(e *env, id string) error { e.idle(id); e.svc.Reconcile(ctx); return nil },
		"longest run": func(e *env, id string) error {
			e.sql(`UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, id)
			e.svc.Reconcile(ctx)
			return nil
		},
		"moved":    func(e *env, _ string) error { e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndMoved); return nil },
		"archived": func(e *env, _ string) error { e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest); return nil },
		"End": func(e *env, id string) error {
			_, err := e.svc.Kill(ctx, id, seenNow(t, e.store, id), person, protocol.CloudEndRequest)
			if !errors.Is(err, sandbox.ErrNotPushed) || !strings.Contains(err.Error(), "contain .env. The sandbox is paused and keeps the work at least until ") {
				return errors.Join(errors.New("End must say why the sandbox is kept"), err)
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, d, r := newRefusedEnv(t)
			if err := end(e, r.ID); err != nil {
				t.Fatal(err)
			}
			e.wantKept(d, r.ID)
			// Later passes, and archiving the thread, leave it alone.
			e.svc.Reconcile(ctx)
			e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
			e.wantKept(d, r.ID)
		})
	}
}

func TestKeptSandboxEnds(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		end    func(e *env, id string)
		reason string
	}{
		"End again": {func(e *env, id string) {
			if _, err := e.svc.Kill(ctx, id, seenNow(t, e.store, id), person, protocol.CloudEndRequest); err != nil {
				e.t.Fatal(err)
			}
		}, protocol.CloudEndRequest},
		"thread deleted": {func(e *env, id string) {
			gone, err := e.store.DeleteThreadTree(ctx, e.thread.ID, []db.CloudDiskUse{e.get(id).Disk()})
			if err != nil {
				e.t.Fatal(err)
			}
			e.svc.EndDeletedThreads(ctx, gone.Sandboxes)
		}, protocol.CloudEndThreadDeleted},
		"paused retention": {func(e *env, id string) {
			e.warned(id)
			e.setDate(id, "-1 minute")
			e.svc.Reconcile(ctx)
		}, protocol.CloudEndRetention},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, d, r := newRefusedEnv(t)
			e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndMoved)
			e.wantKept(d, r.ID)
			tc.end(e, r.ID)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.EndReason != tc.reason {
				t.Fatalf("sandbox %s (%s), want ended (%s)", got.State, got.EndReason, tc.reason)
			}
		})
	}
}

// What is not saved stays noted through waking and more failures. A new use moves the date, also then. A push without a
// proof settles the failure and says what is missing, and only a proof clears that.
func TestUnsavedWorkIsNotedUntilAProof(t *testing.T) {
	ctx := context.Background()
	e, sv, d, r := newRefusedEnv(t)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	date := *e.wantKept(d, r.ID).KeepUntil
	sameDate := func(when string) {
		t.Helper()
		if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.KeepUntil == nil || !got.KeepUntil.Equal(date) || got.StateReason != protocol.CloudStateNotPushed {
			t.Fatalf("%s: sandbox %s (%s), date %v, reason %q, want it kept until %v", when, got.State, got.EndReason, got.KeepUntil, got.StateReason, date)
		}
	}
	if st, err := e.ensure(); err != nil || st.Row.ID != r.ID {
		t.Fatalf("the next message must wake the same sandbox: %+v, %v", st, err)
	}
	if got := e.get(r.ID); got.StateReason != protocol.CloudStateNotPushed {
		t.Fatalf("state reason after waking = %q", got.StateReason)
	}
	// A save that fails for another reason is no proof that the work is pushed.
	sv.mu.Lock()
	sv.left, sv.err = nil, errors.New("the remote does not answer")
	sv.mu.Unlock()
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	sameDate("after another failure")
	for _, complete := range []bool{false, true} {
		st, err := e.ensure()
		if err != nil {
			t.Fatal(err)
		}
		e.use(st)
		sv.mu.Lock()
		sv.commit, sv.err, sv.complete = "1234567abc", nil, complete
		sv.mu.Unlock()
		e.idle(r.ID)
		e.svc.Reconcile(ctx)
		got := e.get(r.ID)
		want, outcome := protocol.CloudStateUnproven, db.CloudSaveUnproven
		if complete {
			want, outcome = "", db.CloudSaveSaved
		}
		if got.State != protocol.CloudSandboxPaused || got.StateReason != want || got.SaveOutcome != outcome || (got.Error == "") != complete || got.SaveFailure != 0 || !got.KeepUntil.After(date) {
			t.Fatalf("complete %v: sandbox %s, reason %q, error %q, outcome %q, date %v", complete, got.State, got.StateReason, got.Error, got.SaveOutcome, got.KeepUntil)
		}
	}
}

// A provider that refuses the pause: the sandbox keeps running, and the next pass pauses it.
func TestRefusedPushWhenThePauseFails(t *testing.T) {
	ctx := context.Background()
	e, _, d, r := newRefusedEnv(t)
	d.FailNext("pause", errors.New("too many paused"))
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxRunning || got.StateReason != protocol.CloudStateNotPushed || !got.ExpiresAt.After(time.Now()) {
		t.Fatalf("sandbox %s (%s), reason %q, expires %v, want it running", got.State, got.EndReason, got.StateReason, got.ExpiresAt)
	}
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.wantKept(d, r.ID)
}

// The provider refuses the pause until the date: then the sandbox ends, in the database and at the
// provider, also when the first kill fails. The date does not move meanwhile (TON-377).
func TestRefusedPauseEndsAtTheDate(t *testing.T) {
	ctx := context.Background()
	for name, killFails := range map[string]bool{"at once": false, "the provider refuses the kill once": true} {
		t.Run(name, func(t *testing.T) {
			e, _, d, r := newRefusedEnv(t)
			pass := func() db.CloudSandboxRow {
				e.sql(`UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, r.ID)
				d.FailNext("pause", errors.New("too many paused"))
				e.svc.Reconcile(ctx)
				return e.get(r.ID)
			}
			first := pass()
			for range 3 {
				if got := pass(); got.State != protocol.CloudSandboxRunning || got.StateReason != protocol.CloudStateNotPushed || !got.KeepUntil.Equal(*first.KeepUntil) {
					t.Fatalf("before the date: sandbox %s (%s), reason %q, date %v, first %v", got.State, got.EndReason, got.StateReason, got.KeepUntil, first.KeepUntil)
				}
			}
			e.setDate(r.ID, "-1 minute")
			if got := pass(); got.State != protocol.CloudSandboxRunning {
				t.Fatalf("sandbox %s (%s): the person was never told that work is not saved", got.State, got.EndReason)
			}
			e.warned(r.ID)
			if killFails {
				d.FailNext("kill", errors.New("unavailable"))
				if got := pass(); got.State != protocol.CloudSandboxKilling {
					t.Fatalf("sandbox %s, want it ending", got.State)
				}
			}
			got := pass()
			if got.State != protocol.CloudSandboxKilled || got.EndReason != protocol.CloudEndRetention {
				t.Fatalf("sandbox %s (%s), want ended (retention); events %v", got.State, got.EndReason, eventTypes(e.events(r.ID)))
			}
			if st := d.State(r.ProviderRef); st != "" {
				t.Fatalf("the provider still has it: %s", st)
			}
		})
	}
}

// A turn comes while the refused pause is on its way back: it waits for the answer and keeps its sandbox.
func TestRefusedPauseSparesATurnThatWaits(t *testing.T) {
	ctx := context.Background()
	e, sv, d, r := newRefusedEnv(t)
	sweep, hook := e.sweeper(e.store)
	sweep.SetWorkSaver(sv)
	e.idle(r.ID)
	d.FailNext("pause", errors.New("too many paused"))
	working := make(chan struct{})
	hook.afterPause = func() {
		go func() { defer close(working); e.work() }()
		select {
		case <-working:
			t.Error("the turn started before the pause had an answer")
		case <-time.After(300 * time.Millisecond):
		}
	}
	sweep.Reconcile(ctx)
	select {
	case <-working:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	e.assertWorking(sweep, hook, r.ID)
}

// A turn that starts during the save keeps its sandbox running.
func TestRefusedPushSparesATurnThatStarted(t *testing.T) {
	ctx := context.Background()
	e, _, _, r := newRefusedEnv(t)
	e.svc.SetWorkSaver(saverFunc(func() (sandbox.SavedWork, error) {
		e.work()
		return sandbox.SavedWork{Branch: "ton/x", NotSaved: []string{".env"}}, sandbox.SecretsInCommits([]string{".env"})
	}))
	// Held through another service, so the first one's thread lock does not stop the turn.
	first := e.svc
	e.svc, _ = e.sweeper(e.store)
	e.idle(r.ID)
	first.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.BusyHolder == "" {
		t.Fatalf("sandbox %s, busy %q, want the turn untouched", got.State, got.BusyHolder)
	}
}

type saverFunc func() (sandbox.SavedWork, error)

func (f saverFunc) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	return f()
}

// The push at the end of a turn marks the sandbox too, so a pause by policy says why.
func TestNotePushMarksTheSandbox(t *testing.T) {
	ctx := context.Background()
	e, _, d, r := newRefusedEnv(t)
	e.svc.NotePush(ctx, r.ID, e.get(r.ID).UseCount, "ton/x", []string{".env"}, false, sandbox.SecretsInCommits([]string{".env"}))
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	e.wantKept(d, r.ID)
	e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
	e.wantKept(d, r.ID)
	if _, err := e.ensure(); err != nil {
		t.Fatal(err)
	}
	e.svc.NotePush(ctx, r.ID, e.get(r.ID).UseCount, "ton/x", nil, false, errors.New("no network"))
	e.svc.NotePush(ctx, r.ID, e.get(r.ID).UseCount, "ton/x", nil, false, nil)
	if !e.svc.HasUnsavedWork(ctx, r.ID) {
		t.Fatalf("a failed or partial push cleared the mark: %+v", e.get(r.ID))
	}
	e.svc.NotePush(ctx, r.ID, e.get(r.ID).UseCount, "ton/x", nil, true, nil)
	if got := e.get(r.ID); got.StateReason != "" || got.Error != "" {
		t.Fatalf("reason %q, error %q after a push that worked", got.StateReason, got.Error)
	}
}

// The push at the end of a turn has looked at Git only. Whatever it says, the save before an end still has to run (TON-362).
func TestNotePushIsNeverFinal(t *testing.T) {
	ctx := context.Background()
	for name, err := range map[string]error{"a secret file": sandbox.SecretsInCommits([]string{".env"}), "the default branch": sandbox.ErrProtectedBranch,
		"nothing to push to": sandbox.ErrNothingToPushTo, "no network": errors.New("no network"), "it worked": nil} {
		e, sv, _, r := newFailingSaves(t, sandbox.ErrProtectedBranch)
		e.svc.NotePush(ctx, r.ID, r.UseCount, "ton/x", nil, false, err)
		if got := e.get(r.ID); got.SaveOutcome != db.CloudSaveNoResult || (got.Error == "") != (err == nil) {
			t.Errorf("%s: outcome %q, warning %q", name, got.SaveOutcome, got.Error)
		}
		e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndMoved)
		if got := e.get(r.ID); sv.count() != 1 || got.SaveOutcome != db.CloudSaveRefused {
			t.Errorf("%s: %d full saves, outcome %q", name, sv.count(), got.SaveOutcome)
		}
	}
}
