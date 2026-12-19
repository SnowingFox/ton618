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

// CodexRunner executes turns over `codex app-server --listen stdio://` JSON-RPC 2.0
// with automatic fallback to `codex exec --json`.
type CodexRunner struct {
	pool             *WarmSessionPool
	handshakeTimeout time.Duration
}

// NewCodexRunner constructs a CodexRunner backed by an optional WarmSessionPool.
func NewCodexRunner(pool *WarmSessionPool) *CodexRunner {
	return &CodexRunner{
		pool:             pool,
		handshakeTimeout: 8 * time.Second,
	}
}

func (r *CodexRunner) ID() protocol.HarnessID {
	return protocol.HarnessCodex
}

func (r *CodexRunner) StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}

	turn, err := r.startAppServerTurn(ctx, execTarget, req, cb)
	if err == nil {
		return turn, nil
	}
	// If the caller's context was already cancelled, don't fall back.
	if ctx.Err() != nil {
		return nil, err
	}

	// Fallback transport: `codex exec --json`
	return r.startExecFallbackTurn(ctx, execTarget, req, cb)
}

func codexRouteProviderArgs(req TurnRequest) []string {
	if req.RouteKind != protocol.RouteKindMagpie && req.RouteKind != protocol.RouteKindBYOK && req.RouteKind != protocol.RouteKindOfficial {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.RouteMeta.BaseURL), "/")
	if baseURL == "" {
		return nil
	}
	if !strings.HasSuffix(baseURL, "/v1") {
		baseURL += "/v1"
	}
	return []string{
		"-c", `model_provider="galaxia_relay"`,
		"-c", `model_providers.galaxia_relay.name="galaxia_relay"`,
		"-c", fmt.Sprintf(`model_providers.galaxia_relay.base_url=%q`, baseURL),
		"-c", `model_providers.galaxia_relay.env_key="OPENAI_API_KEY"`,
		"-c", `model_providers.galaxia_relay.wire_api="responses"`,
	}
}

func codexEffectiveModelID(req TurnRequest) string {
	model := EffectiveModelID(req)
	if model == "" {
		return ""
	}
	// When using a custom relay / Magpie / BYOK provider, pass the provider model ID directly.
	if len(codexRouteProviderArgs(req)) > 0 {
		return model
	}
	// Native ChatGPT/Codex subscription only accepts OpenAI/Codex model slugs.
	lower := strings.ToLower(model)
	if strings.Contains(lower, "claude") ||
		strings.Contains(lower, "deepseek") ||
		strings.Contains(lower, "gemini") ||
		strings.Contains(lower, "glm") ||
		strings.Contains(lower, "qwen") ||
		strings.Contains(lower, "kimi") ||
		strings.Contains(lower, "grok") ||
		strings.HasPrefix(lower, "cursor/") {
		return ""
	}
	return model
}

func (r *CodexRunner) startAppServerTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	env := BuildRouteEnv(protocol.HarnessCodex, req)
	routeArgs := codexRouteProviderArgs(req)
	key := WarmSessionKey{
		Harness:   protocol.HarnessCodex,
		SessionID: strings.TrimSpace(req.ProviderSessionID),
		TargetID:  req.TargetID,
	}

	var conn *jsonRPCConn
	reused := false
	if r.pool != nil && key.SessionID != "" && len(routeArgs) == 0 {
		if warm, ok := r.pool.Acquire(key); ok {
			if existing, ok := warm.Handle.(*jsonRPCConn); ok && existing.Alive() {
				conn = existing
				reused = true
			} else {
				_ = warm.Close()
			}
		}
	}

	if conn == nil {
		// Use background context for the persistent child process so it can survive across turns in the warm pool.
		appArgs := append([]string{"app-server", "--listen", "stdio://", "--enable", "default_mode_request_user_input"}, routeArgs...)
		proc, err := execTarget.ExecStream(context.Background(), target.ExecRequest{
			Command: "codex",
			Args:    appArgs,
			Cwd:     req.Cwd,
			Env:     env,
		})
		if err != nil {
			return nil, fmt.Errorf("start codex app-server: %w", err)
		}
		conn = newJSONRPCConn(proc)

		initCtx, cancelInit := context.WithTimeout(ctx, r.handshakeTimeout)
		_, err = conn.Call(initCtx, "initialize", map[string]any{
			"clientInfo": map[string]any{
				"name":    "galaxia",
				"version": "0.3.0",
			},
			"capabilities": map[string]any{
				"experimentalApi": true,
			},
		})
		cancelInit()
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("codex app-server initialize: %w", err)
		}
		_ = conn.Notify("initialized", map[string]any{})
	}

	// Resolve Codex approval & sandbox policy from req.Mode + req.PermissionMode.
	normPerm := NormalizePermissionMode(req.PermissionMode)
	approvalPolicy := "on-request"
	sandboxType := "workspaceWrite"
	threadSandbox := ""
	if req.Mode == "plan" || req.ReadOnly {
		approvalPolicy = "on-request"
		sandboxType = "readOnly"
		threadSandbox = "read-only"
	} else {
		switch normPerm {
		case "bypassPermissions":
			approvalPolicy = "never"
			sandboxType = "dangerFullAccess"
			threadSandbox = "danger-full-access"
		default:
			approvalPolicy = "on-request"
			sandboxType = "workspaceWrite"
		}
	}

	// Start or resume thread.
	sessionID := strings.TrimSpace(req.ProviderSessionID)
	sessionFallback := false
	threadCtx, cancelThread := context.WithTimeout(ctx, r.handshakeTimeout)
	var threadRaw json.RawMessage
	var threadErr error
	if sessionID != "" {
		resumeParams := map[string]any{
			"threadId": sessionID,
			"cwd":      req.Cwd,
		}
		if req.SystemInstructions != "" {
			resumeParams["developerInstructions"] = req.SystemInstructions
		}
		threadRaw, threadErr = conn.Call(threadCtx, "thread/resume", resumeParams)
		if threadErr != nil {
			// Fall back to starting a fresh thread if resume failed; it gets the prior
			// conversation galaxia rendered, so nothing is lost (TON-141).
			sessionID = ""
			sessionFallback = true
		}
	}
	if sessionID == "" {
		startParams := map[string]any{
			"cwd":            req.Cwd,
			"approvalPolicy": approvalPolicy,
		}
		if model := codexEffectiveModelID(req); model != "" {
			startParams["model"] = model
		}
		if threadSandbox != "" {
			startParams["sandbox"] = threadSandbox
		}
		if req.SystemInstructions != "" {
			startParams["developerInstructions"] = req.SystemInstructions
		}
		threadRaw, threadErr = conn.Call(threadCtx, "thread/start", startParams)
	}
	cancelThread()
	if threadErr != nil {
		_ = conn.Close()
		if reused {
			// Retry once with a fresh app-server before falling back to codex exec.
			reqNoReuse := req
			return r.startFreshAppServerTurn(ctx, execTarget, reqNoReuse, cb)
		}
		return nil, fmt.Errorf("codex thread setup: %w", threadErr)
	}

	if parsedTID := extractCodexThreadID(threadRaw); parsedTID != "" {
		sessionID = parsedTID
	}
	if sessionID != "" {
		cb.sessionID(sessionID)
	}

	if sessionFallback {
		// The stored thread is gone: the fresh one starts with the prior conversation.
		req.Prompt, sessionFallback = resumeFallbackPrompt(req)
	}
	turnInput, cleanupImgs, err := buildCodexUserInput(req.Prompt, req.Attachments)
	if err != nil {
		conn.SetHandlers(nil, nil)
		_ = conn.Close()
		return nil, fmt.Errorf("build codex input: %w", err)
	}

	turnCtx, cancelTurn := context.WithCancel(ctx)
	active := &codexAppServerTurn{
		runner:          r,
		req:             req,
		cb:              cb,
		conn:            conn,
		sessionID:       sessionID,
		sessionFallback: sessionFallback,
		turnCtx:         turnCtx,
		cancelTurn:      cancelTurn,
		doneCh:          make(chan struct{}),
		turnCompleteCh:  make(chan struct{}),
		streamedAgents:  make(map[string]bool),
		toolNames:       make(map[string]string),
		toolInputs:      make(map[string]map[string]any),
		activeTasks:     make(map[string]*protocol.BackgroundTask),
		tempCleanups:    []func(){cleanupImgs},
	}

	conn.SetHandlers(active.handleNotification, active.handleServerRequest)

	turnParams := map[string]any{
		"threadId":       sessionID,
		"input":          turnInput,
		"cwd":            req.Cwd,
		"approvalPolicy": approvalPolicy,
		"sandboxPolicy":  codexSandboxPolicy(sandboxType, req.ExtraDirs),
	}
	resolvedModel := codexEffectiveModelID(req)
	if resolvedModel != "" {
		turnParams["model"] = resolvedModel
	} else {
		resolvedModel = extractCodexThreadModel(threadRaw)
	}
	if req.Effort != "" {
		turnParams["effort"] = string(req.Effort)
	}
	if req.FastMode {
		turnParams["serviceTier"] = "priority"
	}
	if resolvedModel != "" {
		collabMode := "default"
		if req.Mode == "plan" && !req.ReadOnly {
			collabMode = "plan"
		}
		var collabEffort any
		if req.Effort != "" {
			collabEffort = string(req.Effort)
		}
		turnParams["collaborationMode"] = map[string]any{
			"mode": collabMode,
			"settings": map[string]any{
				"model":                  resolvedModel,
				"reasoning_effort":       collabEffort,
				"developer_instructions": nil,
			},
		}
	}

	startTurnCtx, cancelStart := context.WithTimeout(turnCtx, r.handshakeTimeout)
	startRaw, err := conn.Call(startTurnCtx, "turn/start", turnParams)
	cancelStart()
	if err != nil && turnParams["collaborationMode"] != nil && isCodexCollabModeError(err) {
		delete(turnParams, "collaborationMode")
		retryCtx, cancelRetry := context.WithTimeout(turnCtx, r.handshakeTimeout)
		startRaw, err = conn.Call(retryCtx, "turn/start", turnParams)
		cancelRetry()
	}
	if err != nil {
		conn.SetHandlers(nil, nil)
		cancelTurn()
		active.cleanupTemps()
		_ = conn.Close()
		return nil, fmt.Errorf("codex turn/start: %w", err)
	}

	active.mu.Lock()
	active.codexTurnID = extractCodexTurnID(startRaw)
	active.mu.Unlock()

	go active.waitLoop()
	return active, nil
}

