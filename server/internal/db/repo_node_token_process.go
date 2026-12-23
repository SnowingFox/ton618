package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// BindNodeToken gives a live token to process (a hash) when nobody has it yet, and reports whether process is the one that
// has it. A token that nobody took in its time stays without one. Another process that comes in that time is written down.
// ErrNotFound: the token is revoked.
func (d *DB) BindNodeToken(ctx context.Context, id, process string, at time.Time) (its bool, err error) {
	err = d.pool.QueryRow(ctx, `
		UPDATE node_tokens SET
			bound_to = COALESCE(bound_to, CASE WHEN bind_until IS NULL OR bind_until > $3 THEN $2 END),
			contested_at = CASE WHEN bound_to <> $2 AND bind_until > $3 THEN COALESCE(contested_at, $3) ELSE contested_at END
		WHERE id = $1 AND revoked_at IS NULL
		RETURNING COALESCE(bound_to = $2, FALSE)`, id, process, at.UTC()).Scan(&its)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("bind node token: %w", err)
	}
	return its, nil
}

// CountLiveNodeTokens returns how many tokens can still register as nodeID. One that two processes came with while it was
// new counts twice: nobody can tell which of them is the agent.
func (d *DB) CountLiveNodeTokens(ctx context.Context, nodeID string, at time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) + COUNT(contested_at) FROM node_tokens
		WHERE node_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $2)`, nodeID, at.UTC()).Scan(&n)
	return n, err
}
