package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-346 review v3: clearing a stale checkout failure is one conditional write. It clears only
// the exact failure the caller saw, never a newer one written in between.
func TestClearThreadCheckoutFailureIsConditional(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	thread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
		Title: "Checkout clear", Harness: protocol.HarnessClaudeCode, Effort: protocol.EffortHigh,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thread.ID) })

	failA := protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseError, Repo: "web", Error: "Couldn't check out main: A",
		Fix: protocol.CheckoutFixRetry, StartedAt: "2026-12-22T01:00:00Z", UpdatedAt: "2026-12-22T01:00:01Z",
		Steps: []protocol.CheckoutStep{{ID: "worktree", Label: "Check out", Status: protocol.CheckoutStepError, Detail: "main"}}}
	failB := failA
	failB.Error, failB.UpdatedAt = "Couldn't check out main: B", "2026-12-22T01:00:09Z"

	// A newer failure replaced A: clearing A changes nothing.
	if err := store.SetThreadCheckoutStatus(ctx, thread.ID, &failB); err != nil {
		t.Fatal(err)
	}
	cleared, err := store.ClearThreadCheckoutFailure(ctx, thread.ID, failA)
	if err != nil || cleared {
		t.Fatalf("clear of a replaced failure: cleared=%v err=%v, want false", cleared, err)
	}
	got, _ := store.GetThread(ctx, thread.ID)
	if got.CheckoutStatus == nil || got.CheckoutStatus.Error != failB.Error {
		t.Fatalf("status = %+v, want failure B kept", got.CheckoutStatus)
	}

	// The same failure (as read back from the database) is cleared, once.
	cleared, err = store.ClearThreadCheckoutFailure(ctx, thread.ID, *got.CheckoutStatus)
	if err != nil || !cleared {
		t.Fatalf("clear of the shown failure: cleared=%v err=%v, want true", cleared, err)
	}
	if got, _ = store.GetThread(ctx, thread.ID); got.CheckoutStatus != nil {
		t.Fatalf("status after clear = %+v, want none", got.CheckoutStatus)
	}
	if cleared, _ = store.ClearThreadCheckoutFailure(ctx, thread.ID, failB); cleared {
		t.Fatal("a second clear reported a change")
	}
}

// The race the review reproduced: failure B is being written (uncommitted) while the clear of A
// runs. The clear waits on the row lock, then sees B and leaves it.
func TestClearThreadCheckoutFailureLosesToAConcurrentNewerFailure(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	thread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
		Title: "Checkout clear race", Harness: protocol.HarnessClaudeCode, Effort: protocol.EffortHigh,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thread.ID) })
	failA := protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseError, Error: "A", UpdatedAt: "2026-12-22T01:00:01Z"}
	if err := store.SetThreadCheckoutStatus(ctx, thread.ID, &failA); err != nil {
		t.Fatal(err)
	}
	seen, _ := store.GetThread(ctx, thread.ID)

	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `UPDATE threads SET checkout_status = '{"phase":"error","error":"B","updatedAt":"2026-12-22T01:00:09Z"}'::jsonb WHERE id = $1`, thread.ID); err != nil {
		t.Fatal(err)
	}
	type result struct {
		cleared bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		c, e := store.ClearThreadCheckoutFailure(ctx, thread.ID, *seen.CheckoutStatus)
		done <- result{c, e}
	}()
	select {
	case r := <-done:
		t.Fatalf("the clear did not wait for the concurrent write: %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || r.cleared {
		t.Fatalf("clear after a concurrent newer failure: %+v, want not cleared", r)
	}
	got, _ := store.GetThread(ctx, thread.ID)
	if got.CheckoutStatus == nil || got.CheckoutStatus.Error != "B" {
		t.Fatalf("status = %+v, want the newer failure B", got.CheckoutStatus)
	}
}
