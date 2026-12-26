package turn

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (c *Coordinator) handleApprovalCallback(
	ctx context.Context,
	threadID, turnID string,
	norm *Normalizer,
	req harness.ApprovalRequest,
) (string, error) {
	approvalID := req.ApprovalID
	if approvalID == "" {
		approvalID = uuid.NewString()
	}
	input := req.Input
	if input == nil {
		input = map[string]any{}
	}

	_, _ = norm.Emit(context.Background(), protocol.StreamEvent{
		Type:       "approval_requested",
		TurnID:     turnID,
		BlockID:    "approval-" + approvalID,
		ApprovalID: approvalID,
		CallID:     req.CallID,
		ToolName:   req.ToolName,
		Reason:     req.Reason,
		Input:      input,
	})
	norm.WaitStored()
	_ = c.store.UpdateThreadStatus(context.Background(), threadID, protocol.ThreadStatusAwaitingApproval)
	c.broadcastThreadSnapshot(context.Background(), threadID)
	if th, thErr := c.store.GetThread(context.Background(), threadID); thErr == nil && !th.IsCaptain && strings.TrimSpace(th.CaptainID) != "" {
		sum := "Approval requested"
		if tool := strings.TrimSpace(req.ToolName); tool != "" {
			sum = "Approval requested for " + tool
		}
		if reason := strings.TrimSpace(req.Reason); reason != "" {
			sum += ": " + reason
		}
		c.maybeNotifyCaptainCrewEvent(context.Background(), th, "approval_requested", sum)
	}

	res, err := c.interactions.WaitApproval(ctx, threadID, turnID, approvalID, req.CallID, req.ToolName)
	if err != nil {
		return string(protocol.ApprovalDecisionDeny), err
	}

	var status protocol.ApprovalStatus
	switch res.Decision {
	case protocol.ApprovalDecisionApprove:
		status = protocol.ApprovalApproved
	case protocol.ApprovalDecisionApproveForSession:
		status = protocol.ApprovalApprovedForSession
	default:
		status = protocol.ApprovalDenied
	}

	bg := context.Background()
	_, _ = norm.Emit(bg, protocol.StreamEvent{
		Type:       "approval_resolved",
		TurnID:     turnID,
		BlockID:    "approval-" + approvalID,
		ApprovalID: approvalID,
		CallID:     req.CallID,
		Status:     string(status),
		Decision:   res.Decision,
	})
	c.restoreRunningThreadStatus(bg, threadID)
	return string(res.Decision), nil
}

func (c *Coordinator) handleQuestionCallback(
	ctx context.Context,
	threadID, turnID string,
	norm *Normalizer,
	req harness.QuestionRequest,
) (map[string][]string, bool, error) {
	questionID := req.QuestionID
	if questionID == "" {
		questionID = uuid.NewString()
	}

	_, _ = norm.Emit(context.Background(), protocol.StreamEvent{
		Type:       "question_requested",
		TurnID:     turnID,
		BlockID:    "question-" + questionID,
		QuestionID: questionID,
		Questions:  req.Questions,
	})
	norm.WaitStored()
	_ = c.store.UpdateThreadStatus(context.Background(), threadID, protocol.ThreadStatusAwaitingQuestion)
	c.broadcastThreadSnapshot(context.Background(), threadID)
	if th, thErr := c.store.GetThread(context.Background(), threadID); thErr == nil && !th.IsCaptain && strings.TrimSpace(th.CaptainID) != "" {
		sum := "Question requested"
		if len(req.Questions) > 0 && strings.TrimSpace(req.Questions[0].Prompt) != "" {
			sum = strings.TrimSpace(req.Questions[0].Prompt)
		}
		c.maybeNotifyCaptainCrewEvent(context.Background(), th, "question_requested", sum)
	}

	res, err := c.interactions.WaitQuestion(ctx, threadID, turnID, questionID)
	if err != nil {
		bg := context.Background()
		_, _ = norm.Emit(bg, protocol.StreamEvent{
			Type:       "question_answered",
			TurnID:     turnID,
			BlockID:    "question-" + questionID,
			QuestionID: questionID,
			Status:     string(protocol.QuestionSkipped),
		})
		return nil, true, err
	}

	status := protocol.QuestionAnswered
	if res.Skipped {
		status = protocol.QuestionSkipped
	}
	bg := context.Background()
	_, _ = norm.Emit(bg, protocol.StreamEvent{
		Type:       "question_answered",
		TurnID:     turnID,
		BlockID:    "question-" + questionID,
		QuestionID: questionID,
		Status:     string(status),
		Answers:    res.Raw,
	})
	c.restoreRunningThreadStatus(bg, threadID)
	return res.Answers, res.Skipped, nil
}

func (c *Coordinator) restoreRunningThreadStatus(ctx context.Context, threadID string) {
	hasApp, hasQ := c.interactions.HasPendingForThread(threadID)
	nextStatus := protocol.ThreadStatusRunning
	if hasApp {
		nextStatus = protocol.ThreadStatusAwaitingApproval
	} else if hasQ {
		nextStatus = protocol.ThreadStatusAwaitingQuestion
	}
	_ = c.store.UpdateThreadStatus(ctx, threadID, nextStatus)
	c.broadcastThreadSnapshot(ctx, threadID)
}

// DecideApproval resolves a pending tool approval request, waking the blocked harness callback
// which synchronously emits `approval_resolved` and restores thread status before resuming.
func (c *Coordinator) DecideApproval(ctx context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error {
	switch decision {
	case protocol.ApprovalDecisionApprove, protocol.ApprovalDecisionApproveForSession, protocol.ApprovalDecisionDeny:
	default:
		return fmt.Errorf("invalid approval decision %q", decision)
	}
	// Like an answer, it lets the live turn go on with its user's credentials.
	if err := c.checkTurnJoin(threadID, SenderFrom(ctx), auth.CauseFrom(ctx)); err != nil {
		return err
	}

	turnID, err := c.interactions.ApprovalTurn(threadID, approvalID)
	if err == nil {
		if err := c.letInteractionJoin(ctx, threadID, turnID); err != nil {
			return err
		}
		_, _, err = c.interactions.ResolveApproval(threadID, approvalID, decision)
	}
	if err != nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.DecideApproval(ctx, threadID, approvalID, decision)
		}
	}
	return err
}

// AnswerQuestion resolves a pending multi-question prompt, waking the blocked harness callback
// which synchronously emits `question_answered` and restores thread status before resuming.
func (c *Coordinator) AnswerQuestion(
	ctx context.Context,
	threadID, questionID string,
	answers protocol.QuestionAnswers,
	skipped bool,
) error {
	// Answers are input to the live turn, which runs with its user's credentials.
	if err := c.checkTurnJoin(threadID, SenderFrom(ctx), auth.CauseFrom(ctx)); err != nil {
		return err
	}
	turnID, err := c.interactions.QuestionTurn(threadID, questionID)
	if err == nil {
		if err := c.letInteractionJoin(ctx, threadID, turnID); err != nil {
			return err
		}
		_, err = c.interactions.ResolveQuestion(threadID, questionID, answers, skipped)
	}
	if err != nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.AnswerQuestion(ctx, threadID, questionID, answers, skipped)
		}
	}
	return err
}
