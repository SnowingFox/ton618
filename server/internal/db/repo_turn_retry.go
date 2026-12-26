package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrNotLastTurn: the turn to run again is not the thread's last one any more, or it didn't fail. Nothing was changed.
var ErrNotLastTurn = errors.New("something newer is in this thread")

// takeBackLastTurn removes a failed turn for the one that is stored in the same transaction (TurnRecord.Replaces). The
// thread's row is locked, so no other server stores a turn between the look and the removal.
func takeBackLastTurn(ctx context.Context, tx pgx.Tx, threadID, turnID string) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR UPDATE`, threadID); err != nil {
		return fmt.Errorf("lock thread: %w", err)
	}
	var id, status string
	var index int
	err := tx.QueryRow(ctx, `SELECT id, turn_index, status FROM turns WHERE thread_id = $1 ORDER BY turn_index DESC, created_at DESC LIMIT 1`, threadID).Scan(&id, &index, &status)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read latest turn: %w", err)
	}
	if id != turnID || status != string(protocol.TurnStatusFailed) {
		return ErrNotLastTurn
	}
	var waits bool // a message that somebody sent since is newer too
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM thread_queued_messages WHERE thread_id = $1 AND start_error = '')`, threadID).Scan(&waits); err != nil {
		return fmt.Errorf("read waiting messages: %w", err)
	}
	if waits {
		return ErrNotLastTurn
	}
	_, err = rewindTurns(ctx, tx, threadID, index, nil, nil)
	return err
}
