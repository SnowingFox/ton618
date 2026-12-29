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

type codexAppServerTurn struct {
	runner     *CodexRunner
	execTarget target.ExecutionTarget
	req        TurnRequest
	cb         Callbacks
	conn       *jsonRPCConn
	sessionID  string
	// sessionFallback: req.ProviderSessionID could not be resumed (TON-141).
	sessionFallback bool
	codexTurnID     string
	turnCtx         context.Context
	cancelTurn      context.CancelFunc

	// usageMu guards the count of the turn's usage. Updates that come before the answer to turn/start
	// wait in earlyUsage: until then nothing says whether they belong to this turn (TON-432).
	usageMu    sync.Mutex
	usageReady bool
	earlyUsage []json.RawMessage
	mainUsage  codexMeter
	subUsage   map[string]*codexMeter // sub-agents, by their Codex thread

	// subagents by their Codex thread. Only the connection's reader uses it.
	subagents map[string]*codexSubagent

	mu               sync.Mutex
	finalText        strings.Builder
	activeThinkingID string
	thinkingStart    time.Time
	thinkingBuf      strings.Builder
	thinkingTitle    string
	blockSeq         int
	streamedAgents   map[string]bool
	toolNames        map[string]string
	toolInputs       map[string]map[string]any
	activeTasks      map[string]*protocol.BackgroundTask
	usage            *protocol.TurnUsage
	lastUsageAccum   protocol.UsageCounters
	stopReason       string
	errCode          string
	errMessage       string
	failure          APIFailure
	limitResetsAt    string
	turnCompleted    bool
	// inputClosed: the turn is over, so a steer would reach no turn (TON-388).
	inputClosed bool
	// steersInFlight: turn/steer requests whose answer is still to come.
	steersInFlight     sync.WaitGroup
	cancelled          atomic.Bool
	completeSignalOnce sync.Once
	turnCompleteCh     chan struct{}
	tempCleanups       []func()
	tempsCleaned       bool

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *codexAppServerTurn) cleanupTemps() {
	t.mu.Lock()
	fns := t.tempCleanups
	t.tempCleanups = nil
	t.tempsCleaned = true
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

// AcceptsInput reports whether a steer would still reach the running turn.
func (t *codexAppServerTurn) AcceptsInput() bool {
	t.mu.Lock()
	closed := t.inputClosed
	t.mu.Unlock()
	return !closed && !t.cancelled.Load() && t.conn.Alive()
}

// closeInputAndSettle refuses further steers and waits for the answers to those already sent, so
// stopping the process doesn't leave open whether one was taken.
func (t *codexAppServerTurn) closeInputAndSettle() {
	t.mu.Lock()
	t.inputClosed = true
	t.mu.Unlock()
	if t.cancelled.Load() {
		return
	}
	answered := make(chan struct{})
	go func() {
		t.steersInFlight.Wait()
		close(answered)
	}()
	timer := time.NewTimer(turnEndCloseWait)
	defer timer.Stop()
	select {
	case <-answered:
	case <-timer.C:
	}
}

// codexRefusedLateSteer: the turn ended before the steer arrived. Codex took nothing, so the
// message can go to a new turn.
func codexRefusedLateSteer(err error) bool {
	var refused *rpcError
	return errors.As(err, &refused) && strings.Contains(strings.ToLower(refused.Message), "no active turn")
}

func (t *codexAppServerTurn) SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error) {
	if t.cancelled.Load() {
		return SteerReceipt{}, fmt.Errorf("%w: codex turn cancelled", ErrTurnClosing)
	}
	if !t.AcceptsInput() {
		return SteerReceipt{}, fmt.Errorf("%w: codex turn finished", ErrTurnClosing)
	}
	steerID := strings.TrimSpace(input.SteerID)
	if steerID == "" {
		steerID = uuid.NewString()
	}
	items, cleanup, err := buildCodexUserInput(ctx, t.execTarget, input.Text, input.Attachments)
	if err != nil {
		return SteerReceipt{}, err
	}
	t.mu.Lock()
	tid := t.codexTurnID
	sid := t.sessionID
	closed := t.inputClosed || t.tempsCleaned
	if !closed {
		t.tempCleanups = append(t.tempCleanups, cleanup)
		t.steersInFlight.Add(1)
	}
	t.mu.Unlock()
	if closed {
		cleanup()
		return SteerReceipt{}, fmt.Errorf("%w: codex turn finished", ErrTurnClosing)
	}
	defer t.steersInFlight.Done()

	params := map[string]any{
		"threadId":            sid,
		"clientUserMessageId": steerID,
		"input":               items,
	}
	if tid != "" {
		params["expectedTurnId"] = tid
	}
	if _, err := t.conn.Call(ctx, "turn/steer", params); err != nil {
		if !errors.Is(err, ErrInputUnknown) { // it may still arrive and read its images
			cleanup()
		}
		if codexRefusedLateSteer(err) {
			return SteerReceipt{}, fmt.Errorf("%w: codex has no active turn", ErrTurnClosing)
		}
		var refused *rpcError
		if errors.As(err, &refused) {
			return SteerReceipt{}, fmt.Errorf("%w: %w", ErrInputRefused, err)
		}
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

	t.closeInputAndSettle()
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
		Failure:            APIFailure{Status: t.failure.Status, Types: t.failure.Types, ResetsAt: t.limitResetsAt},
		Cancelled:          cancelled,
		SessionFallback:    t.sessionFallback,
		UserMessageID:      t.codexTurnID,
		AssistantMessageID: t.codexTurnID,
	}
	completed := t.turnCompleted
	t.mu.Unlock()

	t.conn.closeAtTurnEnd()
	if !cancelled && !completed && out.ErrorMessage == "" {
		out.ErrorCode = "codex_disconnected"
		if stderr := t.conn.Stderr(); stderr != "" {
			out.ErrorMessage = stderr
		} else {
			out.ErrorMessage = "codex app-server exited before turn/completed"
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
