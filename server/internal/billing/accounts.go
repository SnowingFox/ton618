package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// --- accounts and periods ---

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// addMonths adds n calendar months, clamping the day to the target month's length (Jan 31
// + 1 month = Feb 28/29, not Mar 3).
func addMonths(t time.Time, n int) time.Time {
	t = t.UTC()
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}

// nextPeriod returns the monthly period containing now (now ≥ end) that follows [start,
// end). Periods keep start's day of month; the new one never begins before end, so no time
// is skipped or counted twice.
func nextPeriod(start, end, now time.Time) (time.Time, time.Time) {
	for k := 0; k < 12*100; k++ {
		s, e := addMonths(start, k), addMonths(start, k+1)
		if !now.Before(e) {
			continue
		}
		if s.Before(end) {
			s = end
		}
		return s, e
	}
	s := monthStart(now)
	return s, addMonths(s, 1)
}

type lockedFn func(tx *db.BillingTx, acct *db.BillingAccount, plan *db.BillingPlan, now time.Time) error

// withAccount runs fn under the workspace account lock after rolling the period over, then
// saves the account. The account is created on first use.
func (l *Ledger) withAccount(ctx context.Context, workspaceID string, fn lockedFn) error {
	return l.withAccountOpts(ctx, workspaceID, true, true, fn)
}

func (l *Ledger) withAccountOpts(ctx context.Context, workspaceID string, autoSeed, alwaysSave bool, fn lockedFn) error {
	locked := false
	run := func() error {
		return l.store.WithBillingAccountLock(ctx, workspaceID, func(tx *db.BillingTx, acct db.BillingAccount) error {
			locked = true
			plan, err := tx.Plan(ctx, acct.PlanID)
			if err != nil {
				return fmt.Errorf("billing plan %q: %w", acct.PlanID, err)
			}
			now := l.now().UTC()
			dirty := alwaysSave
			// Most sign-ups already have a Free row. Seed under its lock before the first
			// read or debit, including rows lazily created by EnsureBillingAccount below.
			if autoSeed && l.defaultPlan != "" && acct.PlanID == PlanFree {
				seeded, err := l.seedPlanLocked(ctx, tx, &acct, &plan, l.defaultPlan, now)
				if err != nil {
					return err
				}
				dirty = dirty || seeded
			}
			if !now.Before(acct.PeriodEnd) {
				if err := l.rollover(ctx, tx, &acct, plan, now); err != nil {
					return err
				}
				dirty = true
			}
			if dirty {
				acct.UpdatedAt = now
			}
			if err := fn(tx, &acct, &plan, now); err != nil {
				return err
			}
			if !dirty {
				return nil
			}
			return tx.SaveAccount(ctx, acct)
		})
	}
	err := run()
	if errors.Is(err, db.ErrNotFound) && !locked {
		start := monthStart(l.now())
		if eerr := l.store.EnsureBillingAccount(ctx, workspaceID, start, addMonths(start, 1)); eerr != nil {
			return eerr
		}
		err = run()
	}
	return err
}

// rollover starts the period containing now when the stored one has ended: used counters
// reset, and the ledger records the reset and the new period's included allowances.
func (l *Ledger) rollover(ctx context.Context, tx *db.BillingTx, acct *db.BillingAccount, plan db.BillingPlan, now time.Time) error {
	if now.Before(acct.PeriodEnd) {
		return nil
	}
	start, end := nextPeriod(acct.PeriodStart, acct.PeriodEnd, now)
	prevMinutes, prevModel := acct.MachineMinutesUsed, acct.ModelMicrosUsed
	acct.PeriodStart, acct.PeriodEnd = start, end
	acct.MachineMinutesUsed, acct.ModelMicrosUsed = 0, 0

	if _, _, err := tx.InsertLedger(ctx, db.BillingLedgerEntry{
		EntryType:   EntryPeriodReset,
		Description: fmt.Sprintf("New period %s – %s", start.Format("Jan 2"), end.Format("Jan 2, 2006")),
		Quantity: map[string]any{
			"previousMachineMinutesUsed": prevMinutes,
			"previousModelMicrosUsed":    prevModel,
			"periodStart":                start,
			"periodEnd":                  end,
		},
		IdempotencyKey: fmt.Sprintf("period_reset:%s:%d", acct.WorkspaceID, start.Unix()),
		CreatedAt:      now,
	}); err != nil {
		return err
	}
	return l.insertPlanGrant(ctx, tx, acct.WorkspaceID, plan, start, end, now,
		fmt.Sprintf("plan_grant:%s:%d", acct.WorkspaceID, start.Unix()))
}

func (l *Ledger) insertPlanGrant(ctx context.Context, tx *db.BillingTx, workspaceID string, plan db.BillingPlan, start, end, now time.Time, key string) error {
	if plan.IncludedMachineMinutes <= 0 && plan.IncludedModelMicros <= 0 {
		return nil
	}
	_, _, err := tx.InsertLedger(ctx, db.BillingLedgerEntry{
		EntryType: EntryPlanGrant,
		Description: fmt.Sprintf("%s plan: %d machine minutes and %s model credits until %s",
			plan.Name, plan.IncludedMachineMinutes, formatUSD(plan.IncludedModelMicros), end.Format("Jan 2, 2006")),
		Quantity: map[string]any{
			"planId":                 plan.ID,
			"includedMachineMinutes": plan.IncludedMachineMinutes,
			"includedModelMicros":    plan.IncludedModelMicros,
			"periodStart":            start,
			"periodEnd":              end,
		},
		IdempotencyKey: key,
		CreatedAt:      now,
	})
	return err
}

