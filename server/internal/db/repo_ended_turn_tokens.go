package db

import (
	"context"
	"fmt"
	"time"
)

// AddEndedTurnToken remembers the hash of a turn token that is no longer valid (TON-388) and drops
// the ones that ended before keepAfter.
func (d *DB) AddEndedTurnToken(ctx context.Context, hash string, endedAt, keepAfter time.Time) error {
	if _, err := d.pool.Exec(ctx, `INSERT INTO ended_turn_tokens (token_hash, ended_at) VALUES ($1, $2) ON CONFLICT (token_hash) DO NOTHING`, hash, endedAt); err != nil {
		return fmt.Errorf("remember ended turn token: %w", err)
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM ended_turn_tokens WHERE ended_at < $1`, keepAfter); err != nil {
		return fmt.Errorf("drop old ended turn tokens: %w", err)
	}
	return nil
}

// TurnTokenEnded reports whether hash belongs to a turn token that ended after since.
func (d *DB) TurnTokenEnded(ctx context.Context, hash string, since time.Time) (bool, error) {
	var ended bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ended_turn_tokens WHERE token_hash = $1 AND ended_at >= $2)`, hash, since).Scan(&ended)
	if err != nil {
		return false, fmt.Errorf("look up ended turn token: %w", err)
	}
	return ended, nil
}