func buildCodexUserInput(text string, attachments []protocol.TurnAttachment) ([]map[string]any, func(), error) {
	promptText := FormatPromptWithFileAttachments(text, attachments)
	imgPaths, cleanup, err := WriteTempImageFiles(attachments)
	if err != nil {
		return nil, func() {}, err
	}
	items := make([]map[string]any, 0, len(imgPaths)+len(attachments)+1)
	if strings.TrimSpace(promptText) != "" || len(imgPaths) == 0 {
		items = append(items, map[string]any{"type": "text", "text": promptText})
	}
	for _, att := range attachments {
		if strings.ToLower(strings.TrimSpace(att.Kind)) == "skill" &&
			strings.TrimSpace(att.Name) != "" &&
			strings.TrimSpace(att.Path) != "" {
			items = append(items, map[string]any{
				"type": "skill",
				"name": strings.TrimSpace(att.Name),
				"path": strings.TrimSpace(att.Path),
			})
		}
	}
	for _, fp := range imgPaths {
		items = append(items, map[string]any{"type": "localImage", "path": fp})
	}
	return items, cleanup, nil
}

func (r *CodexRunner) startFreshAppServerTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	savedPool := r.pool
	tmp := &CodexRunner{pool: nil, handshakeTimeout: r.handshakeTimeout}
	turn, err := tmp.startAppServerTurn(ctx, execTarget, req, cb)
	if err == nil {
		if ct, ok := turn.(*codexAppServerTurn); ok {
			ct.runner = r
			_ = savedPool
		}
	}
	return turn, err
}

