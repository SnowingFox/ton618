package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// seqCoveredByBlocks is the last event sequence a running turn's stored blocks really hold.
//
// Every event is stored at once, but streaming text and thinking are written to thread_blocks only
// when their block ends. A detail read in between lacks that text, so claiming the newest sequence
// makes a page treat the text as seen: it drops the reply it was showing and never asks for it again
// (TON-357). The event log alone decides, so the answer is the same when a draining older process
// runs the turn during a hot reload.
//
// blocks are the stored rows of the turn, read before latest. Deltas without a block id can't be
// matched to a row and never hold the sequence back; the server gives every delta one.
func (d *DB) seqCoveredByBlocks(ctx context.Context, threadID, turnID string, blocks []protocol.ChatBlock, latest int64) (int64, error) {
	// A block that starts at a later event was stored after the text before it, so only deltas from
	// the newest stored block on can be missing.
	var newest int64
	stored := map[string]protocol.ChatBlock{}
	for _, b := range blocks {
		if b.TurnID != turnID {
			continue
		}
		newest = max(newest, b.Seq)
		if b.Kind == protocol.BlockKindText || b.Kind == protocol.BlockKindThinking {
			stored[b.ID] = b
		}
	}
	rows, err := d.pool.Query(ctx, `
		SELECT seq, payload->>'blockId', COALESCE(payload->>'delta', '')
		FROM thread_events
		WHERE thread_id = $1 AND turn_id = $2 AND seq >= $3 AND event_type IN ('text_delta', 'thinking_delta')
			AND COALESCE(payload->>'blockId', '') <> ''
		ORDER BY seq
	`, threadID, turnID, newest)
	if err != nil {
		return 0, fmt.Errorf("read streamed text: %w", err)
	}
	type delta struct {
		seq   int64
		block string
		text  string
	}
	var deltas []delta
	for rows.Next() {
		var ev delta
		if err := rows.Scan(&ev.seq, &ev.block, &ev.text); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan streamed text: %w", err)
		}
		deltas = append(deltas, ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("read streamed text: %w", err)
	}

	streamed := map[string]string{}
	for _, ev := range deltas {
		blk, ok := stored[ev.block]
		if !ok {
			return min(latest, ev.seq-1), nil
		}
		before, seen := streamed[ev.block]
		if !seen && blk.Seq < newest {
			// Text a task or another block interrupted: its row holds what came before that.
			if before, err = d.streamedText(ctx, threadID, turnID, ev.block, blk.Seq, newest); err != nil {
				return 0, err
			}
		}
		streamed[ev.block] = before + ev.text
		if !strings.HasPrefix(blk.Content, streamed[ev.block]) {
			return min(latest, ev.seq-1), nil
		}
	}
	return latest, nil
}

// streamedText joins one block's deltas with from <= seq < to.
func (d *DB) streamedText(ctx context.Context, threadID, turnID, blockID string, from, to int64) (string, error) {
	var text string
	err := d.pool.QueryRow(ctx, `
		SELECT COALESCE(string_agg(payload->>'delta', '' ORDER BY seq), '')
		FROM thread_events
		WHERE thread_id = $1 AND turn_id = $2 AND seq >= $3 AND seq < $4
			AND event_type IN ('text_delta', 'thinking_delta') AND payload->>'blockId' = $5
	`, threadID, turnID, from, to, blockID).Scan(&text)
	if err != nil {
		return "", fmt.Errorf("read streamed text of a block: %w", err)
	}
	return text, nil
}
