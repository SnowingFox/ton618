package db

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

// Every event of a turn is logged at once, but its blocks are stored only now and then. A turn
// records the last event its rows contain (turns.blocks_through_seq), written together with them, so
// a read can apply exactly the events after it (TON-357).

// blocksComplete is the blocks_through_seq of an ended turn whose rows hold everything.
const blocksComplete int64 = -1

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
// and the turn ended.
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
		batch.Queue(upsertBlockSQL, args...)
	}
	return batch, nil
}

// upsertBlockSQL writes one block row; its arguments come from upsertBlockArgs.
const upsertBlockSQL = `
	INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	ON CONFLICT (id) DO UPDATE SET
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
		running := turn.Status == protocol.TurnStatusRunning || turn.Status == protocol.TurnStatusQueued
		if through := turn.BlocksThroughSeq; (through == nil && !running) || (through != nil && *through == blocksComplete) {
			continue
		}
		var after int64
		if turn.BlocksThroughSeq == nil && i > 0 {
			// Turns of a thread run one after another, so this one's events come after them.
			for _, b := range blocks {
				if b.TurnID == turns[i-1].ID {
					after = max(after, b.Seq)
				}
			}
		}
		state, err := replayUnstoredEvents(ctx, q, turn, blocks, after)
		if err != nil {
			return nil, err
		}
		if state == nil {
			continue
		}
		if turn.Status == protocol.TurnStatusCancelled {
			state.Cancel(turn.CompletedAt)
		}
		rowOf := make(map[string]int, len(blocks))
		for i := range blocks {
			rowOf[blocks[i].ID] = i
		}
		for _, b := range state.Changed() {
			protocol.StampToolBlock(&b)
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

// replayUnstoredEvents applies the turn's events after its stored blocks, or all of them when no
// server recorded what the rows contain (after is then a seq before the turn's first event, or 0).
// It returns nil when there is nothing to apply.
func replayUnstoredEvents(ctx context.Context, q rowQuerier, turn protocol.TurnRecord, blocks []protocol.ChatBlock, after int64) (*turnblocks.State, error) {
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
			var stored []protocol.ChatBlock
			if !rebuild {
				for _, b := range blocks {
					if b.TurnID == turn.ID {
						stored = append(stored, b)
					}
				}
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
		turn := protocol.TurnRecord{ID: turnID}
		var endedAt *time.Time
		// The lock makes this happen once when several people open the thread together.
		if err := tx.QueryRow(ctx, `SELECT thread_id, status, completed_at, blocks_through_seq FROM turns WHERE id = $1 FOR UPDATE`, turnID).
			Scan(&turn.ThreadID, &turn.Status, &endedAt, &turn.BlocksThroughSeq); err != nil {
			return mapNotFound(err)
		}
		if turn.BlocksThroughSeq != nil && *turn.BlocksThroughSeq == blocksComplete {
			return nil
		}
		if endedAt == nil {
			now := time.Now().UTC()
			endedAt = &now
		}
		stored, err := listBlocksForTurns(ctx, tx, turn.ThreadID, []string{turnID}, false)
		if err != nil {
			return err
		}
		// A row written after the turn ended (a task that reported later) is newer than the log.
		newer := map[string]bool{}
		for _, b := range stored {
			if at, err := time.Parse(time.RFC3339Nano, b.UpdatedAt); err == nil && at.After(*endedAt) {
				newer[b.ID] = true
			}
		}
		state, err := replayUnstoredEvents(ctx, tx, turn, stored, 0)
		if err != nil {
			return err
		}
		if state == nil {
			state = turnblocks.Load(turn.ThreadID, stored)
		}
		ts := formatTS(*endedAt)
		state.EndStreaming(ts)
		if turn.Status == protocol.TurnStatusCancelled {
			state.Cancel(ts)
		}
		changed := slices.DeleteFunc(state.Changed(), func(b protocol.ChatBlock) bool { return newer[b.ID] })
		batch, err := turnBlocksBatch(turnID, changed, blocksComplete, *endedAt)
		if err != nil {
			return err
		}
		return tx.SendBatch(ctx, batch).Close()
	})
}

// repairInterruptedTurns completes the turns a server restart cut short while an older server was in
// charge, before migration 094 or during a rollback: their last words are only in the event log. Each
// is rebuilt once, by the first read that meets it. It reports whether the thread must be read again.
func (d *DB) repairInterruptedTurns(ctx context.Context, turns []protocol.TurnRecord) bool {
	repaired := false
	for _, turn := range turns {
		if turn.Status != protocol.TurnStatusCancelled || turn.ErrorCode != "server_restarted" ||
			(turn.BlocksThroughSeq != nil && *turn.BlocksThroughSeq == blocksComplete) {
			continue
		}
		if err := d.StoreUnstoredEvents(ctx, turn.ID); err != nil {
			log.Printf("complete the blocks of interrupted turn %s: %v", turn.ID, err)
			continue
		}
		repaired = true
	}
	return repaired
}
