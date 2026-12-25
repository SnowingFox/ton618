package db

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func formatRetryAtReason(baseReason string, retryAt, now time.Time) string {
	if baseReason == "" || strings.Contains(strings.ToLower(baseReason), "retrying at") {
		return baseReason
	}
	at := retryAt.UTC()
	ref := now.UTC()
	if at.Year() != ref.Year() || at.YearDay() != ref.YearDay() {
		return baseReason + " · retrying at " + at.Format("2006-01-02 15:04 UTC")
	}
	return baseReason + " · retrying at " + at.Format("15:04 UTC")
}

// ScheduleAutomationRunRetry atomically locks the automation row, verifies that it is still
// enabled & approved and was not disabled/re-enabled/unapproved after runID started, suppresses
// scheduling if a newer run is already queued/running/done, coalesces any duplicate pending
// retry_at on other runs of the same automation so at most ONE pending retry exists per
// automation, and persists retry_at on runID.
func (d *DB) ScheduleAutomationRunRetry(
	ctx context.Context,
	automationID, runID string,
	retryAt, now time.Time,
	baseReason string,
) (scheduled bool, effectiveRetryAt time.Time, updatedReason string, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, time.Time{}, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. Lock the automation row first (consistent lock order: automations -> automation_runs).
	var enabled bool
	var approval string
	var autoUpdatedAt time.Time
	if err := tx.QueryRow(ctx, `
		SELECT enabled, approval, updated_at FROM automations WHERE id = $1 FOR UPDATE
	`, automationID).Scan(&enabled, &approval, &autoUpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, time.Time{}, "", nil
		}
		return false, time.Time{}, "", err
	}
	if !enabled || (approval != "" && approval != string(protocol.AutomationApprovalApproved)) {
		return false, time.Time{}, "", nil
	}

	// 2. Lock the failed run and verify it started at or after the last disable/re-enable/approval edit.
	var status string
	var runCreatedAt time.Time
	if err := tx.QueryRow(ctx, `
		SELECT status, created_at FROM automation_runs WHERE id = $1 AND automation_id = $2 FOR UPDATE
	`, runID, automationID).Scan(&status, &runCreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, time.Time{}, "", nil
		}
		return false, time.Time{}, "", err
	}
	if status != string(protocol.AutomationRunFailed) || autoUpdatedAt.After(runCreatedAt) {
		return false, time.Time{}, "", nil
	}

	// 3. Do not arm a retry if another run is already queued/running or a newer run already succeeded.
	var hasNewer bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM automation_runs
			WHERE automation_id = $1 AND id <> $2
			  AND (status IN ('queued', 'running') OR (status = 'done' AND created_at >= $3))
		)
	`, automationID, runID, runCreatedAt).Scan(&hasNewer); err != nil {
		return false, time.Time{}, "", err
	}
	if hasNewer {
		return false, time.Time{}, "", nil
	}

	// 4. Coalesce per automation_id: at most ONE pending retry_at may exist across all runs.
	effective := retryAt.UTC()
	rows, err := tx.Query(ctx, `
		SELECT id, retry_at, created_at FROM automation_runs
		WHERE automation_id = $1 AND retry_at IS NOT NULL AND id <> $2
		FOR UPDATE
	`, automationID, runID)
	if err != nil {
		return false, time.Time{}, "", err
	}
	type existingRetry struct {
		id        string
		retryAt   time.Time
		createdAt time.Time
	}
	var others []existingRetry
	for rows.Next() {
		var r existingRetry
		if err := rows.Scan(&r.id, &r.retryAt, &r.createdAt); err != nil {
			rows.Close()
			return false, time.Time{}, "", err
		}
		others = append(others, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, time.Time{}, "", err
	}
	for _, o := range others {
		// If a newer run already holds a retry at the same or later reset, keep it instead.
		if o.createdAt.After(runCreatedAt) && !effective.After(o.retryAt) {
			return false, time.Time{}, "", nil
		}
		if o.retryAt.After(effective) {
			effective = o.retryAt.UTC()
		}
	}
	if len(others) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE automation_runs SET retry_at = NULL
			WHERE automation_id = $1 AND retry_at IS NOT NULL AND id <> $2
		`, automationID, runID); err != nil {
			return false, time.Time{}, "", err
		}
	}

	updatedReason = formatRetryAtReason(baseReason, effective, now)
	if _, err := tx.Exec(ctx, `
		UPDATE automation_runs
		SET retry_at = $2, reason = CASE WHEN $3 = '' THEN reason ELSE $3 END
		WHERE id = $1 AND status = 'failed'
	`, runID, effective, updatedReason); err != nil {
		return false, time.Time{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, time.Time{}, "", err
	}
	return true, effective, updatedReason, nil
}

