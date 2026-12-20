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

func readInitialClaudePromptUUID(sc *bufio.Scanner) string {
	for i := 0; i < 2 && sc.Scan(); i++ {
		var frame map[string]any
		if json.Unmarshal(sc.Bytes(), &frame) == nil && frame["type"] == "user" {
			if u, _ := frame["uuid"].(string); u != "" {
				return u
			}
		}
	}
	return ""
}

// Reproduces TON-248: when Claude Code resumes a session whose previous turn ended with an
// active background Monitor/shell, it emits `task_notification (reason: unfinished_at_resume)`
// and a 0-turn synthetic `result` (`origin.kind: "task-notification"`, `queued_turn_count: 0`)
// BEFORE starting the turn's initial prompt. That synthetic result must never close stdin:
// once the turn launches a new Monitor and enters `Waiting for 1 shell`, mid-turn steers must
// still deliver immediately while keeping the Monitor alive.
func TestClaudeResumeUnfinishedTaskReplayKeepsStdinOpenForSteerWhileWaiting(t *testing.T) {
	runResumeReplayCase(t, false)
}

// Same resume replay when the 0-turn synthetic `result` races ahead of `command_lifecycle(queued)`.
func TestClaudeResumeUnfinishedTaskReplayResultBeforeCommandLifecycle(t *testing.T) {
	runResumeReplayCase(t, true)
}

