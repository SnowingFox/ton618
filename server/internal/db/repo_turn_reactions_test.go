package db_test

import (
	"context"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestToggleTurnReactionAtomicConcurrentParityAndPerMessageIsolation(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Reactions Test", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	tr, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    th.ID,
		UserID:      db.DefaultUserID,
		UserMessage: "check double click",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}

	// 1. Even number (2) of concurrent toggles on the same (turn, messageKey, user, emoji)
	// simulates a double-click and must ALWAYS end inactive across repeated rounds.
	for round := 0; round < 10; round++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := store.ToggleTurnReaction(ctx, th.ID, tr.ID, "user", db.DefaultUserID, "👍")
				if err != nil {
					errs <- err
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d toggle error: %v", round, err)
		}
		got, err := store.ListTurnReactions(ctx, th.ID, tr.ID, "user")
		if err != nil {
			t.Fatalf("list reactions: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("round %d: expected 0 reactions after 2 concurrent toggles, got %d (%+v)", round, len(got), got)
		}
	}

	// 2. Odd number (3) of concurrent toggles on "assistant" leaves exactly 1 active reaction,
	// while concurrently adding 1 toggle on "user" keeps both message keys completely independent.
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := store.ToggleTurnReaction(ctx, th.ID, tr.ID, "assistant", db.DefaultUserID, "🎉"); err != nil {
				t.Errorf("assistant toggle: %v", err)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		if _, err := store.ToggleTurnReaction(ctx, th.ID, tr.ID, "user", db.DefaultUserID, "👍"); err != nil {
			t.Errorf("user toggle: %v", err)
		}
	}()
	close(start)
	wg.Wait()

	userReactions, err := store.ListTurnReactions(ctx, th.ID, tr.ID, "user")
	if err != nil || len(userReactions) != 1 || userReactions[0].Emoji != "👍" {
		t.Fatalf("user reactions = %+v (%v)", userReactions, err)
	}
	assistantReactions, err := store.ListTurnReactions(ctx, th.ID, tr.ID, "assistant")
	if err != nil || len(assistantReactions) != 1 || assistantReactions[0].Emoji != "🎉" {
		t.Fatalf("assistant reactions = %+v (%v)", assistantReactions, err)
	}
}

func TestListTurnReactionsForTurnsBatchAndIsolation(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	thA, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Batch Reactions A", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create thread A: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thA.ID) })

	thB, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Batch Reactions B", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create thread B: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thB.ID) })

	t1, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: thA.ID, UserID: db.DefaultUserID, UserMessage: "one", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatalf("create t1: %v", err)
	}
	t2, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: thA.ID, UserID: db.DefaultUserID, UserMessage: "two", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatalf("create t2: %v", err)
	}
	t3, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: thA.ID, UserID: db.DefaultUserID, UserMessage: "three", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatalf("create t3: %v", err)
	}
	tOther, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: thB.ID, UserID: db.DefaultUserID, UserMessage: "other", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatalf("create tOther: %v", err)
	}

	if _, err := store.ToggleTurnReaction(ctx, thA.ID, t1.ID, "user", db.DefaultUserID, "👍"); err != nil {
		t.Fatalf("toggle t1 user: %v", err)
	}
	if _, err := store.ToggleTurnReaction(ctx, thA.ID, t1.ID, "assistant", db.DefaultUserID, "🎉"); err != nil {
		t.Fatalf("toggle t1 assistant: %v", err)
	}
	if _, err := store.ToggleTurnReaction(ctx, thA.ID, t3.ID, "assistant", db.DefaultUserID, "❤️"); err != nil {
		t.Fatalf("toggle t3 assistant: %v", err)
	}
	if _, err := store.ToggleTurnReaction(ctx, thB.ID, tOther.ID, "assistant", db.DefaultUserID, "👀"); err != nil {
		t.Fatalf("toggle tOther: %v", err)
	}

	empty, err := store.ListTurnReactionsForTurns(ctx, thA.ID, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty batch = %+v (%v)", empty, err)
	}

	batch, err := store.ListTurnReactionsForTurns(ctx, thA.ID, []string{t1.ID, t2.ID, t3.ID, tOther.ID})
	if err != nil {
		t.Fatalf("ListTurnReactionsForTurns: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("expected 3 reactions scoped to thread A, got %d: %+v", len(batch), batch)
	}
	for _, r := range batch {
		if r.ThreadID != thA.ID {
			t.Fatalf("leaked cross-thread reaction: %+v", r)
		}
	}

	windowOnly, err := store.ListTurnReactionsForTurns(ctx, thA.ID, []string{t2.ID, t3.ID})
	if err != nil {
		t.Fatalf("ListTurnReactionsForTurns window: %v", err)
	}
	if len(windowOnly) != 1 || windowOnly[0].TurnID != t3.ID || windowOnly[0].Emoji != "❤️" {
		t.Fatalf("expected only t3 reaction, got %+v", windowOnly)
	}
}

