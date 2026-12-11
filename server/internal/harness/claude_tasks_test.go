package harness_test

import (
	"bufio"
	"context"
	"io"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// runClaudeFrames runs a mocked Claude process that writes frames after reading the init +
// user prompt, and collects emitted events.
func runClaudeFrames(t *testing.T, cb harness.Callbacks, frames ...map[string]any) []protocol.StreamEvent {
	t.Helper()
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}
			for _, f := range frames {
				writeJSON(stdout, f)
			}
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}
	var mu sync.Mutex
	var events []protocol.StreamEvent
	userOnEvent := cb.OnEvent
	cb.OnEvent = func(ev protocol.StreamEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		if userOnEvent != nil {
			userOnEvent(ev)
		}
	}
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-x", TurnID: "turn-now", Prompt: "go",
	}, cb)
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_, _ = active.Wait()
	mu.Lock()
	defer mu.Unlock()
	return append([]protocol.StreamEvent(nil), events...)
}

const restartReplay = "<task-notification>\n<task-id>a158df415d67ee954</task-id>\n<task-id>a9b35cf13ed3fe2fe</task-id>\n<status>stopped</status>\n" +
	"<summary>2 background agents didn't finish before the previous session ended: \"Explore git/worktree target flow\" (a158df415d67ee954), \"Explore Orca reference implementation\" (a9b35cf13ed3fe2fe).</summary>\n" +
	"<note>Resume any of them by sending a message to its id with SendMessage.</note>\n</task-notification>"

// After `--resume`, Claude replays a notification for agents of an earlier turn. The existing
// task rows must be updated (stopped, interrupted, resumable) and no new "Subagent" rows created.
func TestClaudeRestartReplayUpdatesPriorTasksInsteadOfCreatingRows(t *testing.T) {
	prior := map[string]*protocol.BackgroundTask{
		// Known by agent id.
		"a158df415d67ee954": {ID: "toolu_01B22", CallID: "toolu_01B22", TurnID: "turn-old", Kind: protocol.BackgroundTaskSubagent,
			Title: "Explore git/worktree target flow", AgentID: "a158df415d67ee954", Status: protocol.BackgroundTaskStopped},
	}
	// Known only by title (older row recorded before agent ids were captured).
	byTitle := map[string]*protocol.BackgroundTask{
		"Explore Orca reference implementation": {ID: "toolu_01WJ", CallID: "toolu_01WJ", TurnID: "turn-old", Kind: protocol.BackgroundTaskSubagent,
			Title: "Explore Orca reference implementation", Status: protocol.BackgroundTaskStopped},
	}
	var mu sync.Mutex
	updates := map[string]protocol.BackgroundTask{}
	cb := harness.Callbacks{
		LookupTask: func(id, title string) *protocol.BackgroundTask {
			if p, ok := prior[id]; ok {
				cp := *p
				return &cp
			}
			if p, ok := byTitle[title]; ok {
				cp := *p
				return &cp
			}
			return nil
		},
		UpdatePriorTask: func(task protocol.BackgroundTask, ev protocol.StreamEvent) {
			mu.Lock()
			updates[task.ID] = task
			mu.Unlock()
			if ev.Type != "task_completed" || ev.TurnID != "turn-old" {
				t.Errorf("prior update must be a task_completed on the original turn: %+v", ev)
			}
		},
	}
	replay := map[string]any{"type": "user", "message": map[string]any{"content": restartReplay}}
	events := runClaudeFrames(t, cb, replay, replay) // duplicated on purpose: must stay idempotent

	for _, ev := range events {
		if ev.Type == "task_started" {
			t.Fatalf("restart replay must not create task rows, got task_started %+v", ev)
		}
	}
	if len(updates) != 2 {
		t.Fatalf("expected both prior tasks updated, got %d: %+v", len(updates), updates)
	}
	git := updates["toolu_01B22"]
	if git.Status != protocol.BackgroundTaskStopped || !git.Interrupted || !git.Resumable || git.AgentID != "a158df415d67ee954" {
		t.Fatalf("git task not marked interrupted+resumable: %+v", git)
	}
	orca := updates["toolu_01WJ"]
	if !orca.Interrupted || orca.AgentID != "a9b35cf13ed3fe2fe" || !orca.Resumable {
		t.Fatalf("title-matched task should learn its agent id and be resumable: %+v", orca)
	}
}