func runResumeReplayCase(t *testing.T, resultBeforeQueued bool) {
	t.Helper()
	waitingCh := make(chan int, 4)
	steerDeliveredCh := make(chan string, 4)
	var mu sync.Mutex
	var events []protocol.StreamEvent

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)
			if initUUID == "" {
				t.Errorf("missing initial prompt uuid")
				return nil
			}

			// 1. Orphan task replay from previous cancelled session (exact Claude CLI v2.1.348 frames).
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_notification",
				"task_id":     "bold123",
				"tool_use_id": "toolu_old_mon",
				"status":      "stopped",
				"reason":      "unfinished_at_resume",
				"summary":     "Background shell command didn't finish before the previous session ended",
			})
			if !resultBeforeQueued {
				writeJSON(stdout, map[string]any{
					"type":         "command_lifecycle",
					"command_uuid": initUUID,
					"state":        "queued",
				})
			}
			writeJSON(stdout, map[string]any{
				"type":              "result",
				"subtype":           "success",
				"is_error":          false,
				"num_turns":         0,
				"stop_reason":       nil,
				"queued_turn_count": 0,
				"origin":            map[string]any{"kind": "task-notification"},
				"usage": map[string]any{
					"input_tokens":  0,
					"output_tokens": 0,
				},
			})
			if resultBeforeQueued {
				writeJSON(stdout, map[string]any{
					"type":         "command_lifecycle",
					"command_uuid": initUUID,
					"state":        "queued",
				})
			}

			// 2. Real initial prompt starts, launches a new Monitor, replies, and enters idle-waiting.
			writeJSON(stdout, map[string]any{
				"type":         "command_lifecycle",
				"command_uuid": initUUID,
				"state":        "started",
			})
			writeJSON(stdout, map[string]any{
				"type":               "system",
				"subtype":            "status",
				"status":             "requesting",
				"user_message_uuids": []string{initUUID},
			})
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_mon2", "name": "Monitor",
						"input": map[string]any{"command": "while true; do sleep 45; done", "description": "watch crew"}},
				}},
			})
			writeJSON(stdout, map[string]any{
				"type":            "system",
				"subtype":         "task_started",
				"task_id":         "bmon2",
				"tool_use_id":     "toolu_mon2",
				"description":     "watch crew",
				"is_backgrounded": true,
				"task_type":       "local_bash",
			})
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_mon2",
						"content": "Monitor started (task bmon2, expires in 30m)."},
				}},
			})
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{"content": []any{
					map[string]any{"type": "text", "text": "Waiting for crew updates."},
				}},
			})
			writeJSON(stdout, map[string]any{
				"type":               "result",
				"subtype":            "success",
				"is_error":           false,
				"num_turns":          2,
				"stop_reason":        "end_turn",
				"user_message_uuid":  initUUID,
				"user_message_uuids": []string{initUUID},
				"queued_turn_count":  0,
				"usage":              map[string]any{"input_tokens": 200, "output_tokens": 30},
			})
			writeJSON(stdout, map[string]any{
				"type":         "command_lifecycle",
				"command_uuid": initUUID,
				"state":        "completed",
			})

			// 3. Process two steers while Monitor remains running, then complete Monitor & finish.
			steersHandled := 0
			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) != nil || frame["type"] != "user" {
					continue
				}
				uid, _ := frame["uuid"].(string)
				writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "queued"})
				writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
				writeJSON(stdout, map[string]any{"type": "system", "subtype": "status", "status": "requesting", "user_message_uuids": []string{uid}})
				writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "text", "text": "Handled steer " + uid},
				}}})
				writeJSON(stdout, map[string]any{
					"type":               "result",
					"subtype":            "success",
					"is_error":           false,
					"num_turns":          1,
					"stop_reason":        "end_turn",
					"user_message_uuid":  uid,
					"user_message_uuids": []string{uid},
					"queued_turn_count":  0,
					"usage":              map[string]any{"input_tokens": 50, "output_tokens": 10},
				})
				writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "completed"})
				steersHandled++
				if steersHandled >= 2 {
					writeJSON(stdout, map[string]any{
						"type": "system", "subtype": "task_notification",
						"task_id": "bmon2", "tool_use_id": "toolu_mon2", "status": "completed", "summary": "done",
					})
					return nil
				}
			}
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID:          "thr-resume",
		TurnID:            "turn-resume",
		ProviderSessionID: "sess-prev",
		Prompt:            "[crew update] TH-2697 completed",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Type == "turn_waiting" && ev.WaitingOn != nil {
				select {
				case waitingCh <- *ev.WaitingOn:
				default:
				}
			}
			if ev.Type == "turn_steered" {
				select {
				case steerDeliveredCh <- ev.SteerID:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	// Wait until turn enters Waiting for 1 shell.
	waitForWaitingCount(t, waitingCh, 1)

	if in, ok := active.(harness.InputStateReporter); !ok || !in.AcceptsInput() {
		t.Fatalf("stdin was closed prematurely after unfinished_at_resume replay; AcceptsInput()=%v", ok && in.AcceptsInput())
	}

	st := active.(harness.SteerableTurn)
	for _, id := range []string{"steer-1", "steer-2"} {
		receipt, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
			SteerID:    id,
			Text:       "这里滚动有 bug，会一直颤抖 " + id,
			FromPerson: true,
		})
		if err != nil {
			t.Fatalf("SteerWithOptions(%s) while waiting failed: %v", id, err)
		}
		if receipt.Status != "queued" {
			t.Fatalf("unexpected receipt for %s: %+v", id, receipt)
		}
		select {
		case got := <-steerDeliveredCh:
			if got != id {
				t.Fatalf("expected turn_steered for %s, got %s", id, got)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for turn_steered(%s)", id)
		}
		if id == "steer-1" {
			// After steer-1 finishes, Monitor is still alive so turn returns to Waiting for 1 shell.
			waitForWaitingCount(t, waitingCh, 1)
		}
	}

	out, err := active.Wait()
	if err != nil || out == nil || out.ErrorMessage != "" {
		t.Fatalf("unexpected outcome: out=%+v err=%v", out, err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, ev := range events {
		if ev.Type == "turn_usage" && ev.Usage != nil && ev.Usage.InputTokens == 0 && ev.Usage.OutputTokens == 0 {
			t.Fatalf("spurious 0-token turn_usage emitted from unfinished_at_resume result: %+v", ev)
		}
	}
}

func waitForWaitingCount(t *testing.T, ch <-chan int, want int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got := <-ch:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for turn_waiting=%d", want)
		}
	}
}

