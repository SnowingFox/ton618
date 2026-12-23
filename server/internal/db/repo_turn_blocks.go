package db

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

// Every event of a turn is logged at once, but its blocks are stored only now and then. A turn
// records the last event its rows contain (turns.blocks_through_seq), written together with them, so
// a read can apply exactly the events after it (TON-357).

const (
	// blocksComplete is the blocks_through_seq of an ended turn whose rows hold everything.
	blocksComplete int64 = -1
	// serverRestarted is the error code of a turn that a server restart cut short.
	serverRestarted = "server_restarted"
)

// cutShort is true for a turn that ended with a server restart and whose rows may lack its last words:
// an older server ended it, before migration 094 or during a rollback.
func cutShort(turn protocol.TurnRecord) bool {
	return turn.Status == protocol.TurnStatusCancelled && turn.ErrorCode == serverRestarted &&
		(turn.BlocksThroughSeq == nil || *turn.BlocksThroughSeq != blocksComplete)
}

// rowQuerier is a pool or a transaction.
type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// StoreTurnBlocks stores blocks as the turn's exact state after event throughSeq, all or nothing.
// ended says that was the turn's last event, so the rows are complete from now on.
func (d *DB) StoreTurnBlocks(ctx context.Context, turnID string, blocks []protocol.ChatBlock, throughSeq int64, ended bool) error {
	if ended {
		throughSeq = blocksComplete
	}
	batch, err := turnBlocksBatch(turnID, blocks, throughSeq, time.Time{})
	if err != nil {
		return err
	}
	// One batch is one transaction.
	return d.pool.SendBatch(ctx, batch).Close()
}

// turnBlocksBatch dates the rows now, or, for a turn that ended at endedAt, when their blocks began
// and the turn ended. A row written after that end stays as it is.
func turnBlocksBatch(turnID string, blocks []protocol.ChatBlock, throughSeq int64, endedAt time.Time) (*pgx.Batch, error) {
	batch := &pgx.Batch{}
	// The turn first: everything that writes a turn's blocks locks in this order.
	batch.Queue(`UPDATE turns SET blocks_through_seq = $2 WHERE id = $1`, turnID, throughSeq)
	now := time.Now().UTC()
	for _, b := range blocks {
		created, updated := now, now
		if !endedAt.IsZero() {
			updated = endedAt
			if began, err := time.Parse(time.RFC3339Nano, b.CreatedAt); err == nil {
				created = began
			}
		}
		args, err := upsertBlockArgs(&b, created, updated)
		if err != nil {
			return nil, err
		}
		sql := upsertBlockSQL
		if !endedAt.IsZero() {
			sql += ` WHERE thread_blocks.updated_at <= EXCLUDED.updated_at`
		}
		batch.Queue(sql, args...)
	}
	return batch, nil
}

// upsertBlockSQL writes one block row; its arguments come from upsertBlockArgs. It names the thread in
// an update too, so the database refuses the write when the row belongs to another one (migration 102).
const upsertBlockSQL = `
	INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	ON CONFLICT (id) DO UPDATE SET
		thread_id = EXCLUDED.thread_id,
		turn_id = COALESCE(EXCLUDED.turn_id, thread_blocks.turn_id),
		kind = EXCLUDED.kind,
		seq = CASE WHEN EXCLUDED.seq > 0 THEN EXCLUDED.seq ELSE thread_blocks.seq END,
		payload = EXCLUDED.payload,
		updated_at = EXCLUDED.updated_at`

func upsertBlockArgs(b *protocol.ChatBlock, created, updated time.Time) ([]any, error) {
	if b.CreatedAt == "" {
		b.CreatedAt = formatTS(created)
	}
	b.UpdatedAt = formatTS(updated)
	payload, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("marshal chat block: %w", err)
	}
	return []any{b.ID, b.ThreadID, nullableString(b.TurnID), string(b.Kind), b.Seq, payload, created, updated}, nil
}

