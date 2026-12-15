package turn

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestActiveTurnReadersSnapshotUnderLock (TON-13): StartTurn inserts a placeholder into
// c.active and fills in turnID and normalizer later under c.mu. RecordGatewayError,
// ActiveTurnWaitingOn and StopTask must read those fields while they still hold c.mu, or
// `go test -race` reports a data race against that write.
func TestActiveTurnReadersSnapshotUnderLock(t *testing.T) {
	c := NewCoordinator(newCheckoutTestStore(), nil, nil, nil, nil)
	placeholder := &managedTurn{threadID: "thread-1", done: make(chan struct{})}
	c.mu.Lock()
	c.active["thread-1"] = placeholder
	c.mu.Unlock()

	norm := NewNormalizer(newCheckoutTestStore(), nil, protocol.Thread{ID: "thread-1"}, "turn-1", "", "")
	ctx := context.Background()

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		// The same write StartTurn does once the turn row exists, after the readers have run
		// (a sleep is no happens-before edge, so an unlocked read before it is still a race).
		time.Sleep(20 * time.Millisecond)
		c.mu.Lock()
		placeholder.turnID = "turn-1"
		placeholder.normalizer = norm
		c.mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		c.RecordGatewayError("thread-1", "turn-1", "out_of_credits", "no credits")
	}()
	go func() {
		defer wg.Done()
		_ = c.ActiveTurnWaitingOn("thread-1")
	}()
	go func() {
		defer wg.Done()
		_ = c.StopTask(ctx, "thread-1", "task-1")
	}()
	wg.Wait()

	if got := c.ActiveTurnWaitingOn("thread-1"); got != 0 {
		t.Fatalf("ActiveTurnWaitingOn = %d, want 0 with no background tasks", got)
	}
	// Once the placeholder is filled in, a gateway error for this turn is recorded and one
	// for another turn is ignored.
	c.RecordGatewayError("thread-1", "other-turn", "rate_limited", "ignored")
	c.RecordGatewayError("thread-1", "turn-1", "out_of_credits", "no credits")
	placeholder.gwErrMu.Lock()
	code := placeholder.gwErrCode
	placeholder.gwErrMu.Unlock()
	if code != "out_of_credits" {
		t.Fatalf("gateway error code = %q, want out_of_credits", code)
	}
}
