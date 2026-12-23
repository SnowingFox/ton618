package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// CloudHold is one turn's hold on a sandbox (TON-434). Only its own server takes, renews and gives it back.
type CloudHold struct {
	SandboxID string
	Server    string // the server process
	Number    int64  // unique in that process
	Holder    string // turn id, or "prebuild"
}

// cloudHoldLive: a hold without a sign of life for 30 s is dead, its server is gone. h is cloud_sandbox_holds.
const cloudHoldLive = `h.seen_at > clock_timestamp() - INTERVAL '30 seconds'`

// cloudHolder is the oldest live holder of sandbox s, ” when nobody holds it.
const cloudHolder = `COALESCE((SELECT h.holder FROM cloud_sandbox_holds h WHERE h.sandbox_id = s.id AND ` + cloudHoldLive + ` ORDER BY h.since, h.hold LIMIT 1), '')`

// TakeCloudHold gives h its hold, and counts a use with it unless the sandbox is not somebody's work (a snapshot build).
// Both happen or neither. It locks the row like ClaimCloudAgent, so a hold and a replacement of the agent never
// overlap. Dead holds go. ErrConflict: it does not run, or a pause, its end or a replacement has begun.
func (d *DB) TakeCloudHold(ctx context.Context, h CloudHold, use bool) (CloudSandboxRow, error) {
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var state string
		var open bool
		err := tx.QueryRow(ctx, `SELECT state, COALESCE(op_until > clock_timestamp(), FALSE) FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, h.SandboxID).Scan(&state, &open)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if state != "running" || open {
			return fmt.Errorf("%w: sandbox is %s", ErrConflict, state)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_sandbox_holds h WHERE h.sandbox_id = $1 AND NOT `+cloudHoldLive, h.SandboxID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes s SET use_count = use_count + $2::int, last_used_at = CASE WHEN $2::int = 1 THEN clock_timestamp() ELSE last_used_at END,
			last_active_at = CASE WHEN EXISTS (SELECT 1 FROM cloud_sandbox_holds h WHERE h.sandbox_id = s.id) THEN last_active_at ELSE clock_timestamp() END,
			state_version = state_version + 1, updated_at = NOW() WHERE id = $1`, h.SandboxID, map[bool]int{true: 1}[use]); err != nil {
			return cloudGuardError(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud_sandbox_holds (sandbox_id, server, hold, holder) VALUES ($1, $2, $3, $4)`, h.SandboxID, h.Server, h.Number, h.Holder)
		return err
	})
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("take cloud sandbox: %w", err)
	}
	return d.GetCloudSandbox(ctx, h.SandboxID)
}

// GiveBackCloudHold ends exactly this hold. When no live one is left, idle is applied in the same step, so nobody who
// takes the sandbox now finds it on an idle clock. held: somebody else still has it.
func (d *DB) GiveBackCloudHold(ctx context.Context, h CloudHold, idle CloudSandboxPatch) (row CloudSandboxRow, held bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, h.SandboxID).Scan(new(string)); err != nil {
			return mapNotFound(err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_sandbox_holds WHERE sandbox_id = $1 AND server = $2 AND hold = $3`, h.SandboxID, h.Server, h.Number); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandbox_holds h WHERE h.sandbox_id = $1 AND `+cloudHoldLive+`)`, h.SandboxID).Scan(&held); err != nil {
			return err
		}
		if held {
			idle = CloudSandboxPatch{}
		}
		return d.transitionCloudSandboxTx(ctx, tx, h.SandboxID, -1, "", idle, nil, nil)
	})
	if err != nil {
		return CloudSandboxRow{}, held, fmt.Errorf("give back cloud sandbox: %w", err)
	}
	row, err = d.GetCloudSandbox(ctx, h.SandboxID)
	return row, held, err
}

// RenewCloudHolds is the sign of life for the holds a server has now. One that was cleared while the database was
// away comes back, as long as its sandbox runs.
func (d *DB) RenewCloudHolds(ctx context.Context, holds []CloudHold) error {
	var ids, servers, holders []string
	var numbers []int64
	for _, h := range holds {
		ids, servers, numbers, holders = append(ids, h.SandboxID), append(servers, h.Server), append(numbers, h.Number), append(holders, h.Holder)
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO cloud_sandbox_holds (sandbox_id, server, hold, holder)
		SELECT x.id, x.server, x.hold, x.holder FROM unnest($1::text[], $2::text[], $3::bigint[], $4::text[]) AS x(id, server, hold, holder)
		JOIN cloud_sandboxes s ON s.id = x.id AND s.state = 'running'
		ON CONFLICT (sandbox_id, server, hold) DO UPDATE SET seen_at = clock_timestamp()`, ids, servers, numbers, holders)
	if err != nil {
		return fmt.Errorf("renew cloud holds: %w", err)
	}
	return nil
}
