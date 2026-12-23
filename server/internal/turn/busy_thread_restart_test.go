package turn_test

import (
	"context"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-381, on a real database: what waits behind a running turn survives the server, and people, agents,
// automations and timers keep their order.
func TestQueueOfABusyThreadSurvivesARestart(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	first := e.server()
	th := e.thread(false)
	other, err := e.store.CreateUser(ctx, protocol.User{WorkspaceID: e.ws, Name: "Other", Email: "other-" + th.ID + "@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "go", UserID: other.ID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	src := func(kind protocol.MessageSourceKind) *protocol.MessageSource {
		return &protocol.MessageSource{Kind: kind}
	}
	for _, in := range []turn.StartTurnInput{
		{Message: "from a person", UserID: db.DefaultUserID},
		{Message: "from an automation", UserID: db.DefaultUserID, AutoWake: true, Source: src(protocol.MessageSourceAutomation)},
		{Message: "from a timer", UserID: db.DefaultUserID, AutoWake: true, Source: src(protocol.MessageSourceTimer)},
		{Message: "from the person again", UserID: db.DefaultUserID},
	} {
		if res, err := first.SendOrSteer(ctx, th.ID, in); err != nil || res.Queued == nil || res.Queued.Held {
			t.Fatalf("%s = %+v, %v, want it queued", in.Message, res, err)
		}
	}
	e.stop(first)

	second := e.server()
	if got := len(second.QueuedMessages(ctx, th.ID)); got != 4 {
		t.Fatalf("%d messages wait after the restart, want 4", got)
	}
	second.SweepQueues(ctx) // the first one; each end of a turn starts the next
	for i := range 4 {
		e.waitStarted()
		if i < 3 {
			e.finish <- struct{}{}
		}
	}
	want := []string{"go", "from a person", "from an automation", "from a timer", "from the person again"}
	if got := e.messages(th.ID); !slices.Equal(got, want) {
		t.Fatalf("turns = %q, want %q", got, want)
	}
}