func extractCodexThreadID(raw json.RawMessage) string {
	var resp struct {
		ThreadID string `json:"threadId"`
		Thread   *struct {
			ID string `json:"id"`
		} `json:"thread"`
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	if resp.Thread != nil && resp.Thread.ID != "" {
		return resp.Thread.ID
	}
	return firstNonEmpty(resp.ThreadID, resp.ID)
}

func extractCodexThreadModel(raw json.RawMessage) string {
	var resp struct {
		Model  string `json:"model"`
		Thread *struct {
			Model string `json:"model"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	if resp.Model != "" {
		return strings.TrimSpace(resp.Model)
	}
	if resp.Thread != nil {
		return strings.TrimSpace(resp.Thread.Model)
	}
	return ""
}

func isCodexCollabModeError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "collaborationmode") ||
		strings.Contains(low, "experimentalapi") ||
		strings.Contains(low, "unknown field")
}

func extractCodexTurnID(raw json.RawMessage) string {
	var resp struct {
		TurnID string `json:"turnId"`
		Turn   *struct {
			ID string `json:"id"`
		} `json:"turn"`
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	if resp.Turn != nil && resp.Turn.ID != "" {
		return resp.Turn.ID
	}
	return firstNonEmpty(resp.TurnID, resp.ID)
}

type codexAppServerTurn struct {
	runner    *CodexRunner
	req       TurnRequest
	cb        Callbacks
	conn      *jsonRPCConn
	sessionID string
	// sessionFallback: req.ProviderSessionID could not be resumed (TON-141).
	sessionFallback bool
	codexTurnID     string
	turnCtx         context.Context
	cancelTurn      context.CancelFunc

	mu                 sync.Mutex
	finalText          strings.Builder
	activeThinkingID   string
	thinkingStart      time.Time
	thinkingBuf        strings.Builder
	thinkingTitle      string
	blockSeq           int
	streamedAgents     map[string]bool
	toolNames          map[string]string
	toolInputs         map[string]map[string]any
	activeTasks        map[string]*protocol.BackgroundTask
	usage              *protocol.TurnUsage
	usageRestored      *bool
	lastUsageAccum     protocol.UsageCounters
	stopReason         string
	errCode            string
	errMessage         string
	turnCompleted      bool
	cancelled          atomic.Bool
	completeSignalOnce sync.Once
	turnCompleteCh     chan struct{}
	tempCleanups       []func()

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *codexAppServerTurn) cleanupTemps() {
	t.mu.Lock()
	fns := t.tempCleanups
	t.tempCleanups = nil
	t.mu.Unlock()
	for _, fn := range fns {
		if fn != nil {
			fn()
		}
	}
}

func (t *codexAppServerTurn) signalComplete() {
	t.completeSignalOnce.Do(func() {
		close(t.turnCompleteCh)
	})
}

func (t *codexAppServerTurn) Steer(ctx context.Context, text string) error {
	_, err := t.SteerWithOptions(ctx, SteerInput{
		SteerID: uuid.NewString(),
		Text:    text,
	})
	return err
}

func (t *codexAppServerTurn) SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error) {
	if t.cancelled.Load() {
		return SteerReceipt{}, errors.New("turn cancelled")
	}
	steerID := strings.TrimSpace(input.SteerID)
	if steerID == "" {
		steerID = uuid.NewString()
	}
	items, cleanup, err := buildCodexUserInput(input.Text, input.Attachments)
	if err != nil {
		return SteerReceipt{}, err
	}
	t.mu.Lock()
	tid := t.codexTurnID
	sid := t.sessionID
	t.tempCleanups = append(t.tempCleanups, cleanup)
	t.mu.Unlock()

	params := map[string]any{
		"threadId":            sid,
		"clientUserMessageId": steerID,
		"input":               items,
	}
	if tid != "" {
		params["expectedTurnId"] = tid
	}
	if _, err := t.conn.Call(ctx, "turn/steer", params); err != nil {
		return SteerReceipt{}, err
	}
	t.cb.emit(protocol.StreamEvent{
		Type:        "turn_steered",
		TurnID:      t.req.TurnID,
		SteerID:     steerID,
		Text:        input.Text,
		SteerText:   input.Text,
		Attachments: input.Attachments,
		TS:          nowRFC3339(),
	})
	return SteerReceipt{
		SteerID: steerID,
		Status:  "delivered",
	}, nil
}

func (t *codexAppServerTurn) CancelSteer(_ context.Context, _ string) error {
	// Codex `turn/steer` injects immediately when the RPC returns.
	return ErrSteerAlreadyDelivered
}

func (t *codexAppServerTurn) Cancel(ctx context.Context) error {
	t.cancelled.Store(true)
	t.cancelTurn()

	t.mu.Lock()
	tid := t.codexTurnID
	sid := t.sessionID
	t.mu.Unlock()

	if t.conn.Alive() && sid != "" {
		intCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		params := map[string]any{"threadId": sid}
		if tid != "" {
			params["turnId"] = tid
		}
		_, _ = t.conn.Call(intCtx, "turn/interrupt", params)
		cancel()
	}

	// Wait bounded up to 5s for graceful turn completion, then force-kill process group.
	timer := time.NewTimer(target.DefaultGracePeriod)
	defer timer.Stop()
	select {
	case <-t.turnCompleteCh:
	case <-t.conn.Done():
	case <-timer.C:
		_ = t.conn.Close()
	case <-ctx.Done():
		_ = t.conn.Close()
	}
	return nil
}

func (t *codexAppServerTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, nil
}

func (t *codexAppServerTurn) waitLoop() {
	defer close(t.doneCh)
	defer t.cancelTurn()
	defer t.cleanupTemps()

	select {
	case <-t.turnCompleteCh:
	case <-t.conn.Done():
	case <-t.turnCtx.Done():
		_ = t.Cancel(context.Background())
	}

	t.closeThinkingIfOpen()
	t.conn.SetHandlers(nil, nil)

	t.mu.Lock()
	cancelled := t.cancelled.Load() || errors.Is(t.turnCtx.Err(), context.Canceled)
	out := &TurnOutcome{
		SessionID:          t.sessionID,
		StopReason:         t.stopReason,
		FinalText:          t.finalText.String(),
		Usage:              t.usage,
		ErrorCode:          t.errCode,
		ErrorMessage:       t.errMessage,
		Cancelled:          cancelled,
		SessionFallback:    t.sessionFallback,
		UserMessageID:      t.codexTurnID,
		AssistantMessageID: t.codexTurnID,
	}
	completed := t.turnCompleted
	t.mu.Unlock()

	if !cancelled && completed && out.ErrorMessage == "" && t.conn.Alive() && t.runner.pool != nil && t.sessionID != "" {
		t.runner.pool.Release(&WarmSession{
			Key: WarmSessionKey{
				Harness:   protocol.HarnessCodex,
				SessionID: t.sessionID,
				TargetID:  t.req.TargetID,
			},
			Process: t.conn.proc,
			Handle:  t.conn,
			AliveFn: t.conn.Alive,
			CloseFn: t.conn.Close,
		})
	} else {
		_ = t.conn.Close()
		if !cancelled && !completed && out.ErrorMessage == "" {
			out.ErrorCode = "codex_disconnected"
			if stderr := t.conn.Stderr(); stderr != "" {
				out.ErrorMessage = stderr
			} else {
				out.ErrorMessage = "codex app-server exited before turn/completed"
			}
		}
	}

	if out.ErrorMessage != "" && IsBypassPermissionsFailure(out.ErrorMessage+"\n"+t.conn.Stderr()) {
		out.ErrorCode = BypassPermissionsErrorCode
	}
	t.outcome = out
}

func (t *codexAppServerTurn) closeThinkingIfOpen() {
	t.mu.Lock()
	blkID := t.activeThinkingID
	if blkID == "" {
		t.mu.Unlock()
		return
	}
	dur := time.Since(t.thinkingStart).Milliseconds()
	title := t.thinkingTitle
	if title == "" {
		title = ExtractThinkingTitle(t.thinkingBuf.String())
	}
	t.activeThinkingID = ""
	t.thinkingBuf.Reset()
	t.thinkingTitle = ""
	t.mu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:       "thinking_done",
		TurnID:     t.req.TurnID,
		BlockID:    blkID,
		DurationMS: &dur,
		Title:      title,
	})
}

func (t *codexAppServerTurn) handleNotification(method string, params json.RawMessage) {
	switch method {
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var p struct {
			Delta  string `json:"delta"`
			Text   string `json:"text"`
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		delta := p.Delta
		if delta == "" {
			delta = p.Text
		}
		if delta == "" {
			return
		}
		t.mu.Lock()
		if t.activeThinkingID == "" {
			t.blockSeq++
			t.activeThinkingID = fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
			t.thinkingStart = time.Now()
		}
		t.thinkingBuf.WriteString(delta)
		if t.thinkingTitle == "" {
			t.thinkingTitle = ExtractThinkingTitle(t.thinkingBuf.String())
		}
		blkID, title := t.activeThinkingID, t.thinkingTitle
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:    "thinking_delta",
			TurnID:  t.req.TurnID,
			BlockID: blkID,
			Delta:   delta,
			Title:   title,
		})

	case "item/agentMessage/delta":
		var p struct {
			Delta  string `json:"delta"`
			Text   string `json:"text"`
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		delta := p.Delta
		if delta == "" {
			delta = p.Text
		}
		if delta == "" {
			return
		}
		t.closeThinkingIfOpen()

		t.mu.Lock()
		if p.ItemID != "" {
			t.streamedAgents[p.ItemID] = true
		}
		t.finalText.WriteString(delta)
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:   "text_delta",
			TurnID: t.req.TurnID,
			Delta:  delta,
		})

	case "item/started":
		t.handleItemStarted(params)

	case "item/commandExecution/outputDelta", "item/fileChange/outputDelta",
		"item/collabToolCall/outputDelta", "item/agentToolCall/outputDelta",
		"item/collabToolCall/delta", "item/agentToolCall/delta":
		var p struct {
			ItemID   string `json:"itemId"`
			CallID   string `json:"callId"`
			Delta    string `json:"delta"`
			Output   string `json:"output"`
			Activity string `json:"activity"`
			Status   string `json:"status"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		callID := firstNonEmpty(p.ItemID, p.CallID)
		delta := p.Delta
		if delta == "" {
			delta = p.Output
		}
		if callID == "" || (delta == "" && p.Activity == "" && p.Status == "") {
			return
		}
		t.mu.Lock()
		_, isTask := t.activeTasks[callID]
		t.mu.Unlock()
		if isTask {
			t.cb.emit(protocol.StreamEvent{
				Type:         "task_updated",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + callID,
				TaskID:       callID,
				CallID:       callID,
				Status:       string(mapBackgroundTaskStatus(p.Status, false)),
				LiveActivity: p.Activity,
				OutputDelta:  delta,
			})
			return
		}
		if delta == "" {
			return
		}
		t.cb.emit(protocol.StreamEvent{
			Type:        "tool_call_delta",
			TurnID:      t.req.TurnID,
			BlockID:     "tool-" + callID,
			CallID:      callID,
			OutputDelta: delta,
		})

	case "item/completed":
		t.handleItemCompleted(params)

	case "account/rateLimits/updated":
		t.handleRateLimitsUpdated(params)

	case "thread/tokenUsage/updated":
		t.handleTokenUsageUpdated(params)

	case "turn/completed":
		// No turn_waiting for Codex: the app-server turn ends here. Background exec items
		// (run_in_background / unified-exec terminals) never wake the model when they finish;
		// the model polls them in a later turn, so there is no "main agent idle, waiting on N
		// background tasks" phase to report. Items still open now are finalized by the
		// coordinator when the turn ends.
		var p struct {
			Status string `json:"status"`
			Turn   *struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Error  *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
				Usage *struct {
					InputTokens       int64 `json:"inputTokens"`
					OutputTokens      int64 `json:"outputTokens"`
					CachedInputTokens int64 `json:"cachedInputTokens"`
					ReasoningTokens   int64 `json:"reasoningOutputTokens"`
					TotalTokens       int64 `json:"totalTokens"`
				} `json:"usage"`
			} `json:"turn"`
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Usage *struct {
				InputTokens       int64 `json:"inputTokens"`
				OutputTokens      int64 `json:"outputTokens"`
				CachedInputTokens int64 `json:"cachedInputTokens"`
				ReasoningTokens   int64 `json:"reasoningOutputTokens"`
				TotalTokens       int64 `json:"totalTokens"`
			} `json:"usage"`
		}
		_ = json.Unmarshal(params, &p)
		status := p.Status
		errObj := p.Error
		usageObj := p.Usage
		if p.Turn != nil {
			if p.Turn.Status != "" {
				status = p.Turn.Status
			}
			if p.Turn.Error != nil {
				errObj = p.Turn.Error
			}
			if usageObj == nil && p.Turn.Usage != nil {
				usageObj = p.Turn.Usage
			}
		}

		var emitUsage *protocol.TurnUsage
		t.mu.Lock()
		if t.usage == nil && usageObj != nil && (usageObj.InputTokens > 0 || usageObj.OutputTokens > 0 || usageObj.TotalTokens > 0) {
			u := &protocol.TurnUsage{
				InputTokens:     usageObj.InputTokens,
				OutputTokens:    usageObj.OutputTokens,
				CacheReadTokens: usageObj.CachedInputTokens,
				ReasoningTokens: usageObj.ReasoningTokens,
				TotalTokens:     usageObj.TotalTokens,
			}
			if u.TotalTokens == 0 {
				u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.ReasoningTokens
			}
			t.usage = u
			emitUsage = u
		}
		t.turnCompleted = true
		t.stopReason = firstNonEmpty(status, "completed")
		if strings.EqualFold(status, "interrupted") || strings.EqualFold(status, "cancelled") {
			t.cancelled.Store(true)
		} else if strings.EqualFold(status, "failed") || errObj != nil {
			if errObj != nil {
				t.errCode = firstNonEmpty(errObj.Code, "codex_turn_failed")
				t.errMessage = firstNonEmpty(errObj.Message, "Codex turn failed")
			} else {
				t.errCode = "codex_turn_failed"
				t.errMessage = "Codex turn failed"
			}
		}
		t.mu.Unlock()

		if emitUsage != nil {
			t.cb.emit(protocol.StreamEvent{
				Type:            "turn_usage",
				TurnID:          t.req.TurnID,
				Usage:           emitUsage,
				InputTokens:     &emitUsage.InputTokens,
				OutputTokens:    &emitUsage.OutputTokens,
				CacheReadTokens: &emitUsage.CacheReadTokens,
				ReasoningTokens: &emitUsage.ReasoningTokens,
				TotalTokens:     &emitUsage.TotalTokens,
			})
		}
		t.signalComplete()

	case "error":
		var p struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			WillRetry bool   `json:"willRetry"`
		}
		if json.Unmarshal(params, &p) == nil && !p.WillRetry && p.Message != "" {
			t.mu.Lock()
			t.errCode = firstNonEmpty(p.Code, "codex_error")
			t.errMessage = p.Message
			t.mu.Unlock()
		}
	}
}

