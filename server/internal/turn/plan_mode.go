package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var (
	// ErrPlanNotFound is returned when a plan block cannot be found on a thread.
	ErrPlanNotFound = errors.New("plan block not found")
	// ErrInvalidPlanDecision is returned for unsupported plan decisions.
	ErrInvalidPlanDecision = errors.New("invalid plan decision")
)

// minImplicitPlanChars is the shortest final message accepted as an implicit plan when it has no
// markdown structure (headings or lists).
const minImplicitPlanChars = 200

// maybeCaptureImplicitPlan creates a `plan_proposed` block at the end of a `mode == "plan"` turn
// if the harness did not explicitly invoke `ExitPlanMode` (Codex or OpenCode read-only turns).
//
// Claude Code has a real ExitPlanMode tool, so its plans only ever come from that tool: a plan-mode
// turn that ends without one was interim chatter ("agents are running, I'll write the plan once
// they report back"), not a plan. For other harnesses the final message must look like a plan
// and the turn must have ended cleanly with no background work left behind.
func (c *Coordinator) maybeCaptureImplicitPlan(ctx context.Context, norm *Normalizer, harnessID protocol.HarnessID, outcome *harness.TurnOutcome) bool {
	if norm.PlanProposed() {
		return true
	}
	if harnessID == protocol.HarnessClaudeCode || outcome == nil || outcome.Cancelled || outcome.ErrorMessage != "" {
		return false
	}
	if norm.HasOpenTasks() {
		return false
	}
	markdown := strings.TrimSpace(outcome.FinalText)
	if markdown == "" {
		markdown = strings.TrimSpace(norm.AccumulatedText())
	}
	if !looksLikePlan(markdown) {
		return false
	}

	planID := uuid.NewString()
	_, err := norm.Emit(ctx, protocol.StreamEvent{
		Type:     "plan_proposed",
		TurnID:   norm.turnID,
		BlockID:  "plan-" + planID,
		PlanID:   planID,
		Title:    harness.ExtractPlanTitle(markdown),
		Overview: harness.ExtractPlanOverview(markdown),
		Markdown: markdown,
	})
	return err == nil
}

// looksLikePlan reports whether a final message is substantive enough to present as a plan:
// at least minImplicitPlanChars long, or structured with markdown headings or lists.
func looksLikePlan(markdown string) bool {
	if markdown == "" {
		return false
	}
	if len([]rune(markdown)) >= minImplicitPlanChars {
		return true
	}
	for _, line := range strings.Split(markdown, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "#") || strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") {
			return true
		}
		if i := strings.IndexByte(l, '.'); i > 0 && i <= 3 && strings.Trim(l[:i], "0123456789") == "" {
			return true
		}
	}
	return false
}

// DecidePlan executes the Plan Mode state machine transition:
//   - "approve" / "edit_and_approve": marks the plan block approved/edited_and_approved, emits `plan_decided`,
//     clears thread.PlanMode, and immediately launches an execution turn on the SAME providerSessionID.
//   - "request_changes": marks the plan block changes_requested, emits `plan_decided`,
//     and immediately launches a revised planning turn (`planMode: true`) with the user's feedback.
func (c *Coordinator) DecidePlan(
	ctx context.Context,
	threadID, planID string,
	decision protocol.PlanDecision,
	editedMarkdown, feedback string,
) error {
	if c.IsTurnActive(threadID) {
		return ErrTurnAlreadyActive
	}

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return err
	}

	blocks, err := c.store.ListBlocks(ctx, threadID)
	if err != nil {
		return err
	}

	var targetPlan *protocol.ChatBlock
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Kind == protocol.BlockKindPlan && blocks[i].PlanID == planID {
			cp := blocks[i]
			targetPlan = &cp
			break
		}
	}
	if targetPlan == nil {
		return fmt.Errorf("%w: %s", ErrPlanNotFound, planID)
	}

	var nextStatus protocol.PlanStatus
	switch decision {
	case protocol.PlanDecisionApprove:
		nextStatus = protocol.PlanApproved
	case protocol.PlanDecisionEditAndApprove:
		nextStatus = protocol.PlanEditedApproved
	case protocol.PlanDecisionRequestChanges:
		nextStatus = protocol.PlanChangesRequested
	default:
		return fmt.Errorf("%w: %q", ErrInvalidPlanDecision, decision)
	}

	effectiveMarkdown := targetPlan.Markdown
	if decision == protocol.PlanDecisionEditAndApprove && strings.TrimSpace(editedMarkdown) != "" {
		effectiveMarkdown = editedMarkdown
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	targetPlan.Status = string(nextStatus)
	targetPlan.Markdown = effectiveMarkdown
	if feedback != "" {
		targetPlan.Feedback = feedback
	}
	targetPlan.UpdatedAt = nowStr

	decidedEvent := protocol.StreamEvent{
		Type:     "plan_decided",
		TurnID:   targetPlan.TurnID,
		BlockID:  targetPlan.ID,
		PlanID:   planID,
		Status:   string(nextStatus),
		Markdown: effectiveMarkdown,
		Feedback: feedback,
	}

	rec, err := c.store.AppendEvent(ctx, threadID, targetPlan.TurnID, "plan_decided", decidedEvent)
	if err != nil {
		return fmt.Errorf("append plan_decided event: %w", err)
	}
	if _, err := c.store.UpsertBlock(ctx, *targetPlan); err != nil {
		return fmt.Errorf("update plan block: %w", err)
	}
	if c.broadcaster != nil {
		c.broadcaster.BroadcastThreadEvent(rec)
	}

	switch decision {
	case protocol.PlanDecisionApprove, protocol.PlanDecisionEditAndApprove:
		thread.PlanMode = false
		if updated, err := c.store.UpdateThread(ctx, thread); err == nil {
			thread = updated
		}
		if c.broadcaster != nil {
			thrCopy := thread
			c.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "thread.updated",
				ThreadID: thread.ID,
				Thread:   &thrCopy,
			})
		}

		var prompt string
		if decision == protocol.PlanDecisionEditAndApprove && strings.TrimSpace(editedMarkdown) != "" {
			prompt = "The user edited and approved the implementation plan. Implement the following approved plan now:\n\n" + editedMarkdown
		} else {
			prompt = "Plan approved. Proceed with implementing the plan now."
		}
		planFalse := false
		_, err = c.StartTurn(ctx, threadID, StartTurnInput{
			Message:  prompt,
			PlanMode: &planFalse,
		})
		return err

	case protocol.PlanDecisionRequestChanges:
		thread.PlanMode = true
		if updated, err := c.store.UpdateThread(ctx, thread); err == nil {
			thread = updated
		}
		if c.broadcaster != nil {
			thrCopy := thread
			c.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "thread.updated",
				ThreadID: thread.ID,
				Thread:   &thrCopy,
			})
		}

		fb := strings.TrimSpace(feedback)
		if fb == "" {
			fb = "Please revise the plan with more concrete implementation details."
		}
		prompt := "Please revise the plan based on the following feedback (stay in read-only planning mode and propose an updated plan):\n\n" + fb
		planTrue := true
		_, err = c.StartTurn(ctx, threadID, StartTurnInput{
			Message:  prompt,
			PlanMode: &planTrue,
		})
		return err
	}

	return nil
}
