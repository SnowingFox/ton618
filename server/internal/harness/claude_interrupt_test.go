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

// Stopping the main turn while background subagents run sends an `interrupt` control_request
// instead of killing the CLI process, keeping background tasks running and stdin open for steers.
func TestClaudeInterruptMainKeepsBackgroundSubagentsAlive(t *testing.T) {
	interrupted := make(chan struct{}, 1)
	finish := make(chan struct{})
	subagentStarted := make(chan struct{}, 1)

	mock := &mockExecTarget{
		handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			// Consume initialize + first user prompt
			for i := 0; i < 2 && sc.Scan(); i++ {
			}
			// Spawn a background subagent
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "call_bg", "name": "Agent", "input": map[string]any{
					"description": "Worker", "prompt": "Do work", "run_in_background": true}},
			}}})
			writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "call_bg", "content": "Async agent launched.\nagentId: a99"},
			}}, "tool_use_result": map[string]any{"isAsync": true, "status": "async_launched", "agentId": "a99"}})

			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) != nil {
					continue
				}
				if frame["type"] == "control_request" {
					reqID, _ := frame["request_id"].(string)
					reqMap, _ := frame["request"].(map[string]any)
					if reqMap["subtype"] == "interrupt" {
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": reqID,
								"response":   map[string]any{},
							},
						})
						writeJSON(stdout, map[string]any{
							"type": "result", "subtype": "error_during_execution", "is_error": true,
							"errors": []string{"interrupted"},
						})
						select {
						case interrupted <- struct{}{}:
						default:
						}
					}
				} else if frame["type"] == "user" {
					uid, _ := frame["uuid"].(string)
					writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
					writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"role": "user",
						"content": "<task-notification><task-id>a99</task-id><tool-use-id>call_bg</tool-use-id><status>completed</status><summary>done</summary><result>ok</result></task-notification>"}})
					writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
					close(finish)
					return nil
				}
			}
			return nil
		},
	}

	var mu sync.Mutex
	var events []protocol.StreamEvent
	cb := harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Type == "task_started" && ev.TaskID == "call_bg" {
				select {
				case subagentStarted <- struct{}{}:
				default:
				}
			}
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-int", TurnID: "turn-1", Prompt: "go",
	}, cb)
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	select {
	case <-subagentStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for subagent start")
	}

	interruptible, ok := active.(harness.InterruptibleTurn)
	if !ok {
		t.Fatal("claudeActiveTurn must implement InterruptibleTurn")
	}
	keptAlive, err := interruptible.InterruptMain(context.Background())
	if err != nil || !keptAlive {
		t.Fatalf("InterruptMain: keptAlive=%v err=%v", keptAlive, err)
	}
	select {
	case <-interrupted:
	case <-time.After(3 * time.Second):
		t.Fatal("CLI never received interrupt control_request")
	}

	// Process and stdin must still be alive so a follow-up steer succeeds.
	if in, ok := active.(harness.InputStateReporter); ok && !in.AcceptsInput() {
		t.Fatal("stdin was closed after InterruptMain while subagent is still running")
	}
	steerable := active.(harness.SteerableTurn)
	if _, err := steerable.SteerWithOptions(context.Background(), harness.SteerInput{SteerID: "st-after", Text: "follow up"}); err != nil {
		t.Fatalf("steer after InterruptMain failed: %v", err)
	}

	select {
	case <-finish:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn completion")
	}
	out, err := active.Wait()
	if err != nil || out == nil || out.ErrorMessage != "" {
		t.Fatalf("expected clean outcome after InterruptMain+follow-up, got out=%+v err=%v", out, err)
	}

	mu.Lock()
	defer mu.Unlock()
	sawWaiting := false
	for _, ev := range events {
		if ev.Type == "turn_waiting" && ev.WaitingOn != nil && *ev.WaitingOn > 0 {
			sawWaiting = true
		}
		if ev.Type == "task_completed" && ev.Status == string(protocol.BackgroundTaskStopped) {
			t.Fatalf("background subagent was flipped to stopped on InterruptMain: %+v", ev)
		}
	}
	if !sawWaiting {
		t.Fatal("expected turn_waiting event after InterruptMain")
	}
}