func (t *codexAppServerTurn) handleItemStarted(params json.RawMessage) {
	var p struct {
		Item struct {
			ID              string         `json:"id"`
			Type            string         `json:"type"`
			Command         any            `json:"command"`
			Cwd             string         `json:"cwd"`
			Server          string         `json:"server"`
			Tool            string         `json:"tool"`
			Arguments       map[string]any `json:"arguments"`
			Input           map[string]any `json:"input"`
			Query           string         `json:"query"`
			Changes         any            `json:"changes"`
			Title           string         `json:"title"`
			Name            string         `json:"name"`
			Description     string         `json:"description"`
			Prompt          string         `json:"prompt"`
			Role            string         `json:"role"`
			AgentType       string         `json:"agentType"`
			SubagentType    string         `json:"subagentType"`
			Model           string         `json:"model"`
			Background      bool           `json:"background"`
			RunInBackground bool           `json:"runInBackground"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil || p.Item.ID == "" {
		return
	}
	switch p.Item.Type {
	case "reasoning":
		t.mu.Lock()
		if t.activeThinkingID == "" {
			t.blockSeq++
			t.activeThinkingID = fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
			t.thinkingStart = time.Now()
		}
		t.mu.Unlock()
		return
	case "agentMessage", "userMessage":
		return
	}

	t.closeThinkingIfOpen()

	toolName, input := mapCodexToolItem(p.Item.Type, p.Item.Command, p.Item.Cwd, p.Item.Server, p.Item.Tool, p.Item.Arguments, p.Item.Input, p.Item.Query, p.Item.Changes)
	if p.Item.Description != "" && input["description"] == nil {
		input["description"] = p.Item.Description
	}
	if p.Item.Title != "" && input["title"] == nil {
		input["title"] = p.Item.Title
	}
	if p.Item.Name != "" && input["name"] == nil {
		input["name"] = p.Item.Name
	}
	if p.Item.Prompt != "" && input["prompt"] == nil {
		input["prompt"] = p.Item.Prompt
	}
	if p.Item.Role != "" && input["role"] == nil {
		input["role"] = p.Item.Role
	}
	if p.Item.AgentType != "" && input["agent_type"] == nil {
		input["agent_type"] = p.Item.AgentType
	}
	if p.Item.SubagentType != "" && input["subagent_type"] == nil {
		input["subagent_type"] = p.Item.SubagentType
	}
	if p.Item.Model != "" && input["model"] == nil {
		input["model"] = p.Item.Model
	}
	if p.Item.Background || p.Item.RunInBackground {
		input["run_in_background"] = true
	}

	t.mu.Lock()
	t.toolNames[p.Item.ID] = toolName
	t.toolInputs[p.Item.ID] = input
	t.mu.Unlock()

	if info := extractTaskToolInfo(toolName, input); info.IsTask {
		now := nowRFC3339()
		task := &protocol.BackgroundTask{
			ID:           p.Item.ID,
			TaskID:       p.Item.ID,
			ThreadID:     t.req.ThreadID,
			TurnID:       t.req.TurnID,
			CallID:       p.Item.ID,
			Kind:         info.Kind,
			Title:        info.Title,
			Role:         info.Role,
			Model:        info.Model,
			Harness:      protocol.HarnessCodex,
			Status:       protocol.BackgroundTaskRunning,
			LiveActivity: info.LiveActivity,
			Command:      info.Command,
			StartedAt:    now,
		}
		t.mu.Lock()
		t.activeTasks[p.Item.ID] = task
		snapshot := cloneBackgroundTask(task)
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:         "task_started",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + p.Item.ID,
			TaskID:       p.Item.ID,
			CallID:       p.Item.ID,
			Kind:         snapshot.Kind,
			Title:        snapshot.Title,
			Role:         snapshot.Role,
			Model:        snapshot.Model,
			Command:      snapshot.Command,
			Task:         snapshot,
			LiveActivity: info.LiveActivity,
			StartedAt:    now,
		})
		return
	}

	t.cb.emit(protocol.StreamEvent{
		Type:      "tool_call_started",
		TurnID:    t.req.TurnID,
		BlockID:   "tool-" + p.Item.ID,
		CallID:    p.Item.ID,
		ToolName:  toolName,
		Category:  NormalizeToolCategory(toolName),
		Input:     input,
		StartedAt: nowRFC3339(),
	})
}

func (t *codexAppServerTurn) handleItemCompleted(params json.RawMessage) {
	var p struct {
		Item struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			Text             string `json:"text"`
			Status           string `json:"status"`
			AggregatedOutput string `json:"aggregatedOutput"`
			Output           any    `json:"output"`
			Result           any    `json:"result"`
			Error            any    `json:"error"`
			ExitCode         *int   `json:"exitCode"`
			Changes          []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
				Diff string `json:"diff"`
			} `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}

	switch p.Item.Type {
	case "reasoning":
		t.closeThinkingIfOpen()
		return
	case "agentMessage":
		t.closeThinkingIfOpen()
		t.mu.Lock()
		alreadyStreamed := t.streamedAgents[p.Item.ID]
		if !alreadyStreamed && p.Item.Text != "" {
			t.finalText.WriteString(p.Item.Text)
		}
		t.mu.Unlock()
		if !alreadyStreamed && p.Item.Text != "" {
			t.cb.emit(protocol.StreamEvent{
				Type:   "text_delta",
				TurnID: t.req.TurnID,
				Delta:  p.Item.Text,
			})
		}
		return
	case "plan":
		t.closeThinkingIfOpen()
		md := strings.TrimSpace(p.Item.Text)
		if md != "" {
			planID := uuid.NewString()
			t.cb.emit(protocol.StreamEvent{
				Type:     "plan_proposed",
				TurnID:   t.req.TurnID,
				BlockID:  "plan-" + planID,
				PlanID:   planID,
				Title:    ExtractPlanTitle(md),
				Overview: ExtractPlanOverview(md),
				Markdown: md,
				Status:   planStatusFor(t.req),
			})
		}
		return
	case "userMessage":
		return
	}

	if p.Item.ID == "" {
		return
	}

	status := string(protocol.ToolCallCompleted)
	errMsg := ""
	switch strings.ToLower(p.Item.Status) {
	case "failed", "error":
		status = string(protocol.ToolCallError)
	case "declined", "denied":
		status = string(protocol.ToolCallDenied)
	case "cancelled", "interrupted":
		status = string(protocol.ToolCallCancelled)
	}
	if p.Item.ExitCode != nil && *p.Item.ExitCode != 0 && status == string(protocol.ToolCallCompleted) {
		status = string(protocol.ToolCallError)
	}
	if p.Item.Error != nil {
		errMsg = fmt.Sprint(p.Item.Error)
		if status == string(protocol.ToolCallCompleted) {
			status = string(protocol.ToolCallError)
		}
	}

	var output any = p.Item.AggregatedOutput
	if output == "" && p.Item.Output != nil {
		output = p.Item.Output
	}
	if output == "" && p.Item.Result != nil {
		output = p.Item.Result
	}

	t.mu.Lock()
	_, isTask := t.activeTasks[p.Item.ID]
	if isTask {
		delete(t.activeTasks, p.Item.ID)
	}
	t.mu.Unlock()

	if isTask {
		taskStatus := protocol.BackgroundTaskCompleted
		switch status {
		case string(protocol.ToolCallError):
			taskStatus = protocol.BackgroundTaskError
		case string(protocol.ToolCallDenied), string(protocol.ToolCallCancelled):
			taskStatus = protocol.BackgroundTaskStopped
		}
		outStr := stringifyTaskOutput(output)
		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + p.Item.ID,
			TaskID:      p.Item.ID,
			CallID:      p.Item.ID,
			Status:      string(taskStatus),
			Summary:     summarizeTaskOutput(outStr),
			Output:      outStr,
			Error:       errMsg,
			CompletedAt: nowRFC3339(),
		})
		return
	}

	var diffRaw json.RawMessage
	if len(p.Item.Changes) > 0 {
		summaries := make([]protocol.DiffFileSummary, 0, len(p.Item.Changes))
		for _, ch := range p.Item.Changes {
			st := protocol.DiffFileModified
			switch strings.ToLower(ch.Kind) {
			case "add", "added", "create":
				st = protocol.DiffFileAdded
			case "delete", "deleted", "remove":
				st = protocol.DiffFileDeleted
			}
			adds, dels := countPatchLines(ch.Diff)
			summaries = append(summaries, protocol.DiffFileSummary{
				Path:      ch.Path,
				Status:    st,
				Additions: adds,
				Deletions: dels,
				Patch:     ch.Diff,
			})
		}
		if len(summaries) == 1 {
			diffRaw, _ = json.Marshal(summaries[0])
		} else {
			diffRaw, _ = json.Marshal(summaries)
		}
	}

	t.cb.emit(protocol.StreamEvent{
		Type:        "tool_call_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "tool-" + p.Item.ID,
		CallID:      p.Item.ID,
		Status:      status,
		Output:      output,
		Error:       errMsg,
		CompletedAt: nowRFC3339(),
		Diff:        diffRaw,
	})
}

