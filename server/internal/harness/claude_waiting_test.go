package harness_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
)

// After an intermediate `result` with a background subagent still running, the turn reports
// turn_waiting{waitingOn:1}; when the subagent reports back the count drops to 0.
func TestClaudeEmitsTurnWaitingWhileIdleOnBackgroundTasks(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_bg", "name": "Agent",
				"input": map[string]any{"description": "Explore", "prompt": "look around", "run_in_background": true}},
		}}},
		map[string]any{"type": "result", "subtype": "success", "is_error": false},
		map[string]any{"type": "system", "subtype": "task_notification", "tool_use_id": "call_bg", "status": "completed", "summary": "done"},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": "All done."},
		}}},
	)
	var waits []int
	for _, ev := range events {
		if ev.Type == "turn_waiting" {
			if ev.WaitingOn == nil {
				t.Fatalf("turn_waiting without waitingOn: %+v", ev)
			}
			waits = append(waits, *ev.WaitingOn)
		}
	}
	if len(waits) != 2 || waits[0] != 1 || waits[1] != 0 {
		t.Fatalf("expected turn_waiting counts [1 0], got %v", waits)
	}
}
