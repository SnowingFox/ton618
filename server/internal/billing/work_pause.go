package billing

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Billed is what a turn needs from ton618. Neither: a person's own agent, key and computer, which nothing here stops.
type Billed struct {
	Cloud    bool // a sandbox on one of ton618's services
	Official bool // an Official model
}

// Pause is why new work has to wait (TON-621).
type Pause struct {
	Code     string // CodeOutOfCredits, CodeMemberCap or CodeOrganizationCap
	Message  string
	ResetsAt time.Time // zero: only a top-up helps
}

// WorkPause says why work of userID that needs b may not start now, or nil. onCredits: credits stand behind what starts, so a
// turn may finish below zero (creditRoom). It never waits on a server that doesn't enforce
// billing. ReserveModel and the sandbox admission decide again when the money is really used.
func (l *Ledger) WorkPause(ctx context.Context, workspaceID, userID string, b Billed) (pause *Pause, onCredits bool, err error) {
	if !l.enforce || !b.Cloud && !b.Official {
		return nil, false, nil
	}
	a, p, err := l.current(ctx, workspaceID)
	if err != nil {
		return nil, false, err
	}
	now := l.now()
	caps, err := readCaps(ctx, l.store, workspaceID, userID, now)
	if err != nil {
		return nil, false, err
	}
	var full *spentCap
	for _, c := range caps {
		if c.spentMicros >= c.capMicros {
			full = &c
			break
		}
	}
	if b.Official {
		pause, err = l.officialPause(ctx, a, p, userID, full, now)
	}
	if b.Cloud && err == nil && pause == nil {
		pause, err = l.cloudPause(ctx, a, p, userID, full, now)
	}
	return pause, full == nil && (remainingModel(a, p) > 0 || a.BalanceMicros > 0), err
}

// officialPause: the free allowance pays first and counts for no cap. That the whole service is at its cap is no reason to
// wait here: the call is refused, and says which model still runs.
func (l *Ledger) officialPause(ctx context.Context, a db.BillingAccount, p db.BillingPlan, userID string, full *spentCap, now time.Time) (*Pause, error) {
	paid := remainingModel(a, p) > 0 || a.BalanceMicros > 0
	if paid && full == nil {
		return nil, nil
	}
	free, _, err := l.ModelFree(ctx, userID)
	if err != nil || free != nil && free.Left > 0 {
		return nil, err
	}
	if paid {
		return capPause(*full, now), nil
	}
	return moneyPause(a, p, now), nil
}

// cloudPause: included minutes and free time come first and count for no cap.
func (l *Ledger) cloudPause(ctx context.Context, a db.BillingAccount, p db.BillingPlan, userID string, full *spentCap, now time.Time) (*Pause, error) {
	if remainingMinutes(a, p) > 0 || !l.nothingPaid(a, p) && full == nil {
		return nil, nil
	}
	free, err := l.CloudFree(ctx, userID)
	if err != nil || free != nil && free.Left > 0 {
		return nil, err
	}
	if l.nothingPaid(a, p) {
		return moneyPause(a, p, now), nil
	}
	return capPause(*full, now), nil
}

func capPause(c spentCap, now time.Time) *Pause {
	return &Pause{Code: c.code, Message: c.message(now), ResetsAt: nextMonth(now)}
}

func moneyPause(a db.BillingAccount, p db.BillingPlan, now time.Time) *Pause {
	out := &Pause{Code: CodeOutOfCredits, Message: "Paused, no credits. It goes on after a top-up"}
	if p.IncludedModelMicros > 0 || p.IncludedMachineMinutes > 0 { // the next period has credits again
		out.ResetsAt = a.PeriodEnd
		out.Message = "Paused, no credits. It goes on after a top-up, or on " + a.PeriodEnd.Format("Jan 2")
	}
	return out
}

// AtFloor reports whether the workspace has used up all it had and the floor below it: then what runs has to stop too.
func (l *Ledger) AtFloor(ctx context.Context, workspaceID string) (bool, error) {
	if !l.enforce {
		return false, nil
	}
	a, p, err := l.current(ctx, workspaceID)
	return err == nil && remainingMinutes(a, p) <= 0 && remainingModel(a, p) <= 0 && a.BalanceMicros < 0 && a.BalanceMicros <= l.floor, err
}

// farOverCap reports that a cap was passed by as much as the floor: what runs has to stop too, like model calls (creditRoom).
func (l *Ledger) farOverCap(ctx context.Context, workspaceID, userID string) (bool, error) {
	caps, err := readCaps(ctx, l.store, workspaceID, userID, l.now())
	for _, c := range caps {
		if c.spentMicros >= c.capMicros-l.floor {
			return true, nil
		}
	}
	return false, err
}

// PlanOf is the plan whose limits hold for a workspace. enforced false: none does.
func (l *Ledger) PlanOf(ctx context.Context, workspaceID string) (plan Plan, enforced bool, err error) {
	if !l.enforce {
		return Plan{}, false, nil
	}
	_, plan, err = l.current(ctx, strings.TrimSpace(workspaceID))
	return plan, true, err
}
