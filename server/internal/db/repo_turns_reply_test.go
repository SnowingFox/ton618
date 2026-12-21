package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestTurnReplyToPersistenceAndQueuedWorkstreamMessages(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	th, err := store.CreateThread(ctx, protocol.Thread{
		ID:          uuid.NewString(),
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "aaa",
		IsCaptain:   true,
		CaptainKind: protocol.CaptainKindWorkstream,
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-sonnet-5-5",
		RouteID:     "official",
		Status:      protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	t1, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    th.ID,
		UserMessage: "Run smoke test",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn t1: %v", err)
	}
	if t1.ReplyTo != nil {
		t.Fatalf("expected nil ReplyTo on t1, got %+v", t1.ReplyTo)
	}

	wantReply := &protocol.TurnReplyRef{
		TurnID:     t1.ID,
		MessageKey: "assistant",
		SenderName: "aaa",
		Preview:    "TON-5 冒烟测试过了，全绿：bash、read",
	}
	t2, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    th.ID,
		UserMessage: "cool",
		ReplyTo:     wantReply,
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateTurn t2: %v", err)
	}
	if t2.ReplyTo == nil || *t2.ReplyTo != *wantReply {
		t.Fatalf("CreateTurn returned replyTo=%+v, want %+v", t2.ReplyTo, wantReply)
	}

	gotT2, err := store.GetTurn(ctx, t2.ID)
	if err != nil {
		t.Fatalf("GetTurn t2: %v", err)
	}
	if gotT2.ReplyTo == nil || *gotT2.ReplyTo != *wantReply {
		t.Fatalf("GetTurn replyTo=%+v, want %+v", gotT2.ReplyTo, wantReply)
	}

	updatedT2, err := store.UpdateTurnStatus(ctx, t2.ID, protocol.TurnStatusCompleted, "", "", nil)
	if err != nil {
		t.Fatalf("UpdateTurnStatus t2: %v", err)
	}
	if updatedT2.ReplyTo == nil || *updatedT2.ReplyTo != *wantReply {
		t.Fatalf("UpdateTurnStatus replyTo=%+v, want %+v", updatedT2.ReplyTo, wantReply)
	}

	detail, err := store.GetThreadDetailWindow(ctx, th.ID, db.ThreadDetailOptions{LimitTurns: 10})
	if err != nil {
		t.Fatalf("GetThreadDetailWindow: %v", err)
	}
	if len(detail.Turns) != 2 || detail.Turns[1].ReplyTo == nil || *detail.Turns[1].ReplyTo != *wantReply {
		t.Fatalf("GetThreadDetailWindow turns[1].ReplyTo=%+v, want %+v", detail.Turns[1].ReplyTo, wantReply)
	}

	t3, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    th.ID,
		UserMessage: "latest turn",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn t3: %v", err)
	}
	hist, err := store.ListThreadHistoryPage(ctx, th.ID, t3.TurnIndex, 10, true)
	if err != nil {
		t.Fatalf("ListThreadHistoryPage: %v", err)
	}
	if len(hist.Turns) != 2 || hist.Turns[1].ReplyTo == nil || *hist.Turns[1].ReplyTo != *wantReply {
		t.Fatalf("ListThreadHistoryPage turns[1].ReplyTo=%+v, want %+v", hist.Turns[1].ReplyTo, wantReply)
	}

	// Queued workstream messages preserve ReplyTo and do not merge across distinct reply targets.
	q1, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{
		ThreadID:     th.ID,
		SenderUserID: "user-bob",
		Message:      "follow up on t1",
		ReplyTo:      wantReply,
	}, db.DefaultWorkspaceID)
	if err != nil {
		t.Fatalf("EnqueueThreadMessage q1: %v", err)
	}
	if q1.ReplyTo == nil || *q1.ReplyTo != *wantReply {
		t.Fatalf("q1.ReplyTo=%+v, want %+v", q1.ReplyTo, wantReply)
	}
	q2, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{
		ThreadID:     th.ID,
		SenderUserID: "user-bob",
		Message:      "separate plain note",
	}, db.DefaultWorkspaceID)
	if err != nil {
		t.Fatalf("EnqueueThreadMessage q2: %v", err)
	}

	listed, err := store.ListThreadQueuedMessages(ctx, th.ID)
	if err != nil {
		t.Fatalf("ListThreadQueuedMessages: %v", err)
	}
	if len(listed) != 2 || listed[0].ReplyTo == nil || *listed[0].ReplyTo != *wantReply || listed[1].ReplyTo != nil {
		t.Fatalf("unexpected listed queued messages: %+v", listed)
	}

	claimed, err := store.ClaimThreadQueuedRun(ctx, th.ID)
	if err != nil {
		t.Fatalf("ClaimThreadQueuedRun: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != q1.ID || claimed[0].ReplyTo == nil || *claimed[0].ReplyTo != *wantReply {
		t.Fatalf("expected only q1 in first run (distinct reply target from q2), got %+v", claimed)
	}
	if err := store.RequeueThreadMessages(ctx, db.DefaultWorkspaceID, claimed); err != nil {
		t.Fatalf("RequeueThreadMessages: %v", err)
	}
	listedAfterRequeue, err := store.ListThreadQueuedMessages(ctx, th.ID)
	if err != nil {
		t.Fatalf("ListThreadQueuedMessages after requeue: %v", err)
	}
	if len(listedAfterRequeue) != 2 || listedAfterRequeue[0].ID != q1.ID || listedAfterRequeue[0].ReplyTo == nil || *listedAfterRequeue[0].ReplyTo != *wantReply || listedAfterRequeue[1].ID != q2.ID {
		t.Fatalf("unexpected queued messages after requeue: %+v", listedAfterRequeue)
	}
}
