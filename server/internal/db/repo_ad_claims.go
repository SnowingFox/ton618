package db

import (
	"context"
	"fmt"
)

// AdClaimResult is what became of a claim; the two refusals are the reasons the API gives.
type AdClaimResult string

const (
	AdClaimed      AdClaimResult = "claimed"
	AdAlreadyAsked AdClaimResult = "not_here"
	AdLimitReached AdClaimResult = "limit"
)

// ClaimAnswerAd takes the one ad request turnID may ever make, within the limits per person and for
// the whole server on this UTC day. Claims take turns (advisory lock), so two at once cannot both
// get the last one.
func (d *DB) ClaimAnswerAd(ctx context.Context, turnID, userID string, perPerson, perServer int) (AdClaimResult, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin ad claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618.ad_claims'))`); err != nil {
		return "", fmt.Errorf("lock ad claims: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ad_claims WHERE day < (NOW() AT TIME ZONE 'UTC')::date - 1`); err != nil {
		return "", fmt.Errorf("drop old ad claims: %w", err)
	}
	var asked bool
	var person, server int
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM ad_claims WHERE turn_id = $1),
			COUNT(*) FILTER (WHERE user_id = $2), COUNT(*)
		FROM ad_claims WHERE day = (NOW() AT TIME ZONE 'UTC')::date`, turnID, userID).Scan(&asked, &person, &server); err != nil {
		return "", fmt.Errorf("count ad claims: %w", err)
	}
	if asked {
		return AdAlreadyAsked, nil
	}
	if person >= perPerson || server >= perServer {
		return AdLimitReached, nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO ad_claims (turn_id, user_id, day) VALUES ($1, $2, (NOW() AT TIME ZONE 'UTC')::date)`, turnID, userID); err != nil {
		return "", fmt.Errorf("claim answer ad: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit ad claim: %w", err)
	}
	return AdClaimed, nil
}