// withUnstoredEvents returns blocks with the events applied that the rows of turns don't contain
// yet. q must be one snapshot for turns, blocks and events.
func withUnstoredEvents(ctx context.Context, q rowQuerier, turns []protocol.TurnRecord, blocks []protocol.ChatBlock) ([]protocol.ChatBlock, error) {
	for i, turn := range turns {
		through := turn.BlocksThroughSeq
		running := turn.Status == protocol.TurnStatusRunning || turn.Status == protocol.TurnStatusQueued
		if (through == nil && !running && !cutShort(turn)) || (through != nil && *through == blocksComplete) {
			continue
		}
		var after int64
		if through == nil && i > 0 {
			// Turns of a thread run one after another, so this one's events come after them.
			for _, b := range blocks {
				if b.TurnID == turns[i-1].ID {
					after = max(after, b.Seq)
				}
			}
		}
		var endedAt time.Time
		if !running {
			endedAt = turnEnd(turn)
		}
		changed, err := unstoredBlocks(ctx, q, turn, blocks, after, endedAt)
		if err != nil {
			return nil, err
		}
		rowOf := make(map[string]int, len(blocks))
		for i := range blocks {
			rowOf[blocks[i].ID] = i
		}
		for _, b := range changed {
			if i, ok := rowOf[b.ID]; ok {
				blocks[i] = b
			} else {
				blocks = append(blocks, b)
			}
		}
		slices.SortStableFunc(blocks, func(a, b protocol.ChatBlock) int { return int(a.Seq - b.Seq) })
	}
	return blocks, nil
}

func turnEnd(turn protocol.TurnRecord) time.Time {
	if at, err := time.Parse(time.RFC3339Nano, turn.CompletedAt); err == nil {
		return at
	}
	return time.Now().UTC()
}

// unstoredBlocks applies the turn's events that its rows lack and returns the blocks that differ from
// their rows. What it returns for a turn that ended at endedAt (zero: it still runs) is exactly what
// StoreUnstoredEvents writes, so a page looks the same whether or not that could be stored. A row
// written after the end, such as a task that reported later, is newer than the turn's own events and
// is never among them.
func unstoredBlocks(ctx context.Context, q rowQuerier, turn protocol.TurnRecord, blocks []protocol.ChatBlock, after int64, endedAt time.Time) ([]protocol.ChatBlock, error) {
	rows := map[string]protocol.ChatBlock{}
	newer := map[string]bool{}
	var stored []protocol.ChatBlock
	for _, b := range blocks {
		if b.TurnID != turn.ID {
			continue
		}
		rows[b.ID] = b
		if at, err := time.Parse(time.RFC3339Nano, b.UpdatedAt); !endedAt.IsZero() && err == nil && at.After(endedAt) {
			newer[b.ID] = true
			b = turnblocks.Clone(b) // The replay works on it, and the caller still shows this row.
		}
		stored = append(stored, b)
	}
	state, err := replayUnstoredEvents(ctx, q, turn, stored, after)
	if err != nil {
		return nil, err
	}
	if !endedAt.IsZero() {
		if state == nil {
			state = turnblocks.Load(turn.ThreadID, stored)
		}
		state.EndStreaming(formatTS(endedAt))
		if turn.Status == protocol.TurnStatusCancelled {
			state.Cancel(formatTS(endedAt))
		}
	}
	if state == nil {
		return nil, nil
	}
	changed := slices.DeleteFunc(state.Changed(), func(b protocol.ChatBlock) bool { return newer[b.ID] })
	for i := range changed {
		if row, ok := rows[changed[i].ID]; ok {
			changed[i].CreatedAt = row.CreatedAt
		}
		if !endedAt.IsZero() {
			changed[i].UpdatedAt = formatTS(endedAt)
		}
		finishDecodedBlock(&changed[i])
	}
	return changed, nil
}