// Slow-TTFT follow-up requests (e.g. 60s+ xhigh thinking after a background shell finishes)
// emit `system: status: requesting` immediately before the model sends any stream_event.
// That signal must cancel the idle-close timer and clear sawResult so stdin never closes mid-request.
func TestClaudeSlowTTFTRequestingStatusCancelsIdleCloseTimer(t *testing.T) {
	defer harness.SetIdleCloseGraceForTest(60 * time.Millisecond)()

	waitingCh := make(chan int, 8)
	requestingSent := make(chan struct{})
	releaseAssistant := make(chan struct{})
	steerReceived := make(chan string, 1)

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)

			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "toolu_bg", "name": "Bash",
					"input": map[string]any{"command": "sleep 1", "run_in_background": true}},
			}}})
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_started", "task_id": "bbg1", "tool_use_id": "toolu_bg", "is_backgrounded": true, "task_type": "local_bash"})
			writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_bg", "content": "Command running in background with ID: bbg1."},
			}}})
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "user_message_uuids": []string{initUUID}})

			// Background shell completes → arms idleCloseTimer (60ms).
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_notification", "task_id": "bbg1", "tool_use_id": "toolu_bg", "status": "completed", "summary": "done"})
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{}})
			// Claude immediately begins a slow-TTFT follow-up API call (status: requesting).
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "status", "status": "requesting"})
			close(requestingSent)

			// Real Claude CLI reads stdin asynchronously while an API request is in flight.
			go func() {
				for sc.Scan() {
					var frame map[string]any
					if json.Unmarshal(sc.Bytes(), &frame) == nil && frame["type"] == "user" {
						uid, _ := frame["uuid"].(string)
						steerReceived <- uid
						return
					}
				}
			}()

			// Wait longer than idleCloseGrace before emitting assistant response.
			<-releaseAssistant
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "Slow TTFT reply."},
			}}})
			uid := <-steerReceived
			if uid != "steer-slow" {
				t.Errorf("expected steer-slow on stdin, got %q", uid)
			}
			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "user_message_uuids": []string{uid}})
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-ttft", TurnID: "turn-ttft", Prompt: "run bg",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_waiting" && ev.WaitingOn != nil {
				select {
				case waitingCh <- *ev.WaitingOn:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	<-requestingSent
	waitForWaitingCount(t, waitingCh, 0)
	// Sleep > 3× idleCloseGrace while no stream_event has arrived yet.
	time.Sleep(200 * time.Millisecond)

	if in, ok := active.(harness.InputStateReporter); !ok || !in.AcceptsInput() {
		close(releaseAssistant)
		t.Fatalf("idleCloseTimer closed stdin during slow-TTFT status=requesting request")
	}

	if _, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-slow", Text: "update while thinking", FromPerson: true,
	}); err != nil {
		close(releaseAssistant)
		t.Fatalf("steer during slow-TTFT request failed: %v", err)
	}
	close(releaseAssistant)

	done := make(chan struct{})
	go func() {
		_, _ = active.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow-TTFT turn + steer to finish")
	}
}

