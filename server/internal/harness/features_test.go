package harness_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// 1x1 red PNG bytes (valid minimal PNG).
var sampleTinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
	0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
	0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
	0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
	0x44, 0xae, 0x42, 0x60, 0x82,
}

func samplePNGDataURL() string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(sampleTinyPNG)
}

func TestValidateAttachmentsAndBuildClaudeImageContent(t *testing.T) {
	// Valid PNG + file attachment.
	atts := []protocol.TurnAttachment{
		{ID: "img-1", Kind: "image", Name: "red.png", MimeType: "image/png", DataURL: samplePNGDataURL()},
		{ID: "file-1", Kind: "file", Name: "router.go", Path: "server/internal/api/router.go"},
	}
	if err := harness.ValidateAttachments(atts); err != nil {
		t.Fatalf("expected valid attachments, got %v", err)
	}

	content, err := harness.BuildClaudeUserContent("What color is this image?", atts)
	if err != nil {
		t.Fatalf("BuildClaudeUserContent failed: %v", err)
	}
	blocks, ok := content.([]map[string]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("expected 2 content blocks (image + text), got %#v", content)
	}
	if blocks[0]["type"] != "image" {
		t.Fatalf("expected block 0 image, got %#v", blocks[0])
	}
	src, _ := blocks[0]["source"].(map[string]any)
	if src["type"] != "base64" || src["media_type"] != "image/png" || src["data"] != base64.StdEncoding.EncodeToString(sampleTinyPNG) {
		t.Fatalf("unexpected image source: %#v", src)
	}
	if blocks[1]["type"] != "text" || !strings.Contains(blocks[1]["text"].(string), "@server/internal/api/router.go") {
		t.Fatalf("expected @path file reference in text block, got %#v", blocks[1])
	}

	// Reject unsupported mime type.
	if err := harness.ValidateAttachments([]protocol.TurnAttachment{
		{ID: "bad-mime", Kind: "image", Name: "pic.svg", MimeType: "image/svg+xml", DataURL: "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="},
	}); err == nil {
		t.Fatalf("expected unsupported mime type error")
	}

	// Reject > 10 attachments.
	tooMany := make([]protocol.TurnAttachment, 11)
	for i := range tooMany {
		tooMany[i] = protocol.TurnAttachment{ID: "a", Kind: "file", Name: "f.txt", Path: "f.txt"}
	}
	if err := harness.ValidateAttachments(tooMany); err == nil {
		t.Fatalf("expected > 10 attachments error")
	}

	// Reject > 10 MB image.
	oversize := make([]byte, harness.MaxImageAttachmentBytes+64)
	if err := harness.ValidateAttachments([]protocol.TurnAttachment{
		{ID: "big", Kind: "image", Name: "huge.png", MimeType: "image/png", DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(oversize)},
	}); err == nil {
		t.Fatalf("expected > 10 MB image error")
	}
}

