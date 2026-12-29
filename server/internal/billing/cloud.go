package billing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Cloud billing (TON-203, owner decision D5): sandbox running time is billed per second at the
// provider's rates with no margin. A plan's included machine minutes are minutes of one
// unit (1 vCPU / 4 GiB), the same allowance machines draw from. A
// sandbox draws included minutes first (rounded up per sandbox, never per window), then its
// cost comes from included model credits, then balance. Paused time is free. The free time of a
// person comes before all that in a workspace without a plan, and after the plan's minutes in one
// with a plan (TON-426).

// EntrySandboxTime is the ledger entry type of metered sandbox running time.
const EntrySandboxTime = "sandbox_time"

// SourceUnbilled marks a sandbox_time row that drew nothing (a free window: zero cost and no
// included minutes left to draw). It still records the seconds for Usage.
const SourceUnbilled = "unbilled"

// cloudUnitMemoryMB is the memory of one included-minute unit (1 vCPU / 4 GiB).
const cloudUnitMemoryMB = 4096

// SandboxUnits is how many included-minute units a sandbox of vcpu / memoryMB uses per wall
// minute: the larger of its vCPUs and its memory in 4 GiB blocks (rounded up), at least 1.
func SandboxUnits(vcpu, memoryMB int) int64 {
	units := int64(max(vcpu, 1))
	if mem := int64((memoryMB + cloudUnitMemoryMB - 1) / cloudUnitMemoryMB); mem > units {
		units = mem
	}
	return units
}

// CloudBilling is the sandbox.Billing of a Ledger: admission before a sandbox starts or resumes,
// and per-window metering into the ledger.
type CloudBilling struct {
	l *Ledger
}

var (
	_ sandbox.Billing         = (*CloudBilling)(nil)
	_ sandbox.FreeTimeBilling = (*CloudBilling)(nil)
	_ sandbox.PlanBilling     = (*CloudBilling)(nil)
)

// NewCloudBilling returns the Cloud side of l (nil l: admits everything, bills nothing).
func NewCloudBilling(l *Ledger) *CloudBilling { return &CloudBilling{l: l} }

// AdmitSandbox checks the workspace may start or resume a sandbox: always on a server that
// doesn't enforce billing; otherwise it needs free time of this person, included machine minutes, included model
// credits or balance left.
func (c *CloudBilling) AdmitSandbox(ctx context.Context, workspaceID, userID string) (bool, string, string) {
	if c == nil || c.l == nil || !c.l.enforce {
		return true, "", ""
	}
	l := c.l
	acct, plan, err := l.current(ctx, workspaceID)
	if err != nil {
		return false, protocol.CloudErrUnavailable, "Billing is unavailable: " + err.Error()
	}
	if l.nothingPaid(acct, plan) {
		again := acct.PeriodEnd
		if free, err := l.CloudFree(ctx, userID); err != nil {
			return false, protocol.CloudErrUnavailable, "Billing is unavailable: " + err.Error()
		} else if free != nil && free.Left > 0 {
			return true, "", ""
		} else if free != nil && (plan.IncludedMachineMinutes <= 0 && plan.IncludedModelMicros <= 0 || free.ResetsAt.Before(again)) {
			again = free.ResetsAt
		}
		a := l.deny(workspaceID, protocol.CloudErrOutOfCredits, fmt.Sprintf("Out of credits for Cloud until %s. Add balance to go on now", again.Format("Jan 2")),
			map[string]any{"kind": "cloud"})
		return false, a.Code, a.Message
	}
	pause, _, err := l.WorkPause(ctx, workspaceID, userID, Billed{Cloud: true})
	if err != nil {
		return false, protocol.CloudErrUnavailable, "Billing is unavailable: " + err.Error()
	}
	if pause != nil { // a spending cap
		a := l.deny(workspaceID, pause.Code, pause.Message, map[string]any{"kind": "cloud"})
		return false, a.Code, a.Message
	}
	return true, "", ""
}

// PlansApply: only a server that bills has plans.
func (c *CloudBilling) PlansApply() bool { return c != nil && c.l != nil && c.l.enforce }

