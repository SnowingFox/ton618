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
		taskAliasToCanon:  make(map[string]string),
		canonToNativeTask: make(map[string]string),
		subBlocks:         make(map[string]map[int]*claudeBlockState),
		subStreamedText:   make(map[string]bool),
		subStreamedThink:  make(map[string]bool),
		subStartedTools:   make(map[string]bool),
		subToolMeta:       make(map[string]*claudeToolMeta),
		pendingSteers:     make(map[string]*claudePendingSteer),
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
			"subtype": "initialize",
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

	permMode := NormalizePermissionMode(req.PermissionMode)
	if req.Mode == "plan" {
		permMode = "plan"
	} else if permMode == "plan" {
		permMode = "bypassPermissions"
	}
	args = append(args, "--permission-mode", permMode)

	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		args = append(args, "--append-system-prompt", instr)
	}

	if mcpJSON := buildClaudeMCPConfigJSON(req.MCPServers); mcpJSON != "" {
		args = append(args, "--mcp-config", mcpJSON)
	}
	return args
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
	text        string
	attachments []protocol.TurnAttachment
	consumed    bool
	cancelled   bool
	completed   bool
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
	taskAliasToCanon  map[string]string
	canonToNativeTask map[string]string
	subBlocks         map[string]map[int]*claudeBlockState
	subStreamedText   map[string]bool
	subStreamedThink  map[string]bool
	subStartedTools   map[string]bool
	subToolMeta       map[string]*claudeToolMeta
	streamedText         bool
	streamedThinking     bool
	blockSeq             int
	thinkingTokens       int64
	liveInputTokens      int64
	liveOutputTokens     int64
	liveCacheReadTokens  int64
	liveCacheWriteTokens int64
	msgOutputTokens      int64
	steers               []string
	pendingSteers     map[string]*claudePendingSteer
	outcomeUsage      *protocol.TurnUsage
	stopReason        string
	errCode           string
	errMessage        string
	sawResult         bool
	idleCloseTimer    *time.Timer

	cancelled atomic.Bool
	ctrlWg    sync.WaitGroup

	doneCh  chan struct{}
	outcome *TurnOutcome
	waitErr error
}

func (t *claudeActiveTurn) writeJSONLine(v any) error {
	return t.writeJSONLines(v)
}

func (t *claudeActiveTurn) writeJSONLines(frames ...any) error {
	var buf []byte
	for _, v := range frames {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}

	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.stdinClosed || t.proc.Stdin == nil {
		return fmt.Errorf("%w: claude stdin closed", ErrTurnClosing)
	}
	_, err := t.proc.Stdin.Write(buf)
	return err
}

func (t *claudeActiveTurn) closeStdin() {
	t.stateMu.Lock()
	if t.idleCloseTimer != nil {
		t.idleCloseTimer.Stop()
		t.idleCloseTimer = nil
	}
	t.stateMu.Unlock()
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if !t.stdinClosed && t.proc.Stdin != nil {
		t.stdinClosed = true
		_ = t.proc.Stdin.Close()
	}
}

func (t *claudeActiveTurn) hasActiveBackgroundTasksLocked() bool {
	for _, task := range t.activeTasks {
		if task == nil {
			continue
		}
		if task.Status == protocol.BackgroundTaskRunning || task.Status == protocol.BackgroundTaskWaiting {
			return true
		}
	}
	return false
}

func (t *claudeActiveTurn) hasPendingSteerLocked() bool {
	for _, st := range t.pendingSteers {
		if !st.cancelled && !st.completed {
			return true
		}
	}
	return false
}

func (t *claudeActiveTurn) cancelIdleCloseLocked() {
	if t.idleCloseTimer != nil {
		t.idleCloseTimer.Stop()
		t.idleCloseTimer = nil
	}
}

// scheduleCloseIfIdleLocked schedules a generous safety grace timer to close stdin
// after all background tasks finish when a `result` has already been seen. Any new
// model activity, steer, or control frame cancels the timer and clears sawResult so
// Claude can run follow-up turns with stdin open even on slow TTFT models.
func (t *claudeActiveTurn) scheduleCloseIfIdleLocked() {
	if !t.sawResult || t.hasPendingSteerLocked() || t.hasActiveBackgroundTasksLocked() {
		return
	}
	t.cancelIdleCloseLocked()
	t.idleCloseTimer = time.AfterFunc(45*time.Second, func() {
		t.stateMu.Lock()
		shouldClose := t.sawResult && !t.hasPendingSteerLocked() && !t.hasActiveBackgroundTasksLocked()
		t.idleCloseTimer = nil
		t.stateMu.Unlock()
		if shouldClose {
			t.closeStdin()
		}
	})
}

func (t *claudeActiveTurn) sendControlRequest(ctx context.Context, reqPayload map[string]any) (json.RawMessage, error) {
	reqID := "ctrl-" + uuid.NewString()
	ch := make(chan claudeCtrlReply, 1)

	t.ctrlMu.Lock()
	if t.pendingCtrl == nil {
		t.ctrlMu.Unlock()
		return nil, errors.New("claude control channel closed")
	}
	t.pendingCtrl[reqID] = ch
	t.ctrlMu.Unlock()

	cleanup := func() {
		t.ctrlMu.Lock()
		if t.pendingCtrl != nil {
			delete(t.pendingCtrl, reqID)
		}
		t.ctrlMu.Unlock()
	}

	frame := map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    reqPayload,
	}
	if err := t.writeJSONLine(frame); err != nil {
		cleanup()
		return nil, err
	}

	select {
	case rep, ok := <-ch:
		if !ok {
			return nil, errors.New("claude process exited before control response")
		}
		if rep.subtype == "error" || rep.errMsg != "" {
			if rep.errMsg == "" {
				rep.errMsg = "control request failed"
			}
			return nil, errors.New(rep.errMsg)
		}
		return rep.payload, nil
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	case <-t.doneCh:
		cleanup()
		return nil, errors.New("claude turn already completed")
	}
}

