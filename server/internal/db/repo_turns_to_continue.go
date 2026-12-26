package db

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrContinueOver: the thread must not go on by itself (any more).
var ErrContinueOver = errors.New("it can't go on by itself any more")

// GoOn is who a cut turn acted as and where it ran. The zero value: its thread waits for a person.
type GoOn struct {
	UserID, TargetID string
	Stopped          *atomic.Bool // somebody pressed Stop, perhaps only just now
}

// letGoOn is part of the end of a turn whose agent has ended, before that end is stored. The caller holds the
// thread's row, as DontContinue does, so a Stop is either seen here or removes the row afterwards. It leaves
// out side threads, turns that answer a chat, everything that is not a computer of a person or of the server,
// an agent without a session to go on with, and a thread that went on by itself three times in a row.
func letGoOn(ctx context.Context, tx pgx.Tx, turnID string, as GoOn) error {
	if as.UserID == "" || as.Stopped != nil && as.Stopped.Load() {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO turns_to_continue (turn_id, thread_id, user_id, target_id, until)
		SELECT u.id, t.id, p.id, g.id, clock_timestamp() + INTERVAL '3 hours'
		FROM turns u JOIN threads t ON t.id = u.thread_id JOIN users p ON p.id = $2 JOIN execution_targets g ON g.id = $3 AND g.kind = 'local'
		WHERE u.id = $1 AND u.status IN ('queued', 'running') AND NOT u.stop_asked AND t.parent_thread_id IS NULL
			AND COALESCE(u.source->>'kind', '') <> 'connector' AND COALESCE(u.source->>'conversationId', '') = '' AND t.harness = u.harness AND t.harness_session_id <> ''
			AND NOT EXISTS (SELECT 1 FROM machines m WHERE m.target_id = g.id AND m.deleted_at IS NULL)
			AND 3 > (SELECT COUNT(*) FROM (
				SELECT source->>'kind' AS kind FROM turns WHERE thread_id = t.id ORDER BY turn_index DESC LIMIT 3
			) latest WHERE kind = 'restart')
		ON CONFLICT (turn_id) DO NOTHING`, turnID, as.UserID, as.TargetID)
	if err != nil {
		return fmt.Errorf("let the thread go on: %w", err)
	}
	return nil
}

// TurnToContinue is a cut turn whose thread goes on by itself.
type TurnToContinue struct{ ThreadID, TurnID, UserID, TargetID string }

// TurnsToContinue returns the threads people work in first, then crew threads and captains. Of one thread the earlier cut
// comes first: it is refused, and then the latest one starts.
func (d *DB) TurnsToContinue(ctx context.Context) ([]TurnToContinue, error) {
	rows, err := d.pool.Query(ctx, `
		WITH over AS (DELETE FROM turns_to_continue WHERE until <= clock_timestamp())
		SELECT c.thread_id, c.turn_id, c.user_id, c.target_id FROM turns_to_continue c JOIN threads t ON t.id = c.thread_id
		WHERE c.until > clock_timestamp()
		ORDER BY (t.is_captain OR COALESCE(t.captain_id, '') <> ''), t.last_activity_at DESC, c.until`)
	if err != nil {
		return nil, fmt.Errorf("list turns to continue: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TurnToContinue])
}

// takeContinue is the one check that decides whether a thread goes on, in the transaction that starts its next
// turn. The caller holds the thread's row and has checked the hold of new turns.
func takeContinue(ctx context.Context, tx pgx.Tx, next protocol.TurnRecord) error {
	if next.Source == nil || next.Source.Kind != protocol.MessageSourceRestart {
		return nil
	}
	tag, err := tx.Exec(ctx, `
		DELETE FROM turns_to_continue c USING threads t, turns u
		WHERE c.turn_id = $3 AND c.thread_id = $1 AND c.user_id = $2 AND c.until > clock_timestamp() AND t.id = c.thread_id AND u.id = c.turn_id
			AND t.last_turn_id = u.id AND u.status = 'cancelled' AND u.agent_stopped AND NOT u.stop_asked AND NOT t.archived
			AND t.target_id = c.target_id AND t.harness = u.harness AND t.harness_session_id <> ''
			AND (t.created_by_user_id = $2 OR $2 = ANY(t.editor_user_ids))
			AND EXISTS (SELECT 1 FROM workspace_members m WHERE m.workspace_id = t.workspace_id AND m.user_id = $2)
			AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.thread_id = t.id AND q.start_error = '')`, next.ThreadID, next.UserID, next.Source.CutTurnID)
	if err != nil {
		return fmt.Errorf("check whether the thread goes on: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrContinueOver
	}
	// Its first message says all that the note about a cut run would say.
	if _, err := tx.Exec(ctx, `UPDATE threads SET warn_after_cut = FALSE WHERE id = $1 AND warn_after_cut`, next.ThreadID); err != nil {
		return fmt.Errorf("let the thread go on: %w", err)
	}
	return nil
}

// DontContinue: the thread waits for a person, also when the turn that runs there now is cut later.
func (d *DB) DontContinue(ctx context.Context, threadID string) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR NO KEY UPDATE`, threadID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE turns SET stop_asked = TRUE WHERE thread_id = $1 AND status IN ('queued', 'running') AND NOT stop_asked`, threadID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM turns_to_continue WHERE thread_id = $1`, threadID)
		return err
	})
}

// DontContinueTurn: nothing goes on with this cut turn. A newer one in its thread may.
func (d *DB) DontContinueTurn(ctx context.Context, turnID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM turns_to_continue WHERE turn_id = $1`, turnID)
	return err
}

// DontContinueAny: every thread does, also when going on is switched on again later.
func (d *DB) DontContinueAny(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM turns_to_continue`)
	return err
}