// ListDueAutomationRetries returns at most one due failed retry per enabled, approved automation
// without mutating retry_at (ClaimAndEnqueueAutomationRetry claims each one atomically).
func (d *DB) ListDueAutomationRetries(ctx context.Context, now time.Time, limit int) ([]AutomationRunRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (r.automation_id)
			r.id, r.automation_id, r.workspace_id, COALESCE(r.trigger_id, ''), r.trigger_kind, r.status,
			r.reason, r.folded, r.scheduled_for, COALESCE(r.thread_id, ''), COALESCE(r.turn_id, ''),
			COALESCE(r.started_by_user_id, ''), r.cost_usd, r.retry_at, r.retry_count, r.created_at, r.started_at, r.finished_at
		FROM automation_runs r
		JOIN automations a ON a.id = r.automation_id
		WHERE r.retry_at IS NOT NULL AND r.retry_at <= $1
			AND a.enabled AND a.approval IN ('', 'approved')
		ORDER BY r.automation_id, r.retry_at DESC, r.created_at DESC
		LIMIT $2
	`, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutomationRunRow
	for rows.Next() {
		var r AutomationRunRow
		if err := rows.Scan(&r.ID, &r.AutomationID, &r.WorkspaceID, &r.TriggerID, &r.TriggerKind, &r.Status,
			&r.Reason, &r.Folded, &r.ScheduledFor, &r.ThreadID, &r.TurnID,
			&r.StartedByUserID, &r.CostUSD, &r.RetryAt, &r.RetryCount, &r.CreatedAt, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListQueuedAutomationRetries returns durable replacement retry runs that were enqueued atomically
// (status = 'queued', turn_id IS NULL) before a process restart or crash.
func (d *DB) ListQueuedAutomationRetries(ctx context.Context, limit int) ([]AutomationRunRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT r.id, r.automation_id, r.workspace_id, COALESCE(r.trigger_id, ''), r.trigger_kind, r.status,
			r.reason, r.folded, r.scheduled_for, COALESCE(r.thread_id, ''), COALESCE(r.turn_id, ''),
			COALESCE(r.started_by_user_id, ''), r.cost_usd, r.retry_at, r.retry_count, r.created_at, r.started_at, r.finished_at
		FROM automation_runs r
		JOIN automations a ON a.id = r.automation_id
		WHERE r.trigger_kind = 'retry' AND r.status = 'queued' AND r.turn_id IS NULL
			AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.source->>'runId' = r.id)
			AND a.enabled AND a.approval IN ('', 'approved')
		ORDER BY r.created_at ASC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutomationRunRow
	for rows.Next() {
		var r AutomationRunRow
		if err := rows.Scan(&r.ID, &r.AutomationID, &r.WorkspaceID, &r.TriggerID, &r.TriggerKind, &r.Status,
			&r.Reason, &r.Folded, &r.ScheduledFor, &r.ThreadID, &r.TurnID,
			&r.StartedByUserID, &r.CostUSD, &r.RetryAt, &r.RetryCount, &r.CreatedAt, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ClaimRetryResult is returned by ClaimAndEnqueueAutomationRetry.
type ClaimRetryResult struct {
	Run              *AutomationRunRow
	SkippedRun       *AutomationRunRow
	SuppressedReason string
}

// ClaimAndEnqueueAutomationRetry atomically locks the automation row, re-checks enabled/approval,
// suppression (any newer queued/running/done run), and max_runs_per_day, then clears retry_at on
// all pending retries for the automation and inserts the uniquely-keyed replacement `queued` run
// (scheduled_for = source.retry_at, ON CONFLICT DO NOTHING) in ONE transaction so a restart never
// loses retries and transient DB errors leave retry_at intact.
func (d *DB) ClaimAndEnqueueAutomationRetry(
	ctx context.Context,
	automationID, sourceRunID string,
	now, dayStart time.Time,
	skipReasonCap string,
) (ClaimRetryResult, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ClaimRetryResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. Lock automation row first.
	var workspaceID, approval string
	var enabled bool
	var maxRunsPerDay int
	var autoUpdatedAt time.Time
	if err := tx.QueryRow(ctx, `
		SELECT workspace_id, enabled, approval, max_runs_per_day, updated_at
		FROM automations WHERE id = $1 FOR UPDATE
	`, automationID).Scan(&workspaceID, &enabled, &approval, &maxRunsPerDay, &autoUpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ClaimRetryResult{}, nil
		}
		return ClaimRetryResult{}, err
	}

	// 2. Lock source run and ensure its retry_at is still set and due.
	var triggerID, startedBy string
	var retryAt *time.Time
	var retryCount int
	var srcCreatedAt time.Time
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(trigger_id, ''), COALESCE(started_by_user_id, ''), retry_at, retry_count, created_at
		FROM automation_runs WHERE id = $1 AND automation_id = $2 FOR UPDATE
	`, sourceRunID, automationID).Scan(&triggerID, &startedBy, &retryAt, &retryCount, &srcCreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ClaimRetryResult{}, nil
		}
		return ClaimRetryResult{}, err
	}
	if retryAt == nil || retryAt.After(now.UTC()) {
		return ClaimRetryResult{}, nil
	}
	scheduledFor := retryAt.UTC()

	clearPending := func() error {
		_, err := tx.Exec(ctx, `
			UPDATE automation_runs SET retry_at = NULL
			WHERE automation_id = $1 AND retry_at IS NOT NULL
		`, automationID)
		return err
	}

	// 3. Refuse if disabled, unapproved, or disabled/re-enabled after this run started.
	if !enabled || (approval != "" && approval != string(protocol.AutomationApprovalApproved)) || autoUpdatedAt.After(srcCreatedAt) {
		if err := clearPending(); err != nil {
			return ClaimRetryResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return ClaimRetryResult{}, err
		}
		return ClaimRetryResult{SuppressedReason: "disabled"}, nil
	}

	// 4. Suppress if ANY other run is currently queued/running or a newer run already succeeded.
	var suppressed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM automation_runs
			WHERE automation_id = $1 AND id <> $2
			  AND (status IN ('queued', 'running') OR (status = 'done' AND created_at >= $3))
		)
	`, automationID, sourceRunID, srcCreatedAt).Scan(&suppressed); err != nil {
		return ClaimRetryResult{}, err
	}
	if suppressed {
		if err := clearPending(); err != nil {
			return ClaimRetryResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return ClaimRetryResult{}, err
		}
		return ClaimRetryResult{SuppressedReason: "suppressed"}, nil
	}

	// 5. Enforce daily cap (max_runs_per_day) before enqueueing the replacement run.
	if maxRunsPerDay > 0 {
		capReached := false
		var activeOrDoneToday int
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*) FROM automation_runs
			WHERE automation_id = $1 AND created_at >= $2 AND status IN ('queued', 'running', 'done')
		`, automationID, dayStart).Scan(&activeOrDoneToday); err != nil {
			return ClaimRetryResult{}, err
		}
		if activeOrDoneToday >= maxRunsPerDay {
			capReached = true
		}
		if !capReached && srcCreatedAt.Before(dayStart) {
			// Source failure happened on an earlier day; today's non-retry runs count fully against today's cap.
			var runsToday int
			if err := tx.QueryRow(ctx, `
				SELECT COUNT(*) FROM automation_runs
				WHERE automation_id = $1 AND created_at >= $2 AND status <> 'skipped' AND trigger_kind <> 'retry'
			`, automationID, dayStart).Scan(&runsToday); err != nil {
				return ClaimRetryResult{}, err
			}
			if runsToday >= maxRunsPerDay {
				capReached = true
			}
		}
		if !capReached && !srcCreatedAt.Before(dayStart) {
			// If newer non-retry runs today already filled the daily cap, do not retry an older failure.
			var newerNonRetryToday int
			if err := tx.QueryRow(ctx, `
				SELECT COUNT(*) FROM automation_runs
				WHERE automation_id = $1 AND created_at >= $2 AND created_at > $3
				  AND status <> 'skipped' AND trigger_kind <> 'retry'
			`, automationID, dayStart, srcCreatedAt).Scan(&newerNonRetryToday); err != nil {
				return ClaimRetryResult{}, err
			}
			if newerNonRetryToday >= maxRunsPerDay {
				capReached = true
			}
		}
		if capReached {
			if err := clearPending(); err != nil {
				return ClaimRetryResult{}, err
			}
			nowUTC := now.UTC()
			skipped := AutomationRunRow{
				ID:           uuid.NewString(),
				AutomationID: automationID,
				WorkspaceID:  workspaceID,
				TriggerID:    triggerID,
				TriggerKind:  "retry",
				Status:       string(protocol.AutomationRunSkipped),
				Reason:       skipReasonCap,
				Folded:       1,
				ScheduledFor: &scheduledFor,
				RetryCount:   retryCount + 1,
				FinishedAt:   &nowUTC,

				StartedByUserID: startedBy,
			}
			err := tx.QueryRow(ctx, `
				INSERT INTO automation_runs (id, automation_id, workspace_id, trigger_id, trigger_kind, status, reason, folded,
					scheduled_for, retry_count, finished_at, started_by_user_id)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
				ON CONFLICT (automation_id, scheduled_for) WHERE scheduled_for IS NOT NULL DO NOTHING
				RETURNING created_at
			`, skipped.ID, skipped.AutomationID, skipped.WorkspaceID, nullableString(skipped.TriggerID),
				skipped.TriggerKind, skipped.Status, skipped.Reason, skipped.Folded,
				skipped.ScheduledFor, skipped.RetryCount, skipped.FinishedAt, nullableString(startedBy)).Scan(&skipped.CreatedAt)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return ClaimRetryResult{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return ClaimRetryResult{}, err
			}
			if errors.Is(err, pgx.ErrNoRows) {
				return ClaimRetryResult{SuppressedReason: "daily_cap"}, nil
			}
			return ClaimRetryResult{SkippedRun: &skipped, SuppressedReason: "daily_cap"}, nil
		}
	}

	// 6. Atomically clear retry_at AND insert the replacement queued run with deterministic scheduled_for.
	if err := clearPending(); err != nil {
		return ClaimRetryResult{}, err
	}
	nextRun := AutomationRunRow{
		ID:           uuid.NewString(),
		AutomationID: automationID,
		WorkspaceID:  workspaceID,
		TriggerID:    triggerID,
		TriggerKind:  "retry",
		Status:       string(protocol.AutomationRunQueued),
		Folded:       1,
		ScheduledFor: &scheduledFor,
		RetryCount:   retryCount + 1,

		StartedByUserID: startedBy,
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO automation_runs (id, automation_id, workspace_id, trigger_id, trigger_kind, status, reason, folded,
			scheduled_for, retry_count, started_by_user_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (automation_id, scheduled_for) WHERE scheduled_for IS NOT NULL DO NOTHING
		RETURNING created_at
	`, nextRun.ID, nextRun.AutomationID, nextRun.WorkspaceID, nullableString(nextRun.TriggerID),
		nextRun.TriggerKind, nextRun.Status, nextRun.Reason, nextRun.Folded,
		nextRun.ScheduledFor, nextRun.RetryCount, nullableString(startedBy)).Scan(&nextRun.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return ClaimRetryResult{}, err
		}
		return ClaimRetryResult{SuppressedReason: "duplicate_scheduled_for"}, nil
	}
	if err != nil {
		return ClaimRetryResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ClaimRetryResult{}, err
	}
	return ClaimRetryResult{Run: &nextRun}, nil
}

// ClearAutomationRetries cancels any pending quota retries for an automation (e.g. when disabled).
func (d *DB) ClearAutomationRetries(ctx context.Context, automationID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE automation_runs SET retry_at = NULL WHERE automation_id = $1 AND retry_at IS NOT NULL`, automationID)
	return err
}

// HasActiveOrSucceededAutomationRunSince reports whether an automation has another queued/running
// run or a newer completed run since since.
func (d *DB) HasActiveOrSucceededAutomationRunSince(ctx context.Context, automationID string, since time.Time, excludeRunID string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM automation_runs
			WHERE automation_id = $1 AND id <> $3
			  AND (status IN ('queued', 'running') OR (status = 'done' AND created_at >= $2))
		)
	`, automationID, since.UTC(), excludeRunID).Scan(&ok)
	return ok, err
}

// HasSucceededAutomationRunSince reports whether an automation has an active (queued/running) or
// completed run since since.
func (d *DB) HasSucceededAutomationRunSince(ctx context.Context, automationID string, since time.Time) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM automation_runs
			WHERE automation_id = $1 AND status IN ('queued', 'running', 'done') AND created_at > $2
		)
	`, automationID, since.UTC()).Scan(&ok)
	return ok, err
}
