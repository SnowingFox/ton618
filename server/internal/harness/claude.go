package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// ClaudeRunner executes turns via `claude -p --output-format stream-json --input-format stream-json`.
type ClaudeRunner struct {
	pool *WarmSessionPool
}

// NewClaudeRunner constructs a ClaudeRunner.
func NewClaudeRunner(pool *WarmSessionPool) *ClaudeRunner {
	return &ClaudeRunner{pool: pool}
}

func (r *ClaudeRunner) ID() protocol.HarnessID {
	return protocol.HarnessClaudeCode
}

func (r *ClaudeRunner) StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}

	args := buildClaudeArgs(req)
	env := BuildRouteEnv(protocol.HarnessClaudeCode, req)
	if env == nil {
		env = make(map[string]string)
	}
	if _, ok := env["CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"]; !ok {
		env["CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"] = "1"
	}
	if resolveClaudePermissionMode(req) == "bypassPermissions" {
		if _, ok := env["IS_SANDBOX"]; !ok {
			env["IS_SANDBOX"] = "1"
		}
		// Proactively ensure local Claude Code settings have skipDangerousModePermissionPrompt=true
		// (leaves explicit user disableBypassPermissionsMode untouched so we can guide the user).
		ensureLocalClaudeBypassIfTargetLocal(execTarget, req.Cwd, env)
	}

	userContent, err := BuildClaudeUserContent(req.Prompt, req.Attachments)
	if err != nil {
		return nil, fmt.Errorf("build claude user content: %w", err)
	}

	turnCtx, cancelCtx := context.WithCancel(ctx)
	proc, err := execTarget.ExecStream(turnCtx, target.ExecRequest{
		Command: "claude",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		cancelCtx()
		return nil, fmt.Errorf("start claude stream: %w", err)
	}

	initialMsgUUID := uuid.NewString()
	turn := &claudeActiveTurn{
		req:               req,
		cb:                cb,
		execTarget:        execTarget,
		proc:              proc,
		turnCtx:           turnCtx,
		cancelCtx:         cancelCtx,
		stderr:            newCappedBuffer(DefaultStderrCapBytes),
		doneCh:            make(chan struct{}),
		activeBlocks:      make(map[int]*claudeBlockState),
		startedToolCalls:  make(map[string]bool),
		emittedToolCalls:  make(map[string]bool),
		toolMeta:          make(map[string]*claudeToolMeta),
		activeTasks:       make(map[string]*protocol.BackgroundTask),
		bgTasks:           make(map[string]bool),
		taskAliasToCanon:  make(map[string]string),
		canonToNativeTask: make(map[string]string),
		subBlocks:         make(map[string]map[int]*claudeBlockState),
		subStreamedText:   make(map[string]bool),
		subStreamedThink:  make(map[string]bool),
		subStartedTools:   make(map[string]bool),
		subToolMeta:       make(map[string]*claudeToolMeta),
		subToolOwner:      make(map[string]string),
		sentMessageCalls:  make(map[string]bool),
		seenForeignTasks:  make(map[string]string),
		taskUsageEmitAt:   make(map[string]time.Time),
		pendingSteers:     make(map[string]*claudePendingSteer),
		steerAlias:        make(map[string]string),
		pendingCtrl:       make(map[string]chan claudeCtrlReply),
		sessionID:         req.ProviderSessionID,
		userMsgUUID:       initialMsgUUID,
	}

	// Send SDK initialize handshake followed immediately by the initial user prompt frame.
	// Writing both NDJSON lines together keeps Claude's line-buffered stdin in order while
	// remaining compatible with unbuffered pipe mocks.
	initFrame := map[string]any{
		"type":       "control_request",
		"request_id": "init-" + uuid.NewString(),
		"request": map[string]any{
			"subtype":                        "initialize",
			"forwardNestedSubagentToolCalls": true,
		},
	}
	initialFrame := map[string]any{
		"type": "user",
		"uuid": initialMsgUUID,
		"message": map[string]any{
			"role":    "user",
			"content": userContent,
		},
	}
	if err := turn.writeJSONLines(initFrame, initialFrame); err != nil {
		cancelCtx()
		_ = proc.Cancel()
		return nil, fmt.Errorf("write initial frames to claude stdin: %w", err)
	}

	go func() {
		if proc.Stderr != nil {
			_, _ = io.Copy(turn.stderr, proc.Stderr)
			_ = proc.Stderr.Close()
		}
	}()
	go turn.run()

	return turn, nil
}

