package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A message counts as read once the agent has confirmed it, not when it was sent (TON-635).

// MarkDelivered: an agent has the messages of these turns, that of turnIDs[0] in the session sessionID ("" = not known).
func (d *DB) MarkDelivered(ctx context.Context, sessionID string, turnIDs []string) error {
	if len(turnIDs) == 0 {
		return nil
	}
	if _, err := d.pool.Exec(ctx, `UPDATE turns SET delivery = 'delivered',
			harness_session_id = CASE WHEN id = $2 AND $3 <> '' THEN $3 ELSE harness_session_id END
		WHERE id = ANY($1) AND delivery <> 'withdrawn'`, turnIDs, turnIDs[0], strings.TrimSpace(sessionID)); err != nil {
		return fmt.Errorf("mark messages as read: %w", err)
	}
	return nil
}

// NeverReadTurns lists the thread's turns before index that ended before an agent had their message, newest first. kinds are the
// sources that count besides a person's own message.
func (d *DB) NeverReadTurns(ctx context.Context, threadID string, before int, kinds []string, limit int) ([]protocol.TurnRecord, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+turnListCols+` FROM turns
		WHERE thread_id = $1 AND turn_index < $2 AND delivery = 'pending' AND status IN ('failed', 'cancelled')
			AND (source IS NULL OR source->>'kind' = ANY($4))
		ORDER BY turn_index DESC, created_at DESC LIMIT $3`, threadID, before, limit, kinds)
	if err != nil {
		return nil, fmt.Errorf("list messages that nobody read: %w", err)
	}
	defer rows.Close()
	return scanTurnRows(rows)
}

// WithdrawTurn: the message of a turn that ended before an agent read it is back with whoever wrote it, userID ("" = whoever it
// was). false: an agent has read it, a newer turn takes it along, or it is withdrawn already.
func (d *DB) WithdrawTurn(ctx context.Context, threadID, turnID, userID string) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE turns SET delivery = 'withdrawn'
		WHERE id = $2 AND thread_id = $1 AND delivery = 'pending' AND status IN ('failed', 'cancelled') AND ($3 = '' OR COALESCE(user_id, '') = $3)
			AND NOT EXISTS (SELECT 1 FROM turns n WHERE n.thread_id = $1 AND n.turn_index > turns.turn_index)`,
		threadID, turnID, strings.TrimSpace(userID))
	if err != nil {
		return false, fmt.Errorf("withdraw a message: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// TurnsBetween lists the thread's turns after one index and before another, oldest first, at most limit.
func (d *DB) TurnsBetween(ctx context.Context, threadID string, after, before, limit int) ([]protocol.TurnRecord, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+turnListCols+` FROM turns WHERE thread_id = $1 AND turn_index > $2 AND turn_index < $3
		ORDER BY turn_index, created_at LIMIT $4`, threadID, after, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list turns between two: %w", err)
	}
	defer rows.Close()
	return scanTurnRows(rows)
}

// LastTurnBefore is the thread's newest turn other than turnID whose message an agent has read, or nil.
func (d *DB) LastTurnBefore(ctx context.Context, threadID, turnID string) (*protocol.TurnRecord, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+turnListCols+` FROM turns WHERE thread_id = $1 AND id <> $2
		AND NOT (delivery IN ('pending', 'withdrawn') AND status IN ('failed', 'cancelled')) ORDER BY turn_index DESC, created_at DESC LIMIT 1`, threadID, turnID)
	if err != nil {
		return nil, fmt.Errorf("read the last turn: %w", err)
	}
	defer rows.Close()
	turns, err := scanTurnRows(rows)
	if err != nil || len(turns) == 0 {
		return nil, err
	}
	return &turns[0], nil
}

// ListBlocksOfKind lists the thread's blocks of one kind, in their order.
func (d *DB) ListBlocksOfKind(ctx context.Context, threadID string, kind protocol.BlockKind) ([]protocol.ChatBlock, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at FROM thread_blocks
		WHERE thread_id = $1 AND kind = $2 ORDER BY seq ASC, created_at ASC`, threadID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("list blocks of a kind: %w", err)
	}
	return scanBlocks(rows)
}

// NameSession notes that the thread's turns of this harness, as far as nobody knows better, are in sessionID. It is called when
// the thread goes on in another file.
func (d *DB) NameSession(ctx context.Context, threadID string, harness protocol.HarnessID, sessionID string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE turns SET harness_session_id = $3 WHERE thread_id = $1 AND harness = $2 AND harness_session_id = '' AND delivery <> 'pending'`,
		threadID, string(harness), sessionID); err != nil {
		return fmt.Errorf("name the session of earlier turns: %w", err)
	}
	return nil
}
