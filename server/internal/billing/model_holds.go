package billing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Official model billing: reserve, then settle.
//
// Official is ton618's own gateway and it is billed: every Official request is charged to the
// calling workspace's credits at the catalog list price, and only what the credits allow.
//
//  1. ReserveModel holds a hold (what the call can cost at most, or what is left) against the person's free allowance and
//     the workspace's credits, and all of it against the cap of the service (model_free.go), under locks, so concurrent calls
//     can't spend the same twice. The caller bounds the answer to what is held, and never cuts it while it runs.
//  2. ExtendModelReservation grows the hold, or keeps the one of a long answer from expiring.
//  3. The call ends exactly once. SettleModel books what the provider says it cost, never more than was held, so the balance
//     never passes the floor. ReleaseModel gives everything back when it surely cost nothing. WriteOffModel is for everything
//     else: the person pays nothing, and the service counts the whole hold as spent. Ending a call twice is a no-op.
//
// Credit holds live in the billing_model_holds table; one that nobody ends (a crash) expires after HoldTTL and stops
// counting for the workspace and the person. For the cap it counts on (model_free_holds).
//
// The only non-billed Official traffic is the operator's own owner-only subscription usage:
// RecordModelEstimate writes it with its list-price value as an estimate (no credits drawn, no
// ledger debit), shown on Usage as "Est. API value".

// HoldTTL bounds how long an unsettled hold counts against the credits.
const HoldTTL = 30 * time.Minute

// ErrHoldNotFound: the hold is unknown, settled already or expired.
var ErrHoldNotFound = errors.New("billing: model hold not found")

// ModelHold is a reservation against a workspace's credits for one Official request.
type ModelHold struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Micros      int64     `json:"micros"`
	ExpiresAt   time.Time `json:"expiresAt"`
	// FreeMicros is the part of Micros that the person's free allowance pays.
	FreeMicros int64 `json:"freeMicros,omitempty"`
	// MaxOutputTokens bounds the answer of a call that only the allowance pays for (0 = no bound).
	MaxOutputTokens int64 `json:"maxOutputTokens,omitempty"`
}

