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

// OpenCodeRunner executes turns via `opencode acp` JSON-RPC with fallback to `opencode run --format json --thinking`.
type OpenCodeRunner struct {
	pool             *WarmSessionPool
	handshakeTimeout time.Duration
}

// NewOpenCodeRunner constructs an OpenCodeRunner backed by an optional WarmSessionPool.
func NewOpenCodeRunner(pool *WarmSessionPool) *OpenCodeRunner {
	return &OpenCodeRunner{
		pool:             pool,
		handshakeTimeout: 8 * time.Second,
	}
}

func (r *OpenCodeRunner) ID() protocol.HarnessID {
	return protocol.HarnessOpenCode
}

func (r *OpenCodeRunner) StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}

	turn, err := r.startACPTurn(ctx, execTarget, req, cb)
	if err == nil {
		return turn, nil
	}
	if ctx.Err() != nil {
		return nil, err
	}

	return r.startRunFallbackTurn(ctx, execTarget, req, cb)
}

func (r *OpenCodeRunner) startACPTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	env := BuildRouteEnv(protocol.HarnessOpenCode, req)
	key := WarmSessionKey{
		Harness:   protocol.HarnessOpenCode,
		SessionID: strings.TrimSpace(req.ProviderSessionID),
		TargetID:  req.TargetID,
	}

	var conn *jsonRPCConn
	if r.pool != nil && key.SessionID != "" {
		if warm, ok := r.pool.Acquire(key); ok {
			if existing, ok := warm.Handle.(*jsonRPCConn); ok && existing.Alive() {
				conn = existing
			} else {
				_ = warm.Close()
			}
		}
	}

	if conn == nil {
		proc, err := execTarget.ExecStream(context.Background(), target.ExecRequest{
			Command: "opencode",
			Args:    []string{"acp"},
			Cwd:     req.Cwd,
			Env:     env,
		})
		if err != nil {
			return nil, fmt.Errorf("start opencode acp: %w", err)
		}
		conn = newJSONRPCConn(proc)

		initCtx, cancelInit := context.WithTimeout(ctx, r.handshakeTimeout)
		_, err = conn.Call(initCtx, "initialize", map[string]any{
			"protocolVersion": 1,
			"clientInfo": map[string]any{
				"name":    "galaxia",
				"version": "0.2.1",
			},
			"clientCapabilities": map[string]any{
				"elicitation": map[string]any{
					"form": map[string]any{},
				},
			},
		})
		cancelInit()
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("opencode acp initialize: %w", err)
		}
	}

	sessionID := strings.TrimSpace(req.ProviderSessionID)
	sessionFallback := false
	sessCtx, cancelSess := context.WithTimeout(ctx, r.handshakeTimeout)
	var sessRaw json.RawMessage
	var sessErr error
	if sessionID != "" {
		sessRaw, sessErr = conn.Call(sessCtx, "session/load", map[string]any{
			"sessionId":  sessionID,
			"cwd":        req.Cwd,
			"mcpServers": buildACPMCPServers(req.MCPServers),
		})
		if sessErr != nil {
			sessionID = ""
			sessionFallback = true
		}
	}
	if sessionID == "" {
		sessRaw, sessErr = conn.Call(sessCtx, "session/new", map[string]any{
			"cwd":        req.Cwd,
			"mcpServers": buildACPMCPServers(req.MCPServers),
		})
	}
	cancelSess()
	if sessErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("opencode acp session setup: %w", sessErr)
	}

	if sid := extractACPSessionID(sessRaw); sid != "" {
		sessionID = sid
	}
	if sessionID != "" {
		cb.sessionID(sessionID)
	}

	// Apply best-effort session configuration options (model, effort, agent: plan|build).
	cfgCtx, cancelCfg := context.WithTimeout(ctx, 4*time.Second)
	if model := EffectiveModelID(req); model != "" {
		_, _ = conn.Call(cfgCtx, "session/set_config_option", map[string]any{
			"sessionId": sessionID,
			"configId":  "model",
			"value":     model,
		})
	}
	if req.Effort != "" {
		_, _ = conn.Call(cfgCtx, "session/set_config_option", map[string]any{
			"sessionId": sessionID,
			"configId":  "effort",
			"value":     string(req.Effort),
		})
	}
	agentMode := "build"
	if req.Mode == "plan" || req.ReadOnly {
		agentMode = "plan"
	}
	_, _ = conn.Call(cfgCtx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  "agent",
		"value":     agentMode,
	})
	cancelCfg()

	turnCtx, cancelTurn := context.WithCancel(ctx)
	if sessionFallback {
		// The stored session is gone: the fresh one starts with the prior conversation (TON-141).
		req.Prompt, sessionFallback = resumeFallbackPrompt(req)
	}
	active := &openCodeACPTurn{
		runner:      r,
		req:         req,
		cb:          cb,
		conn:        conn,
		sessionID:   sessionID,
		turnCtx:     turnCtx,
		cancelTurn:  cancelTurn,
		doneCh:      make(chan struct{}),
		started:     make(map[string]bool),
		toolNames:   make(map[string]string),
		toolInputs:  make(map[string]map[string]any),
		activeTasks: make(map[string]*protocol.BackgroundTask),
	}
	active.sessionFallback = sessionFallback

	conn.SetHandlers(active.handleNotification, active.handleServerRequest)

	go active.runPrompt()
	return active, nil
}

func buildACPMCPServers(servers []protocol.MCPServer) []map[string]any {
	out := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		if !s.Enabled || strings.TrimSpace(s.Name) == "" {
			continue
		}
		entry := map[string]any{
			"name": s.Name,
		}
		if s.URL != "" {
			entry["type"] = s.Transport
			entry["url"] = s.URL
		} else {
			entry["command"] = s.Command
			entry["args"] = s.Args
		}
		out = append(out, entry)
	}
	return out
}

