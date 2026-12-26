package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A server that stops or crashes cuts the turns it runs (TON-374). Their agents may outlive it, so what
// waits in such a thread starts only when the server that stopped has written down that the agent ended, or
// when a person says so.

// EndCutTurn stores the end of a turn this server cuts because it stops, whether its agent has ended, and who
// its thread then goes on as by itself.
func (d *DB) EndCutTurn(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64, agentStopped bool, goOn GoOn) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// Its thread first, then the turn: the order in which a new turn locks them.
		if err := markCut(ctx, tx, []string{turnID}, agentStopped); err != nil {
			return err
		}
		if agentStopped {
			if err := letGoOn(ctx, tx, turnID, goOn); err != nil {
				return err
			}
		}
		_, err := updateTurnStatus(ctx, tx, turnID, status, errCode, errMsg, durationMS)
		return err
	})
}

// markCut notes whether the agents of cut turns have stopped. If not, the next agent in their threads is told,
// and what people and other agents sent and what waits there is tied to the cut turn (the last one, should a
// thread have several), also what was tied to an earlier one: a click on the earlier hold then sends nothing.
// What the server itself sends (crew updates, timers, automations) goes on, and so does everything in a
// captain's or workstream's thread: it coordinates and must not stand still.
func markCut(ctx context.Context, tx pgx.Tx, turnIDs []string, agentStopped bool) error {
	// The lock of EnqueueThreadMessage: a message stored right now is either seen here or comes after the cut.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id IN (SELECT thread_id FROM turns WHERE id = ANY($1)) ORDER BY id FOR NO KEY UPDATE`, turnIDs); err != nil {
		return fmt.Errorf("lock cut threads: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		WITH cut AS (UPDATE turns SET agent_stopped = $2 WHERE id = ANY($1) RETURNING id, thread_id, turn_index),
		last AS (SELECT DISTINCT ON (thread_id) id, thread_id FROM cut WHERE NOT $2 ORDER BY thread_id, turn_index DESC, id),
		warned AS (UPDATE threads t SET warn_after_cut = TRUE FROM last WHERE t.id = last.thread_id)
		UPDATE thread_queued_messages q SET after_cut = last.id, held = FALSE FROM last JOIN threads t ON t.id = last.thread_id
		WHERE q.thread_id = t.id AND q.start_error = '' AND NOT t.is_captain
			AND COALESCE(q.source->>'kind', '') NOT IN ('crew_update', 'timer', 'automation', 'outcome', 'flow')`, turnIDs, agentStopped); err != nil {
		return fmt.Errorf("mark cut turns: %w", err)
	}
	// Whatever happens to them, their captain hears of those that don't go on (CutCrewLeft).
	if _, err := tx.Exec(ctx, `INSERT INTO cut_crew_turns (turn_id) SELECT u.id FROM turns u JOIN threads t ON t.id = u.thread_id
		WHERE u.id = ANY($1) AND NOT u.stop_asked AND NOT t.is_captain AND COALESCE(t.captain_id, '') <> '' ON CONFLICT (turn_id) DO NOTHING`, turnIDs); err != nil {
		return fmt.Errorf("note cut crew turns: %w", err)
	}
	return nil
}

// SendAfterCut lets the messages start that wait behind this cut turn. False: none does (any more). Like the
// messages of a hold, one that then can't start stays with the reason instead of being dropped.
func (d *DB) SendAfterCut(ctx context.Context, threadID, cutTurnID string) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE thread_queued_messages SET after_cut = '', held = TRUE WHERE thread_id = $1 AND after_cut = $2 AND $2 <> ''`, threadID, cutTurnID)
	if err != nil {
		return false, fmt.Errorf("send messages after a cut turn: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// WarnAfterCut reports whether the thread's next agent has to be told that the last run was cut.
func (d *DB) WarnAfterCut(ctx context.Context, threadID string) (warn bool, err error) {
	err = d.pool.QueryRow(ctx, `SELECT warn_after_cut FROM threads WHERE id = $1`, threadID).Scan(&warn)
	return warn, err
}

// WarnedAfterCut: an agent that was told runs.
func (d *DB) WarnedAfterCut(ctx context.Context, threadID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE threads SET warn_after_cut = FALSE WHERE id = $1 AND warn_after_cut`, threadID)
	return err
}
