package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const idleThreadsLockID int64 = 618000610

// AsOnlyIdleSweep runs fn while no other server deletes idle threads.
func (d *DB) AsOnlyIdleSweep(ctx context.Context, fn func(context.Context)) (ran bool, err error) {
	return d.asOnlyServer(ctx, idleThreadsLockID, fn)
}

// idleThread says of a thread t that a person started it, that nobody pinned or archived it, that nothing happened in it
// since $1, and that nothing waits in it or leads to it: no turn, message, wake-up, automation or chat. Captains, their crew
// and threads of chat connections belong to a captain and stay with it. A cloud sandbox that is still there keeps its thread.
const idleThread = `t.last_activity_at < $1 AND NOT t.pinned AND NOT t.archived AND NOT t.is_captain
	AND COALESCE(t.captain_id, '') = '' AND t.integration_bot_id IS NULL AND t.parent_thread_id IS NULL AND ` + quietThread

// quietThread is the part that has to hold for the side threads too.
const quietThread = `t.status IN ('idle', 'error')
	AND NOT EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM turns_to_continue c WHERE c.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM thread_wakeups w WHERE w.thread_id = t.id AND w.status IN ('pending', 'delivering'))
	AND NOT EXISTS (SELECT 1 FROM automations a WHERE a.standing_thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM chat_bindings b WHERE b.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM cloud_sandboxes s WHERE s.state NOT IN ('killed', 'failed') AND (s.thread_id = t.id
		OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = t.id)))`

// ListIdleThreads returns threads without activity since before, the longest idle first.
func (d *DB) ListIdleThreads(ctx context.Context, before time.Time, limit int) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT t.id FROM threads t WHERE `+idleThread+` ORDER BY t.last_activity_at, t.id LIMIT $2`, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list idle threads: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list idle threads: %w", err)
	}
	return ids, nil
}

// DeleteIdleThread deletes a thread with its side threads if it is still idle. What ListIdleThreads saw is asked again once the
// threads are locked, so one that somebody has just used, pinned or archived stays: ErrThreadInUse.
func (d *DB) DeleteIdleThread(ctx context.Context, id string, before time.Time) (ThreadDeletion, error) {
	return d.deleteThreadTree(ctx, id, &treeGuard{locked: func(tx pgx.Tx, tree []string) error {
		var idle bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM threads t WHERE t.id = $2 AND `+idleThread+`)
			AND NOT EXISTS (SELECT 1 FROM threads t WHERE t.id = ANY($3) AND NOT (t.last_activity_at < $1 AND NOT t.pinned AND `+quietThread+`))`,
			before, id, tree).Scan(&idle); err != nil {
			return fmt.Errorf("look at an idle thread again: %w", err)
		}
		if !idle {
			return ErrThreadInUse
		}
		return nil
	}}, nil)
}