func extractACPSessionID(raw json.RawMessage) string {
	var resp struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"id"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	return firstNonEmpty(resp.SessionID, resp.ID)
}

type queuedOpenCodeSteer struct {
	steerID     string
	text        string
	attachments []protocol.TurnAttachment
	cancelled   bool
}

type openCodeACPTurn struct {
	runner     *OpenCodeRunner
	req        TurnRequest
	cb         Callbacks
	conn       *jsonRPCConn
	sessionID  string
	turnCtx    context.Context
	cancelTurn context.CancelFunc

	mu               sync.Mutex
	finalText        strings.Builder
	activeThinkingID string
	thinkingStart    time.Time
	thinkingBuf      strings.Builder
	thinkingTitle    string
	blockSeq         int
	started          map[string]bool
	toolNames        map[string]string
	toolInputs       map[string]map[string]any
	activeTasks      map[string]*protocol.BackgroundTask
	usage            *protocol.TurnUsage
	// ctxPercent / ctxTokens / ctxWindow: the latest ACP usage_update reading (TON-159).
	ctxPercent   *float64
	ctxTokens    *int64
	ctxWindow    int
	steers       []string
	queuedSteers []*queuedOpenCodeSteer
	cancelled    atomic.Bool
	// sessionFallback: req.ProviderSessionID could not be loaded (TON-141).
	sessionFallback bool

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *openCodeACPTurn) Steer(ctx context.Context, text string) error {
	_, err := t.SteerWithOptions(ctx, SteerInput{
		SteerID: uuid.NewString(),
		Text:    text,
	})
	return err
}

func (t *openCodeACPTurn) SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error) {
	if err := ctx.Err(); err != nil {
		return SteerReceipt{}, err
	}
	if t.cancelled.Load() {
		return SteerReceipt{}, errors.New("turn cancelled")
	}
	if !t.conn.Alive() {
		return SteerReceipt{}, errors.New("opencode acp connection closed")
	}
	if err := ValidateAttachments(input.Attachments); err != nil {
		return SteerReceipt{}, err
	}
	steerID := strings.TrimSpace(input.SteerID)
	if steerID == "" {
		steerID = uuid.NewString()
	}
	t.mu.Lock()
	t.steers = append(t.steers, input.Text)
	t.queuedSteers = append(t.queuedSteers, &queuedOpenCodeSteer{
		steerID:     steerID,
		text:        input.Text,
		attachments: input.Attachments,
	})
	t.mu.Unlock()
	return SteerReceipt{
		SteerID: steerID,
		Status:  "queued",
	}, nil
}

func (t *openCodeACPTurn) CancelSteer(_ context.Context, steerID string) error {
	steerID = strings.TrimSpace(steerID)
	if steerID == "" {
		return ErrSteerNotFound
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, s := range t.queuedSteers {
		if s.steerID == steerID {
			if s.cancelled {
				return nil
			}
			t.queuedSteers = append(t.queuedSteers[:i], t.queuedSteers[i+1:]...)
			return nil
		}
	}
	return ErrSteerAlreadyDelivered
}

func (t *openCodeACPTurn) popQueuedSteer() *queuedOpenCodeSteer {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.queuedSteers) > 0 {
		next := t.queuedSteers[0]
		t.queuedSteers = t.queuedSteers[1:]
		if !next.cancelled {
			return next
		}
	}
	return nil
}

func buildOpenCodeACPPrompt(text string, attachments []protocol.TurnAttachment) ([]map[string]any, error) {
	promptText := FormatPromptWithFileAttachments(text, attachments)
	images, err := ExtractImageAttachments(attachments)
	if err != nil {
		return nil, err
	}
	blocks := make([]map[string]any, 0, len(images)+1)
	if strings.TrimSpace(promptText) != "" || len(images) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": promptText})
	}
	for _, img := range images {
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"mimeType": img.MimeType,
			"data":     img.Base64,
		})
	}
	return blocks, nil
}

func (t *openCodeACPTurn) Cancel(ctx context.Context) error {
	t.cancelled.Store(true)
	t.cancelTurn()

	if t.conn.Alive() && t.sessionID != "" {
		_ = t.conn.Notify("session/cancel", map[string]any{
			"sessionId": t.sessionID,
		})
	}

	timer := time.NewTimer(target.DefaultGracePeriod)
	defer timer.Stop()
	select {
	case <-t.doneCh:
	case <-timer.C:
		_ = t.conn.Close()
	case <-ctx.Done():
		_ = t.conn.Close()
	}
	return nil
}

func (t *openCodeACPTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, nil
}

