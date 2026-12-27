package db

import (
	"context"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// addOpenBlocks adds what a window of the last turns leaves out: the questions, approvals and plans of older turns that
// still wait for an answer, their tasks that still run, and how many blocks and tasks the thread has.
func addOpenBlocks(ctx context.Context, q rowQuerier, out *protocol.ThreadDetail) error {
	if err := q.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE kind = 'task') FROM thread_blocks WHERE thread_id = $1`, out.Thread.ID).
		Scan(&out.TotalBlocks, &out.TotalTasks); err != nil {
		return fmt.Errorf("count thread blocks: %w", err)
	}
	rows, err := q.Query(ctx, `
		SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
		FROM thread_blocks
		WHERE thread_id = $1 AND NOT COALESCE(turn_id, '') = ANY($2) AND CASE kind
			WHEN 'question' THEN payload->>'status' = 'pending'
			WHEN 'approval' THEN payload->>'status' = 'pending'
			WHEN 'plan' THEN payload->>'status' = 'proposed'
			WHEN 'task' THEN COALESCE(payload->'task'->>'status', payload->>'status') IN ('running', 'waiting')
			ELSE FALSE END
		ORDER BY seq, created_at
	`, out.Thread.ID, append(turnIDsFromRecords(out.Turns), ""))
	if err != nil {
		return fmt.Errorf("list open blocks: %w", err)
	}
	if out.OpenBlocks, err = scanBlocks(rows); err != nil {
		return fmt.Errorf("list open blocks: %w", err)
	}
	return nil
}
