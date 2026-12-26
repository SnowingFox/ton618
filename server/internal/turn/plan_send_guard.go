package turn

import (
	"context"
	"errors"
	"strings"
)

// ErrPlanNeedsIdle: a message asking for a plan (planMode=true) reached a thread whose turn is
// still running (TON-349 review H2). A plan is a new read-only turn: it is never folded into a
// running turn as an ordinary steer, which would run the request as normal execution input.
// SendOrSteer lets it wait in the queue instead (TON-535); only a store without a queue refuses it.
var ErrPlanNeedsIdle = errors.New("plan mode starts a new turn; send it again once the current turn ends")

func isPlanInput(input StartTurnInput) bool {
	return input.PlanMode != nil && *input.PlanMode
}

// startPlanTurn is the only path a plan request takes (review v3 H2): straight to StartTurn,
// whose exclusive slot reservation (under c.mu) is the one atomic "is a turn live" decision. A
// plan never reaches a steer, the preparing queue, or the active-only helper, so a turn that
// starts at any point before the reservation (typed-mention resolution included) makes the plan
// fail with ErrPlanNeedsIdle instead of joining that turn.
func (c *Coordinator) startPlanTurn(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	if strings.TrimSpace(input.Message) == "" && len(input.Attachments) == 0 {
		return SendResult{}, ErrMessageRequired
	}
	res, err := c.StartOrHold(ctx, threadID, input)
	if err == nil {
		return res, nil
	}
	if errors.Is(err, ErrTurnAlreadyActive) && !errors.Is(err, ErrThreadRetiring) {
		return SendResult{}, ErrPlanNeedsIdle
	}
	return SendResult{}, err
}
