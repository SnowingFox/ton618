package harness_test

import (
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The live sequence after a server restart: Claude replays a system task_notification for an
// agent of an earlier turn, then the main agent resumes it with SendMessage. The replay must
// update the earlier row (no bare "Subagent" row), the resumed run must be running and linked
// to it, the SendMessage text must reach the subagent's messages, and the resumed agent's
// frames (parented to its original launch call) must land in its steps, not the main transcript.
func TestClaudeRestartReplayThenSendMessageResumesLinkedRun(t *testing.T) {
	prior := &protocol.BackgroundTask{ID: "toolu_W12", CallID: "toolu_W12", TurnID: "turn-old",
		Kind: protocol.BackgroundTaskSubagent, Title: "W12 fix review findings", AgentID: "a0a84725",
		Prompt: "You are W12", Status: protocol.BackgroundTaskStopped}
	var mu sync.Mutex
	var priorUpdates []protocol.BackgroundTask
	cb := harness.Callbacks{
		LookupTask: func(id, title string) *protocol.BackgroundTask {
			if id == prior.AgentID || id == prior.ID || title == prior.Title {
				cp := *prior
				return &cp
			}
			return nil
		},
		UpdatePriorTask: func(task protocol.BackgroundTask, _ protocol.StreamEvent) {
			mu.Lock()
			priorUpdates = append(priorUpdates, task)
			mu.Unlock()
		},
	}
	events := runClaudeFrames(t, cb,
		map[string]any{"type": "system", "subtype": "task_notification", "task_id": "a0a84725", "status": "stopped",
			"summary": "Background agent \"W12 fix review findings\" didn't finish before the previous session ended"},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_sm", "name": "SendMessage",
				"input": map[string]any{"to": "a0a84725", "message": "Resume and commit in small steps"}},
		}}},
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "a0a84725", "tool_use_id": "call_sm",
			"task_type": "local_agent", "description": "W12 fix review findings"},
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "call_sm", "content": `{"success":true,"message":"Resuming agent a0a8472","resumedAgentId":"a0a84725"}`},
		}}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_W12", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "sub_grep", "name": "Bash", "input": map[string]any{"command": "grep -rn IssueTurnToken server"}},
		}}},
	)

	var resumed *protocol.BackgroundTask
	sawStep := false
	for _, ev := range events {
		if ev.Type == "task_started" && ev.Title == "Subagent" {
			t.Fatalf("restart replay created a bare Subagent row: %+v", ev)
		}
		if ev.Type == "tool_call_started" && ev.CallID == "sub_grep" {
			t.Fatalf("resumed subagent's step leaked into the main transcript: %+v", ev)
		}
		if ev.Task != nil && ev.Task.ResumedFrom == "toolu_W12" {
			resumed = ev.Task
		}
		if ev.Type == "task_updated" && ev.Step != nil && ev.Step.CallID == "sub_grep" {
			sawStep = true
		}
		if ev.Type == "task_completed" && ev.TaskID != "" && ev.TaskID != "toolu_W12" && resumed != nil {
			t.Fatalf("resumed run was completed by the SendMessage receipt: %+v", ev)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(priorUpdates) == 0 || !priorUpdates[0].Interrupted {
		t.Fatalf("replay should mark the earlier row interrupted, got %+v", priorUpdates)
	}
	if resumed == nil || resumed.Status != protocol.BackgroundTaskRunning || resumed.Title != "W12 fix review findings" ||
		resumed.Prompt != "You are W12" {
		t.Fatalf("resumed run not running/linked: %+v", resumed)
	}
	found := false
	for _, m := range resumed.Messages {
		if m.Kind == "send_message" && m.Direction == "to_subagent" && m.Text == "Resume and commit in small steps" {
			found = true
		}
	}
	if !found {
		t.Fatalf("SendMessage text missing from the resumed subagent's messages: %+v", resumed.Messages)
	}
	if !sawStep {
		t.Fatalf("resumed subagent's step was not recorded on its task")
	}
}

// SendMessage to a subagent of this turn adds the text to that subagent's messages.
func TestClaudeSendMessageToRunningSubagentRecordsMessage(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_ag", "name": "Agent", "input": map[string]any{
				"description": "Check", "prompt": "Run the tests", "subagent_type": "general-purpose", "run_in_background": true}},
		}}},
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "call_ag", "content": "Async agent launched successfully.\nagentId: a99 (internal ID)"},
		}}, "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "a99", "description": "Check"}},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_sm2", "name": "SendMessage", "input": map[string]any{"to": "a99", "message": "Also run vet"}},
		}}},
	)
	for _, ev := range events {
		if ev.TaskID != "call_ag" || ev.Task == nil {
			continue
		}
		for _, m := range ev.Task.Messages {
			if m.Kind == "send_message" && m.Text == "Also run vet" {
				return
			}
		}
	}
	t.Fatalf("SendMessage text never reached the subagent's messages")
}
