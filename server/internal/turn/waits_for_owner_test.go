package turn_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// forOwner is what other people set off and Alice hasn't read.
func (e *payEnv) forOwner() []db.WaitingNote {
	notes, err := e.store.WaitingNotes(context.Background(), e.bot.ID, e.alice)
	if err != nil {
		e.t.Error(err)
	}
	return slices.DeleteFunc(notes, func(n db.WaitingNote) bool { return !n.ForOwner })
}

// The owner's page reads the captain again on each snapshot. One comes once Bob's update waits, and one once Alice's
// turn has taken it, so the line appears and goes away by itself (TON-499).
func TestTheOwnersPageHearsWhatWaits(t *testing.T) {
	e := newPayEnv(t)
	shown := make(chan int, 100)
	e.c.SetOnThreadSnapshot(func(th protocol.Thread) {
		if th.ID != e.bot.ID {
			return
		}
		shown <- len(e.forOwner())
	})
	wait := func(want int) {
		t.Helper()
		for {
			select {
			case got := <-shown:
				if got == want {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no snapshot shows %d", want)
			}
		}
	}
	e.endedFor(e.bob, "completed")
	wait(1)
	id := e.writes(e.alice, e.bot, "from alice")
	wait(0)
	if tr, err := e.store.GetTurn(context.Background(), id); err != nil || tr.Status != protocol.TurnStatusRunning {
		t.Fatalf("%+v, %v, want it gone while her turn still runs", tr, err)
	}
}