// replayUnstoredEvents applies the turn's events after its stored blocks, or all of them when no
// server recorded what the rows contain (after is then a seq before the turn's first event, or 0).
// It returns nil when there is nothing to apply.
func replayUnstoredEvents(ctx context.Context, q rowQuerier, turn protocol.TurnRecord, stored []protocol.ChatBlock, after int64) (*turnblocks.State, error) {
	rebuild := turn.BlocksThroughSeq == nil || *turn.BlocksThroughSeq == 0
	if !rebuild {
		after = *turn.BlocksThroughSeq
	}
	// Deltas are most of the log and need only their text.
	rows, err := q.Query(ctx, `
		SELECT seq, event_type, created_at,
			CASE WHEN small THEN COALESCE(payload->>'blockId', '') ELSE '' END,
			CASE WHEN small THEN COALESCE(payload->>'delta', '') ELSE '' END,
			CASE WHEN small THEN NULL ELSE payload END
		FROM (
			SELECT *, event_type IN ('text_delta', 'thinking_delta') AND NOT payload ? 'title' AS small
			FROM thread_events WHERE thread_id = $1 AND seq > $2 AND turn_id = $3
		) e
		ORDER BY seq
	`, turn.ThreadID, after, turn.ID)
	if err != nil {
		return nil, fmt.Errorf("read unstored events: %w", err)
	}
	defer rows.Close()
	var state *turnblocks.State
	var replay *turnblocks.Replay
	for rows.Next() {
		var seq int64
		var eventType, blockID, delta string
		var createdAt time.Time
		var payload []byte
		if err := rows.Scan(&seq, &eventType, &createdAt, &blockID, &delta, &payload); err != nil {
			return nil, fmt.Errorf("scan unstored event: %w", err)
		}
		if state == nil {
			if rebuild {
				stored = nil
			}
			state = turnblocks.Load(turn.ThreadID, stored)
			replay = turnblocks.NewReplay(state)
		}
		if payload == nil {
			replay.Add(protocol.ThreadEventRecord{Seq: seq, TS: formatTS(createdAt), Event: protocol.StreamEvent{
				Type: eventType, TurnID: turn.ID, BlockID: blockID, Delta: delta,
			}})
			continue
		}
		replay.Add(decodeThreadEvent(seq, turn.ThreadID, turn.ID, eventType, createdAt, payload))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read unstored events: %w", err)
	}
	if replay != nil {
		replay.Finish()
	}
	return state, nil
}

// StoreUnstoredEvents completes the blocks of a turn whose server is gone from its events. Tasks and
// tools that were still running stay so while the turn is not marked cancelled.
func (d *DB) StoreUnstoredEvents(ctx context.Context, turnID string) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		return storeUnstoredEvents(ctx, tx, turnID, func(protocol.TurnRecord) bool { return true })
	})
}

// storeUnstoredEvents does it once however many callers there are, and only while eligible holds for the
// turn as it is under the row lock.
func storeUnstoredEvents(ctx context.Context, tx pgx.Tx, turnID string, eligible func(protocol.TurnRecord) bool) error {
	turn := protocol.TurnRecord{ID: turnID}
	var completedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT thread_id, status, error_code, completed_at, blocks_through_seq FROM turns WHERE id = $1 FOR UPDATE`, turnID).
		Scan(&turn.ThreadID, &turn.Status, &turn.ErrorCode, &completedAt, &turn.BlocksThroughSeq); err != nil {
		return mapNotFound(err)
	}
	turn.CompletedAt = formatOptionalTS(completedAt)
	if (turn.BlocksThroughSeq != nil && *turn.BlocksThroughSeq == blocksComplete) || !eligible(turn) {
		return nil
	}
	stored, err := listBlocksForTurns(ctx, tx, turn.ThreadID, []string{turnID}, false)
	if err != nil {
		return err
	}
	endedAt := turnEnd(turn)
	changed, err := unstoredBlocks(ctx, tx, turn, stored, 0, endedAt)
	if err != nil {
		return err
	}
	batch, err := turnBlocksBatch(turnID, changed, blocksComplete, endedAt)
	if err != nil {
		return err
	}
	return tx.SendBatch(ctx, batch).Close()
}

// keepCutShortTurns stores what a read just put together for turns that a restart cut short, so later
// reads need not do it again. The read is complete without it: when it fails, that is only logged and the
// next read tries again. It outlives a caller who leaves, and never holds the read up for long.
func (d *DB) keepCutShortTurns(ctx context.Context, turns []protocol.TurnRecord) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, turn := range turns {
		if !cutShort(turn) {
			continue
		}
		if err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '1s'`); err != nil {
				return err
			}
			return storeUnstoredEvents(ctx, tx, turn.ID, cutShort)
		}); err != nil {
			log.Printf("store the blocks of interrupted turn %s: %s (the next read tries again)", turn.ID, errkind.Of(err))
		}
	}
}
