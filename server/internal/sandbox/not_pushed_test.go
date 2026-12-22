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

var person = sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}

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
	for _, d := range e.drivers {
		return e, sv, d, st.Row
	}
	return nil, nil, nil, db.CloudSandboxRow{}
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
			_, err := e.svc.Kill(ctx, id, person, protocol.CloudEndRequest)
			if !errors.Is(err, sandbox.ErrNotPushed) || !strings.Contains(err.Error(), "contain .env. The sandbox is paused and keeps the work until ") {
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
			if _, err := e.svc.Kill(ctx, id, person, protocol.CloudEndRequest); err != nil {
				e.t.Fatal(err)
			}
		}, protocol.CloudEndRequest},
		"thread deleted": {func(e *env, _ string) { e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndThreadDeleted) }, protocol.CloudEndThreadDeleted},
		"paused retention": {func(e *env, id string) {
			e.sql(`UPDATE cloud_sandboxes SET paused_at = NOW() - INTERVAL '61 minutes' WHERE id = $1`, id)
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

// After the commits are fixed the next push works, and the sandbox ends as usual.
func TestKeptSandboxEndsAfterAGoodPush(t *testing.T) {
	ctx := context.Background()
	e, sv, d, r := newRefusedEnv(t)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.wantKept(d, r.ID)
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
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("sandbox %s (%s), want it kept", got.State, got.EndReason)
	}
	if _, err := e.ensure(); err != nil {
		t.Fatal(err)
	}
	sv.mu.Lock()
	sv.commit, sv.err = "1234567abc", nil
	sv.mu.Unlock()
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.StateReason != "" || got.Error != "" {
		t.Fatalf("sandbox %s, reason %q, error %q, want ended without them", got.State, got.StateReason, got.Error)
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
	e.svc.NotePush(ctx, r.ID, "ton/x", []string{".env"}, sandbox.SecretsInCommits([]string{".env"}))
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	e.wantKept(d, r.ID)
	e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
	e.wantKept(d, r.ID)
	if _, err := e.ensure(); err != nil {
		t.Fatal(err)
	}
	e.svc.NotePush(ctx, r.ID, "ton/x", nil, errors.New("no network"))
	if got := e.get(r.ID); got.StateReason != protocol.CloudStateNotPushed {
		t.Fatalf("a failed push cleared the mark: %+v", got)
	}
	e.svc.NotePush(ctx, r.ID, "ton/x", nil, nil)
	if got := e.get(r.ID); got.StateReason != "" || got.Error != "" {
		t.Fatalf("reason %q, error %q after a push that worked", got.StateReason, got.Error)
	}
}