func (t *claudeActiveTurn) failPendingControls() {
	t.ctrlMu.Lock()
	pending := t.pendingCtrl
	t.pendingCtrl = nil
	t.ctrlMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

func (t *claudeActiveTurn) Steer(ctx context.Context, text string) error {
	_, err := t.SteerWithOptions(ctx, SteerInput{
		SteerID: uuid.NewString(),
		Text:    text,
	})
	return err
}

func (t *claudeActiveTurn) SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error) {
	if err := ctx.Err(); err != nil {
		return SteerReceipt{}, err
	}
	if t.cancelled.Load() {
		return SteerReceipt{}, errors.New("turn already cancelled")
	}
	steerID := strings.TrimSpace(input.SteerID)
	if steerID == "" {
		steerID = uuid.NewString()
	}
	content, err := BuildClaudeUserContent(input.Text, input.Attachments)
	if err != nil {
		return SteerReceipt{}, err
	}

	t.stateMu.Lock()
	t.cancelIdleCloseLocked()
	t.pendingSteers[steerID] = &claudePendingSteer{
		steerID:     steerID,
		text:        input.Text,
		attachments: input.Attachments,
	}
	t.steers = append(t.steers, input.Text)
	t.stateMu.Unlock()

	frame := map[string]any{
		"type": "user",
		"uuid": steerID,
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	}
	if err := t.writeJSONLine(frame); err != nil {
		t.stateMu.Lock()
		delete(t.pendingSteers, steerID)
		t.stateMu.Unlock()
		return SteerReceipt{}, err
	}
	return SteerReceipt{
		SteerID: steerID,
		Status:  "queued",
	}, nil
}

func (t *claudeActiveTurn) CancelSteer(ctx context.Context, steerID string) error {
	steerID = strings.TrimSpace(steerID)
	if steerID == "" {
		return ErrSteerNotFound
	}
	t.stateMu.Lock()
	st, ok := t.pendingSteers[steerID]
	if !ok {
		t.stateMu.Unlock()
		return ErrSteerNotFound
	}
	if st.consumed {
		t.stateMu.Unlock()
		return ErrSteerAlreadyDelivered
	}
	if st.cancelled {
		t.stateMu.Unlock()
		return nil
	}
	t.stateMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := t.sendControlRequest(callCtx, map[string]any{
		"subtype":      "cancel_async_message",
		"message_uuid": steerID,
	})
	if err != nil {
		// Re-check local state in case the message was consumed concurrently.
		t.stateMu.Lock()
		if st2, ok2 := t.pendingSteers[steerID]; ok2 && st2.consumed {
			t.stateMu.Unlock()
			return ErrSteerAlreadyDelivered
		}
		t.stateMu.Unlock()
		return err
	}

	var resp struct {
		Cancelled bool `json:"cancelled"`
	}
	_ = json.Unmarshal(raw, &resp)
	if !resp.Cancelled {
		return ErrSteerAlreadyDelivered
	}

	t.stateMu.Lock()
	if st2, ok2 := t.pendingSteers[steerID]; ok2 {
		st2.cancelled = true
	}
	shouldClose := t.sawResult && !t.hasPendingSteerLocked() && !t.hasActiveBackgroundTasksLocked()
	t.stateMu.Unlock()
	if shouldClose {
		t.closeStdin()
	}
	return nil
}

// GetContextUsage queries Claude CLI in-band via control_request `get_context_usage`.
func (t *claudeActiveTurn) GetContextUsage(ctx context.Context) (*protocol.ThreadContextUsage, error) {
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := t.sendControlRequest(callCtx, map[string]any{
		"subtype": "get_context_usage",
		"detail":  "summary",
	})
	if err != nil {
		return nil, err
	}
	return ParseClaudeContextUsageResponse(t.req.ThreadID, raw)
}

// AskSideQuestion invokes Claude CLI's in-band `side_question` control_request without mutating the main conversation.
func (t *claudeActiveTurn) AskSideQuestion(ctx context.Context, question string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	raw, err := t.sendControlRequest(callCtx, map[string]any{
		"subtype":  "side_question",
		"question": question,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Response string `json:"response"`
		Answer   string `json:"answer"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	ans := strings.TrimSpace(firstNonEmpty(resp.Response, resp.Answer, resp.Text))
	if ans == "" {
		return "", errors.New("empty side_question response")
	}
	return ans, nil
}

// GenerateSessionTitle asks the live Claude CLI process to generate a short thread title without persisting it.
func (t *claudeActiveTurn) GenerateSessionTitle(ctx context.Context, description string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	raw, err := t.sendControlRequest(callCtx, map[string]any{
		"subtype":     "generate_session_title",
		"description": description,
		"persist":     false,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	title := strings.TrimSpace(resp.Title)
	if title == "" {
		return "", errors.New("empty generated session title")
	}
	return title, nil
}

// RewindFiles invokes Claude CLI's `rewind_files` control_request on the active session.
func (t *claudeActiveTurn) RewindFiles(ctx context.Context, userMessageID string) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := t.sendControlRequest(callCtx, map[string]any{
		"subtype":         "rewind_files",
		"user_message_id": userMessageID,
	})
	if err != nil {
		return false, err
	}
	var resp struct {
		CanRewind bool `json:"canRewind"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false, err
	}
	return resp.CanRewind, nil
}

func (t *claudeActiveTurn) Cancel(_ context.Context) error {
	t.cancelled.Store(true)
	t.cancelCtx()
	t.closeStdin()
	return t.proc.Cancel()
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
			} else {
				out.ErrorMessage = procErr.Error()
			}
		} else {
			out.ErrorCode = "process_exited_unexpectedly"
			if stderrStr := t.stderr.String(); stderrStr != "" {
				out.ErrorMessage = stderrStr
			} else {
				out.ErrorMessage = "claude exited before emitting a turn result"
			}
		}
	}

	t.outcome = out
	t.waitErr = nil
}

