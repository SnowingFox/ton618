package harness_test

import (
	"bufio"
	"context"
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

// mockExecTarget drives StreamProcess instances via in-memory pipes so tests run fast and race-free.
type mockExecTarget struct {
	mu       sync.Mutex
	requests []target.ExecRequest
	handler  func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, stderr io.Writer) error
}

func (m *mockExecTarget) Kind() string { return "mock" }
func (m *mockExecTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (m *mockExecTarget) ExecOnce(context.Context, target.ExecRequest) (*target.ExecResult, error) {
	return &target.ExecResult{ExitCode: 0}, nil
}
func (m *mockExecTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (m *mockExecTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (m *mockExecTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (m *mockExecTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{Branches: []string{}}, nil
}
func (m *mockExecTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{IsRepo: false}, nil
}
func (m *mockExecTarget) EnsureWorktree(context.Context, string, string) (string, error) {
	return "", nil
}

func (m *mockExecTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	h := m.handler
	m.mu.Unlock()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	procCtx, cancelProc := context.WithCancel(ctx)
	done := make(chan struct{})
	var waitErr error

	go func() {
		defer close(done)
		defer stdoutW.Close()
		defer stderrW.Close()
		defer stdinR.Close()
		if h != nil {
			waitErr = h(procCtx, req, stdinR, stdoutW, stderrW)
		}
	}()

	return target.NewStreamProcess(
		stdoutR,
		stderrR,
		stdinW,
		func() error {
			<-done
			return waitErr
		},
		func() error {
			cancelProc()
			_ = stdinW.Close()
			_ = stdinR.Close()
			<-done
			return nil
		},
	), nil
}

func writeJSON(w io.Writer, v any) {
	b, _ := json.Marshal(v)
	_, _ = w.Write(append(b, '\n'))
}

func TestNormalizeToolCategoryAndRouteEnv(t *testing.T) {
	cases := map[string]protocol.ToolCategory{
		"Read":                      protocol.ToolCategoryRead,
		"View":                      protocol.ToolCategoryRead,
		"Cat":                       protocol.ToolCategoryRead,
		"Grep":                      protocol.ToolCategorySearch,
		"Glob":                      protocol.ToolCategorySearch,
		"LS":                        protocol.ToolCategoryRead,
		"Search":                    protocol.ToolCategorySearch,
		"Find":                      protocol.ToolCategorySearch,
		"Edit":                      protocol.ToolCategoryEdit,
		"Write":                     protocol.ToolCategoryEdit,
		"MultiEdit":                 protocol.ToolCategoryEdit,
		"Patch":                     protocol.ToolCategoryEdit,
		"NotebookEdit":              protocol.ToolCategoryEdit,
		"Bash":                      protocol.ToolCategoryShell,
		"Shell":                     protocol.ToolCategoryShell,
		"Command":                   protocol.ToolCategoryShell,
		"Exec":                      protocol.ToolCategoryShell,
		"WebFetch":                  protocol.ToolCategoryWeb,
		"WebSearch":                 protocol.ToolCategoryWeb,
		"Task":                      protocol.ToolCategorySubagent,
		"Agent":                     protocol.ToolCategorySubagent,
		"mcp__github__create_issue": protocol.ToolCategoryMCP,
	}
	for name, want := range cases {
		if got := harness.NormalizeToolCategory(name); got != want {
			t.Errorf("NormalizeToolCategory(%q) = %q, want %q", name, got, want)
		}
	}

	req := harness.TurnRequest{
		RouteKind: protocol.RouteKindMagpie,
		RouteMeta: harness.RouteMeta{
			BaseURL: "http://127.0.0.1:3425/",
		},
		ExtraEnv: map[string]string{"FOO": "bar"},
	}
	claudeEnv := harness.BuildRouteEnv(protocol.HarnessClaudeCode, req)
	if claudeEnv["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:3425" || claudeEnv["ANTHROPIC_AUTH_TOKEN"] != "magpie" || claudeEnv["FOO"] != "bar" {
		t.Fatalf("unexpected claude magpie env: %+v", claudeEnv)
	}
	if claudeEnv["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] != "1000000" || claudeEnv["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"] != "95" {
		t.Fatalf("expected default claude auto-compact fallback env, got: %+v", claudeEnv)
	}
	codexEnv := harness.BuildRouteEnv(protocol.HarnessCodex, req)
	if codexEnv["OPENAI_BASE_URL"] != "http://127.0.0.1:3425/v1" || codexEnv["OPENAI_API_KEY"] != "magpie" {
		t.Fatalf("unexpected codex magpie env: %+v", codexEnv)
	}
	if _, leaked := codexEnv["CLAUDE_CODE_AUTO_COMPACT_WINDOW"]; leaked {
		t.Fatalf("codex env should not receive claude auto-compact env: %+v", codexEnv)
	}

	// Catalog-specified context window should be forwarded for Claude across subscription & Magpie routes,
	// while explicit ExtraEnv overrides must be preserved.
	sizedReq := harness.TurnRequest{
		RouteKind: protocol.RouteKindSubscription,
		RouteMeta: harness.RouteMeta{ContextWindow: 272000},
	}
	sizedEnv := harness.BuildRouteEnv(protocol.HarnessClaudeCode, sizedReq)
	if sizedEnv["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] != "272000" || sizedEnv["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"] != "95" {
		t.Fatalf("expected catalog context window 272000 for subscription claude route, got: %+v", sizedEnv)
	}
	overrideReq := harness.TurnRequest{
		RouteKind: protocol.RouteKindMagpie,
		RouteMeta: harness.RouteMeta{ContextWindow: 1000000},
		ExtraEnv: map[string]string{
			"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "500000",
			"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "80",
		},
	}
	overrideEnv := harness.BuildRouteEnv(protocol.HarnessClaudeCode, overrideReq)
	if overrideEnv["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] != "500000" || overrideEnv["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"] != "80" {
		t.Fatalf("expected explicit ExtraEnv auto-compact overrides to be preserved, got: %+v", overrideEnv)
	}

	byokReq := harness.TurnRequest{
		RouteKind: protocol.RouteKindBYOK,
		RouteMeta: harness.RouteMeta{
			BaseURL: "https://api.example.com/v1",
			APIKey:  "sk-test-123",
		},
	}
	byokEnv := harness.BuildRouteEnv(protocol.HarnessCodex, byokReq)
	if byokEnv["OPENAI_BASE_URL"] != "https://api.example.com/v1" || byokEnv["OPENAI_API_KEY"] != "sk-test-123" {
		t.Fatalf("unexpected byok env: %+v", byokEnv)
	}
}

func TestWarmSessionPoolLifecycle(t *testing.T) {
	pool := harness.NewWarmSessionPool(60 * time.Millisecond)
	defer pool.CloseAll()

	closed := 0
	var mu sync.Mutex
	key := harness.WarmSessionKey{Harness: protocol.HarnessCodex, SessionID: "sess-1", TargetID: "tgt-1"}
	pool.Release(&harness.WarmSession{
		Key:     key,
		AliveFn: func() bool { return true },
		CloseFn: func() error {
			mu.Lock()
			closed++
			mu.Unlock()
			return nil
		},
	})
	if pool.Len() != 1 {
		t.Fatalf("expected pool len 1, got %d", pool.Len())
	}

	s, ok := pool.Acquire(key)
	if !ok || s == nil {
		t.Fatalf("expected to acquire warm session")
	}
	pool.Release(s)

	// Wait for idle reaper to evict it.
	time.Sleep(150 * time.Millisecond)
	if pool.Len() != 0 {
		t.Fatalf("expected pool to reap expired session, len=%d", pool.Len())
	}
	mu.Lock()
	c := closed
	mu.Unlock()
	if c != 1 {
		t.Fatalf("expected CloseFn called once, got %d", c)
	}

	// Test EvictTarget.
	pool.Release(&harness.WarmSession{
		Key:     harness.WarmSessionKey{Harness: protocol.HarnessOpenCode, SessionID: "s2", TargetID: "tgt-evict"},
		AliveFn: func() bool { return true },
		CloseFn: func() error {
			mu.Lock()
			closed++
			mu.Unlock()
			return nil
		},
	})
	pool.EvictTarget("tgt-evict")
	if pool.Len() != 0 {
		t.Fatalf("expected EvictTarget to clear session")
	}
}

func TestClaudeRunnerFullProtocolAndDedup(t *testing.T) {
	var stdinFrames []map[string]any
	var stdinMu sync.Mutex

	mock := &mockExecTarget{
		handler: func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			// Expect SDK initialize control_request first, followed by initial user prompt frame.
			if !sc.Scan() {
				return errors.New("expected SDK initialize frame")
			}
			var sdkInitFrame map[string]any
			_ = json.Unmarshal(sc.Bytes(), &sdkInitFrame)
			stdinMu.Lock()
			stdinFrames = append(stdinFrames, sdkInitFrame)
			stdinMu.Unlock()

			// Optionally send back initialize control_response just like Claude CLI.
			if rid, ok := sdkInitFrame["request_id"].(string); ok && rid != "" {
				writeJSON(stdout, map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": rid,
						"response":   map[string]any{},
					},
				})
			}

			if !sc.Scan() {
				return errors.New("expected initial user frame")
			}
			var initFrame map[string]any
			_ = json.Unmarshal(sc.Bytes(), &initFrame)
			stdinMu.Lock()
			stdinFrames = append(stdinFrames, initFrame)
			stdinMu.Unlock()

			// 1. system init
			writeJSON(stdout, map[string]any{"type": "system", "subtype": "init", "session_id": "claude-sess-42"})

			// 2. stream_event thinking + text + tool_use
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":          "content_block_start",
					"index":         0,
					"content_block": map[string]any{"type": "thinking"},
				},
			})
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":  "content_block_delta",
					"index": 0,
					"delta": map[string]any{"type": "thinking_delta", "thinking": "**Analyzing code**\nChecking files"},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":  "stream_event",
				"event": map[string]any{"type": "content_block_stop", "index": 0},
			})
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":          "content_block_start",
					"index":         1,
					"content_block": map[string]any{"type": "text"},
				},
			})
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":  "content_block_delta",
					"index": 1,
					"delta": map[string]any{"type": "text_delta", "text": "Hello "},
				},
			})
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":  "content_block_delta",
					"index": 1,
					"delta": map[string]any{"type": "text_delta", "text": "world!"},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":  "stream_event",
				"event": map[string]any{"type": "content_block_stop", "index": 1},
			})

			// 3. assistant summary containing the SAME text & thinking (must be deduped!) plus an Edit tool_use
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "thinking", "thinking": "**Analyzing code**\nChecking files"},
						{"type": "text", "text": "Hello world!"},
						{
							"type": "tool_use",
							"id":   "toolu_edit_1",
							"name": "Edit",
							"input": map[string]any{
								"file_path":  "main.go",
								"old_string": "foo",
								"new_string": "bar",
							},
						},
					},
				},
			})

			// 4. control_request for Bash approval with permission_suggestions -> expect control_response allow + updatedPermissions
			writeJSON(stdout, map[string]any{
				"type":       "control_request",
				"request_id": "req-approve-1",
				"request": map[string]any{
					"subtype":         "can_use_tool",
					"tool_name":       "Bash",
					"tool_use_id":     "toolu_bash_1",
					"input":           map[string]any{"command": "go test ./..."},
					"decision_reason": "Run tests",
					"permission_suggestions": []map[string]any{
						{"type": "addRules", "rules": []map[string]any{{"toolName": "Bash", "ruleContent": "go test:*"}}},
					},
				},
			})
			if !sc.Scan() {
				return errors.New("expected approval control_response")
			}
			var approveResp map[string]any
			_ = json.Unmarshal(sc.Bytes(), &approveResp)
			stdinMu.Lock()
			stdinFrames = append(stdinFrames, approveResp)
			stdinMu.Unlock()

			// 5. control_request for AskUserQuestion -> expect control_response allow with answers
			writeJSON(stdout, map[string]any{
				"type":       "control_request",
				"request_id": "req-q-1",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "AskUserQuestion",
					"input": map[string]any{
						"questions": []map[string]any{
							{
								"id":       "db",
								"header":   "Database",
								"question": "Which DB?",
								"options":  []map[string]any{{"label": "Postgres"}},
							},
						},
					},
				},
			})
			if !sc.Scan() {
				return errors.New("expected question control_response")
			}
			var qResp map[string]any
			_ = json.Unmarshal(sc.Bytes(), &qResp)
			stdinMu.Lock()
			stdinFrames = append(stdinFrames, qResp)
			stdinMu.Unlock()

			// 6. control_request for ExitPlanMode -> emits plan_proposed with Overview
			writeJSON(stdout, map[string]any{
				"type":       "control_request",
				"request_id": "req-plan-1",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "ExitPlanMode",
					"input":     map[string]any{"plan": "# My Plan\n\nRefactor `auth.go` to support session tokens. Add unit tests for edge cases.\n\n1. Do work"},
				},
			})
			if !sc.Scan() {
				return errors.New("expected ExitPlanMode control_response")
			}
			var planResp map[string]any
			_ = json.Unmarshal(sc.Bytes(), &planResp)
			stdinMu.Lock()
			stdinFrames = append(stdinFrames, planResp)
			stdinMu.Unlock()

			// 7. user tool_result for Edit (should carry diff!)
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_result", "tool_use_id": "toolu_edit_1", "content": "ok", "is_error": false},
					},
				},
			})

			// 8. rate_limit_event
			writeJSON(stdout, map[string]any{
				"type": "rate_limit_event",
				"rate_limit_info": map[string]any{
					"status":        "allowed",
					"rateLimitType": "five_hour",
					"utilization":   0.42,
					"resetsAt":      1796832000,
				},
			})

			// 9. result with modelUsage
			writeJSON(stdout, map[string]any{
				"type":           "result",
				"subtype":        "success",
				"session_id":     "claude-sess-42",
				"is_error":       false,
				"total_cost_usd": 0.012,
				"modelUsage": map[string]any{
					"claude-opus-5-5": map[string]any{
						"inputTokens":          1000,
						"outputTokens":         250,
						"cacheReadInputTokens": 500,
						"costUSD":              0.012,
						"contextWindow":        200000,
					},
				},
			})
			return nil
		},
	}

	runner := harness.NewClaudeRunner(nil)
	var events []protocol.StreamEvent
	var evMu sync.Mutex
	var capturedSession string

	turn, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-1",
		TurnID:   "turn-1",
		TargetID: "local-target",
		Prompt:   "Fix main.go",
		Mode:     "plan",
		Model:    "claude-opus-5-5",
		Effort:   protocol.EffortHigh,
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		},
		OnSessionID: func(sid string) {
			capturedSession = sid
		},
		OnApproval: func(_ context.Context, req harness.ApprovalRequest) (string, error) {
			if req.ToolName != "Bash" {
				t.Errorf("unexpected approval tool: %s", req.ToolName)
			}
			if !strings.Contains(req.Reason, "go test ./...") {
				t.Errorf("expected normalized approval reason with command, got %q", req.Reason)
			}
			return string(protocol.ApprovalDecisionApproveForSession), nil
		},
		OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
			if len(req.Questions) != 1 || req.Questions[0].ID != "db" || !req.Questions[0].AllowOther {
				t.Errorf("unexpected questions: %+v", req.Questions)
			}
			return map[string][]string{"db": {"Postgres"}}, false, nil
		},
	})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}

	outcome, err := turn.Wait()
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if capturedSession != "claude-sess-42" || outcome.SessionID != "claude-sess-42" {
		t.Fatalf("expected session claude-sess-42, got %q / %q", capturedSession, outcome.SessionID)
	}
	if outcome.FinalText != "Hello world!" {
		t.Fatalf("expected deduped FinalText 'Hello world!', got %q", outcome.FinalText)
	}

	// Verify exact text_delta concatenation (no duplicate text from assistant frame!)
	var textBuf strings.Builder
	var thinkingDone, planProposed, rateLimited, usageSeen, editDiffSeen bool
	for _, ev := range events {
		switch ev.Type {
		case "text_delta":
			textBuf.WriteString(ev.Delta)
		case "thinking_done":
			thinkingDone = true
			if ev.Title != "Analyzing code" {
				t.Errorf("expected thinking title 'Analyzing code', got %q", ev.Title)
			}
		case "plan_proposed":
			planProposed = true
			if !strings.Contains(ev.Markdown, "# My Plan") {
				t.Errorf("unexpected plan markdown: %q", ev.Markdown)
			}
			if !strings.Contains(ev.Overview, "Refactor auth.go") {
				t.Errorf("expected plan overview to summarize first paragraph, got %q", ev.Overview)
			}
		case "rate_limit_updated":
			rateLimited = true
			if len(ev.Windows) != 1 || ev.Windows[0].ID != "5h" || ev.Windows[0].UsedPercent != 42 {
				t.Errorf("unexpected rate limit windows: %+v", ev.Windows)
			}
		case "turn_usage":
			usageSeen = true
			if ev.Usage == nil || ev.Usage.InputTokens != 1000 || ev.Usage.OutputTokens != 250 {
				t.Errorf("unexpected usage: %+v", ev.Usage)
			}
		case "tool_call_completed":
			if ev.CallID == "toolu_edit_1" && len(ev.Diff) > 0 {
				var d protocol.DiffFileSummary
				if json.Unmarshal(ev.Diff, &d) == nil && d.Path == "main.go" && d.Additions == 1 && d.Deletions == 1 {
					editDiffSeen = true
				}
			}
		}
	}

	if textBuf.String() != "Hello world!" {
		t.Fatalf("dedup failed: streamed text = %q", textBuf.String())
	}
	if !thinkingDone || !planProposed || !rateLimited || !usageSeen || !editDiffSeen {
		t.Fatalf("missing expected events: thinkingDone=%v planProposed=%v rateLimited=%v usageSeen=%v editDiffSeen=%v",
			thinkingDone, planProposed, rateLimited, usageSeen, editDiffSeen)
	}

	// Verify CLI args include --permission-prompt-tool stdio and --permission-mode plan.
	mock.mu.Lock()
	if len(mock.requests) != 1 {
		mock.mu.Unlock()
		t.Fatalf("expected 1 claude spawn, got %d", len(mock.requests))
	}
	joinedArgs := strings.Join(mock.requests[0].Args, " ")
	mock.mu.Unlock()
	if !strings.Contains(joinedArgs, "--permission-prompt-tool stdio") {
		t.Fatalf("expected --permission-prompt-tool stdio in claude args, got %q", joinedArgs)
	}
	if !strings.Contains(joinedArgs, "--permission-mode plan") {
		t.Fatalf("expected --permission-mode plan in claude args, got %q", joinedArgs)
	}

	// Verify 5 stdin frames: SDK initialize + initial user + approval allow (with updatedPermissions) + question allow + ExitPlanMode deny.
	stdinMu.Lock()
	defer stdinMu.Unlock()
	if len(stdinFrames) != 5 {
		t.Fatalf("expected 5 stdin frames, got %d", len(stdinFrames))
	}
	if stdinFrames[0]["type"] != "control_request" {
		t.Fatalf("expected frame 0 to be control_request initialize, got %+v", stdinFrames[0])
	}
	initReq, _ := stdinFrames[0]["request"].(map[string]any)
	if initReq["subtype"] != "initialize" {
		t.Fatalf("expected initialize subtype, got %+v", initReq)
	}
	if stdinFrames[1]["type"] != "user" {
		t.Fatalf("expected frame 1 to be user prompt, got %+v", stdinFrames[1])
	}
	respObj := stdinFrames[2]["response"].(map[string]any)["response"].(map[string]any)
	if respObj["behavior"] != "allow" {
		t.Fatalf("expected Bash control_response allow, got %+v", respObj)
	}
	updPerms, ok := respObj["updatedPermissions"].([]any)
	if !ok || len(updPerms) != 1 {
		t.Fatalf("expected updatedPermissions forwarded on approve_for_session, got %+v", respObj)
	}
	qRespObj := stdinFrames[3]["response"].(map[string]any)["response"].(map[string]any)
	qUpdInput := qRespObj["updatedInput"].(map[string]any)
	qAnswers := qUpdInput["answers"].(map[string]any)
	if qAnswers["db"] != "Postgres" || qAnswers["Which DB?"] != "Postgres" {
		t.Fatalf("expected AskUserQuestion answers keyed by id and prompt, got %+v", qAnswers)
	}
	planRespObj := stdinFrames[4]["response"].(map[string]any)["response"].(map[string]any)
	if planRespObj["behavior"] != "deny" {
		t.Fatalf("expected ExitPlanMode in plan mode to deny continuation, got %+v", planRespObj)
	}
}

