package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// YM-253-1: AcquireThreadIdle must atomically exclude StartTurn, SendOrSteer, RewindTurn, side
// thread turns, and concurrent retirements on the same thread until release is called, and must
// refuse when the thread or any of its side threads already holds an active turn.
func TestAcquireThreadIdleBlocksConcurrentStartTurnAndSideTurns(t *testing.T) {
	ctx := context.Background()
	store := &threadLookupStore{
		threads: map[string]protocol.Thread{
			"th-parent": {ID: "th-parent", WorkspaceID: "ws-1", Title: "Parent"},
			"th-side":   {ID: "th-side", WorkspaceID: "ws-1", ParentThreadID: "th-parent", Title: "Side"},
			"th-other":  {ID: "th-other", WorkspaceID: "ws-1", Title: "Other"},
		},
	}
	coord := &Coordinator{
		store:  store,
		active: make(map[string]*managedTurn),
	}

	release, ok := coord.AcquireThreadIdle("th-parent")
	if !ok || release == nil {
		t.Fatalf("expected AcquireThreadIdle on idle thread to succeed")
	}

	// Second concurrent retirement on the same thread must be refused while first holds the lock.
	if rel2, ok2 := coord.AcquireThreadIdle("th-parent"); ok2 || rel2 != nil {
		t.Fatalf("expected concurrent AcquireThreadIdle on same thread to fail")
	}

	// StartTurn on parent thread is blocked with ErrThreadRetiring (wrapping ErrTurnAlreadyActive).
	if _, err := coord.StartTurn(ctx, "th-parent", StartTurnInput{Message: "hello"}); !errors.Is(err, ErrThreadRetiring) || !errors.Is(err, ErrTurnAlreadyActive) {
		t.Fatalf("StartTurn(th-parent) while retiring: got %v, want ErrThreadRetiring", err)
	}

	// SendOrSteer on parent thread is blocked immediately with ErrThreadRetiring.
	if _, err := coord.SendOrSteer(ctx, "th-parent", StartTurnInput{Message: "hello"}); !errors.Is(err, ErrThreadRetiring) {
		t.Fatalf("SendOrSteer(th-parent) while retiring: got %v, want ErrThreadRetiring", err)
	}

	// StartTurn on a side thread of th-parent is also blocked with ErrThreadRetiring.
	if _, err := coord.StartTurn(ctx, "th-side", StartTurnInput{Message: "side hello"}); !errors.Is(err, ErrThreadRetiring) {
		t.Fatalf("StartTurn(th-side) while parent retiring: got %v, want ErrThreadRetiring", err)
	}

	// RewindTurn on parent and side thread are blocked with ErrThreadRetiring.
	if _, err := coord.RewindTurn(ctx, "th-parent", "turn-1", false); !errors.Is(err, ErrThreadRetiring) {
		t.Fatalf("RewindTurn(th-parent) while retiring: got %v, want ErrThreadRetiring", err)
	}
	if _, err := coord.RewindTurn(ctx, "th-side", "turn-1", false); !errors.Is(err, ErrThreadRetiring) {
		t.Fatalf("RewindTurn(th-side) while parent retiring: got %v, want ErrThreadRetiring", err)
	}

	// Unrelated thread can still acquire its own retirement lock concurrently.
	relOther, okOther := coord.AcquireThreadIdle("th-other")
	if !okOther || relOther == nil {
		t.Fatalf("expected AcquireThreadIdle on unrelated thread to succeed")
	}
	relOther()

	// Releasing th-parent allows re-acquiring cleanly (and calling release twice is idempotent).
	release()
	release()

	// If a side thread has an active turn, AcquireThreadIdle on parent MUST refuse.
	coord.mu.Lock()
	coord.active["th-side"] = &managedTurn{threadID: "th-side", parentThreadID: "th-parent"}
	coord.mu.Unlock()
	if rel, ok := coord.AcquireThreadIdle("th-parent"); ok || rel != nil {
		t.Fatalf("expected AcquireThreadIdle(th-parent) to fail while side thread has active turn")
	}
	coord.mu.Lock()
	delete(coord.active, "th-side")
	coord.mu.Unlock()

	relAfter, okAfter := coord.AcquireThreadIdle("th-parent")
	if !okAfter || relAfter == nil {
		t.Fatalf("expected AcquireThreadIdle(th-parent) to succeed after side turn cleared")
	}
	relAfter()
}
