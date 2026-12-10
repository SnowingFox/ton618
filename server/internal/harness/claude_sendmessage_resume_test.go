package harness_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Resuming a background subagent with SendMessage: Claude starts the agent again with the
// SendMessage tool_use id, and SendMessage returns "Resuming agent …" right away. That result is
// only the send receipt; the resumed subagent keeps running until its own task notification.
func TestClaudeSendMessageResumeKeepsSubagentRunning(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_sm", "name": "SendMessage", "input": map[string]any{"to": "a25", "message": "continue with the steer work"}},
		}}},
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "a25", "tool_use_id": "call_sm",
			"task_type": "local_agent", "description": "Harness follow-ups"},
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "call_sm", "content": `{"success":true,"message":"Resuming agent a25","resumedAgentId":"a25"}`},
		}}, "tool_use_result": map[string]any{"success": true, "message": "Resuming agent a25", "resumedAgentId": "a25"}},
	)
	started := false
	for _, ev := range events {
		if ev.Type == "task_started" {
			started = true
		}
		if ev.Type == "task_completed" {
			t.Fatalf("SendMessage receipt completed the resumed subagent: %+v", ev)
		}
		if ev.Type == "task_updated" && ev.Status != "" && ev.Status != string(protocol.BackgroundTaskRunning) {
			t.Fatalf("resumed subagent left running state: %+v", ev)
		}
	}
	if !started {
		t.Fatalf("resumed subagent never started; events: %+v", events)
	}
}
