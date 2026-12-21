package turn

import "errors"

// ErrPlanNeedsIdle: a message asking for a plan (planMode=true) reached a thread whose turn is
// still running (TON-349 review H2). A plan is a new read-only turn: it is never folded into a
// running turn as an ordinary steer, which would run the request as normal execution input.
// The caller sends it again once the thread is idle.
var ErrPlanNeedsIdle = errors.New("plan mode starts a new turn; send it again once the current turn ends")

// planNeedsIdle reports whether input asks for a plan while the thread has a live (or
// preparing) turn here or on a draining server generation. Checked before any steer or
// preparing-queue path in SendOrSteer and steerActiveOnly.
func (c *Coordinator) planNeedsIdle(threadID string, input StartTurnInput) bool {
	return input.PlanMode != nil && *input.PlanMode && c.IsTurnActive(threadID)
}
