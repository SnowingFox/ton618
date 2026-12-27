package turn_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// placeWaitEnv is gitWaitEnv with one place for the person, and another thread of theirs that works there.
type placeWaitEnv struct {
	*gitWaitEnv
	c     *turn.Coordinator
	other protocol.Thread
}

func newPlaceWaitEnv(t *testing.T, most time.Duration, mutate ...func(*sandbox.Config)) *placeWaitEnv {
	t.Helper()
	t.Cleanup(turn.SetPlaceWaitForTest(20*time.Millisecond, most))
	e := &placeWaitEnv{gitWaitEnv: newGitWaitEnv(t, func(int) (turn.GitAccess, error) { return mayRead, nil }, func(c *sandbox.Config) {
		c.MaxRunning, c.Person.MemoryMB, c.PausedRetention = 0, 8192, time.Hour // one of 8 GB
		for _, m := range mutate {
			m(c)
		}
	})}
	ctx := context.Background()
	th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.CloudTargetID(e.ws), ProjectID: e.th.ProjectID, Title: "other", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, CreatedByUserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
	e.other, e.c = th, e.server()
	if _, err := e.c.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "busy", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	return e
}

// waitsForPlace returns what the stored thread says while its turn waits: a page that is opened now reads the same.
func (e *placeWaitEnv) waitsForPlace() protocol.CheckoutPlace {
	e.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		th, err := e.store.GetThread(context.Background(), e.th.ID)
		if err != nil {
			e.t.Fatal(err)
		}
		if st := th.CheckoutStatus; st != nil && st.Place != nil {
			if st.Phase != protocol.CheckoutPhasePreparing || st.Error != "" || !strings.Contains(st.Step, "one of your cloud threads") || th.Status != protocol.ThreadStatusRunning {
				e.t.Errorf("while it waits: thread %s, %+v", th.Status, st)
			}
			return *st.Place
		}
	}
	e.t.Fatal("the turn doesn't wait")
	return protocol.CheckoutPlace{}
}

// All of a person's threads work: the next one waits, says for what, and starts by itself when one is done. What is sent
// meanwhile is stored.
func TestCloudTurnWaitsForAPlace(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute)
	ctx := context.Background()
	tr := e.start(e.c)
	p := e.waitsForPlace()
	until, err := time.Parse(time.RFC3339, p.Until)
	if err != nil || p.Scope != "person" || p.Unit != "memory" || p.UsedMB != 8192 || p.LimitMB != 8192 || p.NeedMB != 8192 || time.Until(until) > time.Minute || time.Until(until) < 40*time.Second {
		t.Errorf("place %+v, %v", p, err)
	}
	res, err := e.c.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID})
	if err != nil || res.Queued == nil {
		t.Fatalf("send = %+v, %v, want it stored", res, err)
	}
	if n := e.sandboxes(); n != 0 {
		t.Errorf("%d sandboxes while it waits", n)
	}
	e.finish <- struct{}{} // the other one is done
	if id := e.waitStarted(); id != tr.ID {
		t.Fatalf("turn %s started, want %s", id, tr.ID)
	}
	if r, err := e.store.GetLiveThreadSandbox(ctx, e.other.ID); err != nil || r.State != protocol.CloudSandboxPaused {
		t.Errorf("the other thread's sandbox: %s, %v", r.State, err)
	}
	if th, err := e.store.GetThread(ctx, e.th.ID); err != nil || (th.CheckoutStatus != nil && th.CheckoutStatus.Place != nil) {
		t.Errorf("it still waits: %+v, %v", th.CheckoutStatus, err)
	}
	e.finish <- struct{}{}
	next := e.waitStarted()
	if got, err := e.store.GetTurn(ctx, next); err != nil || got.UserMessage != "and this" {
		t.Errorf("the next turn: %q, %v", got.UserMessage, err)
	}
	if got, err := e.store.GetTurn(ctx, tr.ID); err != nil || got.Status != protocol.TurnStatusCompleted {
		t.Errorf("the turn that waited: %s %q, %v", got.Status, got.ErrorMessage, err)
	}
	e.finish <- struct{}{}
	e.ends(e.c, next)
}