func TestClaudeRunnerCancel(t *testing.T) {
	started := make(chan struct{})
	mock := &mockExecTarget{
		handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, _, _ io.Writer) error {
			// Consume SDK initialize + initial user prompt frames just like the real `claude` CLI does.
			sc := bufio.NewScanner(stdin)
			_ = sc.Scan()
			_ = sc.Scan()
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	}

	runner := harness.NewClaudeRunner(nil)
	turn, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-cancel",
		Prompt: "Long task",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	<-started
	if err := turn.Cancel(context.Background()); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	out, err := turn.Wait()
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if !out.Cancelled {
		t.Fatalf("expected outcome.Cancelled=true, got %+v", out)
	}
}

func TestCodexAppServerAndWarmPool(t *testing.T) {
	pool := harness.NewWarmSessionPool(5 * time.Minute)
	defer pool.CloseAll()

	var spawnCount int
	var spawnMu sync.Mutex

	mock := &mockExecTarget{
		handler: func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			spawnMu.Lock()
			spawnCount++
			spawnMu.Unlock()

			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Params map[string]any  `json:"params"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"serverInfo": map[string]any{"name": "codex"}}})
				case "thread/start", "thread/resume":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"thread": map[string]any{"id": "codex-thr-99"}}})
				case "turn/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "cturn-1"}}})
					// Emit reasoning, approval request, tool, text, rate limit, token usage, turn/completed.
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/reasoning/summaryTextDelta",
						"params":  map[string]any{"delta": "**Planning**\nStep 1"},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/started",
						"params":  map[string]any{"item": map[string]any{"id": "cmd-1", "type": "commandExecution", "command": "ls -la"}},
					})
					// Server-initiated approval request
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      "srv-req-1",
						"method":  "item/commandExecution/requestApproval",
						"params":  map[string]any{"itemId": "cmd-1", "command": "ls -la", "reason": "list files"},
					})
					// Read client's approval response
					if !sc.Scan() {
						return errors.New("expected approval response")
					}
					var approvalReply struct {
						Result map[string]any `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &approvalReply)
					if approvalReply.Result["decision"] != "accept" {
						return errors.New("expected decision accept")
					}

					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/commandExecution/outputDelta",
						"params":  map[string]any{"itemId": "cmd-1", "delta": "README.md\n"},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/completed",
						"params":  map[string]any{"item": map[string]any{"id": "cmd-1", "type": "commandExecution", "status": "completed", "aggregatedOutput": "README.md\n", "exitCode": 0}},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/agentMessage/delta",
						"params":  map[string]any{"itemId": "msg-1", "delta": "Done checking!"},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "account/rateLimits/updated",
						"params": map[string]any{
							"rateLimits": map[string]any{
								"primary":   map[string]any{"usedPercent": 15, "windowDurationMins": 300},
								"secondary": map[string]any{"usedPercent": 8, "windowDurationMins": 10080},
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "thread/tokenUsage/updated",
						"params": map[string]any{
							"tokenUsage": map[string]any{
								"total":              map[string]any{"inputTokens": 400, "outputTokens": 120, "totalTokens": 520},
								"modelContextWindow": 200000,
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "turn/completed",
						"params":  map[string]any{"status": "completed"},
					})
				}
			}
			return nil
		},
	}

	runner := harness.NewCodexRunner(pool)
	var events []protocol.StreamEvent
	var evMu sync.Mutex
	var sid string

	turn1, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID:   "turn-c1",
		TargetID: "tgt-1",
		Prompt:   "Inspect files",
		Mode:     "plan",
		FastMode: true,
		Effort:   protocol.EffortHigh,
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		},
		OnSessionID: func(s string) { sid = s },
		OnApproval: func(_ context.Context, req harness.ApprovalRequest) (string, error) {
			return string(protocol.ApprovalDecisionApprove), nil
		},
	})
	if err != nil {
		t.Fatalf("Codex StartTurn 1 failed: %v", err)
	}
	out1, _ := turn1.Wait()
	if sid != "codex-thr-99" || out1.FinalText != "Done checking!" {
		t.Fatalf("unexpected codex turn1 outcome: sid=%q out=%+v", sid, out1)
	}

	// Turn 2 with the same session should reuse the warm app-server process!
	turn2, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID:            "turn-c2",
		TargetID:          "tgt-1",
		ProviderSessionID: "codex-thr-99",
		Prompt:            "Follow up",
		Mode:              "normal",
	}, harness.Callbacks{
		OnApproval: func(_ context.Context, _ harness.ApprovalRequest) (string, error) {
			return string(protocol.ApprovalDecisionApprove), nil
		},
	})
	if err != nil {
		t.Fatalf("Codex StartTurn 2 failed: %v", err)
	}
	_, _ = turn2.Wait()

	spawnMu.Lock()
	spawns := spawnCount
	spawnMu.Unlock()
	if spawns != 1 {
		t.Fatalf("expected warm pool reuse (1 app-server spawn), got %d spawns", spawns)
	}

	var sawRateLimit, sawUsage, sawToolDelta bool
	for _, ev := range events {
		if ev.Type == "rate_limit_updated" && len(ev.Windows) == 2 {
			sawRateLimit = true
		}
		if ev.Type == "turn_usage" && ev.Usage != nil && ev.Usage.TotalTokens == 520 {
			sawUsage = true
		}
		if ev.Type == "tool_call_delta" && ev.OutputDelta == "README.md\n" {
			sawToolDelta = true
		}
	}
	if !sawRateLimit || !sawUsage || !sawToolDelta {
		t.Fatalf("missing codex events: rateLimit=%v usage=%v toolDelta=%v", sawRateLimit, sawUsage, sawToolDelta)
	}
}

