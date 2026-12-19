package harness_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A background subagent: prompt/subagent_type are captured from the Agent input, agentId from
// the async launch result, live usage from task_progress (throttled), the activity line stays
// concrete ("Read: coordinator.go"), and the final usage comes from the task notification.
func TestClaudeSubagentUsageAgentIDAndActivity(t *testing.T) {
	progress := func(tokens int) map[string]any {
		return map[string]any{"type": "system", "subtype": "task_progress", "task_id": "a77", "tool_use_id": "call_ag",
			"description": "Explore", "last_tool_name": "Read",
			"usage": map[string]any{"total_tokens": tokens, "tool_uses": 3, "duration_ms": 1200}}
	}
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_ag", "name": "Agent", "input": map[string]any{
				"description": "Explore", "prompt": "Find the coordinator", "subagent_type": "Explore", "run_in_background": true}},
		}}},
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "call_ag", "content": "Async agent launched successfully.\nagentId: a77 (internal ID)"},
		}}, "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "a77", "description": "Explore"}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "call_ag", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "sub_read", "name": "Read", "input": map[string]any{"file_path": "/repo/server/internal/turn/coordinator.go"}},
		}}},
		progress(1000),
		progress(2000), // within the throttle window → no extra snapshot
		map[string]any{"type": "result", "subtype": "success", "is_error": false},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "<task-notification>\n<task-id>a77</task-id>\n<tool-use-id>call_ag</tool-use-id>\n<status>completed</status>\n" +
			"<summary>Agent \"Explore\" finished</summary>\n<result>Found it</result>\n" +
			"<usage><subagent_tokens>5400</subagent_tokens><tool_uses>7</tool_uses><duration_ms>9000</duration_ms></usage>\n</task-notification>"}},
	)

	var started *protocol.BackgroundTask
	var liveUsage []int64
	var activities []string
	var agentID string
	var final *protocol.BackgroundTask
	for _, ev := range events {
		if ev.TaskID != "call_ag" {
			continue
		}
		switch ev.Type {
		case "task_started":
			started = ev.Task
		case "task_updated":
			if ev.Task != nil && ev.Task.AgentID != "" {
				agentID = ev.Task.AgentID
			}
			if ev.Task != nil && ev.Task.Usage != nil {
				liveUsage = append(liveUsage, ev.Task.Usage.TotalTokens)
			}
			if ev.LiveActivity != "" {
				activities = append(activities, ev.LiveActivity)
			}
		case "task_completed":
			final = ev.Task
		}
	}
	if started == nil || started.Prompt != "Find the coordinator" || started.SubagentType != "Explore" ||
		len(started.Messages) != 1 || started.Messages[0].Direction != "to_subagent" {
		t.Fatalf("launch prompt/subagent_type not captured: %+v", started)
	}
	if agentID != "a77" {
		t.Fatalf("agentId from async launch result not captured, got %q", agentID)
	}
	if len(liveUsage) != 1 || liveUsage[0] != 1000 {
		t.Fatalf("expected one throttled live usage snapshot (1000), got %v", liveUsage)
	}
	for _, a := range activities {
		if a == "Thinking" || a == "Using Read" {
			t.Fatalf("generic activity %q replaced a concrete tool line; all: %v", a, activities)
		}
	}
	if activities[len(activities)-1] != "Read: coordinator.go" {
		t.Fatalf("expected concrete activity line, got %v", activities)
	}
	if final == nil || final.Usage == nil || final.Usage.TotalTokens != 5400 || final.AgentID != "a77" {
		t.Fatalf("final usage from notification missing: %+v", final)
	}
}

