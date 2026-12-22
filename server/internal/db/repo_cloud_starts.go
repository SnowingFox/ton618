package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// BeginCloudStart notes a provider call that can start or wake a sandbox and that no state of
// cloud_sandboxes shows. It is refused with ErrTurnsHeld while new turns are held. A hold that begins
// later sees it (turn_hold_status.starting_sandboxes) until EndCloudStart.
func (d *DB) BeginCloudStart(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := refuseWhileHeld(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_starts WHERE started_at < clock_timestamp() - INTERVAL '10 minutes'`); err != nil {
			return fmt.Errorf("remove old cloud starts: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cloud_starts (id) VALUES ($1)`, id); err != nil {
			return fmt.Errorf("note cloud start: %w", err)
		}
		return nil
	})
}

func (d *DB) EndCloudStart(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cloud_starts WHERE id = $1`, id); err != nil {
		return fmt.Errorf("end cloud start: %w", err)
	}
	return nil
}
