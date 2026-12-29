package billing

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
	SourceFree            = "free" // the person's free allowance for Official models, amount 0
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
	// CodeFreeModelsUsedUp: the calls of this month cost what the service allows (TON-490).
	CodeFreeModelsUsedUp = "free_models_used_up"
	CodeRateLimited      = "rate_limited"
	// CodeFreeModelsTooLittle: something is left, but this call costs more; a cheaper model still runs.
	CodeFreeModelsTooLittle = "free_models_too_little"
)

// DefaultFloorMicros is how far below zero the balance may go while a turn that began with credits runs on.
const DefaultFloorMicros = -10 * MicrosPerUSD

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
	ErrInvalidCap      = errors.New("invalid spending cap")
	ErrInvalidInterval = errors.New("invalid billing interval")
)

// planRank orders plans for size eligibility (machines.Size.MinPlan).
var planRank = map[string]int{PlanFree: 0, PlanLite: 1, PlanPro: 2, PlanMax: 3, PlanEnterprise: 4}

// Plan is a billing plan (JSON: @ton618/core/protocol BillingPlan).
type Plan = db.BillingPlan

// LedgerEntry is one ledger row (JSON: @ton618/core/protocol LedgerEntry).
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
// @ton618/core/protocol BillingAccount).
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
	BillingInterval        string    `json:"billingInterval,omitempty"`
	StripeConfigured       bool      `json:"stripeConfigured,omitempty"`
	HasStripeCustomer      bool      `json:"hasStripeCustomer,omitempty"`
	StripeCustomerID       string    `json:"-"`
	StripeSubscriptionID   string    `json:"-"`
	AwakeMemoryGB          int       `json:"awakeMemoryGb"`
	// BillingEnforced: this server charges credits (hosted ton618). False on a self-hosted
	// server, where nothing is gated and OutOfCredits is always false (TON-92).
	BillingEnforced bool   `json:"billingEnforced"`
	DefaultPlan     string `json:"defaultPlan"`
	OfficialRoutes  bool   `json:"officialRoutes"`
	// OutOfCredits: billing is enforced, and included machine minutes, included model credits
	// and balance are all used up. It only ever limits what
	// ton618 bills (Official models and cloud machines), never a user's own subscription or key.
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
	// The zero value enforces, as a hosted ton618 does: credits gate Official models and
	// cloud machines.
	NotEnforced bool
	// DefaultPlan applies only to Free accounts with no previous change or grant.
	DefaultPlan       string
	OfficialRoutesOff bool
	// FloorMicros is DefaultFloorMicros, or another amount at or below zero (nil = the default).
	FloorMicros *int64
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
	floor            int64
	onChange         atomic.Pointer[func(workspaceID string)]
	notifier         *throttle
	// cloud reports whether Cloud is on (SetCloudEnabled): the usage summary's Cloud block.
	cloud cloudGate
	// freeCloud: unit minutes a month that every person has for nothing (SetCloudFree).
	freeCloud atomic.Int64
	// freeModels: what every person has of the Official models for nothing (SetModelFree).
	freeModels atomic.Pointer[ModelFreeLimits]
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
	if l.floor = DefaultFloorMicros; opts.FloorMicros != nil {
		l.floor = min(0, *opts.FloorMicros)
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

// SetOnChange is called when the money or the limits of a workspace may allow more than before: work that waits looks again.
func (l *Ledger) SetOnChange(fn func(workspaceID string)) { l.onChange.Store(&fn) }

func (l *Ledger) allowsMore(workspaceID string) {
	if fn := l.onChange.Load(); fn != nil && *fn != nil {
		(*fn)(workspaceID)
	}
}

func (l *Ledger) notify(workspaceID string) {
	if l.notifier != nil {
		l.notifier.notify(workspaceID)
	}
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
