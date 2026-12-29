package billing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// --- drawdown ---

// credits is how a cost in micro-USD was paid.
type credits struct {
	fromModel   int64 // included model credits
	fromBalance int64 // balance
	unbilled    int64 // what neither could cover
}

func (c credits) paid() int64 { return c.fromModel + c.fromBalance }

// drawCredits pays cost from included model credits, then balance, which goes no lower than floor.
func drawCredits(a *db.BillingAccount, p db.BillingPlan, cost, floor int64) credits {
	var c credits
	if cost <= 0 {
		return c
	}
	c.fromModel = min(cost, remainingModel(*a, p))
	a.ModelMicrosUsed += c.fromModel
	rest := cost - c.fromModel
	c.fromBalance = min(rest, max(0, a.BalanceMicros-floor))
	c.unbilled = rest - c.fromBalance
	a.BalanceMicros -= c.fromBalance
	return c
}

// floorAfter is how low the balance may go for something that ran already (TON-621). A workspace without a plan and without
// a balance stays at zero: only free time or a free allowance let it run, and that has ended. So does one on a server that
// doesn't enforce billing.
func (l *Ledger) floorAfter(a db.BillingAccount, p db.BillingPlan) int64 {
	if !l.enforce || a.BalanceMicros == 0 && p.IncludedModelMicros <= 0 && p.IncludedMachineMinutes <= 0 {
		return 0
	}
	return l.floor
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
			paid := drawCredits(a, *p, over*OverageMicrosPerMachineMinute, l.floorAfter(*a, *p))
			if err := tx.AddMemberSpend(ctx, spendMonth(now), "", paid.paid()); err != nil {
				return err
			}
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
			paid := drawCredits(a, *p, max(0, u.CostMicros), l.floorAfter(*a, *p))
			if err := tx.AddMemberSpend(ctx, spendMonth(now), u.UserID, paid.paid()); err != nil {
				return err
			}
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
// cap, and credits left (included minutes, included model credits or balance). A negative awakeMemoryGB is looked up via Options.AwakeMemory.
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
		rank = planRank[PlanLite] // pay as you go has the plan's own largest size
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

	if l.nothingPaid(acct, plan) {
		return l.deny(workspaceID, CodeOutOfCredits,
			fmt.Sprintf("Out of credits: included machine minutes and credits are used up until %s. Add balance to keep cloud machines running",
				acct.PeriodEnd.Format("Jan 2")),
			map[string]any{"size": sizeID})
	}
	return Admission{Allowed: true}
}

// AdmitModel checks that a billed (non-BYOK) model call of a gateway without holds may run: there are credits and no cap is
// reached, or its turn began with credits and the floor isn't.
func (l *Ledger) AdmitModel(ctx context.Context, workspaceID, userID, turnID string) Admission {
	if !l.enforce {
		return Admission{Allowed: true}
	}
	var room int64
	var capped *spentCap
	err := l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		toFloor, err := tx.TurnOnCredits(ctx, turnID)
		if err != nil {
			return err
		}
		room, _, capped, err = l.creditRoom(ctx, tx, *a, *p, userID, toFloor, now)
		return err
	})
	if err != nil {
		return Admission{Allowed: false, Code: CodeUnavailable, Message: "Billing is unavailable: " + err.Error()}
	}
	switch {
	case room > 0:
		return Admission{Allowed: true}
	case capped != nil:
		return l.deny(workspaceID, capped.code, capped.message(l.now()), map[string]any{"kind": "model"})
	}
	return l.deny(workspaceID, CodeOutOfCredits, "Out of credits", map[string]any{"kind": "model"})
}

func copyQuantity(q map[string]any) map[string]any {
	out := make(map[string]any, len(q)+4)
	for k, v := range q {
		out[k] = v
	}
	return out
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