// SandboxPlan is what the plan of a workspace allows its sandboxes.
func (c *CloudBilling) SandboxPlan(ctx context.Context, workspaceID string) (sandbox.PlanLimits, error) {
	p, enforced, err := c.l.PlanOf(ctx, workspaceID)
	if err != nil || !enforced {
		return sandbox.PlanLimits{}, err
	}
	return sandbox.PlanLimits{Name: p.Name, MemoryMB: p.MemoryCapGB << 10, MaxVCPU: p.MaxVCPU, MaxMemoryMB: p.MaxMemoryGB << 10}, nil
}

// PlanWithSize names the first plan in their order that has this size.
func (c *CloudBilling) PlanWithSize(ctx context.Context, vcpu, memoryMB int) string {
	plans, err := c.l.store.ListBillingPlans(ctx)
	if err != nil {
		return ""
	}
	for _, p := range plans {
		if (p.MaxVCPU <= 0 || vcpu <= p.MaxVCPU) && (p.MaxMemoryGB <= 0 || memoryMB <= p.MaxMemoryGB<<10) {
			return p.Name
		}
	}
	return ""
}

// Stopped is why nothing pays for this person's sandboxes any more, and whether the balance is at the floor, or a cap passed by
// as much.
func (c *CloudBilling) Stopped(ctx context.Context, workspaceID, userID string) (why string, atFloor bool, err error) {
	pause, _, err := c.l.WorkPause(ctx, workspaceID, userID, Billed{Cloud: true})
	if err != nil || pause == nil {
		return "", false, err
	}
	if pause.Code != CodeOutOfCredits {
		atFloor, err = c.l.farOverCap(ctx, workspaceID, userID)
	} else {
		atFloor, err = c.l.AtFloor(ctx, workspaceID)
	}
	return pause.Code, atFloor, err
}

// nothingPaid: no plan, credits or balance is left to pay with.
func (l *Ledger) nothingPaid(a db.BillingAccount, p db.BillingPlan) bool {
	return l.enforce && remainingMinutes(a, p) <= 0 && remainingModel(a, p) <= 0 && a.BalanceMicros <= 0
}

// OnFreeTime reports whether only free time can pay for this workspace's sandboxes.
func (c *CloudBilling) OnFreeTime(ctx context.Context, workspaceID string) (bool, error) {
	if c == nil || c.l == nil || !c.l.enforce {
		return false, nil
	}
	acct, plan, err := c.l.current(ctx, workspaceID)
	return err == nil && c.l.nothingPaid(acct, plan), err
}

// RecordSandboxUsage bills one metered window of a running sandbox. Idempotent on
// IdempotencyKey (default sandbox:<id>:<window end unix>).
func (c *CloudBilling) RecordSandboxUsage(ctx context.Context, u sandbox.SandboxUsage) error {
	if c == nil || c.l == nil {
		return nil
	}
	return c.l.recordSandboxUsage(ctx, u)
}

