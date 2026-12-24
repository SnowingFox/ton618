package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// RetireFromCloudSandbox takes a thread whose work is saved out of a shared sandbox that it may no longer use, also when it
// is the last one. Nobody can work on that disk any more, and no later save can prove it: so when everything on it was saved
// right before, its end is permitted in the same transaction (ends). whole is CloudSandboxRow.SaveUntil of that save, nil when
// there was none. Otherwise the disk belongs to no thread, only to its person, and stays.
func (d *DB) RetireFromCloudSandbox(ctx context.Context, sandboxID, threadID string, whole *time.Time) (ends bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var proven bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE(save_until = $2::timestamptz, FALSE) FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, sandboxID, whole).Scan(&proven); err != nil {
			return mapNotFound(err)
		}
		others, err := othersTakeOverTx(ctx, tx, sandboxID, []string{threadID})
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE cloud_sandbox_members SET left_at = clock_timestamp(), saved_at = clock_timestamp()
			WHERE sandbox_id = $1 AND thread_id = $2 AND left_at IS NULL`, sandboxID, threadID); err != nil || others {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET thread_id = '', state_version = state_version + 1, updated_at = NOW()
			WHERE id = $1 AND thread_id = $2`, sandboxID, threadID); err != nil || !proven {
			return err
		}
		reason := protocol.CloudEndMoved
		err = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error { // a refused permit leaves nothing behind, and the thread is out all the same
			return d.transitionCloudSandboxTx(ctx, tx, sandboxID, -1, protocol.CloudSandboxKilling, CloudSandboxPatch{EndReason: &reason, EndHolds: true},
				&CloudEventRow{Type: protocol.CloudEventKilling, Reason: reason, ActorKind: protocol.CloudActorSystem, Data: map[string]any{"permit": string(CloudPermitMoved)}},
				storePermit(sandboxID, CloudPermitMoved, CloudDiskUse{}))
		})
		if ends = err == nil; errors.Is(err, ErrCloudNoPermit) {
			return nil
		}
		return err
	})
	if err != nil {
		return false, fmt.Errorf("retire from cloud sandbox: %w", err)
	}
	return ends, nil
}