func buildClaudeArgs(req TurnRequest) []string {
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--replay-user-messages",
		"--permission-prompt-tool", "stdio",
	}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--resume", sid)
		if at := strings.TrimSpace(req.ResumeSessionAt); at != "" {
			args = append(args, "--resume-session-at", at)
		}
		if req.ForkSession {
			args = append(args, "--fork-session")
		}
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	if req.Effort != "" {
		args = append(args, "--effort", string(req.Effort))
	}

	permMode := resolveClaudePermissionMode(req)
	args = append(args, "--permission-mode", permMode)
	if permMode == "bypassPermissions" {
		args = append(args, "--dangerously-skip-permissions")
	}

	for _, dir := range req.ExtraDirs {
		if dir = strings.TrimSpace(dir); dir != "" {
			args = append(args, "--add-dir", dir)
		}
	}

	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		args = append(args, "--append-system-prompt", instr)
	}

	if mcpJSON := buildClaudeMCPConfigJSON(req.MCPServers); mcpJSON != "" {
		args = append(args, "--mcp-config", mcpJSON)
	}
	return args
}

func resolveClaudePermissionMode(req TurnRequest) string {
	permMode := NormalizePermissionMode(req.PermissionMode)
	if req.Mode == "plan" || req.ReadOnly {
		return "plan"
	}
	if permMode == "plan" {
		return "bypassPermissions"
	}
	return permMode
}

