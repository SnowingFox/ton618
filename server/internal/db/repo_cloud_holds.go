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
	Side      bool   // the turn of a read-only side thread
}

// cloudHoldLive: a hold without a sign of life for 30 s counts as dead, its server is probably gone. The row stays until
// the sandbox pauses or ends, so a server that only lost the database can go on with it. h is cloud_sandbox_holds.
const cloudHoldLive = `h.seen_at > clock_timestamp() - INTERVAL '30 seconds'`

// cloudHolder is the oldest live holder of sandbox s, ” when nobody holds it.
const cloudHolder = `COALESCE((SELECT h.holder FROM cloud_sandbox_holds h WHERE h.sandbox_id = s.id AND ` + cloudHoldLive + ` ORDER BY h.since, h.hold LIMIT 1), '')`

// ErrCloudPublishing: a read-only side thread waits until the server has published the work of the sandbox.
var ErrCloudPublishing = errors.New("the work in this sandbox is being saved")

// TakeCloudHold gives h its hold, and counts a use with it unless the sandbox is not somebody's work (a snapshot build).
// Both happen or neither. It locks the row like ClaimCloudAgent, so a hold and a replacement of the agent never
// overlap. ErrConflict: it does not run, or a pause, its end or a replacement has begun.
func (d *DB) TakeCloudHold(ctx context.Context, h CloudHold, use bool) (CloudSandboxRow, error) {
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var state string
		var open, publishes, awake bool
		err := tx.QueryRow(ctx, `SELECT state, COALESCE(op_until > clock_timestamp(), FALSE), `+cloudPublishes+`, copy_op <> 0 FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, h.SandboxID).Scan(&state, &open, &publishes, &awake)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if state != "running" || open {
			return fmt.Errorf("%w: sandbox is %s", ErrConflict, state)
		}
		if awake {
			return ErrCloudAwakeAfterCopy
		}
		if h.Side && publishes {
			return fmt.Errorf("%w: %w", ErrConflict, ErrCloudPublishing)
		}
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes s SET use_count = use_count + $2::int, last_used_at = CASE WHEN $2::int = 1 THEN clock_timestamp() ELSE last_used_at END,
			last_active_at = CASE WHEN EXISTS (SELECT 1 FROM cloud_sandbox_holds h WHERE h.sandbox_id = s.id AND `+cloudHoldLive+`) THEN last_active_at ELSE clock_timestamp() END,
			state_version = state_version + 1, updated_at = NOW() WHERE id = $1`, h.SandboxID, map[bool]int{true: 1}[use]); err != nil {
			return cloudGuardError(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud_sandbox_holds (sandbox_id, server, hold, holder, side) VALUES ($1, $2, $3, $4, $5)`, h.SandboxID, h.Server, h.Number, h.Holder, h.Side)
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

// RenewCloudHolds is the sign of life for the holds a server has now, also for one that counted as dead while the
// database was away. It never brings one back that a pause, an end or its own server removed, and never waits for them:
// a row that is being removed now is skipped. The hold of a read-only side thread that counted as dead, or soon does, comes
// back only while nobody publishes from the sandbox: somebody may have got that claim because it was dead.
func (d *DB) RenewCloudHolds(ctx context.Context, holds []CloudHold) error {
	var ids, servers []string
	var numbers []int64
	for _, h := range holds {
		ids, servers, numbers = append(ids, h.SandboxID), append(servers, h.Server), append(numbers, h.Number)
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := d.pool.Exec(ctx, `WITH mine AS (
			SELECT h.sandbox_id, h.server, h.hold FROM cloud_sandbox_holds h
			JOIN unnest($1::text[], $2::text[], $3::bigint[]) AS x(id, server, hold) ON (h.sandbox_id, h.server, h.hold) = (x.id, x.server, x.hold)
			WHERE NOT h.side OR h.seen_at > clock_timestamp() - INTERVAL '20 seconds'
			FOR UPDATE OF h SKIP LOCKED)
		UPDATE cloud_sandbox_holds h SET seen_at = clock_timestamp() FROM mine
		WHERE (h.sandbox_id, h.server, h.hold) = (mine.sandbox_id, mine.server, mine.hold)`, ids, servers, numbers)
	if err != nil {
		return fmt.Errorf("renew cloud holds: %w", err)
	}
	_, err = d.pool.Exec(ctx, `WITH late AS (
			SELECT h.sandbox_id, h.server, h.hold FROM cloud_sandbox_holds h
			JOIN unnest($1::text[], $2::text[], $3::bigint[]) AS x(id, server, hold) ON (h.sandbox_id, h.server, h.hold) = (x.id, x.server, x.hold)
			WHERE h.side AND h.seen_at <= clock_timestamp() - INTERVAL '20 seconds'),
		free AS (SELECT s.id FROM cloud_sandboxes s WHERE s.id IN (SELECT sandbox_id FROM late) AND NOT `+cloudPublishes+` FOR UPDATE OF s SKIP LOCKED)
		UPDATE cloud_sandbox_holds h SET seen_at = clock_timestamp() FROM late JOIN free ON free.id = late.sandbox_id
		WHERE (h.sandbox_id, h.server, h.hold) = (late.sandbox_id, late.server, late.hold)`, ids, servers, numbers)
	if err != nil {
		return fmt.Errorf("renew cloud holds of side threads: %w", err)
	}
	return nil
}

// SideThreadHoldsCloudSandbox reports whether the turn of a read-only side thread runs in a sandbox, on any server.
func (d *DB) SideThreadHoldsCloudSandbox(ctx context.Context, sandboxID string) (held bool, err error) {
	err = d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandbox_holds h WHERE h.sandbox_id = $1 AND h.side AND `+cloudHoldLive+`)`, sandboxID).Scan(&held)
	if err != nil {
		return false, fmt.Errorf("side threads in a cloud sandbox: %w", err)
	}
	return held, nil
}

// CloudHolders are the turns (or other holders) that hold a sandbox now, on any server.
func (d *DB) CloudHolders(ctx context.Context, sandboxID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT h.holder FROM cloud_sandbox_holds h WHERE h.sandbox_id = $1 AND `+cloudHoldLive+` ORDER BY h.since, h.hold`, sandboxID)
	if err != nil {
		return nil, fmt.Errorf("holders of a cloud sandbox: %w", err)
	}
	holders, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("holders of a cloud sandbox: %w", err)
	}
	return holders, nil
}