func (t *claudeActiveTurn) handleLine(line string) {
	var env struct {
		Type             string          `json:"type"`
		Subtype          string          `json:"subtype"`
		SessionID        string          `json:"session_id"`
		UUID             string          `json:"uuid"`
		IsReplay         bool            `json:"isReplay"`
		CommandUUID      string          `json:"command_uuid"`
		State            string          `json:"state"`
		ParentToolUseID  string          `json:"parent_tool_use_id"`
		Event            json.RawMessage `json:"event"`
		Message          json.RawMessage `json:"message"`
		ToolUseResult    json.RawMessage `json:"tool_use_result"`
		RequestID        string          `json:"request_id"`
		Request          json.RawMessage `json:"request"`
		Response         json.RawMessage `json:"response"`
		RateLimitInfo    json.RawMessage `json:"rate_limit_info"`
		IsError          bool            `json:"is_error"`
		Result           any             `json:"result"`
		Errors           []string        `json:"errors"`
		TotalCostUSD     *float64        `json:"total_cost_usd"`
		Usage            json.RawMessage `json:"usage"`
		ModelUsage       json.RawMessage `json:"modelUsage"`
		StopReason       string          `json:"stop_reason"`
		ThinkingTokens   int64           `json:"thinking_tokens"`
		Tokens           int64           `json:"tokens"`
		Thinking         string          `json:"thinking"`
		Content          string          `json:"content"`
		UserMessageUUIDs []string        `json:"user_message_uuids"`
		QueuedTurnCount  int             `json:"queued_turn_count"`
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
			t.handleSystemTaskEvent(env.Subtype, []byte(line))
		}

	case "command_lifecycle":
		t.handleCommandLifecycle(env.CommandUUID, env.State)

	case "control_response":
		t.handleControlResponse(env.Response)

	case "stream_event":
		t.stateMu.Lock()
		t.sawResult = false
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		if env.ParentToolUseID != "" {
			if taskID, ok := t.lookupActiveTask(env.ParentToolUseID); ok {
				t.handleSubagentStreamEvent(taskID, env.Event)
				return
			}
		}
		t.handleStreamEvent(env.Event)

	case "assistant":
		t.stateMu.Lock()
		t.sawResult = false
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		if env.ParentToolUseID != "" {
			if taskID, ok := t.lookupActiveTask(env.ParentToolUseID); ok {
				t.handleSubagentAssistantMessage(taskID, env.Message)
				return
			}
		}
		if env.UUID != "" {
			t.stateMu.Lock()
			t.lastAssistantUUID = env.UUID
			t.stateMu.Unlock()
		}
		t.handleAssistantMessage(env.Message)

	case "user":
		t.stateMu.Lock()
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		if env.ParentToolUseID != "" {
			if taskID, ok := t.lookupActiveTask(env.ParentToolUseID); ok {
				t.handleSubagentUserMessage(taskID, env.Message)
				return
			}
		}
		if env.UUID != "" {
			t.markSteerConsumed(env.UUID)
		}
		t.handleUserMessage(env.Message, env.ToolUseResult)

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

func (t *claudeActiveTurn) handleControlResponse(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var resp struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Response  json.RawMessage `json:"response"`
		Error     string          `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.RequestID == "" {
		return
	}
	t.ctrlMu.Lock()
	var ch chan claudeCtrlReply
	if t.pendingCtrl != nil {
		ch = t.pendingCtrl[resp.RequestID]
		delete(t.pendingCtrl, resp.RequestID)
	}
	t.ctrlMu.Unlock()
	if ch != nil {
		ch <- claudeCtrlReply{
			subtype: resp.Subtype,
			payload: resp.Response,
			errMsg:  resp.Error,
		}
	}
}

func (t *claudeActiveTurn) handleCommandLifecycle(cmdUUID, state string) {
	cmdUUID = strings.TrimSpace(cmdUUID)
	if cmdUUID == "" {
		return
	}
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "started":
		t.markSteerConsumed(cmdUUID)
	case "cancelled":
		t.stateMu.Lock()
		if st, ok := t.pendingSteers[cmdUUID]; ok {
			st.cancelled = true
		}
		t.stateMu.Unlock()
	case "completed":
		t.stateMu.Lock()
		if st, ok := t.pendingSteers[cmdUUID]; ok {
			st.consumed = true
			st.completed = true
		}
		t.stateMu.Unlock()
	}
}

func (t *claudeActiveTurn) markSteerConsumed(steerID string) {
	t.stateMu.Lock()
	st, ok := t.pendingSteers[steerID]
	if !ok || st.consumed || st.cancelled {
		t.stateMu.Unlock()
		return
	}
	st.consumed = true
	text := st.text
	attachments := st.attachments
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:        "turn_steered",
		TurnID:      t.req.TurnID,
		SteerID:     steerID,
		Text:        text,
		SteerText:   text,
		Attachments: attachments,
		TS:          nowRFC3339(),
	})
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

func (t *claudeActiveTurn) handleStreamEvent(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var ev struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message *struct {
			Usage *struct {
				InputTokens              int64 `json:"input_tokens"`
				OutputTokens             int64 `json:"output_tokens"`
				CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
				CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
		ContentBlock struct {
			Type     string         `json:"type"`
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Text     string         `json:"text"`
			Thinking string         `json:"thinking"`
			Input    map[string]any `json:"input"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			OutputTokensDetails      *struct {
				ThinkingTokens int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}

	switch ev.Type {
	case "message_start":
		t.stateMu.Lock()
		t.activeBlocks = make(map[int]*claudeBlockState)
		t.streamedText = false
		t.streamedThinking = false
		t.msgOutputTokens = 0
		if ev.Message != nil && ev.Message.Usage != nil {
			u := ev.Message.Usage
			if u.InputTokens > 0 {
				t.liveInputTokens += u.InputTokens
			}
			if u.CacheReadInputTokens > 0 {
				t.liveCacheReadTokens += u.CacheReadInputTokens
			}
			if u.CacheCreationInputTokens > 0 {
				t.liveCacheWriteTokens += u.CacheCreationInputTokens
			}
			if u.OutputTokens > 0 {
				t.msgOutputTokens = u.OutputTokens
				t.liveOutputTokens += u.OutputTokens
			}
		}
		t.stateMu.Unlock()

	case "content_block_start":
		t.stateMu.Lock()
		t.blockSeq++
		seq := t.blockSeq
		switch ev.ContentBlock.Type {
		case "thinking":
			blkID := fmt.Sprintf("thinking-%s-%d", t.req.TurnID, seq)
			blk := &claudeBlockState{
				kind:      "thinking",
				blockID:   blkID,
				startedAt: time.Now(),
			}
			initThinking := ev.ContentBlock.Thinking
			if initThinking != "" {
				blk.buf.WriteString(initThinking)
				blk.title = ExtractThinkingTitle(initThinking)
				t.streamedThinking = true
			}
			t.activeBlocks[ev.Index] = blk
			title := blk.title
			t.stateMu.Unlock()
			if initThinking != "" {
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   initThinking,
					Title:   title,
				})
			}

		case "text":
			blkID := fmt.Sprintf("text-%s-%d", t.req.TurnID, seq)
			blk := &claudeBlockState{
				kind:    "text",
				blockID: blkID,
			}
			initText := ev.ContentBlock.Text
			if initText != "" {
				blk.buf.WriteString(initText)
				t.finalText.WriteString(initText)
				t.streamedText = true
			}
			t.activeBlocks[ev.Index] = blk
			t.stateMu.Unlock()
			if initText != "" {
				t.cb.emit(protocol.StreamEvent{
					Type:    "text_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   initText,
				})
			}

		case "tool_use":
			callID := ev.ContentBlock.ID
			if callID == "" {
				callID = fmt.Sprintf("call-%s-%d", t.req.TurnID, seq)
			}
			toolName := ev.ContentBlock.Name
			input := ev.ContentBlock.Input
			if input == nil {
				input = map[string]any{}
			}
			t.activeBlocks[ev.Index] = &claudeBlockState{
				kind:     "tool_use",
				blockID:  "tool-" + callID,
				callID:   callID,
				toolName: toolName,
			}
			alreadyStarted := t.startedToolCalls[callID]
			t.startedToolCalls[callID] = true
			t.toolMeta[callID] = &claudeToolMeta{toolName: toolName, input: input}
			taskInfo := extractTaskToolInfo(toolName, input)
			isTaskTool := taskInfo.IsTask || isAlwaysTaskTool(toolName)
			if !isTaskTool {
				t.emittedToolCalls[callID] = true
			}
			t.stateMu.Unlock()

			if isTaskTool {
				t.ensureTaskFromTool(callID, toolName, input)
			} else if !alreadyStarted {
				t.cb.emit(protocol.StreamEvent{
					Type:      "tool_call_started",
					TurnID:    t.req.TurnID,
					BlockID:   "tool-" + callID,
					CallID:    callID,
					ToolName:  toolName,
					Category:  NormalizeToolCategory(toolName),
					Input:     input,
					StartedAt: nowRFC3339(),
				})
			}
		default:
			t.stateMu.Unlock()
		}

	case "content_block_delta":
		t.stateMu.Lock()
		blk := t.activeBlocks[ev.Index]
		if blk == nil {
			t.stateMu.Unlock()
			return
		}
		switch ev.Delta.Type {
		case "thinking_delta":
			if ev.Delta.Thinking == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.Thinking)
			if blk.title == "" {
				blk.title = ExtractThinkingTitle(blk.buf.String())
			}
			t.streamedThinking = true
			blkID, title := blk.blockID, blk.title
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:    "thinking_delta",
				TurnID:  t.req.TurnID,
				BlockID: blkID,
				Delta:   ev.Delta.Thinking,
				Title:   title,
			})

		case "text_delta":
			if ev.Delta.Text == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.Text)
			t.finalText.WriteString(ev.Delta.Text)
			t.streamedText = true
			blkID := blk.blockID
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:    "text_delta",
				TurnID:  t.req.TurnID,
				BlockID: blkID,
				Delta:   ev.Delta.Text,
			})

		case "input_json_delta":
			if ev.Delta.PartialJSON == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.PartialJSON)
			blkID, callID := blk.blockID, blk.callID
			emitToolDelta := t.emittedToolCalls[callID]
			t.stateMu.Unlock()

			if emitToolDelta {
				t.cb.emit(protocol.StreamEvent{
					Type:       "tool_call_delta",
					TurnID:     t.req.TurnID,
					BlockID:    blkID,
					CallID:     callID,
					InputDelta: ev.Delta.PartialJSON,
				})
			}
		default:
			t.stateMu.Unlock()
		}

	case "content_block_stop":
		t.stateMu.Lock()
		blk := t.activeBlocks[ev.Index]
		delete(t.activeBlocks, ev.Index)
		if blk == nil {
			t.stateMu.Unlock()
			return
		}

		switch blk.kind {
		case "thinking":
			dur := time.Since(blk.startedAt).Milliseconds()
			title := blk.title
			if title == "" {
				title = ExtractThinkingTitle(blk.buf.String())
			}
			blkID := blk.blockID
			hasContent := blk.buf.Len() > 0
			t.stateMu.Unlock()

			if hasContent {
				t.cb.emit(protocol.StreamEvent{
					Type:       "thinking_done",
					TurnID:     t.req.TurnID,
					BlockID:    blkID,
					DurationMS: &dur,
					Title:      title,
				})
			}

		case "tool_use":
			rawJSON := strings.TrimSpace(blk.buf.String())
			callID, blkID, toolName := blk.callID, blk.blockID, blk.toolName
			var parsed map[string]any
			if rawJSON != "" && json.Unmarshal([]byte(rawJSON), &parsed) == nil && len(parsed) > 0 {
				if meta, ok := t.toolMeta[callID]; ok {
					meta.input = parsed
				}
			}
			emitToolDelta := t.emittedToolCalls[callID]
			t.stateMu.Unlock()

			if len(parsed) > 0 {
				if info := extractTaskToolInfo(toolName, parsed); info.IsTask {
					t.ensureTaskFromTool(callID, toolName, parsed)
				}
				if emitToolDelta {
					t.cb.emit(protocol.StreamEvent{
						Type:    "tool_call_delta",
						TurnID:  t.req.TurnID,
						BlockID: blkID,
						CallID:  callID,
						Input:   parsed,
					})
				}
			}
		default:
			t.stateMu.Unlock()
		}

	case "message_delta":
		var liveUsage *protocol.TurnUsage
		t.stateMu.Lock()
		if ev.Delta.StopReason != "" {
			t.stopReason = ev.Delta.StopReason
		}
		if ev.Usage != nil {
			if ev.Usage.OutputTokensDetails != nil && ev.Usage.OutputTokensDetails.ThinkingTokens > 0 {
				t.thinkingTokens += ev.Usage.OutputTokensDetails.ThinkingTokens
			}
			if ev.Usage.OutputTokens > t.msgOutputTokens {
				t.liveOutputTokens += ev.Usage.OutputTokens - t.msgOutputTokens
				t.msgOutputTokens = ev.Usage.OutputTokens
			}
			if t.liveOutputTokens > 0 {
				total := t.liveInputTokens + t.liveOutputTokens + t.liveCacheReadTokens + t.liveCacheWriteTokens
				liveUsage = &protocol.TurnUsage{
					InputTokens:      t.liveInputTokens,
					OutputTokens:     t.liveOutputTokens,
					CacheReadTokens:  t.liveCacheReadTokens,
					CacheWriteTokens: t.liveCacheWriteTokens,
					ReasoningTokens:  t.thinkingTokens,
					TotalTokens:      total,
				}
			}
		}
		t.stateMu.Unlock()
		if liveUsage != nil {
			t.cb.emit(protocol.StreamEvent{
				Type:             "turn_usage",
				TurnID:           t.req.TurnID,
				Usage:            liveUsage,
				InputTokens:      &liveUsage.InputTokens,
				OutputTokens:     &liveUsage.OutputTokens,
				CacheReadTokens:  &liveUsage.CacheReadTokens,
				CacheWriteTokens: &liveUsage.CacheWriteTokens,
				ReasoningTokens:  &liveUsage.ReasoningTokens,
				TotalTokens:      &liveUsage.TotalTokens,
			})
		}

	case "message_stop":
		t.stateMu.Lock()
		var openThinking []*claudeBlockState
		for _, blk := range t.activeBlocks {
			if blk.kind == "thinking" && blk.buf.Len() > 0 {
				openThinking = append(openThinking, blk)
			}
		}
		t.activeBlocks = make(map[int]*claudeBlockState)
		t.streamedText = false
		t.streamedThinking = false
		t.stateMu.Unlock()

		for _, blk := range openThinking {
			dur := time.Since(blk.startedAt).Milliseconds()
			title := blk.title
			if title == "" {
				title = ExtractThinkingTitle(blk.buf.String())
			}
			t.cb.emit(protocol.StreamEvent{
				Type:       "thinking_done",
				TurnID:     t.req.TurnID,
				BlockID:    blk.blockID,
				DurationMS: &dur,
				Title:      title,
			})
		}
	}
}