func buildClaudeMCPConfigJSON(servers []protocol.MCPServer) string {
	mcpMap := make(map[string]any)
	for _, s := range servers {
		if !s.Enabled || strings.TrimSpace(s.Name) == "" {
			continue
		}
		entry := map[string]any{}
		switch strings.ToLower(s.Transport) {
		case "http", "sse", "streamable_http":
			entry["type"] = s.Transport
			entry["url"] = s.URL
			if len(s.Headers) > 0 {
				entry["headers"] = s.Headers
			}
		default:
			entry["command"] = s.Command
			if len(s.Args) > 0 {
				entry["args"] = s.Args
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		}
		mcpMap[s.Name] = entry
	}
	if len(mcpMap) == 0 {
		return ""
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": mcpMap})
	if err != nil {
		return ""
	}
	return string(raw)
}

type claudeBlockState struct {
	kind      string // "thinking" | "text" | "tool_use"
	blockID   string
	callID    string
	toolName  string
	startedAt time.Time
	title     string
	buf       strings.Builder
}

type claudeToolMeta struct {
	toolName string
	input    map[string]any
}

type claudePendingSteer struct {
	steerID     string
	mergedIDs   []string
	text        string
	attachments []protocol.TurnAttachment
	// queuedAt / fromPerson: when a person's steer (the oldest of a merged group) started
	// waiting in Claude's queue; see claude_steer_nudge.go.
	queuedAt      time.Time
	fromPerson    bool
	consumed      bool
	cancelled     bool
	userCancelled bool
	merged        bool
	completed     bool
}

type claudeCtrlReply struct {
	subtype string
	payload json.RawMessage
	errMsg  string
}

type claudeActiveTurn struct {
	req        TurnRequest
	cb         Callbacks
	execTarget target.ExecutionTarget
	proc       *target.StreamProcess
	turnCtx    context.Context
	cancelCtx  context.CancelFunc
	stderr     *cappedBuffer

	writeMu     sync.Mutex
	stdinClosed bool
	steerMu     sync.Mutex

	ctrlMu      sync.Mutex
	pendingCtrl map[string]chan claudeCtrlReply

	stateMu           sync.Mutex
	sessionID         string
	userMsgUUID       string
	lastAssistantUUID string
	finalText         strings.Builder
	activeBlocks      map[int]*claudeBlockState
	startedToolCalls  map[string]bool
	emittedToolCalls  map[string]bool
	toolMeta          map[string]*claudeToolMeta
	activeTasks       map[string]*protocol.BackgroundTask
	// bgTasks marks canonical task IDs confirmed to run asynchronously in the background
	// (run_in_background: true, Monitor, async tool_result, or system/resumed tasks).
	// Foreground Agent calls are synchronous tool calls that abort when the main turn stops.
	bgTasks           map[string]bool
	taskAliasToCanon  map[string]string
	canonToNativeTask map[string]string
	subBlocks         map[string]map[int]*claudeBlockState
	subStreamedText   map[string]bool
	subStreamedThink  map[string]bool
	subStartedTools   map[string]bool
	subToolMeta       map[string]*claudeToolMeta
	// subToolOwner maps a tool_use id made inside a subagent to the owning task id, so Claude's
	// system task frames for those nested calls never become top-level task rows.
	subToolOwner map[string]string
	// sentMessageCalls marks SendMessage calls already recorded on their subagent;
	// pendingSentMessages holds ones whose subagent has not started in this turn yet.
	sentMessageCalls    map[string]bool
	pendingSentMessages []pendingSentMessage
	// seenForeignTasks records task ids from earlier turns already updated by a notification
	// in this turn (id → applied status) so duplicate notifications stay idempotent.
	seenForeignTasks map[string]string
	// taskUsageEmitAt throttles live task usage snapshots per task.
	taskUsageEmitAt      map[string]time.Time
	streamedText         bool
	streamedThinking     bool
	blockSeq             int
	thinkingTokens       int64
	liveInputTokens      int64
	liveOutputTokens     int64
	liveCacheReadTokens  int64
	liveCacheWriteTokens int64
	msgOutputTokens      int64
	msgInputTokens       int64
	msgCacheReadTokens   int64
	msgCacheWriteTokens  int64
	steers               []string
	// fgTasks: foreground tool calls (shell, subagent) the main agent is blocked on, by
	// tool_use id; steerNudgeTimer fires when one should move to the background for a steer.
	fgTasks            map[string]*claudeForegroundTask
	steerNudgeTimer    *time.Timer
	pendingSteers      map[string]*claudePendingSteer
	steerAlias         map[string]string
	lastPendingSteerID string
	outcomeUsage       *protocol.TurnUsage
	// usageRestored is decided at the first result carrying modelUsage: whether the CLI resumed
	// its running session totals (report cum − req.UsageBaseline) or started from zero.
	usageRestored *bool
	// usageFlatOnly: a resumed session without a usable baseline; the turn's usage is the summed
	// flat usage of its results (main agent only) instead of the session running total.
	usageFlatOnly bool
	// flatUsageAccum / flatThinkingAccum sum the per-result flat usage over this turn.
	flatUsageAccum    protocol.UsageCounters
	flatThinkingAccum int64
	// lastReqContext is the prompt size (input + cache read + cache write) of the latest
	// main-agent API request, for the context-window percentage.
	lastReqContext        int64
	sawReqUsage           bool
	stopReason            string
	errCode               string
	errMessage            string
	syntheticAPIErrorCode string
	syntheticAPIErrorText string
	bypassDowngradedTo    string
	// agentPlanMode: the agent entered plan mode on its own (EnterPlanMode) in a normal turn.
	agentPlanMode bool
	sawResult     bool
	// waitingOn is the last turn_waiting count emitted since the main agent went idle.
	waitingOn      int
	idleCloseTimer *time.Timer

	cancelled atomic.Bool
	// mainInterrupted is set when InterruptMain interrupts the main agent while background tasks stay alive.
	mainInterrupted atomic.Bool
	// inputClosed mirrors stdinClosed without taking writeMu (which is held during writes).
	inputClosed atomic.Bool
	ctrlWg      sync.WaitGroup

	doneCh  chan struct{}
	outcome *TurnOutcome
	waitErr error
}

func (t *claudeActiveTurn) Cancel(_ context.Context) error {
	t.cancelled.Store(true)
	t.cancelCtx()
	t.closeStdin()
	return t.proc.Cancel()
}

// InterruptMain sends Claude Code's `interrupt` control_request when true background subagents or
// shells are still running while the main turn is active, so stopping the main turn does not kill
// them. Returns keptAlive=false when only foreground tasks are running or when the main agent is
// already idle-waiting on background tasks (second Stop), so the caller falls back to full Cancel.
func (t *claudeActiveTurn) InterruptMain(ctx context.Context) (bool, error) {
	if t.cancelled.Load() || t.inputClosed.Load() {
		return false, nil
	}
	t.stateMu.Lock()
	activeCount := t.countActiveTrueBackgroundTasksLocked()
	alreadyIdleWaiting := t.sawResult && t.waitingOn > 0
	t.stateMu.Unlock()
	if activeCount == 0 || alreadyIdleWaiting {
		return false, nil
	}

	t.mainInterrupted.Store(true)
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := t.sendControlRequest(callCtx, map[string]any{"subtype": "interrupt"}); err != nil {
		// Still keep background tasks alive if stdin remains open and true background tasks are running.
		t.stateMu.Lock()
		stillActive := t.countActiveTrueBackgroundTasksLocked()
		t.stateMu.Unlock()
		if stillActive == 0 || t.inputClosed.Load() {
			t.mainInterrupted.Store(false)
			return false, err
		}
		activeCount = stillActive
	}
	t.stateMu.Lock()
	n := t.countActiveTrueBackgroundTasksLocked()
	if n > 0 {
		t.waitingOn = n
	}
	t.stateMu.Unlock()
	if n > 0 {
		t.emitTurnWaiting(n)
		return true, nil
	}
	return false, nil
}

// StopTask sends a Claude Code SDK stop_task control_request for a running subagent or background shell.
func (t *claudeActiveTurn) StopTask(ctx context.Context, taskID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return errors.New("taskId is required")
	}
	t.stateMu.Lock()
	canon := taskID
	if mapped, ok := t.taskAliasToCanon[taskID]; ok {
		canon = mapped
	}
	nativeID := canon
	if mapped, ok := t.canonToNativeTask[canon]; ok && mapped != "" {
		nativeID = mapped
	}
	if task, ok := t.activeTasks[canon]; ok {
		task.Status = protocol.BackgroundTaskStopped
		task.LiveActivity = ""
		task.CompletedAt = nowRFC3339()
	}
	t.stateMu.Unlock()

	frame := map[string]any{
		"type":       "control_request",
		"request_id": "stop-task-" + uuid.NewString(),
		"request": map[string]any{
			"subtype": "stop_task",
			"task_id": nativeID,
		},
	}
	return t.writeJSONLine(frame)
}

func (t *claudeActiveTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, t.waitErr
}

func (t *claudeActiveTurn) run() {
	defer close(t.doneCh)
	defer t.cancelCtx()

	scanner := bufio.NewScanner(t.proc.Stdout)
	scanner.Buffer(make([]byte, InitialScannerBufferBytes), MaxScannerBufferBytes)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		t.handleLine(line)
	}
	scanErr := scanner.Err()
	if t.proc.Stdout != nil {
		_ = t.proc.Stdout.Close()
	}

	// Wait for any in-flight control_request handlers after stdout ends.
	t.ctrlWg.Wait()
	t.failPendingControls()
	t.closeStdin()
	t.stateMu.Lock()
	t.clearForegroundTasksLocked()
	t.stateMu.Unlock()

	procErr := t.proc.Wait()

	t.stateMu.Lock()
	out := &TurnOutcome{
		SessionID:          t.sessionID,
		StopReason:         t.stopReason,
		FinalText:          t.finalText.String(),
		Usage:              t.outcomeUsage,
		ErrorCode:          t.errCode,
		ErrorMessage:       t.errMessage,
		Cancelled:          t.cancelled.Load() || errors.Is(t.turnCtx.Err(), context.Canceled),
		UserMessageID:      t.userMsgUUID,
		AssistantMessageID: t.lastAssistantUUID,
	}
	sawResult := t.sawResult
	syntheticErrCode := t.syntheticAPIErrorCode
	syntheticErrText := t.syntheticAPIErrorText
	t.stateMu.Unlock()

	if out.Cancelled {
		t.outcome = out
		t.waitErr = nil
		return
	}

	if out.ErrorMessage == "" && !sawResult {
		if scanErr != nil {
			out.ErrorCode = "stream_read_error"
			out.ErrorMessage = scanErr.Error()
		} else if procErr != nil {
			out.ErrorCode = "process_exit_error"
			if stderrStr := t.stderr.String(); stderrStr != "" {
				out.ErrorMessage = stderrStr
			} else if syntheticErrText != "" {
				out.ErrorMessage = syntheticErrText
				out.ErrorCode = classifyClaudeResultErrorCode("", syntheticErrCode, syntheticErrText)
			} else {
				out.ErrorMessage = procErr.Error()
			}
		} else {
			out.ErrorCode = "process_exited_unexpectedly"
			if stderrStr := t.stderr.String(); stderrStr != "" {
				out.ErrorMessage = stderrStr
			} else if syntheticErrText != "" {
				out.ErrorMessage = syntheticErrText
				out.ErrorCode = classifyClaudeResultErrorCode("", syntheticErrCode, syntheticErrText)
			} else {
				out.ErrorMessage = "claude exited before emitting a turn result"
			}
		}
	}
	if out.ErrorMessage != "" {
		if IsBypassPermissionsFailure(out.ErrorMessage + "\n" + t.stderr.String()) {
			out.ErrorCode = BypassPermissionsErrorCode
		} else if out.ErrorCode == "" || strings.EqualFold(strings.TrimSpace(out.ErrorCode), "success") {
			out.ErrorCode = classifyClaudeResultErrorCode("", syntheticErrCode, out.ErrorMessage)
		}
	}

	t.outcome = out
	t.waitErr = nil
}

