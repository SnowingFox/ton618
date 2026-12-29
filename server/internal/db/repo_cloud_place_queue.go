package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudPlaceWait is a thread in the line for a sandbox (TON-621). ThreadID is the thread of the turn that waits.
type CloudPlaceWait struct {
	ThreadID, TurnID, WorkspaceID, OwnerUserID string
	Scope, Unit, ServiceID                     string
}

// PutCloudPlaceWait adds a thread to the end of the line, or says what it waits for now. It keeps its place.
func (d *DB) PutCloudPlaceWait(ctx context.Context, w CloudPlaceWait) error {
	if _, err := d.pool.Exec(ctx, `INSERT INTO cloud_place_queue (thread_id, turn_id, workspace_id, owner_user_id, scope, unit, service_id)
		SELECT $1, $2, $3, $4, $5, $6, $7 WHERE EXISTS (SELECT 1 FROM threads WHERE id = $1)
		ON CONFLICT (thread_id) DO UPDATE SET turn_id = EXCLUDED.turn_id, scope = EXCLUDED.scope, unit = EXCLUDED.unit, service_id = EXCLUDED.service_id`,
		w.ThreadID, w.TurnID, w.WorkspaceID, w.OwnerUserID, w.Scope, w.Unit, w.ServiceID); err != nil {
		return fmt.Errorf("wait for a sandbox: %w", err)
	}
	return nil
}

// LeaveCloudPlaceQueue takes a thread out of the line, unless another turn of it has the place by now. turnID "": whichever has it.
func (d *DB) LeaveCloudPlaceQueue(ctx context.Context, threadID, turnID string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cloud_place_queue WHERE thread_id = $1 AND ($2 = '' OR turn_id = $2)`, threadID, turnID); err != nil {
		return fmt.Errorf("leave the line for a sandbox: %w", err)
	}
	return nil
}

// ListCloudPlaceWaits returns the line, first come first.
func (d *DB) ListCloudPlaceWaits(ctx context.Context) ([]CloudPlaceWait, error) {
	rows, err := d.pool.Query(ctx, `SELECT thread_id, turn_id, workspace_id, owner_user_id, scope, unit, service_id FROM cloud_place_queue ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("read the line for a sandbox: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CloudPlaceWait])
	if err != nil {
		return nil, fmt.Errorf("read the line for a sandbox: %w", err)
	}
	return out, nil
}

// EndedPlaceWait is a thread in the line whose turn has ended. Cut: a stop of the server ended it before its agent did anything, so
// it starts again. One with work in it never does: starting again deletes that.
type EndedPlaceWait struct {
	ThreadID, TurnID string
	Cut              bool
}

func (d *DB) EndedPlaceWaits(ctx context.Context) ([]EndedPlaceWait, error) {
	rows, err := d.pool.Query(ctx, `SELECT q.thread_id, q.turn_id, COALESCE(t.status = 'cancelled' AND t.error_code = $1, FALSE)
			AND NOT EXISTS (SELECT 1 FROM thread_blocks b WHERE b.turn_id = q.turn_id AND b.kind NOT IN ('error', 'steer')
				AND NOT (b.kind = 'tool_call' AND COALESCE(b.payload->>'toolName', '') = ANY($2)))
		FROM cloud_place_queue q LEFT JOIN turns t ON t.id = q.turn_id
		WHERE t.id IS NULL OR t.status NOT IN ('running', 'queued') ORDER BY q.seq`, serverRestarted, []string{protocol.CarryoverToolName, protocol.RuntimeCLIToolName})
	if err != nil {
		return nil, fmt.Errorf("read cut turns in the line: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EndedPlaceWait])
	if err != nil {
		return nil, fmt.Errorf("read cut turns in the line: %w", err)
	}
	return out, nil
}

// keepPlaceTx gives the place of a turn to the one that runs in its stead. No agent had begun in it, so what waits behind it needs
// no person who looks first, and an automation run goes on in the new turn.
func keepPlaceTx(ctx context.Context, tx pgx.Tx, t protocol.TurnRecord) error {
	// Moved to a computer meanwhile: it needs no sandbox, so nothing else would take it out of the line before its agent works.
	leaves := func() error {
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_place_queue q USING threads t JOIN execution_targets x ON x.id = t.target_id
			WHERE q.thread_id = $1 AND t.id = q.thread_id AND x.kind <> $2`, t.ThreadID, string(protocol.TargetKindCloud)); err != nil {
			return fmt.Errorf("leave the line for a sandbox: %w", err)
		}
		return nil
	}
	if t.Replaces == "" {
		return leaves()
	}
	tag, err := tx.Exec(ctx, `UPDATE cloud_place_queue SET turn_id = $2 WHERE thread_id = $1 AND turn_id = $3`, t.ThreadID, t.ID, t.Replaces)
	if err != nil {
		return fmt.Errorf("keep the place in the line: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `WITH told AS (UPDATE threads SET warn_after_cut = FALSE WHERE id = $1 AND warn_after_cut)
		UPDATE thread_queued_messages SET after_cut = '', held = TRUE WHERE thread_id = $1 AND after_cut = $2`, t.ThreadID, t.Replaces); err != nil {
		return fmt.Errorf("keep the place in the line: %w", err)
	}
	if err := leaves(); err != nil {
		return err
	}
	if t.Source != nil && t.Source.RunID != "" {
		if _, err := tx.Exec(ctx, `UPDATE automation_runs SET turn_id = $2, status = 'running', reason = '', finished_at = NULL WHERE id = $1`, t.Source.RunID, t.ID); err != nil {
			return fmt.Errorf("link automation run: %w", err)
		}
	}
	return nil
}

// SetTurnOnCredits says whether credits stand behind a turn that had to wait: only then may it finish below zero.
func (d *DB) SetTurnOnCredits(ctx context.Context, turnID string, on bool) error {
	if _, err := d.pool.Exec(ctx, `UPDATE turns SET on_credits = $2 WHERE id = $1 AND on_credits <> $2`, turnID, on); err != nil {
		return fmt.Errorf("note the credits of a turn: %w", err)
	}
	return nil
}
