package db

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A thread whose turn a server restart cuts goes on by itself (TON-374). What is left to do is a
// stored wake-up: it survives another restart, and Stop, the access checks and the hold of new turns
// apply to it. Its id names the cut turn, so there is never a second one for the same cut.
const continuePrefix = "restart-"

// ContinueWithin is how long after its last activity a cut thread still goes on by itself.
const ContinueWithin = 3 * time.Hour

// maxContinuesInARow ends a loop: a thread that is cut again and again waits for a person then.
const maxContinuesInARow = 3

// CutTurnID is the turn a wake-up with source restart continues.
func CutTurnID(wakeupID string) string { return strings.TrimPrefix(wakeupID, continuePrefix) }

// PlanContinues stores the wake-ups for turns a restart cuts: the threads people work in first, then
// crew threads and captains. It leaves out archived threads, cut turns that are not their thread's
// last, and agents the server can't be sure to have stopped (cloud, SSH, Docker).
func (d *DB) PlanContinues(ctx context.Context, turnIDs []string, message string, now time.Time) (int64, error) {
	if len(turnIDs) == 0 {
		return 0, nil
	}
	tag, err := d.pool.Exec(ctx, `
		INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at, message, source, created_by_user_id, status)
		SELECT $4 || u.id, t.workspace_id, t.id,
			$2::timestamptz + INTERVAL '10 milliseconds' * ROW_NUMBER() OVER (
				ORDER BY (t.is_captain OR COALESCE(t.captain_id, '') <> ''), t.last_activity_at DESC),
			$3, 'restart', u.user_id, 'pending'
		FROM turns u
		JOIN threads t ON t.id = u.thread_id AND t.last_turn_id = u.id
		JOIN execution_targets g ON g.id = t.target_id AND g.kind = 'local'
		WHERE u.id = ANY($1) AND NOT t.archived AND t.last_activity_at > $2::timestamptz - $5::interval
			AND NOT EXISTS (SELECT 1 FROM machines m WHERE m.target_id = g.id AND m.deleted_at IS NULL)
			AND $6 > (SELECT COUNT(*) FROM (
				SELECT source->>'kind' AS kind FROM turns WHERE thread_id = t.id ORDER BY turn_index DESC LIMIT $6
			) latest WHERE kind = 'restart')
		ON CONFLICT (id) DO NOTHING
	`, turnIDs, now.UTC(), message, continuePrefix, ContinueWithin, maxContinuesInARow)
	if err != nil {
		return 0, fmt.Errorf("plan continues: %w", err)
	}
	return tag.RowsAffected(), nil
}

// PendingContinues returns the wake-ups of cut turns that wait to be delivered.
func (d *DB) PendingContinues(ctx context.Context) ([]WakeupRow, error) {
	rows, err := d.pool.Query(ctx, wakeupSelect+` WHERE w.source = 'restart' AND w.status = 'pending' ORDER BY w.fire_at`)
	if err != nil {
		return nil, fmt.Errorf("list continues: %w", err)
	}
	defer rows.Close()
	var out []WakeupRow
	for rows.Next() {
		w, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// PostponeWakeup puts a claimed wake-up back until at.
func (d *DB) PostponeWakeup(ctx context.Context, id string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `
		UPDATE thread_wakeups SET status = 'pending', claimed_at = NULL, fire_at = $2 WHERE id = $1 AND status = 'delivering'
	`, id, at.UTC())
	return err
}

// StopContinue is part of Stop: the thread does not go on by itself with what waits, nor with the turn
// that runs now ("" for none), should a restart cut that one before its end is stored. It reports
// whether something waited.
func (d *DB) StopContinue(ctx context.Context, threadID, turnID string) (bool, error) {
	if turnID != "" {
		if _, err := d.pool.Exec(ctx, `
			INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at, source, status, cancelled_at)
			SELECT $3 || $2, workspace_id, id, NOW(), 'restart', 'cancelled', NOW() FROM threads WHERE id = $1
			ON CONFLICT (id) DO NOTHING
		`, threadID, turnID, continuePrefix); err != nil {
			return false, fmt.Errorf("stop continue: %w", err)
		}
	}
	tag, err := d.pool.Exec(ctx, `
		UPDATE thread_wakeups SET status = 'cancelled', cancelled_at = NOW()
		WHERE thread_id = $1 AND source = 'restart' AND status = 'pending'
	`, threadID)
	if err != nil {
		return false, fmt.Errorf("stop continue: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// TurnGotGoing reports whether the agent did anything in a turn. If not, it may never have seen the
// message the turn began with.
func (d *DB) TurnGotGoing(ctx context.Context, threadID, turnID string) (bool, error) {
	var going bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM thread_blocks WHERE turn_id = $2 AND kind IN ('text', 'thinking', 'tool_call', 'task', 'plan'))
			OR EXISTS (SELECT 1 FROM thread_events WHERE thread_id = $1 AND turn_id = $2
				AND event_type IN ('text_delta', 'thinking_delta', 'tool_call_started', 'task_started', 'plan_proposed'))
	`, threadID, turnID).Scan(&going)
	return going, err
}

// inFiringOrder sorts claimed wake-ups: an UPDATE returns its rows in no particular order.
func inFiringOrder(rows []WakeupRow) []WakeupRow {
	at := func(w WakeupRow) time.Time {
		t, _ := time.Parse(time.RFC3339Nano, w.FireAt)
		return t
	}
	slices.SortStableFunc(rows, func(a, b WakeupRow) int { return at(a).Compare(at(b)) })
	return rows
}