// current returns the account and plan, rolling the period over (under the lock) only when
// it has ended, the account doesn't exist yet or a server default may apply.
func (l *Ledger) current(ctx context.Context, workspaceID string) (db.BillingAccount, db.BillingPlan, error) {
	acct, err := l.store.GetBillingAccount(ctx, workspaceID)
	if err == nil && l.now().Before(acct.PeriodEnd) {
		needsSeed := false
		if l.defaultPlan != "" && acct.PlanID == PlanFree {
			hasHistory, herr := l.store.BillingLedgerHasEntryTypes(ctx, workspaceID, EntryPlanChange, EntryPlanGrant)
			if herr != nil {
				return db.BillingAccount{}, db.BillingPlan{}, herr
			}
			needsSeed = !hasHistory
		}
		if !needsSeed {
			plan, perr := l.store.GetBillingPlan(ctx, acct.PlanID)
			if perr != nil {
				return db.BillingAccount{}, db.BillingPlan{}, fmt.Errorf("billing plan %q: %w", acct.PlanID, perr)
			}
			return acct, plan, nil
		}
	}
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return db.BillingAccount{}, db.BillingPlan{}, err
	}
	var outAcct db.BillingAccount
	var outPlan db.BillingPlan
	err = l.withAccountOpts(ctx, workspaceID, true, false, func(_ *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, _ time.Time) error {
		outAcct, outPlan = *a, *p
		return nil
	})
	return outAcct, outPlan, err
}

// Enforced reports whether credits gate billed work on this server.
func (l *Ledger) Enforced() bool { return l.enforce }

func remainingMinutes(a db.BillingAccount, p db.BillingPlan) int64 {
	return max(0, p.IncludedMachineMinutes-a.MachineMinutesUsed)
}

func remainingModel(a db.BillingAccount, p db.BillingPlan) int64 {
	return max(0, p.IncludedModelMicros-a.ModelMicrosUsed)
}

func (l *Ledger) view(ctx context.Context, a db.BillingAccount, p db.BillingPlan) AccountView {
	awake := 0
	if l.awakeMemory != nil {
		awake = l.awakeMemory(ctx, a.WorkspaceID)
	}
	interval := a.BillingInterval
	if interval == "" {
		interval = IntervalMonthly
	}
	return AccountView{
		WorkspaceID:            a.WorkspaceID,
		PlanID:                 a.PlanID,
		Plan:                   p,
		PeriodStart:            a.PeriodStart,
		PeriodEnd:              a.PeriodEnd,
		MachineMinutesUsed:     a.MachineMinutesUsed,
		MachineMinutesIncluded: p.IncludedMachineMinutes,
		ModelMicrosUsed:        a.ModelMicrosUsed,
		ModelMicrosIncluded:    p.IncludedModelMicros,
		BalanceMicros:          a.BalanceMicros,
		BillingInterval:        interval,
		StripeConfigured:       l.stripeConfigured,
		HasStripeCustomer:      a.StripeCustomerID != "",
		StripeCustomerID:       a.StripeCustomerID,
		StripeSubscriptionID:   a.StripeSubscriptionID,
		AwakeMemoryGB:          awake,
		BillingEnforced:        l.enforce,
		DefaultPlan:            l.defaultPlan,
		OfficialRoutes:         l.officialRoutes,
		OutOfCredits:           l.nothingPaid(a, p),
		UpdatedAt:              a.UpdatedAt,
	}
}

// GetAccount returns the workspace's billing account (rolling the period over if due). On a server that doesn't enforce billing
// nothing is included, and used is all that was used: what is counted against the plan stops where the plan ends.
func (l *Ledger) GetAccount(ctx context.Context, workspaceID string) (AccountView, error) {
	acct, plan, err := l.current(ctx, workspaceID)
	if err != nil {
		return AccountView{}, err
	}
	out := l.view(ctx, acct, plan)
	if !l.enforce {
		use, err := l.store.BillingUseBetween(ctx, acct.WorkspaceID, acct.PeriodStart, acct.PeriodEnd)
		if err != nil {
			return AccountView{}, err
		}
		out.MachineMinutesUsed, out.MachineMinutesIncluded = ceilDiv(use.UnitSeconds, 60), 0
		out.ModelMicrosUsed, out.ModelMicrosIncluded = use.ModelMicros, 0
	}
	return out, nil
}

// PlanID is the plan of the workspace, also on a server where its limits don't hold.
func (l *Ledger) PlanID(ctx context.Context, workspaceID string) (string, error) {
	acct, _, err := l.current(ctx, workspaceID)
	return acct.PlanID, err
}

// ListPlans returns all plans in display order.
func (l *Ledger) ListPlans(ctx context.Context) ([]Plan, error) {
	return l.store.ListBillingPlans(ctx)
}

func formatUSD(micros int64) string {
	sign := ""
	if micros < 0 {
		sign, micros = "-", -micros
	}
	cents := (micros + 5_000) / 10_000
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
