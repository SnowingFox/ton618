package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	// ErrPlanAlreadyDecided is returned when the plan was already approved, revised or superseded.
	ErrPlanAlreadyDecided = errors.New("plan already decided")
	// ErrPlanTurnBusy is returned when the turn that proposed the plan did not stop in time.
	ErrPlanTurnBusy = errors.New("the planning turn is still stopping")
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

// autoProceedPlans: a plan the agent proposes after entering plan mode on its own goes ahead
// without review in threads no person is watching turn by turn: crew under a captain, captains,
// and integration threads. A plan the user asked for (plan mode on) is always held for review.
func autoProceedPlans(thread protocol.Thread) bool {
	return thread.IsCaptain ||
		strings.TrimSpace(thread.CaptainID) != "" ||
		strings.TrimSpace(thread.IntegrationBotID) != ""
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

// planDecidedStopReason is the stop reason of a planning turn the user decided while it was
// still live (DecidePlan ended it to start the next turn).
const planDecidedStopReason = "plan_decided"

// planTurnStopTimeout bounds how long DecidePlan waits for a live planning turn to end.
const planTurnStopTimeout = 20 * time.Second

// DecidePlan executes the Plan Mode state machine transition:
//   - "approve" / "edit_and_approve": marks the plan block approved/edited_and_approved, emits `plan_decided`,
//     clears thread.PlanMode, and immediately launches an execution turn on the SAME providerSessionID.
//   - "request_changes": marks the plan block changes_requested, emits `plan_decided`,
//     and immediately launches a revised planning turn (`planMode: true`) with the user's feedback.
//
// The plan-mode turn that proposed the plan may still be live when the user decides: Claude
// Code keeps it open after ExitPlanMode while background subagents run or a steer is queued
// (TON-92). DecidePlan stops that turn first (it ends as completed, stop reason
// "plan_decided"), waits for it to finish, then starts the next turn. The plan is marked decided
// only once the next turn has started, so a decision that fails can simply be retried.
func (c *Coordinator) DecidePlan(
	ctx context.Context,
	threadID, planID string,
	decision protocol.PlanDecision,
	editedMarkdown, feedback string,
) error {
	switch decision {
	case protocol.PlanDecisionApprove, protocol.PlanDecisionEditAndApprove, protocol.PlanDecisionRequestChanges:
	default:
		return fmt.Errorf("%w: %q", ErrInvalidPlanDecision, decision)
	}

	// One decision per thread at a time: a second Build click waits for the first and then
	// finds the plan already decided.
	lockAny, _ := c.planDecideLocks.LoadOrStore(threadID, &sync.Mutex{})
	lock := lockAny.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	plan, err := c.findPlanBlock(ctx, threadID, planID)
	if err != nil {
		return err
	}
	if plan.Status != string(protocol.PlanProposed) {
		return fmt.Errorf("%w: %s is %s", ErrPlanAlreadyDecided, planID, plan.Status)
	}
	if err := c.endPlanningTurn(ctx, threadID, plan.TurnID, planID); err != nil {
		return err
	}

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return err
	}
	targetPlan := plan

	var nextStatus protocol.PlanStatus
	switch decision {
	case protocol.PlanDecisionApprove:
		nextStatus = protocol.PlanApproved
	case protocol.PlanDecisionEditAndApprove:
		nextStatus = protocol.PlanEditedApproved
	default:
		nextStatus = protocol.PlanChangesRequested
	}

	effectiveMarkdown := targetPlan.Markdown
	if decision == protocol.PlanDecisionEditAndApprove && strings.TrimSpace(editedMarkdown) != "" {
		effectiveMarkdown = editedMarkdown
	}

	// Start the next turn first; only once it runs is the plan marked decided, so a start that
	// fails (node offline, another send won the thread) leaves the plan open to decide again.
	var prompt string
	var nextPlanMode bool
	switch decision {
	case protocol.PlanDecisionApprove, protocol.PlanDecisionEditAndApprove:
		// Approving leaves plan mode; execution turns always run with bypassPermissions.
		thread.PlanMode = false
		thread.PermissionMode = "bypassPermissions"
		if decision == protocol.PlanDecisionEditAndApprove && strings.TrimSpace(editedMarkdown) != "" {
			prompt = "The user edited and approved the implementation plan. Implement the following approved plan now:\n\n" + editedMarkdown
		} else {
			prompt = "Plan approved. Proceed with implementing the plan now."
		}
	default:
		thread.PlanMode = true
		nextPlanMode = true
		fb := strings.TrimSpace(feedback)
		if fb == "" {
			fb = "Please revise the plan with more concrete implementation details."
		}
		prompt = "Please revise the plan based on the following feedback (stay in read-only planning mode and propose an updated plan):\n\n" + fb
	}
	planFlag := nextPlanMode
	if _, err := c.StartTurn(ctx, threadID, StartTurnInput{Message: prompt, PlanMode: &planFlag, UserID: SenderFrom(ctx)}); err != nil {
		return err
	}
	if !nextPlanMode {
		if fresh, err := c.store.GetThread(ctx, threadID); err == nil && fresh.PermissionMode != "bypassPermissions" {
			fresh.PermissionMode = "bypassPermissions"
			_, _ = c.store.UpdateThread(ctx, fresh)
		}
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
	c.broadcastThreadSnapshot(ctx, threadID)
	return nil
}

// findPlanBlock returns the newest plan block with planID on threadID.
func (c *Coordinator) findPlanBlock(ctx context.Context, threadID, planID string) (*protocol.ChatBlock, error) {
	blocks, err := c.store.ListBlocks(ctx, threadID)
	if err != nil {
		return nil, err
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Kind == protocol.BlockKindPlan && blocks[i].PlanID == planID {
			cp := blocks[i]
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrPlanNotFound, planID)
}

// endPlanningTurn makes room for a plan decision. When the plan-mode turn that proposed the plan
// (planTurnID) is still live, it is stopped, background subagents included (the plan is its
// result; whatever it was still waiting on is moot), and DecidePlan waits for it to finish. Any
// other live turn on the thread is left alone: ErrTurnAlreadyActive.
func (c *Coordinator) endPlanningTurn(ctx context.Context, threadID, planTurnID, planID string) error {
	// The planning turn may live on a draining peer process (hot reload).
	if p := c.peerProxy(); p != nil {
		if peerTurn := p.ActiveTurnID(threadID); peerTurn != "" {
			if peerTurn != planTurnID {
				return ErrTurnAlreadyActive
			}
			return c.stopPeerPlanningTurn(ctx, p, threadID)
		}
	}

	c.mu.RLock()
	m, live := c.active[threadID]
	var active harness.ActiveTurn
	var cancel context.CancelFunc
	var turnID string
	var planMode bool
	if live && m != nil {
		active, cancel, turnID, planMode = m.active, m.cancelCtx, m.turnID, m.planMode
	}
	c.mu.RUnlock()
	if !live || m == nil {
		return nil
	}
	held, _ := m.heldPlanID.Load().(string)
	holdsPlan := planMode || (planID != "" && held == planID)
	if turnID == "" || turnID != planTurnID || !holdsPlan || m.shutdown.Load() {
		// Another turn is running (or this one is a normal-mode turn still doing work, or the
		// server is shutting down): don't end it on the user's behalf.
		return ErrTurnAlreadyActive
	}
	m.planDecided.Store(true)
	cancel()
	if active != nil {
		_ = active.Cancel(context.Background())
	}

	timer := time.NewTimer(planTurnStopTimeout)
	defer timer.Stop()
	select {
	case <-m.done:
		if m.shutdown.Load() {
			// Shutdown raced the decision: don't start a turn on a server that is stopping.
			return ErrPlanTurnBusy
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrPlanTurnBusy
	}
}

// stopPeerPlanningTurn stops a planning turn that runs on a draining peer process. An older
// build may only interrupt the main agent on the first stop (keeping background subagents
// alive), so the stop is repeated until the turn is gone.
func (c *Coordinator) stopPeerPlanningTurn(ctx context.Context, p PeerProxy, threadID string) error {
	deadline := time.Now().Add(planTurnStopTimeout)
	for time.Now().Before(deadline) {
		if p.ActiveTurnID(threadID) == "" {
			return nil
		}
		_ = p.CancelTurn(ctx, threadID)
		for i := 0; i < 12 && p.ActiveTurnID(threadID) != ""; i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	if p.ActiveTurnID(threadID) != "" {
		return ErrPlanTurnBusy
	}
	return nil
}
