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

// idleThread says of a thread t that a person started it, that it is no side thread, and that it is quiet. An archived one goes
// like any other: only a pin keeps a thread. Captains, their crew and threads of chat connections belong to a captain and stay
// with it, also when they are archived.
const idleThread = `NOT t.is_captain AND COALESCE(t.captain_id, '') = '' AND t.integration_bot_id IS NULL AND t.parent_thread_id IS NULL
	AND ` + quietThread

// quietThread is the part that has to hold for the side threads too: nobody pinned it, nothing happened in it since $1, nothing
// waits in it or leads to it, and nothing is only here: no turn, message, unread note, wake-up, automation, chat, published page,
// cloud sandbox, copy of a sandbox's files, or changes that never went back to the person's computer. Nobody marked it unread to
// come back to it, and it is on no step of a flow and has no open issue. A private thread takes its closed issues along too, so it
// stays with any.
// One that was a captain before keeps what it had as one, and gets it back when it is made a captain again: files, memory, plans,
// goals, automations, issues, chats and its home. With any of that it stays. TestWhatADeletedThreadTakesAlong lists every table
// that points to a thread, and fails for a new one until somebody has decided about it.
// updated_at counts too: to archive a thread, or to take it out of the archive, is no activity in it, but somebody has just
// decided about it.
const quietThread = `GREATEST(t.last_activity_at, t.updated_at) < $1 AND NOT t.pinned AND t.status IN ('idle', 'error', 'archived')
	AND NOT EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = t.id OR c.integration_bot_id = t.id)
	AND t.bot_home = '' AND t.bot_home_snapshot IS NULL
	AND NOT EXISTS (SELECT 1 FROM drive_entries x WHERE x.captain_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM captain_memories x WHERE x.captain_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM flows x WHERE x.captain_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM outcomes x WHERE x.captain_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM automations x WHERE x.captain_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM issues x WHERE x.captain_id = t.id OR x.workstream_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM connectors x WHERE x.bot_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM external_conversations x WHERE x.archived_bot_id = t.id OR x.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM cloud_place_queue l WHERE l.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM thread_notes n WHERE n.thread_id = t.id AND n.read_at IS NULL)
	AND NOT EXISTS (SELECT 1 FROM thread_reads r WHERE r.thread_id = t.id AND r.marked_unread)
	AND NOT EXISTS (SELECT 1 FROM issues i WHERE i.assigned_thread_id = t.id AND (t.visibility = 'private' OR i.status NOT IN ('done', 'cancelled')))
	AND NOT EXISTS (SELECT 1 FROM flow_steps s WHERE s.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM sandbox_previews p WHERE p.thread_id = t.id AND p.kind = 'html' AND p.revoked_at IS NULL)
	AND NOT EXISTS (SELECT 1 FROM turns_to_continue c WHERE c.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM thread_wakeups w WHERE w.thread_id = t.id AND w.status IN ('pending', 'delivering'))
	AND NOT EXISTS (SELECT 1 FROM automations a WHERE a.standing_thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM chat_bindings b WHERE b.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM cloud_save_threads c WHERE c.thread_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM cloud_thread_sync y WHERE y.thread_id = t.id AND y.changeset_blob_key <> '' AND y.changeset_applied_at IS NULL)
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
// threads are locked, so one that somebody has just used or changed stays: ErrThreadInUse.
func (d *DB) DeleteIdleThread(ctx context.Context, id string, before time.Time) (ThreadDeletion, error) {
	return d.deleteThreadTree(ctx, id, &treeGuard{locked: func(tx pgx.Tx, tree []string) error {
		var idle bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM threads t WHERE t.id = $2 AND `+idleThread+`)
			AND NOT EXISTS (SELECT 1 FROM threads t WHERE t.id = ANY($3) AND NOT (`+quietThread+`))`,
			before, id, tree).Scan(&idle); err != nil {
			return fmt.Errorf("look at an idle thread again: %w", err)
		}
		if !idle {
			return ErrThreadInUse
		}
		return nil
	}}, nil)
}
