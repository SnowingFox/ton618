package db

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ReconcileStats reports counts of stale active rows cleaned up on server startup.
type ReconcileStats struct {
	TurnsCancelled   int64
	ThreadsReset     int64
	TasksStopped     int64
	ToolCallsStopped int64
}

type reconcileScope int

const (
	reconcileScopeAll reconcileScope = iota
	reconcileScopeTurns
	reconcileScopeExclude
)

// ReconcileOrphanedActiveState cleans up turns, threads, and blocks left in active states
// after an unclean server shutdown/restart when no live harness processes exist in memory.
func (d *DB) ReconcileOrphanedActiveState(ctx context.Context) (ReconcileStats, error) {
	return d.reconcileOrphanedActiveState(ctx, reconcileScopeAll, nil, nil, nil)
}

// ReconcileOrphanedTurns ends turns whose server is gone: exactly these (thread id -> turn id, "" for the
// thread's last one). A newer turn in such a thread, and the thread's state with it, is left alone.
func (d *DB) ReconcileOrphanedTurns(ctx context.Context, turns map[string]string) (ReconcileStats, error) {
	if len(turns) == 0 {
		return ReconcileStats{}, nil
	}
	return d.reconcileOrphanedActiveState(ctx, reconcileScopeTurns, nil, turns, nil)
}

// ReconcileOrphanedActiveStateExcluding reconciles orphaned active state for all threads
// EXCEPT those in excludeThreadIDs (used at boot during hot reload so turns still draining
// in sibling server processes remain active untouched).
func (d *DB) ReconcileOrphanedActiveStateExcluding(ctx context.Context, excludeThreadIDs []string) (ReconcileStats, error) {
	if len(excludeThreadIDs) == 0 {
		return d.reconcileOrphanedActiveState(ctx, reconcileScopeAll, nil, nil, nil)
	}
	return d.reconcileOrphanedActiveState(ctx, reconcileScopeExclude, excludeThreadIDs, nil, nil)
}