// ReserveModel holds up to wantMicros for request reqID: first of the person's free allowance (model_free.go), then of the
// workspace's credits (included model credits plus balance, minus open holds). It holds less when less is left and refuses
// when that isn't enough for minMicros. The caller bounds a call to what is held. Repeating a reqID returns the existing hold.
// turnID is the turn that calls: one that began with credits may finish below zero (creditRoom).
func (l *Ledger) ReserveModel(ctx context.Context, workspaceID, userID, turnID, reqID string, wantMicros, minMicros int64) (ModelHold, Admission) {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(reqID) == "" {
		return ModelHold{}, Admission{Allowed: false, Code: CodeUnavailable, Message: "Billing is unavailable: a hold needs a workspace and a request id"}
	}
	if wantMicros <= 0 {
		wantMicros = 1
	}
	limits, freeOn := l.modelFreeLimits(userID)
	person := ""
	if freeOn {
		var err error
		if person, err = l.person(ctx, userID); err != nil {
			return ModelHold{}, Admission{Allowed: false, Code: CodeUnavailable, Message: "Billing is unavailable: " + err.Error()}
		}
	}
	var hold ModelHold
	var refused string
	var capped *spentCap
	err := l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		if h, ok, err := tx.GetModelHold(ctx, reqID, now); err != nil {
			return err
		} else if ok {
			f, _, err := tx.GetModelFreeHold(ctx, reqID)
			hold = ModelHold{ID: h.ID, WorkspaceID: workspaceID, Micros: h.Micros + f.Micros, FreeMicros: f.Micros, ExpiresAt: h.ExpiresAt}
			if f.Micros > 0 && h.Micros == 0 {
				hold.MaxOutputTokens = limits.MaxOutputTokens
			}
			return err
		}
		if done, err := tx.LedgerKeyExists(ctx, modelKeyOf(reqID)); err != nil {
			return err
		} else if done {
			return errors.New("this request is settled already")
		}
		toFloor, err := tx.TurnOnCredits(ctx, turnID)
		if err != nil {
			return err
		}
		pay := funds{want: wantMicros, need: min(max(1, minMicros), wantMicros)}
		if pay.credits, pay.all, capped, err = l.creditRoom(ctx, tx, *a, *p, userID, toFloor, now); err != nil {
			return err
		}
		expires := now.Add(HoldTTL)
		free, credits := int64(0), min(wantMicros, pay.credits)
		h := db.ModelFreeHold{ID: reqID, UserID: userID, Person: person, Month: cloudFreeMonth(now), ExpiresAt: expires}
		if freeOn {
			if free, credits, refused, err = holdUnderCap(ctx, tx, limits, h, pay, now); err != nil || refused != "" {
				return err
			}
			h.Micros, h.Credits = free, credits
			if err := tx.InsertModelFreeHold(ctx, h, now); err != nil {
				return err
			}
		} else if credits < pay.need {
			if refused = CodeOutOfCredits; pay.all >= pay.need {
				refused = CodeRateLimited // calls that run hold the rest, and may give some of it back
			}
			return nil
		}
		// Also with nothing of the credits: this row says that the request is open.
		if err := tx.InsertModelHold(ctx, db.ModelHoldRow{ID: reqID, UserID: userID, Micros: credits, ToFloor: toFloor, ExpiresAt: expires, CreatedAt: now}); err != nil {
			return err
		}
		hold = ModelHold{ID: reqID, WorkspaceID: workspaceID, Micros: free + credits, FreeMicros: free, ExpiresAt: expires}
		if free > 0 && credits == pay.credits && l.enforce {
			hold.MaxOutputTokens = limits.MaxOutputTokens // no credits behind it
		}
		return nil
	})
	if err != nil {
		return ModelHold{}, Admission{Allowed: false, Code: CodeUnavailable, Message: "Billing is unavailable: " + err.Error()}
	}
	if refused != "" {
		if refused == CodeFreeModelsUsedUp {
			l.notify(workspaceID) // other workspaces have used the cap up: the app reads the account again
		}
		if refused == CodeOutOfCredits && capped != nil {
			return ModelHold{}, l.deny(workspaceID, capped.code, capped.message(l.now()), map[string]any{"kind": "model"})
		}
		return ModelHold{}, l.deny(workspaceID, refused, freeRefusal(refused, limits.PersonMicros > 0, l.now()), map[string]any{"kind": "model"})
	}
	return hold, Admission{Allowed: true}
}

// modelKeyOf is the ledger key of a request.
func modelKeyOf(reqID string) string { return "gw:" + reqID }

// ExtendModelReservation grows hold reqID to totalMicros, again within the cap and out of the allowance first. It returns the
// new held amount; less than totalMicros means that nothing more is left.
func (l *Ledger) ExtendModelReservation(ctx context.Context, workspaceID, reqID string, totalMicros int64) (int64, error) {
	var out int64
	err := l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		h, ok, err := tx.GetModelHold(ctx, reqID, now)
		if err != nil {
			return err
		}
		if !ok {
			return ErrHoldNotFound
		}
		f, onFree, err := tx.GetModelFreeHold(ctx, reqID)
		if err != nil {
			return err
		}
		// Within the hold only its expiry moves, so a long stream whose cost stays under the hold never loses it (and gets
		// cut off as "out of credits") after HoldTTL.
		expires := now.Add(HoldTTL)
		grow := max(0, totalMicros-h.Micros-f.Micros)
		if onFree && grow > 0 {
			person, service, err := l.freeRoom(ctx, tx, f, now)
			if err != nil {
				return err
			}
			grow = min(grow, service)
			more := min(grow, person)
			f.Micros += more
			grow -= more
		}
		if grow > 0 {
			room, _, _, err := l.creditRoom(ctx, tx, *a, *p, h.UserID, h.ToFloor, now)
			if err != nil {
				return err
			}
			grow = min(grow, room) // what is left beyond every open hold
		}
		if onFree {
			if err := tx.UpdateModelFreeHold(ctx, reqID, f.Micros, h.Micros+grow, expires); err != nil {
				return err
			}
		}
		out = h.Micros + grow + f.Micros
		return tx.UpdateModelHold(ctx, reqID, h.Micros+grow, expires)
	})
	return out, err
}