func TestClaudeSteerMultiResultCancelAndControlRequests(t *testing.T) {
	var seenStdin []map[string]any
	var mu sync.Mutex
	turn1Mid := make(chan struct{})
	steersProcessed := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
			readFrame := func() (map[string]any, bool) {
				if !sc.Scan() {
					return nil, false
				}
				var m map[string]any
				_ = json.Unmarshal(sc.Bytes(), &m)
				mu.Lock()
				seenStdin = append(seenStdin, m)
				mu.Unlock()
				return m, true
			}

			// 1. initialize + initial user prompt
			initF, ok := readFrame()
			if !ok {
				return errors.New("missing init frame")
			}
			writeJSON(stdout, map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": initF["request_id"],
					"response":   map[string]any{},
				},
			})
			userF, ok := readFrame()
			if !ok {
				return errors.New("missing initial user frame")
			}
			u1UUID, _ := userF["uuid"].(string)

			writeJSON(stdout, map[string]any{"type": "system", "subtype": "init", "session_id": "sess-steer-1"})
			writeJSON(stdout, map[string]any{"type": "assistant", "uuid": "asst-uuid-1", "message": map[string]any{"content": []map[string]any{{"type": "text", "text": "Part 1"}}}})

			close(turn1Mid)

			// Read steer1, steer2, cancel_async_message(steer2), get_context_usage, side_question, generate_session_title.
			var steer1UUID, steer2UUID string
			for {
				f, ok := readFrame()
				if !ok {
					break
				}
				switch f["type"] {
				case "user":
					uid, _ := f["uuid"].(string)
					if steer1UUID == "" {
						steer1UUID = uid
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "queued"})
					} else {
						steer2UUID = uid
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "queued"})
					}
				case "control_request":
					rid, _ := f["request_id"].(string)
					inner, _ := f["request"].(map[string]any)
					switch inner["subtype"] {
					case "cancel_async_message":
						targetUUID, _ := inner["message_uuid"].(string)
						cancelled := targetUUID == steer2UUID
						if cancelled {
							writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": targetUUID, "state": "cancelled"})
						}
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": rid,
								"response":   map[string]any{"cancelled": cancelled, "message_uuid": targetUUID},
							},
						})
					case "get_context_usage":
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": rid,
								"response": map[string]any{
									"categories": []map[string]any{
										{"id": "system_prompt", "name": "System prompt", "tokens": 2000, "kind": "used"},
										{"id": "messages", "name": "Messages", "tokens": 8000, "kind": "used"},
										{"id": "free_space", "name": "Free space", "tokens": 190000, "kind": "free"},
									},
									"totalTokens": 10000,
									"maxTokens":   200000,
									"percentage":  5,
									"gridRows":    []any{},
								},
							},
						})
					case "side_question":
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": rid,
								"response":   map[string]any{"response": "Side answer here", "synthetic": false},
							},
						})
					case "generate_session_title":
						writeJSON(stdout, map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": rid,
								"response":   map[string]any{"title": "Steer lifecycle check"},
							},
						})
						// Now emit FIRST result (for initial prompt only — steer1 is STILL queued, so stdin MUST stay open!)
						writeJSON(stdout, map[string]any{
							"type":               "result",
							"subtype":            "success",
							"is_error":           false,
							"user_message_uuids": []string{u1UUID},
							"queued_turn_count":  1,
						})
						// Now dequeue and run steer1!
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": steer1UUID, "state": "started"})
						writeJSON(stdout, map[string]any{"type": "assistant", "uuid": "asst-uuid-2", "message": map[string]any{"content": []map[string]any{{"type": "text", "text": "Part 2 after steer"}}}})
						writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": steer1UUID, "state": "completed"})
						writeJSON(stdout, map[string]any{
							"type":               "result",
							"subtype":            "success",
							"is_error":           false,
							"user_message_uuids": []string{steer1UUID},
							"queued_turn_count":  0,
						})
						close(steersProcessed)
					}
				}
			}
			return nil
		},
	}

	var events []protocol.StreamEvent
	var evMu sync.Mutex
	runner := harness.NewClaudeRunner(nil)
	active, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-steer",
		TurnID:   "turn-steer",
		Prompt:   "Initial message",
		Attachments: []protocol.TurnAttachment{
			{ID: "img-init", Kind: "image", Name: "dot.png", MimeType: "image/png", DataURL: samplePNGDataURL()},
		},
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}

	<-turn1Mid
	steerable := active.(harness.SteerableTurn)

	// Send steer 1 (with image attachment!) and steer 2, then cancel steer 2.
	r1, err := steerable.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-keep-1",
		Text:    "Please continue with Part 2",
		Attachments: []protocol.TurnAttachment{
			{ID: "img-s1", Kind: "image", Name: "s1.png", MimeType: "image/png", DataURL: samplePNGDataURL()},
		},
	})
	if err != nil || r1.Status != "queued" || r1.SteerID != "steer-keep-1" {
		t.Fatalf("unexpected steer1 receipt: %+v err=%v", r1, err)
	}

	r2, err := steerable.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-drop-2",
		Text:    "Cancel me",
	})
	if err != nil || r2.SteerID != "steer-drop-2" {
		t.Fatalf("unexpected steer2 receipt: %+v err=%v", r2, err)
	}

	if err := steerable.CancelSteer(context.Background(), "steer-drop-2"); err != nil {
		t.Fatalf("CancelSteer failed: %v", err)
	}

	// Test in-band context usage, side question, and title generation while the turn is running!
	ctxUsage, err := active.(harness.ContextUsageProvider).GetContextUsage(context.Background())
	if err != nil || ctxUsage.Source != "harness" || ctxUsage.UsedTokens != 10000 || ctxUsage.MaxTokens != 200000 || len(ctxUsage.Categories) != 3 {
		t.Fatalf("unexpected GetContextUsage: %+v err=%v", ctxUsage, err)
	}
	btwAns, err := active.(harness.SideQuestionProvider).AskSideQuestion(context.Background(), "quick q?")
	if err != nil || btwAns != "Side answer here" {
		t.Fatalf("unexpected AskSideQuestion: %q err=%v", btwAns, err)
	}
	title, err := active.(harness.TitleGenerator).GenerateSessionTitle(context.Background(), "Initial message")
	if err != nil || title != "Steer lifecycle check" {
		t.Fatalf("unexpected GenerateSessionTitle: %q err=%v", title, err)
	}

	<-steersProcessed
	outcome, err := active.Wait()
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if !strings.Contains(outcome.FinalText, "Part 1") || !strings.Contains(outcome.FinalText, "Part 2 after steer") {
		t.Fatalf("expected turn to continue after first result until queued steer completed, FinalText=%q", outcome.FinalText)
	}
	if outcome.AssistantMessageID != "asst-uuid-2" || outcome.UserMessageID == "" {
		t.Fatalf("expected assistant & user message UUIDs recorded, got user=%q asst=%q", outcome.UserMessageID, outcome.AssistantMessageID)
	}

	// Verify turn_steered emitted ONLY for steer-keep-1 with steerId set.
	evMu.Lock()
	var steeredIDs []string
	for _, ev := range events {
		if ev.Type == "turn_steered" {
			steeredIDs = append(steeredIDs, ev.SteerID)
		}
	}
	evMu.Unlock()
	if len(steeredIDs) != 1 || steeredIDs[0] != "steer-keep-1" {
		t.Fatalf("expected exactly 1 turn_steered for steer-keep-1, got %v", steeredIDs)
	}
}

