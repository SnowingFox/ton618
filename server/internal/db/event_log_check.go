package db

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

// While an answer streams, every piece of its text, its thinking and its tools' input is an event. Once the turn has ended the
// blocks hold the same as a whole, and the pieces are almost all of the log (TON-562). CheckEventLog finds out for which turns
// that is true. It only reads.

// EventsShortenedThrough is the newest event that was taken out of the thread's log, 0 for none.
func (d *DB) EventsShortenedThrough(ctx context.Context, threadID string) (through int64, err error) {
	err = d.pool.QueryRow(ctx, `SELECT events_shortened_through FROM threads WHERE id = $1`, threadID).Scan(&through)
	return through, mapNotFound(err)
}

// EventPieces are the pieces of one ended turn. Differs says why its blocks can't stand in for them, "" when they can.
type EventPieces struct {
	TurnID  string
	Index   int
	Pieces  int64
	Bytes   int64
	Differs string
}

// ThreadsWithEndedTurns lists the threads, id and code, that have a turn which ended before that time.
func (d *DB) ThreadsWithEndedTurns(ctx context.Context, before time.Time) (threads [][2]string, err error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, code FROM threads t
		WHERE EXISTS (SELECT 1 FROM turns u WHERE u.thread_id = t.id AND u.status IN ('completed', 'failed', 'cancelled') AND u.completed_at < $1)
		ORDER BY created_at, id`, before)
	if err != nil {
		return nil, fmt.Errorf("list threads with ended turns: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t [2]string, err error) { return t, row.Scan(&t[0], &t[1]) })
}

// CheckEventLog rebuilds every turn of the thread that ended before that time from its events and compares it with its blocks.
func (d *DB) CheckEventLog(ctx context.Context, threadID string, before time.Time) (out []EventPieces, err error) {
	err = d.readAtOneMoment(ctx, func(tx pgx.Tx) error {
		turns, err := listTurns(ctx, tx, threadID)
		if err != nil {
			return err
		}
		checks := map[string]*turnCheck{}
		for _, turn := range turns {
			if ended, err := time.Parse(time.RFC3339Nano, turn.CompletedAt); err == nil && ended.Before(before) && turn.Status != protocol.TurnStatusRunning && turn.Status != protocol.TurnStatusQueued {
				state := turnblocks.New(threadID)
				checks[turn.ID] = &turnCheck{turn: turn, state: state, replay: turnblocks.NewReplay(state), grown: map[string]bool{}}
			}
		}
		if err := readTurnEvents(ctx, tx, threadID, checks); err != nil {
			return err
		}
		blocks, err := listBlocks(ctx, tx, threadID)
		if err != nil {
			return err
		}
		stored := make(map[string]protocol.ChatBlock, len(blocks))
		for _, b := range blocks {
			stored[b.ID] = b
		}
		for _, turn := range turns {
			if c := checks[turn.ID]; c != nil && c.pieces > 0 {
				c.replay.Finish()
				out = append(out, EventPieces{TurnID: turn.ID, Index: turn.TurnIndex, Pieces: c.pieces, Bytes: c.bytes, Differs: c.differs(stored)})
			}
		}
		return nil
	})
	return out, err
}

type turnCheck struct {
	turn   protocol.TurnRecord
	state  *turnblocks.State
	replay *turnblocks.Replay
	grown  map[string]bool // blocks that pieces were added to
	pieces int64
	bytes  int64
}

// isPiece: the event only adds to a text, a thought or the input of a tool. What a tool printed is none, and stays.
func isPiece(ev protocol.StreamEvent) bool {
	switch ev.Type {
	case "text_delta", "thinking_delta":
		return ev.Title == ""
	case "tool_call_delta":
		return ev.InputDelta != "" && ev.OutputDelta == "" && ev.Status == "" && len(ev.Input) == 0
	}
	return false
}

// readTurnEvents reads the thread's log once, however many turns it has.
func readTurnEvents(ctx context.Context, q rowQuerier, threadID string, checks map[string]*turnCheck) error {
	rows, err := q.Query(ctx, `
		SELECT seq, turn_id, event_type, created_at, payload, pg_column_size(e.*)
		FROM thread_events e WHERE thread_id = $1 AND turn_id IS NOT NULL ORDER BY seq`, threadID)
	if err != nil {
		return fmt.Errorf("read the event log: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var seq, size int64
		var turnID, eventType string
		var createdAt time.Time
		var payload []byte
		if err := rows.Scan(&seq, &turnID, &eventType, &createdAt, &payload, &size); err != nil {
			return fmt.Errorf("read the event log: %w", err)
		}
		c := checks[turnID]
		if c == nil {
			continue
		}
		rec := decodeThreadEvent(seq, threadID, turnID, eventType, createdAt, payload)
		if isPiece(rec.Event) {
			c.pieces, c.bytes = c.pieces+1, c.bytes+size
			c.grown[rec.Event.BlockID] = true
		}
		c.replay.Add(rec)
	}
	return rows.Err()
}

// differs says what the turn's blocks lack of its pieces.
func (c *turnCheck) differs(stored map[string]protocol.ChatBlock) (why string) {
	switch through := c.turn.BlocksThroughSeq; {
	case cutShort(c.turn), through != nil && *through != blocksComplete:
		return "its blocks were never completed" // A read still rebuilds them from the pieces.
	}
	built := map[string]protocol.ChatBlock{}
	c.state.Each(func(b *protocol.ChatBlock) bool {
		built[b.ID] = *b
		return true
	})
	for id := range c.grown {
		b, ok := built[id]
		if !ok {
			return "a piece belongs to no block"
		}
		row, ok := stored[id]
		switch {
		case !ok || row.TurnID != c.turn.ID:
			return "a block is missing"
		case row.Kind != b.Kind:
			return "a block is of another kind"
		case row.Content != b.Content:
			return "a text is different"
		case !reflect.DeepEqual(wholeInput(row.Input), wholeInput(b.Input)):
			return "the input of a tool is different"
		}
	}
	return ""
}

// wholeInput is a tool's input without the pieces it was put together from, or what the pieces say when that is all there is.
func wholeInput(input map[string]any) any {
	pieces, _ := input["_partialInput"].(string)
	whole := make(map[string]any, len(input))
	for k, v := range input {
		if k != "_partialInput" {
			whole[k] = v
		}
	}
	if len(whole) > 0 || pieces == "" {
		return whole
	}
	if err := json.Unmarshal([]byte(pieces), &whole); err != nil {
		return pieces
	}
	return whole
}
