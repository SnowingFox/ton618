package db_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The total of a window counts what the last turn has only in the event log yet, as a read of the whole thread does (TON-540).
func TestTotalOfAWindowCountsWhatIsNotStoredYet(t *testing.T) {
	f := newReplayFixture(t)
	for name, last := range map[string]func(th protocol.Thread){
		"stored":              func(th protocol.Thread) { turn := f.start(th); turn.say("working"); turn.complete() },
		"still being written": func(th protocol.Thread) { f.start(th).say("working") },
		"a message only in the log": func(th protocol.Thread) {
			turn := f.start(th)
			turn.complete()
			ev := protocol.StreamEvent{Type: "turn_steered", TurnID: turn.id, SteerID: "steer-x", Text: "more", SteerText: "more", FromPerson: true}
			if _, err := f.store.AppendEvent(f.ctx, th.ID, turn.id, ev.Type, ev); err != nil {
				t.Fatal(err)
			}
		},
	} {
		th := f.thread()
		first := f.start(th)
		first.say("first")
		first.complete()
		last(th)
		w, err := f.store.GetThreadDetailWindow(f.ctx, th.ID, db.ThreadDetailOptions{LimitTurns: 1, IncludeOpen: true})
		if err != nil {
			t.Fatal(err)
		}
		if all := len(f.read(th, 0).Blocks); w.TotalBlocks != all {
			t.Errorf("%s: %d blocks in total, want %d", name, w.TotalBlocks, all)
		}
	}
}
