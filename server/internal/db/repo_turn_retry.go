package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrNotLastTurn: the turn to run again is not the thread's last one any more, or it didn't fail. Nothing was changed.
var ErrNotLastTurn = errors.New("something newer is in this thread")

// ErrTurnHasMore: the agent has worked in the failed turn, and only a person who asks for it takes that away. Nothing was
// changed.
var ErrTurnHasMore = errors.New("the agent has already worked on this message")

// takeBackLastTurn removes the turn that next replaces (TurnRecord.Replaces), in the transaction that stores next. The
// thread's row is locked, so no other server stores a turn between the look and the removal. It returns the messages that
// were added to the old turn: they belong to next now (keepAdded).
func takeBackLastTurn(ctx context.Context, tx pgx.Tx, next protocol.TurnRecord) ([]protocol.ChatBlock, error) {
	threadID, turnID := next.ThreadID, next.Replaces
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR UPDATE`, threadID); err != nil {
		return nil, fmt.Errorf("lock thread: %w", err)
	}
	var id, status, code string
	var index int
	err := tx.QueryRow(ctx, `SELECT id, turn_index, status, error_code FROM turns WHERE thread_id = $1 ORDER BY turn_index DESC, created_at DESC LIMIT 1`, threadID).Scan(&id, &index, &status, &code)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("read latest turn: %w", err)
	}
	cut := status == string(protocol.TurnStatusCancelled) && code == serverRestarted
	if id != turnID || status != string(protocol.TurnStatusFailed) && !(cut && next.ReplacesWork) {
		return nil, ErrNotLastTurn
	}
	if !next.ReplacesWork {
		if err := refuseWithMore(ctx, tx, threadID, turnID); err != nil {
			return nil, err
		}
	}
	added, err := addedMessages(ctx, tx, threadID, turnID, true)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(added))
	for i, b := range added {
		ids[i] = b.SteerID
	}
	// They go on as messages of next, and no turn reads them a second time.
	if _, err := tx.Exec(ctx, `DELETE FROM thread_notes WHERE thread_id = $1 AND sent_to = $2 AND id = ANY($3) AND read_at IS NULL`, threadID, turnID, ids); err != nil {
		return nil, fmt.Errorf("take over the messages of a turn: %w", err)
	}
	var session *string
	if index <= 1 { // nothing is left to go on with
		session = new(string)
	}
	_, err = rewindTurns(ctx, tx, threadID, index, session, nil)
	return added, err
}

// refuseWithMore: nobody has asked for the retry, so it takes nothing away that somebody could miss.
func refuseWithMore(ctx context.Context, tx pgx.Tx, threadID, turnID string) error {
	var waits, worked bool // a message that somebody sent since is newer too
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM thread_queued_messages WHERE thread_id = $1 AND start_error = ''),
			EXISTS (SELECT 1 FROM thread_blocks WHERE turn_id = $2 AND kind NOT IN ('error', 'steer')
				AND NOT (kind = 'tool_call' AND COALESCE(payload->>'toolName', '') = ANY($3)))`,
		threadID, turnID, []string{protocol.CarryoverToolName, protocol.RuntimeCLIToolName}).Scan(&waits, &worked); err != nil {
		return fmt.Errorf("read what the failed turn holds: %w", err)
	}
	if waits {
		return ErrNotLastTurn
	}
	if worked {
		return ErrTurnHasMore
	}
	return nil
}

// AddedMessages are the messages that came into a turn while it started or ran, in order: its steer blocks. A note that its
// agent never got is not among them: it waits for the thread's next turn.
func (d *DB) AddedMessages(ctx context.Context, threadID, turnID string) ([]protocol.ChatBlock, error) {
	return addedMessages(ctx, d.pool, threadID, turnID, false)
}

// sentInto: also those that were sent into this turn and that its agent never got.
func addedMessages(ctx context.Context, q rowQuerier, threadID, turnID string, sentInto bool) ([]protocol.ChatBlock, error) {
	blocks, err := listBlocksForTurns(ctx, q, threadID, []string{turnID}, false)
	if err != nil {
		return nil, fmt.Errorf("read the messages of a turn: %w", err)
	}
	events, err := listTurnSteerEventsForTurns(ctx, q, threadID, []string{turnID}) // a block can be stored later than its event
	if err != nil {
		return nil, fmt.Errorf("read the messages of a turn: %w", err)
	}
	added := slices.DeleteFunc(synthesizeSteerBlocks(threadID, blocks, events), func(b protocol.ChatBlock) bool { return b.Kind != protocol.BlockKindSteer })
	if len(added) == 0 {
		return nil, nil
	}
	ids := make([]string, len(added))
	for i, b := range added {
		ids[i] = b.SteerID
	}
	rows, err := q.Query(ctx, `SELECT id FROM thread_notes WHERE thread_id = $1 AND id = ANY($2) AND read_at IS NULL AND NOT ($3 AND sent_to = $4)`, threadID, ids, sentInto, turnID)
	if err != nil {
		return nil, fmt.Errorf("read waiting notes: %w", err)
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read waiting notes: %w", err)
	}
	return slices.DeleteFunc(added, func(b protocol.ChatBlock) bool { return slices.Contains(waiting, b.SteerID) }), nil
}

// keepAdded stores the messages of the turn that next has replaced as messages of next. They keep their order and stand
// before all that next will write.
func keepAdded(ctx context.Context, tx pgx.Tx, next protocol.TurnRecord, added []protocol.ChatBlock, now time.Time) error {
	for _, b := range added {
		if strings.TrimSpace(b.SteerID) == "" { // an old server's
			b.SteerID = uuid.NewString()
		}
		b.ID, b.TurnID = "steer-"+b.SteerID, next.ID
		if b.ReplyTo != nil && b.ReplyTo.TurnID == next.Replaces {
			ref := *b.ReplyTo
			ref.TurnID, b.ReplyTo = next.ID, &ref
		}
		args, err := upsertBlockArgs(&b, now, now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, upsertBlockSQL, args...); err != nil {
			return fmt.Errorf("keep a message of the replaced turn: %w", err)
		}
	}
	return nil
}
