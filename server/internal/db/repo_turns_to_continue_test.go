package db_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Stop and the server that writes down that a thread goes on meet at the same moment. Whoever is first, a Stop
// that is through leaves nothing behind, also when the end of the turn is written again afterwards.
func TestStopWinsAgainstTheEndOfACutTurn(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	left := func(turnID string) bool {
		t.Helper()
		var n int
		if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM turns_to_continue WHERE turn_id = $1`, turnID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	for round := range 25 {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
			Title: "t", Harness: protocol.HarnessClaudeCode, HarnessSessionID: "session"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		tr, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var stopped atomic.Bool
		end := func() {
			if err := store.EndCutTurn(ctx, tr.ID, protocol.TurnStatusCancelled, "server_restarted", "", nil, true, db.GoOn{UserID: db.DefaultUserID, TargetID: th.TargetID, Stopped: &stopped}); err != nil {
				t.Error(err)
			}
		}
		if round == 0 { // without a Stop there is a row: else the rest proves nothing
			if end(); !left(tr.ID) {
				t.Fatal("the thread does not go on")
			}
			if err := store.DontContinue(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			if end(); left(tr.ID) { // the answer to the first write was lost, so it is written again
				t.Error("written again after a Stop, it goes on")
			}
			continue
		}
		var wg sync.WaitGroup
		wg.Go(end)
		wg.Go(func() {
			stopped.Store(true)
			if err := store.DontContinue(ctx, th.ID); err != nil {
				t.Error(err)
			}
		})
		if wg.Wait(); left(tr.ID) {
			t.Fatalf("round %d: Stop was through, and the thread goes on", round)
		}
	}
}
