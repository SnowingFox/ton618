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

// TON-362: every way a sandbox ends saves its files first; "could not save" keeps the disk.

func keepLong(c *sandbox.Config) {
	c.TurnLeaseTTL = time.Hour
	c.PausedRetention = time.Hour
	c.StuckAfter = time.Hour
}

func (e *env) patch(id string, p db.CloudSandboxPatch) {
	e.t.Helper()
	if _, err := e.store.TransitionCloudSandbox(context.Background(), id, -1, "", p, nil); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) idle(id string) {
	past := time.Now().Add(-time.Minute)
	pp := &past
	e.patch(id, db.CloudSandboxPatch{ExpiresAt: &pp})
}

func (e *env) driver() (id string, state func(string) sandbox.ProviderState) {
	for id, d := range e.drivers {
		return id, d.State
	}
	return "", nil
}

func TestIdleWithUnsavableFilesPausesInsteadOfKilling(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, keepLong, "a") // idle action kill
	sv := &saver{err: errors.New("the sandbox doesn't answer")}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.svc.MarkUsed(ctx, st.Row.ID)
	e.idle(st.Row.ID)

	// Tried again on later passes, still running meanwhile.
	e.svc.Reconcile(ctx)
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxRunning || r.SaveState != protocol.CloudSaveFailed || r.SaveAttempts != 1 {
		t.Fatalf("after one failed save: %s %q attempts=%d", r.State, r.SaveState, r.SaveAttempts)
	}
	r := e.waitState(st.Row.ID, protocol.CloudSandboxPaused, 3*time.Second)
	if sv.calls != 3 {
		t.Fatalf("saves tried %d times, want 3", sv.calls)
	}
	v := e.svc.View(r)
	if !v.Unsaved || v.SaveError != "the sandbox doesn't answer" || v.ExpiresAt == "" {
		t.Fatalf("the view must say the files aren't saved, why, and until when it is kept: %+v", v)
	}
	if !hasEvent(e.events(r.ID), protocol.CloudEventPaused, func(ev db.CloudEventRow) bool { return ev.Reason == protocol.CloudPauseReasonNotSaved }) {
		t.Fatalf("events: %v", eventTypes(e.events(r.ID)))
	}
	// Waking it and failing again never extends how long it is kept.
	until := *r.ExpiresAt
	if _, err := e.svc.Resume(ctx, r.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}); err != nil {
		t.Fatal(err)
	}
	e.idle(r.ID)
	if again := e.waitState(r.ID, protocol.CloudSandboxPaused, 3*time.Second); !again.ExpiresAt.Equal(until) {
		t.Fatalf("kept until %v, was %v", again.ExpiresAt, until)
	}
}

