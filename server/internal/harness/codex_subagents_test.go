package harness_test

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

// codexEvent is a notification of a Codex thread.
func codexEvent(method, thread string, params map[string]any) map[string]any {
	params["threadId"] = thread
	return map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
}

func codexItem(method, thread string, item map[string]any) map[string]any {
	return codexEvent(method, thread, map[string]any{"turnId": "t-" + thread, "item": item})
}

func codexTurnEnd(thread, status string, turnErr any) map[string]any {
	return codexEvent("turn/completed", thread, map[string]any{"turn": map[string]any{"id": "t-" + thread, "status": status, "error": turnErr}})
}

// runCodexEvents runs a turn on the Codex thread "main" and returns its outcome and its blocks.
func runCodexEvents(t *testing.T, events ...map[string]any) (*harness.TurnOutcome, []protocol.ChatBlock) {
	t.Helper()
	mock := &mockExecTarget{handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
				continue
			}
			result := map[string]any{}
			switch msg.Method {
			case "thread/start":
				result["thread"] = map[string]any{"id": "main"}
			case "turn/start":
				result["turn"] = map[string]any{"id": "t-main"}
			}
			writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
			if msg.Method == "turn/start" {
				for _, ev := range events {
					writeJSON(stdout, ev)
				}
			}
		}
		return nil
	}}
	state := turnblocks.New("thr")
	seq := int64(0)
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), mock,
		harness.TurnRequest{ThreadID: "thr", TurnID: "turn", Prompt: "go"},
		harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
			seq++
			ev = state.AssignBlockID(ev)
			state.Apply(protocol.ThreadEventRecord{Seq: seq, ThreadID: "thr", TurnID: "turn", Event: ev})
		}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := active.Wait()
	if err != nil {
		t.Fatal(err)
	}
	var blocks []protocol.ChatBlock
	state.Each(func(b *protocol.ChatBlock) bool { blocks = append(blocks, *b); return true })
	slices.SortFunc(blocks, func(a, b protocol.ChatBlock) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, blocks
}

func blocksOf(blocks []protocol.ChatBlock, kind protocol.BlockKind) (out []protocol.ChatBlock) {
	for _, b := range blocks {
		if b.Kind == kind {
			out = append(out, b)
		}
	}
	return out
}

// TON-435: TH-2693 ended when its second sub-agent finished, while the main agent worked on.
func TestCodexSubagentDoesNotEndTheTurn(t *testing.T) {
	spawn := func(id, status string, receivers ...string) map[string]any {
		return map[string]any{"id": id, "type": "collabAgentToolCall", "tool": "spawnAgent", "status": status, "prompt": "Review the tests", "receiverThreadIds": receivers}
	}
	out, blocks := runCodexEvents(t,
		codexItem("item/started", "main", spawn("c1", "inProgress")),
		codexItem("item/completed", "main", spawn("c1", "completed", "sub-a")),
		codexItem("item/completed", "main", map[string]any{"id": "c2", "type": "subAgentActivity", "kind": "started", "agentPath": "/root/check_docs", "agentThreadId": "sub-b", "model": "gpt-6.3-astra"}),
		codexEvent("turn/started", "sub-a", map[string]any{"turn": map[string]any{"id": "t-sub-a"}}),
		codexItem("item/started", "sub-a", map[string]any{"id": "x1", "type": "commandExecution", "command": "go test"}),
		codexItem("item/completed", "sub-a", map[string]any{"id": "x1", "type": "commandExecution", "command": "go test", "status": "completed", "aggregatedOutput": "ok", "exitCode": 0}),
		codexEvent("item/agentMessage/delta", "sub-a", map[string]any{"itemId": "m1", "delta": "tests are fine"}),
		codexItem("item/completed", "sub-a", map[string]any{"id": "m1", "type": "agentMessage", "text": "tests are fine"}),
		codexTurnEnd("sub-a", "completed", nil),
		codexEvent("error", "sub-b", map[string]any{"message": "stream lost"}),
		codexTurnEnd("sub-b", "failed", map[string]any{"message": "stream lost"}),
		codexItem("item/completed", "main", map[string]any{"id": "m2", "type": "agentMessage", "text": "All done."}),
		codexTurnEnd("main", "completed", nil),
	)
	if out.FinalText != "All done." || out.ErrorMessage != "" || out.StopReason != "completed" {
		t.Fatalf("outcome %+v", out)
	}
	if text := blocksOf(blocks, protocol.BlockKindText); len(text) != 1 || text[0].Content != "All done." {
		t.Fatalf("text of the main agent: %+v", text)
	}
	if tools := blocksOf(blocks, protocol.BlockKindToolCall); len(tools) != 0 {
		t.Fatalf("tool rows beside the tasks: %+v", tools)
	}
	tasks := blocksOf(blocks, protocol.BlockKindTask)
	if len(tasks) != 2 {
		t.Fatalf("want 2 tasks, got %+v", tasks)
	}
	a, b := tasks[0].Task, tasks[1].Task
	if a.Title != "Review the tests" || a.Status != protocol.BackgroundTaskCompleted || a.Output != "tests are fine" || len(a.Steps) != 2 ||
		a.Steps[0].Output != "ok" || a.Steps[0].Status != string(protocol.ToolCallCompleted) || a.Steps[1].Content != "tests are fine" {
		t.Fatalf("first sub-agent: %+v", a)
	}
	if b.Title != "check_docs" || b.Status != protocol.BackgroundTaskError || b.Error != "stream lost" || b.Model != "gpt-6.3-astra" {
		t.Fatalf("second sub-agent: %+v", b)
	}
}