// After skipping the pre-prompt `unfinished_at_resume` synthetic result, once the real initial
// prompt completes with no active background tasks or pending steers, stdin must still close
// immediately so normal resumed turns exit cleanly without hanging.
func TestClaudeResumeUnfinishedTaskReplayClosesStdinOnceRealPromptFinishes(t *testing.T) {
	stdinEOF := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)

			writeJSON(stdout, map[string]any{
				"type": "system", "subtype": "task_notification",
				"task_id": "bold1", "tool_use_id": "toolu_old", "status": "stopped",
				"reason": "unfinished_at_resume", "summary": "Background shell command didn't finish before the previous session ended",
			})
			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "queued"})
			writeJSON(stdout, map[string]any{
				"type": "result", "subtype": "success", "is_error": false,
				"num_turns": 0, "origin": map[string]any{"kind": "task-notification"}, "queued_turn_count": 0,
			})
			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "All done."},
			}}})
			writeJSON(stdout, map[string]any{
				"type": "result", "subtype": "success", "is_error": false,
				"num_turns": 1, "stop_reason": "end_turn",
				"user_message_uuid": initUUID, "user_message_uuids": []string{initUUID}, "queued_turn_count": 0,
			})
			// Drain stdin until EOF (like real Claude CLI exiting when stdin closes).
			for sc.Scan() {
			}
			close(stdinEOF)
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-resume-close", TurnID: "turn-rc", ProviderSessionID: "sess-old", Prompt: "hello",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	select {
	case <-stdinEOF:
	case <-time.After(3 * time.Second):
		_ = active.Cancel(context.Background())
		t.Fatal("stdin did not close after the real resumed prompt completed")
	}
	out, err := active.Wait()
	if err != nil || out == nil || out.FinalText != "All done." {
		t.Fatalf("unexpected outcome: out=%+v err=%v", out, err)
	}
}

// Claude CLI does not exit when stdin closes after an API error result if a background Monitor
// or shell is still running. Keeping stdin open while active background tasks remain lets the
// user steer to recover instead of trapping steers behind a dead stdin pipe.
func TestClaudeErrorResultWithActiveMonitorKeepsStdinOpenForSteer(t *testing.T) {
	errResultEmitted := make(chan struct{})
	recovered := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)

			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "toolu_m", "name": "Monitor",
					"input": map[string]any{"command": "sleep 60", "description": "watch"}},
			}}})
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_started", "task_id": "bm1", "tool_use_id": "toolu_m", "is_backgrounded": true, "task_type": "local_bash"})
			writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_m", "content": "Monitor started (task bm1)."},
			}}})
			writeJSON(stdout, map[string]any{
				"type":               "result",
				"subtype":            "success",
				"is_error":           true,
				"result":             "API Error: 500 overloaded",
				"user_message_uuids": []string{initUUID},
			})
			close(errResultEmitted)

			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) == nil && frame["type"] == "user" {
					uid, _ := frame["uuid"].(string)
					writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
					writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
						map[string]any{"type": "text", "text": "Recovered!"},
					}}})
					writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_notification", "task_id": "bm1", "tool_use_id": "toolu_m", "status": "completed"})
					writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "user_message_uuids": []string{uid}})
					close(recovered)
					return nil
				}
			}
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-err-bg", TurnID: "turn-err-bg", Prompt: "watch",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	<-errResultEmitted
	time.Sleep(50 * time.Millisecond)

	if in, ok := active.(harness.InputStateReporter); !ok || !in.AcceptsInput() {
		t.Fatalf("stdin must stay open while background Monitor is still active after an error result")
	}
	if _, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-recover", Text: "try again", FromPerson: true,
	}); err != nil {
		t.Fatalf("recovery steer failed: %v", err)
	}
	select {
	case <-recovered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovery steer")
	}
	out, err := active.Wait()
	if err != nil || out == nil || out.ErrorMessage != "" {
		t.Fatalf("expected clean recovery outcome, got out=%+v err=%v", out, err)
	}
}

