package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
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

// CheckEventLog puts the pieces of every turn of the thread that ended before that time together again and compares them with
// its blocks.
func (d *DB) CheckEventLog(ctx context.Context, threadID string, before time.Time) (out []EventPieces, err error) {
	err = d.readAtOneMoment(ctx, func(tx pgx.Tx) error {
		turns, err := listTurns(ctx, tx, threadID)
		if err != nil {
			return err
		}
		checks := map[string]*turnCheck{}
		for _, turn := range turns {
			if endedBefore(turn, before) {
				checks[turn.ID] = newTurnCheck(turn)
			}
		}
		if err := readTurnEvents(ctx, tx, threadID, 0, math.MaxInt64, checks); err != nil {
			return err
		}
		blocks, err := listBlocks(ctx, tx, threadID)
		if err != nil {
			return err
		}
		inputs, err := storedInputs(ctx, tx, threadID, "")
		if err != nil {
			return err
		}
		stored := make(map[string]protocol.ChatBlock, len(blocks))
		for _, b := range blocks {
			stored[b.ID] = b
		}
		for _, turn := range turns {
			if c := checks[turn.ID]; c != nil && len(c.pieces) > 0 {
				out = append(out, EventPieces{TurnID: turn.ID, Index: turn.TurnIndex, Pieces: int64(len(c.pieces)), Bytes: c.bytes, Differs: c.differs(stored, inputs)})
			}
		}
		return nil
	})
	return out, err
}

// turnCheck collects what the events of a turn added to its blocks, in their order.
type turnCheck struct {
	turn   protocol.TurnRecord
	texts  map[string]*strings.Builder // texts and thoughts
	inputs map[string]*strings.Builder // inputs of tools
	kinds  map[string]protocol.BlockKind
	grown  map[string]bool // blocks that pieces were added to
	pieces []int64         // their seqs
	bytes  int64
}

func newTurnCheck(turn protocol.TurnRecord) *turnCheck {
	return &turnCheck{turn: turn, texts: map[string]*strings.Builder{}, inputs: map[string]*strings.Builder{}, kinds: map[string]protocol.BlockKind{}, grown: map[string]bool{}}
}

func endedBefore(turn protocol.TurnRecord, before time.Time) bool {
	ended, err := time.Parse(time.RFC3339Nano, turn.CompletedAt)
	return err == nil && ended.Before(before) && turn.Status != protocol.TurnStatusRunning && turn.Status != protocol.TurnStatusQueued
}

func (c *turnCheck) add(ev protocol.StreamEvent, bare bool, seq, size int64) {
	into, kind, text := c.texts, protocol.BlockKindText, ev.Delta
	switch ev.Type {
	case "text_delta":
	case "thinking_delta":
		kind = protocol.BlockKindThinking
	case "tool_call_delta":
		into, kind, text = c.inputs, protocol.BlockKindToolCall, ev.InputDelta
	default:
		return
	}
	if text == "" {
		return
	}
	if into[ev.BlockID] == nil {
		into[ev.BlockID] = &strings.Builder{}
	}
	into[ev.BlockID].WriteString(text)
	c.kinds[ev.BlockID] = kind
	if bare {
		c.pieces, c.bytes, c.grown[ev.BlockID] = append(c.pieces, seq), c.bytes+size, true
	}
}