// With no prior rows anywhere, the replay creates rows titled from the summary, never "Subagent".
func TestClaudeRestartReplayUnknownTasksUseSummaryTitles(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "user", "message": map[string]any{"content": restartReplay}},
		// An unknown id with no title anywhere is dropped.
		map[string]any{"type": "user", "message": map[string]any{"content": "<task-notification><task-id>zzz999</task-id><status>stopped</status></task-notification>"}},
	)
	titles := map[string]string{}
	completed := map[string]protocol.StreamEvent{}
	for _, ev := range events {
		switch ev.Type {
		case "task_started":
			titles[ev.TaskID] = ev.Title
		case "task_completed":
			completed[ev.TaskID] = ev
		}
	}
	want := map[string]string{
		"a158df415d67ee954": "Explore git/worktree target flow",
		"a9b35cf13ed3fe2fe": "Explore Orca reference implementation",
	}
	if len(titles) != 2 || titles["a158df415d67ee954"] != want["a158df415d67ee954"] || titles["a9b35cf13ed3fe2fe"] != want["a9b35cf13ed3fe2fe"] {
		t.Fatalf("unexpected rows: %+v", titles)
	}
	for id := range want {
		ev := completed[id]
		if ev.Status != string(protocol.BackgroundTaskStopped) || ev.Task == nil || !ev.Task.Interrupted || !ev.Task.Resumable || ev.Task.AgentID != id {
			t.Fatalf("row %s should be stopped, interrupted and resumable: %+v", id, ev)
		}
	}
}

// Production regression (thread 1fd658d2, 09:04:11): a background subagent ran a Bash command
// ("Commit sidebar hover fix"); Claude emitted system task_started/task_notification for that
// nested call, which became a top-level "Subagent" row. Nested frames must not create rows.
func TestClaudeNestedSubagentToolTasksDoNotLeakAsTopLevelRows(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "assistant", "message": map[string]any{"content": []map[string]any{{
			"type": "tool_use", "id": "toolu_agent_git", "name": "Agent",
			"input": map[string]any{"description": "Git worktree work", "prompt": "Do it", "run_in_background": true},
		}}}},
		map[string]any{"type": "user", "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "a3010117dec381249"},
			"message": map[string]any{"content": []map[string]any{{"type": "tool_result", "tool_use_id": "toolu_agent_git", "content": "Async agent launched successfully.\nagentId: a3010117dec381249"}}}},
		// The subagent runs Bash (its own tool_use, routed by parent_tool_use_id).
		map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_agent_git", "message": map[string]any{"content": []map[string]any{{
			"type": "tool_use", "id": "toolu_017tFLTLP45cQ1zyh2ygVAK2", "name": "Bash",
			"input": map[string]any{"command": "git add . && git commit -m fix", "description": "Commit sidebar hover fix"},
		}}}},
		// Claude's system frames for the nested call (no envelope parent).
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "b9x", "tool_use_id": "toolu_017tFLTLP45cQ1zyh2ygVAK2", "task_type": "local_agent", "description": "Commit sidebar hover fix"},
		map[string]any{"type": "system", "subtype": "task_notification", "task_id": "b9x", "tool_use_id": "toolu_017tFLTLP45cQ1zyh2ygVAK2", "status": "completed", "summary": "Commit sidebar hover fix"},
		// Second leak shape: the id was never seen in the subagent stream, but Claude says who owns it.
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "c7y", "tool_use_id": "toolu_01X3zrSU67wU1Y2cypsJbe2X", "task_type": "local_bash", "description": "Run tests", "parent_task_id": "a3010117dec381249"},
		map[string]any{"type": "system", "subtype": "task_notification", "task_id": "c7y", "tool_use_id": "toolu_01X3zrSU67wU1Y2cypsJbe2X", "status": "completed", "summary": "Run tests"},
		// Owned by an unknown subagent: dropped rather than a bare row.
		map[string]any{"type": "system", "subtype": "task_started", "task_id": "d1", "tool_use_id": "toolu_unknown_nested", "task_type": "local_bash", "description": "x", "owned_by_subagent": "aother"},
		map[string]any{"type": "system", "subtype": "task_notification", "task_id": "a3010117dec381249", "tool_use_id": "toolu_agent_git", "status": "completed", "summary": "Agent done"},
	)
	started := map[string]int{}
	for _, ev := range events {
		if ev.Type == "task_started" {
			started[ev.TaskID]++
		}
		if (ev.Type == "task_started" || ev.Type == "task_completed") && ev.TaskID != "toolu_agent_git" {
			t.Fatalf("nested tool task leaked as its own row: %s %s %+v", ev.Type, ev.TaskID, ev)
		}
	}
	if started["toolu_agent_git"] != 1 || len(started) != 1 {
		t.Fatalf("expected only the top-level Agent row, got %+v", started)
	}
}
