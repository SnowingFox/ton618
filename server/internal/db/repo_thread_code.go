package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// WantThreadCode notes that a cloud thread which was started without its project's code gets it with the next turn (TON-545),
// also in what the thread shows, which it returns (nil = it shows nothing about that now). ErrNotFound: it wasn't started so.
func (d *DB) WantThreadCode(ctx context.Context, threadID string) (*protocol.ThreadCheckoutStatus, error) {
	var raw []byte
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE cloud_thread_sync SET code_wanted = TRUE, updated_at = NOW() WHERE thread_id = $1 AND mode = 'empty'`, threadID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		err = tx.QueryRow(ctx, `UPDATE threads SET checkout_status = jsonb_set(checkout_status, '{sandbox,codeWanted}', 'true')
			WHERE id = $1 AND checkout_status->'sandbox'->>'getCode' = 'true' RETURNING checkout_status`, threadID).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil || raw == nil {
		return nil, err
	}
	st := &protocol.ThreadCheckoutStatus{}
	if err := json.Unmarshal(raw, st); err != nil {
		return nil, fmt.Errorf("read checkout status: %w", err)
	}
	return st, nil
}

// ThreadCodeArrived ends the start without the code: from now on the thread is one like any other. code_wanted stays until the
// agent was told (ThreadCodeTold). ErrConflict when nobody waits for the code any more.
func (d *DB) ThreadCodeArrived(ctx context.Context, threadID string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_thread_sync SET mode = '', updated_at = NOW()
		WHERE thread_id = $1 AND mode = 'empty' AND code_wanted`, threadID)
	if err != nil {
		return fmt.Errorf("note that the code is there: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (d *DB) ThreadCodeTold(ctx context.Context, threadID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_thread_sync SET code_wanted = FALSE WHERE thread_id = $1 AND mode <> 'empty'`, threadID)
	return err
}