// SettleModel closes hold u.IdempotencyKey's request: the hold is released, the allowance pays what it can, and credits the
// rest (capped at the held amount, so the balance never passes the floor). It returns the micros that credits paid. Settling an
// unknown or settled hold charges nothing.
func (l *Ledger) SettleModel(ctx context.Context, reqID string, u ModelUsage) (int64, error) {
	if strings.TrimSpace(u.WorkspaceID) == "" {
		return 0, errors.New("billing: settle needs a workspace id")
	}
	key := u.IdempotencyKey
	if key == "" {
		key = modelKeyOf(reqID)
	}
	var charged, free int64
	err := l.withAccount(ctx, u.WorkspaceID, func(tx *db.BillingTx, a *db.BillingAccount, p *db.BillingPlan, now time.Time) error {
		h, ok, err := tx.GetModelHold(ctx, reqID, time.Time{})
		if err != nil {
			return err
		}
		if !ok {
			return errDuplicate // settled already (or never held): charge nothing twice
		}
		if err := tx.DeleteModelHold(ctx, reqID); err != nil {
			return err
		}
		if exists, err := tx.LedgerKeyExists(ctx, key); err != nil || exists {
			if err == nil {
				err = errDuplicate
			}
			return err
		}
		cost := max(0, u.CostMicros)
		f, onFree, err := tx.GetModelFreeHold(ctx, reqID)
		if err != nil {
			return err
		}
		if onFree {
			mine := f.Micros
			if !now.Before(f.ExpiresAt) {
				mine = 0 // it went back to the person, who may have used it since
			}
			free = min(cost, mine)
			if cost > mine {
				// Other calls may have given something back since: credits pay only after the allowance. Who pays makes no
				// difference for the cap.
				person, _, err := l.freeRoom(ctx, tx, f, now)
				if err != nil {
					return err
				}
				free = min(cost, mine+person)
			}
		}
		// What is held was free beyond every other hold, so all of them together end at the floor. A turn that goes there, or a
		// sandbox, may have taken the balance below zero since: this call is still paid.
		floor := int64(0)
		if l.enforce {
			floor = l.floor
		}
		paid := drawCredits(a, *p, min(cost-free, h.Micros), floor)
		if err := tx.AddMemberSpend(ctx, spendMonth(now), h.UserID, paid.paid()); err != nil {
			return err
		}
		charged = paid.fromModel + paid.fromBalance
		if onFree {
			if err := tx.CloseModelFreeHold(ctx, f, free, cost); err != nil {
				return err
			}
		}
		quantity := map[string]any{
			"inputTokens": u.InputTokens, "outputTokens": u.OutputTokens,
			"cacheReadTokens": u.CacheReadTokens, "cacheWriteTokens": u.CacheWriteTokens,
			"costMicros": cost, "heldMicros": h.Micros + f.Micros, "official": true,
		}
		if u.Provider != "" {
			quantity["provider"] = u.Provider
		}
		if free > 0 {
			quantity["freeMicros"] = free
		}
		if cost > charged+free {
			quantity["unbilledMicros"] = cost - charged - free
			quantity["outOfCredits"] = true
		}
		base := db.BillingLedgerEntry{
			EntryType: EntryModelUsage, ThreadID: u.ThreadID, TurnID: u.TurnID, UserID: u.UserID,
			APIKeyID: u.APIKeyID, ModelKey: u.ModelKey, CreatedAt: now,
			Description: fmt.Sprintf("%s, %d in / %d out tokens", modelLabel(u.ModelKey), u.InputTokens, u.OutputTokens),
		}
		var entries []db.BillingLedgerEntry
		add := func(source string, amount int64) {
			e := base
			e.Source, e.AmountMicros, e.Quantity = source, amount, quantity
			if len(entries) > 0 {
				e.Quantity = map[string]any{"costMicros": cost} // tokens counted once, on the first row
			}
			entries = append(entries, e)
		}
		if free > 0 {
			add(SourceFree, 0)
		}
		if paid.fromModel > 0 || (paid.fromBalance == 0 && free == 0) {
			add(SourceIncludedModel, -paid.fromModel)
		}
		if paid.fromBalance > 0 {
			add(SourceBalance, -paid.fromBalance)
		}
		ok, err = writeEntries(ctx, tx, key, entries)
		if err != nil {
			return err
		}
		if !ok {
			return errDuplicate
		}
		return nil
	})
	if errors.Is(err, errDuplicate) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if charged > 0 || free > 0 {
		l.notify(u.WorkspaceID)
	}
	return charged, nil
}