func (t *claudeActiveTurn) handleLine(line string) {
	var env struct {
		Type              string          `json:"type"`
		Subtype           string          `json:"subtype"`
		SessionID         string          `json:"session_id"`
		PermissionMode    string          `json:"permissionMode"`
		UUID              string          `json:"uuid"`
		IsReplay          bool            `json:"isReplay"`
		CommandUUID       string          `json:"command_uuid"`
		State             string          `json:"state"`
		ParentToolUseID   string          `json:"parent_tool_use_id"`
		Event             json.RawMessage `json:"event"`
		Message           json.RawMessage `json:"message"`
		ToolUseResult     json.RawMessage `json:"tool_use_result"`
		RequestID         string          `json:"request_id"`
		Request           json.RawMessage `json:"request"`
		Response          json.RawMessage `json:"response"`
		RateLimitInfo     json.RawMessage `json:"rate_limit_info"`
		Error             string          `json:"error"`
		IsAPIErrorMessage bool            `json:"isApiErrorMessage"`
		IsError           bool            `json:"is_error"`
		Result            any             `json:"result"`
		Errors            []string        `json:"errors"`
		TotalCostUSD      *float64        `json:"total_cost_usd"`
		Usage             json.RawMessage `json:"usage"`
		ModelUsage        json.RawMessage `json:"modelUsage"`
		StopReason        string          `json:"stop_reason"`
		ThinkingTokens    int64           `json:"thinking_tokens"`
		Tokens            int64           `json:"tokens"`
		Thinking          string          `json:"thinking"`
		Content           string          `json:"content"`
		UserMessageUUIDs  []string        `json:"user_message_uuids"`
		QueuedTurnCount   int             `json:"queued_turn_count"`
	}
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		return
	}

	if env.SessionID != "" {
		t.recordSessionID(env.SessionID)
	}

	switch env.Type {
	case "system":
		// session_id already captured above on subtype=="init".
		switch env.Subtype {
		case "status":
			if env.PermissionMode != "" {
				t.notePermissionMode(env.PermissionMode)
			}
		case "init":
			if resolveClaudePermissionMode(t.req) == "bypassPermissions" &&
				env.PermissionMode != "" &&
				env.PermissionMode != "bypassPermissions" {
				t.stateMu.Lock()
				t.bypassDowngradedTo = env.PermissionMode
				t.stateMu.Unlock()
			}
		case "thinking_tokens":
			toks := env.ThinkingTokens
			if toks == 0 {
				toks = env.Tokens
			}
			if toks > 0 {
				t.stateMu.Lock()
				t.thinkingTokens += toks
				t.stateMu.Unlock()
			}
			if text := firstNonEmpty(env.Thinking, env.Content); text != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
				t.stateMu.Unlock()
				title := ExtractThinkingTitle(text)
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   text,
					Title:   title,
				})
				zero := int64(0)
				t.cb.emit(protocol.StreamEvent{
					Type:       "thinking_done",
					TurnID:     t.req.TurnID,
					BlockID:    blkID,
					DurationMS: &zero,
					Title:      title,
				})
			}
		case "task_started", "task_updated", "task_progress", "task_notification", "background_tasks_changed":
			t.noteForegroundTaskFrame(env.Subtype, []byte(line), env.ParentToolUseID)
			t.handleSystemTaskEvent(env.Subtype, []byte(line), env.ParentToolUseID)
			t.refreshWaitingSignal()
		case "api_retry":
			if env.ParentToolUseID == "" {
				t.handleAPIRetry([]byte(line))
			}
		}

	case "command_lifecycle":
		t.handleCommandLifecycle(env.CommandUUID, env.State)

	case "control_response":
		t.handleControlResponse(env.Response)

	case "stream_event":
		t.stateMu.Lock()
		t.sawResult = false
		t.syntheticAPIErrorCode = ""
		t.syntheticAPIErrorText = ""
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		if env.ParentToolUseID != "" {
			if taskID, ok := t.lookupSubagentParent(env.ParentToolUseID); ok {
				t.handleSubagentStreamEvent(taskID, env.Event)
				return
			}
		}
		t.markMainAgentActive()
		t.handleStreamEvent(env.Event)

	case "assistant":
		t.stateMu.Lock()
		t.sawResult = false
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		if env.ParentToolUseID != "" {
			if taskID, ok := t.lookupSubagentParent(env.ParentToolUseID); ok {
				t.handleSubagentAssistantMessage(taskID, env.Message)
				return
			}
		}
		if env.UUID != "" {
			t.stateMu.Lock()
			t.lastAssistantUUID = env.UUID
			t.stateMu.Unlock()
		}
		t.markMainAgentActive()
		t.handleAssistantMessage(env.Message, env.Error, env.IsAPIErrorMessage)

	case "user":
		t.stateMu.Lock()
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		if env.ParentToolUseID != "" {
			if taskID, ok := t.lookupSubagentParent(env.ParentToolUseID); ok {
				t.handleSubagentUserMessage(taskID, env.Message, env.ToolUseResult)
				return
			}
		}
		if env.UUID != "" {
			t.markSteerConsumed(env.UUID)
		}
		t.noteForegroundToolResults(env.Message)
		t.handleUserMessage(env.Message, env.ToolUseResult)
		t.refreshWaitingSignal()

	case "control_request":
		t.stateMu.Lock()
		t.sawResult = false
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		reqID := env.RequestID
		rawReq := append(json.RawMessage(nil), env.Request...)
		t.ctrlWg.Add(1)
		go func() {
			defer t.ctrlWg.Done()
			t.handleControlRequest(reqID, rawReq)
		}()

	case "rate_limit_event":
		t.handleRateLimitEvent(env.RateLimitInfo)

	case "result":
		t.handleResult(env.Subtype, env.IsError, env.Result, env.Errors, env.TotalCostUSD, env.Usage, env.ModelUsage, env.StopReason, env.UserMessageUUIDs, env.QueuedTurnCount)
	}
}

func (t *claudeActiveTurn) recordSessionID(sid string) {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return
	}
	t.stateMu.Lock()
	changed := t.sessionID != sid
	t.sessionID = sid
	t.stateMu.Unlock()
	if changed {
		t.cb.sessionID(sid)
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
