package billing

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Spending caps (TON-621): what the whole workspace, and each person in it, may spend of credits and balance in a calendar
// month (UTC). Included machine minutes and free use don't count. A cap that is reached stops what starts next, not what
// runs. They are counted in the transaction that books the money (AddMemberSpend).

// Codes of a cap that is reached.
const (
	CodeMemberCap       = "member_cap"
	CodeOrganizationCap = "organization_cap"
)

// MaxCapMicros bounds a cap ($1,000,000).
const MaxCapMicros = MaxTopUpMicros

type spentCap struct {
	code                   string
	capMicros, spentMicros int64
}

// message has no amount and no "you": whoever may open the thread reads it, and only owners and admins see others' caps.
func (c spentCap) message(now time.Time) string {
	until := nextMonth(now).Format("Jan 2")
	if c.code == CodeOrganizationCap {
		return fmt.Sprintf("This workspace has reached its spending cap. New work waits until %s, or until an owner or admin raises it", until)
	}
	return fmt.Sprintf("A personal spending cap is reached. New work of this person waits until %s, or until an owner or admin raises it", until)
}

// spendMonth is the month that spending at now counts for.
func spendMonth(now time.Time) time.Time { return monthStart(now) }

func nextMonth(now time.Time) time.Time { return monthStart(now).AddDate(0, 1, 0) }

type capReader interface {
	MemberSpendCaps(ctx context.Context, workspaceID, userID string, month time.Time) (db.SpendCaps, error)
}

// lockedCaps reads the caps in the transaction that holds the account.
type lockedCaps struct{ tx *db.BillingTx }

func (r lockedCaps) MemberSpendCaps(ctx context.Context, _, userID string, month time.Time) (db.SpendCaps, error) {
	return r.tx.MemberSpendCaps(ctx, userID, month)
}

// capsOf are the caps that count for userID. Work that is nobody's counts for the workspace only.
func (l *Ledger) capsOf(ctx context.Context, tx *db.BillingTx, userID string, now time.Time) ([]spentCap, error) {
	return readCaps(ctx, lockedCaps{tx}, "", userID, now)
}

func readCaps(ctx context.Context, r capReader, workspaceID, userID string, now time.Time) ([]spentCap, error) {
	s, err := r.MemberSpendCaps(ctx, workspaceID, strings.TrimSpace(userID), spendMonth(now))
	if err != nil {
		return nil, err
	}
	var out []spentCap
	if s.MemberMicros != nil && strings.TrimSpace(userID) != "" {
		out = append(out, spentCap{CodeMemberCap, *s.MemberMicros, s.MemberSpent})
	}
	if s.OrganizationMicros != nil {
		out = append(out, spentCap{CodeOrganizationCap, *s.OrganizationMicros, s.OrganizationSpent})
	}
	return out, nil
}

// Caps is what a workspace has set, with what was spent this month.
type Caps struct {
	Month, ResetsAt time.Time
	db.WorkspaceCaps
}

func (l *Ledger) Caps(ctx context.Context, workspaceID string) (Caps, error) {
	now := l.now()
	c, err := l.store.GetWorkspaceCaps(ctx, workspaceID, spendMonth(now))
	return Caps{Month: spendMonth(now), ResetsAt: nextMonth(now), WorkspaceCaps: c}, err
}

func validCap(micros *int64) error {
	if micros != nil && (*micros < 0 || *micros > MaxCapMicros) {
		return fmt.Errorf("%w: use an amount between $0 and %s, or none", ErrInvalidCap, formatUSD(MaxCapMicros))
	}
	return nil
}

// CapChange sets a cap to Micros (nil = none). A nil *CapChange leaves it as it is.
type CapChange struct{ Micros *int64 }

// SetCaps changes the cap of the workspace and the one that everybody has.
func (l *Ledger) SetCaps(ctx context.Context, workspaceID string, organization, member *CapChange, actor Actor) error {
	detail := map[string]any{}
	for name, c := range map[string]*CapChange{"organizationMicros": organization, "memberDefaultMicros": member} {
		if c == nil {
			continue
		}
		if err := validCap(c.Micros); err != nil {
			return err
		}
		detail[name] = c.Micros
	}
	if len(detail) == 0 {
		return nil
	}
	var org, def **int64
	if organization != nil {
		org = &organization.Micros
	}
	if member != nil {
		def = &member.Micros
	}
	if err := l.store.SetWorkspaceCaps(ctx, workspaceID, org, def); err != nil {
		return err
	}
	l.capsChanged(workspaceID, actor, "workspace:"+workspaceID, detail)
	return nil
}

// SetMemberCap gives a person a cap of their own (Micros nil = none). A nil change goes back to everybody's.
func (l *Ledger) SetMemberCap(ctx context.Context, workspaceID, userID string, c *CapChange, actor Actor) error {
	detail := map[string]any{"default": c == nil}
	var micros **int64
	if c != nil {
		if err := validCap(c.Micros); err != nil {
			return err
		}
		micros, detail["micros"] = &c.Micros, c.Micros
	}
	if err := l.store.SetMemberCap(ctx, workspaceID, userID, micros); err != nil {
		return err
	}
	l.capsChanged(workspaceID, actor, "user:"+userID, detail)
	return nil
}

func (l *Ledger) capsChanged(workspaceID string, actor Actor, resource string, detail map[string]any) {
	l.audit(workspaceID, actor, "billing.caps_change", resource, detail)
	l.notify(workspaceID)
	l.allowsMore(workspaceID)
}