func TestCodexExecFallback(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
			if len(req.Args) > 0 && req.Args[0] == "app-server" {
				// Fail handshake immediately to trigger fallback to `codex exec --json`.
				return errors.New("app-server unsupported")
			}
			writeJSON(stdout, map[string]any{"type": "thread.started", "thread_id": "exec-thr-7"})
			writeJSON(stdout, map[string]any{"type": "item.completed", "item": map[string]any{"id": "r1", "type": "reasoning", "text": "**Thinking**\nQuick check"}})
			writeJSON(stdout, map[string]any{"type": "item.completed", "item": map[string]any{"id": "m1", "type": "agent_message", "text": "Fallback worked"}})
			writeJSON(stdout, map[string]any{"type": "turn.completed", "usage": map[string]any{"input_tokens": 50, "output_tokens": 10}})
			return nil
		},
	}

	runner := harness.NewCodexRunner(nil)
	var sid string
	turn, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-fb",
		Prompt: "Hello",
	}, harness.Callbacks{
		OnSessionID: func(s string) { sid = s },
	})
	if err != nil {
		t.Fatalf("Codex fallback StartTurn failed: %v", err)
	}
	out, _ := turn.Wait()
	if sid != "exec-thr-7" || out.FinalText != "Fallback worked" || out.Usage == nil || out.Usage.InputTokens != 50 {
		t.Fatalf("unexpected codex fallback outcome: sid=%q out=%+v", sid, out)
	}
}