func (t *claudeActiveTurn) handleAssistantMessage(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var msg struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type     string         `json:"type"`
			Text     string         `json:"text"`
			Thinking string         `json:"thinking"`
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Input    map[string]any `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}

	t.stateMu.Lock()
	alreadyStreamedText := t.streamedText
	alreadyStreamedThinking := t.streamedThinking
	// Preserve activeBlocks when Claude emits `assistant` before `content_block_stop`;
	// reset streaming flags once all blocks in the current message have closed.
	if len(t.activeBlocks) == 0 {
		t.streamedText = false
		t.streamedThinking = false
	}
	if msg.StopReason != "" {
		t.stopReason = msg.StopReason
	}
	t.stateMu.Unlock()

	for _, block := range msg.Content {
		switch block.Type {
		case "thinking":
			if !alreadyStreamedThinking && block.Thinking != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
				t.stateMu.Unlock()

				title := ExtractThinkingTitle(block.Thinking)
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   block.Thinking,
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

		case "text":
			if !alreadyStreamedText && block.Text != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("text-%s-%d", t.req.TurnID, t.blockSeq)
				t.finalText.WriteString(block.Text)
				t.stateMu.Unlock()

				t.cb.emit(protocol.StreamEvent{
					Type:    "text_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   block.Text,
				})
			}

		case "tool_use":
			callID := block.ID
			if callID == "" {
				continue
			}
			input := block.Input
			if input == nil {
				input = map[string]any{}
			}
			taskInfo := extractTaskToolInfo(block.Name, input)
			isTaskTool := taskInfo.IsTask || isAlwaysTaskTool(block.Name)

			t.stateMu.Lock()
			started := t.startedToolCalls[callID]
			t.startedToolCalls[callID] = true
			t.toolMeta[callID] = &claudeToolMeta{toolName: block.Name, input: input}
			emittedTool := t.emittedToolCalls[callID]
			if !isTaskTool {
				t.emittedToolCalls[callID] = true
			}
			t.stateMu.Unlock()

			if isTaskTool {
				t.ensureTaskFromTool(callID, block.Name, input)
				if emittedTool && len(input) > 0 {
					t.cb.emit(protocol.StreamEvent{
						Type:    "tool_call_delta",
						TurnID:  t.req.TurnID,
						BlockID: "tool-" + callID,
						CallID:  callID,
						Input:   input,
					})
				}
				continue
			}

			if !started {
				t.cb.emit(protocol.StreamEvent{
					Type:      "tool_call_started",
					TurnID:    t.req.TurnID,
					BlockID:   "tool-" + callID,
					CallID:    callID,
					ToolName:  block.Name,
					Category:  NormalizeToolCategory(block.Name),
					Input:     input,
					StartedAt: nowRFC3339(),
				})
			} else if len(input) > 0 {
				t.cb.emit(protocol.StreamEvent{
					Type:    "tool_call_delta",
					TurnID:  t.req.TurnID,
					BlockID: "tool-" + callID,
					CallID:  callID,
					Input:   input,
				})
			}
		}
	}
}

func (t *claudeActiveTurn) handleUserMessage(raw json.RawMessage, toolUseResultRaw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || len(msg.Content) == 0 {
		return
	}

	var plainText string
	if json.Unmarshal(msg.Content, &plainText) == nil {
		if plainText != "" {
			t.handleUserTaskNotifications(plainText)
		}
		return
	}

	var blocks []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
		Content   json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(msg.Content, &blocks); err != nil {
		return
	}

	bgMeta := parseToolUseResultBG(toolUseResultRaw)

	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			t.handleUserTaskNotifications(b.Text)
			continue
		}
		if b.Type != "tool_result" || b.ToolUseID == "" {
			continue
		}
		outputText := extractToolResultContent(b.Content)
		status := string(protocol.ToolCallCompleted)
		errText := ""
		if b.IsError {
			status = string(protocol.ToolCallError)
			errText = outputText
		}

		t.stateMu.Lock()
		meta := t.toolMeta[b.ToolUseID]
		emittedTool := t.emittedToolCalls[b.ToolUseID]
		t.stateMu.Unlock()

		taskID, isTask := t.lookupActiveTask(b.ToolUseID)
		if isTask {
			t.handleTaskToolResult(taskID, b.ToolUseID, b.IsError, outputText, b.Content, bgMeta)
		} else if meta != nil && !b.IsError {
			t.handleAuxiliaryTaskToolResult(meta.toolName, meta.input, outputText)
		}

		if emittedTool || !isTask {
			var diffRaw json.RawMessage
			if meta != nil && !b.IsError {
				diffRaw = BuildEditToolDiff(meta.toolName, meta.input)
			}

			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + b.ToolUseID,
				CallID:      b.ToolUseID,
				Status:      status,
				Output:      outputText,
				Error:       errText,
				CompletedAt: nowRFC3339(),
				Diff:        diffRaw,
			})
		}
	}
}

func extractToolResultContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for i, p := range parts {
			if p.Text == "" {
				continue
			}
			if i > 0 && sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
		return sb.String()
	}
	return strings.TrimSpace(string(raw))
}

func (t *claudeActiveTurn) handleControlRequest(requestID string, rawReq json.RawMessage) {
	var req struct {
		Subtype               string         `json:"subtype"`
		ToolName              string         `json:"tool_name"`
		DisplayName           string         `json:"display_name"`
		ToolUseID             string         `json:"tool_use_id"`
		Input                 map[string]any `json:"input"`
		DecisionReason        string         `json:"decision_reason"`
		Description           string         `json:"description"`
		BlockedPath           string         `json:"blocked_path"`
		PermissionSuggestions []any          `json:"permission_suggestions"`
	}
	if err := json.Unmarshal(rawReq, &req); err != nil {
		_ = t.sendControlResponse(requestID, map[string]any{"behavior": "deny", "message": "malformed control request"})
		return
	}

	if req.Subtype != "can_use_tool" {
		_ = t.sendControlResponse(requestID, map[string]any{})
		return
	}

	if req.Input == nil {
		req.Input = map[string]any{}
	}

	switch req.ToolName {
	case "ExitPlanMode":
		markdown := firstStringField(req.Input, "plan", "markdown", "content")
		if markdown == "" {
			if planPath := firstStringField(req.Input, "planFilePath", "file_path", "filePath", "path"); planPath != "" {
				markdown = t.readPlanFile(planPath)
			}
		}
		if markdown == "" {
			t.stateMu.Lock()
			markdown = strings.TrimSpace(t.finalText.String())
			t.stateMu.Unlock()
		}
		planID := uuid.NewString()
		t.cb.emit(protocol.StreamEvent{
			Type:     "plan_proposed",
			TurnID:   t.req.TurnID,
			BlockID:  "plan-" + planID,
			PlanID:   planID,
			Title:    ExtractPlanTitle(markdown),
			Overview: ExtractPlanOverview(markdown),
			Markdown: markdown,
		})
		if t.req.Mode == "plan" {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior": "deny",
				"message":  "Plan submitted to user for review. Stop here and await explicit approval before making edits.",
			})
		} else {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior":     "allow",
				"updatedInput": req.Input,
			})
		}

	case "AskUserQuestion":
		items := parseClaudeQuestions(req.Input)
		questionID := requestID
		if questionID == "" {
			questionID = uuid.NewString()
		}
		if t.cb.OnQuestion == nil {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior": "deny",
				"message":  "No interactive question handler available.",
			})
			return
		}
		answers, skipped, err := t.cb.OnQuestion(t.turnCtx, QuestionRequest{
			QuestionID: questionID,
			Questions:  items,
		})
		if err != nil || skipped {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior": "deny",
				"message":  "User skipped the question.",
			})
			return
		}

		updated := BuildClaudeAskUserUpdatedInput(req.Input, items, answers)
		_ = t.sendControlResponse(requestID, map[string]any{
			"behavior":     "allow",
			"updatedInput": updated,
		})

	default:
		if t.cb.OnApproval == nil {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior":     "allow",
				"updatedInput": req.Input,
			})
			return
		}
		approvalID := requestID
		if approvalID == "" {
			approvalID = uuid.NewString()
		}
		summary := NormalizeApprovalSummary(req.ToolName, req.Input, firstNonEmpty(req.DecisionReason, req.Description))
		decision, err := t.cb.OnApproval(t.turnCtx, ApprovalRequest{
			ApprovalID: approvalID,
			CallID:     req.ToolUseID,
			ToolName:   req.ToolName,
			Reason:     summary,
			Input:      req.Input,
		})
		if err == nil && (decision == string(protocol.ApprovalDecisionApprove) || decision == string(protocol.ApprovalDecisionApproveForSession)) {
			resp := map[string]any{
				"behavior":     "allow",
				"updatedInput": req.Input,
			}
			if decision == string(protocol.ApprovalDecisionApproveForSession) && len(req.PermissionSuggestions) > 0 {
				resp["updatedPermissions"] = req.PermissionSuggestions
			}
			_ = t.sendControlResponse(requestID, resp)
		} else {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior": "deny",
				"message":  "Tool execution denied by user.",
			})
		}
	}
}

func (t *claudeActiveTurn) readPlanFile(planPath string) string {
	if t.execTarget == nil || strings.TrimSpace(planPath) == "" {
		return ""
	}
	readCtx, cancel := context.WithTimeout(t.turnCtx, 5*time.Second)
	defer cancel()

	var execReq target.ExecRequest
	if strings.HasPrefix(planPath, "~/") {
		execReq = target.ExecRequest{
			Command: `cat "$HOME/"` + target.ShellQuote(strings.TrimPrefix(planPath, "~/")),
			Cwd:     t.req.Cwd,
			Shell:   true,
			Timeout: 5 * time.Second,
		}
	} else {
		execReq = target.ExecRequest{
			Command: "cat",
			Args:    []string{planPath},
			Cwd:     t.req.Cwd,
			Timeout: 5 * time.Second,
		}
	}
	res, err := t.execTarget.ExecOnce(readCtx, execReq)
	if err != nil || res == nil || res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

func (t *claudeActiveTurn) sendControlResponse(requestID string, inner map[string]any) error {
	frame := map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response":   inner,
		},
	}
	return t.writeJSONLine(frame)
}

func parseClaudeQuestions(input map[string]any) []protocol.QuestionItem {
	rawList, ok := input["questions"]
	if !ok {
		return nil
	}
	return NormalizeQuestionItems(rawList)
}

func (t *claudeActiveTurn) handleRateLimitEvent(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var info struct {
		Status        string  `json:"status"`
		RateLimitType string  `json:"rateLimitType"`
		Utilization   float64 `json:"utilization"`
		ResetsAt      any     `json:"resetsAt"`
		Message       string  `json:"message"`
		RetryAfterMS  *int64  `json:"retryAfterMs"`
		Windows       []struct {
			Type        string  `json:"type"`
			Name        string  `json:"name"`
			Utilization float64 `json:"utilization"`
			UsedPercent float64 `json:"usedPercent"`
			ResetsAt    any     `json:"resetsAt"`
			Status      string  `json:"status"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return
	}

	windows := make([]protocol.QuotaWindow, 0, 2)
	if len(info.Windows) > 0 {
		for _, w := range info.Windows {
			wid, label, mins := normalizeClaudeWindowType(firstNonEmpty(w.Type, w.Name))
			used := w.UsedPercent
			if used == 0 && w.Utilization > 0 {
				used = w.Utilization
				if used <= 1.0 {
					used *= 100.0
				}
			}
			used = clampPercent(used)
			windows = append(windows, protocol.QuotaWindow{
				ID:            wid,
				Label:         label,
				WindowMinutes: mins,
				UsedPercent:   used,
				LeftPercent:   clampPercent(100.0 - used),
				ResetsAt:      ParseResetTimestamp(w.ResetsAt),
				Status:        firstNonEmpty(w.Status, info.Status),
			})
		}
	} else if info.RateLimitType != "" || info.Utilization > 0 || info.Status != "" {
		wid, label, mins := normalizeClaudeWindowType(info.RateLimitType)
		used := info.Utilization
		if used > 0 && used <= 1.0 {
			used *= 100.0
		}
		used = clampPercent(used)
		windows = append(windows, protocol.QuotaWindow{
			ID:            wid,
			Label:         label,
			WindowMinutes: mins,
			UsedPercent:   used,
			LeftPercent:   clampPercent(100.0 - used),
			ResetsAt:      ParseResetTimestamp(info.ResetsAt),
			Status:        info.Status,
		})
	}

	if len(windows) == 0 && info.Message == "" {
		return
	}

	t.cb.emit(protocol.StreamEvent{
		Type:         "rate_limit_updated",
		TurnID:       t.req.TurnID,
		Provider:     "claude",
		TargetID:     t.req.TargetID,
		Windows:      windows,
		RetryAfterMS: info.RetryAfterMS,
		Message:      info.Message,
	})
}