func TestClaudeTaskUpdatedPatchAndForegroundBashSkip(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}

			// 1. Regular foreground Bash tool_use — Claude emits system/task_started with is_backgrounded=false.
			// Must NOT create a background task!
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_use", "id": "call_fg_bash", "name": "Bash", "input": map[string]any{"command": "echo hi", "run_in_background": false}},
					},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":            "system",
				"subtype":         "task_started",
				"task_id":         "fg_bash_native",
				"tool_use_id":     "call_fg_bash",
				"task_type":       "local_bash",
				"is_backgrounded": false,
				"description":     "Echo hi",
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_notification",
				"task_id":     "fg_bash_native",
				"tool_use_id": "call_fg_bash",
				"status":      "completed",
				"summary":     "Echo hi",
			})

			// 2. Background Bash completes via system/task_updated patch.status="completed" and background_tasks_changed=[].
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_use", "id": "call_bg_1", "name": "Bash", "input": map[string]any{"command": "sleep 2; echo ok", "description": "bg test", "run_in_background": true}},
					},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":            "system",
				"subtype":         "task_started",
				"task_id":         "bt_bg_1",
				"tool_use_id":     "call_bg_1",
				"task_type":       "local_bash",
				"is_backgrounded": true,
				"description":     "bg test",
			})
			writeJSON(stdout, map[string]any{
				"type":    "system",
				"subtype": "task_updated",
				"task_id": "bt_bg_1",
				"patch":   map[string]any{"status": "completed", "end_time": 1796845594922},
			})
			writeJSON(stdout, map[string]any{
				"type":    "system",
				"subtype": "background_tasks_changed",
				"tasks":   []any{},
			})

			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}

	var events []protocol.StreamEvent
	var mu sync.Mutex
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-bg-patch",
		TurnID:   "turn-bg-patch",
		Prompt:   "Run bash",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	_, _ = active.Wait()

	var started, completed []string
	for _, ev := range events {
		switch ev.Type {
		case "task_started":
			started = append(started, ev.TaskID)
		case "task_completed":
			completed = append(completed, ev.TaskID)
		}
	}
	if len(started) != 1 || started[0] != "call_bg_1" {
		t.Fatalf("expected only call_bg_1 to start as background task (foreground bash skipped), got %v", started)
	}
	if len(completed) != 1 || completed[0] != "call_bg_1" {
		t.Fatalf("expected call_bg_1 completed via patch.status, got %v", completed)
	}
}