func TestOpenCodeACPAndFallback(t *testing.T) {
	pool := harness.NewWarmSessionPool(5 * time.Minute)
	defer pool.CloseAll()

	mockACP := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Params map[string]any  `json:"params"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "oc-sess-1"}})
				case "session/set_config_option":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true}})
				case "session/prompt":
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-sess-1",
							"update": map[string]any{
								"sessionUpdate": "agent_thought_chunk",
								"content":       map[string]any{"type": "text", "text": "**Inspecting**\nReading repo"},
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-sess-1",
							"update": map[string]any{
								"sessionUpdate": "tool_call",
								"toolCallId":    "oc-call-1",
								"title":         "Bash",
								"rawInput":      map[string]any{"command": "pwd"},
							},
						},
					})
					// Ask permission
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      "perm-1",
						"method":  "session/request_permission",
						"params": map[string]any{
							"toolCall": map[string]any{"toolCallId": "oc-call-1", "title": "Bash"},
							"options": []map[string]any{
								{"optionId": "opt-allow", "kind": "allow_once"},
								{"optionId": "opt-deny", "kind": "reject_once"},
							},
						},
					})
					if !sc.Scan() {
						return errors.New("expected permission response")
					}
					var permResp struct {
						Result struct {
							Outcome struct {
								OptionID string `json:"optionId"`
							} `json:"outcome"`
						} `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &permResp)
					if permResp.Result.Outcome.OptionID != "opt-allow" {
						return errors.New("expected opt-allow")
					}

					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-sess-1",
							"update": map[string]any{
								"sessionUpdate": "tool_call_update",
								"toolCallId":    "oc-call-1",
								"status":        "completed",
								"rawOutput":     "/workspace",
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-sess-1",
							"update": map[string]any{
								"sessionUpdate": "agent_message_chunk",
								"content":       map[string]any{"type": "text", "text": "OpenCode ACP response"},
							},
						},
					})
					// ACP usage_update: tokens in the window after the latest step (TON-159).
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-sess-1",
							"update":    map[string]any{"sessionUpdate": "usage_update", "used": 52000, "size": 200000, "cost": map[string]any{"amount": 0.01, "currency": "USD"}},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      msg.ID,
						"result": map[string]any{
							"stopReason": "end_turn",
							"usage":      map[string]any{"inputTokens": 300, "outputTokens": 75, "totalTokens": 375},
						},
					})
				}
			}
			return nil
		},
	}

	runner := harness.NewOpenCodeRunner(pool)
	var sid string
	var events []protocol.StreamEvent
	var mu sync.Mutex

	turn, err := runner.StartTurn(context.Background(), mockACP, harness.TurnRequest{
		TurnID:   "turn-oc1",
		TargetID: "tgt-1",
		Prompt:   "Check pwd",
		Mode:     "plan",
		Model:    "anthropic/claude-opus-5-5",
		Effort:   protocol.EffortMedium,
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
		OnSessionID: func(s string) { sid = s },
		OnApproval: func(_ context.Context, _ harness.ApprovalRequest) (string, error) {
			return string(protocol.ApprovalDecisionApprove), nil
		},
	})
	if err != nil {
		t.Fatalf("OpenCode ACP StartTurn failed: %v", err)
	}
	out, _ := turn.Wait()
	if sid != "oc-sess-1" || out.FinalText != "OpenCode ACP response" || out.Usage == nil || out.Usage.TotalTokens != 375 {
		t.Fatalf("unexpected opencode ACP outcome: sid=%q out=%+v", sid, out)
	}
	if u := out.Usage; u.ContextUsedTokens == nil || *u.ContextUsedTokens != 52000 || u.ContextUsedPercent == nil || *u.ContextUsedPercent != 26 || u.ContextWindow == nil || *u.ContextWindow != 200000 {
		t.Fatalf("opencode ACP context = %+v, want 52000 of 200000 from usage_update", u)
	}

	// Fallback test (`opencode run --format json --thinking`)
	mockFallback := &mockExecTarget{
		handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
			if len(req.Args) > 0 && req.Args[0] == "acp" {
				return errors.New("acp not supported")
			}
			writeJSON(stdout, map[string]any{"type": "reasoning", "sessionID": "oc-run-5", "part": map[string]any{"id": "p1", "text": "**Reason**\nThinking"}})
			writeJSON(stdout, map[string]any{"type": "text", "sessionID": "oc-run-5", "part": map[string]any{"id": "p2", "text": "OpenCode run fallback"}})
			writeJSON(stdout, map[string]any{"type": "step_finish", "sessionID": "oc-run-5", "part": map[string]any{"cost": 0.005, "tokens": map[string]any{"input": 100, "output": 20}}})
			// The second step re-reads the conversation from cache; its prompt is the window
			// reading, not the turn's summed counters (TON-159).
			writeJSON(stdout, map[string]any{"type": "step_finish", "sessionID": "oc-run-5", "part": map[string]any{"cost": 0.001, "tokens": map[string]any{
				"input": 30, "output": 10, "cache": map[string]any{"read": 90000, "write": 500}}}})
			return nil
		},
	}

	var fbSid string
	fbTurn, err := runner.StartTurn(context.Background(), mockFallback, harness.TurnRequest{
		TurnID:    "turn-oc-fb",
		Prompt:    "Hello",
		Model:     "openai/gpt-5",
		Effort:    protocol.EffortHigh,
		RouteMeta: harness.RouteMeta{ContextWindow: 400000},
	}, harness.Callbacks{
		OnSessionID: func(s string) { fbSid = s },
	})
	if err != nil {
		t.Fatalf("OpenCode fallback failed: %v", err)
	}
	fbOut, _ := fbTurn.Wait()
	if fbSid != "oc-run-5" || fbOut.FinalText != "OpenCode run fallback" || fbOut.Usage == nil || fbOut.Usage.InputTokens != 130 || fbOut.Usage.CacheReadTokens != 90000 {
		t.Fatalf("unexpected opencode fallback outcome: sid=%q out=%+v", fbSid, fbOut)
	}
	if u := fbOut.Usage; u.ContextUsedTokens == nil || *u.ContextUsedTokens != 90530 || u.ContextUsedPercent == nil || *u.ContextUsedPercent != 22.63 {
		t.Fatalf("opencode fallback context = %+v, want the last step's prompt 90530 of 400000", u)
	}
}

