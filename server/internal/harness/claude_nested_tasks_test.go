package harness_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A background subagent launches its own background subagent. The nested Agent call becomes a
// real child task (parentTaskId = parent), the child's stream frames and system progress land on
// the child (steps, throttled live usage, final usage), the parent keeps one compact launch step,
// and no other row appears.
func TestClaudeNestedSubagentCreatesChildTask(t *testing.T) {
	childProgress := func(tokens int) map[string]any {
		return map[string]any{"type": "system", "subtype": "task_progress", "task_id": "achild", "tool_use_id": "toolu_child",
			"description": "Scan router", "last_tool_name": "Grep",
			"usage": map[string]any{"total_tokens": tokens, "tool_uses": 2, "duration_ms": 800}}
	}
	events := runClaudeFrames(t, harness.Callbacks{},
		// Main agent launches the parent subagent in the background.
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_parent", "name": "Agent", "input": map[string]any{
				"description": "Audit API", "prompt": "Audit the API", "run_in_background": true}},
		}}},
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_parent", "content": "Async agent launched successfully.\nagentId: aparent"},
		}}, "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "aparent"}},
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "aparent", "tool_use_id": "toolu_parent", "task_type": "local_agent", "description": "Audit API"},
		// Inside the parent: a nested Agent launch (streamed, input arrives via input_json_delta).
		map[string]any{"type": "stream_event", "parent_tool_use_id": "toolu_parent", "event": map[string]any{
			"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "tool_use", "id": "toolu_child", "name": "Agent"}}},
		map[string]any{"type": "stream_event", "parent_tool_use_id": "toolu_parent", "event": map[string]any{
			"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "input_json_delta",
				"partial_json": `{"description":"Scan router","prompt":"List every route","subagent_type":"Explore","model":"haiku","run_in_background":true}`}}},
		map[string]any{"type": "stream_event", "parent_tool_use_id": "toolu_parent", "event": map[string]any{"type": "content_block_stop", "index": 0}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_parent", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_child", "name": "Agent", "input": map[string]any{
				"description": "Scan router", "prompt": "List every route", "subagent_type": "Explore", "model": "haiku", "run_in_background": true}},
		}}},
		map[string]any{"type": "user", "parent_tool_use_id": "toolu_parent", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_child", "content": "Async agent launched successfully.\nagentId: achild (internal ID)"},
		}}, "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "achild"}},
		// Claude's system frames for the child (parent_task_id names the parent).
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "achild", "tool_use_id": "toolu_child", "task_type": "local_agent",
			"description": "Scan router", "parent_task_id": "aparent"},
		// The child's own transcript.
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_child", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_grep", "name": "Grep", "input": map[string]any{"pattern": "r.Get("}},
		}}},
		map[string]any{"type": "user", "parent_tool_use_id": "toolu_child", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_grep", "content": "router.go:12"},
		}}},
		childProgress(700),
		childProgress(900), // throttled
		map[string]any{"type": "system", "subtype": "task_notification", "task_id": "achild", "tool_use_id": "toolu_child", "status": "completed",
			"summary": "Found 20 routes", "usage": map[string]any{"total_tokens": 1500, "tool_uses": 4, "duration_ms": 3000}},
		map[string]any{"type": "system", "subtype": "task_notification", "task_id": "aparent", "tool_use_id": "toolu_parent", "status": "completed",
			"summary": "Audit done", "usage": map[string]any{"total_tokens": 4000, "tool_uses": 6, "duration_ms": 9000}},
	)

	started := map[string]*protocol.BackgroundTask{}
	var childLive []int64
	var childSteps []*protocol.ChatBlock
	var parentSteps []*protocol.ChatBlock
	var childAgentID string
	var childFinal, parentFinal protocol.StreamEvent
	for _, ev := range events {
		switch ev.Type {
		case "text_delta", "thinking_delta", "tool_call_started", "tool_call_completed":
			t.Fatalf("subagent frame leaked into the main transcript: %+v", ev)
		case "task_started":
			if _, dup := started[ev.TaskID]; dup {
				continue
			}
			started[ev.TaskID] = ev.Task
		case "task_updated":
			if ev.BlockID != "task-"+ev.TaskID {
				t.Fatalf("task_updated with mismatched block id: %+v", ev)
			}
			switch ev.TaskID {
			case "toolu_child":
				if ev.Step != nil {
					childSteps = append(childSteps, ev.Step)
				}
				if ev.Task != nil && ev.Task.Usage != nil && ev.Task.Status == protocol.BackgroundTaskRunning {
					childLive = append(childLive, ev.Task.Usage.TotalTokens)
				}
				if ev.Task != nil && ev.Task.AgentID != "" {
					childAgentID = ev.Task.AgentID
				}
			case "toolu_parent":
				if ev.Step != nil {
					parentSteps = append(parentSteps, ev.Step)
				}
				if ev.Task != nil && ev.Task.Usage != nil && ev.Task.Usage.TotalTokens != 4000 {
					t.Fatalf("parent got usage it does not own: %+v", ev.Task.Usage)
				}
			}
		case "task_completed":
			switch ev.TaskID {
			case "toolu_child":
				childFinal = ev
			case "toolu_parent":
				parentFinal = ev
			default:
				t.Fatalf("unexpected task completed: %+v", ev)
			}
		}
	}

	if len(started) != 2 || started["toolu_parent"] == nil || started["toolu_child"] == nil {
		t.Fatalf("expected exactly the parent and child rows, got %v", keys(started))
	}
	if started["toolu_parent"].ParentTaskID != "" {
		t.Fatalf("top-level parent must not have a parent: %+v", started["toolu_parent"])
	}
	child := started["toolu_child"]
	if child.ParentTaskID != "toolu_parent" || child.Kind != protocol.BackgroundTaskSubagent {
		t.Fatalf("child not linked to parent: %+v", child)
	}

	// The final child snapshot carries the input fields (the start may precede the streamed input).
	cf := childFinal.Task
	if cf == nil {
		t.Fatalf("child completion has no task snapshot: %+v", childFinal)
	}
	if cf.Title != "Scan router" || cf.Prompt != "List every route" || cf.SubagentType != "Explore" || cf.Model != "haiku" || cf.ParentTaskID != "toolu_parent" {
		t.Fatalf("child fields wrong: %+v", cf)
	}
	if childAgentID != "achild" || cf.AgentID != "achild" {
		t.Fatalf("child agent id from async launch not captured: %q / %+v", childAgentID, cf)
	}
	if childFinal.Status != string(protocol.BackgroundTaskCompleted) || cf.Usage == nil || cf.Usage.TotalTokens != 1500 {
		t.Fatalf("child final usage missing: %+v", childFinal)
	}
	if len(childLive) != 1 || childLive[0] != 700 {
		t.Fatalf("expected one throttled live usage snapshot on the child, got %v", childLive)
	}
	var sawGrep bool
	for _, s := range childSteps {
		if s.CallID == "toolu_grep" {
			sawGrep = true
		}
	}
	if !sawGrep {
		t.Fatal("child's own tool step was not routed to the child")
	}
	for _, s := range parentSteps {
		if s.CallID == "toolu_grep" {
			t.Fatal("child's step leaked into the parent")
		}
		if s.CallID != "toolu_child" {
			t.Fatalf("unexpected parent step: %+v", s)
		}
		if s.ToolName != "Agent" {
			t.Fatalf("parent launch step should be an Agent call: %+v", s)
		}
	}
	var lastParentStep *protocol.ChatBlock
	if len(parentSteps) > 0 {
		lastParentStep = parentSteps[len(parentSteps)-1]
	}
	if lastParentStep == nil || lastParentStep.Title != "Scan router" || lastParentStep.Status != string(protocol.ToolCallCompleted) {
		t.Fatalf("parent should keep one compact launch step referencing the child: %+v", lastParentStep)
	}
	if parentFinal.Task == nil || parentFinal.Task.Usage == nil || parentFinal.Task.Usage.TotalTokens != 4000 {
		t.Fatalf("parent final usage wrong: %+v", parentFinal)
	}
}

