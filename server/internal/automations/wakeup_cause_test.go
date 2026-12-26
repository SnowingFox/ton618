package automations_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The turn that a timer starts goes back to how the person who set it was signed in, and is not their own message (TON-528).
func TestATimerKeepsHowItsPersonWasSignedIn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	set := protocol.Cause{By: db.DefaultUserID, Via: protocol.SignInDesktop, Directly: true}
	if _, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, Message: "look again", FireAt: f.clock.Add(2 * time.Minute),
		Source: protocol.WakeupSourceTimer, CreatedBy: db.DefaultUserID, Cause: set}); err != nil {
		t.Fatal(err)
	}
	*f.clock = f.clock.Add(3 * time.Minute)
	f.svc.Tick(ctx)
	if f.send.count() != 1 || f.send.calls[0].Cause() != set.Follows() {
		t.Fatalf("sent %+v, want one with %+v", f.send.calls, set.Follows())
	}
}
