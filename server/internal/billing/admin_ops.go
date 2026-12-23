package billing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// --- admin operations ---

func (l *Ledger) audit(workspaceID string, actor Actor, action, resource string, detail map[string]any) {
	kind := actor.Kind
	if kind == "" {
		kind = "system"
	}
	l.sink.Audit(telemetry.AuditEntry{
		Time: l.now().UTC(), WorkspaceID: workspaceID, ActorKind: kind, ActorID: actor.ID,
		Action: action, Resource: resource, Outcome: "allowed", Detail: detail,
	})
}

// TopUp adds purchased balance. A repeated idempotencyKey adds nothing the second time.
func (l *Ledger) TopUp(ctx context.Context, workspaceID string, amountMicros int64, note string, actor Actor, idempotencyKey string) (AccountView, error) {
	if amountMicros <= 0 || amountMicros > MaxTopUpMicros {
		return AccountView{}, fmt.Errorf("%w: top-up must be between $0.000001 and %s", ErrInvalidAmount, formatUSD(MaxTopUpMicros))
	}
	if idempotencyKey == "" {
		idempotencyKey = uuid.NewString()
	}
	key := "topup:" + workspaceID + ":" + idempotencyKey
	note = strings.TrimSpace(note)
	desc := "Balance top-up"
	if note != "" {
		desc = note
	}
	var added bool
	err := l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, a *db.BillingAccount, _ *db.BillingPlan, now time.Time) error {
		if exists, err := tx.LedgerKeyExists(ctx, key); err != nil || exists {
			return err
		}
		a.BalanceMicros += amountMicros
		_, inserted, err := tx.InsertLedger(ctx, db.BillingLedgerEntry{
			EntryType:      EntryTopUp,
			Source:         SourceBalance,
			AmountMicros:   amountMicros,
			UserID:         actor.ID,
			Description:    desc,
			Quantity:       map[string]any{"note": note},
			IdempotencyKey: key,
			CreatedAt:      now,
		})
		if err != nil {
			return err
		}
		if !inserted {
			return errDuplicate
		}
		added = true
		return nil
	})
	if err != nil && !errors.Is(err, errDuplicate) {
		return AccountView{}, err
	}
	if added {
		l.audit(workspaceID, actor, "billing.topup", "workspace:"+workspaceID, map[string]any{"amountMicros": amountMicros, "note": note})
		l.notify(workspaceID)
	}
	return l.GetAccount(ctx, workspaceID)
}

// ChangePlan moves the workspace to planID. The change applies now: a new monthly period
// starts with the new plan's full allowances (no Stripe, so nothing is charged or prorated).
// Changing to the current plan does nothing.
func (l *Ledger) ChangePlan(ctx context.Context, workspaceID, planID string, actor Actor) (AccountView, error) {
	planID = strings.TrimSpace(planID)
	newPlan, err := l.store.GetBillingPlan(ctx, planID)
	if errors.Is(err, db.ErrNotFound) {
		return AccountView{}, fmt.Errorf("%w: %q", ErrUnknownPlan, planID)
	}
	if err != nil {
		return AccountView{}, err
	}
	var from string
	err = l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		if a.PlanID == newPlan.ID {
			return nil
		}
		from = p.ID
		return l.applyPlan(ctx, tx, a, *p, newPlan, actor, fmt.Sprintf("Plan changed from %s to %s", p.Name, newPlan.Name), now)
	})
	if err != nil {
		return AccountView{}, err
	}
	if from != "" {
		l.audit(workspaceID, actor, "billing.plan_change", "workspace:"+workspaceID, map[string]any{"from": from, "to": newPlan.ID})
		l.notify(workspaceID)
	}
	return l.GetAccount(ctx, workspaceID)
}

// SetOutOfCreditsPolicy updates how a workspace behaves when its credits are exhausted:
// PolicyBlock ("block") or PolicyAllowOverdraft ("allow_overdraft").
func (l *Ledger) SetOutOfCreditsPolicy(ctx context.Context, workspaceID, policy string, actor Actor) (AccountView, error) {
	policy = strings.TrimSpace(policy)
	if policy != PolicyBlock && policy != PolicyAllowOverdraft {
		return AccountView{}, fmt.Errorf("%w: %q (use %q or %q)", ErrInvalidPolicy, policy, PolicyBlock, PolicyAllowOverdraft)
	}
	var prev string
	var changed bool
	err := l.withAccount(ctx, workspaceID, func(_ *db.BillingTx, a *db.BillingAccount, _ *db.BillingPlan, _ time.Time) error {
		if a.OutOfCreditsPolicy == policy {
			return nil
		}
		prev = a.OutOfCreditsPolicy
		a.OutOfCreditsPolicy = policy
		changed = true
		return nil
	})
	if err != nil {
		return AccountView{}, err
	}
	if changed {
		l.audit(workspaceID, actor, "billing.policy_change", "workspace:"+workspaceID, map[string]any{"from": prev, "to": policy})
		l.notify(workspaceID)
	}
	return l.GetAccount(ctx, workspaceID)
}