// A background task-notification result (`origin.kind: "task-notification"`, no user_message_uuids)
// arriving while a consumed steer is still in flight must not falsely mark that steer completed
// and close stdin before the steer finishes.
func TestClaudeTaskNotificationResultDoesNotCompleteInFlightSteer(t *testing.T) {
	waitingCh := make(chan int, 4)
	steerStarted := make(chan struct{})
	notifResultSent := make(chan struct{})
	allowFinish := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)

			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "toolu_m", "name": "Monitor",
					"input": map[string]any{"command": "sleep 60", "description": "watch"}},
			}}})
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_started", "task_id": "bm1", "tool_use_id": "toolu_m", "is_backgrounded": true, "task_type": "local_bash"})
			writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_m", "content": "Monitor started (task bm1)."},
			}}})
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "user_message_uuids": []string{initUUID}})

			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) == nil && frame["type"] == "user" {
					uid, _ := frame["uuid"].(string)
					writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
					close(steerStarted)
					// Monitor finishes and emits a task-notification result without user_message_uuids
					// while the steer is still running!
					writeJSON(stdout, map[string]any{"type": "system", "subtype": "task_notification", "task_id": "bm1", "tool_use_id": "toolu_m", "status": "completed"})
					writeJSON(stdout, map[string]any{
						"type":              "result",
						"subtype":           "success",
						"is_error":          false,
						"num_turns":         0,
						"origin":            map[string]any{"kind": "task-notification"},
						"queued_turn_count": 0,
					})
					close(notifResultSent)
					<-allowFinish
					writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "user_message_uuids": []string{uid}})
					return nil
				}
			}
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-notif-steer", TurnID: "turn-ns", Prompt: "watch",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_waiting" && ev.WaitingOn != nil {
				select {
				case waitingCh <- *ev.WaitingOn:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	waitForWaitingCount(t, waitingCh, 1)

	if _, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-inflight", Text: "handle this", FromPerson: true,
	}); err != nil {
		t.Fatalf("SteerWithOptions: %v", err)
	}
	<-steerStarted
	<-notifResultSent
	time.Sleep(50 * time.Millisecond)

	if in, ok := active.(harness.InputStateReporter); !ok || !in.AcceptsInput() {
		close(allowFinish)
		t.Fatalf("task-notification result falsely completed in-flight steer and closed stdin")
	}
	close(allowFinish)
	if _, err := active.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}

// TON-305(4a): SteerWithOptions must build and validate the merged payload BEFORE cancelling
// Steer #1 so Steer #1 is never lost if Steer #2 fails validation/build.
func TestClaudeSteerBuildFailureDoesNotCancelFirstSteer(t *testing.T) {
	steer1Received := make(chan struct{})
	consumeSteer1 := make(chan struct{})
	var cancelSent sync.Mutex
	var cancelledIDs []string
	var steeredText string
	var steeredMu sync.Mutex

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)
			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})

			go func() {
				<-consumeSteer1
				writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": "steer-1", "state": "started"})
				writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "user_message_uuids": []string{initUUID, "steer-1"}})
			}()

			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) != nil {
					continue
				}
				switch frame["type"] {
				case "user":
					if uid, _ := frame["uuid"].(string); uid == "steer-1" {
						close(steer1Received)
					}
				case "control_request":
					reqID, _ := frame["request_id"].(string)
					req, _ := frame["request"].(map[string]any)
					if req != nil && req["subtype"] == "cancel_async_message" {
						uid, _ := req["message_uuid"].(string)
						cancelSent.Lock()
						cancelledIDs = append(cancelledIDs, uid)
						cancelSent.Unlock()
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": reqID,
								"response":   map[string]any{"cancelled": true},
							},
						})
					}
				}
			}
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-steer-keep", TurnID: "turn-sk", Prompt: "work",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_steered" {
				steeredMu.Lock()
				steeredText = ev.Text
				steeredMu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	st := active.(harness.SteerableTurn)
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-1", Text: "keep this steer safe", FromPerson: true,
	}); err != nil {
		t.Fatalf("Steer #1: %v", err)
	}
	<-steer1Received

	// Steer #2 has corrupt image data so BuildClaudeUserContent fails.
	_, err = st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-2-bad",
		Text:    "bad image steer",
		Attachments: []protocol.TurnAttachment{
			{ID: "img-bad", Kind: "image", Name: "bad.png", MimeType: "image/png", DataURL: "data:image/png;base64,!!!not-base64!!!"},
		},
		FromPerson: true,
	})
	if err == nil {
		t.Fatal("expected Steer #2 with invalid base64 image to fail")
	}

	cancelSent.Lock()
	gotCancels := append([]string(nil), cancelledIDs...)
	cancelSent.Unlock()
	if len(gotCancels) != 0 {
		t.Fatalf("cancel_async_message was sent for Steer #1 before Steer #2 payload validated: %v", gotCancels)
	}

	close(consumeSteer1)
	if _, err := active.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	steeredMu.Lock()
	gotText := steeredText
	steeredMu.Unlock()
	if gotText != "keep this steer safe" {
		t.Fatalf("Steer #1 lost; turn_steered text = %q", gotText)
	}
}

