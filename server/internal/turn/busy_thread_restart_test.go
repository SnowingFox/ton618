package turn_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-381, on a real database: what waits behind a running turn survives the server, and people, agents,
// automations and timers keep their order.
func TestQueueOfABusyThreadSurvivesARestart(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	// The computer's owner starts a turn that cannot be steered, so even the
	// owner's later messages wait in the queue until the server restarts.
	e.wrap = func(harness.Runner) harness.Runner {
		return &busyRunner{exec: true, started: make(chan *busyTurn, 1), finish: e.finish}
	}
	first := e.server()
	e.wrap = nil
	th := e.thread(false)
	other, err := e.store.CreateUser(ctx, protocol.User{WorkspaceID: e.ws, Name: "Other", Email: "other-" + th.ID + "@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "go", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for first.ActiveHarnessTurn(th.ID) == nil {
		select {
		case <-deadline:
			t.Fatal("no turn started")
		case <-time.After(time.Millisecond):
		}
	}
	src := func(kind protocol.MessageSourceKind) *protocol.MessageSource {
		return &protocol.MessageSource{Kind: kind}
	}
	for _, in := range []turn.StartTurnInput{
		{Message: "from a teammate", UserID: other.ID},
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
	if got := len(second.QueuedMessages(ctx, th.ID)); got != 5 {
		t.Fatalf("%d messages wait after the restart, want 5", got)
	}
	second.SweepQueues(ctx) // the first one; each end of a turn starts the next
	for i := range 4 {
		e.waitStarted()
		if i < 3 {
			e.finish <- struct{}{}
		}
	}
	// The teammate's message is refused before the runner starts. It neither
	// borrows the owner's login nor blocks the four messages behind it.
	turns, err := e.store.ListTurns(ctx, th.ID)
	if err != nil || len(turns) != 6 || turns[1].UserID != other.ID || turns[1].Status != protocol.TurnStatusFailed || turns[1].ErrorCode != turn.ErrorCodePersonalRouteNotYours {
		t.Fatalf("expected the teammate's turn alone to be refused, got %d turns, err=%v", len(turns), err)
	}
	want := []string{"go", "from a teammate", "from a person", "from an automation", "from a timer", "from the person again"}
	if got := e.messages(th.ID); !slices.Equal(got, want) {
		t.Fatalf("turns = %q, want %q", got, want)
	}
}