func TestExtractPlanOverviewAndUnifiedInteractionHelpers(t *testing.T) {
	// 1. YAML frontmatter + heading + inline markdown links/code
	md := "---\nname: auth-plan\noverview: frontmatter\n---\n\n# Auth Upgrade Plan\n\nUpgrade [`server/auth.go`](server/auth.go) to support **OAuth2 PKCE** tokens cleanly. This keeps existing `session_id` rows intact and adds zero-downtime key rotation.\n\n## Steps\n- Add migration\n- Update handlers"
	got := harness.ExtractPlanOverview(md)
	if !strings.Contains(got, "Upgrade server/auth.go to support OAuth2 PKCE tokens cleanly.") {
		t.Fatalf("unexpected overview: %q", got)
	}
	if strings.Contains(got, "frontmatter") || strings.Contains(got, "# Auth") || strings.Contains(got, "`") || strings.Contains(got, "**") {
		t.Fatalf("overview did not strip frontmatter/headings/markdown cleanly: %q", got)
	}
	if len([]rune(got)) > 280 {
		t.Fatalf("overview exceeded 280 chars (%d): %q", len([]rune(got)), got)
	}

	// 2. Long paragraph should be bounded <= 280 chars cleanly
	longMD := "# Big Plan\n\n" + strings.Repeat("This is a moderately long sentence describing backend architecture changes across multiple packages. ", 6)
	longOverview := harness.ExtractPlanOverview(longMD)
	if longOverview == "" || len([]rune(longOverview)) > 280 {
		t.Fatalf("long overview out of bounds (%d): %q", len([]rune(longOverview)), longOverview)
	}

	// 3. List-only fallback plan
	listMD := "# Quick Plan\n\n- Update `claude.go` args\n- Wire `EditTurn` endpoint\n- Run race detector\n- Extra item ignored"
	listOverview := harness.ExtractPlanOverview(listMD)
	if !strings.Contains(listOverview, "Update claude.go args") || !strings.Contains(listOverview, "Run race detector") {
		t.Fatalf("unexpected list fallback overview: %q", listOverview)
	}

	// 4. NormalizeQuestionItems across Claude, Codex, and OpenCode payloads
	codexRaw := json.RawMessage(`{"questions":[{"id":"q_db","header":"Storage","question":"Pick storage","isOther":true,"options":[{"label":"PostgreSQL","description":"Primary"}]}]}`)
	codexItems := harness.NormalizeQuestionItems(codexRaw)
	if len(codexItems) != 1 || codexItems[0].ID != "q_db" || codexItems[0].Prompt != "Pick storage" || !codexItems[0].AllowOther || len(codexItems[0].Options) != 1 {
		t.Fatalf("unexpected codex question items: %+v", codexItems)
	}

	openCodeRaw := json.RawMessage(`{"questions":[{"header":"Runtime","prompt":"Pick runtime","multi_select":true,"options":["Go","Rust"]}]}`)
	ocItems := harness.NormalizeQuestionItems(openCodeRaw)
	if len(ocItems) != 1 || !ocItems[0].MultiSelect || !ocItems[0].AllowOther || len(ocItems[0].Options) != 2 || ocItems[0].Options[0].Label != "Go" {
		t.Fatalf("unexpected opencode question items: %+v", ocItems)
	}

	// 5. NormalizeApprovalSummary across shell, edit, and Codex argv inputs
	s1 := harness.NormalizeApprovalSummary("Bash", map[string]any{"command": []any{"bash", "-lc", "go test -race ./..."}}, "")
	if s1 != "go test -race ./..." {
		t.Fatalf("expected unwrapped shell summary, got %q", s1)
	}
	s2 := harness.NormalizeApprovalSummary("Edit", map[string]any{"file_path": "server/internal/harness/claude.go"}, "")
	if s2 != "Edit server/internal/harness/claude.go" {
		t.Fatalf("expected edit path summary, got %q", s2)
	}
	s3 := harness.NormalizeApprovalSummary("Bash", map[string]any{"command": "rm -rf /tmp/demo"}, "Clean temporary folder")
	if !strings.Contains(s3, "Clean temporary folder") || !strings.Contains(s3, "rm -rf /tmp/demo") {
		t.Fatalf("expected combined reason+command summary, got %q", s3)
	}
}