func normalizeClaudeWindowType(raw string) (id, label string, mins *int) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "five") || lower == "5h" || strings.Contains(lower, "5_hour"):
		m := 300
		return "5h", "5h", &m
	case strings.Contains(lower, "seven") || lower == "7d" || strings.Contains(lower, "7_day") || strings.Contains(lower, "week"):
		m := 7 * 24 * 60
		return "7d", "7d", &m
	default:
		if lower == "" {
			m := 300
			return "5h", "5h", &m
		}
		return lower, raw, nil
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

func (t *claudeActiveTurn) handleResult(
	subtype string,
	isError bool,
	resultField any,
	errs []string,
	totalCostUSD *float64,
	rawUsage json.RawMessage,
	rawModelUsage json.RawMessage,
	stopReason string,
	userMsgUUIDs []string,
	queuedTurnCount int,
) {
	usage := parseClaudeResultUsage(rawModelUsage, rawUsage, totalCostUSD)

	type consumedSteer struct {
		id          string
		text        string
		attachments []protocol.TurnAttachment
	}
	var newlyConsumed []consumedSteer
	t.stateMu.Lock()
	if len(userMsgUUIDs) > 0 {
		for _, uid := range userMsgUUIDs {
			if st, ok := t.pendingSteers[uid]; ok && !st.cancelled {
				if !st.consumed {
					st.consumed = true
					newlyConsumed = append(newlyConsumed, consumedSteer{
						id:          st.steerID,
						text:        st.text,
						attachments: st.attachments,
					})
				}
				st.completed = true
			}
		}
	} else {
		for _, st := range t.pendingSteers {
			if !st.cancelled && st.consumed {
				st.completed = true
			}
		}
	}
	hasUnconsumedSteer := queuedTurnCount > 0 || t.hasPendingSteerLocked()
	hasActiveTasks := t.hasActiveBackgroundTasksLocked()

	t.sawResult = true
	t.cancelIdleCloseLocked()
	if stopReason != "" {
		t.stopReason = stopReason
	} else if subtype != "" && t.stopReason == "" {
		t.stopReason = subtype
	}
	if usage != nil {
		if usage.ReasoningTokens == 0 && t.thinkingTokens > 0 {
			usage.ReasoningTokens = t.thinkingTokens
		}
		t.outcomeUsage = usage
	}
	if isError {
		t.errCode = firstNonEmpty(subtype, "claude_error")
		switch {
		case len(errs) > 0:
			t.errMessage = strings.Join(errs, "; ")
		case resultField != nil:
			t.errMessage = fmt.Sprint(resultField)
		default:
			t.errMessage = "Claude turn failed"
		}
	}
	t.stateMu.Unlock()

	for _, item := range newlyConsumed {
		t.cb.emit(protocol.StreamEvent{
			Type:        "turn_steered",
			TurnID:      t.req.TurnID,
			SteerID:     item.id,
			Text:        item.text,
			SteerText:   item.text,
			Attachments: item.attachments,
			TS:          nowRFC3339(),
		})
	}

	if usage != nil {
		t.cb.emit(protocol.StreamEvent{
			Type:               "turn_usage",
			TurnID:             t.req.TurnID,
			Usage:              usage,
			InputTokens:        &usage.InputTokens,
			OutputTokens:       &usage.OutputTokens,
			CacheReadTokens:    &usage.CacheReadTokens,
			CacheWriteTokens:   &usage.CacheWriteTokens,
			ReasoningTokens:    &usage.ReasoningTokens,
			TotalTokens:        &usage.TotalTokens,
			CostUSD:            &usage.CostUSD,
			ContextUsedPercent: usage.ContextUsedPercent,
			ContextWindow:      usage.ContextWindow,
		})
	}

	// Only close stdin after all queued steers AND background tasks have finished (or on error/cancel).
	// When Claude Code launches background subagents or shells, it emits an intermediate `result`
	// while waiting for `<task-notification>` wakeups; closing stdin early breaks all subsequent
	// mid-turn steers and control_responses (AskUserQuestion, approvals, ExitPlanMode).
	if (!hasUnconsumedSteer && !hasActiveTasks) || isError {
		t.closeStdin()
	}
}

