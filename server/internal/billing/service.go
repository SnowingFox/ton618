package billing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Plan ids (billing_plans.id).
const (
	PlanFree       = "free"
	PlanLite       = "lite"
	PlanPro        = "pro"
	PlanMax        = "max"
	PlanEnterprise = "enterprise"
)

// Ledger entry types (billing_ledger.entry_type).
const (
	EntryMachineTime = "machine_time"
	EntryModelUsage  = "model_usage"
	EntryTopUp       = "topup"
	EntryPlanChange  = "plan_change"
	EntryPlanGrant   = "plan_grant"
	EntryAdjustment  = "adjustment"
	EntryPeriodReset = "period_reset"
)

// Ledger sources (billing_ledger.source): where a debit was drawn from.
const (
	SourceIncludedMinutes = "included_minutes"
	SourceIncludedModel   = "included_model"
	SourceBalance         = "balance"
	SourceExternal        = "external"
)

// Out-of-credits policies (billing_accounts.out_of_credits_policy).
const (
	PolicyBlock          = "block"
	PolicyAllowOverdraft = "allow_overdraft"
)

// Billing intervals (billing_accounts.billing_interval).
const (
	IntervalMonthly = "monthly"
	IntervalAnnual  = "annual"
)

// Admission codes.
const (
	CodeNoPlan         = "no_plan"
	CodePlanSizeLocked = "plan_size_locked"
	CodeMemoryCap      = "memory_cap"
	CodeOutOfCredits   = "out_of_credits"
	CodeUnknownSize    = "unknown_size"
	CodeUnavailable    = "billing_unavailable"
)

// BalanceOnlyMemoryCapGB is the awake-memory cap of a workspace with purchased balance and no
// plan; it may start the sizes Lite can ("Purchased balance, no plan: 128 GB").
const BalanceOnlyMemoryCapGB = 128

// MaxTopUpMicros bounds one top-up ($1,000,000).
const MaxTopUpMicros int64 = 1_000_000 * MicrosPerUSD

// DefaultBroadcastInterval throttles billing.updated to one event per workspace per interval.
const DefaultBroadcastInterval = 5 * time.Second

// DefaultWindDown is the charge after each sleep when a wind-down tick carries no duration.
const DefaultWindDown = 2 * time.Minute

var (
	ErrUnknownPlan     = errors.New("unknown billing plan")
	ErrUnknownSize     = errors.New("unknown machine size")
	ErrInvalidAmount   = errors.New("invalid amount")
	ErrInvalidRange    = errors.New("invalid usage range")
	ErrInvalidGroup    = errors.New("invalid usage grouping")
	ErrInvalidPolicy   = errors.New("invalid out-of-credits policy")
	ErrInvalidInterval = errors.New("invalid billing interval")
)

// planRank orders plans for size eligibility (machines.Size.MinPlan).
var planRank = map[string]int{PlanFree: 0, PlanLite: 1, PlanPro: 2, PlanMax: 3, PlanEnterprise: 4}

// Plan is a billing plan (JSON: @galaxia/core/protocol BillingPlan).
type Plan = db.BillingPlan

// LedgerEntry is one ledger row (JSON: @galaxia/core/protocol LedgerEntry).
type LedgerEntry = db.BillingLedgerEntry

// Size is what billing needs from a machine size. main.go fills Options.Sizes from
// machines.Sizes; billing doesn't import machines because the machine controller imports
// billing.
type Size struct {
	ID                      string
	Label                   string
	MemoryGB                int
	MachineMinutesPerMinute int
	MinPlan                 string
}

// Actor is who performed an admin operation (audit + ledger user_id).
type Actor struct {
	Kind string // local_owner|user|system
	ID   string
}

