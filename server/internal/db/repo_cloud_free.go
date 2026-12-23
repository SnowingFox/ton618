package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Free Cloud time per person and month (TON-418), counted over all their workspaces: a new workspace is free to make.

// CloudFreeUsed is how many unit-seconds a person has used in the month that begins at month.
func (d *DB) CloudFreeUsed(ctx context.Context, userID string, month time.Time) (n int64, err error) {
	err = d.pool.QueryRow(ctx, `SELECT unit_seconds FROM cloud_free_use WHERE user_id = $1 AND month = $2::date`, userID, month).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// DrawCloudFree takes up to want unit-seconds out of what a person has left of limit, and returns how many it got.
func (b *BillingTx) DrawCloudFree(ctx context.Context, userID string, month time.Time, want, limit int64) (int64, error) {
	if userID == "" || want <= 0 || limit <= 0 {
		return 0, nil
	}
	if _, err := b.tx.Exec(ctx, `INSERT INTO cloud_free_use (user_id, month) VALUES ($1, $2::date) ON CONFLICT DO NOTHING`, userID, month); err != nil {
		return 0, fmt.Errorf("free cloud time: %w", err)
	}
	var used int64
	if err := b.tx.QueryRow(ctx, `SELECT unit_seconds FROM cloud_free_use WHERE user_id = $1 AND month = $2::date FOR UPDATE`, userID, month).Scan(&used); err != nil {
		return 0, fmt.Errorf("free cloud time: %w", err)
	}
	got := min(want, max(0, limit-used))
	if got > 0 {
		if _, err := b.tx.Exec(ctx, `UPDATE cloud_free_use SET unit_seconds = unit_seconds + $3 WHERE user_id = $1 AND month = $2::date`, userID, month, got); err != nil {
			return 0, fmt.Errorf("free cloud time: %w", err)
		}
	}
	return got, nil
}
