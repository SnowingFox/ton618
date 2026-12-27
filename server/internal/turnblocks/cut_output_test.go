package turnblocks

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A long output of a task is cut between two characters, and what comes after that doesn't cut it again (TON-566).
func TestLongTaskOutputKeepsCharactersWhole(t *testing.T) {
	for shift := range 3 {
		s := New("th")
		id := s.AssignBlockID(protocol.StreamEvent{Type: "task_started", TurnID: "t", TaskID: "1"}).BlockID
		s.Apply(protocol.ThreadEventRecord{Seq: 1, Event: protocol.StreamEvent{Type: "task_started", TurnID: "t", TaskID: "1", BlockID: id}})
		text := strings.Repeat("a", shift) + strings.Repeat("字", maxTaskOutputBytes/3+10)
		for i, delta := range []string{text, "more", "字字"} {
			s.Apply(protocol.ThreadEventRecord{Seq: int64(i + 2), Event: protocol.StreamEvent{Type: "task_updated", TurnID: "t", TaskID: "1", BlockID: id, OutputDelta: delta}})
		}
		out := s.blocks[id].Task.Output
		shown, note, cut := strings.Cut(out, "\n... [output truncated")
		if !cut || !utf8.ValidString(out) || !strings.HasPrefix(text, shown) || len(shown) < maxTaskOutputBytes-2 || strings.Contains(note, "more") {
			t.Errorf("shifted by %d: %d bytes, ends with %q", shift, len(shown), out[max(0, len(out)-60):])
		}
	}
}