// A sandbox an older server used while this one took over has no "used" mark: it is saved all the same.
func TestSandboxUsedByOlderServerIsSaved(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, keepLong, "a")
	sv := &saver{branch: "ton/x", commit: "abc1234"}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	release := e.svc.Hold(ctx, st, "trn", "trn")
	release(ctx)
	if _, err := e.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET used_at = NULL, files_state = '' WHERE id = $1`, st.Row.ID); err != nil {
		t.Fatal(err)
	}
	e.idle(st.Row.ID)
	e.waitState(st.Row.ID, protocol.CloudSandboxKilled, 2*time.Second)
	if sv.calls != 1 {
		t.Fatalf("saved %d times, want 1", sv.calls)
	}
}

func TestNothingToSaveEndsQuietly(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, keepLong, "a")
	e.svc.SetWorkSaver(&saver{})
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.svc.MarkUsed(ctx, st.Row.ID)
	e.idle(st.Row.ID)
	r := e.waitState(st.Row.ID, protocol.CloudSandboxKilled, 2*time.Second)
	evs := e.events(r.ID)
	if r.SaveState != protocol.CloudSaveNothing || e.svc.View(r).Unsaved || !hasEvent(evs, protocol.CloudEventNothingToSave, nil) || hasEvent(evs, protocol.CloudEventWIPFailed, nil) {
		t.Fatalf("%q %v", r.SaveState, eventTypes(evs))
	}
}

// End, archive and move all keep a sandbox whose files can't be saved; only an explicit discard
// (or deleting the thread) ends it.
func TestManualEndsKeepUnsavedFilesUntilDiscarded(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, keepLong, "a")
	e.svc.SetWorkSaver(&saver{err: errors.New("no storage")})
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.svc.MarkUsed(ctx, st.Row.ID)
	user := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}
	if err := e.svc.SaveThread(ctx, e.thread.ID); !errors.Is(err, sandbox.ErrNotSaved) {
		t.Fatalf("SaveThread before a move: %v", err)
	}
	if _, err := e.svc.Kill(ctx, st.Row.ID, user, protocol.CloudEndRequest); !errors.Is(err, sandbox.ErrNotSaved) {
		t.Fatalf("End: %v, want ErrNotSaved", err)
	}
	for _, reason := range []string{protocol.CloudEndRequest, protocol.CloudEndMoved} {
		e.svc.EndThread(ctx, e.thread.ID, reason)
		if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused {
			t.Fatalf("EndThread(%s) left it %s, want paused", reason, r.State)
		}
	}
	if _, err := e.svc.Discard(ctx, st.Row.ID, user); err != nil {
		t.Fatal(err)
	}
	r := e.get(st.Row.ID)
	if r.State != protocol.CloudSandboxKilled || e.svc.View(r).Unsaved || !hasEvent(e.events(r.ID), protocol.CloudEventWorkDiscarded, nil) {
		t.Fatalf("discard: %s %v", r.State, eventTypes(e.events(r.ID)))
	}
}

// A paused sandbox with unsaved files is woken and saved before anything deletes it.
func TestPausedSandboxIsSavedBeforeItIsDeleted(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		end  func(e *env, id string)
	}{
		{"archived", func(e *env, _ string) { e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest) }},
		{"retention", func(e *env, id string) {
			past := time.Now().Add(-2 * time.Hour)
			pp := &past
			e.patch(id, db.CloudSandboxPatch{PausedAt: &pp, SaveFailedAt: &pp})
			if _, err := e.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET updated_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { keepLong(c); c.IdleAction = sandbox.OnTimeoutPause }, "a")
			sv := &saver{err: errors.New("no storage")}
			e.svc.SetWorkSaver(sv)
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			e.svc.MarkUsed(ctx, st.Row.ID)
			if _, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "user"); err != nil {
				t.Fatal(err)
			}
			if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused || !e.svc.View(r).Unsaved {
				t.Fatalf("paused without a save: %s unsaved=%v", r.State, e.svc.View(r).Unsaved)
			}
			sv.mu.Lock()
			sv.err, sv.branch, sv.commit = nil, "ton/x", "abc1234"
			sv.mu.Unlock()
			tc.end(e, st.Row.ID)
			evs := e.events(st.Row.ID)
			if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxKilled || !hasEvent(evs, protocol.CloudEventWIPPushed, nil) {
				t.Fatalf("%s, events %v: want woken, saved, ended", r.State, eventTypes(evs))
			}
		})
	}
}

// ton618 was down: the provider's own timeout fires. The disk must survive it.
func TestProviderTimeoutPausesAndIsSavedAfterwards(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, keepLong, "a") // idle action kill
	sv := &saver{branch: "ton/x", commit: "abc1234"}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.svc.MarkUsed(ctx, st.Row.ID)
	svcID, state := e.driver()
	e.drivers[svcID].Expire(st.Row.ProviderRef)
	deadline := time.Now().Add(3 * time.Second)
	for state(st.Row.ProviderRef) != sandbox.ProviderPaused {
		if time.Now().After(deadline) {
			t.Fatalf("provider state %q after its timeout, want paused", state(st.Row.ProviderRef))
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.svc.Reconcile(ctx)
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused || !e.svc.View(r).Unsaved {
		t.Fatalf("%s unsaved=%v", r.State, e.svc.View(r).Unsaved)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET updated_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, st.Row.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxKilled || sv.calls != 1 {
		t.Fatalf("%s after %d saves, want saved and ended", r.State, sv.calls)
	}
}

// A paused sandbox whose agent doesn't come back, or whose service is down, keeps its only copy.
func TestUnsavedSandboxSurvivesFailedResume(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { keepLong(c); c.IdleAction = sandbox.OnTimeoutPause }, "a", "b")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.svc.MarkUsed(ctx, st.Row.ID)
	if _, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorPolicy}, "idle"); err != nil {
		t.Fatal(err)
	}
	pinned := st.Row.ServiceID
	e.drivers[pinned].FailNext("check", errors.New("connection refused"))
	e.svc.HealthCheckAll(ctx)
	if _, err := e.ensure(); err == nil {
		t.Fatal("a new sandbox must not replace one that holds the only copy")
	}
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused {
		t.Fatalf("%s, want it kept", r.State)
	}
}

// Whatever the idle action is, a provider timeout only fires when ton618 was not there to save the
// sandbox first (TON-362): it pauses, and the restarted server deals with it.
func TestReclaimMissedHeartbeatProviderKeepsDisk(t *testing.T) {
	e := newEnv(t, nil, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	_ = e.svc.Hold(context.Background(), st, "trn_1", "trn_1")
	e.svc.Stop() // the server died: no more heartbeats
	for _, d := range e.drivers {
		d.Expire(st.Row.ProviderRef)
	}
	time.Sleep(100 * time.Millisecond)
	for _, d := range e.drivers {
		if got := d.State(st.Row.ProviderRef); got != sandbox.ProviderPaused {
			t.Fatalf("ton618 couldn't save it first, so the provider must keep its disk: got %q", got)
		}
	}
	svc2 := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d, ok := e.drivers[row.ID]; ok {
				return d, nil
			}
			return nil, errors.New("not a test service")
		}},
		Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope()})
	if err := svc2.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc2.Reconcile(context.Background())
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused {
		t.Fatalf("after restart: %s (events %v)", r.State, eventTypes(e.events(st.Row.ID)))
	}
	time.Sleep(e.cfg.PausedRetention)
	svc2.Reconcile(context.Background())
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxKilled {
		t.Fatalf("after restart: %s (events %v)", r.State, eventTypes(e.events(st.Row.ID)))
	}
}

// useWhileSaving marks the sandbox used after the save read its files, like a shell opened meanwhile.
type useWhileSaving struct {
	e     *env
	calls int
}

func (u *useWhileSaving) SaveWork(ctx context.Context, st *sandbox.Started, _ string) (sandbox.SaveResult, error) {
	if u.calls++; u.calls == 1 {
		time.Sleep(5 * time.Millisecond)
		u.e.svc.MarkUsed(ctx, st.Row.ID)
	}
	return sandbox.SaveResult{State: protocol.CloudSaveNothing}, nil
}

func TestUseDuringSaveIsNotLost(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, keepLong, "a")
	sv := &useWhileSaving{e: e}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.svc.MarkUsed(ctx, st.Row.ID)
	e.idle(st.Row.ID)
	e.svc.Reconcile(ctx)
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxRunning || r.SaveState != "" {
		t.Fatalf("%s %q: work done during the save must be saved again before the end", r.State, r.SaveState)
	}
	e.waitState(st.Row.ID, protocol.CloudSandboxKilled, 2*time.Second)
	if sv.calls != 2 {
		t.Fatalf("%d saves, want 2", sv.calls)
	}
}