// When multiple steers from one sender arrive while the previous steer is still unconsumed, the
// harness cancels the pending async message and merges them into ONE combined user frame, but
// still reports every steer on its own turn_steered with its own text and images (TON-332).
func TestClaudeSteerCoalescesPendingMessages(t *testing.T) {
	var stdinMu sync.Mutex
	var userFrames []map[string]any
	readyForSteers := make(chan struct{}, 1)
	secondWritten := make(chan struct{}, 1)

	mock := &mockExecTarget{
		handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}
			// Keep turn busy so steers queue
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "call_b", "name": "Bash", "input": map[string]any{"command": "sleep 1"}},
			}}})
			readyForSteers <- struct{}{}

			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) != nil {
					continue
				}
				switch frame["type"] {
				case "control_request":
					reqID, _ := frame["request_id"].(string)
					reqMap, _ := frame["request"].(map[string]any)
					if reqMap["subtype"] == "cancel_async_message" {
						// Mirror real Claude Code: emit command_lifecycle(cancelled) BEFORE control_response.
						if msgUUID, _ := reqMap["message_uuid"].(string); msgUUID != "" {
							writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": msgUUID, "state": "cancelled"})
						}
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": reqID,
								"response":   map[string]any{"cancelled": true},
							},
						})
					}
				case "user":
					stdinMu.Lock()
					userFrames = append(userFrames, frame)
					count := len(userFrames)
					stdinMu.Unlock()
					if count == 3 {
						uid, _ := frame["uuid"].(string)
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
						writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
						secondWritten <- struct{}{}
						return nil
					}
				}
			}
			return nil
		},
	}

	var evMu sync.Mutex
	var steeredEvents []protocol.StreamEvent
	cb := harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_steered" {
				evMu.Lock()
				steeredEvents = append(steeredEvents, ev)
				evMu.Unlock()
			}
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-merge", TurnID: "turn-m", Prompt: "go",
	}, cb)
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	<-readyForSteers

	st := active.(harness.SteerableTurn)
	png1 := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{SteerID: "s1", Text: "first point"}); err != nil {
		t.Fatalf("steer 1: %v", err)
	}
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID:     "s2",
		Text:        "second point",
		Attachments: []protocol.TurnAttachment{{ID: "img-1", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: png1}},
	}); err != nil {
		t.Fatalf("steer 2: %v", err)
	}
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{SteerID: "s3", Text: "third point"}); err != nil {
		t.Fatalf("steer 3: %v", err)
	}

	select {
	case <-secondWritten:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for merged steer")
	}
	_, _ = active.Wait()

	stdinMu.Lock()
	last := userFrames[len(userFrames)-1]
	stdinMu.Unlock()
	msg, _ := last["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	var frameText string
	frameImages := 0
	for _, raw := range content {
		blk, _ := raw.(map[string]any)
		if blk["type"] == "image" {
			frameImages++
		}
		if blk["type"] == "text" {
			frameText, _ = blk["text"].(string)
		}
	}
	if last["uuid"] != "s3" || frameText != "first point\n\nsecond point\n\nthird point" || frameImages != 1 {
		t.Fatalf("Claude should get one combined frame with the image: uuid=%v text=%q images=%d", last["uuid"], frameText, frameImages)
	}

	evMu.Lock()
	defer evMu.Unlock()
	if len(steeredEvents) != 3 {
		t.Fatalf("expected one turn_steered per steer, got %d: %+v", len(steeredEvents), steeredEvents)
	}
	want := []struct{ id, text, img string }{{"s1", "first point", ""}, {"s2", "second point", "img-1"}, {"s3", "third point", ""}}
	for i, w := range want {
		ev := steeredEvents[i]
		if ev.SteerID != w.id || ev.SteerText != w.text || len(ev.MergedSteerIDs) != 0 {
			t.Fatalf("event %d = id %q text %q merged %v, want %s %q", i, ev.SteerID, ev.SteerText, ev.MergedSteerIDs, w.id, w.text)
		}
		if (w.img == "") != (len(ev.Attachments) == 0) || (w.img != "" && ev.Attachments[0].ID != w.img) {
			t.Fatalf("event %d attachments = %+v, want %q", i, ev.Attachments, w.img)
		}
	}
}

// Stopping a turn that only has FOREGROUND subagents (run_in_background: false) must not use
// InterruptMain (which leaves the CLI to emit error_during_execution); InterruptMain returns
// keptAlive=false so CancelTurn cancels cleanly. And any user-abort tool_result error from
// Claude ("The user doesn't want to proceed with this tool use") maps to stopped, never error.
func TestClaudeStopForegroundSubagentsCancelsCleanlyWithoutError(t *testing.T) {
	subagentStarted := make(chan struct{}, 1)
	releaseExit := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}
			// Foreground Agent call (run_in_background: false)
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "call_fg", "name": "Agent", "input": map[string]any{
					"description": "Explore server", "prompt": "Explore", "run_in_background": false}},
			}}})
			select {
			case <-ctx.Done():
			case <-releaseExit:
			}
			// Emit Claude's abort tool_result just before exiting
			writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "call_fg", "is_error": true,
					"content": "The user doesn't want to proceed with this tool use. The tool use was rejected."},
			}}})
			writeJSON(stdout, map[string]any{
				"type": "result", "subtype": "error_during_execution", "is_error": true,
				"errors": []string{"[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=tool_use"},
			})
			return nil
		},
	}

	var mu sync.Mutex
	var events []protocol.StreamEvent
	cb := harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Type == "task_started" && ev.TaskID == "call_fg" {
				select {
				case subagentStarted <- struct{}{}:
				default:
				}
			}
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-fg-stop", TurnID: "turn-fg", Prompt: "explore",
	}, cb)
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-subagentStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for foreground subagent start")
	}

	interruptible := active.(harness.InterruptibleTurn)
	keptAlive, err := interruptible.InterruptMain(context.Background())
	if err != nil {
		t.Fatalf("InterruptMain error: %v", err)
	}
	if keptAlive {
		t.Fatal("InterruptMain must return keptAlive=false when only foreground subagents are running")
	}
	_ = active.Cancel(context.Background())
	close(releaseExit)

	out, err := active.Wait()
	if err != nil || out == nil || !out.Cancelled {
		t.Fatalf("expected clean Cancelled outcome, got out=%+v err=%v", out, err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, ev := range events {
		if ev.Type == "task_completed" && ev.TaskID == "call_fg" && ev.Status == string(protocol.BackgroundTaskError) {
			t.Fatalf("aborted foreground subagent must be stopped, not error: %+v", ev)
		}
	}
}
