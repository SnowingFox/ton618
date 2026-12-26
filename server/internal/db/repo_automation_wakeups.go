package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrTooManyPendingWakeups is returned by CreateWakeupCapped when a thread already has reached
// its per-thread cap of pending wake-ups.
var ErrTooManyPendingWakeups = errors.New("too many pending wake-ups")

type wakeupCapError struct{ count int }

func (e wakeupCapError) Error() string {
	return fmt.Sprintf("this thread already has %d wake-ups waiting; cancel one first", e.count)
}

func (e wakeupCapError) Unwrap() error { return ErrTooManyPendingWakeups }

/* -------------------------------------------------------------------------- */
/* Wake-ups                                                                   */
/* -------------------------------------------------------------------------- */

const wakeupSelect = `SELECT w.id, w.workspace_id, w.thread_id, w.fire_at, w.message, w.source,
	COALESCE(w.automation_id, ''), COALESCE(w.outcome_id, ''), w.metric,
	COALESCE(w.created_by_user_id, ''), COALESCE(w.created_by_thread_id, ''), w.status, w.error,
	COALESCE(w.turn_id, ''), w.created_at, w.fired_at, COALESCE(t.code, ''), COALESCE(t.title, ''), w.caused_by, w.caused_via
	FROM thread_wakeups w LEFT JOIN threads t ON t.id = w.thread_id`

// WakeupRow is a stored wake-up with its workspace.
type WakeupRow struct {
	protocol.ThreadWakeup
	WorkspaceID string
	CausedBy    string // TurnRecord.CausedBy of the turn that set it, and of the one it starts
	CausedVia   protocol.SignIn
}

func scanWakeup(row pgx.Row) (WakeupRow, error) {
	var w WakeupRow
	var fireAt, createdAt time.Time
	var firedAt *time.Time
	var source, status string
	err := row.Scan(&w.ID, &w.WorkspaceID, &w.ThreadID, &fireAt, &w.Message, &source,
		&w.AutomationID, &w.OutcomeID, &w.Metric, &w.CreatedByUserID, &w.CreatedByThreadID, &status, &w.Error,
		&w.TurnID, &createdAt, &firedAt, &w.ThreadCode, &w.ThreadTitle, &w.CausedBy, &w.CausedVia)
	if err != nil {
		return WakeupRow{}, err
	}
	w.Source = protocol.ThreadWakeupSource(source)
	w.Status = protocol.ThreadWakeupStatus(status)
	w.FireAt = formatTS(fireAt)
	w.CreatedAt = formatTS(createdAt)
	w.FiredAt = formatOptionalTS(firedAt)
	return w, nil
}

// CreateWakeup stores a pending wake-up.
func (d *DB) CreateWakeup(ctx context.Context, w WakeupRow, fireAt time.Time) (WakeupRow, error) {
	return d.CreateWakeupCapped(ctx, w, fireAt, 0)
}

