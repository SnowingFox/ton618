package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// steerNudgeCLI mimics Claude Code while the main agent waits on one foreground Bash call
// (`call_long`): a steer stays queued until the harness asks for that call to move to the
// background, as Ctrl+B does. finishFast makes the command return on its own right after the
// steer arrives instead.
type steerNudgeCLI struct {
	finishFast bool

	mu         sync.Mutex
	bgRequests []map[string]any
	ready      chan struct{}
}

func (c *steerNudgeCLI) handler(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for i := 0; i < 2 && sc.Scan(); i++ {
	}
	writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "id": "call_long", "name": "Bash", "input": map[string]any{"command": "make test"}},
	}}})
	writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_started", "task_id": "bnative1",
		"tool_use_id": "call_long", "description": "Run tests", "is_backgrounded": false, "task_type": "local_bash"})
	// A shell inside a subagent is never moved on its own.
	writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_started", "task_id": "bnested",
		"tool_use_id": "call_nested", "is_backgrounded": false, "task_type": "local_bash",
		"owned_by_subagent": true, "parent_task_id": "aother"})
	close(c.ready)

	var steerID string
	deliver := func(result string) {
		writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "call_long", "content": result},
		}}})
		writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": steerID, "state": "started"})
		writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": "ok"},
		}}})
		writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": steerID, "state": "completed"})
		writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
	}
	for sc.Scan() {
		var frame map[string]any
		if json.Unmarshal(sc.Bytes(), &frame) != nil {
			continue
		}
		switch frame["type"] {
		case "user":
			steerID, _ = frame["uuid"].(string)
			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": steerID, "state": "queued"})
			if c.finishFast {
				writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_notification", "task_id": "bnative1",
					"tool_use_id": "call_long", "status": "completed"})
				deliver("PASS")
				return nil
			}
		case "control_request":
			reqID, _ := frame["request_id"].(string)
			req, _ := frame["request"].(map[string]any)
			if req["subtype"] != "background_tasks" {
				continue
			}
			c.mu.Lock()
			c.bgRequests = append(c.bgRequests, req)
			c.mu.Unlock()
			moved := req["tool_use_id"] == "call_long"
			if moved {
				writeJSON(stdout, map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{
					map[string]any{"task_id": "bnative1", "task_type": "local_bash", "description": "Run tests"},
				}})
				writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_updated", "task_id": "bnative1",
					"patch": map[string]any{"is_backgrounded": true}})
			}
			writeJSON(stdout, map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": reqID, "response": map[string]any{"backgrounded": moved},
			}})
			if moved {
				deliver("Command was manually backgrounded by user with ID: bnative1.")
				return nil
			}
		}
	}
	return nil
}

func (c *steerNudgeCLI) requests() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.bgRequests...)
}

func startSteerNudgeTurn(t *testing.T, cli *steerNudgeCLI) (harness.ActiveTurn, func() []protocol.StreamEvent) {
	t.Helper()
	var mu sync.Mutex
	var events []protocol.StreamEvent
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: cli.handler},
		harness.TurnRequest{ThreadID: "thr-nudge", TurnID: "turn-nudge", Prompt: "run the tests"},
		harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-cli.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("CLI never started the foreground command")
	}
	return active, func() []protocol.StreamEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]protocol.StreamEvent(nil), events...)
	}
}

func waitTurn(t *testing.T, active harness.ActiveTurn) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_, _ = active.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never finished: the steer stayed queued behind the foreground command")
	}
}

// A steer sent while the main agent waits on a long foreground command moves that command to
// the background (it keeps running) so the steer reaches the model instead of waiting minutes.
func TestClaudeSteerMovesLongForegroundCommandToBackground(t *testing.T) {
	defer harness.SetSteerNudgeGraceForTest(50 * time.Millisecond)()
	cli := &steerNudgeCLI{ready: make(chan struct{})}
	active, events := startSteerNudgeTurn(t, cli)

	receipt, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(),
		harness.SteerInput{SteerID: "steer-1", Text: "also check the lint", FromPerson: true})
	if err != nil || receipt.Status != "queued" {
		t.Fatalf("steer: receipt=%+v err=%v", receipt, err)
	}
	waitTurn(t, active)

	reqs := cli.requests()
	if len(reqs) != 1 || reqs[0]["tool_use_id"] != "call_long" {
		t.Fatalf("want one background_tasks request for call_long only, got %v", reqs)
	}
	steered, shellBackground := false, false
	for _, ev := range events() {
		if ev.Type == "turn_steered" && ev.SteerID == "steer-1" {
			steered = true
		}
		if ev.Type == "task_started" && ev.Kind == protocol.BackgroundTaskShell {
			shellBackground = true
		}
		if ev.Type == "task_completed" && ev.Status == string(protocol.BackgroundTaskStopped) {
			t.Fatalf("the command must keep running in the background, got %+v", ev)
		}
	}
	if !steered {
		t.Fatal("steer was never delivered (no turn_steered)")
	}
	if !shellBackground {
		t.Fatal("the moved command should show as a running background shell task")
	}
}

// A command that returns within the grace period is left alone: the steer lands on its own.
func TestClaudeSteerLeavesShortForegroundCommandAlone(t *testing.T) {
	defer harness.SetSteerNudgeGraceForTest(400 * time.Millisecond)()
	cli := &steerNudgeCLI{ready: make(chan struct{}), finishFast: true}
	active, events := startSteerNudgeTurn(t, cli)

	if _, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(),
		harness.SteerInput{SteerID: "steer-2", Text: "thanks", FromPerson: true}); err != nil {
		t.Fatalf("steer: %v", err)
	}
	waitTurn(t, active)
	time.Sleep(600 * time.Millisecond)

	if reqs := cli.requests(); len(reqs) != 0 {
		t.Fatalf("a command that finished on its own must not be moved, got %v", reqs)
	}
	steered := false
	for _, ev := range events() {
		if ev.Type == "turn_steered" && ev.SteerID == "steer-2" {
			steered = true
		}
	}
	if !steered {
		t.Fatal("steer was never delivered (no turn_steered)")
	}
}

// A message from another agent (crew update, thread message) waits for the next step as before:
// it never moves the agent's own command to the background.
func TestClaudeSteerFromAgentDoesNotMoveCommand(t *testing.T) {
	defer harness.SetSteerNudgeGraceForTest(50 * time.Millisecond)()
	cli := &steerNudgeCLI{ready: make(chan struct{})}
	active, _ := startSteerNudgeTurn(t, cli)

	if _, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(),
		harness.SteerInput{SteerID: "steer-3", Text: "[crew update] TH-9 finished"}); err != nil {
		t.Fatalf("steer: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	if reqs := cli.requests(); len(reqs) != 0 {
		t.Fatalf("an agent message must not move the command to the background, got %v", reqs)
	}
	_ = active.Cancel(context.Background())
	waitTurn(t, active)
}