// A SendMessage resume of a subagent from an earlier turn: Claude restarts it under its native
// agent id. The new row links back to the old task via ResumedFrom instead of a bare "Subagent".
func TestClaudeResumedSubagentLinksResumedFrom(t *testing.T) {
	cb := harness.Callbacks{
		LookupTask: func(id, _ string) *protocol.BackgroundTask {
			if id == "a158" {
				return &protocol.BackgroundTask{ID: "toolu_A", TurnID: "turn-old", Kind: protocol.BackgroundTaskSubagent,
					Title: "Explore git", AgentID: "a158", SubagentType: "Explore", Status: protocol.BackgroundTaskStopped}
			}
			return nil
		},
	}
	events := runClaudeFrames(t, cb,
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_sm", "name": "SendMessage", "input": map[string]any{"to": "a158", "message": "continue"}},
		}}},
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "a158", "task_type": "local_agent", "description": "Subagent"},
	)
	var resumed *protocol.BackgroundTask
	for _, ev := range events {
		if ev.Task != nil && ev.Task.ResumedFrom != "" {
			resumed = ev.Task
		}
	}
	if resumed == nil || resumed.ResumedFrom != "toolu_A" || resumed.Title != "Explore git" || resumed.AgentID != "a158" {
		t.Fatalf("resumed subagent not linked to its prior task: %+v", resumed)
	}
}

// A subagent inherits the turn's model when Agent input omits `model`, and updates when the
// subagent's own assistant frame reports a specific runtime model (e.g. haiku).
func TestClaudeSubagentCapturesModelAndHarness(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_m", "name": "Agent", "input": map[string]any{
				"description": "Search", "prompt": "Find widgets", "subagent_type": "Explore"}},
		}}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "call_m", "message": map[string]any{
			"model":   "claude-haiku-5-5",
			"content": []any{map[string]any{"type": "text", "text": "found 3"}},
		}},
	)
	var started *protocol.BackgroundTask
	var updatedModel string
	for _, ev := range events {
		if ev.TaskID != "call_m" {
			continue
		}
		if ev.Type == "task_started" && ev.Task != nil {
			started = ev.Task
		}
		if ev.Type == "task_updated" && ev.Task != nil && ev.Task.Model != "" {
			updatedModel = ev.Task.Model
		}
	}
	if started == nil || started.Harness != protocol.HarnessClaudeCode || started.Prompt != "Find widgets" {
		t.Fatalf("expected claude-code harness and prompt on task_started, got %+v", started)
	}
	if updatedModel != "claude-haiku-5-5" {
		t.Fatalf("expected runtime subagent model claude-haiku-5-5, got %q", updatedModel)
	}
}

// Once a subagent's tool returns, the activity line stops naming that tool: it reads "Thinking"
// until the subagent's next output or tool, and a later progress frame that only knows the last
// tool name ("Using Bash") does not bring the finished command back.
func TestClaudeSubagentActivityClearsFinishedTool(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "call_ag", "name": "Agent", "input": map[string]any{
				"description": "Check", "prompt": "Run the tests", "subagent_type": "general-purpose", "run_in_background": true}},
		}}},
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "call_ag", "content": "Async agent launched successfully.\nagentId: a88 (internal ID)"},
		}}, "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "a88", "description": "Check"}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "call_ag", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "sub_bash", "name": "Bash", "input": map[string]any{"command": "go test ./...", "description": "Run tests"}},
		}}},
		map[string]any{"type": "user", "parent_tool_use_id": "call_ag", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "sub_bash", "content": "ok"},
		}}},
		map[string]any{"type": "system", "subtype": "task_progress", "task_id": "a88", "tool_use_id": "call_ag",
			"description": "Check", "last_tool_name": "Bash",
			"usage": map[string]any{"total_tokens": 900, "tool_uses": 1, "duration_ms": 800}},
		map[string]any{"type": "result", "subtype": "success", "is_error": false},
	)

	var activities []string
	for _, ev := range events {
		if ev.TaskID == "call_ag" && ev.Type == "task_updated" && ev.LiveActivity != "" {
			activities = append(activities, ev.LiveActivity)
		}
	}
	sawTool := false
	for _, a := range activities {
		if a != "Thinking" && a != "Check" {
			sawTool = true
		}
	}
	if !sawTool {
		t.Fatalf("expected a concrete Bash activity while the tool ran, got %v", activities)
	}
	if last := activities[len(activities)-1]; last != "Thinking" {
		t.Fatalf("finished tool still shown as the live activity: last=%q all=%v", last, activities)
	}
}