// readTurnEvents reads the thread's log from one seq to another once, however many turns it has. An event is a piece when it has nothing but the text
// it adds; anything more, such as a title or what a tool printed, keeps it in the log.
func readTurnEvents(ctx context.Context, q rowQuerier, threadID string, from, to int64, checks map[string]*turnCheck) error {
	rows, err := q.Query(ctx, `
		SELECT seq, turn_id, event_type, created_at, payload, pg_column_size(e.*),
			payload - ARRAY['type', 'turnId', 'blockId', 'callId', CASE event_type WHEN 'tool_call_delta' THEN 'inputDelta' ELSE 'delta' END] = '{}'
		FROM thread_events e
		WHERE thread_id = $1 AND seq BETWEEN $2 AND $3 AND turn_id IS NOT NULL AND event_type IN ('text_delta', 'thinking_delta', 'tool_call_delta')
		ORDER BY seq`, threadID, from, to)
	if err != nil {
		return fmt.Errorf("read the event log: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var seq, size int64
		var turnID, eventType string
		var createdAt time.Time
		var payload []byte
		var bare bool
		if err := rows.Scan(&seq, &turnID, &eventType, &createdAt, &payload, &size, &bare); err != nil {
			return fmt.Errorf("read the event log: %w", err)
		}
		if c := checks[turnID]; c != nil {
			c.add(decodeThreadEvent(seq, threadID, turnID, eventType, createdAt, payload).Event, bare, seq, size)
		}
	}
	return rows.Err()
}

// differs says what the turn's blocks lack of its pieces.
func (c *turnCheck) differs(stored map[string]protocol.ChatBlock, inputs map[string]json.RawMessage) string {
	if through := c.turn.BlocksThroughSeq; cutShort(c.turn) || through != nil && *through != blocksComplete {
		return "its blocks were never completed" // A read still rebuilds them from the pieces.
	}
	for _, id := range slices.Sorted(maps.Keys(c.grown)) { // in one order, so that every report gives the same reason
		row, ok := stored[id]
		switch {
		case !ok || row.TurnID != c.turn.ID:
			return "a block is missing"
		case row.Kind != c.kinds[id]:
			return "a block is of another kind"
		case c.texts[id] != nil && row.Content != c.texts[id].String():
			return "a text is different"
		case c.inputs[id] != nil && !piecesSurvive(c.inputs[id].String(), inputs[id]):
			return "the input of a tool is different"
		}
	}
	return ""
}

// piecesSurvive reports whether a stored input holds all that the streamed pieces of it said: the same text, or every field of
// it with the same value. Anything else counts as lost, also when it only looks different.
func piecesSurvive(pieces string, stored json.RawMessage) bool {
	kept, err := decodeExactly(stored)
	row, ok := kept.(map[string]any)
	if err != nil || !ok {
		return false
	}
	if row["_partialInput"] == pieces {
		return true
	}
	streamed, err := decodeExactly([]byte(pieces))
	said, ok := streamed.(map[string]any)
	if err != nil || !ok {
		return false
	}
	for k, v := range said {
		if kept, ok := row[k]; !ok || !sameJSON(v, kept) {
			return false
		}
	}
	return true
}

// decodeExactly decodes one JSON value and fails where decoding would lose something: a name that an object has twice, where
// only the last value would be left, or a character that can't be read. Numbers stay as they are written, because float64
// makes neighbours of large ones equal.
func decodeExactly(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := decodeValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if depth > 500 {
		return nil, errors.New("too deep to look into")
	}
	switch tok := tok.(type) {
	case string:
		if strings.ContainsRune(tok, utf8.RuneError) {
			return nil, errors.New("a character that can't be read")
		}
	case json.Delim:
		if tok == '[' {
			list := []any{}
			for dec.More() {
				v, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
		object := map[string]any{}
		for dec.More() {
			name, err := decodeValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			key, ok := name.(string)
			if _, twice := object[key]; !ok || twice {
				return nil, errors.New("a name twice")
			}
			if object[key], err = decodeValue(dec, depth+1); err != nil {
				return nil, err
			}
		}
		_, err := dec.Token()
		return object, err
	}
	return tok, nil
}

func sameJSON(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || !sameJSON(v, w) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, sameJSON)
	case json.Number:
		b, ok := b.(json.Number)
		return ok && sameNumber(a.String(), b.String())
	}
	return a == b // text, true, false or null
}

// sameNumber knows that 5.0 is 5. Numbers with an exponent have to be written the same.
func sameNumber(a, b string) bool {
	if a == b {
		return true
	}
	if len(a)+len(b) > 200 || strings.ContainsAny(a+b, "eE") {
		return false
	}
	x, okX := new(big.Rat).SetString(a)
	y, okY := new(big.Rat).SetString(b)
	return okX && okY && x.Cmp(y) == 0
}

// storedInputs are the inputs of tool calls by block, as they are stored: of one turn, or of the whole thread ("").
func storedInputs(ctx context.Context, q rowQuerier, threadID, turnID string) (map[string]json.RawMessage, error) {
	rows, err := q.Query(ctx, `SELECT id, COALESCE(payload->'input', 'null') FROM thread_blocks WHERE thread_id = $1 AND kind = 'tool_call' AND ($2 = '' OR turn_id = $2)`, threadID, turnID)
	if err != nil {
		return nil, fmt.Errorf("read the inputs of tools: %w", err)
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var id string
		var input []byte
		if err := rows.Scan(&id, &input); err != nil {
			return nil, fmt.Errorf("read the inputs of tools: %w", err)
		}
		out[id] = input
	}
	return out, rows.Err()
}