func countPatchLines(patch string) (adds, dels int) {
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			adds++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			dels++
		}
	}
	return adds, dels
}

func mapCodexToolItem(itemType string, command any, cwd, server, tool string, args, input map[string]any, query string, changes any) (string, map[string]any) {
	outInput := make(map[string]any)
	for k, v := range input {
		outInput[k] = v
	}
	for k, v := range args {
		outInput[k] = v
	}

	switch itemType {
	case "commandExecution", "command_execution":
		if command != nil {
			outInput["command"] = command
		}
		if cwd != "" {
			outInput["cwd"] = cwd
		}
		return "Bash", outInput
	case "fileChange", "file_change":
		if changes != nil {
			outInput["changes"] = changes
		}
		return "Edit", outInput
	case "mcpToolCall", "mcp_tool_call":
		name := tool
		if server != "" && tool != "" {
			name = "mcp__" + server + "__" + tool
		} else if name == "" {
			name = "mcp__tool"
		}
		return name, outInput
	case "webSearch", "web_search":
		if query != "" {
			outInput["query"] = query
		}
		return "WebSearch", outInput
	case "collabToolCall", "collab_tool_call", "agentToolCall", "agent_tool_call":
		if tool != "" && outInput["role"] == nil && outInput["agent_type"] == nil {
			outInput["role"] = tool
		}
		return "Agent", outInput
	default:
		if tool != "" {
			return tool, outInput
		}
		return itemType, outInput
	}
}

