package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

/* -------------------------------------------------------------------------- */
/* Scheduler claims                                                           */
/* -------------------------------------------------------------------------- */

// DueTrigger is a schedule trigger whose next time has come, with its automation's gate.
type DueTrigger struct {
	AutomationTriggerRow
	WorkspaceID string
}

// ListDueTriggers returns schedule/once triggers of enabled, approved automations due at or
// before now (oldest first).
func (d *DB) ListDueTriggers(ctx context.Context, now time.Time, limit int) ([]DueTrigger, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT t.id, t.automation_id, t.kind, t.cron, t.timezone, t.run_at, t.position, t.next_fire_at, t.last_fired_at, a.workspace_id
		FROM automation_triggers t
		JOIN automations a ON a.id = t.automation_id
		WHERE t.next_fire_at IS NOT NULL AND t.next_fire_at <= $1
			AND a.enabled AND a.approval IN ('', 'approved')
		ORDER BY t.next_fire_at
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("list due triggers: %w", err)
	}
	defer rows.Close()
	var out []DueTrigger
	for rows.Next() {
		var t DueTrigger
		if err := rows.Scan(&t.ID, &t.AutomationID, &t.Kind, &t.Cron, &t.Timezone, &t.RunAt, &t.Position, &t.NextFireAt, &t.LastFiredAt, &t.WorkspaceID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ClaimTrigger moves a due trigger's cursor from expected to next (nil = no further runs) and
// stamps last_fired_at. It reports false when another process already moved it, so only one
// generation fires a given time.
func (d *DB) ClaimTrigger(ctx context.Context, id string, expected time.Time, next *time.Time, firedAt time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `
		UPDATE automation_triggers SET next_fire_at = $3, last_fired_at = $4
		WHERE id = $1 AND next_fire_at = $2
	`, id, expected, next, firedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SetTriggerNext sets a trigger's cursor (used when an automation is enabled again: its
// schedule restarts from now instead of folding the time it was off).
func (d *DB) SetTriggerNext(ctx context.Context, id string, next *time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE automation_triggers SET next_fire_at = $2 WHERE id = $1`, id, next)
	return err
}

// ListTriggersMissingNext returns schedule/once triggers of enabled, approved automations that
// have no cursor yet but may still fire.
func (d *DB) ListTriggersMissingNext(ctx context.Context) ([]AutomationTriggerRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT t.id, t.automation_id, t.kind, t.cron, t.timezone, t.run_at, t.position, t.next_fire_at, t.last_fired_at
		FROM automation_triggers t JOIN automations a ON a.id = t.automation_id
		WHERE t.next_fire_at IS NULL AND a.enabled AND a.approval IN ('', 'approved')
			AND ((t.kind = 'schedule' AND t.cron <> '') OR (t.kind = 'once' AND t.last_fired_at IS NULL AND t.run_at > NOW()))
		LIMIT 200
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutomationTriggerRow
	for rows.Next() {
		var t AutomationTriggerRow
		if err := rows.Scan(&t.ID, &t.AutomationID, &t.Kind, &t.Cron, &t.Timezone, &t.RunAt, &t.Position, &t.NextFireAt, &t.LastFiredAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

/* -------------------------------------------------------------------------- */
/* Runs                                                                       */
/* -------------------------------------------------------------------------- */

// AutomationRunRow is a stored run.
type AutomationRunRow struct {
	ID              string
	AutomationID    string
	WorkspaceID     string
	TriggerID       string
	TriggerKind     string
	Status          string
	Reason          string
	Folded          int
	ScheduledFor    *time.Time
	ThreadID        string
	TurnID          string
	StartedByUserID string
	CostUSD         float64
	RetryAt         *time.Time
	RetryCount      int
	CreatedAt       time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time
	ThreadCode      string
	ThreadTitle     string
}

// FinalizedAutomationRun is one run closed by FinalizeFinishedAutomationRuns along with the
// ended turn's status and error code (so quota/429 failures can schedule a retry).
type FinalizedAutomationRun struct {
	AutomationRunRow
	TurnStatus    string
	TurnErrorCode string
}

// CreateAutomationRun records a run. A second run for the same (automation, scheduled time)
// returns ErrDuplicateRun.
func (d *DB) CreateAutomationRun(ctx context.Context, r AutomationRunRow) (AutomationRunRow, error) {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Folded <= 0 {
		r.Folded = 1
	}
	err := d.pool.QueryRow(ctx, `
		INSERT INTO automation_runs (id, automation_id, workspace_id, trigger_id, trigger_kind, status, reason, folded,
			scheduled_for, thread_id, turn_id, started_by_user_id, retry_at, retry_count, started_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING created_at
	`, r.ID, r.AutomationID, r.WorkspaceID, nullableString(r.TriggerID), r.TriggerKind, r.Status, r.Reason, r.Folded,
		r.ScheduledFor, nullableString(r.ThreadID), nullableString(r.TurnID), nullableString(r.StartedByUserID),
		r.RetryAt, r.RetryCount, r.StartedAt, r.FinishedAt).Scan(&r.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return AutomationRunRow{}, ErrDuplicateRun
		}
		return AutomationRunRow{}, fmt.Errorf("insert automation run: %w", err)
	}
	return r, nil
}

// CreateAutomationRunCapped atomically locks the parent automation row (FOR UPDATE), checks
// max_runs_per_day since dayStart inside the same transaction, and inserts the run (marking it
// skipped with skipReason(cap) and finished_at = now when the cap is reached). Returns the
// inserted row and whether it was skipped due to the daily cap.
func (d *DB) CreateAutomationRunCapped(
	ctx context.Context,
	r AutomationRunRow,
	dayStart, now time.Time,
	skipReason func(maxRuns int) string,
) (AutomationRunRow, bool, error) {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Folded <= 0 {
		r.Folded = 1
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return AutomationRunRow{}, false, fmt.Errorf("begin automation run tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the parent automation row to serialize concurrent launches against max_runs_per_day.
	var maxRunsPerDay int
	if err := tx.QueryRow(ctx, `SELECT max_runs_per_day FROM automations WHERE id = $1 FOR UPDATE`, r.AutomationID).Scan(&maxRunsPerDay); err != nil {
		return AutomationRunRow{}, false, mapNotFound(err)
	}

	capped := false
	if maxRunsPerDay > 0 {
		var n int
		if r.TriggerKind == "retry" {
			err = tx.QueryRow(ctx, `
				SELECT COUNT(*) FROM automation_runs
				WHERE automation_id = $1 AND created_at >= $2 AND status IN ('queued', 'running', 'done')
			`, r.AutomationID, dayStart).Scan(&n)
		} else {
			err = tx.QueryRow(ctx, `
				SELECT COUNT(*) FROM automation_runs
				WHERE automation_id = $1 AND created_at >= $2 AND status <> 'skipped' AND trigger_kind <> 'retry'
			`, r.AutomationID, dayStart).Scan(&n)
		}
		if err != nil {
			return AutomationRunRow{}, false, fmt.Errorf("count automation runs: %w", err)
		}
		if n >= maxRunsPerDay {
			capped = true
			r.Status = string(protocol.AutomationRunSkipped)
			if skipReason != nil {
				r.Reason = skipReason(maxRunsPerDay)
			}
			fin := now.UTC()
			r.FinishedAt = &fin
		}
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO automation_runs (id, automation_id, workspace_id, trigger_id, trigger_kind, status, reason, folded,
			scheduled_for, thread_id, turn_id, started_by_user_id, retry_at, retry_count, started_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING created_at
	`, r.ID, r.AutomationID, r.WorkspaceID, nullableString(r.TriggerID), r.TriggerKind, r.Status, r.Reason, r.Folded,
		r.ScheduledFor, nullableString(r.ThreadID), nullableString(r.TurnID), nullableString(r.StartedByUserID),
		r.RetryAt, r.RetryCount, r.StartedAt, r.FinishedAt).Scan(&r.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return AutomationRunRow{}, false, ErrDuplicateRun
		}
		return AutomationRunRow{}, false, fmt.Errorf("insert automation run: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AutomationRunRow{}, false, fmt.Errorf("commit automation run: %w", err)
	}
	return r, capped, nil
}

// UpdateAutomationRun sets a run's status, reason, thread and turn (empty strings keep the
// stored thread/turn).
func (d *DB) UpdateAutomationRun(ctx context.Context, id, status, reason, threadID, turnID string) error {
	_, err := d.pool.Exec(ctx, `
		UPDATE automation_runs SET status = $2, reason = $3,
			thread_id = COALESCE($4, thread_id), turn_id = COALESCE($5, turn_id),
			started_at = CASE WHEN $2 = 'running' AND started_at IS NULL THEN NOW() ELSE started_at END,
			finished_at = CASE WHEN $2 IN ('done','failed','skipped') THEN NOW() ELSE finished_at END
		WHERE id = $1
	`, id, status, reason, nullableString(threadID), nullableString(turnID))
	return err
}

// FinishAutomationRunsForTurn closes the running run of turnID with the turn's outcome and its
// estimated cost (turn_usage). It returns the closed runs.
func (d *DB) FinishAutomationRunsForTurn(ctx context.Context, turnID, status, reason string) ([]AutomationRunRow, error) {
	rows, err := d.pool.Query(ctx, `
		UPDATE automation_runs r SET status = $2, reason = $3, finished_at = NOW(),
			cost_usd = COALESCE((SELECT SUM(u.cost_usd) FROM turn_usage u WHERE u.turn_id = r.turn_id), 0)
		WHERE r.turn_id = $1 AND r.status IN ('queued', 'running')
		RETURNING r.id, r.automation_id, r.workspace_id, COALESCE(r.thread_id, ''), r.cost_usd
	`, turnID, status, reason)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutomationRunRow
	for rows.Next() {
		var r AutomationRunRow
		if err := rows.Scan(&r.ID, &r.AutomationID, &r.WorkspaceID, &r.ThreadID, &r.CostUSD); err != nil {
			return nil, err
		}
		r.TurnID, r.Status, r.Reason = turnID, status, reason
		out = append(out, r)
	}
	return out, rows.Err()
}

// FailStaleAutomationRuns marks runs left queued or running by a process that died (no live
// turn finished them) as failed. Runs younger than olderThan and durable undelivered retry runs
// (trigger_kind = 'retry' AND status = 'queued' AND turn_id IS NULL, which the restarted leader
// resumes directly) are left alone.
func (d *DB) FailStaleAutomationRuns(ctx context.Context, olderThan time.Time) (int64, error) {
	tag, err := d.pool.Exec(ctx, `
		UPDATE automation_runs r SET status = 'failed', reason = 'interrupted by a server restart', finished_at = NOW()
		WHERE r.status IN ('queued', 'running') AND r.created_at < $1
			AND NOT (r.trigger_kind = 'retry' AND r.status = 'queued' AND r.turn_id IS NULL)
			AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.source->>'runId' = r.id)
			AND NOT EXISTS (SELECT 1 FROM turns t WHERE t.id = r.turn_id AND t.status IN ('queued', 'running'))
	`, olderThan)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// FinalizeFinishedAutomationRuns closes running runs whose turn has ended, with the turn's
// estimated cost (turn_usage): failed or cancelled turns fail the run with the turn's error; a
// completed turn whose last text block starts with skipMarker (the preflight said no) is
// skipped with the rest of that line as the reason; others are done.
func (d *DB) FinalizeFinishedAutomationRuns(ctx context.Context, skipMarker string) ([]FinalizedAutomationRun, error) {
	rows, err := d.pool.Query(ctx, `
		WITH ended AS (
			SELECT r.id, t.status AS turn_status, t.error_message, t.error_code,
				(SELECT b.payload->>'content' FROM thread_blocks b
					WHERE b.turn_id = t.id AND b.kind = 'text' ORDER BY b.seq DESC LIMIT 1) AS last_text
			FROM automation_runs r JOIN turns t ON t.id = r.turn_id
			WHERE r.status IN ('queued', 'running') AND t.status IN ('completed', 'failed', 'cancelled')
				AND NOT EXISTS (SELECT 1 FROM cloud_place_queue q WHERE q.turn_id = t.id) -- it starts again, or leaves the line
		)
		UPDATE automation_runs r SET
			status = CASE
				WHEN e.turn_status <> 'completed' THEN 'failed'
				WHEN LOWER(LTRIM(COALESCE(e.last_text, ''))) LIKE $1 || '%' THEN 'skipped'
				ELSE 'done' END,
			reason = CASE
				WHEN e.turn_status = 'cancelled' THEN COALESCE(NULLIF(e.error_message, ''), 'Stopped')
				WHEN e.turn_status = 'failed' THEN COALESCE(NULLIF(e.error_message, ''), NULLIF(e.error_code, ''), 'The turn failed')
				WHEN LOWER(LTRIM(COALESCE(e.last_text, ''))) LIKE $1 || '%' THEN
					COALESCE(NULLIF(LEFT(TRIM(SPLIT_PART(SUBSTRING(LTRIM(e.last_text) FROM LENGTH($1) + 1), E'\n', 1)), 200), ''), 'Run condition not met')
				ELSE '' END,
			finished_at = NOW(),
			cost_usd = COALESCE((SELECT SUM(u.cost_usd) FROM turn_usage u WHERE u.turn_id = r.turn_id), 0)
		FROM ended e WHERE r.id = e.id
		RETURNING r.id, r.automation_id, r.workspace_id, COALESCE(r.trigger_id, ''), r.trigger_kind,
			COALESCE(r.thread_id, ''), COALESCE(r.turn_id, ''), r.status, r.reason, r.cost_usd,
			r.retry_count, r.created_at, e.turn_status, e.error_code
	`, strings.ToLower(skipMarker))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FinalizedAutomationRun
	for rows.Next() {
		var r FinalizedAutomationRun
		if err := rows.Scan(&r.ID, &r.AutomationID, &r.WorkspaceID, &r.TriggerID, &r.TriggerKind,
			&r.ThreadID, &r.TurnID, &r.Status, &r.Reason, &r.CostUSD,
			&r.RetryCount, &r.CreatedAt, &r.TurnStatus, &r.TurnErrorCode); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const runSelect = `SELECT r.id, r.automation_id, r.workspace_id, COALESCE(r.trigger_id, ''), r.trigger_kind, r.status,
	r.reason, r.folded, r.scheduled_for, COALESCE(r.thread_id, ''), COALESCE(r.turn_id, ''),
	COALESCE(r.started_by_user_id, ''), r.cost_usd, r.retry_at, r.retry_count, r.created_at, r.started_at, r.finished_at,
	COALESCE(t.code, ''), COALESCE(t.title, '')
	FROM automation_runs r LEFT JOIN threads t ON t.id = r.thread_id`

func scanRun(row pgx.Row) (AutomationRunRow, error) {
	var r AutomationRunRow
	err := row.Scan(&r.ID, &r.AutomationID, &r.WorkspaceID, &r.TriggerID, &r.TriggerKind, &r.Status,
		&r.Reason, &r.Folded, &r.ScheduledFor, &r.ThreadID, &r.TurnID,
		&r.StartedByUserID, &r.CostUSD, &r.RetryAt, &r.RetryCount, &r.CreatedAt, &r.StartedAt, &r.FinishedAt,
		&r.ThreadCode, &r.ThreadTitle)
	return r, err
}

// ListAutomationRuns lists an automation's runs, newest first.
func (d *DB) ListAutomationRuns(ctx context.Context, automationID string, limit int) ([]AutomationRunRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, runSelect+` WHERE r.automation_id = $1 ORDER BY r.created_at DESC LIMIT $2`, automationID, limit)
	if err != nil {
		return nil, fmt.Errorf("list automation runs: %w", err)
	}
	defer rows.Close()
	var out []AutomationRunRow
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetAutomationRun reads one run.
func (d *DB) GetAutomationRun(ctx context.Context, id string) (AutomationRunRow, error) {
	r, err := scanRun(d.pool.QueryRow(ctx, runSelect+` WHERE r.id = $1`, id))
	if err != nil {
		return AutomationRunRow{}, mapNotFound(err)
	}
	return r, nil
}

// CountAutomationRunsSince counts runs that actually ran (not skipped, and not automatic quota
// retries of an already-counted run) since from: the max_runs_per_day cap.
func (d *DB) CountAutomationRunsSince(ctx context.Context, automationID string, from time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM automation_runs
		WHERE automation_id = $1 AND created_at >= $2 AND status <> 'skipped' AND trigger_kind <> 'retry'
	`, automationID, from).Scan(&n)
	return n, err
}

// CountActiveOrCompletedAutomationRunsSince counts queued, running, or completed runs (including
// automatic retries) since from so retries also respect max_runs_per_day once runs have succeeded
// or are already in flight.
func (d *DB) CountActiveOrCompletedAutomationRunsSince(ctx context.Context, automationID string, from time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM automation_runs
		WHERE automation_id = $1 AND created_at >= $2 AND status IN ('queued', 'running', 'done')
	`, automationID, from).Scan(&n)
	return n, err
}

// AutomationUsageRow is usage of one automation over a window.
type AutomationUsageRow struct {
	Runs    int
	CostUSD float64
}

// AutomationUsageSince sums runs (not skipped) and their cost per automation since from.
func (d *DB) AutomationUsageSince(ctx context.Context, ids []string, from time.Time) (map[string]AutomationUsageRow, error) {
	out := make(map[string]AutomationUsageRow, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT automation_id, COUNT(*) FILTER (WHERE status <> 'skipped'), COALESCE(SUM(cost_usd), 0)
		FROM automation_runs WHERE automation_id = ANY($1) AND created_at >= $2
		GROUP BY automation_id
	`, ids, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var u AutomationUsageRow
		if err := rows.Scan(&id, &u.Runs, &u.CostUSD); err != nil {
			return nil, err
		}
		out[id] = u
	}
	return out, rows.Err()
}

// LatestAutomationRuns returns the newest run of each automation.
func (d *DB) LatestAutomationRuns(ctx context.Context, ids []string) (map[string]AutomationRunRow, error) {
	out := make(map[string]AutomationRunRow, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT ON (r.automation_id) `+strings.TrimPrefix(runSelect, "SELECT ")+
		` WHERE r.automation_id = ANY($1) ORDER BY r.automation_id, r.created_at DESC`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[r.AutomationID] = r
	}
	return out, rows.Err()
}

// AutomationUsageDays is the per-day run count and cost of one automation since from (UTC days).
func (d *DB) AutomationUsageDays(ctx context.Context, automationID string, from time.Time) ([]protocol.AutomationUsageDay, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT to_char(date_trunc('day', created_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD'),
			COUNT(*) FILTER (WHERE status <> 'skipped'), COUNT(*) FILTER (WHERE status = 'skipped'),
			COALESCE(SUM(cost_usd), 0)
		FROM automation_runs WHERE automation_id = $1 AND created_at >= $2
		GROUP BY 1 ORDER BY 1
	`, automationID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.AutomationUsageDay
	for rows.Next() {
		var u protocol.AutomationUsageDay
		if err := rows.Scan(&u.Date, &u.Runs, &u.Skipped, &u.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