// At the limit of how many run at once it waits in the same way, and says the number (TON-495).
func TestCloudTurnWaitsForOneOfSoManySandboxes(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute, func(c *sandbox.Config) { c.Person.MemoryMB, c.Person.Running = 0, 1 })
	tr := e.start(e.c)
	if p := e.waitsForPlace(); p.Scope != "person" || p.Unit != "count" || p.Used != 1 || p.Limit != 1 || p.LimitMB != 0 {
		t.Errorf("place %+v", p)
	}
	if line := e.line(); line != "1 of 1 sandboxes running. Waiting for one of your cloud threads to finish" {
		t.Errorf("the thread says %q", line)
	}
	if r, err := e.store.GetLiveThreadSandbox(context.Background(), e.other.ID); err != nil || r.State != protocol.CloudSandboxRunning {
		t.Errorf("the one that works: %s, %v", r.State, err)
	}
	e.finish <- struct{}{} // the other one is done
	if id := e.waitStarted(); id != tr.ID {
		t.Fatalf("turn %s started, want %s", id, tr.ID)
	}
	e.finish <- struct{}{}
	if got, _ := e.ends(e.c, tr.ID); got.Status != protocol.TurnStatusCompleted {
		t.Errorf("the turn that waited: %s %q", got.Status, got.ErrorMessage)
	}
}

func TestWhatEndsTheWaitForAPlace(t *testing.T) {
	ctx := context.Background()
	t.Run("stop", func(t *testing.T) {
		e := newPlaceWaitEnv(t, time.Minute)
		tr := e.start(e.c)
		e.waitsForPlace()
		at := time.Now()
		if err := e.c.CancelTurn(ctx, e.th.ID); err != nil {
			t.Fatal(err)
		}
		if got, shows := e.ends(e.c, tr.ID); got.Status != protocol.TurnStatusCancelled || got.ErrorCode != "" || shows != nil || e.sandboxes() != 0 || time.Since(at) > 3*time.Second {
			t.Errorf("turn %s %q after %s, thread shows %+v", got.Status, got.ErrorCode, time.Since(at), shows)
		}
	})
	t.Run("the server hands over", func(t *testing.T) {
		e := newPlaceWaitEnv(t, time.Minute)
		tr := e.start(e.c)
		e.waitsForPlace()
		// Another one waits behind it. It never gets to ask for a sandbox, and ends all the same.
		third, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.CloudTargetID(e.ws), ProjectID: e.th.ProjectID, Title: "third", TitleSource: "user",
			Harness: protocol.HarnessClaudeCode, CreatedByUserID: db.DefaultUserID})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), third.ID) })
		behind, err := e.c.StartTurn(ctx, third.ID, turn.StartTurnInput{Message: "me too", UserID: db.DefaultUserID})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		e.c.SetCrewWakeForwarder(func(string, string, *protocol.MessageSource) {})
		e.cutWithRetry(e.c, tr.ID)
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = e.c.WaitThreadIdle(wctx, third.ID)
		if got, err := e.store.GetTurn(ctx, behind.ID); err != nil || got.Status != protocol.TurnStatusCancelled || got.ErrorCode != turn.ServerRestartedCode {
			t.Errorf("the one behind it: %s %q, %v", got.Status, got.ErrorCode, err)
		}
	})
	t.Run("new turns are held", func(t *testing.T) {
		e := newPlaceWaitEnv(t, time.Minute)
		tr := e.start(e.c)
		e.waitsForPlace()
		if _, err := e.store.StartTurnHold(ctx, "test", 5); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = e.store.EndTurnHold(context.Background(), "test") })
		e.cutWithRetry(e.c, tr.ID)
	})
	t.Run("the time is over", func(t *testing.T) {
		e := newPlaceWaitEnv(t, 300*time.Millisecond)
		tr := e.start(e.c)
		got, shows := e.ends(e.c, tr.ID)
		if got.Status != protocol.TurnStatusFailed || got.ErrorCode != protocol.CloudErrLimitReached || !strings.Contains(got.ErrorMessage, "kept working for 30 minutes") || got.SandboxRequestID != "" ||
			shows == nil || shows.Phase != protocol.CheckoutPhaseError || shows.Place != nil || e.sandboxes() != 0 {
			t.Errorf("turn %s %s %q, request %q, thread shows %+v", got.Status, got.ErrorCode, got.ErrorMessage, got.SandboxRequestID, shows)
		}
		if automations.IsQuotaOrRateLimitError(got.ErrorCode, got.ErrorMessage) {
			t.Error("an automation would take it for a model's limit")
		}
	})
	t.Run("the sender lost access", func(t *testing.T) {
		e := newPlaceWaitEnv(t, time.Minute)
		tr := e.start(e.c)
		e.waitsForPlace()
		e.c.SetQueuedSenderCheck(func(context.Context, protocol.Thread, string) error { return turn.ErrSenderLostAccess })
		if got, _ := e.ends(e.c, tr.ID); got.Status != protocol.TurnStatusFailed || !strings.Contains(got.ErrorMessage, "can no longer write") || e.sandboxes() != 0 {
			t.Errorf("turn %s %q", got.Status, got.ErrorMessage)
		}
	})
}

