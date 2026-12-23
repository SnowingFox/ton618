package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A server that stops or crashes cuts the turns it runs (TON-374). Their agents may outlive it, so what
// waits in such a thread starts only when the server that stopped has written down that the agent ended, or
// when a person says so.

// EndCutTurn stores the end of a turn this server cuts because it stops, and whether its agent has ended.
func (d *DB) EndCutTurn(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64, agentStopped bool) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// Its thread first, then the turn: the order in which a new turn locks them.
		if err := markCut(ctx, tx, []string{turnID}, agentStopped); err != nil {
			return err
		}
		_, err := updateTurnStatus(ctx, tx, turnID, status, errCode, errMsg, durationMS)
		return err
	})
}

// markCut notes whether the agents of cut turns have stopped. If not, what people and other agents sent and
// what waits in their threads is tied to the cut turn (the last one, should a thread have several), also what
// was tied to an earlier one: a click on the earlier hold then sends nothing. Crew updates, timers and
// automations go on, and so does everything in a captain's or workstream's thread: it coordinates and must
// not stand still. The agent of the next turn is told about the cut run.
func markCut(ctx context.Context, tx pgx.Tx, turnIDs []string, agentStopped bool) error {
	// The lock of EnqueueThreadMessage: a message stored right now is either seen here or comes after the cut.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id IN (SELECT thread_id FROM turns WHERE id = ANY($1)) ORDER BY id FOR NO KEY UPDATE`, turnIDs); err != nil {
		return fmt.Errorf("lock cut threads: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		WITH cut AS (UPDATE turns SET agent_stopped = $2 WHERE id = ANY($1) RETURNING id, thread_id, turn_index),
		last AS (SELECT DISTINCT ON (thread_id) id, thread_id FROM cut ORDER BY thread_id, turn_index DESC, id)
		UPDATE thread_queued_messages q SET after_cut = last.id, held = FALSE FROM last JOIN threads t ON t.id = last.thread_id
		WHERE NOT $2 AND q.thread_id = t.id AND q.start_error = '' AND NOT t.is_captain
			AND COALESCE(q.source->>'kind', '') IN ('', 'connector', 'thread')`, turnIDs, agentStopped); err != nil {
		return fmt.Errorf("mark cut turns: %w", err)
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

// AgentMayStillRun reports whether the thread's last turn before turnIndex was cut and nobody knows that its
// agent has ended.
func (d *DB) AgentMayStillRun(ctx context.Context, threadID string, turnIndex int) (bool, error) {
	var may bool
	err := d.pool.QueryRow(ctx, `SELECT agent_stopped IS FALSE FROM turns WHERE thread_id = $1 AND turn_index < $2 ORDER BY turn_index DESC, created_at DESC LIMIT 1`, threadID, turnIndex).Scan(&may)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return may, err
}
