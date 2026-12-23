package turnblocks_test

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

// Agent programs number their items themselves: `codex exec` starts at item_0 in every turn. The rows
// of all threads share one table, so the same number overwrote another thread's row (TON-381).
func TestBlockIDsOfAgentItemsNeverMeet(t *testing.T) {
	run := func(threadID, turnID string) []protocol.ChatBlock {
		s := turnblocks.New(threadID)
		var seq int64
		emit := func(ev protocol.StreamEvent) string {
			seq++
			ev.TurnID = turnID
			ev = s.AssignBlockID(ev)
			s.Apply(protocol.ThreadEventRecord{Seq: seq, Event: ev})
			return ev.BlockID
		}
		tool := emit(protocol.StreamEvent{Type: "tool_call_started", BlockID: "tool-item_1", CallID: "item_1", ToolName: "Bash"})
		for name, ev := range map[string]protocol.StreamEvent{
			"the agent's id again": {Type: "tool_call_completed", BlockID: "tool-item_1", CallID: "item_1", Output: "ok"},
			"only the call":        {Type: "tool_call_delta", CallID: "item_1", OutputDelta: "."},
			"the row's own id":     {Type: "tool_call_completed", BlockID: tool, CallID: "item_1", Output: "ok"},
		} {
			if got := emit(ev); got != tool {
				t.Errorf("%s: block %q, want %q", name, got, tool)
			}
		}
		task := emit(protocol.StreamEvent{Type: "task_started", BlockID: "task-item_2", TaskID: "item_2"})
		if got := emit(protocol.StreamEvent{Type: "task_completed", TaskID: "item_2"}); got != task {
			t.Errorf("the task ends as block %q, want %q", got, task)
		}
		if got := emit(protocol.StreamEvent{Type: "task_completed", BlockID: task, TaskID: "item_2"}); got != task {
			t.Errorf("a named task ends as block %q, want %q", got, task)
		}
		gate := emit(protocol.StreamEvent{Type: "approval_requested", BlockID: "approval-1", ApprovalID: "1"})
		if got := emit(protocol.StreamEvent{Type: "approval_resolved", BlockID: "approval-1", ApprovalID: "1", Status: "approved"}); got != gate {
			t.Errorf("the approval ends as block %q, want %q", got, gate)
		}
		return s.Changed()
	}
	seen := map[string]string{}
	for _, at := range [][2]string{{"thread-a", "turn-1"}, {"thread-a", "turn-2"}, {"thread-b", "turn-3"}} {
		blocks := run(at[0], at[1])
		if len(blocks) != 3 {
			t.Fatalf("%v: %d blocks, want the tool, the task and the approval", at, len(blocks))
		}
		for _, b := range blocks {
			// A later turn of the same thread may report the same task again: that is one row.
			sameTask := b.Kind == protocol.BlockKindTask && strings.HasPrefix(seen[b.ID], at[0]+"/")
			if other, ok := seen[b.ID]; ok && !sameTask {
				t.Errorf("%v and %s share the row %q", at, other, b.ID)
			}
			seen[b.ID] = at[0] + "/" + at[1]
			if !strings.Contains(b.ID, at[0]) || (b.Kind != protocol.BlockKindTask && !strings.Contains(b.ID, at[1])) {
				t.Errorf("row %q does not name its thread and turn %v", b.ID, at)
			}
		}
	}
}
