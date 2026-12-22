package automations_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A starting server takes the leader for dead when the lock's connection is quiet for long
// (soleServer in cmd/ton618-server). One round of work can take minutes: up to 50 wake-ups, each
// waiting for a turn that is still launching.
func TestLeaderUsesItsConnectionDuringALongTick(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sending, finish := make(chan struct{}), make(chan struct{})
	svc := automations.NewService(f.store, automations.Hooks{
		Send: func(context.Context, string, turn.StartTurnInput) (turn.SendResult, error) {
			close(sending)
			<-finish
			return turn.SendResult{}, nil
		},
	}, automations.Options{
		Now:  func() time.Time { return *f.clock },
		Tick: 20 * time.Millisecond, LeaderRetry: 20 * time.Millisecond, Logf: func(string, ...any) {},
	})
	if _, err := svc.ScheduleWakeup(ctx, automations.WakeupInput{
		WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, FireAt: f.clock.Add(time.Hour), Message: "look", CreatedBy: db.DefaultUserID,
	}); err != nil {
		t.Fatal(err)
	}
	*f.clock = f.clock.Add(2 * time.Hour)
	svc.Start(ctx)
	select {
	case <-sending:
	case <-time.After(10 * time.Second):
		t.Fatal("the wake-up was not delivered")
	}
	time.Sleep(time.Second)
	holder, err := f.store.AdvisoryLockHolder(ctx, automations.LeaderLockID)
	close(finish)
	if err != nil || holder == nil {
		t.Fatalf("holder = %v, err = %v", holder, err)
	}
	if holder.Quiet > 500*time.Millisecond {
		t.Fatalf("the lock's connection was quiet for %s during a tick", holder.Quiet)
	}

	// The connection still works after the round, and stopping gives the lock back.
	cancel()
	deadline := time.Now().Add(10 * time.Second)
	for {
		holder, err := f.store.AdvisoryLockHolder(context.Background(), automations.LeaderLockID)
		if err != nil {
			t.Fatal(err)
		}
		if holder == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock was not given back")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