// runPrompt drives the turn. There is no turn_waiting signal for OpenCode: `session/prompt`
// only returns after the task tool's subagent sessions finish (they run synchronously inside
// the prompt), so the main agent is never idle while tracked background work is still running.
func (t *openCodeACPTurn) runPrompt() {
	defer close(t.doneCh)
	defer t.cancelTurn()

	promptText := t.req.Prompt
	if instr := strings.TrimSpace(t.req.SystemInstructions); instr != "" {
		promptText = "<system_instructions>\n" + instr + "\n</system_instructions>\n\n" + promptText
	}
	promptBlocks, err := buildOpenCodeACPPrompt(promptText, t.req.Attachments)
	var promptRes json.RawMessage
	if err == nil {
		promptRes, err = t.conn.Call(t.turnCtx, "session/prompt", map[string]any{
			"sessionId": t.sessionID,
			"prompt":    promptBlocks,
		})
	}

	// Drain any steers queued while the prompt ran, sending each as the next `session/prompt`.
	for err == nil && !t.cancelled.Load() && t.turnCtx.Err() == nil && t.conn.Alive() {
		next := t.popQueuedSteer()
		if next == nil {
			break
		}
		t.cb.emit(protocol.StreamEvent{
			Type:        "turn_steered",
			TurnID:      t.req.TurnID,
			SteerID:     next.steerID,
			Text:        next.text,
			SteerText:   next.text,
			Attachments: next.attachments,
			TS:          nowRFC3339(),
		})
		steerBlocks, bErr := buildOpenCodeACPPrompt(next.text, next.attachments)
		if bErr != nil {
			err = bErr
			break
		}
		promptRes, err = t.conn.Call(t.turnCtx, "session/prompt", map[string]any{
			"sessionId": t.sessionID,
			"prompt":    steerBlocks,
		})
	}

	t.closeThinkingIfOpen()
	t.conn.SetHandlers(nil, nil)

	cancelled := t.cancelled.Load() || errors.Is(t.turnCtx.Err(), context.Canceled)
	out := &TurnOutcome{
		SessionID:       t.sessionID,
		FinalText:       t.finalText.String(),
		Cancelled:       cancelled,
		SessionFallback: t.sessionFallback,
	}

	if err == nil && len(promptRes) > 0 {
		var res struct {
			StopReason string `json:"stopReason"`
			Usage      *struct {
				InputTokens      int64   `json:"inputTokens"`
				OutputTokens     int64   `json:"outputTokens"`
				CacheReadTokens  int64   `json:"cacheReadTokens"`
				CacheWriteTokens int64   `json:"cacheWriteTokens"`
				ReasoningTokens  int64   `json:"reasoningTokens"`
				TotalTokens      int64   `json:"totalTokens"`
				CostUSD          float64 `json:"costUsd"`
				InputSnake       int64   `json:"input_tokens"`
				OutputSnake      int64   `json:"output_tokens"`
				CacheReadSnake   int64   `json:"cache_read_tokens"`
				CacheWriteSnake  int64   `json:"cache_write_tokens"`
				ReasoningSnake   int64   `json:"reasoning_tokens"`
				TotalSnake       int64   `json:"total_tokens"`
				CostSnake        float64 `json:"cost_usd"`
			} `json:"usage"`
		}
		if json.Unmarshal(promptRes, &res) == nil {
			out.StopReason = firstNonEmpty(res.StopReason, "end_turn")
			if strings.EqualFold(res.StopReason, "cancelled") {
				out.Cancelled = true
			}
			if res.Usage != nil {
				inTok := res.Usage.InputTokens
				if inTok == 0 {
					inTok = res.Usage.InputSnake
				}
				outTok := res.Usage.OutputTokens
				if outTok == 0 {
					outTok = res.Usage.OutputSnake
				}
				cacheRead := res.Usage.CacheReadTokens
				if cacheRead == 0 {
					cacheRead = res.Usage.CacheReadSnake
				}
				cacheWrite := res.Usage.CacheWriteTokens
				if cacheWrite == 0 {
					cacheWrite = res.Usage.CacheWriteSnake
				}
				reasoning := res.Usage.ReasoningTokens
				if reasoning == 0 {
					reasoning = res.Usage.ReasoningSnake
				}
				total := res.Usage.TotalTokens
				if total == 0 {
					total = res.Usage.TotalSnake
				}
				cost := res.Usage.CostUSD
				if cost == 0 {
					cost = res.Usage.CostSnake
				}
				u := &protocol.TurnUsage{
					InputTokens:      inTok,
					OutputTokens:     outTok,
					CacheReadTokens:  cacheRead,
					CacheWriteTokens: cacheWrite,
					ReasoningTokens:  reasoning,
					TotalTokens:      total,
					CostUSD:          cost,
				}
				if u.TotalTokens == 0 {
					u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.ReasoningTokens
				}
				applyListPricing(u, t.req.RouteMeta.Pricing)
				if u.TotalTokens > 0 || u.CostUSD > 0 {
					t.mu.Lock()
					t.withContextLocked(u)
					t.usage = u
					t.mu.Unlock()
					out.Usage = u
					t.emitUsage(u)
				}
			}
		}
	}
	if out.Usage == nil {
		t.mu.Lock()
		out.Usage = t.usage
		t.mu.Unlock()
	}

	if err != nil && !out.Cancelled {
		out.ErrorCode = "opencode_acp_error"
		out.ErrorMessage = err.Error()
	}

	if !out.Cancelled && out.ErrorMessage == "" && t.conn.Alive() && t.runner.pool != nil && t.sessionID != "" {
		t.runner.pool.Release(&WarmSession{
			Key: WarmSessionKey{
				Harness:   protocol.HarnessOpenCode,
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
	}

	t.outcome = out
}

func (t *openCodeACPTurn) closeThinkingIfOpen() {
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

func (t *openCodeACPTurn) handleNotification(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate string `json:"sessionUpdate"`
			Type          string `json:"type"`
			ToolCallID    string `json:"toolCallId"`
			Title         string `json:"title"`
			ToolName      string `json:"toolName"`
			Kind          string `json:"kind"`
			Status        string `json:"status"`
			Content       any    `json:"content"`
			Markdown      string `json:"markdown"`
			Plan          string `json:"plan"`
			RawInput      any    `json:"rawInput"`
			RawOutput     any    `json:"rawOutput"`
			Usage         *struct {
				InputTokens      int64   `json:"inputTokens"`
				OutputTokens     int64   `json:"outputTokens"`
				CacheReadTokens  int64   `json:"cacheReadTokens"`
				CacheWriteTokens int64   `json:"cacheWriteTokens"`
				ReasoningTokens  int64   `json:"reasoningTokens"`
				TotalTokens      int64   `json:"totalTokens"`
				CostUSD          float64 `json:"costUsd"`
			} `json:"usage"`
			// ACP usage_update: tokens in the context window after the latest step, and the
			// window size.
			Used *int64 `json:"used"`
			Size *int64 `json:"size"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}

	kind := firstNonEmpty(p.Update.SessionUpdate, p.Update.Type)
	switch kind {
	case "agent_thought_chunk":
		text := extractACPContentText(p.Update.Content)
		if text == "" {
			return
		}
		t.mu.Lock()
		if t.activeThinkingID == "" {
			t.blockSeq++
			t.activeThinkingID = fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
			t.thinkingStart = time.Now()
		}
		t.thinkingBuf.WriteString(text)
		if t.thinkingTitle == "" {
			t.thinkingTitle = ExtractThinkingTitle(t.thinkingBuf.String())
		}
		blkID, title := t.activeThinkingID, t.thinkingTitle
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:    "thinking_delta",
			TurnID:  t.req.TurnID,
			BlockID: blkID,
			Delta:   text,
			Title:   title,
		})

	case "agent_message_chunk":
		text := extractACPContentText(p.Update.Content)
		if text == "" {
			return
		}
		t.closeThinkingIfOpen()

		t.mu.Lock()
		t.finalText.WriteString(text)
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:   "text_delta",
			TurnID: t.req.TurnID,
			Delta:  text,
		})

	case "tool_call":
		t.closeThinkingIfOpen()
		callID := p.Update.ToolCallID
		if callID == "" {
			callID = uuid.NewString()
		}
		toolName := firstNonEmpty(p.Update.ToolName, p.Update.Title, p.Update.Kind, "Tool")
		input := toMapAny(p.Update.RawInput)

		t.mu.Lock()
		t.started[callID] = true
		t.toolNames[callID] = toolName
		t.toolInputs[callID] = input
		t.mu.Unlock()

		taskInfo := extractTaskToolInfo(toolName, input)
		if !taskInfo.IsTask && p.Update.Kind != "" {
			taskInfo = extractTaskToolInfo(p.Update.Kind, input)
		}
		if taskInfo.IsTask {
			title := taskInfo.Title
			if p.Update.Title != "" && !strings.EqualFold(p.Update.Title, toolName) && (title == "" || isGenericTaskTitle(title)) {
				title = p.Update.Title
			}
			now := nowRFC3339()
			task := &protocol.BackgroundTask{
				ID:           callID,
				TaskID:       callID,
				ThreadID:     t.req.ThreadID,
				TurnID:       t.req.TurnID,
				CallID:       callID,
				Kind:         taskInfo.Kind,
				Title:        title,
				Role:         taskInfo.Role,
				Model:        taskInfo.Model,
				Harness:      protocol.HarnessOpenCode,
				Status:       protocol.BackgroundTaskRunning,
				LiveActivity: taskInfo.LiveActivity,
				Command:      taskInfo.Command,
				StartedAt:    now,
			}
			t.mu.Lock()
			t.activeTasks[callID] = task
			snapshot := cloneBackgroundTask(task)
			t.mu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:         "task_started",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + callID,
				TaskID:       callID,
				CallID:       callID,
				Kind:         snapshot.Kind,
				Title:        snapshot.Title,
				Role:         snapshot.Role,
				Model:        snapshot.Model,
				Command:      snapshot.Command,
				Task:         snapshot,
				LiveActivity: taskInfo.LiveActivity,
				StartedAt:    now,
			})
			return
		}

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

	case "tool_call_update":
		callID := p.Update.ToolCallID
		if callID == "" {
			return
		}
		t.mu.Lock()
		wasStarted := t.started[callID]
		toolName := t.toolNames[callID]
		if toolName == "" {
			toolName = firstNonEmpty(p.Update.ToolName, p.Update.Title, p.Update.Kind, "Tool")
			t.toolNames[callID] = toolName
		}
		input := toMapAny(p.Update.RawInput)
		if len(input) > 0 {
			t.toolInputs[callID] = input
		} else {
			input = t.toolInputs[callID]
		}
		t.started[callID] = true
		_, isTask := t.activeTasks[callID]
		t.mu.Unlock()

		if !wasStarted {
			taskInfo := extractTaskToolInfo(toolName, input)
			if !taskInfo.IsTask && p.Update.Kind != "" {
				taskInfo = extractTaskToolInfo(p.Update.Kind, input)
			}
			if taskInfo.IsTask {
				isTask = true
				now := nowRFC3339()
				task := &protocol.BackgroundTask{
					ID:           callID,
					TaskID:       callID,
					ThreadID:     t.req.ThreadID,
					TurnID:       t.req.TurnID,
					CallID:       callID,
					Kind:         taskInfo.Kind,
					Title:        firstNonEmpty(taskInfo.Title, p.Update.Title),
					Role:         taskInfo.Role,
					Model:        taskInfo.Model,
					Harness:      protocol.HarnessOpenCode,
					Status:       protocol.BackgroundTaskRunning,
					LiveActivity: taskInfo.LiveActivity,
					Command:      taskInfo.Command,
					StartedAt:    now,
				}
				t.mu.Lock()
				t.activeTasks[callID] = task
				snapshot := cloneBackgroundTask(task)
				t.mu.Unlock()

				t.cb.emit(protocol.StreamEvent{
					Type:         "task_started",
					TurnID:       t.req.TurnID,
					BlockID:      "task-" + callID,
					TaskID:       callID,
					CallID:       callID,
					Kind:         snapshot.Kind,
					Title:        snapshot.Title,
					Role:         snapshot.Role,
					Model:        snapshot.Model,
					Command:      snapshot.Command,
					Task:         snapshot,
					LiveActivity: taskInfo.LiveActivity,
					StartedAt:    now,
				})
			} else {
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
		}

		status := strings.ToLower(strings.TrimSpace(p.Update.Status))
		output := p.Update.RawOutput
		if output == nil {
			if txt := extractACPContentText(p.Update.Content); txt != "" {
				output = txt
			}
		}

		if isTask {
			outStr := stringifyTaskOutput(output)
			switch status {
			case "completed", "done", "failed", "error", "denied", "cancelled", "stopped":
				t.mu.Lock()
				delete(t.activeTasks, callID)
				t.mu.Unlock()

				mapped := mapBackgroundTaskStatus(status, false)
				if mapped == "" {
					mapped = protocol.BackgroundTaskCompleted
				}
				errStr := ""
				if mapped == protocol.BackgroundTaskError {
					errStr = outStr
				}
				t.cb.emit(protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      t.req.TurnID,
					BlockID:     "task-" + callID,
					TaskID:      callID,
					CallID:      callID,
					Status:      string(mapped),
					Summary:     summarizeTaskOutput(outStr),
					Output:      outStr,
					Error:       errStr,
					CompletedAt: nowRFC3339(),
				})
			default:
				liveAct := ""
				if p.Update.Title != "" && !strings.EqualFold(p.Update.Title, toolName) {
					liveAct = p.Update.Title
				}
				if outStr != "" || liveAct != "" || status != "" {
					t.cb.emit(protocol.StreamEvent{
						Type:         "task_updated",
						TurnID:       t.req.TurnID,
						BlockID:      "task-" + callID,
						TaskID:       callID,
						CallID:       callID,
						Status:       string(mapBackgroundTaskStatus(status, false)),
						LiveActivity: liveAct,
						OutputDelta:  outStr,
					})
				}
			}
			return
		}

		switch status {
		case "completed", "done", "failed", "error", "denied", "cancelled":
			mapped := string(protocol.ToolCallCompleted)
			errStr := ""
			switch status {
			case "failed", "error":
				mapped = string(protocol.ToolCallError)
				if output != nil {
					errStr = fmt.Sprint(output)
				}
			case "denied":
				mapped = string(protocol.ToolCallDenied)
			case "cancelled":
				mapped = string(protocol.ToolCallCancelled)
			}
			var diffRaw json.RawMessage
			if mapped == string(protocol.ToolCallCompleted) {
				diffRaw = BuildEditToolDiff(toolName, input)
			}
			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + callID,
				CallID:      callID,
				Status:      mapped,
				Output:      output,
				Error:       errStr,
				CompletedAt: nowRFC3339(),
				Diff:        diffRaw,
			})
		default:
			if output != nil || len(input) > 0 {
				var outDelta string
				if s, ok := output.(string); ok {
					outDelta = s
				}
				t.cb.emit(protocol.StreamEvent{
					Type:        "tool_call_delta",
					TurnID:      t.req.TurnID,
					BlockID:     "tool-" + callID,
					CallID:      callID,
					Input:       input,
					OutputDelta: outDelta,
				})
			}
		}

	case "plan", "plan_proposed":
		t.closeThinkingIfOpen()
		md := firstNonEmpty(p.Update.Markdown, p.Update.Plan, extractACPContentText(p.Update.Content))
		if md != "" {
			planID := uuid.NewString()
			t.cb.emit(protocol.StreamEvent{
				Type:     "plan_proposed",
				TurnID:   t.req.TurnID,
				BlockID:  "plan-" + planID,
				PlanID:   planID,
				Title:    firstNonEmpty(p.Update.Title, ExtractPlanTitle(md)),
				Overview: ExtractPlanOverview(md),
				Markdown: md,
				Status:   planStatusFor(t.req),
			})
		}

	case "usage", "token_usage", "usage_update":
		if p.Update.Used != nil && p.Update.Size != nil {
			t.noteContextUsage(*p.Update.Used, int(*p.Update.Size))
		}
		if p.Update.Usage != nil {
			u := &protocol.TurnUsage{
				InputTokens:      p.Update.Usage.InputTokens,
				OutputTokens:     p.Update.Usage.OutputTokens,
				CacheReadTokens:  p.Update.Usage.CacheReadTokens,
				CacheWriteTokens: p.Update.Usage.CacheWriteTokens,
				ReasoningTokens:  p.Update.Usage.ReasoningTokens,
				TotalTokens:      p.Update.Usage.TotalTokens,
				CostUSD:          p.Update.Usage.CostUSD,
			}
			if u.TotalTokens == 0 {
				u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.ReasoningTokens
			}
			applyListPricing(u, t.req.RouteMeta.Pricing)
			t.mu.Lock()
			t.withContextLocked(u)
			t.usage = u
			t.mu.Unlock()
			t.emitUsage(u)
		}
	}
}

// noteContextUsage records how full the context window is after the latest step (ACP
// usage_update used/size) and re-emits the turn's usage with it, so the context estimate follows
// the latest prompt instead of the turn's summed counters (TON-159).
func (t *openCodeACPTurn) noteContextUsage(used int64, window int) {
	pct, tok := contextUsage(used, window)
	if pct == nil {
		return
	}
	t.mu.Lock()
	t.ctxPercent, t.ctxTokens, t.ctxWindow = pct, tok, window
	var u *protocol.TurnUsage
	if t.usage != nil {
		cp := *t.usage
		t.withContextLocked(&cp)
		t.usage = &cp
		u = &cp
	}
	t.mu.Unlock()
	if u != nil {
		t.emitUsage(u)
	}
}

// withContextLocked copies the latest context-window reading onto u (t.mu held).
func (t *openCodeACPTurn) withContextLocked(u *protocol.TurnUsage) {
	if t.ctxPercent == nil {
		return
	}
	pct, tok, w := *t.ctxPercent, *t.ctxTokens, t.ctxWindow
	u.ContextUsedPercent, u.ContextUsedTokens, u.ContextWindow = &pct, &tok, &w
}

func (t *openCodeACPTurn) emitUsage(u *protocol.TurnUsage) {
	t.cb.emit(protocol.StreamEvent{
		Type:               "turn_usage",
		TurnID:             t.req.TurnID,
		Usage:              u,
		InputTokens:        &u.InputTokens,
		OutputTokens:       &u.OutputTokens,
		CacheReadTokens:    &u.CacheReadTokens,
		CacheWriteTokens:   &u.CacheWriteTokens,
		ReasoningTokens:    &u.ReasoningTokens,
		TotalTokens:        &u.TotalTokens,
		CostUSD:            &u.CostUSD,
		ContextUsedPercent: u.ContextUsedPercent,
		ContextUsedTokens:  u.ContextUsedTokens,
		ContextWindow:      u.ContextWindow,
	})
}

func (t *openCodeACPTurn) handleServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "elicitation/create":
		form, items, ok := ParseACPElicitationForm(params)
		if !ok || len(items) == 0 || t.cb.OnQuestion == nil {
			_ = t.conn.Respond(id, map[string]any{"action": "decline"}, nil)
			return
		}
		answers, skipped, err := t.cb.OnQuestion(t.turnCtx, QuestionRequest{
			QuestionID: uuid.NewString(),
			Questions:  items,
		})
		cancelled := err != nil || t.cancelled.Load() || t.turnCtx.Err() != nil
		_ = t.conn.Respond(id, BuildACPElicitationResponse(form, answers, skipped, cancelled), nil)
		return

	case "session/request_user_input", "question.asked", "session/ask_user":
		items := NormalizeQuestionItems(params)
		if t.cb.OnQuestion == nil {
			_ = t.conn.Respond(id, map[string]any{"answers": map[string]any{}, "skipped": true}, nil)
			return
		}
		answers, skipped, err := t.cb.OnQuestion(t.turnCtx, QuestionRequest{
			QuestionID: uuid.NewString(),
			Questions:  items,
		})
		if err != nil || skipped {
			_ = t.conn.Respond(id, map[string]any{"answers": map[string]any{}, "skipped": true}, nil)
			return
		}
		respAnswers := make(map[string]any, len(answers))
		for k, vals := range answers {
			respAnswers[k] = vals
		}
		_ = t.conn.Respond(id, map[string]any{
			"answers": respAnswers,
			"skipped": false,
		}, nil)
		return

	case "session/request_permission":
		var p struct {
			ToolCall struct {
				ToolCallID string `json:"toolCallId"`
				Title      string `json:"title"`
				ToolName   string `json:"toolName"`
				Kind       string `json:"kind"`
				RawInput   any    `json:"rawInput"`
			} `json:"toolCall"`
			Reason  string `json:"reason"`
			Options []struct {
				OptionID string `json:"optionId"`
				Name     string `json:"name"`
				Kind     string `json:"kind"` // "allow_once" | "allow_always" | "reject_once" | "reject_always"
			} `json:"options"`
		}
		_ = json.Unmarshal(params, &p)

		toolName := firstNonEmpty(p.ToolCall.ToolName, p.ToolCall.Title, p.ToolCall.Kind, "Tool")
		input := toMapAny(p.ToolCall.RawInput)

		decision := string(protocol.ApprovalDecisionApprove)
		switch {
		case t.req.ReadOnly:
			// Read-only turn (side thread, TON-163): refuse every permission request.
			decision = string(protocol.ApprovalDecisionDeny)
		case t.req.Mode != "plan" && IsAutoApprovePermissionMode(t.req.PermissionMode):
			decision = string(protocol.ApprovalDecisionApproveForSession)
		case t.cb.OnApproval != nil:
			var err error
			decision, err = t.cb.OnApproval(t.turnCtx, ApprovalRequest{
				ApprovalID: uuid.NewString(),
				CallID:     p.ToolCall.ToolCallID,
				ToolName:   toolName,
				Reason:     NormalizeApprovalSummary(toolName, input, firstNonEmpty(p.Reason, p.ToolCall.Title)),
				Input:      input,
			})
			if err != nil {
				decision = string(protocol.ApprovalDecisionDeny)
			}
		}

		wantKind := "reject_once"
		switch decision {
		case string(protocol.ApprovalDecisionApprove):
			wantKind = "allow_once"
		case string(protocol.ApprovalDecisionApproveForSession):
			wantKind = "allow_always"
		}

		chosenOptionID := wantKind
		for _, opt := range p.Options {
			if strings.EqualFold(opt.Kind, wantKind) && opt.OptionID != "" {
				chosenOptionID = opt.OptionID
				break
			}
		}
		if chosenOptionID == wantKind && wantKind == "allow_always" {
			for _, opt := range p.Options {
				if strings.EqualFold(opt.Kind, "allow_once") && opt.OptionID != "" {
					chosenOptionID = opt.OptionID
					break
				}
			}
		}

		_ = t.conn.Respond(id, map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": chosenOptionID,
			},
		}, nil)

	default:
		_ = t.conn.Respond(id, map[string]any{}, nil)
	}
}

func extractACPContentText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case map[string]any:
		if txt, ok := c["text"].(string); ok {
			return txt
		}
	case []any:
		var sb strings.Builder
		for _, item := range c {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok {
					sb.WriteString(txt)
				}
			}
		}
		return sb.String()
	}
	return ""
}

func toMapAny(v any) map[string]any {
	if v == nil {
		return map[string]any{}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"value": v}
}

// --- Fallback transport: `opencode run --format json --thinking` ---

func (r *OpenCodeRunner) startRunFallbackTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	args := []string{"run", "--format", "json", "--thinking"}
	if req.Mode != "plan" && !req.ReadOnly && IsAutoApprovePermissionMode(req.PermissionMode) {
		args = append(args, "--auto")
	}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--session", sid)
	}
	if model := EffectiveModelID(req); model != "" {
		if req.Effort != "" && !strings.Contains(model, "#") {
			model = model + "#" + string(req.Effort)
		}
		args = append(args, "--model", model)
	}
	agent := "build"
	if req.Mode == "plan" || req.ReadOnly {
		agent = "plan"
	}
	imgPaths, cleanupImgs, imgErr := WriteTempImageFiles(req.Attachments)
	if imgErr != nil {
		return nil, fmt.Errorf("prepare opencode images: %w", imgErr)
	}
	for _, fp := range imgPaths {
		args = append(args, "-f", fp)
	}
	prompt := FormatPromptWithFileAttachments(req.Prompt, req.Attachments)
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		prompt = "<system_instructions>\n" + instr + "\n</system_instructions>\n\n" + prompt
	}
	args = append(args, "--agent", agent)
	er := openCodeRunRequest(args, prompt)
	er.Cwd = req.Cwd
	er.Env = BuildRouteEnv(protocol.HarnessOpenCode, req)
	// Streams take stdin through proc.Stdin, written below.
	stdinData := er.Stdin
	er.Stdin = nil

	turnCtx, cancelCtx := context.WithCancel(ctx)
	proc, err := execTarget.ExecStream(turnCtx, er)
	if err != nil {
		cancelCtx()
		cleanupImgs()
		return nil, fmt.Errorf("start opencode run fallback: %w", err)
	}
	if proc.Stdin != nil {
		if len(stdinData) > 0 {
			_, _ = proc.Stdin.Write(stdinData)
		}
		_ = proc.Stdin.Close()
	}

	t := &openCodeRunTurn{
		req:         req,
		cb:          cb,
		proc:        proc,
		turnCtx:     turnCtx,
		cancelCtx:   cancelCtx,
		stderr:      newCappedBuffer(DefaultStderrCapBytes),
		doneCh:      make(chan struct{}),
		sessionID:   req.ProviderSessionID,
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

type openCodeRunTurn struct {
	req       TurnRequest
	cb        Callbacks
	proc      *target.StreamProcess
	turnCtx   context.Context
	cancelCtx context.CancelFunc
	stderr    *cappedBuffer

	sessionID   string
	finalText   strings.Builder
	usage       *protocol.TurnUsage
	errCode     string
	errMessage  string
	cancelled   atomic.Bool
	cleanupImgs func()

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *openCodeRunTurn) Steer(_ context.Context, _ string) error {
	return errors.New("steer is not supported in opencode run fallback mode")
}

func (t *openCodeRunTurn) Cancel(_ context.Context) error {
	t.cancelled.Store(true)
	t.cancelCtx()
	return t.proc.Cancel()
}

func (t *openCodeRunTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, nil
}

func (t *openCodeRunTurn) run() {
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
		out.ErrorCode = "opencode_run_error"
		if stderr := t.stderr.String(); stderr != "" {
			out.ErrorMessage = stderr
		} else {
			out.ErrorMessage = procErr.Error()
		}
	}
	t.outcome = out
}

func (t *openCodeRunTurn) parseLine(line string) {
	var ev struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionID"`
		Part      *struct {
			ID     string  `json:"id"`
			CallID string  `json:"callID"`
			Tool   string  `json:"tool"`
			Text   string  `json:"text"`
			Cost   float64 `json:"cost"`
			State  *struct {
				Status string         `json:"status"`
				Input  map[string]any `json:"input"`
				Output any            `json:"output"`
				Error  string         `json:"error"`
			} `json:"state"`
			Tokens *struct {
				Input     int64 `json:"input"`
				Output    int64 `json:"output"`
				Reasoning int64 `json:"reasoning"`
				Cache     *struct {
					Read  int64 `json:"read"`
					Write int64 `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
		} `json:"part"`
		Error *struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return
	}

	if ev.SessionID != "" && ev.SessionID != t.sessionID {
		t.sessionID = ev.SessionID
		t.cb.sessionID(ev.SessionID)
	}

	switch ev.Type {
	case "reasoning", "thinking":
		if ev.Part != nil && ev.Part.Text != "" {
			blkID := "thinking-" + t.req.TurnID + "-" + firstNonEmpty(ev.Part.ID, "1")
			title := ExtractThinkingTitle(ev.Part.Text)
			t.cb.emit(protocol.StreamEvent{
				Type:    "thinking_delta",
				TurnID:  t.req.TurnID,
				BlockID: blkID,
				Delta:   ev.Part.Text,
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
		if ev.Part != nil && ev.Part.Text != "" {
			t.finalText.WriteString(ev.Part.Text)
			t.cb.emit(protocol.StreamEvent{
				Type:   "text_delta",
				TurnID: t.req.TurnID,
				Delta:  ev.Part.Text,
			})
		}

	case "tool_use":
		if ev.Part == nil {
			return
		}
		callID := firstNonEmpty(ev.Part.CallID, ev.Part.ID, uuid.NewString())
		toolName := firstNonEmpty(ev.Part.Tool, "Tool")
		input := map[string]any{}
		if ev.Part.State != nil && ev.Part.State.Input != nil {
			input = ev.Part.State.Input
		}
		if taskInfo := extractTaskToolInfo(toolName, input); taskInfo.IsTask {
			now := nowRFC3339()
			task := &protocol.BackgroundTask{
				ID:           callID,
				TaskID:       callID,
				ThreadID:     t.req.ThreadID,
				TurnID:       t.req.TurnID,
				CallID:       callID,
				Kind:         taskInfo.Kind,
				Title:        taskInfo.Title,
				Role:         taskInfo.Role,
				Model:        taskInfo.Model,
				Harness:      protocol.HarnessOpenCode,
				Status:       protocol.BackgroundTaskRunning,
				LiveActivity: taskInfo.LiveActivity,
				Command:      taskInfo.Command,
				StartedAt:    now,
			}
			t.cb.emit(protocol.StreamEvent{
				Type:         "task_started",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + callID,
				TaskID:       callID,
				CallID:       callID,
				Kind:         task.Kind,
				Title:        task.Title,
				Role:         task.Role,
				Model:        task.Model,
				Command:      task.Command,
				Task:         task,
				LiveActivity: taskInfo.LiveActivity,
				StartedAt:    now,
			})
			if ev.Part.State != nil && (ev.Part.State.Status == "completed" || ev.Part.State.Status == "error") {
				st := protocol.BackgroundTaskCompleted
				if ev.Part.State.Status == "error" || ev.Part.State.Error != "" {
					st = protocol.BackgroundTaskError
				}
				outStr := stringifyTaskOutput(ev.Part.State.Output)
				t.cb.emit(protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      t.req.TurnID,
					BlockID:     "task-" + callID,
					TaskID:      callID,
					CallID:      callID,
					Status:      string(st),
					Summary:     summarizeTaskOutput(outStr),
					Output:      outStr,
					Error:       ev.Part.State.Error,
					CompletedAt: nowRFC3339(),
				})
			}
			return
		}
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
		if ev.Part.State != nil && (ev.Part.State.Status == "completed" || ev.Part.State.Status == "error") {
			st := string(protocol.ToolCallCompleted)
			if ev.Part.State.Status == "error" || ev.Part.State.Error != "" {
				st = string(protocol.ToolCallError)
			}
			var diffRaw json.RawMessage
			if st == string(protocol.ToolCallCompleted) {
				diffRaw = BuildEditToolDiff(toolName, input)
			}
			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + callID,
				CallID:      callID,
				Status:      st,
				Output:      ev.Part.State.Output,
				Error:       ev.Part.State.Error,
				CompletedAt: nowRFC3339(),
				Diff:        diffRaw,
			})
		}

	case "step_finish":
		if ev.Part != nil && ev.Part.Tokens != nil {
			// Each step_finish is one step's usage: accumulate over the turn and emit the
			// running per-turn sum (the normalizer upserts the turn's row).
			prev := protocol.TurnUsage{}
			if t.usage != nil {
				prev = *t.usage
			}
			u := &protocol.TurnUsage{
				InputTokens:      prev.InputTokens + ev.Part.Tokens.Input,
				OutputTokens:     prev.OutputTokens + ev.Part.Tokens.Output,
				ReasoningTokens:  prev.ReasoningTokens + ev.Part.Tokens.Reasoning,
				CacheReadTokens:  prev.CacheReadTokens,
				CacheWriteTokens: prev.CacheWriteTokens,
				CostUSD:          prev.CostUSD + ev.Part.Cost,
			}
			// This step's prompt (OpenCode's input excludes cached input) is what is in the
			// context window now; the summed counters above are not (TON-159).
			prompt := ev.Part.Tokens.Input
			if ev.Part.Tokens.Cache != nil {
				u.CacheReadTokens += ev.Part.Tokens.Cache.Read
				u.CacheWriteTokens += ev.Part.Tokens.Cache.Write
				prompt += ev.Part.Tokens.Cache.Read + ev.Part.Tokens.Cache.Write
			}
			u.TotalTokens = u.InputTokens + u.OutputTokens + u.ReasoningTokens + u.CacheReadTokens + u.CacheWriteTokens
			if pct, tok := contextUsage(prompt, t.req.RouteMeta.ContextWindow); pct != nil {
				w := t.req.RouteMeta.ContextWindow
				u.ContextUsedPercent, u.ContextUsedTokens, u.ContextWindow = pct, tok, &w
			} else if prompt > 0 {
				u.ContextUsedTokens = &prompt
			}
			applyListPricing(u, t.req.RouteMeta.Pricing)
			t.usage = u
			t.cb.emit(protocol.StreamEvent{
				Type:               "turn_usage",
				TurnID:             t.req.TurnID,
				Usage:              u,
				InputTokens:        &u.InputTokens,
				OutputTokens:       &u.OutputTokens,
				CacheReadTokens:    &u.CacheReadTokens,
				CacheWriteTokens:   &u.CacheWriteTokens,
				ReasoningTokens:    &u.ReasoningTokens,
				TotalTokens:        &u.TotalTokens,
				CostUSD:            &u.CostUSD,
				ContextUsedPercent: u.ContextUsedPercent,
				ContextUsedTokens:  u.ContextUsedTokens,
				ContextWindow:      u.ContextWindow,
			})
		}

	case "error":
		t.errCode = "opencode_error"
		if ev.Error != nil && ev.Error.Message != "" {
			t.errMessage = ev.Error.Message
		} else {
			t.errMessage = "OpenCode turn failed"
		}
	}
}