func (t *codexAppServerTurn) handleRateLimitsUpdated(params json.RawMessage) {
	var p struct {
		RateLimits struct {
			Primary *struct {
				UsedPercent        float64 `json:"usedPercent"`
				WindowDurationMins int     `json:"windowDurationMins"`
				ResetsAt           any     `json:"resetsAt"`
			} `json:"primary"`
			Secondary *struct {
				UsedPercent        float64 `json:"usedPercent"`
				WindowDurationMins int     `json:"windowDurationMins"`
				ResetsAt           any     `json:"resetsAt"`
			} `json:"secondary"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}

	windows := make([]protocol.QuotaWindow, 0, 2)
	if w := p.RateLimits.Primary; w != nil {
		used := clampPercent(w.UsedPercent)
		mins := w.WindowDurationMins
		if mins <= 0 {
			mins = 300
		}
		windows = append(windows, protocol.QuotaWindow{
			ID:            "5h",
			Label:         "5h",
			WindowMinutes: &mins,
			UsedPercent:   used,
			LeftPercent:   clampPercent(100.0 - used),
			ResetsAt:      ParseResetTimestamp(w.ResetsAt),
		})
	}
	if w := p.RateLimits.Secondary; w != nil {
		used := clampPercent(w.UsedPercent)
		mins := w.WindowDurationMins
		if mins <= 0 {
			mins = 7 * 24 * 60
		}
		windows = append(windows, protocol.QuotaWindow{
			ID:            "7d",
			Label:         "7d",
			WindowMinutes: &mins,
			UsedPercent:   used,
			LeftPercent:   clampPercent(100.0 - used),
			ResetsAt:      ParseResetTimestamp(w.ResetsAt),
		})
	}
	if len(windows) == 0 {
		return
	}

	t.cb.emit(protocol.StreamEvent{
		Type:     "rate_limit_updated",
		TurnID:   t.req.TurnID,
		Provider: "codex",
		TargetID: t.req.TargetID,
		Windows:  windows,
	})
}

func (t *codexAppServerTurn) handleTokenUsageUpdated(params json.RawMessage) {
	var p struct {
		TokenUsage struct {
			Total *struct {
				InputTokens           int64 `json:"inputTokens"`
				CachedInputTokens     int64 `json:"cachedInputTokens"`
				OutputTokens          int64 `json:"outputTokens"`
				ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
				TotalTokens           int64 `json:"totalTokens"`
			} `json:"total"`
			Last *struct {
				InputTokens           int64 `json:"inputTokens"`
				CachedInputTokens     int64 `json:"cachedInputTokens"`
				OutputTokens          int64 `json:"outputTokens"`
				ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
				TotalTokens           int64 `json:"totalTokens"`
			} `json:"last"`
			ModelContextWindow int `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	type rawUsage = struct {
		InputTokens           int64 `json:"inputTokens"`
		CachedInputTokens     int64 `json:"cachedInputTokens"`
		OutputTokens          int64 `json:"outputTokens"`
		ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
		TotalTokens           int64 `json:"totalTokens"`
	}
	counters := func(r *rawUsage) *protocol.UsageCounters {
		if r == nil {
			return nil
		}
		c := codexUsageCounters(r.InputTokens, r.CachedInputTokens, r.OutputTokens, r.ReasoningOutputTokens)
		return &c
	}
	total := counters((*rawUsage)(p.TokenUsage.Total))
	last := counters((*rawUsage)(p.TokenUsage.Last))
	if total == nil && last == nil {
		return
	}

	t.mu.Lock()
	sessionID := t.sessionID
	var turnCounters protocol.UsageCounters
	var snap *protocol.UsageSnapshot
	if total != nil {
		turnCounters = codexTurnCounters(t.req.UsageBaseline, sessionID, *total, last, &t.usageRestored)
		snap = codexUsageSnapshot(sessionID, *total)
	} else {
		// Only per-request usage: sum it over the turn.
		t.lastUsageAccum = addCounters(t.lastUsageAccum, *last)
		turnCounters = t.lastUsageAccum
	}
	t.mu.Unlock()

	u := openAITurnUsage(turnCounters)
	applyListPricing(u, t.req.RouteMeta.Pricing)
	if p.TokenUsage.ModelContextWindow > 0 {
		cw := p.TokenUsage.ModelContextWindow
		u.ContextWindow = &cw
		if last != nil {
			// The latest request's prompt (input already includes cached input), never the
			// turn's summed counters (TON-159).
			u.ContextUsedPercent, u.ContextUsedTokens = contextUsage(last.Input, cw)
		}
	}

	t.mu.Lock()
	t.usage = u
	t.mu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:               "turn_usage",
		TurnID:             t.req.TurnID,
		Usage:              u,
		InputTokens:        &u.InputTokens,
		OutputTokens:       &u.OutputTokens,
		CacheReadTokens:    &u.CacheReadTokens,
		ReasoningTokens:    &u.ReasoningTokens,
		TotalTokens:        &u.TotalTokens,
		ContextUsedPercent: u.ContextUsedPercent,
		ContextUsedTokens:  u.ContextUsedTokens,
		ContextWindow:      u.ContextWindow,
		UsageSnapshot:      snap,
	})
}

