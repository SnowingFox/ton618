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
