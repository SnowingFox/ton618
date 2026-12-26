package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Nine wakes are used up and new turns are held. A reminder in the queue holds the tenth slot, so no other wake gets it,
// not on the next server either. It gives the slot back when it leaves the queue without a turn.
func TestAWaitingReminderHoldsItsSlot(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		leaves func(e *payEnv, queuedID string)
		turns  int
		free   bool // there is room for one more wake afterwards
	}{
		"its turn starts": {func(e *payEnv, _ string) {
			e.reads(e.waitStarted(), "msg-reminder")
			e.endTurn(e.c, e.bot.ID)
		}, 1, false},
		"somebody withdraws it": {func(e *payEnv, id string) {
			if ok, err := e.c.WithdrawQueued(ctx, e.bot.ID, id, ""); err != nil || !ok {
				e.t.Fatalf("%v, %v", ok, err)
			}
		}, 0, true},
		"its route refuses it": {func(e *payEnv, _ string) { e.noneStarted() }, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if name == "its route refuses it" {
				e.needsPerson()
			}
			for range 9 {
				e.c.CountAutoWake(e.bot.ID)
			}
			if _, err := e.c.HoldTurns(ctx, "u-op", 5); err != nil {
				t.Fatal(err)
			}
			if !e.c.CanAutoWakeCaptain(ctx, e.bot.ID) {
				t.Fatal("no room for the tenth")
			}
			// Straight into the queue: a route that refuses it does so only when its turn would start.
			q, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: e.bot.ID, SenderUserID: e.alice, Message: "msg-reminder", Held: true,
				Source: &protocol.MessageSource{Kind: protocol.MessageSourceFlow}, Options: &protocol.QueuedTurnOptions{AutoWake: true, CountsAsWake: true}}, e.ws)
			if err != nil {
				t.Fatal(err)
			}
			if e.c.CanAutoWakeCaptain(ctx, e.bot.ID) {
				t.Fatal("the slot of the waiting reminder is given away")
			}
			next := e.openServer() // it knows only what is stored
			for range 9 {
				next.CountAutoWake(e.bot.ID)
			}
			if next.CanAutoWakeCaptain(ctx, e.bot.ID) {
				t.Fatal("the next server gives the slot away")
			}
			if name == "somebody withdraws it" {
				tc.leaves(e, q.ID)
			}
			if _, err := e.c.ResumeTurns(ctx, "u-op"); err != nil {
				t.Fatal(err)
			}
			e.c.DrainThreadQueue(ctx, e.bot.ID)
			if name != "somebody withdraws it" {
				tc.leaves(e, q.ID)
			}
			if got := len(e.messages(e.bot.ID)); got != tc.turns || e.c.AutoWakes(e.bot.ID) != 9+tc.turns {
				t.Fatalf("%d turns, %d wakes, want %d and %d", got, e.c.AutoWakes(e.bot.ID), tc.turns, 9+tc.turns)
			}
			if got := e.c.CanAutoWakeCaptain(ctx, e.bot.ID); got != tc.free {
				t.Fatalf("room for one more: %v, want %v", got, tc.free)
			}
			// The cap never keeps a person out, and their message starts the count anew.
			if _, err := e.c.SendOrSteer(ctx, e.bot.ID, turn.StartTurnInput{Message: "from alice", UserID: e.alice, CausedBy: e.alice}); err != nil {
				t.Fatal(err)
			}
			e.reads(e.waitStarted(), "from alice")
			if !e.c.CanAutoWakeCaptain(ctx, e.bot.ID) {
				t.Fatal("no room after a person wrote")
			}
		})
	}
}