func (t *codexAppServerTurn) handleServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	switch {
	case strings.HasPrefix(method, "item/") && strings.HasSuffix(method, "/requestApproval"):
		var p struct {
			ItemID  string         `json:"itemId"`
			CallID  string         `json:"callId"`
			Reason  string         `json:"reason"`
			Command any            `json:"command"`
			Cwd     string         `json:"cwd"`
			Tool    string         `json:"tool"`
			Input   map[string]any `json:"input"`
		}
		_ = json.Unmarshal(params, &p)

		callID := firstNonEmpty(p.ItemID, p.CallID)
		toolName := p.Tool
		if toolName == "" {
			switch {
			case strings.Contains(method, "commandExecution"):
				toolName = "Bash"
			case strings.Contains(method, "fileChange"):
				toolName = "Edit"
			default:
				toolName = "Tool"
			}
		}
		input := p.Input
		if input == nil {
			input = map[string]any{}
		}
		if p.Command != nil {
			input["command"] = p.Command
		}
		if p.Cwd != "" {
			input["cwd"] = p.Cwd
		}

		mappedDecision := "decline"
		switch {
		case t.req.ReadOnly:
			// Read-only turn (side thread, TON-163): no write or escalation is ever approved.
		case t.req.Mode != "plan" && IsAutoApprovePermissionMode(t.req.PermissionMode):
			mappedDecision = "accept"
		case t.cb.OnApproval == nil:
			mappedDecision = "accept"
		default:
			decision, err := t.cb.OnApproval(t.turnCtx, ApprovalRequest{
				ApprovalID: uuid.NewString(),
				CallID:     callID,
				ToolName:   toolName,
				Reason:     NormalizeApprovalSummary(toolName, input, p.Reason),
				Input:      input,
			})
			if err == nil {
				switch decision {
				case string(protocol.ApprovalDecisionApprove):
					mappedDecision = "accept"
				case string(protocol.ApprovalDecisionApproveForSession):
					mappedDecision = "acceptForSession"
				default:
					mappedDecision = "decline"
				}
			}
		}
		_ = t.conn.Respond(id, map[string]any{"decision": mappedDecision}, nil)

	case method == "item/requestUserInput" || method == "item/tool/requestUserInput":
		items := NormalizeQuestionItems(params)

		if t.cb.OnQuestion == nil {
			_ = t.conn.Respond(id, BuildCodexUserInputResponse(items, nil, true), nil)
			return
		}
		answers, skipped, err := t.cb.OnQuestion(t.turnCtx, QuestionRequest{
			QuestionID: uuid.NewString(),
			Questions:  items,
		})
		_ = t.conn.Respond(id, BuildCodexUserInputResponse(items, answers, err != nil || skipped), nil)

	default:
		_ = t.conn.Respond(id, map[string]any{}, nil)
	}
}

// --- Fallback transport: `codex exec --json` ---

func (r *CodexRunner) startExecFallbackTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	args := []string{"exec"}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "resume", sid, "--json")
	} else {
		args = append(args, "--json")
	}
	args = append(args, codexRouteProviderArgs(req)...)
	normPerm := NormalizePermissionMode(req.PermissionMode)
	if req.Mode == "plan" || req.ReadOnly {
		args = append(args, "--sandbox", "read-only")
	} else if normPerm == "bypassPermissions" {
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	} else {
		args = append(args, "--sandbox", "workspace-write")
	}
	// The project's other folders (TON-194) are writable too; `codex exec resume` has no
	// --add-dir, so a resumed exec turn gets them from the brief only.
	if strings.TrimSpace(req.ProviderSessionID) == "" {
		for _, dir := range req.ExtraDirs {
			if dir = strings.TrimSpace(dir); dir != "" {
				args = append(args, "--add-dir", dir)
			}
		}
	}
	if model := codexEffectiveModelID(req); model != "" {
		args = append(args, "-m", model)
	}
	if req.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+string(req.Effort))
	}
	imgPaths, cleanupImgs, imgErr := WriteTempImageFiles(req.Attachments)
	if imgErr != nil {
		return nil, fmt.Errorf("prepare codex exec images: %w", imgErr)
	}
	for _, fp := range imgPaths {
		args = append(args, "-i", fp)
	}
	prompt := FormatPromptWithFileAttachments(req.Prompt, req.Attachments)
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		prompt = "<system_instructions>\n" + instr + "\n</system_instructions>\n\n" + prompt
	}
	// Long prompts (a carried-over conversation, TON-141) go on stdin: one argument is capped
	// at 128 KiB on Linux.
	viaStdin := len(prompt) > maxPromptArgBytes
	if viaStdin {
		args = append(args, "-")
	} else {
		args = append(args, prompt)
	}

	turnCtx, cancelCtx := context.WithCancel(ctx)
	proc, err := execTarget.ExecStream(turnCtx, target.ExecRequest{
		Command: "codex",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     BuildRouteEnv(protocol.HarnessCodex, req),
	})
	if err != nil {
		cancelCtx()
		cleanupImgs()
		return nil, fmt.Errorf("start codex exec fallback: %w", err)
	}
	if proc.Stdin != nil {
		if viaStdin {
			_, _ = io.WriteString(proc.Stdin, prompt)
		}
		_ = proc.Stdin.Close()
	}

	t := &codexExecTurn{
		req:         req,
		cb:          cb,
		proc:        proc,
		turnCtx:     turnCtx,
		cancelCtx:   cancelCtx,
		stderr:      newCappedBuffer(DefaultStderrCapBytes),
		doneCh:      make(chan struct{}),
		sessionID:   req.ProviderSessionID,
		started:     make(map[string]bool),
		cleanupImgs: cleanupImgs,
	}
	go func() {
		if proc.Stderr != nil {
			_, _ = io.Copy(t.stderr, proc.Stderr)
			_ = proc.Stderr.Close()
		}
	}()
	go t.run()
	return t, nil
}

type codexExecTurn struct {
	req       TurnRequest
	cb        Callbacks
	proc      *target.StreamProcess
	turnCtx   context.Context
	cancelCtx context.CancelFunc
	stderr    *cappedBuffer

	sessionID   string
	finalText   strings.Builder
	started     map[string]bool
	usage       *protocol.TurnUsage
	errCode     string
	errMessage  string
	cancelled   atomic.Bool
	cleanupImgs func()

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *codexExecTurn) Steer(_ context.Context, _ string) error {
	return errors.New("steer is not supported in codex exec fallback mode")
}