func TestClaudeKeepsStdinOpenDuringBackgroundTasksAndEmitsSteerWithoutReplayFlag(t *testing.T) {
	intermediateResultSeen := make(chan struct{})
	steerReceived := make(chan string, 1)

	mock := &mockExecTarget{
		handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			reader := bufio.NewReader(stdin)
			_, _ = reader.ReadString('\n') // initialize
			_, _ = reader.ReadString('\n') // initial user prompt

			writeJSON(stdout, map[string]any{"type": "system", "subtype": "init", "session_id": "sess-bg-steer"})
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []any{
						map[string]any{
							"type":  "tool_use",
							"id":    "call_sub_bg",
							"name":  "Agent",
							"input": map[string]any{"description": "Background explore", "run_in_background": true},
						},
					},
				},
			})
			// Intermediate result emitted while background subagent is still running.
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			close(intermediateResultSeen)

			// Wait for steer sent AFTER intermediate result — stdin MUST still be open!
			steerLine, err := reader.ReadString('\n')
			if err != nil {
				return err
			}
			var steerFrame map[string]any
			if err := json.Unmarshal([]byte(steerLine), &steerFrame); err != nil {
				return err
			}
			uid, _ := steerFrame["uuid"].(string)
			steerReceived <- uid

			// Echo user frame WITHOUT isReplay:true (as newer Claude builds do).
			writeJSON(stdout, map[string]any{
				"type":    "user",
				"uuid":    uid,
				"message": map[string]any{"role": "user", "content": "follow up steer"},
			})
			// Complete background subagent and emit final result.
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_notification",
				"tool_use_id": "call_sub_bg",
				"status":      "completed",
				"summary":     "done",
			})
			writeJSON(stdout, map[string]any{
				"type":               "result",
				"subtype":            "success",
				"is_error":           false,
				"user_message_uuids": []string{uid},
			})
			return nil
		},
	}

	var events []protocol.StreamEvent
	var mu sync.Mutex
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-bg-steer",
		TurnID:   "turn-bg-steer",
		Prompt:   "Explore in background",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}

	<-intermediateResultSeen
	// Give handleResult a brief moment to execute before sending steer.
	time.Sleep(50 * time.Millisecond)

	steerable, ok := active.(harness.SteerableTurn)
	if !ok {
		t.Fatalf("expected claude turn to implement SteerableTurn")
	}
	receipt, err := steerable.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "steer-after-bg-result",
		Text:    "follow up steer",
	})
	if err != nil {
		t.Fatalf("SteerWithOptions failed after intermediate result with running bg task: %v", err)
	}
	if receipt.SteerID != "steer-after-bg-result" {
		t.Fatalf("unexpected steer receipt: %+v", receipt)
	}

	select {
	case gotUID := <-steerReceived:
		if gotUID != "steer-after-bg-result" {
			t.Fatalf("expected steer uid steer-after-bg-result, got %q", gotUID)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for steer to reach claude stdin")
	}

	if _, err := active.Wait(); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}

	var steeredCount int
	for _, ev := range events {
		if ev.Type == "turn_steered" && ev.SteerID == "steer-after-bg-result" {
			steeredCount++
		}
	}
	if steeredCount != 1 {
		t.Fatalf("expected exactly 1 turn_steered event for steer-after-bg-result, got %d", steeredCount)
	}
}
