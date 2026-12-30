package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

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

	mu                   sync.Mutex
	finalText            strings.Builder
	activeThinkingID     string
	thinkingStart        time.Time
	thinkingBuf          strings.Builder
	thinkingTitle        string
	blockSeq             int
	started              map[string]bool
	toolNames            map[string]string
	toolInputs           map[string]map[string]any
	activeTasks          map[string]*protocol.BackgroundTask
	usage                *protocol.TurnUsage
	completedPromptUsage protocol.TurnUsage
	currentPromptUsage   *protocol.TurnUsage
	// ctxPercent / ctxTokens / ctxWindow: the latest ACP usage_update reading (TON-159).
	ctxPercent   *float64
	ctxTokens    *int64
	ctxWindow    int
	steers       []string
	queuedSteers []*queuedOpenCodeSteer
	// inputClosed: no prompt will follow, so a steer accepted now would be lost (TON-388).
	inputClosed bool
	cancelled   atomic.Bool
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

// AcceptsInput reports whether a steer would still be sent to the agent.
func (t *openCodeACPTurn) AcceptsInput() bool {
	t.mu.Lock()
	closed := t.inputClosed
	t.mu.Unlock()
	return !closed && !t.cancelled.Load() && t.conn.Alive()
}

func (t *openCodeACPTurn) closeInput() {
	t.mu.Lock()
	t.inputClosed = true
	t.mu.Unlock()
}

func (t *openCodeACPTurn) SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error) {
	if err := ctx.Err(); err != nil {
		return SteerReceipt{}, err
	}
	if t.cancelled.Load() {
		return SteerReceipt{}, fmt.Errorf("%w: opencode turn cancelled", ErrTurnClosing)
	}
	if !t.conn.Alive() {
		return SteerReceipt{}, fmt.Errorf("%w: opencode acp connection closed", ErrTurnClosing)
	}
	if err := ValidateAttachments(input.Attachments); err != nil {
		return SteerReceipt{}, err
	}
	steerID := strings.TrimSpace(input.SteerID)
	if steerID == "" {
		steerID = uuid.NewString()
	}
	t.mu.Lock()
	if t.inputClosed {
		t.mu.Unlock()
		return SteerReceipt{}, fmt.Errorf("%w: opencode turn finished", ErrTurnClosing)
	}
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

// popQueuedSteer returns the next steer to send. With none left it closes the input under the same
// lock, so a steer is either sent or refused, never accepted and forgotten.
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
	t.inputClosed = true
	return nil
}

func (t *openCodeACPTurn) Cancel(ctx context.Context) error {
	t.cancelled.Store(true)
	t.cancelTurn()

	if t.conn.Alive() && t.sessionID != "" {
		// Not waited for: the process may not be reading, and then the timer below stops it.
		go func() {
			_ = t.conn.Notify("session/cancel", map[string]any{
				"sessionId": t.sessionID,
			})
		}()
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
	var stopReason string
	var resCancelled bool
	if err == nil {
		var promptRes json.RawMessage
		promptRes, err = t.conn.CallWritten(t.turnCtx, "session/prompt", map[string]any{
			"sessionId": t.sessionID,
			"prompt":    promptBlocks,
		}, t.cb.promptTaken)
		if err == nil {
			stopReason, resCancelled = t.recordPromptResult(promptRes)
		}
	}

	// Drain any steers queued while the prompt ran, sending each as the next `session/prompt`.
	for err == nil && !resCancelled && !t.cancelled.Load() && t.turnCtx.Err() == nil && t.conn.Alive() {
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
		var steerRes json.RawMessage
		steerRes, err = t.conn.Call(t.turnCtx, "session/prompt", map[string]any{
			"sessionId": t.sessionID,
			"prompt":    steerBlocks,
		})
		if err == nil {
			sr, sc := t.recordPromptResult(steerRes)
			if sr != "" {
				stopReason = sr
			}
			resCancelled = resCancelled || sc
		}
	}

	t.closeInput() // also after an error or Stop
	t.closeThinkingIfOpen()
	t.conn.SetHandlers(nil, nil)

	cancelled := t.cancelled.Load() || resCancelled || errors.Is(t.turnCtx.Err(), context.Canceled)
	t.mu.Lock()
	finalText := t.finalText.String()
	finalUsage := t.usage
	t.mu.Unlock()
	out := &TurnOutcome{
		SessionID:       t.sessionID,
		StopReason:      stopReason,
		FinalText:       finalText,
		Usage:           finalUsage,
		Cancelled:       cancelled,
		SessionFallback: t.sessionFallback,
	}

	if err != nil && !out.Cancelled {
		out.StopReason = ""
		out.ErrorCode = "opencode_acp_error"
		out.ErrorMessage = err.Error()
	}

	t.conn.closeAtTurnEnd()
	t.outcome = out
}

func addTurnUsage(a, b protocol.TurnUsage) protocol.TurnUsage {
	return protocol.TurnUsage{
		InputTokens:      a.InputTokens + b.InputTokens,
		OutputTokens:     a.OutputTokens + b.OutputTokens,
		CacheReadTokens:  a.CacheReadTokens + b.CacheReadTokens,
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
		ReasoningTokens:  a.ReasoningTokens + b.ReasoningTokens,
		TotalTokens:      a.TotalTokens + b.TotalTokens,
		CostUSD:          a.CostUSD + b.CostUSD,
	}
}

// recordPromptResult parses one `session/prompt` response, prices any unpriced prompt usage,
// and folds it into the turn's running cumulative usage so steers never overwrite earlier prompts.
func (t *openCodeACPTurn) recordPromptResult(promptRes json.RawMessage) (string, bool) {
	var stopReason string
	var cancelled bool
	var step *protocol.TurnUsage

	if len(promptRes) > 0 {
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
			stopReason = firstNonEmpty(res.StopReason, "end_turn")
			if strings.EqualFold(res.StopReason, "cancelled") {
				cancelled = true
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
					step = u
				}
			}
		}
	}

	var emitU *protocol.TurnUsage
	t.mu.Lock()
	if step != nil {
		t.completedPromptUsage = addTurnUsage(t.completedPromptUsage, *step)
		t.currentPromptUsage = nil
		combined := t.completedPromptUsage
		t.withContextLocked(&combined)
		t.usage = &combined
		cp := combined
		emitU = &cp
	} else if t.currentPromptUsage != nil {
		t.completedPromptUsage = addTurnUsage(t.completedPromptUsage, *t.currentPromptUsage)
		t.currentPromptUsage = nil
	}
	t.mu.Unlock()
	if emitU != nil {
		t.emitUsage(emitU)
	}
	return stopReason, cancelled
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