func TestBotTurnReactionsAttributionCoexistenceAndConstraints(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	capTh, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Captain AAA", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create captain thread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), capTh.ID) })

	tr, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    capTh.ID,
		UserID:      db.DefaultUserID,
		UserMessage: "cool",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}

	botActor := db.TurnReactionActor{Kind: protocol.ReactionActorBot, BotID: capTh.ID}

	// Bot reacts 👍 on user bubble without needing a users(id) row.
	if err := store.SetTurnReactionByActor(ctx, capTh.ID, tr.ID, "user", botActor, "👍"); err != nil {
		t.Fatalf("bot set reaction: %v", err)
	}
	// Repeating SetTurnReactionByActor is idempotent.
	if err := store.SetTurnReactionByActor(ctx, capTh.ID, tr.ID, "user", botActor, "👍"); err != nil {
		t.Fatalf("bot repeat set reaction: %v", err)
	}

	// Human user ALSO reacts 👍 on the same (turn, messageKey) without collision.
	if _, err := store.ToggleTurnReaction(ctx, capTh.ID, tr.ID, "user", db.DefaultUserID, "👍"); err != nil {
		t.Fatalf("human toggle reaction: %v", err)
	}

	got, err := store.ListTurnReactions(ctx, capTh.ID, tr.ID, "user")
	if err != nil {
		t.Fatalf("list reactions: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 reactions (1 bot + 1 user), got %d: %+v", len(got), got)
	}
	var sawBot, sawUser bool
	for _, r := range got {
		if r.ActorKind == protocol.ReactionActorBot {
			sawBot = true
			if r.BotID != capTh.ID || r.UserID != "" || r.UserName != "Captain AAA" || r.Emoji != "👍" {
				t.Fatalf("unexpected bot reaction row: %+v", r)
			}
		} else {
			sawUser = true
			if r.ActorKind != protocol.ReactionActorUser || r.UserID != db.DefaultUserID || r.BotID != "" {
				t.Fatalf("unexpected user reaction row: %+v", r)
			}
		}
	}
	if !sawBot || !sawUser {
		t.Fatalf("expected both bot and user reactions, got %+v", got)
	}

	// Concurrent bot toggles on 🎉 maintain exact parity.
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := store.ToggleTurnReactionByActor(ctx, capTh.ID, tr.ID, "user", botActor, "🎉"); err != nil {
				t.Errorf("concurrent bot toggle: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	// Clearing bot's reactions removes only bot's row and leaves human's 👍 intact.
	if err := store.SetTurnReactionByActor(ctx, capTh.ID, tr.ID, "user", botActor, ""); err != nil {
		t.Fatalf("clear bot reaction: %v", err)
	}
	afterClear, err := store.ListTurnReactionsForTurns(ctx, capTh.ID, []string{tr.ID})
	if err != nil {
		t.Fatalf("batch list after bot clear: %v", err)
	}
	if len(afterClear) != 1 || afterClear[0].ActorKind != protocol.ReactionActorUser || afterClear[0].UserID != db.DefaultUserID {
		t.Fatalf("expected only human reaction after bot clear, got %+v", afterClear)
	}

	// Check constraint rejects mixed/invalid actor rows.
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO turn_reactions (turn_id, thread_id, message_key, actor_kind, user_id, bot_id, emoji)
		VALUES ($1, $2, 'user', 'bot', $3, $4, '👀')`,
		tr.ID, capTh.ID, db.DefaultUserID, capTh.ID); err == nil {
		t.Fatal("expected turn_reactions_actor_check to reject bot row with non-null user_id")
	}
}