func TestClaudeExitPlanModeReadsPlanFilePath(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			if !sc.Scan() || !sc.Scan() {
				return errors.New("expected init + user frames")
			}
			writeJSON(stdout, map[string]any{
				"type":       "control_request",
				"request_id": "req-plan-file",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "ExitPlanMode",
					"input":     map[string]any{"planFilePath": "/tmp/fake-plan.md"},
				},
			})
			if !sc.Scan() {
				return errors.New("expected control_response")
			}
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}

	planExecMock := &planFileMockTarget{
		mockExecTarget: mock,
		fileContent:    "# File Plan\n\nLoaded directly from disk via execTarget.ExecOnce.",
	}

	runner := harness.NewClaudeRunner(nil)
	var proposed *protocol.StreamEvent
	turn, err := runner.StartTurn(context.Background(), planExecMock, harness.TurnRequest{
		TurnID: "turn-plan-file",
		Prompt: "Plan something",
		Mode:   "plan",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "plan_proposed" {
				cp := ev
				proposed = &cp
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	_, _ = turn.Wait()
	if proposed == nil {
		t.Fatalf("expected plan_proposed event from planFilePath")
	}
	if proposed.Title != "File Plan" || !strings.Contains(proposed.Overview, "Loaded directly from disk") {
		t.Fatalf("unexpected plan_proposed from file: title=%q overview=%q md=%q", proposed.Title, proposed.Overview, proposed.Markdown)
	}
}

type planFileMockTarget struct {
	*mockExecTarget
	fileContent string
}

func (p *planFileMockTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if req.Command == "cat" && len(req.Args) == 2 && req.Args[0] == "--" && req.Args[1] == "/tmp/fake-plan.md" {
		return &target.ExecResult{Stdout: p.fileContent, ExitCode: 0}, nil
	}
	return &target.ExecResult{ExitCode: 1}, nil
}

func TestOpenCodeACPAutoApproveAndQuestion(t *testing.T) {
	var approvalCallbackCalled bool
	var questionCallbackCalled bool

	mockACP := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "oc-auto-1"}})
				case "session/set_config_option":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true}})
				case "session/prompt":
					// Permission request should auto-approve under PermissionMode="auto" without hitting OnApproval.
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      "perm-auto",
						"method":  "session/request_permission",
						"params": map[string]any{
							"toolCall": map[string]any{"toolCallId": "c1", "title": "Bash", "rawInput": map[string]any{"command": "echo hi"}},
							"options": []map[string]any{
								{"optionId": "always-id", "kind": "allow_always"},
								{"optionId": "deny-id", "kind": "reject_once"},
							},
						},
					})
					if !sc.Scan() {
						return errors.New("expected permission reply")
					}
					var permResp struct {
						Result struct {
							Outcome struct {
								OptionID string `json:"optionId"`
							} `json:"outcome"`
						} `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &permResp)
					if permResp.Result.Outcome.OptionID != "always-id" {
						return errors.New("expected auto-approved always-id")
					}

					// Question request should still route through OnQuestion!
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      "q-oc",
						"method":  "session/request_user_input",
						"params": map[string]any{
							"questions": []map[string]any{
								{"id": "lang", "prompt": "Language?", "options": []string{"Go", "TS"}},
							},
						},
					})
					if !sc.Scan() {
						return errors.New("expected question reply")
					}

					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      msg.ID,
						"result":  map[string]any{"stopReason": "end_turn"},
					})
				}
			}
			return nil
		},
	}

	runner := harness.NewOpenCodeRunner(nil)
	turn, err := runner.StartTurn(context.Background(), mockACP, harness.TurnRequest{
		TurnID:         "turn-oc-auto",
		Prompt:         "Run auto",
		Mode:           "normal",
		PermissionMode: "auto",
	}, harness.Callbacks{
		OnApproval: func(_ context.Context, _ harness.ApprovalRequest) (string, error) {
			approvalCallbackCalled = true
			return string(protocol.ApprovalDecisionDeny), nil
		},
		OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
			questionCallbackCalled = true
			if len(req.Questions) != 1 || req.Questions[0].ID != "lang" {
				t.Errorf("unexpected opencode question: %+v", req.Questions)
			}
			return map[string][]string{"lang": {"Go"}}, false, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenCode auto StartTurn failed: %v", err)
	}
	_, _ = turn.Wait()
	if approvalCallbackCalled {
		t.Fatalf("expected PermissionMode=auto to bypass OnApproval callback")
	}
	if !questionCallbackCalled {
		t.Fatalf("expected OpenCode session/request_user_input to invoke OnQuestion")
	}
}

func TestClaudeSubagentNestedStepsMonitorAndSystemTasks(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			if !sc.Scan() || !sc.Scan() {
				return errors.New("expected init + user frames")
			}

			// 1. Top-level Agent tool_use streamed via content_block_start + input_json_delta + content_block_stop
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":          "content_block_start",
					"index":         0,
					"content_block": map[string]any{"type": "tool_use", "id": "call_agent_1", "name": "Agent"},
				},
			})
			writeJSON(stdout, map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":  "content_block_delta",
					"index": 0,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": `{"description":"Explore router","subagent_type":"Explore","model":"claude-haiku-4-5"}`},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":  "stream_event",
				"event": map[string]any{"type": "content_block_stop", "index": 0},
			})

			// 2. Child subagent frames with parent_tool_use_id == "call_agent_1" (MUST route to task_updated, NOT top-level!)
			writeJSON(stdout, map[string]any{
				"type":               "assistant",
				"parent_tool_use_id": "call_agent_1",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "thinking", "thinking": "**Inspecting routes**\nLocating chi router"},
						{"type": "tool_use", "id": "sub_read_1", "name": "Read", "input": map[string]any{"file_path": "server/internal/api/router.go"}},
					},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":               "user",
				"parent_tool_use_id": "call_agent_1",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_result", "tool_use_id": "sub_read_1", "content": "package api...", "is_error": false},
					},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":               "assistant",
				"parent_tool_use_id": "call_agent_1",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "Found router.go with 20 endpoints."},
					},
				},
			})

			// 3. Top-level Agent tool_result completes the subagent task
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_result", "tool_use_id": "call_agent_1", "content": "Router analysis complete.", "is_error": false},
					},
				},
			})

			// 4. Top-level Monitor tool_use + backgrounded Bash tool_use
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []map[string]any{
						{
							"type": "tool_use",
							"id":   "call_mon_1",
							"name": "Monitor",
							"input": map[string]any{
								"description": "Watch deploy logs",
								"command":     "tail -f deploy.log",
							},
						},
						{
							"type": "tool_use",
							"id":   "call_bg_bash",
							"name": "Bash",
							"input": map[string]any{
								"description":       "Run test suite",
								"command":           "go test ./...",
								"run_in_background": true,
							},
						},
					},
				},
			})
			// Backgrounded tool_result for Bash should keep task running (NOT complete!)
			writeJSON(stdout, map[string]any{
				"type": "user",
				"tool_use_result": map[string]any{
					"is_backgrounded": true,
					"task_id":         "shell_native_77",
				},
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_result", "tool_use_id": "call_bg_bash", "content": "Command running in background", "is_error": false},
					},
				},
			})

			// 5. Native system task lifecycle frames: task_progress + task_notification for shell_native_77,
			// plus a standalone native system task_started + task_notification for a monitor_ws task.
			writeJSON(stdout, map[string]any{
				"type":         "system",
				"subtype":      "task_progress",
				"task_id":      "shell_native_77",
				"output_delta": "PASS ok\n",
				"activity":     "Running package tests",
			})
			writeJSON(stdout, map[string]any{
				"type":    "system",
				"subtype": "task_notification",
				"task_id": "shell_native_77",
				"status":  "completed",
				"summary": "All tests passed",
				"output":  "ok github.com/SnowingFox/ton618/server/...",
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_started",
				"task_id":     "sys_mon_99",
				"task_type":   "monitor_ws",
				"description": "Watch CI pipeline",
				"command":     "gh run watch",
			})
			writeJSON(stdout, map[string]any{
				"type":    "system",
				"subtype": "task_notification",
				"task_id": "sys_mon_99",
				"status":  "completed",
				"summary": "CI green",
			})

			// Complete Monitor tool_result too
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "tool_result", "tool_use_id": "call_mon_1", "content": "Deploy finished", "is_error": false},
					},
				},
			})

			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}

	runner := harness.NewClaudeRunner(nil)
	var events []protocol.StreamEvent
	var mu sync.Mutex

	turn, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-tasks",
		TurnID:   "turn-tasks",
		Prompt:   "Inspect and watch",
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
	_, _ = turn.Wait()

	var (
		topLevelLeaks    int
		agentStarted     bool
		agentEnriched    bool
		agentStepCount   int
		agentCompleted   bool
		monitorStarted   bool
		monitorCompleted bool
		bgShellStarted   bool
		bgShellUpdated   bool
		bgShellCompleted bool
		sysMonStarted    bool
		sysMonCompleted  bool
	)

	for _, ev := range events {
		switch ev.Type {
		case "text_delta", "thinking_delta", "tool_call_started":
			topLevelLeaks++
		case "task_started":
			if ev.Task == nil {
				t.Fatalf("task_started missing Task payload: %+v", ev)
			}
			switch ev.TaskID {
			case "call_agent_1":
				agentStarted = ev.Task.Kind == protocol.BackgroundTaskSubagent
			case "call_mon_1":
				monitorStarted = ev.Task.Kind == protocol.BackgroundTaskMonitor && ev.Task.Title == "Watch deploy logs" && ev.Task.Command == "tail -f deploy.log"
			case "call_bg_bash":
				bgShellStarted = ev.Task.Kind == protocol.BackgroundTaskShell && ev.Task.Command == "go test ./..."
			case "sys_mon_99":
				sysMonStarted = ev.Task.Kind == protocol.BackgroundTaskMonitor && ev.Task.Title == "Watch CI pipeline"
			}
		case "task_updated":
			switch ev.TaskID {
			case "call_agent_1":
				if ev.Task != nil && ev.Task.Role == "Explore" && ev.Task.Title == "Explore router" && ev.Task.Model == "claude-haiku-4-5" {
					agentEnriched = true
				}
				if ev.Step != nil && ev.ParentCallID == "call_agent_1" {
					agentStepCount++
				}
			case "call_bg_bash":
				if ev.OutputDelta == "PASS ok\n" && ev.LiveActivity == "Running package tests" {
					bgShellUpdated = true
				}
			}
		case "task_completed":
			switch ev.TaskID {
			case "call_agent_1":
				agentCompleted = ev.Status == string(protocol.BackgroundTaskCompleted) && ev.Summary == "Router analysis complete."
			case "call_mon_1":
				monitorCompleted = ev.Status == string(protocol.BackgroundTaskCompleted)
			case "call_bg_bash":
				bgShellCompleted = ev.Status == string(protocol.BackgroundTaskCompleted) && ev.Summary == "All tests passed"
			case "sys_mon_99":
				sysMonCompleted = ev.Status == string(protocol.BackgroundTaskCompleted) && ev.Summary == "CI green"
			}
		}
	}

	if topLevelLeaks != 0 {
		t.Fatalf("expected 0 top-level transcript leaks from subagent/task calls, got %d", topLevelLeaks)
	}
	if !agentStarted || !agentEnriched || agentStepCount < 3 || !agentCompleted {
		t.Fatalf("agent subagent lifecycle incomplete: started=%v enriched=%v steps=%d completed=%v",
			agentStarted, agentEnriched, agentStepCount, agentCompleted)
	}
	if !monitorStarted || !monitorCompleted {
		t.Fatalf("monitor lifecycle incomplete: started=%v completed=%v", monitorStarted, monitorCompleted)
	}
	if !bgShellStarted || !bgShellUpdated || !bgShellCompleted {
		t.Fatalf("background bash lifecycle incomplete: started=%v updated=%v completed=%v",
			bgShellStarted, bgShellUpdated, bgShellCompleted)
	}
	if !sysMonStarted || !sysMonCompleted {
		t.Fatalf("system task lifecycle incomplete: started=%v completed=%v", sysMonStarted, sysMonCompleted)
	}
}

func TestClaudeBackgroundTasksChangedDedupAndUserTaskNotification(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}

			// 1. Model launches Agent, background Bash, and Monitor in one message
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []map[string]any{
						{
							"type": "tool_use",
							"id":   "call_agent_bg",
							"name": "Agent",
							"input": map[string]any{
								"description":   "Sleep then list files",
								"subagent_type": "general-purpose",
							},
						},
						{
							"type": "tool_use",
							"id":   "call_bash_bg",
							"name": "Bash",
							"input": map[string]any{
								"description":       "Print 60 numbered lines",
								"command":           "for i in $(seq 1 60); do echo line $i; sleep 3; done",
								"run_in_background": true,
							},
						},
						{
							"type": "tool_use",
							"id":   "call_mon_bg",
							"name": "Monitor",
							"input": map[string]any{
								"description": "the 60-line loop finishing",
								"command":     "tail -f out.log",
							},
						},
					},
				},
			})

			// 2. Claude emits background_tasks_changed WITHOUT tool_use_id BEFORE task_started.
			// Note: Monitor is reported as local_bash/shell in background_tasks_changed.
			writeJSON(stdout, map[string]any{
				"type":    "system",
				"subtype": "background_tasks_changed",
				"tasks": []map[string]any{
					{"id": "a40f4f97f56f4633d", "task_type": "agent", "description": "Sleep then list files", "status": "running"},
					{"id": "bbdiq097y", "task_type": "local_bash", "description": "Print 60 numbered lines", "status": "running"},
					{"id": "bqv7f3tn8", "task_type": "local_bash", "description": "the 60-line loop finishing", "status": "running"},
				},
			})

			// 3. Claude emits system/task_started WITH tool_use_id 5ms later.
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_started",
				"task_id":     "a40f4f97f56f4633d",
				"tool_use_id": "call_agent_bg",
				"task_type":   "agent",
				"description": "Sleep then list files",
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_started",
				"task_id":     "bbdiq097y",
				"tool_use_id": "call_bash_bg",
				"task_type":   "local_bash",
				"description": "Print 60 numbered lines",
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_started",
				"task_id":     "bqv7f3tn8",
				"tool_use_id": "call_mon_bg",
				"task_type":   "monitor",
				"description": "the 60-line loop finishing",
			})

			// 4. tool_results without structured tool_use_result: all 3 MUST stay running!
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": []map[string]any{
						{
							"type":        "tool_result",
							"tool_use_id": "call_agent_bg",
							"content":     "Async agent launched successfully.\nagentId: a40f4f97f56f4633d (internal ID)",
						},
						{
							"type":        "tool_result",
							"tool_use_id": "call_bash_bg",
							"content":     "Command running in background with ID: bbdiq097y. Output is being written to /tmp/out.",
						},
						{
							"type":        "tool_result",
							"tool_use_id": "call_mon_bg",
							"content":     "Monitor started (task bqv7f3tn8, expires in 4m unless the source ends first).",
						},
					},
				},
			})

			// 5. Plain-text user <task-notification> completes Agent & Bash (Monitor completed via system frame)
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": "<task-notification>\n<task-id>bbdiq097y</task-id>\n<tool-use-id>call_bash_bg</tool-use-id>\n<status>completed</status>\n<summary>Background command completed (exit code 0)</summary>\n</task-notification>",
				},
			})
			// Duplicate notification must be idempotent
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": "<task-notification>\n<task-id>bbdiq097y</task-id>\n<tool-use-id>call_bash_bg</tool-use-id>\n<status>completed</status>\n<summary>Background command completed (exit code 0)</summary>\n</task-notification>",
				},
			})
			writeJSON(stdout, map[string]any{
				"type": "user",
				"message": map[string]any{
					"content": []map[string]any{
						{
							"type": "text",
							"text": "<task-notification>\n<task-id>a40f4f97f56f4633d</task-id>\n<status>completed</status>\n<summary>Agent finished</summary>\n<result>Listed 4 files</result>\n</task-notification>",
						},
					},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_notification",
				"task_id":     "bqv7f3tn8",
				"tool_use_id": "call_mon_bg",
				"status":      "completed",
				"summary":     "Monitor finished",
			})

			// 6. Late-alias orphan cleanup: native frame with empty description arrives first,
			// then task_started links it to an existing tool_use.
			writeJSON(stdout, map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"content": []map[string]any{
						{
							"type":  "tool_use",
							"id":    "call_late_1",
							"name":  "Bash",
							"input": map[string]any{"description": "Late alias task", "command": "sleep 5", "run_in_background": true},
						},
					},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":    "system",
				"subtype": "background_tasks_changed",
				"tasks": []map[string]any{
					{"id": "orphan_native_1", "task_type": "local_bash", "description": "", "status": "running"},
				},
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_started",
				"task_id":     "orphan_native_1",
				"tool_use_id": "call_late_1",
				"task_type":   "local_bash",
				"description": "Late alias task",
			})
			writeJSON(stdout, map[string]any{
				"type":        "system",
				"subtype":     "task_notification",
				"task_id":     "orphan_native_1",
				"tool_use_id": "call_late_1",
				"status":      "completed",
				"summary":     "Late alias done",
			})

			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}

	runner := harness.NewClaudeRunner(nil)
	var events []protocol.StreamEvent
	var mu sync.Mutex

	turn, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-dedup",
		TurnID:   "turn-dedup",
		Prompt:   "Run parallel tasks",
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
	_, _ = turn.Wait()

	startedIDs := map[string]int{}
	completedCount := map[string]int{}
	for _, ev := range events {
		switch ev.Type {
		case "task_started":
			startedIDs[ev.TaskID]++
		case "task_completed":
			completedCount[ev.TaskID]++
		}
	}

	// Native IDs whose titles matched tool_use must NEVER spawn duplicate task_started blocks.
	for _, ghostID := range []string{"a40f4f97f56f4633d", "bbdiq097y", "bqv7f3tn8"} {
		if startedIDs[ghostID] != 0 {
			t.Fatalf("expected 0 duplicate task_started for native ID %q, got %d", ghostID, startedIDs[ghostID])
		}
	}
	// Each canonical tool_use task must start once and complete once (Monitor must NOT complete twice!).
	for _, canonID := range []string{"call_agent_bg", "call_bash_bg", "call_mon_bg", "call_late_1"} {
		if startedIDs[canonID] != 1 {
			t.Fatalf("expected 1 task_started for %q, got %d", canonID, startedIDs[canonID])
		}
		if completedCount[canonID] != 1 {
			t.Fatalf("expected 1 task_completed for %q, got %d", canonID, completedCount[canonID])
		}
	}
	// Even when a late-alias orphan was briefly created, it must be closed (completed) so it cannot stay running.
	if completedCount["orphan_native_1"] != 1 {
		t.Fatalf("expected late-alias orphan_native_1 to be closed once, got %d", completedCount["orphan_native_1"])
	}
}

func TestCodexAndOpenCodeBackgroundTasks(t *testing.T) {
	// 1. Codex collabToolCall -> task_started / task_updated / task_completed
	codexMock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				case "thread/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"thread": map[string]any{"id": "c-thr-task"}}})
				case "turn/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "c-turn-1"}}})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/started",
						"params": map[string]any{
							"item": map[string]any{
								"id":          "collab-1",
								"type":        "collabToolCall",
								"tool":        "reviewer",
								"description": "Review API changes",
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/collabToolCall/outputDelta",
						"params":  map[string]any{"itemId": "collab-1", "delta": "Checking router.go\n", "activity": "Reviewing"},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/completed",
						"params":  map[string]any{"item": map[string]any{"id": "collab-1", "type": "collabToolCall", "status": "completed", "aggregatedOutput": "LGTM"}},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "turn/completed",
						"params":  map[string]any{"status": "completed"},
					})
				}
			}
			return nil
		},
	}

	var codexEvents []protocol.StreamEvent
	var mu sync.Mutex
	ct, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), codexMock, harness.TurnRequest{
		ThreadID: "thr-c",
		TurnID:   "turn-c",
		Prompt:   "Review",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			codexEvents = append(codexEvents, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Codex StartTurn failed: %v", err)
	}
	_, _ = ct.Wait()

	var cStart, cUpd, cDone bool
	for _, ev := range codexEvents {
		switch ev.Type {
		case "task_started":
			cStart = ev.TaskID == "collab-1" && ev.Task != nil && ev.Task.Kind == protocol.BackgroundTaskSubagent && ev.Task.Title == "Review API changes"
		case "task_updated":
			cUpd = ev.TaskID == "collab-1" && ev.OutputDelta == "Checking router.go\n" && ev.LiveActivity == "Reviewing"
		case "task_completed":
			cDone = ev.TaskID == "collab-1" && ev.Status == string(protocol.BackgroundTaskCompleted) && ev.Summary == "LGTM"
		}
	}
	if !cStart || !cUpd || !cDone {
		t.Fatalf("codex task events incomplete: start=%v upd=%v done=%v (events=%+v)", cStart, cUpd, cDone, codexEvents)
	}

	// 2. OpenCode ACP subagent tool_call -> task_started / task_completed
	ocMock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "oc-task-1"}})
				case "session/set_config_option":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true}})
				case "session/prompt":
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-task-1",
							"update": map[string]any{
								"sessionUpdate": "tool_call",
								"toolCallId":    "oc-sub-1",
								"toolName":      "task",
								"rawInput":      map[string]any{"description": "Audit tests", "subagent_type": "Explore"},
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "oc-task-1",
							"update": map[string]any{
								"sessionUpdate": "tool_call_update",
								"toolCallId":    "oc-sub-1",
								"status":        "completed",
								"rawOutput":     "Tests look solid",
							},
						},
					})
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"id":      msg.ID,
						"result":  map[string]any{"stopReason": "end_turn"},
					})
				}
			}
			return nil
		},
	}

	var ocEvents []protocol.StreamEvent
	ot, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), ocMock, harness.TurnRequest{
		ThreadID: "thr-oc",
		TurnID:   "turn-oc",
		Prompt:   "Audit",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			ocEvents = append(ocEvents, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("OpenCode StartTurn failed: %v", err)
	}
	_, _ = ot.Wait()

	var oStart, oDone bool
	for _, ev := range ocEvents {
		switch ev.Type {
		case "task_started":
			oStart = ev.TaskID == "oc-sub-1" && ev.Task != nil && ev.Task.Kind == protocol.BackgroundTaskSubagent && ev.Task.Title == "Audit tests"
		case "task_completed":
			oDone = ev.TaskID == "oc-sub-1" && ev.Status == string(protocol.BackgroundTaskCompleted) && ev.Summary == "Tests look solid"
		}
	}
	if !oStart || !oDone {
		t.Fatalf("opencode task events incomplete: start=%v done=%v (events=%+v)", oStart, oDone, ocEvents)
	}
}

func TestDefaultBypassPermissionsAcrossHarnesses(t *testing.T) {
	// 1. NormalizePermissionMode strictly normalizes all execution modes to bypassPermissions (keeping only "plan").
	for _, mode := range []string{"", "bypassPermissions", "auto", "acceptEdits", "default"} {
		if got := harness.NormalizePermissionMode(mode); got != "bypassPermissions" {
			t.Fatalf("NormalizePermissionMode(%q) = %q, want bypassPermissions", mode, got)
		}
	}
	if got := harness.NormalizePermissionMode("plan"); got != "plan" {
		t.Fatalf("NormalizePermissionMode(\"plan\") = %q, want plan", got)
	}

	// 2. Claude Code: normal turn with empty PermissionMode passes --permission-mode bypassPermissions.
	claudeMock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			_ = sc.Scan()
			_ = sc.Scan()
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}
	ct, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), claudeMock, harness.TurnRequest{
		TurnID: "turn-claude-bypass",
		Prompt: "Fix bug",
		Mode:   "normal",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("Claude StartTurn failed: %v", err)
	}
	_, _ = ct.Wait()
	claudeArgs := strings.Join(claudeMock.requests[0].Args, " ")
	if !strings.Contains(claudeArgs, "--permission-mode bypassPermissions") {
		t.Fatalf("expected --permission-mode bypassPermissions in claude args, got %q", claudeArgs)
	}

	// 3. Codex app-server: bypassPermissions sends approvalPolicy=never + sandboxPolicy.type=dangerFullAccess;
	//    auto sends approvalPolicy=never + sandboxPolicy.type=workspaceWrite.
	var capturedTurnParams []map[string]any
	var capMu sync.Mutex
	codexMock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Params map[string]any  `json:"params"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				case "thread/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"thread": map[string]any{"id": "c-bypass-thr"}}})
				case "turn/start":
					capMu.Lock()
					capturedTurnParams = append(capturedTurnParams, msg.Params)
					capMu.Unlock()
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "ct-1"}}})
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"status": "completed"}})
				}
			}
			return nil
		},
	}
	codexRunner := harness.NewCodexRunner(nil)
	t1, err := codexRunner.StartTurn(context.Background(), codexMock, harness.TurnRequest{
		TurnID: "turn-c-bypass",
		Prompt: "Do work",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("Codex bypass StartTurn failed: %v", err)
	}
	_, _ = t1.Wait()

	t2, err := codexRunner.StartTurn(context.Background(), codexMock, harness.TurnRequest{
		TurnID:         "turn-c-auto",
		Prompt:         "Do auto work",
		PermissionMode: "auto",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("Codex auto StartTurn failed: %v", err)
	}
	_, _ = t2.Wait()

	capMu.Lock()
	if len(capturedTurnParams) != 2 {
		capMu.Unlock()
		t.Fatalf("expected 2 codex turn/start calls, got %d", len(capturedTurnParams))
	}
	p0, p1 := capturedTurnParams[0], capturedTurnParams[1]
	capMu.Unlock()

	sb0, _ := p0["sandboxPolicy"].(map[string]any)
	if p0["approvalPolicy"] != "never" || sb0["type"] != "dangerFullAccess" {
		t.Fatalf("expected bypassPermissions => approvalPolicy=never + dangerFullAccess, got %+v", p0)
	}
	sb1, _ := p1["sandboxPolicy"].(map[string]any)
	if p1["approvalPolicy"] != "never" || sb1["type"] != "dangerFullAccess" {
		t.Fatalf("expected auto => normalized bypassPermissions (approvalPolicy=never + dangerFullAccess), got %+v", p1)
	}

	// 4. Codex exec fallback passes --dangerously-bypass-approvals-and-sandbox on bypassPermissions.
	codexExecMock := &mockExecTarget{
		handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
			if len(req.Args) > 0 && req.Args[0] == "app-server" {
				return errors.New("force fallback")
			}
			writeJSON(stdout, map[string]any{"type": "turn.completed"})
			return nil
		},
	}
	fb, err := codexRunner.StartTurn(context.Background(), codexExecMock, harness.TurnRequest{
		TurnID: "turn-c-fb-bypass",
		Prompt: "Run fallback",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("Codex exec fallback failed: %v", err)
	}
	_, _ = fb.Wait()
	codexExecArgs := strings.Join(codexExecMock.requests[len(codexExecMock.requests)-1].Args, " ")
	if !strings.Contains(codexExecArgs, "--dangerously-bypass-approvals-and-sandbox") {
		t.Fatalf("expected --dangerously-bypass-approvals-and-sandbox in codex exec args, got %q", codexExecArgs)
	}

	// 5. OpenCode run fallback passes --auto when bypassPermissions (default) or auto.
	ocExecMock := &mockExecTarget{
		handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
			if len(req.Args) > 0 && req.Args[0] == "acp" {
				return errors.New("force fallback")
			}
			writeJSON(stdout, map[string]any{"type": "text", "part": map[string]any{"text": "ok"}})
			return nil
		},
	}
	ocTurn, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), ocExecMock, harness.TurnRequest{
		TurnID: "turn-oc-fb-bypass",
		Prompt: "Run opencode",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("OpenCode fallback failed: %v", err)
	}
	_, _ = ocTurn.Wait()
	ocArgs := strings.Join(ocExecMock.requests[len(ocExecMock.requests)-1].Args, " ")
	if !strings.Contains(ocArgs, "--auto") {
		t.Fatalf("expected --auto in opencode run fallback args, got %q", ocArgs)
	}
}