func TestCodexSubagentWorksAgainAndStartsAnother(t *testing.T) {
	started := func(thread string) map[string]any {
		return codexEvent("turn/started", thread, map[string]any{"turn": map[string]any{"id": "t-" + thread}})
	}
	_, blocks := runCodexEvents(t,
		codexItem("item/completed", "main", map[string]any{"id": "c1", "type": "subAgentActivity", "kind": "started", "agentPath": "/root/a", "agentThreadId": "a"}),
		started("a"),
		codexItem("item/completed", "a", map[string]any{"id": "c2", "type": "subAgentActivity", "kind": "started", "agentPath": "/root/a/b", "agentThreadId": "b"}),
		codexTurnEnd("b", "interrupted", nil),
		codexTurnEnd("a", "completed", nil),
		codexItem("item/completed", "main", map[string]any{"id": "c3", "type": "subAgentActivity", "kind": "interacted", "agentPath": "/root/a", "agentThreadId": "a"}),
		started("a"),
		codexTurnEnd("main", "completed", nil),
	)
	tasks := blocksOf(blocks, protocol.BlockKindTask)
	if len(tasks) != 2 || len(blocks) != 2 {
		t.Fatalf("want 2 tasks and nothing else, got %+v", blocks)
	}
	a, b := tasks[0].Task, tasks[1].Task
	if a.Status != protocol.BackgroundTaskRunning || a.ParentTaskID != "" {
		t.Fatalf("the sub-agent that works again: %+v", a)
	}
	if b.Status != protocol.BackgroundTaskStopped || b.ParentTaskID != a.ID {
		t.Fatalf("the one it started: %+v", b)
	}
}

// The events of a sub-agent and the report of its start come from two Codex threads, in any order.
func TestCodexSubagentAnnouncedAfterItsEnd(t *testing.T) {
	for kind, announce := range map[string]map[string]any{
		"spawn":    {"id": "s", "type": "collabAgentToolCall", "tool": "spawnAgent", "status": "completed", "receiverThreadIds": []string{"b"}, "prompt": "Check the docs", "model": "gpt-6.3-astra"},
		"activity": {"id": "s", "type": "subAgentActivity", "kind": "started", "agentThreadId": "b", "agentPath": "/root/a/Check the docs", "model": "gpt-6.3-astra"},
	} {
		t.Run(kind, func(t *testing.T) {
			_, blocks := runCodexEvents(t,
				codexItem("item/completed", "main", map[string]any{"id": "c1", "type": "subAgentActivity", "kind": "started", "agentPath": "/root/a", "agentThreadId": "a"}),
				codexItem("item/completed", "b", map[string]any{"id": "m", "type": "agentMessage", "text": "docs are fine"}),
				codexTurnEnd("b", "completed", nil),
				codexItem("item/completed", "a", announce),
				codexTurnEnd("a", "completed", nil),
				codexTurnEnd("main", "completed", nil),
			)
			tasks := blocksOf(blocks, protocol.BlockKindTask)
			if len(tasks) != 2 || len(blocks) != 2 {
				t.Fatalf("want 2 tasks and nothing else, got %+v", blocks)
			}
			a, b := tasks[0].Task, tasks[1].Task
			if b.Title != "Check the docs" || tasks[1].Title != b.Title || b.Model != "gpt-6.3-astra" || b.ParentTaskID != a.ID {
				t.Errorf("title %q, model %q, parent %q", b.Title, b.Model, b.ParentTaskID)
			}
			if b.Status != protocol.BackgroundTaskCompleted || b.Output != "docs are fine" || len(b.Steps) != 1 {
				t.Errorf("its end is lost: %+v", b)
			}
		})
	}
}
