package db

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// shortenOutputOver is the size from which the output of a finished command is shortened, to about shortOutputBytes.
	shortenOutputOver = 4096
	shortOutputBytes  = 2048
)

// ShortenToolCalls keeps only the beginning of what finished commands printed; OutputBytes then says how much it was, and
// ToolOutput has all of it. It also drops the streamed pieces of an input that is there as a whole. A page finds a
// thread's pull requests in what its commands printed, so an output with such a link stays whole.
func ShortenToolCalls(blocks []protocol.ChatBlock) {
	for i := range blocks {
		b := &blocks[i]
		if b.Kind != protocol.BlockKindToolCall || b.Status == "" || b.Status == "running" {
			continue
		}
		if _, pieces := b.Input["_partialInput"]; pieces && len(b.Input) > 1 {
			whole := make(map[string]any, len(b.Input))
			for k, v := range b.Input {
				if k != "_partialInput" {
					whole[k] = v
				}
			}
			b.Input = whole
		}
		out, ok := b.Output.(string)
		if !ok || b.Category != protocol.ToolCategoryShell || len(out) <= shortenOutputOver ||
			strings.Contains(out, "/pull/") || strings.Contains(out, "/merge_requests/") {
			continue
		}
		b.Output, b.OutputBytes = beginning(out, shortOutputBytes), len(out)
	}
}

// beginning is at most size bytes from the start of s: whole lines when that keeps at least half of them, else whole characters.
func beginning(s string, size int) string {
	if end := strings.LastIndexByte(s[:size], '\n'); end >= size/2 {
		return s[:end+1]
	}
	for size > 0 && !utf8.RuneStart(s[size]) {
		size--
	}
	return s[:size]
}

// ToolOutput is everything a tool call of a turn printed, also when its row isn't complete yet.
func (d *DB) ToolOutput(ctx context.Context, threadID, turnID, blockID string) (any, error) {
	turn := protocol.TurnRecord{ID: turnID, ThreadID: threadID}
	var completedAt *time.Time
	var blocks []protocol.ChatBlock
	err := d.readAtOneMoment(ctx, func(tx pgx.Tx) (err error) {
		if err := tx.QueryRow(ctx, `SELECT status, error_code, completed_at, blocks_through_seq FROM turns WHERE id = $1 AND thread_id = $2`, turnID, threadID).
			Scan(&turn.Status, &turn.ErrorCode, &completedAt, &turn.BlocksThroughSeq); err != nil {
			return mapNotFound(err)
		}
		turn.CompletedAt = formatOptionalTS(completedAt)
		if blocks, err = listBlocksForTurns(ctx, tx, threadID, []string{turnID}, false); err != nil {
			return err
		}
		blocks, err = withUnstoredEvents(ctx, tx, []protocol.TurnRecord{turn}, blocks)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, b := range blocks {
		if b.ID == blockID && b.Kind == protocol.BlockKindToolCall {
			return b.Output, nil
		}
	}
	return nil, ErrNotFound
}