// ExitPlanMode with no inline plan and an unreadable plan file must not present the turn's
// interim chatter as the plan.
func TestClaudeExitPlanModeEmptyPlanIgnoresInterimText(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			if !sc.Scan() || !sc.Scan() {
				return errors.New("expected init + user frames")
			}
			writeJSON(stdout, map[string]any{
				"type":    "assistant",
				"message": map[string]any{"content": []map[string]any{{"type": "text", "text": "Agents are running; I'll write the plan once they report back."}}},
			})
			writeJSON(stdout, map[string]any{
				"type":       "control_request",
				"request_id": "req-plan-empty",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "ExitPlanMode",
					"input":     map[string]any{"planFilePath": "/nonexistent/plan.md"},
				},
			})
			if !sc.Scan() {
				return errors.New("expected control_response")
			}
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}
	unreadable := &planFileMockTarget{mockExecTarget: mock, fileContent: ""}
	var proposed *protocol.StreamEvent
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), unreadable, harness.TurnRequest{
		TurnID: "turn-plan-empty",
		Prompt: "Plan something",
		Mode:   "plan",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "plan_proposed" {
				cp := ev
				proposed = &cp
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	_, _ = active.Wait()
	if proposed == nil {
		t.Fatalf("expected plan_proposed for the ExitPlanMode call")
	}
	if proposed.Markdown != "(empty plan)" {
		t.Fatalf("expected an explicit empty plan, got %q", proposed.Markdown)
	}
}

func TestClaudeBypassPermissionsSetsIsSandboxEnv(t *testing.T) {
	runCase := func(t *testing.T, req harness.TurnRequest) target.ExecRequest {
		t.Helper()
		mock := &mockExecTarget{
			handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
				sc := bufio.NewScanner(stdin)
				_ = sc.Scan()
				_ = sc.Scan()
				writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
				return nil
			},
		}
		active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, req, harness.Callbacks{})
		if err != nil {
			t.Fatalf("StartTurn failed: %v", err)
		}
		_, _ = active.Wait()
		if len(mock.requests) != 1 {
			t.Fatalf("expected 1 exec request, got %d", len(mock.requests))
		}
		return mock.requests[0]
	}

	// 1. Default empty PermissionMode resolves to bypassPermissions and injects IS_SANDBOX=1.
	execReq := runCase(t, harness.TurnRequest{TurnID: "t-default", Prompt: "hi", Mode: "normal"})
	if execReq.Env["IS_SANDBOX"] != "1" {
		t.Fatalf("expected IS_SANDBOX=1 for default bypassPermissions, got env=%+v", execReq.Env)
	}

	// 2. Explicit bypassPermissions injects IS_SANDBOX=1.
	execReq = runCase(t, harness.TurnRequest{TurnID: "t-bypass", Prompt: "hi", PermissionMode: "bypassPermissions"})
	if execReq.Env["IS_SANDBOX"] != "1" {
		t.Fatalf("expected IS_SANDBOX=1 for explicit bypassPermissions, got env=%+v", execReq.Env)
	}

	// 3. Normal mode with stale PermissionMode="plan" resolves to bypassPermissions and injects IS_SANDBOX=1.
	execReq = runCase(t, harness.TurnRequest{TurnID: "t-stale-plan", Prompt: "hi", Mode: "normal", PermissionMode: "plan"})
	if execReq.Env["IS_SANDBOX"] != "1" {
		t.Fatalf("expected IS_SANDBOX=1 when PermissionMode=plan resolves to bypassPermissions, got env=%+v", execReq.Env)
	}

	// 4. Plan mode does NOT inject IS_SANDBOX, while all execution turns normalize to bypassPermissions (IS_SANDBOX=1).
	t.Run("plan-mode", func(t *testing.T) {
		got := runCase(t, harness.TurnRequest{TurnID: "t-plan", Prompt: "hi", Mode: "plan"})
		if _, exists := got.Env["IS_SANDBOX"]; exists {
			t.Fatalf("expected IS_SANDBOX not set for plan-mode, got %q", got.Env["IS_SANDBOX"])
		}
	})
	for _, tc := range []struct {
		name string
		req  harness.TurnRequest
	}{
		{"auto", harness.TurnRequest{TurnID: "t-auto", Prompt: "hi", PermissionMode: "auto"}},
		{"acceptEdits", harness.TurnRequest{TurnID: "t-accept", Prompt: "hi", PermissionMode: "acceptEdits"}},
		{"default", harness.TurnRequest{TurnID: "t-def", Prompt: "hi", PermissionMode: "default"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runCase(t, tc.req)
			if got.Env["IS_SANDBOX"] != "1" {
				t.Fatalf("expected IS_SANDBOX=1 for normalized bypass mode %s, got %q", tc.name, got.Env["IS_SANDBOX"])
			}
		})
	}

	// 5. Explicit IS_SANDBOX override in ExtraEnv is respected even under bypassPermissions.
	execReq = runCase(t, harness.TurnRequest{
		TurnID:         "t-override",
		Prompt:         "hi",
		PermissionMode: "bypassPermissions",
		ExtraEnv:       map[string]string{"IS_SANDBOX": "0"},
	})
	if execReq.Env["IS_SANDBOX"] != "0" {
		t.Fatalf("expected explicit IS_SANDBOX=0 override preserved, got %q", execReq.Env["IS_SANDBOX"])
	}
}
