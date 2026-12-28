package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SeeCloudScreens adds what one server has seen in the terminals and desktops of a sandbox, and returns the latest of all
// servers. A zero time adds nothing.
func (d *DB) SeeCloudScreens(ctx context.Context, sandboxID string, input, active time.Time) (lastInput, lastActive time.Time, err error) {
	err = d.pool.QueryRow(ctx, `SELECT input_at, active_at FROM cloud_screens WHERE sandbox_id = $1`, sandboxID).Scan(&lastInput, &lastActive)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return lastInput, lastActive, fmt.Errorf("the use of a sandbox's screens: %w", err)
	}
	if err == nil && !input.After(lastInput) && !active.After(lastActive) {
		return lastInput, lastActive, nil
	}
	epoch := time.Unix(0, 0)
	if input.Before(epoch) {
		input = epoch
	}
	if active.Before(epoch) {
		active = epoch
	}
	err = d.pool.QueryRow(ctx, `INSERT INTO cloud_screens AS s (sandbox_id, input_at, active_at) VALUES ($1, $2, $3)
		ON CONFLICT (sandbox_id) DO UPDATE SET input_at = GREATEST(s.input_at, EXCLUDED.input_at), active_at = GREATEST(s.active_at, EXCLUDED.active_at)
		RETURNING input_at, active_at`, sandboxID, input, active).Scan(&lastInput, &lastActive)
	if err != nil {
		return lastInput, lastActive, fmt.Errorf("the use of a sandbox's screens: %w", err)
	}
	return lastInput, lastActive, nil
}

// LastCloudTurn is when a turn last began or ended in a sandbox (zero = none did).
func (d *DB) LastCloudTurn(ctx context.Context, sandboxID string) (time.Time, error) {
	var at time.Time
	err := d.pool.QueryRow(ctx, `SELECT at FROM cloud_sandbox_events WHERE sandbox_id = $1 AND type IN ($2, $3) ORDER BY at DESC, id DESC LIMIT 1`,
		sandboxID, protocol.CloudEventTurnStarted, protocol.CloudEventTurnEnded).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("the last turn of a sandbox: %w", err)
	}
	return at, nil
}