// TON-305(4a): While Steer #2 is coalescing Steer #1 (between cancel_async_message and writing
// the merged frame), concurrent idle-close must NOT close stdin and drop both steers.
func TestClaudeSteerMergePinsStdinAgainstConcurrentIdleClose(t *testing.T) {
	steer1Received := make(chan struct{})
	resultSent := make(chan struct{})
	mergedReceived := make(chan string, 1)

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			initUUID := readInitialClaudePromptUUID(sc)
			writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})

			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) != nil {
					continue
				}
				switch frame["type"] {
				case "user":
					uid, _ := frame["uuid"].(string)
					if uid == "steer-1" {
						// Initial prompt finishes while steer-1 is still queued (so stdin stays open).
						writeJSON(stdout, map[string]any{
							"type": "result", "subtype": "success", "is_error": false,
							"num_turns": 1, "stop_reason": "end_turn",
							"user_message_uuid": initUUID, "user_message_uuids": []string{initUUID},
						})
						close(steer1Received)
						close(resultSent)
					} else if uid == "steer-2" {
						msg, _ := frame["message"].(map[string]any)
						content, _ := msg["content"].(string)
						mergedReceived <- content
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
						writeJSON(stdout, map[string]any{
							"type": "result", "subtype": "success", "is_error": false,
							"num_turns": 1, "stop_reason": "end_turn",
							"user_message_uuid": uid, "user_message_uuids": []string{uid},
						})
						return nil
					}
				case "control_request":
					reqID, _ := frame["request_id"].(string)
					req, _ := frame["request"].(map[string]any)
					if req != nil && req["subtype"] == "cancel_async_message" {
						uid, _ := req["message_uuid"].(string)
						// Emit command_lifecycle(cancelled) and a synthetic result BEFORE replying
						// control_response — simulating closeStdinIfIdle firing mid-coalesce!
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "cancelled"})
						writeJSON(stdout, map[string]any{
							"type": "result", "subtype": "success", "is_error": false,
							"num_turns": 0, "stop_reason": "end_turn",
							"user_message_uuid": initUUID, "user_message_uuids": []string{initUUID},
						})
						time.Sleep(30 * time.Millisecond)
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": reqID,
								"response":   map[string]any{"cancelled": true},
							},
						})
					}
				}
			}
			return nil
		},
	}

	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-steer-pin", TurnID: "turn-sp", Prompt: "work",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	st := active.(harness.SteerableTurn)
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-1", Text: "first steer", FromPerson: true,
	}); err != nil {
		t.Fatalf("Steer #1: %v", err)
	}
	<-steer1Received
	<-resultSent
	time.Sleep(20 * time.Millisecond)

	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-2", Text: "second steer", FromPerson: true,
	}); err != nil {
		t.Fatalf("Steer #2 failed during coalesce (stdin closed prematurely!): %v", err)
	}

	select {
	case content := <-mergedReceived:
		if content != "first steer\n\nsecond steer" {
			t.Fatalf("merged content = %q, want %q", content, "first steer\n\nsecond steer")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for merged steer frame on stdin")
	}
	if _, err := active.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}
