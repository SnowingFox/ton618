package turn_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func (e *placeWaitEnv) moreThread(title string) protocol.Thread {
	e.t.Helper()
	th, err := e.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: e.ws, TargetID: db.CloudTargetID(e.ws), ProjectID: e.th.ProjectID, Title: title, TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, CreatedByUserID: db.DefaultUserID})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
	return th
}

// Two places. Both are taken, a third thread waits, the server stops. Then both others are paused, so there is room for two when
// the next server starts the waiting turn again: it gets its sandbox at the first try. A fourth thread has room too.
func TestATurnThatStartsAtOnceAfterARestartLeavesTheLine(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute, func(c *sandbox.Config) { c.Person.MemoryMB = 16384 })
	ctx := context.Background()
	second, fourth := e.moreThread("second"), e.moreThread("fourth")
	if _, err := e.c.StartTurn(ctx, second.ID, turn.StartTurnInput{Message: "busy too", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.start(e.c)
	e.waitsForPlace()
	e.stop(e.c)
	if !e.inLine() {
		t.Fatal("not in the line after the stop")
	}
	for _, id := range []string{e.other.ID, second.ID} {
		r, err := e.store.GetLiveThreadSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if r, err = e.svc.Pause(ctx, r.ID, sandbox.Actor{Kind: "user"}, "user"); err != nil || r.State != protocol.CloudSandboxPaused {
			t.Fatalf("pause: %s %v", r.State, err)
		}
	}
	next := e.server()
	next.SweepQueues(ctx)
	id := e.waitStarted()
	if tr, err := e.store.GetTurn(ctx, id); err != nil || tr.ThreadID != e.th.ID {
		t.Fatalf("started: %+v %v", tr, err)
	}
	next.SweepQueues(ctx)
	if e.inLine() {
		t.Error("the turn works, and its thread is still in the line")
	}
	if _, err := next.StartTurn(ctx, fourth.ID, turn.StartTurnInput{Message: "there is room", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.started:
	case <-time.After(8 * time.Second):
		next.SweepQueues(ctx)
		th, _ := e.store.GetThread(ctx, fourth.ID)
		t.Errorf("the fourth thread doesn't start although one of two places is free: %+v", th.CheckoutStatus.Place)
	}
	e.finish <- struct{}{}
	_ = next.WaitThreadIdle(ctx, e.th.ID)
}

// The agent of a turn that started again works, and the server stops once more. Now there is work, so nothing runs again by itself.
func TestASecondRestartKeepsTheWork(t *testing.T) { secondRestart(t, false) }

// With the switch that lets cut threads go on by themselves, and an answer that the agent itself wrote.
func TestASecondRestartKeepsTheWorkOfAThreadThatGoesOn(t *testing.T) { secondRestart(t, true) }

func secondRestart(t *testing.T, goesOn bool) {
	e := newPlaceWaitEnv(t, time.Minute)
	ctx := context.Background()
	e.start(e.c)
	e.waitsForPlace()
	e.stop(e.c)
	r, err := e.store.GetLiveThreadSandbox(ctx, e.other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = e.svc.Pause(ctx, r.ID, sandbox.Actor{Kind: "user"}, "user"); err != nil || r.State != protocol.CloudSandboxPaused {
		t.Fatalf("pause: %s %v", r.State, err)
	}
	// Like the real agents: cut, it says that it was cancelled.
	e.wrap = func(harness.Runner) harness.Runner {
		return &steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			if goesOn {
				cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Text: "an hour of work", Delta: "an hour of work"})
			}
			e.started <- req.TurnID
			go func() {
				ft.out = &harness.TurnOutcome{FinalText: "ok"}
				select {
				case <-e.finish:
				case <-ctx.Done():
					ft.out = &harness.TurnOutcome{Cancelled: true}
				}
				close(ft.done)
			}()
			return ft
		}}
	}
	second := e.server()
	second.SetContinueAfterRestart(goesOn)
	second.SweepQueues(ctx)
	works := e.waitStarted()
	if _, err := e.store.Pool().Exec(ctx, `INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
		VALUES ('answer-' || $2, $1, $2, 'text', 900, jsonb_build_object('id', 'answer-' || $2, 'threadId', $1::text, 'turnId', $2::text, 'kind', 'text', 'seq', 900, 'text', 'an hour of work'), NOW(), NOW())`, e.th.ID, works); err != nil {
		t.Fatal(err)
	}
	e.stop(second) // the next deploy
	if got, err := e.store.GetTurn(ctx, works); err != nil || got.ErrorCode != turn.ServerRestartedCode || e.inLine() {
		t.Errorf("cut while its agent worked: %s %q, in the line %v, %v", got.Status, got.ErrorCode, e.inLine(), err)
	}
	third := e.server()
	third.SetContinueAfterRestart(goesOn)
	third.SweepQueues(ctx)
	select {
	case id := <-e.started:
		tr, _ := e.store.GetTurn(ctx, id)
		_, gone := e.store.GetTurn(ctx, works)
		var blocks int
		if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM thread_blocks WHERE id = 'answer-' || $1`, works).Scan(&blocks); err != nil {
			t.Fatal(err)
		}
		t.Errorf("the message %q runs again by itself in turn %s; the turn that worked: %v; its answer: %d rows", tr.UserMessage, id, gone, blocks)
		e.finish <- struct{}{}
		_ = third.WaitThreadIdle(ctx, e.th.ID)
	case <-time.After(time.Second): // Retry stays, as for every cut turn
	}
}

// After the restart a person writes before the sweep comes. That turn gets its sandbox at once.
func TestANewMessageAfterARestartLeavesTheLine(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute, func(c *sandbox.Config) { c.Person.MemoryMB = 16384 })
	ctx := context.Background()
	second, fourth := e.moreThread("second"), e.moreThread("fourth")
	if _, err := e.c.StartTurn(ctx, second.ID, turn.StartTurnInput{Message: "busy too", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.start(e.c)
	e.waitsForPlace()
	e.stop(e.c)
	for _, id := range []string{e.other.ID, second.ID} {
		r, err := e.store.GetLiveThreadSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = e.svc.Pause(ctx, r.ID, sandbox.Actor{Kind: "user"}, "user"); err != nil {
			t.Fatal(err)
		}
	}
	next := e.server()
	res, err := next.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "newer", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("send: %+v %v", res, err)
	}
	e.waitStarted()
	next.SweepQueues(ctx)
	if e.inLine() {
		t.Error("the newer turn works, and its thread is still in the line")
	}
	if _, err := next.StartTurn(ctx, fourth.ID, turn.StartTurnInput{Message: "there is room", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.started:
	case <-time.After(8 * time.Second):
		t.Error("the fourth thread waits although one of two places is free")
	}
}

// Also a row that was left behind for whatever reason: a turn with work in it never starts again by itself.
func TestATurnWithWorkNeverStartsAgain(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute)
	ctx := context.Background()
	tr := e.start(e.c)
	e.waitsForPlace()
	e.stop(e.c)
	if _, err := e.store.Pool().Exec(ctx, `INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
		VALUES ('work-' || $2, $1, $2, 'text', 900, '{}', NOW(), NOW())`, e.th.ID, tr.ID); err != nil {
		t.Fatal(err)
	}
	e.server().SweepQueues(ctx)
	if got, err := e.store.GetTurn(ctx, tr.ID); err != nil || got.ErrorCode != turn.ServerRestartedCode || e.inLine() {
		t.Errorf("the turn: %s %q, in the line %v, %v", got.Status, got.ErrorCode, e.inLine(), err)
	}
}
