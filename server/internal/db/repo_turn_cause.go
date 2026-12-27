package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TurnCause is who caused a turn, and how, as it is now: it gets weaker while the turn runs, so ask at every use. It reads
// one row by its key.
func (d *DB) TurnCause(ctx context.Context, turnID string) (protocol.Cause, error) {
	var by, via string
	var directly bool
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(caused_by, ''), COALESCE(caused_via, ''), COALESCE(caused_directly, FALSE) FROM turns WHERE id = $1`, turnID).Scan(&by, &via, &directly)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.Cause{}, ErrNotFound
	}
	if err != nil {
		return protocol.Cause{}, fmt.Errorf("read the cause of a turn: %w", err)
	}
	return protocol.Cause{By: by, Via: protocol.SignIn(via), Directly: directly}.Checked(), nil
}

// WeakenTurnCause stores the cause of a running turn after input of another kind has joined it (TON-528). Who caused the
// turn stays.
func (d *DB) WeakenTurnCause(ctx context.Context, turnID string, c protocol.Cause) error {
	tag, err := d.pool.Exec(ctx, `UPDATE turns SET caused_via = $2, caused_directly = $3 WHERE id = $1`, turnID, string(c.Via), c.Directly)
	if err != nil {
		return fmt.Errorf("weaken the cause of a turn: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
