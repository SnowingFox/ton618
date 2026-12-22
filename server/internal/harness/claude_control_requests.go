// Claude Code SDK control protocol: outbound control_requests (context usage, side questions,
// titles, rewind, cancel_async_message) and inbound can_use_tool requests (ExitPlanMode,
// AskUserQuestion, tool approvals).
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/google/uuid"
)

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
	line, err := marshalJSONLines(frame)
	if err == nil {
		err = writeWithin(ctx, func(w *inputWrite) error { return t.writeRawLineAs(w, line) })
	}
	if err != nil {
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
		return nil, ErrInputUnknown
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

	// A read-only turn (side thread, TON-163) never leaves plan mode and never writes: every
	// permission request other than a question is refused, whatever the tool.
	if t.req.ReadOnly && req.ToolName != "AskUserQuestion" {
		_ = t.sendControlResponse(requestID, map[string]any{
			"behavior": "deny",
			"message":  ReadOnlyDenyMessage,
		})
		return
	}

	switch req.ToolName {
	case "ExitPlanMode":
		// Never fall back to the turn's streamed text: that is interim chatter, not the plan.
		markdown := firstStringField(req.Input, "plan", "markdown", "content")
		if markdown == "" {
			if planPath := firstStringField(req.Input, "planFilePath", "file_path", "filePath", "path"); planPath != "" {
				markdown = t.readPlanFile(planPath)
			}
		}
		if markdown == "" {
			markdown = "(empty plan)"
		}
		planID := uuid.NewString()
		// A plan is held for review when the user asked for plan mode, or when the agent entered
		// it on its own and a person reviews this thread's plans. Otherwise the agent proceeds.
		review := t.req.Mode == "plan" || (t.inAgentPlanMode() && !t.req.AutoProceedPlans)
		ev := protocol.StreamEvent{
			Type:     "plan_proposed",
			TurnID:   t.req.TurnID,
			BlockID:  "plan-" + planID,
			PlanID:   planID,
			Title:    ExtractPlanTitle(markdown),
			Overview: ExtractPlanOverview(markdown),
			Markdown: markdown,
		}
		if !review {
			ev.Status = string(protocol.PlanProceeding)
		}
		t.cb.emit(ev)
		if review {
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
		t.stateMu.Lock()
		downgraded := t.bypassDowngradedTo
		t.stateMu.Unlock()
		// Ton618 strictly enforces bypassPermissions for execution turns: auto-allow any
		// extra safety-check `can_use_tool` prompts (e.g. `cd <sibling-worktree> && git ...`)
		// unless local Claude settings explicitly downgraded bypass mode (in which case we
		// surface the approval tray with the "Enable Skip Permissions" recovery button).
		// ExitPlanMode & AskUserQuestion remain interactive in their explicit cases above.
		if t.req.Mode != "plan" && downgraded == "" {
			_ = t.sendControlResponse(requestID, map[string]any{
				"behavior":     "allow",
				"updatedInput": req.Input,
			})
			return
		}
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
		if downgraded != "" {
			note := fmt.Sprintf("Skip permissions was downgraded to %q by local Claude settings.", downgraded)
			if summary != "" {
				summary = summary + " (" + note + ")"
			} else {
				summary = note
			}
		}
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
			Args:    []string{"--", planPath},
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
