package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// SpendCaps are the caps that count for one person, with what was spent in the month. nil: no cap.
type SpendCaps struct {
	OrganizationMicros, MemberMicros *int64
	OrganizationSpent, MemberSpent   int64
}

const memberSpendCapsSQL = `
	SELECT c.organization_micros, CASE WHEN m.user_id IS NOT NULL THEN m.cap_micros ELSE c.member_default_micros END,
		COALESCE((SELECT SUM(micros) FROM billing_member_spend WHERE workspace_id = $1 AND month = $3), 0)::bigint,
		COALESCE((SELECT micros FROM billing_member_spend WHERE workspace_id = $1 AND month = $3 AND user_id = $2), 0)
	FROM (SELECT 1) one LEFT JOIN billing_caps c ON c.workspace_id = $1
	LEFT JOIN billing_member_caps m ON m.workspace_id = $1 AND m.user_id = $2`

func memberSpendCaps(ctx context.Context, q rowQuerier, workspaceID, userID string, month time.Time) (SpendCaps, error) {
	var s SpendCaps
	if err := q.QueryRow(ctx, memberSpendCapsSQL, workspaceID, userID, month).Scan(&s.OrganizationMicros, &s.MemberMicros, &s.OrganizationSpent, &s.MemberSpent); err != nil {
		return SpendCaps{}, fmt.Errorf("read spending caps: %w", err)
	}
	return s, nil
}

func (d *DB) MemberSpendCaps(ctx context.Context, workspaceID, userID string, month time.Time) (SpendCaps, error) {
	return memberSpendCaps(ctx, d.pool, workspaceID, userID, month)
}

// MemberSpendCaps reads them while the account is locked, so nothing is booked meanwhile.
func (b *BillingTx) MemberSpendCaps(ctx context.Context, userID string, month time.Time) (SpendCaps, error) {
	return memberSpendCaps(ctx, b.tx, b.workspaceID, userID, month)
}

// AddMemberSpend counts micros that userID ("" = nobody) spent of credits and balance.
func (b *BillingTx) AddMemberSpend(ctx context.Context, month time.Time, userID string, micros int64) error {
	if micros <= 0 {
		return nil
	}
	if _, err := b.tx.Exec(ctx, `INSERT INTO billing_member_spend (workspace_id, month, user_id, micros) VALUES ($1, $2, $3, $4)
		ON CONFLICT (workspace_id, month, user_id) DO UPDATE SET micros = billing_member_spend.micros + EXCLUDED.micros`,
		b.workspaceID, month, strings.TrimSpace(userID), micros); err != nil {
		return fmt.Errorf("count what a member spent: %w", err)
	}
	return nil
}

// TurnOnCredits reports whether turnID is a running turn of the workspace that began while there were credits for it.
func (b *BillingTx) TurnOnCredits(ctx context.Context, turnID string) (on bool, err error) {
	if strings.TrimSpace(turnID) == "" {
		return false, nil
	}
	err = b.tx.QueryRow(ctx, `SELECT u.on_credits FROM turns u JOIN threads t ON t.id = u.thread_id
		WHERE u.id = $1 AND t.workspace_id = $2 AND u.status IN ('queued', 'running')`, turnID, b.workspaceID).Scan(&on)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("read how a turn is paid: %w", err)
	}
	return on, nil
}

// WorkspaceCaps is everything that is set, and what everybody spent in the month ("" = work that is nobody's).
type WorkspaceCaps struct {
	OrganizationMicros, MemberDefaultMicros *int64
	OrganizationSpent                       int64
	Own                                     map[string]*int64 // people with a cap of their own, nil = none for them
	Spent                                   map[string]int64
}

func (d *DB) GetWorkspaceCaps(ctx context.Context, workspaceID string, month time.Time) (WorkspaceCaps, error) {
	out := WorkspaceCaps{Own: map[string]*int64{}, Spent: map[string]int64{}}
	err := d.pool.QueryRow(ctx, `SELECT organization_micros, member_default_micros FROM billing_caps WHERE workspace_id = $1`, workspaceID).
		Scan(&out.OrganizationMicros, &out.MemberDefaultMicros)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, fmt.Errorf("read spending caps: %w", err)
	}
	rows, err := d.pool.Query(ctx, `SELECT user_id, TRUE, cap_micros, 0::bigint FROM billing_member_caps WHERE workspace_id = $1
		UNION ALL SELECT user_id, FALSE, NULL, micros FROM billing_member_spend WHERE workspace_id = $1 AND month = $2`, workspaceID, month)
	if err != nil {
		return out, fmt.Errorf("read members' caps: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var user string
		var isCap bool
		var limit *int64
		var micros int64
		if err := rows.Scan(&user, &isCap, &limit, &micros); err != nil {
			return out, fmt.Errorf("read members' caps: %w", err)
		}
		if isCap {
			out.Own[user] = limit
			continue
		}
		out.Spent[user] = micros
		out.OrganizationSpent += micros
	}
	return out, rows.Err()
}

// SetWorkspaceCaps changes what is not nil. A pointer to nil removes the cap.
func (d *DB) SetWorkspaceCaps(ctx context.Context, workspaceID string, organization, member **int64) error {
	var org, def *int64
	if organization != nil {
		org = *organization
	}
	if member != nil {
		def = *member
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO billing_caps (workspace_id, organization_micros, member_default_micros) VALUES ($1, $3, $5)
		ON CONFLICT (workspace_id) DO UPDATE SET updated_at = NOW(),
			organization_micros = CASE WHEN $2 THEN $3 ELSE billing_caps.organization_micros END,
			member_default_micros = CASE WHEN $4 THEN $5 ELSE billing_caps.member_default_micros END`,
		workspaceID, organization != nil, org, member != nil, def); err != nil {
		return fmt.Errorf("set spending caps: %w", err)
	}
	return nil
}

// SetMemberCap gives userID a cap of their own (a pointer to nil = none for them), or with nil everybody's again.
func (d *DB) SetMemberCap(ctx context.Context, workspaceID, userID string, micros **int64) error {
	var err error
	if micros == nil {
		_, err = d.pool.Exec(ctx, `DELETE FROM billing_member_caps WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID)
	} else {
		_, err = d.pool.Exec(ctx, `INSERT INTO billing_member_caps (workspace_id, user_id, cap_micros) VALUES ($1, $2, $3)
			ON CONFLICT (workspace_id, user_id) DO UPDATE SET cap_micros = EXCLUDED.cap_micros, updated_at = NOW()`, workspaceID, userID, *micros)
	}
	if err != nil {
		return fmt.Errorf("set a member's cap: %w", err)
	}
	return nil
}