// WriteOffModel closes the hold of a call whose cost nobody knows: the answer broke off, or none came. The person pays
// nothing, neither allowance nor credits, and the service counts the whole hold as spent, against the cap of the month the
// call began in. A request that is settled already stays as it is.
func (l *Ledger) WriteOffModel(ctx context.Context, reqID string, u ModelUsage) error {
	err := l.withAccount(ctx, u.WorkspaceID, func(tx *db.BillingTx, _ *db.BillingAccount, _ *db.BillingPlan, now time.Time) error {
		h, ok, err := tx.GetModelHold(ctx, reqID, time.Time{})
		if err != nil || !ok {
			return err
		}
		f, onFree, err := tx.GetModelFreeHold(ctx, reqID)
		if err != nil {
			return err
		}
		if err := tx.DeleteModelHold(ctx, reqID); err != nil {
			return err
		}
		if !onFree {
			f = db.ModelFreeHold{ID: reqID, UserID: h.UserID, Month: cloudFreeMonth(h.CreatedAt)}
		}
		if err := tx.WriteOffModelFree(ctx, f, h.Micros+f.Micros); err != nil {
			return err
		}
		_, err = writeEntries(ctx, tx, modelKeyOf(reqID), []db.BillingLedgerEntry{{
			EntryType: EntryModelUsage, Source: SourceFree, ThreadID: u.ThreadID, TurnID: u.TurnID, UserID: u.UserID, APIKeyID: u.APIKeyID,
			ModelKey: u.ModelKey, CreatedAt: now, Description: modelLabel(u.ModelKey) + ", the answer broke off, not charged",
			Quantity: map[string]any{"official": true, "costUnknown": true, "heldMicros": h.Micros + f.Micros},
		}})
		return err
	})
	if err == nil {
		l.notify(u.WorkspaceID)
	}
	return err
}

// ReleaseModel drops a hold without charging (the call surely cost nothing).
func (l *Ledger) ReleaseModel(ctx context.Context, workspaceID, reqID string) error {
	return l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, _ *db.BillingAccount, _ *db.BillingPlan, _ time.Time) error {
		if f, ok, err := tx.GetModelFreeHold(ctx, reqID); err != nil {
			return err
		} else if ok {
			if err := tx.CloseModelFreeHold(ctx, f, 0, 0); err != nil {
				return err
			}
		}
		return tx.DeleteModelHold(ctx, reqID)
	})
}

// RecordModelEstimate records operator-subscription usage on Official: never billed and never a
// credit debit. The ledger row has amount 0, source "external" and the list-price value in
// quantity.estMicros, so Usage shows it as "Est. API value" and Billing ignores it.
func (l *Ledger) RecordModelEstimate(ctx context.Context, u ModelUsage) error {
	u.BYOK = true
	if u.IdempotencyKey == "" {
		return errors.New("billing: an estimate needs an idempotency key")
	}
	return l.RecordModelUsage(ctx, u)
}