func normalizeBillingInterval(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case IntervalMonthly, "month":
		return IntervalMonthly, nil
	case IntervalAnnual, "year", "yearly":
		return IntervalAnnual, nil
	default:
		return "", fmt.Errorf("%w: %q (use %q or %q)", ErrInvalidInterval, raw, IntervalMonthly, IntervalAnnual)
	}
}

// SetStripeLink persists non-empty Stripe customer, subscription, price, and billing interval
// metadata on the workspace billing account under WithBillingAccountLock. Empty arguments
// preserve existing values so credits top-ups do not clear an active subscription.
func (l *Ledger) SetStripeLink(ctx context.Context, workspaceID, customerID, subscriptionID, priceID, interval string) error {
	if strings.TrimSpace(workspaceID) == "" {
		return errors.New("billing: workspace id is required")
	}
	customerID = strings.TrimSpace(customerID)
	subscriptionID = strings.TrimSpace(subscriptionID)
	priceID = strings.TrimSpace(priceID)
	normInterval, err := normalizeBillingInterval(interval)
	if err != nil {
		return err
	}
	var changed bool
	err = l.withAccount(ctx, workspaceID, func(_ *db.BillingTx, a *db.BillingAccount, _ *db.BillingPlan, _ time.Time) error {
		if customerID != "" && a.StripeCustomerID != customerID {
			a.StripeCustomerID = customerID
			changed = true
		}
		if subscriptionID != "" && a.StripeSubscriptionID != subscriptionID {
			a.StripeSubscriptionID = subscriptionID
			changed = true
		}
		if priceID != "" && a.StripePriceID != priceID {
			a.StripePriceID = priceID
			changed = true
		}
		if normInterval != "" && a.BillingInterval != normInterval {
			a.BillingInterval = normInterval
			changed = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		l.notify(workspaceID)
	}
	return nil
}

// ClearStripeSubscription clears subscription/price metadata when a Stripe subscription ends,
// preserving StripeCustomerID so past invoices stay accessible in the billing portal. When
// subscriptionID is non-empty, only clears if it matches the currently stored subscription.
func (l *Ledger) ClearStripeSubscription(ctx context.Context, workspaceID, subscriptionID string) error {
	if strings.TrimSpace(workspaceID) == "" {
		return errors.New("billing: workspace id is required")
	}
	subscriptionID = strings.TrimSpace(subscriptionID)
	var changed bool
	err := l.withAccount(ctx, workspaceID, func(_ *db.BillingTx, a *db.BillingAccount, _ *db.BillingPlan, _ time.Time) error {
		if subscriptionID != "" && a.StripeSubscriptionID != "" && a.StripeSubscriptionID != subscriptionID {
			return nil
		}
		if a.StripeSubscriptionID != "" || a.StripePriceID != "" || a.BillingInterval != IntervalMonthly {
			a.StripeSubscriptionID = ""
			a.StripePriceID = ""
			a.BillingInterval = IntervalMonthly
			changed = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		l.notify(workspaceID)
	}
	return nil
}

func (l *Ledger) applyPlan(ctx context.Context, tx *db.BillingTx, a *db.BillingAccount, oldPlan, newPlan db.BillingPlan, actor Actor, desc string, now time.Time) error {
	a.PlanID = newPlan.ID
	a.PeriodStart, a.PeriodEnd = now, addMonths(now, 1)
	a.MachineMinutesUsed, a.ModelMicrosUsed = 0, 0
	if _, _, err := tx.InsertLedger(ctx, db.BillingLedgerEntry{
		EntryType:      EntryPlanChange,
		UserID:         actor.ID,
		Description:    desc,
		Quantity:       map[string]any{"from": oldPlan.ID, "to": newPlan.ID},
		IdempotencyKey: "plan_change:" + a.WorkspaceID + ":" + uuid.NewString(),
		CreatedAt:      now,
	}); err != nil {
		return err
	}
	return l.insertPlanGrant(ctx, tx, a.WorkspaceID, newPlan, a.PeriodStart, a.PeriodEnd, now,
		"plan_grant:"+a.WorkspaceID+":"+uuid.NewString())
}

// SeedDefaultPlan puts a workspace that is on free and has never changed plan on planID
// (TON618_BILLING_DEFAULT_PLAN, "lite" by default in local mode, so local cloud machines work
// out of the box). A workspace an admin has moved, including back to free, is left alone.
// An empty planID or "free" does nothing.
func (l *Ledger) SeedDefaultPlan(ctx context.Context, workspaceID, planID string) error {
	planID = strings.ToLower(strings.TrimSpace(planID))
	if planID == "" || planID == PlanFree {
		return nil
	}
	return l.withAccountOpts(ctx, workspaceID, false, false, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		seeded, err := l.seedPlanLocked(ctx, tx, a, p, planID, now)
		if err != nil || !seeded {
			return err
		}
		a.UpdatedAt = now
		return tx.SaveAccount(ctx, *a)
	})
}

// Never replace a previous grant or an explicit downgrade, including on restart.
func (l *Ledger) seedPlanLocked(ctx context.Context, tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, planID string, now time.Time) (bool, error) {
	if a.PlanID != PlanFree {
		return false, nil
	}
	for _, kind := range []string{EntryPlanChange, EntryPlanGrant} {
		if changed, err := tx.LedgerHasEntryType(ctx, kind); err != nil || changed {
			return false, err
		}
	}
	newPlan, err := tx.Plan(ctx, planID)
	if errors.Is(err, db.ErrNotFound) {
		return false, fmt.Errorf("%w: %q", ErrUnknownPlan, planID)
	}
	if err != nil {
		return false, err
	}
	if err := l.applyPlan(ctx, tx, a, *p, newPlan, Actor{Kind: "system"}, "Default plan: "+newPlan.Name, now); err != nil {
		return false, err
	}
	*p = newPlan
	return true, nil
}

// ListLedger returns ledger entries newest first; before pages below an entry id.
func (l *Ledger) ListLedger(ctx context.Context, workspaceID string, threads ThreadsForReader, limit int, before int64) ([]LedgerEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	entries, err := l.store.ListBillingLedger(ctx, workspaceID, limit, before)
	if err != nil {
		return nil, err
	}
	return forReader(ctx, threads, entries)
}

// UsageGroups are the supported UsageReport groupings.
var UsageGroups = []string{"day", "model", "machine", "thread", "member"}

// UsageReport sums machine time and model usage in [from, to) grouped by day, model, machine,
// thread or member. Zero from/to default to the current period start and now. The totals are the whole workspace's; by thread,
// threads says which ones are named.
func (l *Ledger) UsageReport(ctx context.Context, workspaceID string, threads ThreadsForReader, from, to time.Time, groupBy string) (UsageReport, error) {
	if groupBy == "" {
		groupBy = "day"
	}
	valid := false
	for _, g := range UsageGroups {
		valid = valid || g == groupBy
	}
	if !valid {
		return UsageReport{}, fmt.Errorf("%w: %q (use %s)", ErrInvalidGroup, groupBy, strings.Join(UsageGroups, ", "))
	}
	if from.IsZero() {
		acct, _, err := l.current(ctx, workspaceID)
		if err != nil {
			return UsageReport{}, err
		}
		from = acct.PeriodStart
	}
	if to.IsZero() {
		to = l.now()
	}
	from, to = from.UTC(), to.UTC()
	if !to.After(from) {
		return UsageReport{}, fmt.Errorf("%w: from must be before to", ErrInvalidRange)
	}
	rows, err := l.store.BillingUsageRows(ctx, workspaceID, from, to, groupBy)
	if err != nil {
		return UsageReport{}, err
	}
	if groupBy == "thread" {
		named, labels, err := byThread(ctx, threads, rows)
		if err != nil {
			return UsageReport{}, err
		}
		report := buildUsageReport(from, to, groupBy, named, labels)
		report.Totals = buildUsageReport(from, to, groupBy, rows, nil).Totals
		return report, nil
	}
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Key != "" {
			keys = append(keys, r.Key)
		}
	}
	labels, err := l.store.BillingUsageLabels(ctx, groupBy, keys)
	if err != nil {
		return UsageReport{}, err
	}
	return buildUsageReport(from, to, groupBy, rows, labels), nil
}

func buildUsageReport(from, to time.Time, groupBy string, rows []db.BillingUsageRow, labels map[string]string) UsageReport {
	report := UsageReport{From: from, To: to, GroupBy: groupBy, Totals: UsageBucket{Key: "total"}, Buckets: make([]UsageBucket, 0, len(rows))}
	for _, r := range rows {
		b := UsageBucket{
			Key: r.Key, Label: labels[r.Key],
			MachineMinutes: r.MachineMinutes, AwakeSeconds: r.AwakeSeconds,
			MachineMicros: r.MachineMicros, ModelMicros: r.ModelMicros,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, BYOKTokens: r.BYOKTokens,
		}
		report.Buckets = append(report.Buckets, b)
		report.Totals.MachineMinutes += b.MachineMinutes
		report.Totals.AwakeSeconds += b.AwakeSeconds
		report.Totals.MachineMicros += b.MachineMicros
		report.Totals.ModelMicros += b.ModelMicros
		report.Totals.InputTokens += b.InputTokens
		report.Totals.OutputTokens += b.OutputTokens
		report.Totals.BYOKTokens += b.BYOKTokens
	}
	return report
}