// AccountView is the workspace billing account as the API returns it (JSON:
// @galaxia/core/protocol BillingAccount).
type AccountView struct {
	WorkspaceID            string    `json:"workspaceId"`
	PlanID                 string    `json:"planId"`
	Plan                   Plan      `json:"plan"`
	PeriodStart            time.Time `json:"periodStart"`
	PeriodEnd              time.Time `json:"periodEnd"`
	MachineMinutesUsed     int64     `json:"machineMinutesUsed"`
	MachineMinutesIncluded int64     `json:"machineMinutesIncluded"`
	ModelMicrosUsed        int64     `json:"modelMicrosUsed"`
	ModelMicrosIncluded    int64     `json:"modelMicrosIncluded"`
	BalanceMicros          int64     `json:"balanceMicros"`
	OutOfCreditsPolicy     string    `json:"outOfCreditsPolicy"`
	BillingInterval        string    `json:"billingInterval,omitempty"`
	StripeConfigured       bool      `json:"stripeConfigured,omitempty"`
	HasStripeCustomer      bool      `json:"hasStripeCustomer,omitempty"`
	StripeCustomerID       string    `json:"-"`
	StripeSubscriptionID   string    `json:"-"`
	AwakeMemoryGB          int       `json:"awakeMemoryGb"`
	// BillingEnforced: this server charges credits (hosted galaxia). False on a self-hosted
	// server, where nothing is gated and OutOfCredits is always false (TON-92).
	BillingEnforced bool   `json:"billingEnforced"`
	DefaultPlan     string `json:"defaultPlan"`
	OfficialRoutes  bool   `json:"officialRoutes"`
	// OutOfCredits: billing is enforced, the workspace doesn't overdraw, and included machine
	// minutes, included model credits and balance are all used up. It only ever limits what
	// galaxia bills (Official models and cloud machines), never a user's own subscription or key.
	OutOfCredits bool      `json:"outOfCredits"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// UsageBucket is one group of a usage report (JSON: BillingUsageBucket).
type UsageBucket struct {
	Key            string `json:"key"`
	Label          string `json:"label,omitempty"`
	MachineMinutes int64  `json:"machineMinutes"`
	AwakeSeconds   int64  `json:"awakeSeconds"`
	MachineMicros  int64  `json:"machineMicros"`
	ModelMicros    int64  `json:"modelMicros"`
	InputTokens    int64  `json:"inputTokens"`
	OutputTokens   int64  `json:"outputTokens"`
	BYOKTokens     int64  `json:"byokTokens"`
}

// UsageReport is spend over a window (JSON: BillingUsageReport). Micro amounts are what was
// drawn from credits (included model credits and balance); included machine minutes show in
// MachineMinutes only.
type UsageReport struct {
	From    time.Time     `json:"from"`
	To      time.Time     `json:"to"`
	GroupBy string        `json:"groupBy"`
	Totals  UsageBucket   `json:"totals"`
	Buckets []UsageBucket `json:"buckets"`
}

// Options configures a Ledger. Everything is optional.
type Options struct {
	// Sizes is the machine size table (from machines.Sizes). Machine usage without an explicit
	// MachineMinutes and AdmitMachine need it.
	Sizes []Size
	// AwakeMemory returns the GB of memory the workspace's awake machines use (account view;
	// AdmitMachine when the caller passes a negative awakeMemoryGB).
	AwakeMemory func(ctx context.Context, workspaceID string) int
	// Broadcast publishes workspace events (realtime.Hub.BroadcastWorkspaceEvent).
	Broadcast         func(protocol.WorkspaceEvent)
	BroadcastInterval time.Duration // default 5s
	Telemetry         telemetry.Sink
	Now               func() time.Time
	WindDown          time.Duration // default 2m
	// StripeConfigured reports whether Stripe Checkout / Billing Portal is enabled.
	StripeConfigured bool
	// NotEnforced turns credit enforcement off (self-hosted servers; TON-92): the ledger still
	// meters everything, but admits everything and never reports a workspace out of credits.
	// The zero value enforces, as a hosted galaxia does: credits gate Official models and
	// cloud machines.
	NotEnforced bool
	// DefaultPlan applies only to Free accounts with no previous change or grant.
	DefaultPlan       string
	OfficialRoutesOff bool
}

// Ledger implements Service on the billing tables: lazy monthly periods, drawdown
// order (included machine minutes → included model credits → purchased balance), admission,
// and the admin operations behind /api/billing. Every balance or allowance change runs in one
// transaction holding the workspace account row lock, so ticks and top-ups serialize and the
// ledger always explains the balance: balance_micros == SUM(amount_micros WHERE source =
// 'balance').
type Ledger struct {
	store            *db.DB
	sizes            []Size
	awakeMemory      func(ctx context.Context, workspaceID string) int
	sink             telemetry.Sink
	now              func() time.Time
	windDown         time.Duration
	stripeConfigured bool
	enforce          bool
	defaultPlan      string
	officialRoutes   bool
	notifier         *throttle
	// cloud reports whether Cloud is on (SetCloudEnabled): the usage summary's Cloud block.
	cloud cloudGate
}

var _ Service = (*Ledger)(nil)

// NewLedger builds the billing service over store.
func NewLedger(store *db.DB, opts Options) *Ledger {
	defaultPlan := strings.ToLower(strings.TrimSpace(opts.DefaultPlan))
	if _, ok := planRank[defaultPlan]; !ok || defaultPlan == PlanFree {
		defaultPlan = ""
	}
	l := &Ledger{
		store:            store,
		sizes:            append([]Size(nil), opts.Sizes...),
		awakeMemory:      opts.AwakeMemory,
		sink:             opts.Telemetry,
		now:              opts.Now,
		windDown:         opts.WindDown,
		stripeConfigured: opts.StripeConfigured,
		enforce:          !opts.NotEnforced,
		defaultPlan:      defaultPlan,
		officialRoutes:   !opts.OfficialRoutesOff,
	}
	if l.sink == nil {
		l.sink = telemetry.NoopSink{}
	}
	if l.now == nil {
		l.now = time.Now
	}
	if l.windDown <= 0 {
		l.windDown = DefaultWindDown
	}
	interval := opts.BroadcastInterval
	if interval <= 0 {
		interval = DefaultBroadcastInterval
	}
	if opts.Broadcast != nil {
		broadcast := opts.Broadcast
		l.notifier = newThrottle(interval, func(wsID string) {
			broadcast(protocol.WorkspaceEvent{WorkspaceID: wsID, Type: "billing.updated"})
		})
	}
	return l
}

// AwakeMemoryFromDB returns an Options.AwakeMemory that sums the memory of the workspace's
// machines in awakeStates (machines.State.Awake) from the machines table. Errors count as
// 0 GB so a database hiccup never blocks the account view.
func AwakeMemoryFromDB(store *db.DB, sizes []Size, awakeStates []string) func(context.Context, string) int {
	bySize := MemoryBySize(sizes)
	states := append([]string(nil), awakeStates...)
	return func(ctx context.Context, workspaceID string) int {
		gb, err := store.BillingAwakeMemoryGB(ctx, workspaceID, bySize, states)
		if err != nil {
			return 0
		}
		return gb
	}
}

// MemoryBySize maps size ids to memory GB (for db.BillingAwakeMemoryGB).
func MemoryBySize(sizes []Size) map[string]int {
	out := make(map[string]int, len(sizes))
	for _, s := range sizes {
		out[s.ID] = s.MemoryGB
	}
	return out
}

func (l *Ledger) size(id string) (Size, int, bool) {
	for i, s := range l.sizes {
		if s.ID == id {
			return s, i, true
		}
	}
	return Size{}, -1, false
}

func (l *Ledger) notify(workspaceID string) {
	if l.notifier != nil {
		l.notifier.notify(workspaceID)
	}
}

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

// mayOverdraw reports whether a account may spend past its credits: always on a server that
// doesn't enforce billing, else when the workspace chose allow_overdraft.
func (l *Ledger) mayOverdraw(a db.BillingAccount) bool {
	return !l.enforce || a.OutOfCreditsPolicy == PolicyAllowOverdraft
}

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
		OutOfCreditsPolicy:     a.OutOfCreditsPolicy,
		BillingInterval:        interval,
		StripeConfigured:       l.stripeConfigured,
		HasStripeCustomer:      a.StripeCustomerID != "",
		StripeCustomerID:       a.StripeCustomerID,
		StripeSubscriptionID:   a.StripeSubscriptionID,
		AwakeMemoryGB:          awake,
		BillingEnforced:        l.enforce,
		DefaultPlan:            l.defaultPlan,
		OfficialRoutes:         l.officialRoutes,
		OutOfCredits: !l.mayOverdraw(a) &&
			remainingMinutes(a, p) <= 0 && remainingModel(a, p) <= 0 && a.BalanceMicros <= 0,
		UpdatedAt: a.UpdatedAt,
	}
}

// GetAccount returns the workspace's billing account (rolling the period over if due).
func (l *Ledger) GetAccount(ctx context.Context, workspaceID string) (AccountView, error) {
	acct, plan, err := l.current(ctx, workspaceID)
	if err != nil {
		return AccountView{}, err
	}
	return l.view(ctx, acct, plan), nil
}

// ListPlans returns all plans in display order.
func (l *Ledger) ListPlans(ctx context.Context) ([]Plan, error) {
	return l.store.ListBillingPlans(ctx)
}

// --- drawdown ---

// credits is how a cost in micro-USD was paid.
type credits struct {
	fromModel   int64 // included model credits
	fromBalance int64 // purchased balance (may overdraw under allow_overdraft)
	unbilled    int64 // block policy: what neither could cover
}

// drawCredits pays cost from included model credits, then balance. Under the block policy
// the balance never goes below zero; the shortfall is returned as unbilled. (A server that
// doesn't enforce billing still draws this way: usage is metered, the balance never goes
// negative, and nothing is refused.)
func drawCredits(a *db.BillingAccount, p db.BillingPlan, cost int64) credits {
	var c credits
	if cost <= 0 {
		return c
	}
	c.fromModel = min(cost, remainingModel(*a, p))
	a.ModelMicrosUsed += c.fromModel
	rest := cost - c.fromModel
	if rest <= 0 {
		return c
	}
	if a.OutOfCreditsPolicy == PolicyAllowOverdraft {
		c.fromBalance = rest
	} else {
		c.fromBalance = min(rest, max(0, a.BalanceMicros))
		c.unbilled = rest - c.fromBalance
	}
	a.BalanceMicros -= c.fromBalance
	return c
}

// writeEntries inserts entries; the first carries key, later ones key#source. It reports
// false when the first insert hit an existing key (a duplicate tick raced past the check).
func writeEntries(ctx context.Context, tx *db.BillingTx, key string, entries []db.BillingLedgerEntry) (bool, error) {
	for i, e := range entries {
		e.IdempotencyKey = key
		if i > 0 {
			e.IdempotencyKey = key + "#" + e.Source
		}
		_, inserted, err := tx.InsertLedger(ctx, e)
		if err != nil {
			return false, err
		}
		if !inserted && i == 0 {
			return false, nil
		}
	}
	return true, nil
}

// errDuplicate rolls back a transaction whose idempotency key already exists.
var errDuplicate = errors.New("duplicate ledger key")

// RecordMachineUsage bills one awake window of a machine. Machine minutes are
// ceil(awake seconds / 60) × the size's minutes per minute unless MachineMinutes is set. They
// come from included minutes first; the rest costs OverageMicrosPerMachineMinute each (the
// foundation constant, 1,666 µ$ — $0.10 per 60 machine minutes truncated to whole micros),
// paid from included model credits, then balance. Windows that overlap what the machine's meter
// cursor has already billed are trimmed. Idempotent on IdempotencyKey.
func (l *Ledger) RecordMachineUsage(ctx context.Context, u MachineUsage) error {
	if strings.TrimSpace(u.WorkspaceID) == "" {
		return errors.New("billing: machine usage needs a workspace id")
	}
	key := u.IdempotencyKey
	if key == "" {
		key = "machine:" + u.MachineID + ":" + uuid.NewString()
	}
	var billed bool
	var unbilled int64
	err := l.withAccount(ctx, u.WorkspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		if exists, err := tx.LedgerKeyExists(ctx, key); err != nil || exists {
			return err
		}
		from, to := u.From.UTC(), u.To.UTC()
		awake, minutes := u.AwakeSeconds, u.MachineMinutes
		window := !from.IsZero() && to.After(from)
		if window && u.MachineID != "" && !u.WindDown {
			cursor, ok, err := tx.MeterCursor(ctx, u.MachineID)
			if err != nil {
				return err
			}
			if ok && cursor.After(from) {
				if !to.After(cursor) {
					return nil
				}
				from = cursor
				awake = int64(math.Ceil(to.Sub(from).Seconds()))
				minutes = 0
			}
		}
		if awake <= 0 && window {
			awake = int64(math.Ceil(to.Sub(from).Seconds()))
		}
		if awake <= 0 && u.WindDown {
			awake = int64(l.windDown / time.Second)
		}
		size, _, sizeOK := l.size(u.Size)
		if minutes <= 0 {
			if !sizeOK {
				return fmt.Errorf("%w: %q", ErrUnknownSize, u.Size)
			}
			minutes = (awake + 59) / 60 * int64(size.MachineMinutesPerMinute)
		}
		if minutes <= 0 {
			return nil
		}

		quantity := map[string]any{"size": u.Size, "awakeSeconds": awake}
		if window {
			quantity["from"], quantity["to"] = from, to
		}
		if u.WindDown {
			quantity["windDown"] = true
		}
		label := u.Size
		if sizeOK && size.Label != "" {
			label = size.Label
		}
		desc := fmt.Sprintf("%s machine, %s awake", label, formatSeconds(awake))
		if u.WindDown {
			desc = fmt.Sprintf("%s machine, %s wind-down", label, formatSeconds(awake))
		}
		base := db.BillingLedgerEntry{
			EntryType: EntryMachineTime,
			MachineID: u.MachineID,
			ThreadID:  u.ThreadID,
			CreatedAt: now,
		}
		entries := make([]db.BillingLedgerEntry, 0, 3)
		fromIncluded := min(minutes, remainingMinutes(*a, *p))
		a.MachineMinutesUsed += fromIncluded
		if fromIncluded > 0 {
			e := base
			e.Source, e.MachineMinutes, e.Description = SourceIncludedMinutes, fromIncluded, desc
			e.Quantity = copyQuantity(quantity)
			entries = append(entries, e)
		}
		if over := minutes - fromIncluded; over > 0 {
			paid := drawCredits(a, *p, over*OverageMicrosPerMachineMinute)
			unbilled = paid.unbilled
			q := copyQuantity(quantity)
			q["overageMachineMinutes"] = over
			q["overageMicros"] = over * OverageMicrosPerMachineMinute
			overMinutes := over
			if paid.fromModel > 0 {
				e := base
				e.Source, e.AmountMicros, e.MachineMinutes, e.Description = SourceIncludedModel, -paid.fromModel, overMinutes, desc
				e.Quantity = copyQuantity(q)
				if len(entries) > 0 {
					// Wall awake time is counted once per tick, on the first row.
					delete(e.Quantity, "awakeSeconds")
				}
				entries = append(entries, e)
				overMinutes = 0
			}
			if paid.fromBalance > 0 || paid.unbilled > 0 {
				e := base
				e.Source, e.AmountMicros, e.MachineMinutes, e.Description = SourceBalance, -paid.fromBalance, overMinutes, desc
				e.Quantity = copyQuantity(q)
				if len(entries) > 0 {
					// Wall awake time is counted once per tick, on the first row.
					delete(e.Quantity, "awakeSeconds")
				}
				if paid.unbilled > 0 {
					e.Quantity["unbilledMicros"] = paid.unbilled
					e.Quantity["outOfCredits"] = true
				}
				entries = append(entries, e)
			}
		}
		ok, err := writeEntries(ctx, tx, key, entries)
		if err != nil {
			return err
		}
		if !ok {
			return errDuplicate
		}
		if window && u.MachineID != "" && !u.WindDown {
			if err := tx.SetMeterCursor(ctx, u.MachineID, to); err != nil {
				return err
			}
		}
		billed = true
		return nil
	})
	if errors.Is(err, errDuplicate) {
		return nil
	}
	if err != nil {
		return err
	}
	if billed {
		if unbilled > 0 {
			l.sink.Event(telemetry.Event{
				ID: uuid.NewString(), Type: "billing.usage", Source: "billing", Time: l.now().UTC(),
				WorkspaceID: u.WorkspaceID, MachineID: u.MachineID, ThreadID: u.ThreadID, Severity: "warn",
				Data: map[string]any{"kind": "machine_time", "unbilledMicros": unbilled, "reason": CodeOutOfCredits},
			})
		}
		l.notify(u.WorkspaceID)
	}
	return nil
}

// RecordModelUsage records one model call. BYOK usage is recorded at $0 (source external);
// otherwise the list cost comes from included model credits, then balance.
func (l *Ledger) RecordModelUsage(ctx context.Context, u ModelUsage) error {
	if strings.TrimSpace(u.WorkspaceID) == "" {
		return errors.New("billing: model usage needs a workspace id")
	}
	key := u.IdempotencyKey
	if key == "" {
		key = "model:" + uuid.NewString()
	}
	quantity := map[string]any{
		"inputTokens":      u.InputTokens,
		"outputTokens":     u.OutputTokens,
		"cacheReadTokens":  u.CacheReadTokens,
		"cacheWriteTokens": u.CacheWriteTokens,
		"costMicros":       u.CostMicros,
	}
	if u.Provider != "" {
		quantity["provider"] = u.Provider
	}
	var billed bool
	var unbilled int64
	err := l.withAccount(ctx, u.WorkspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		if exists, err := tx.LedgerKeyExists(ctx, key); err != nil || exists {
			return err
		}
		base := db.BillingLedgerEntry{
			EntryType: EntryModelUsage,
			ThreadID:  u.ThreadID,
			TurnID:    u.TurnID,
			UserID:    u.UserID,
			APIKeyID:  u.APIKeyID,
			ModelKey:  u.ModelKey,
			CreatedAt: now,
		}
		var entries []db.BillingLedgerEntry
		if u.BYOK {
			e := base
			e.Source, e.Description = SourceExternal, fmt.Sprintf("%s on your own key or subscription", modelLabel(u.ModelKey))
			e.Quantity = copyQuantity(quantity)
			e.Quantity["byok"] = true
			entries = append(entries, e)
		} else {
			desc := fmt.Sprintf("%s, %d in / %d out tokens", modelLabel(u.ModelKey), u.InputTokens, u.OutputTokens)
			paid := drawCredits(a, *p, max(0, u.CostMicros))
			unbilled = paid.unbilled
			if paid.fromModel > 0 || (paid.fromBalance == 0 && paid.unbilled == 0) {
				e := base
				e.Source, e.AmountMicros, e.Description = SourceIncludedModel, -paid.fromModel, desc
				e.Quantity = copyQuantity(quantity)
				entries = append(entries, e)
			}
			if paid.fromBalance > 0 || paid.unbilled > 0 {
				e := base
				e.Source, e.AmountMicros, e.Description = SourceBalance, -paid.fromBalance, desc
				e.Quantity = copyQuantity(quantity)
				if len(entries) > 0 {
					// Tokens are counted once per call, on the first row.
					e.Quantity = map[string]any{"costMicros": u.CostMicros}
				}
				if paid.unbilled > 0 {
					e.Quantity["unbilledMicros"] = paid.unbilled
					e.Quantity["outOfCredits"] = true
				}
				entries = append(entries, e)
			}
		}
		ok, err := writeEntries(ctx, tx, key, entries)
		if err != nil {
			return err
		}
		if !ok {
			return errDuplicate
		}
		billed = true
		return nil
	})
	if errors.Is(err, errDuplicate) {
		return nil
	}
	if err != nil {
		return err
	}
	if billed {
		if unbilled > 0 {
			l.sink.Event(telemetry.Event{
				ID: uuid.NewString(), Type: "billing.usage", Source: "billing", Time: l.now().UTC(),
				WorkspaceID: u.WorkspaceID, ThreadID: u.ThreadID, TurnID: u.TurnID, Severity: "warn",
				Data: map[string]any{"kind": "model_usage", "unbilledMicros": unbilled, "reason": CodeOutOfCredits},
			})
		}
		if !u.BYOK {
			l.notify(u.WorkspaceID)
		}
	}
	return nil
}

// --- admission ---

func (l *Ledger) deny(workspaceID, code, message string, data map[string]any) Admission {
	if data == nil {
		data = map[string]any{}
	}
	data["code"] = code
	l.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: "billing.admission_denied", Source: "billing", Time: l.now().UTC(),
		WorkspaceID: workspaceID, Severity: "warn", Data: data,
	})
	return Admission{Allowed: false, Code: code, Message: message}
}

// AdmitMachine checks that the workspace may wake a machine of size: a plan (or purchased
// balance, which acts like Lite), a plan that unlocks the size, room under the awake-memory
// cap, and credits left (included minutes, included model credits or balance; overdraft
// accounts always have credit). A negative awakeMemoryGB is looked up via Options.AwakeMemory.
func (l *Ledger) AdmitMachine(ctx context.Context, workspaceID, sizeID string, awakeMemoryGB int) Admission {
	size, sizeIdx, ok := l.size(sizeID)
	if !ok {
		return l.deny(workspaceID, CodeUnknownSize, fmt.Sprintf("Unknown machine size %q", sizeID), map[string]any{"size": sizeID})
	}
	acct, plan, err := l.current(ctx, workspaceID)
	if err != nil {
		return Admission{Allowed: false, Code: CodeUnavailable, Message: "Billing is unavailable: " + err.Error()}
	}
	if !l.enforce {
		// Self-hosted: machines run on the operator's own capacity and nothing is billed, so
		// plans, size locks, memory caps and credits don't apply.
		return Admission{Allowed: true}
	}

	rank, memCap, maxSize := planRank[plan.ID], plan.MemoryCapGB, plan.MaxSize
	if plan.ID == PlanFree {
		if acct.BalanceMicros <= 0 {
			return l.deny(workspaceID, CodeNoPlan, "Choose a plan or add balance to start cloud machines", map[string]any{"size": sizeID})
		}
		rank, memCap, maxSize = planRank[PlanLite], BalanceOnlyMemoryCapGB, ""
	}
	minRank, known := planRank[size.MinPlan]
	locked := !known || minRank > rank
	if !locked && maxSize != "" {
		if _, maxIdx, ok := l.size(maxSize); ok && sizeIdx > maxIdx {
			locked = true
		}
	}
	if locked {
		return l.deny(workspaceID, CodePlanSizeLocked,
			fmt.Sprintf("The %s size needs the %s plan or higher", sizeLabel(size), planName(size.MinPlan)),
			map[string]any{"size": sizeID, "plan": plan.ID})
	}

	if awakeMemoryGB < 0 {
		awakeMemoryGB = 0
		if l.awakeMemory != nil {
			awakeMemoryGB = l.awakeMemory(ctx, workspaceID)
		}
	}
	if awakeMemoryGB+size.MemoryGB > memCap {
		return l.deny(workspaceID, CodeMemoryCap,
			fmt.Sprintf("Cloud machine couldn't start: awake machines use %d GB of your %d GB limit and a %s machine needs %d GB",
				awakeMemoryGB, memCap, sizeLabel(size), size.MemoryGB),
			map[string]any{"size": sizeID, "awakeMemoryGb": awakeMemoryGB, "memoryCapGb": memCap})
	}

	if !l.mayOverdraw(acct) &&
		remainingMinutes(acct, plan) <= 0 && remainingModel(acct, plan) <= 0 && acct.BalanceMicros <= 0 {
		return l.deny(workspaceID, CodeOutOfCredits,
			fmt.Sprintf("Out of credits: included machine minutes and credits are used up until %s. Add balance to keep cloud machines running",
				acct.PeriodEnd.Format("Jan 2")),
			map[string]any{"size": sizeID})
	}
	return Admission{Allowed: true}
}

// AdmitModel checks that a billed (non-BYOK) model call has credits: included model credits
// or balance (overdraft accounts always pass).
func (l *Ledger) AdmitModel(ctx context.Context, workspaceID string) Admission {
	acct, plan, err := l.current(ctx, workspaceID)
	if err != nil {
		return Admission{Allowed: false, Code: CodeUnavailable, Message: "Billing is unavailable: " + err.Error()}
	}
	if l.mayOverdraw(acct) || remainingModel(acct, plan) > 0 || acct.BalanceMicros > 0 {
		return Admission{Allowed: true}
	}
	return l.deny(workspaceID, CodeOutOfCredits,
		"Out of credits", map[string]any{"kind": "model"})
}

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
// (GALAXIA_BILLING_DEFAULT_PLAN, "lite" by default in local mode, so local cloud machines work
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
func (l *Ledger) ListLedger(ctx context.Context, workspaceID string, limit int, before int64) ([]LedgerEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	return l.store.ListBillingLedger(ctx, workspaceID, limit, before)
}

// UsageGroups are the supported UsageReport groupings.
var UsageGroups = []string{"day", "model", "machine", "thread", "member"}

// UsageReport sums machine time and model usage in [from, to) grouped by day, model, machine,
// thread or member. Zero from/to default to the current period start and now.
func (l *Ledger) UsageReport(ctx context.Context, workspaceID string, from, to time.Time, groupBy string) (UsageReport, error) {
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

// --- helpers ---

func copyQuantity(q map[string]any) map[string]any {
	out := make(map[string]any, len(q)+4)
	for k, v := range q {
		out[k] = v
	}
	return out
}

func formatUSD(micros int64) string {
	sign := ""
	if micros < 0 {
		sign, micros = "-", -micros
	}
	cents := (micros + 5_000) / 10_000
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}

func formatSeconds(s int64) string {
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	if s%60 == 0 {
		return fmt.Sprintf("%dm", s/60)
	}
	return fmt.Sprintf("%dm %ds", s/60, s%60)
}

func modelLabel(key string) string {
	if key == "" {
		return "Model usage"
	}
	return key
}

func sizeLabel(s Size) string {
	if s.Label != "" {
		return s.Label
	}
	return s.ID
}

func planName(id string) string {
	switch id {
	case PlanLite:
		return "Lite"
	case PlanPro:
		return "Pro"
	case PlanMax:
		return "Max"
	case PlanEnterprise:
		return "Enterprise"
	}
	return id
}

// throttle coalesces notifications to at most one per key per interval (trailing edge: a
// change inside the interval is delivered when it ends).
type throttle struct {
	mu       sync.Mutex
	interval time.Duration
	last     map[string]time.Time
	pending  map[string]bool
	fire     func(key string)
}

func newThrottle(interval time.Duration, fire func(string)) *throttle {
	return &throttle{interval: interval, last: map[string]time.Time{}, pending: map[string]bool{}, fire: fire}
}

func (t *throttle) notify(key string) {
	t.mu.Lock()
	if t.pending[key] {
		t.mu.Unlock()
		return
	}
	now := time.Now()
	next := t.last[key].Add(t.interval)
	if !now.Before(next) {
		t.last[key] = now
		t.mu.Unlock()
		t.fire(key)
		return
	}
	t.pending[key] = true
	t.mu.Unlock()
	time.AfterFunc(next.Sub(now), func() {
		t.mu.Lock()
		t.pending[key] = false
		t.last[key] = time.Now()
		t.mu.Unlock()
		t.fire(key)
	})
}