// CreateWakeupCapped atomically locks the parent thread row (FOR UPDATE), enforces maxPending
// pending wake-ups for that thread when maxPending > 0 (returning ErrTooManyPendingWakeups on
// breach and propagating all DB errors), and inserts the pending wake-up in one transaction.
func (d *DB) CreateWakeupCapped(ctx context.Context, w WakeupRow, fireAt time.Time, maxPending int) (WakeupRow, error) {
	if w.ID == "" {
		w.ID = uuid.NewString()
	}
	if w.Source == "" {
		w.Source = protocol.WakeupSourceTimer
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return WakeupRow{}, fmt.Errorf("begin wakeup tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the parent thread row to serialize concurrent wake-up creation per thread.
	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, w.ThreadID).Scan(&lockedID); err != nil {
		return WakeupRow{}, mapNotFound(err)
	}
	if maxPending > 0 {
		var n int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM thread_wakeups WHERE thread_id = $1 AND status = 'pending'`, w.ThreadID).Scan(&n); err != nil {
			return WakeupRow{}, fmt.Errorf("count pending wakeups: %w", err)
		}
		if n >= maxPending {
			return WakeupRow{}, wakeupCapError{count: n}
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at, message, source, automation_id, outcome_id,
			metric, created_by_user_id, created_by_thread_id, status, caused_by, caused_via)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'pending',$12,$13)
	`, w.ID, w.WorkspaceID, w.ThreadID, fireAt.UTC(), w.Message, string(w.Source), nullableString(w.AutomationID),
		nullableString(w.OutcomeID), w.Metric, nullableString(w.CreatedByUserID), nullableString(w.CreatedByThreadID), w.CausedBy, string(w.CausedVia)); err != nil {
		return WakeupRow{}, fmt.Errorf("insert wakeup: %w", err)
	}
	row, err := scanWakeup(tx.QueryRow(ctx, wakeupSelect+` WHERE w.id = $1`, w.ID))
	if err != nil {
		return WakeupRow{}, fmt.Errorf("load wakeup: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return WakeupRow{}, fmt.Errorf("commit wakeup: %w", err)
	}
	return row, nil
}

// GetWakeup reads one wake-up.
func (d *DB) GetWakeup(ctx context.Context, id string) (WakeupRow, error) {
	w, err := scanWakeup(d.pool.QueryRow(ctx, wakeupSelect+` WHERE w.id = $1`, strings.TrimSpace(id)))
	if err != nil {
		return WakeupRow{}, mapNotFound(err)
	}
	return w, nil
}

// WakeupFilter configures ListWakeups.
type WakeupFilter struct {
	WorkspaceID string
	ThreadID    string
	// ThreadIDs restricts to these threads (a caller's visible threads).
	ThreadIDs []string
	// Status: "" pending only, "all", or one status.
	Status string
	Limit  int
}

// ListWakeups lists wake-ups, soonest first.
func (d *DB) ListWakeups(ctx context.Context, f WakeupFilter) ([]WakeupRow, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	where := []string{"w.workspace_id = $1"}
	args := []any{f.WorkspaceID}
	if f.ThreadID != "" {
		args = append(args, f.ThreadID)
		where = append(where, fmt.Sprintf("w.thread_id = $%d", len(args)))
	}
	if f.ThreadIDs != nil {
		args = append(args, f.ThreadIDs)
		where = append(where, fmt.Sprintf("w.thread_id = ANY($%d)", len(args)))
	}
	switch f.Status {
	case "":
		where = append(where, "w.status = 'pending'")
	case "all":
	default:
		args = append(args, f.Status)
		where = append(where, fmt.Sprintf("w.status = $%d", len(args)))
	}
	order := "w.fire_at ASC"
	if f.Status != "" {
		order = "w.created_at DESC"
	}
	args = append(args, limit)
	rows, err := d.pool.Query(ctx, wakeupSelect+` WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY %s LIMIT $%d`, order, len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("list wakeups: %w", err)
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

// CountPendingWakeups counts a thread's pending wake-ups (the per-thread cap).
func (d *DB) CountPendingWakeups(ctx context.Context, threadID string) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM thread_wakeups WHERE thread_id = $1 AND status = 'pending'`, threadID).Scan(&n)
	return n, err
}

// CancelWakeup cancels a pending wake-up; false when it was not pending.
func (d *DB) CancelWakeup(ctx context.Context, id string) (bool, error) {
	tag, err := d.pool.Exec(ctx, `
		UPDATE thread_wakeups SET status = 'cancelled', cancelled_at = NOW() WHERE id = $1 AND status = 'pending'
	`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// CancelThreadWakeups cancels every pending wake-up of a thread (Stop), returning their ids.
func (d *DB) CancelThreadWakeups(ctx context.Context, threadID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		UPDATE thread_wakeups SET status = 'cancelled', cancelled_at = NOW()
		WHERE thread_id = $1 AND status = 'pending' RETURNING id
	`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ClaimDueWakeups atomically moves up to limit pending wake-ups due at or before now to
// delivering (claimed_at = now) and returns them; a concurrent claimer skips the locked rows, so
// each is delivered once. SetWakeupResult then records fired or failed; RequeueStaleWakeups puts
// back rows a dead process left delivering.
func (d *DB) ClaimDueWakeups(ctx context.Context, now time.Time, limit int) ([]WakeupRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		WITH due AS (
			SELECT id FROM thread_wakeups
			WHERE status = 'pending' AND fire_at <= $1
			ORDER BY fire_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE thread_wakeups w SET status = 'delivering', claimed_at = $1
		FROM due WHERE w.id = due.id
		RETURNING w.id
	`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("claim wakeups: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]WakeupRow, 0, len(ids))
	for _, id := range ids {
		if w, err := d.GetWakeup(ctx, id); err == nil {
			out = append(out, w)
		}
	}
	return out, nil
}

// SetWakeupResult records the turn a fired wake-up started, or why it failed.
func (d *DB) SetWakeupResult(ctx context.Context, id, turnID, errText string) error {
	status := "fired"
	if errText != "" {
		status = "failed"
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE thread_wakeups SET status = $2, turn_id = $3, error = $4, fired_at = NOW()
		WHERE id = $1 AND status IN ('delivering', 'pending')
	`, id, status, nullableString(turnID), errText)
	return err
}

// RequeueStaleWakeups puts wake-ups a process claimed but never finished (it died or was
// reloaded mid-delivery) back to pending, so the next tick delivers them; it returns how many.
func (d *DB) RequeueStaleWakeups(ctx context.Context, claimedBefore time.Time) (int64, error) {
	tag, err := d.pool.Exec(ctx, `
		UPDATE thread_wakeups w SET status = 'pending', claimed_at = NULL
		WHERE w.status = 'delivering' AND w.claimed_at < $1
			AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.source->>'wakeupId' = w.id)
	`, claimedBefore)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// NextPendingWakeups returns each thread's soonest pending wake-up (Thread.waiting).
func (d *DB) NextPendingWakeups(ctx context.Context, threadIDs []string) (map[string]WakeupRow, error) {
	out := make(map[string]WakeupRow, len(threadIDs))
	if len(threadIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT ON (w.thread_id) `+strings.TrimPrefix(wakeupSelect, "SELECT ")+
		` WHERE w.thread_id = ANY($1) AND w.status = 'pending' ORDER BY w.thread_id, w.fire_at`, threadIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		w, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out[w.ThreadID] = w
	}
	return out, rows.Err()
}

// decodeThreadWaiting turns the threads.waiting subquery (json_build_object) into Thread.Waiting.
func decodeThreadWaiting(raw []byte) *protocol.ThreadWaiting {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var v struct {
		ID             string    `json:"id"`
		FireAt         time.Time `json:"fireAt"`
		Source         string    `json:"source"`
		Metric         string    `json:"metric"`
		AutomationID   string    `json:"automationId"`
		AutomationName string    `json:"automationName"`
	}
	if json.Unmarshal(raw, &v) != nil || v.ID == "" {
		return nil
	}
	src := protocol.ThreadWakeupSource(v.Source)
	return &protocol.ThreadWaiting{
		Until:        formatTS(v.FireAt),
		Reason:       protocol.WaitingReason(src, v.AutomationName, v.Metric),
		Source:       src,
		WakeupID:     v.ID,
		AutomationID: v.AutomationID,
	}
}
