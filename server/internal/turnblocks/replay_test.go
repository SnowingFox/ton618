package turnblocks

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A read joins equal deltas before it applies them, the turn's own process does not. Both must end
// with the same blocks, also when the read starts from rows stored in the middle.
func TestReplayEqualsEventByEvent(t *testing.T) {
	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, 1))
		pick := func(evs ...protocol.StreamEvent) protocol.StreamEvent { return evs[rng.IntN(len(evs))] }
		live := New("th")
		var log []protocol.ThreadEventRecord
		for i := range 60 {
			id := fmt.Sprintf("%d", rng.IntN(2))
			word := fmt.Sprintf("w%d ", i)
			ev := pick(
				protocol.StreamEvent{Type: "text_delta", Delta: word},
				protocol.StreamEvent{Type: "text_delta", Delta: word},
				protocol.StreamEvent{Type: "thinking_delta", Delta: word},
				protocol.StreamEvent{Type: "thinking_delta", Delta: word, Title: "t" + word},
				protocol.StreamEvent{Type: "thinking_done"},
				protocol.StreamEvent{Type: "tool_call_started", CallID: id, ToolName: "Bash"},
				protocol.StreamEvent{Type: "tool_call_delta", CallID: id, InputDelta: word},
				protocol.StreamEvent{Type: "tool_call_delta", CallID: id, OutputDelta: word},
				protocol.StreamEvent{Type: "tool_call_delta", CallID: id, OutputDelta: word, Status: "running"},
				protocol.StreamEvent{Type: "tool_call_completed", CallID: id},
				protocol.StreamEvent{Type: "task_started", TaskID: id, Status: "running"},
				protocol.StreamEvent{Type: "task_updated", TaskID: id, OutputDelta: word},
				protocol.StreamEvent{Type: "task_updated", TaskID: id, OutputDelta: word, LiveActivity: word},
				protocol.StreamEvent{Type: "task_completed", TaskID: id, Status: "stopped"},
			)
			ev.TurnID = "turn"
			rec := protocol.ThreadEventRecord{Seq: int64(i + 1), TS: fmt.Sprintf("ts%02d", i), Event: live.AssignBlockID(ev)}
			live.Apply(rec)
			log = append(log, rec)
		}
		for _, from := range []int{0, 1, 17, 59, 60} {
			stored := New("th")
			for _, rec := range log[:from] {
				stored.Apply(rec)
			}
			state := Load("th", stored.Changed())
			replay := NewReplay(state)
			for _, rec := range log[from:] {
				replay.Add(rec)
			}
			replay.Finish()
			if !reflect.DeepEqual(state.blocks, live.blocks) {
				t.Fatalf("seed %d, from event %d: the replay differs from the live blocks", seed, from)
			}
		}
	}
}