// We counted a place, and the provider has none: the turn waits as well. What is sent then is stored and survives a
// hand-over (TH-2784).
func TestAMessageWhileTheProviderIsFull(t *testing.T) {
	for _, op := range []string{"create", "connect"} {
		t.Run(op, func(t *testing.T) {
			t.Cleanup(turn.SetPlaceWaitForTest(100*time.Millisecond, time.Minute))
			ctx := context.Background()
			e := newGitWaitEnv(t, func(int) (turn.GitAccess, error) { return mayRead, nil }, func(c *sandbox.Config) { c.PausedRetention = time.Hour })
			if op == "connect" {
				st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.th.ID, OwnerUserID: db.DefaultUserID, TurnID: "before"})
				if err != nil {
					t.Fatal(err)
				}
				e.svc.Hold(ctx, st, "before", "before")(ctx)
				if _, err = e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: db.DefaultUserID}, "user"); err != nil {
					t.Fatal(err)
				}
			}
			full := make([]error, 500)
			for i := range full {
				full[i] = &sandbox.ProviderError{Op: op, Kind: sandbox.ErrNoRoom, Reason: "memory", Message: "no room"}
			}
			e.drv.FailNext(op, full...)
			c := e.server()
			tr := e.start(c)
			e.waitsFor("Cloud is busy. Waiting for a place")
			res, err := c.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{UserID: db.DefaultUserID, Message: "keep this too"})
			if err != nil || res.Queued == nil {
				t.Errorf("send = %+v, %v, want it stored", res, err)
			}
			c.SetCrewWakeForwarder(func(string, string, *protocol.MessageSource) {})
			if got, _ := e.ends(c, tr.ID); got.ErrorCode != turn.ServerRestartedCode || got.UserMessage != "work" {
				t.Errorf("the turn: %s %q", got.ErrorCode, got.UserMessage)
			}
			if q, err := e.store.ListThreadQueuedMessages(ctx, e.th.ID); err != nil || len(q) != 1 || q[0].Message != "keep this too" {
				t.Errorf("stored after the hand-over: %+v, %v", q, err)
			}
		})
	}
}

// Cloud has no room for anybody (TON-546): the turn waits with Stop like at any other limit, and starts by itself.
func TestATurnWaitsWhileCloudIsFull(t *testing.T) {
	for _, op := range []string{"create", "connect"} {
		t.Run(op, func(t *testing.T) {
			t.Cleanup(turn.SetPlaceWaitForTest(20*time.Millisecond, time.Minute))
			ctx := context.Background()
			e := newGitWaitEnv(t, func(int) (turn.GitAccess, error) { return mayRead, nil }, func(c *sandbox.Config) { c.PausedRetention = time.Hour })
			if op == "connect" {
				st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.th.ID, OwnerUserID: db.DefaultUserID, TurnID: "before"})
				if err != nil {
					t.Fatal(err)
				}
				e.svc.Hold(ctx, st, "before", "before")(ctx)
				if _, err = e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: db.DefaultUserID}, "user"); err != nil {
					t.Fatal(err)
				}
			}
			full := make([]error, 5)
			for i := range full {
				full[i] = &sandbox.ProviderError{Op: op, Kind: sandbox.ErrNoRoom, Reason: "balance", Message: "no room at the provider right now"}
			}
			e.drv.FailNext(op, full...)
			c := e.server()
			tr := e.start(c)
			e.waitsFor("Cloud is busy. Waiting for a place")
			if id := e.waitStarted(); id != tr.ID {
				t.Errorf("turn %s started, want %s", id, tr.ID)
			}
			th, err := e.store.GetThread(ctx, e.th.ID)
			if err != nil || th.CheckoutStatus == nil || th.CheckoutStatus.Place != nil {
				t.Errorf("after the wait the thread shows %+v, %v", th.CheckoutStatus, err)
			}
		})
	}
}

// The wait ends at the time that the page shows, also when the next try would come later (TON-561).
func TestTheWaitForAPlaceEndsOnTime(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute)
	t.Cleanup(turn.SetPlaceWaitForTest(time.Minute, 500*time.Millisecond))
	tr := e.start(e.c)
	if got, _ := e.ends(e.c, tr.ID); got.Status != protocol.TurnStatusFailed || got.ErrorCode != protocol.CloudErrLimitReached {
		t.Errorf("turn %s %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
	}
}