func parseClaudeResultUsage(rawModelUsage, rawUsage json.RawMessage, totalCostUSD *float64) *protocol.TurnUsage {
	var u protocol.TurnUsage
	hasAny := false

	if len(rawModelUsage) > 0 {
		var modelUsage map[string]struct {
			InputTokens              int64   `json:"inputTokens"`
			OutputTokens             int64   `json:"outputTokens"`
			CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
			CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
			CostUSD                  float64 `json:"costUSD"`
			ContextWindow            int     `json:"contextWindow"`
		}
		if json.Unmarshal(rawModelUsage, &modelUsage) == nil && len(modelUsage) > 0 {
			hasAny = true
			maxCtx := 0
			for _, mu := range modelUsage {
				u.InputTokens += mu.InputTokens
				u.OutputTokens += mu.OutputTokens
				u.CacheReadTokens += mu.CacheReadInputTokens
				u.CacheWriteTokens += mu.CacheCreationInputTokens
				u.CostUSD += mu.CostUSD
				if mu.ContextWindow > maxCtx {
					maxCtx = mu.ContextWindow
				}
			}
			if maxCtx > 0 {
				u.ContextWindow = &maxCtx
			}
		}
	}

	if len(rawUsage) > 0 {
		var flat struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			OutputTokensDetails      *struct {
				ThinkingTokens int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		}
		if json.Unmarshal(rawUsage, &flat) == nil {
			if !hasAny {
				hasAny = true
				u.InputTokens = flat.InputTokens
				u.OutputTokens = flat.OutputTokens
				u.CacheReadTokens = flat.CacheReadInputTokens
				u.CacheWriteTokens = flat.CacheCreationInputTokens
			}
			if flat.OutputTokensDetails != nil && flat.OutputTokensDetails.ThinkingTokens > 0 {
				hasAny = true
				u.ReasoningTokens = flat.OutputTokensDetails.ThinkingTokens
			}
		}
	}

	if totalCostUSD != nil && *totalCostUSD > 0 {
		hasAny = true
		u.CostUSD = *totalCostUSD
	}

	if !hasAny {
		return nil
	}

	u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	if u.ContextWindow != nil && *u.ContextWindow > 0 {
		ctxTokens := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
		pct := clampPercent(float64(ctxTokens) / float64(*u.ContextWindow) * 100.0)
		u.ContextUsedPercent = &pct
	}
	return &u
}