func (d *DB) reconcileOrphanedActiveState(ctx context.Context, scope reconcileScope, ids []string, owned map[string]string, start *ServerStart) (ReconcileStats, error) {
	var stats ReconcileStats
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	scoped := scope != reconcileScopeAll
	filterClause := func(col, turnCol string, paramIndex int) string {
		if !scoped {
			return ""
		}
		if scope == reconcileScopeExclude {
			return fmt.Sprintf(" AND NOT (%s = ANY($%d))", col, paramIndex)
		}
		return fmt.Sprintf(" AND %s = ANY($%d)", turnCol, paramIndex)
	}

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return stats, fmt.Errorf("begin reconcile tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Threads before turns, the order in which a new turn and a planned stop lock them.
	if scope == reconcileScopeTurns {
		var threads, turns []string
		for thread, turn := range owned {
			threads, turns = append(threads, thread), append(turns, turn)
		}
		rows, err := tx.Query(ctx, `
			SELECT COALESCE(NULLIF(o.turn_id, ''), t.last_turn_id) FROM threads t
			JOIN unnest($1::text[], $2::text[]) AS o(thread_id, turn_id) ON o.thread_id = t.id
			WHERE o.turn_id <> '' OR t.last_turn_id <> ''
			ORDER BY t.id FOR NO KEY UPDATE OF t`, threads, turns)
		if err == nil {
			ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		if err != nil {
			return stats, fmt.Errorf("lock the threads of orphaned turns: %w", err)
		}
	}

	// Identify threads blocked on pending approvals/questions before resetting them so we can record an error note.
	type awaitingThread struct {
		id         string
		status     string
		lastTurnID string
		lastSeq    int64
	}
	var awaiting []awaitingThread
	var rows pgx.Rows
	var qErr error
	awaitSQL := `
		SELECT id, status, last_turn_id, last_seq
		FROM threads
		WHERE status IN ('awaiting_approval', 'awaiting_question')` + filterClause("id", "last_turn_id", 1)
	if scoped {
		rows, qErr = tx.Query(ctx, awaitSQL, ids)
	} else {
		rows, qErr = tx.Query(ctx, awaitSQL)
	}
	if qErr == nil {
		for rows.Next() {
			var aw awaitingThread
			if rows.Scan(&aw.id, &aw.status, &aw.lastTurnID, &aw.lastSeq) == nil {
				awaiting = append(awaiting, aw)
			}
		}
		rows.Close()
	}

	var ended []string // their agents are gone too
	if start != nil {
		if ended, err = endedByReboot(ctx, tx, ids, *start); err != nil {
			return stats, err
		}
	}

	// The text those turns had not stored yet is still in their events: 0 marks a turn of an older
	// server, whose rows say nothing about what they contain.
	var ct pgconn.CommandTag
	turnsSQL := `
		UPDATE turns
		SET status = 'cancelled',
			error_code = COALESCE(NULLIF(error_code, ''), 'server_restarted'),
			error_message = COALESCE(NULLIF(error_message, ''), 'Interrupted by a server update. Send a message or Retry to continue.'),
			completed_at = COALESCE(completed_at, $1),
			blocks_through_seq = COALESCE(blocks_through_seq, 0)
		WHERE status IN ('running', 'queued')` + filterClause("thread_id", "id", 2) + ` RETURNING id`
	turnArgs := []any{now}
	if scoped {
		turnArgs = append(turnArgs, ids)
	}
	rows, err = tx.Query(ctx, turnsSQL, turnArgs...)
	if err != nil {
		return stats, fmt.Errorf("reconcile running turns: %w", err)
	}
	cancelledTurns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return stats, fmt.Errorf("reconcile running turns: %w", err)
	}
	stats.TurnsCancelled = int64(len(cancelledTurns))
	if err := markOrphaned(ctx, tx, cancelledTurns, ended); err != nil {
		return stats, err
	}

	threadsSQL := `
		UPDATE threads
		SET status = 'idle',
			updated_at = $1
		WHERE status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')` + filterClause("id", "last_turn_id", 2)
	if scoped {
		ct, err = tx.Exec(ctx, threadsSQL, now, ids)
	} else {
		ct, err = tx.Exec(ctx, threadsSQL, now)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile active threads: %w", err)
	}
	stats.ThreadsReset = ct.RowsAffected()

	// Append an error note block for threads whose pending approval/question cannot survive a server restart.
	for _, aw := range awaiting {
		noteMsg := "Pending approval was cancelled because the server restarted."
		if aw.status == string(protocol.ThreadStatusAwaitingQuestion) {
			noteMsg = "Pending question was cancelled because the server restarted."
		}
		nextSeq := aw.lastSeq + 1
		_, _ = tx.Exec(ctx, `UPDATE threads SET last_seq = $2, updated_at = $3 WHERE id = $1`, aw.id, nextSeq, now)
		errBlk := protocol.ChatBlock{
			ID:        "error-restart-" + uuid.NewString(),
			ThreadID:  aw.id,
			TurnID:    aw.lastTurnID,
			Kind:      protocol.BlockKindError,
			Seq:       nextSeq,
			Code:      "server_restarted",
			Message:   noteMsg,
			CreatedAt: nowStr,
			UpdatedAt: nowStr,
		}
		if payload, mErr := json.Marshal(errBlk); mErr == nil {
			_, _ = tx.Exec(ctx, `
				INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
				VALUES ($1, $2, $3, 'error', $4, $5, $6, $6)
			`, errBlk.ID, aw.id, nullableString(aw.lastTurnID), nextSeq, payload, now)
		}
	}

	taskSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(
				jsonb_set(
					jsonb_set(
						jsonb_set(
							CASE
								WHEN payload ? 'task' THEN
									jsonb_set(
										jsonb_set(
											jsonb_set(payload, '{task,status}', '"stopped"'::jsonb, true),
											'{task,completedAt}', to_jsonb($2::text), true
										),
										'{task,liveActivity}', '""'::jsonb, true
									)
								ELSE payload
							END,
							'{status}', '"stopped"'::jsonb, true
						),
						'{completedAt}', to_jsonb($2::text), true
					),
					'{updatedAt}', to_jsonb($2::text), true
				),
				'{liveActivity}', '""'::jsonb, true
			),
			updated_at = $1
		WHERE kind = 'task'
			AND COALESCE(payload->'task'->>'status', payload->>'status', '') IN ('running', 'waiting')` + filterClause("thread_id", "turn_id", 3)
	if scoped {
		ct, err = tx.Exec(ctx, taskSQL, now, nowStr, ids)
	} else {
		ct, err = tx.Exec(ctx, taskSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile running tasks: %w", err)
	}
	stats.TasksStopped = ct.RowsAffected()

	toolSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(
				jsonb_set(
					jsonb_set(payload, '{status}', '"cancelled"'::jsonb, true),
					'{completedAt}', to_jsonb($2::text), true
				),
				'{updatedAt}', to_jsonb($2::text), true
			),
			updated_at = $1
		WHERE kind = 'tool_call'
			AND payload->>'status' = 'running'` + filterClause("thread_id", "turn_id", 3)
	if scoped {
		ct, err = tx.Exec(ctx, toolSQL, now, nowStr, ids)
	} else {
		ct, err = tx.Exec(ctx, toolSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile running tool calls: %w", err)
	}
	stats.ToolCallsStopped = ct.RowsAffected()

	approvalSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(jsonb_set(payload, '{status}', '"expired"'::jsonb, true), '{updatedAt}', to_jsonb($2::text), true),
			updated_at = $1
		WHERE kind = 'approval' AND payload->>'status' = 'pending'` + filterClause("thread_id", "turn_id", 3)
	if scoped {
		_, err = tx.Exec(ctx, approvalSQL, now, nowStr, ids)
	} else {
		_, err = tx.Exec(ctx, approvalSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile pending approvals: %w", err)
	}

	questionSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(jsonb_set(payload, '{status}', '"skipped"'::jsonb, true), '{updatedAt}', to_jsonb($2::text), true),
			updated_at = $1
		WHERE kind = 'question' AND payload->>'status' = 'pending'` + filterClause("thread_id", "turn_id", 3)
	if scoped {
		_, err = tx.Exec(ctx, questionSQL, now, nowStr, ids)
	} else {
		_, err = tx.Exec(ctx, questionSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile pending questions: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return stats, fmt.Errorf("commit reconcile tx: %w", err)
	}
	// One transaction each, after the statuses are safe: until a turn's blocks are completed here,
	// thread reads complete them on the fly.
	for _, id := range cancelledTurns {
		if err := d.StoreUnstoredEvents(ctx, id); err != nil {
			log.Printf("complete the blocks of interrupted turn %s: %s", id, errkind.Of(err))
		}
	}
	return stats, nil
}