func (t *codexExecTurn) Cancel(_ context.Context) error {
	t.cancelled.Store(true)
	t.cancelCtx()
	return t.proc.Cancel()
}

func (t *codexExecTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, nil
}

func (t *codexExecTurn) run() {
	defer close(t.doneCh)
	defer t.cancelCtx()
	defer func() {
		if t.cleanupImgs != nil {
			t.cleanupImgs()
		}
	}()

	scanner := bufio.NewScanner(t.proc.Stdout)
	scanner.Buffer(make([]byte, InitialScannerBufferBytes), MaxScannerBufferBytes)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		t.parseLine(line)
	}
	if t.proc.Stdout != nil {
		_ = t.proc.Stdout.Close()
	}

	procErr := t.proc.Wait()
	cancelled := t.cancelled.Load() || errors.Is(t.turnCtx.Err(), context.Canceled)

	out := &TurnOutcome{
		SessionID:    t.sessionID,
		StopReason:   "completed",
		FinalText:    t.finalText.String(),
		Usage:        t.usage,
		ErrorCode:    t.errCode,
		ErrorMessage: t.errMessage,
		Cancelled:    cancelled,
	}
	if !cancelled && out.ErrorMessage == "" && procErr != nil {
		out.ErrorCode = "codex_exec_error"
		if stderr := t.stderr.String(); stderr != "" {
			out.ErrorMessage = stderr
		} else {
			out.ErrorMessage = procErr.Error()
		}
	}
	if out.ErrorMessage != "" && IsBypassPermissionsFailure(out.ErrorMessage+"\n"+t.stderr.String()) {
		out.ErrorCode = BypassPermissionsErrorCode
	}
	t.outcome = out
}

func (t *codexExecTurn) parseLine(line string) {
	var ev struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Message  string `json:"message"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
		Item *struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			Text             string `json:"text"`
			Command          string `json:"command"`
			AggregatedOutput string `json:"aggregated_output"`
			ExitCode         *int   `json:"exit_code"`
			Status           string `json:"status"`
			Changes          []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"changes"`
		} `json:"item"`
		Usage *struct {
			InputTokens           int64 `json:"input_tokens"`
			CachedInputTokens     int64 `json:"cached_input_tokens"`
			OutputTokens          int64 `json:"output_tokens"`
			ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return
	}

	switch ev.Type {
	case "thread.started":
		if ev.ThreadID != "" {
			t.sessionID = ev.ThreadID
			t.cb.sessionID(ev.ThreadID)
		}

	case "item.started":
		if ev.Item == nil || ev.Item.ID == "" {
			return
		}
		if ev.Item.Type == "command_execution" || ev.Item.Type == "file_change" || ev.Item.Type == "mcp_tool_call" {
			t.started[ev.Item.ID] = true
			toolName := "Tool"
			input := map[string]any{}
			switch ev.Item.Type {
			case "command_execution":
				toolName = "Bash"
				if ev.Item.Command != "" {
					input["command"] = ev.Item.Command
				}
			case "file_change":
				toolName = "Edit"
				if len(ev.Item.Changes) > 0 {
					input["changes"] = ev.Item.Changes
				}
			}
			t.cb.emit(protocol.StreamEvent{
				Type:      "tool_call_started",
				TurnID:    t.req.TurnID,
				BlockID:   "tool-" + ev.Item.ID,
				CallID:    ev.Item.ID,
				ToolName:  toolName,
				Category:  NormalizeToolCategory(toolName),
				Input:     input,
				StartedAt: nowRFC3339(),
			})
		}

	case "item.completed":
		if ev.Item == nil {
			return
		}
		switch ev.Item.Type {
		case "reasoning":
			if ev.Item.Text != "" {
				blkID := "thinking-" + t.req.TurnID + "-" + ev.Item.ID
				title := ExtractThinkingTitle(ev.Item.Text)
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   ev.Item.Text,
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
		case "agent_message":
			if ev.Item.Text != "" {
				t.finalText.WriteString(ev.Item.Text)
				t.cb.emit(protocol.StreamEvent{
					Type:   "text_delta",
					TurnID: t.req.TurnID,
					Delta:  ev.Item.Text,
				})
			}
		case "command_execution", "file_change", "mcp_tool_call":
			if !t.started[ev.Item.ID] {
				toolName := "Bash"
				if ev.Item.Type == "file_change" {
					toolName = "Edit"
				}
				t.cb.emit(protocol.StreamEvent{
					Type:      "tool_call_started",
					TurnID:    t.req.TurnID,
					BlockID:   "tool-" + ev.Item.ID,
					CallID:    ev.Item.ID,
					ToolName:  toolName,
					Category:  NormalizeToolCategory(toolName),
					Input:     map[string]any{"command": ev.Item.Command},
					StartedAt: nowRFC3339(),
				})
			}
			status := string(protocol.ToolCallCompleted)
			if ev.Item.ExitCode != nil && *ev.Item.ExitCode != 0 {
				status = string(protocol.ToolCallError)
			}
			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + ev.Item.ID,
				CallID:      ev.Item.ID,
				Status:      status,
				Output:      ev.Item.AggregatedOutput,
				CompletedAt: nowRFC3339(),
			})
		}

	case "turn.completed":
		if ev.Usage != nil {
			// Kept as this turn's usage: without per-request usage there is no way to tell a
			// carried-over running total from a fresh count, so no baseline is applied here.
			u := openAITurnUsage(codexUsageCounters(ev.Usage.InputTokens, ev.Usage.CachedInputTokens, ev.Usage.OutputTokens, ev.Usage.ReasoningOutputTokens))
			applyListPricing(u, t.req.RouteMeta.Pricing)
			t.usage = u
			t.cb.emit(protocol.StreamEvent{
				Type:            "turn_usage",
				TurnID:          t.req.TurnID,
				Usage:           u,
				InputTokens:     &u.InputTokens,
				OutputTokens:    &u.OutputTokens,
				CacheReadTokens: &u.CacheReadTokens,
				ReasoningTokens: &u.ReasoningTokens,
				TotalTokens:     &u.TotalTokens,
			})
		}

	case "turn.failed", "error":
		t.errCode = "codex_exec_failed"
		if ev.Error != nil && ev.Error.Message != "" {
			t.errMessage = ev.Error.Message
		} else if ev.Message != "" {
			t.errMessage = ev.Message
		} else {
			t.errMessage = "Codex turn failed"
		}
	}
}

// codexSandboxPolicy is the turn's sandbox policy; workspace-write also lists the project's other
// folders as writable roots (TON-194). Read-only and full access take no roots.
func codexSandboxPolicy(sandboxType string, extraDirs []string) map[string]any {
	policy := map[string]any{"type": sandboxType}
	if sandboxType != "workspaceWrite" {
		return policy
	}
	roots := make([]string, 0, len(extraDirs))
	for _, dir := range extraDirs {
		if dir = strings.TrimSpace(dir); strings.HasPrefix(dir, "/") {
			roots = append(roots, dir)
		}
	}
	if len(roots) > 0 {
		policy["writableRoots"] = roots
	}
	return policy
}
