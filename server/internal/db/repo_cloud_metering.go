package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// metered_at is until when a sandbox is billed, and the next stretch begins there. With metered_unknown it may run, and nobody
// knows since when (TON-487): CloudSandboxRow.MeteredAt is nil then.

// cloudNoWake: no call is under way that may wake the sandbox. Only a statement after lockCloudSandboxTx sees every one.
const cloudNoWake = `NOT EXISTS (SELECT 1 FROM cloud_sandbox_wakes w WHERE w.sandbox_id = cloud_sandboxes.id AND w.until > clock_timestamp())`

func lockCloudSandboxTx(ctx context.Context, tx pgx.Tx, id string) (state string, err error) {
	err = tx.QueryRow(ctx, `SELECT state FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&state)
	return state, mapNotFound(err)
}

// changeMetering runs one update on the locked row. false: its condition didn't hold.
func (d *DB) changeMetering(ctx context.Context, id, update string, args ...any) (changed bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := lockCloudSandboxTx(ctx, tx, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, update, append([]any{id}, args...)...)
		changed = tag.RowsAffected() == 1
		return err
	})
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("meter cloud sandbox: %w", err)
	}
	return changed, nil
}

// MeterCloudSandbox adds running seconds and cost (micro-USD) as of at. from is the metered_at that they were counted from:
// false when it is another one by now or a wake is under way, and nothing was added.
func (d *DB) MeterCloudSandbox(ctx context.Context, id string, from *time.Time, seconds, micros int64, at time.Time) (bool, error) {
	return d.changeMetering(ctx, id, `UPDATE cloud_sandboxes SET run_seconds = run_seconds + $2, cost_micros = cost_micros + $3, metered_at = $4, metered_unknown = FALSE
		WHERE id = $1 AND CASE WHEN metered_unknown THEN NULL ELSE metered_at END IS NOT DISTINCT FROM $5 AND `+cloudNoWake, seconds, micros, at.UTC(), from)
}

// SetCloudSandboxMetered sets metered_at without adding time (start of a run). It never goes back: what a pass has metered
// meanwhile is paid. While a wake is under way it stays unknown.
func (d *DB) SetCloudSandboxMetered(ctx context.Context, id string, at time.Time) error {
	_, err := d.changeMetering(ctx, id, `UPDATE cloud_sandboxes SET metered_at = GREATEST(metered_at, $2), metered_unknown = FALSE WHERE id = $1 AND `+cloudNoWake, at.UTC())
	return err
}

// BeginCloudWake comes before a call that may wake a running sandbox. In one step it adds what ran from from to to and notes
// the call: from then on no server bills it or says since when it runs, until EndCloudWake or for CloudWakeClaim. billed is
// false when somebody else has metered since from.
func (d *DB) BeginCloudWake(ctx context.Context, id, wake string, from *time.Time, seconds, micros int64, to time.Time) (billed bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		state, err := lockCloudSandboxTx(ctx, tx, id)
		if err != nil || state != "running" {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_sandbox_wakes WHERE sandbox_id = $1 AND until <= clock_timestamp()`, id); err != nil {
			return err
		}
		if seconds > 0 && from != nil {
			tag, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET run_seconds = run_seconds + $2, cost_micros = cost_micros + $3, metered_at = $4
				WHERE id = $1 AND metered_at = $5 AND NOT metered_unknown`, id, seconds, micros, to.UTC(), *from)
			if err != nil {
				return err
			}
			billed = tag.RowsAffected() == 1
		}
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET metered_unknown = TRUE WHERE id = $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud_sandbox_wakes (id, sandbox_id, until) VALUES ($1, $2, clock_timestamp() + make_interval(secs => $3))`, wake, id, CloudWakeClaim.Seconds())
		return err
	})
	if err != nil {
		return false, fmt.Errorf("begin cloud wake: %w", err)
	}
	return billed, nil
}

// EndCloudWake is the end of that call. awake: the provider confirmed that the sandbox runs, so it is billed from at, also when a
// copy of its disk had started it, unless another call is still under way. Otherwise the first pass that sees it run says since when.
func (d *DB) EndCloudWake(ctx context.Context, id, wake string, awake bool, at time.Time) error {
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := lockCloudSandboxTx(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_sandbox_wakes WHERE id = $1`, wake); err != nil || !awake {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET metered_at = GREATEST(metered_at, $2), metered_unknown = FALSE, copy_op = 0 WHERE id = $1 AND state = 'running' AND `+cloudNoWake, id, at.UTC())
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("end cloud wake: %w", err)
	}
	return nil
}