// Three-level nesting: parent subagent -> child subagent -> grandchild subagent.
// Each level links to its direct parent via ParentTaskID and receives its own steps cleanly.
func TestClaudeMultiLevelNestedSubagents(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_l1", "name": "Agent", "input": map[string]any{
				"description": "Reproduce reconnect race", "prompt": "Reproduce it", "run_in_background": true}},
		}}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_l1", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_l2", "name": "Agent", "input": map[string]any{
				"description": "Bisect listener order", "prompt": "Bisect", "run_in_background": true}},
		}}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_l2", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_l3", "name": "Agent", "input": map[string]any{
				"description": "Capture failing trace", "prompt": "Trace", "run_in_background": true}},
		}}},
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_l3", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_bash_l3", "name": "Bash", "input": map[string]any{"command": "go test -race ./..."}},
		}}},
		map[string]any{"type": "user", "parent_tool_use_id": "toolu_l3", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_bash_l3", "content": "PASS"},
		}}},
	)

	tasks := map[string]*protocol.BackgroundTask{}
	l3SawBash := false
	for _, ev := range events {
		if ev.Type == "tool_call_started" && ev.CallID == "toolu_bash_l3" {
			t.Fatalf("grandchild step leaked into main transcript: %+v", ev)
		}
		if ev.Type == "task_started" && ev.Task != nil {
			tasks[ev.TaskID] = ev.Task
		}
		if ev.Type == "task_updated" && ev.TaskID == "toolu_l3" && ev.Step != nil && ev.Step.CallID == "toolu_bash_l3" {
			l3SawBash = true
		}
	}
	if len(tasks) != 3 {
		t.Fatalf("expected 3 nested subagent tasks, got %v", keys(tasks))
	}
	if tasks["toolu_l1"].ParentTaskID != "" {
		t.Fatalf("l1 should have no parent, got %q", tasks["toolu_l1"].ParentTaskID)
	}
	if tasks["toolu_l2"].ParentTaskID != "toolu_l1" {
		t.Fatalf("l2 parent should be toolu_l1, got %q", tasks["toolu_l2"].ParentTaskID)
	}
	if tasks["toolu_l3"].ParentTaskID != "toolu_l2" {
		t.Fatalf("l3 parent should be toolu_l2, got %q", tasks["toolu_l3"].ParentTaskID)
	}
	if !l3SawBash {
		t.Fatal("grandchild's Bash step was not routed to toolu_l3")
	}
}

func keys(m map[string]*protocol.BackgroundTask) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
