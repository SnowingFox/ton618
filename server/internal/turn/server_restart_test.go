package turn_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestShutdownEndsTurnAsServerRestarted (TON-145): a turn the server ends (shutdown, drain
// cap) is recorded as cancelled with code server_restarted, so the UI shows "Interrupted by a
// server update" with Retry, and the native session id is kept for the next message.
func TestShutdownEndsTurnAsServerRestarted(t *testing.T) {
	store := newMemStore()
	store.threads["thr-sr"] = protocol.Thread{
		ID: "thr-sr", WorkspaceID: "default", TargetID: "local-target", Title: "x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle,
	}
	started := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			cb.OnSessionID("sess-keep")
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "working"})
			close(started)
			<-ctx.Done()
			return &harness.TurnOutcome{Cancelled: true, SessionID: "sess-keep"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "thr-sr", turn.StartTurnInput{Message: "long job"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never started")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	coord.Shutdown(ctx)

	got, _ := store.GetTurn(context.Background(), rec.ID)
	if got.Status != protocol.TurnStatusCancelled || got.ErrorCode != turn.ServerRestartedCode || got.ErrorMessage == "" {
		t.Fatalf("turn after shutdown = %s/%q/%q, want cancelled/server_restarted with a message", got.Status, got.ErrorCode, got.ErrorMessage)
	}
	thr, _ := store.GetThread(context.Background(), "thr-sr")
	if thr.HarnessSessionID != "sess-keep" || thr.Status != protocol.ThreadStatusIdle {
		t.Fatalf("thread after shutdown: session=%q status=%s, want sess-keep/idle (resumable)", thr.HarnessSessionID, thr.Status)
	}
	evs, _ := store.ListEventsAfterSeq(context.Background(), "thr-sr", 0, 100)
	var cancelled *protocol.StreamEvent
	for i := range evs {
		if evs[i].Type == "turn_cancelled" {
			cancelled = &evs[i].Event
		}
	}
	if cancelled == nil || cancelled.Code != turn.ServerRestartedCode || cancelled.Reason != turn.ServerRestartedCode {
		t.Fatalf("turn_cancelled event = %+v, want code+reason server_restarted", cancelled)
	}
}

// TestUserCancelStaysPlainCancelled: a Stop by the user keeps the plain "Cancelled" (no code).
func TestUserCancelStaysPlainCancelled(t *testing.T) {
	store := newMemStore()
	store.threads["thr-uc"] = protocol.Thread{
		ID: "thr-uc", WorkspaceID: "default", TargetID: "local-target", Title: "x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle,
	}
	started := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			close(started)
			<-ctx.Done()
			return &harness.TurnOutcome{Cancelled: true}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "thr-uc", turn.StartTurnInput{Message: "job"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	<-started
	if err := coord.CancelTurn(context.Background(), "thr-uc"); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-uc")
	got, _ := store.GetTurn(context.Background(), rec.ID)
	if got.Status != protocol.TurnStatusCancelled || got.ErrorCode != "" {
		t.Fatalf("user-cancelled turn = %s/%q, want cancelled with no code", got.Status, got.ErrorCode)
	}
}