func (l *Ledger) recordSandboxUsage(ctx context.Context, u sandbox.SandboxUsage) error {
	if strings.TrimSpace(u.WorkspaceID) == "" {
		return errors.New("billing: sandbox usage needs a workspace id")
	}
	if strings.TrimSpace(u.SandboxID) == "" {
		return errors.New("billing: sandbox usage needs a sandbox id")
	}
	if u.Seconds <= 0 {
		return nil
	}
	key := u.IdempotencyKey
	if key == "" {
		if u.To.IsZero() {
			key = "sandbox:" + u.SandboxID + ":" + uuid.NewString()
		} else {
			key = fmt.Sprintf("sandbox:%s:%d", u.SandboxID, u.To.Unix())
		}
	}
	desc := "Cloud sandbox"
	if code, err := l.store.ThreadCodeByID(ctx, u.ThreadID); err == nil && code != "" {
		desc += " · " + code
	} else if strings.TrimSpace(u.ThreadID) == "" {
		desc = "Cloud prebuild"
	}
	desc += " · " + formatSeconds(u.Seconds)

	units := SandboxUnits(u.VCPU, u.MemoryMB)
	unitSeconds := u.Seconds * units
	var billed bool
	var unbilled int64
	err := l.withAccount(ctx, u.WorkspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		if exists, err := tx.LedgerKeyExists(ctx, key); err != nil || exists {
			return err
		}
		prevIncluded, paidMinutes, err := tx.SandboxIncludedUsage(ctx, u.SandboxID)
		if err != nil {
			return err
		}
		drawFree := func(want int64) (int64, error) {
			return tx.DrawCloudFree(ctx, u.OwnerUserID, cloudFreeMonth(now), want, l.freeCloud.Load()*60)
		}
		planFirst := p.IncludedMachineMinutes > 0
		var free int64
		if !planFirst {
			if free, err = drawFree(unitSeconds); err != nil {
				return err
			}
		}
		rest := unitSeconds - free
		// Consume any already-paid included unit-seconds from an earlier rounded-up minute of this
		// sandbox before drawing new included minutes or charging overage (TON-306).
		prepaidLeft := max(int64(0), paidMinutes*60-prevIncluded)
		fromPrepaid := min(rest, prepaidLeft)
		remaining := rest - fromPrepaid

		needMinutes := ceilDiv(remaining, 60)
		left := remainingMinutes(*a, *p)
		fromIncluded := min(needMinutes, left)
		a.MachineMinutesUsed += fromIncluded
		fromNewIncluded := min(remaining, fromIncluded*60)
		includedCovered := fromPrepaid + fromNewIncluded
		overUnitSeconds := rest - includedCovered
		if planFirst && overUnitSeconds > 0 {
			if free, err = drawFree(overUnitSeconds); err != nil {
				return err
			}
			overUnitSeconds -= free
		}

		// The part of the window's cost not covered by prepaid or newly drawn included minutes.
		cost := max(0, u.Micros)
		var overCost int64
		if overUnitSeconds > 0 && cost > 0 {
			overCost = cost * overUnitSeconds / unitSeconds
		}

		quantity := map[string]any{
			"seconds": u.Seconds, "vcpu": u.VCPU, "memoryMb": u.MemoryMB, "units": units,
			"unitSeconds": unitSeconds, "includedUnitSeconds": includedCovered, "costMicros": cost,
			"sandboxId": u.SandboxID,
		}
		if free > 0 {
			quantity["freeUnitSeconds"] = free
		}
		if u.RequestID != "" {
			quantity["requestId"] = u.RequestID
		}
		if !u.From.IsZero() {
			quantity["from"] = u.From.UTC()
		}
		if !u.To.IsZero() {
			quantity["to"] = u.To.UTC()
		}
		// The window's totals (seconds, unitSeconds, includedUnitSeconds, costMicros) go on its
		// first row only, so sums over the ledger count every window once.
		later := func() map[string]any {
			q := copyQuantity(quantity)
			delete(q, "seconds")
			delete(q, "unitSeconds")
			delete(q, "includedUnitSeconds")
			delete(q, "freeUnitSeconds")
			delete(q, "costMicros")
			return q
		}
		base := db.BillingLedgerEntry{
			EntryType: EntrySandboxTime, MachineID: u.SandboxID, ThreadID: u.ThreadID,
			Description: desc, CreatedAt: now,
		}
		entries := make([]db.BillingLedgerEntry, 0, 3)
		if fromIncluded > 0 {
			e := base
			e.Source, e.MachineMinutes, e.Quantity = SourceIncludedMinutes, fromIncluded, copyQuantity(quantity)
			entries = append(entries, e)
		}
		if overCost > 0 {
			paid := drawCredits(a, *p, overCost, l.floorAfter(*a, *p))
			if err := tx.AddMemberSpend(ctx, spendMonth(now), u.OwnerUserID, paid.paid()); err != nil {
				return err
			}
			unbilled = paid.unbilled
			if paid.fromModel > 0 {
				e := base
				e.Source, e.AmountMicros = SourceIncludedModel, -paid.fromModel
				if len(entries) == 0 {
					e.Quantity = copyQuantity(quantity)
				} else {
					e.Quantity = later()
				}
				entries = append(entries, e)
			}
			if paid.fromBalance > 0 || paid.unbilled > 0 {
				e := base
				e.Source, e.AmountMicros = SourceBalance, -paid.fromBalance
				if len(entries) == 0 {
					e.Quantity = copyQuantity(quantity)
				} else {
					e.Quantity = later()
				}
				if paid.unbilled > 0 {
					e.Quantity["unbilledMicros"] = paid.unbilled
					if l.enforce {
						e.Quantity["outOfCredits"] = true
					}
				}
				entries = append(entries, e)
			}
		}
		if len(entries) == 0 {
			// Nothing to draw (a free window): still record the running time.
			e := base
			e.Source, e.Quantity = SourceUnbilled, copyQuantity(quantity)
			entries = append(entries, e)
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
		if unbilled > 0 && l.enforce {
			l.sink.Event(telemetry.Event{
				ID: uuid.NewString(), Type: "billing.usage", Source: "billing", Time: l.now().UTC(),
				WorkspaceID: u.WorkspaceID, ThreadID: u.ThreadID, Severity: "warn",
				Data: map[string]any{"kind": EntrySandboxTime, "sandboxId": u.SandboxID, "requestId": u.RequestID,
					"unbilledMicros": unbilled, "reason": CodeOutOfCredits},
			})
		}
		l.notify(u.WorkspaceID)
	}
	return nil
}

// CloudFree is what a person has of the free Cloud time this month, in minutes of one unit (1 vCPU / 4 GiB).
type CloudFree struct {
	Minutes  int64     `json:"minutes"`
	Left     int64     `json:"left"`
	ResetsAt time.Time `json:"resetsAt"`
}

// SetCloudFree gives every person that many unit minutes a month (0 = none).
func (l *Ledger) SetCloudFree(unitMinutes int64) { l.freeCloud.Store(unitMinutes) }

func cloudFreeMonth(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// CloudFree returns it, or nil when this server gives none or nobody is known. A minute that has begun counts as used.
func (l *Ledger) CloudFree(ctx context.Context, userID string) (*CloudFree, error) {
	limit := l.freeCloud.Load()
	if limit <= 0 || strings.TrimSpace(userID) == "" {
		return nil, nil
	}
	month := cloudFreeMonth(l.now())
	used, err := l.store.CloudFreeUsed(ctx, userID, month)
	if err != nil {
		return nil, err
	}
	return &CloudFree{Minutes: limit, Left: max(0, limit-ceilDiv(used, 60)), ResetsAt: month.AddDate(0, 1, 0)}, nil
}

func ceilDiv(a, b int64) int64 {
	if a <= 0 {
		return 0
	}
	return (a + b - 1) / b
}

// --- usage summary ---

// cloudGate reports whether Cloud is on (the usage summary then carries its Cloud block).
type cloudGate struct {
	mu sync.RWMutex
	fn func(userID string) bool
}

func (g *cloudGate) set(fn func(userID string) bool) {
	g.mu.Lock()
	g.fn = fn
	g.mu.Unlock()
}

func (g *cloudGate) on(userID string) bool {
	g.mu.RLock()
	fn := g.fn
	g.mu.RUnlock()
	return fn != nil && fn(userID)
}

// SetCloudEnabled tells the ledger whether Cloud is on for a person. While it
// reports true, UsageSummary fills its Cloud block; nil turns the block off.
func (l *Ledger) SetCloudEnabled(fn func(userID string) bool) { l.cloud.set(fn) }

// cloudSummary is the Cloud part of a summary input.
type cloudSummary struct {
	Rows      []db.CloudUsageRow
	Sandboxes int
}

// BuildCloudUsage aggregates metered sandbox rows into the summary's Cloud block, aligned with
// the buckets that start at starts. Included machine minutes are reported in seconds of one unit
// (1 vCPU / 4 GiB), shared with machines.
func BuildCloudUsage(starts []time.Time, to time.Time, rows []db.CloudUsageRow, sandboxes int, a db.BillingAccount, p db.BillingPlan) *protocol.CloudUsage {
	n := len(starts)
	out := &protocol.CloudUsage{
		Sandboxes:         sandboxes,
		SecondsSeries:     make([]int64, n),
		MicrosSeries:      make([]int64, n),
		IncludedSeconds:   max(0, p.IncludedMachineMinutes) * 60,
		IncludedRemaining: remainingMinutes(a, p) * 60,
	}
	for _, r := range rows {
		idx := bucketIndex(starts, r.Hour)
		if idx < 0 || !r.Hour.Before(to) {
			continue
		}
		out.Seconds += r.Seconds
		out.Micros += r.Micros
		out.SecondsSeries[idx] += r.Seconds
		out.MicrosSeries[idx] += r.Micros
	}
	return out
}
