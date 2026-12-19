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
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Automations and durable wake-ups (TON-168). Validation of cron, timezones, targets and
// permissions lives in internal/automations and the API; this file only stores rows.

// ErrDuplicateRun is returned by CreateAutomationRun when a run for the same scheduled time
// already exists (another server generation fired it).
var ErrDuplicateRun = errors.New("automation run already recorded for that time")

// AutomationRow is what CreateAutomation / UpdateAutomation store.
type AutomationRow struct {
	ID                string
	WorkspaceID       string
	Name              string
	Description       string
	Instructions      string
	TargetKind        string
	CaptainID         string
	ProjectID         string
	ThreadMode        string
	StandingThreadID  string
	RunAsUserID       string
	CreatedByUserID   string
	CreatedByThreadID string
	Enabled           bool
	DisabledReason    string
	Approval          string
	Harness           string
	ModelKey          string
	RouteID           string
	MaxRunsPerDay     int
	Preflight         string
	NotifyOnFailure   bool
	OutcomeID         string
	OutcomeMetric     string
	RequestID         string
}

// AutomationTriggerRow is a stored trigger.
type AutomationTriggerRow struct {
	ID           string
	AutomationID string
	Kind         string
	Cron         string
	Timezone     string
	RunAt        *time.Time
	Position     int
	NextFireAt   *time.Time
	LastFiredAt  *time.Time
}

// AutomationRecord is an automation as read back, with joined names.
type AutomationRecord struct {
	AutomationRow
	CaptainTitle       string
	ProjectName        string
	StandingThreadCode string
	RunAsName          string
	RunAsEmail         string
	CreatedByName      string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	Triggers           []AutomationTriggerRow
}

const automationSelect = `SELECT a.id, a.workspace_id, a.name, a.description, a.instructions, a.target_kind,
	COALESCE(a.captain_id, ''), COALESCE(a.project_id, ''), a.thread_mode, COALESCE(a.standing_thread_id, ''),
	COALESCE(a.run_as_user_id, ''), COALESCE(a.created_by_user_id, ''), COALESCE(a.created_by_thread_id, ''),
	a.enabled, a.disabled_reason, a.approval, a.harness, a.model_key, a.route_id, a.max_runs_per_day,
	a.preflight, a.notify_on_failure, COALESCE(a.outcome_id, ''), a.outcome_metric, COALESCE(a.request_id, ''),
	COALESCE(c.title, ''), COALESCE(p.name, ''), COALESCE(st.code, ''),
	COALESCE(ru.name, ''), COALESCE(ru.email, ''), COALESCE(cu.name, ''),
	a.created_at, a.updated_at
	FROM automations a
	LEFT JOIN threads c ON c.id = a.captain_id
	LEFT JOIN projects p ON p.id = a.project_id
	LEFT JOIN threads st ON st.id = a.standing_thread_id
	LEFT JOIN users ru ON ru.id = a.run_as_user_id
	LEFT JOIN users cu ON cu.id = a.created_by_user_id`

func scanAutomation(row pgx.Row) (AutomationRecord, error) {
	var a AutomationRecord
	err := row.Scan(&a.ID, &a.WorkspaceID, &a.Name, &a.Description, &a.Instructions, &a.TargetKind,
		&a.CaptainID, &a.ProjectID, &a.ThreadMode, &a.StandingThreadID,
		&a.RunAsUserID, &a.CreatedByUserID, &a.CreatedByThreadID,
		&a.Enabled, &a.DisabledReason, &a.Approval, &a.Harness, &a.ModelKey, &a.RouteID, &a.MaxRunsPerDay,
		&a.Preflight, &a.NotifyOnFailure, &a.OutcomeID, &a.OutcomeMetric, &a.RequestID,
		&a.CaptainTitle, &a.ProjectName, &a.StandingThreadCode,
		&a.RunAsName, &a.RunAsEmail, &a.CreatedByName,
		&a.CreatedAt, &a.UpdatedAt)
	return a, err
}

// AutomationFilter configures ListAutomations.
type AutomationFilter struct {
	WorkspaceID string
	CaptainID   string
	ProjectID   string
	// Enabled: "" all, "on", "off".
	Enabled string
	Limit   int
}

// CreateAutomation stores an automation and its triggers in one transaction. A RequestID that
// was used before in the workspace returns the existing automation (created=false).
func (d *DB) CreateAutomation(ctx context.Context, a AutomationRow, triggers []AutomationTriggerRow) (AutomationRecord, bool, error) {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.WorkspaceID == "" {
		a.WorkspaceID = DefaultWorkspaceID
	}
	if rid := strings.TrimSpace(a.RequestID); rid != "" {
		if existing, err := d.getAutomationByRequest(ctx, a.WorkspaceID, rid); err == nil {
			return existing, false, nil
		}
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return AutomationRecord{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `
		INSERT INTO automations (id, workspace_id, name, description, instructions, target_kind, captain_id,
			project_id, thread_mode, standing_thread_id, run_as_user_id, created_by_user_id, created_by_thread_id,
			enabled, disabled_reason, approval, harness, model_key, route_id, max_runs_per_day, preflight,
			notify_on_failure, outcome_id, outcome_metric, request_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25)
	`, a.ID, a.WorkspaceID, a.Name, a.Description, a.Instructions, a.TargetKind, nullableString(a.CaptainID),
		nullableString(a.ProjectID), a.ThreadMode, nullableString(a.StandingThreadID), nullableString(a.RunAsUserID),
		nullableString(a.CreatedByUserID), nullableString(a.CreatedByThreadID), a.Enabled, a.DisabledReason,
		a.Approval, a.Harness, a.ModelKey, a.RouteID, a.MaxRunsPerDay, a.Preflight, a.NotifyOnFailure,
		nullableString(a.OutcomeID), a.OutcomeMetric, nullableString(a.RequestID))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.TrimSpace(a.RequestID) != "" {
			_ = tx.Rollback(ctx)
			existing, gErr := d.getAutomationByRequest(ctx, a.WorkspaceID, a.RequestID)
			return existing, false, gErr
		}
		return AutomationRecord{}, false, fmt.Errorf("insert automation: %w", err)
	}
	if err := replaceTriggers(ctx, tx, a.ID, triggers); err != nil {
		return AutomationRecord{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AutomationRecord{}, false, err
	}
	rec, err := d.GetAutomation(ctx, a.WorkspaceID, a.ID)
	return rec, true, err
}

func (d *DB) getAutomationByRequest(ctx context.Context, workspaceID, requestID string) (AutomationRecord, error) {
	rec, err := scanAutomation(d.pool.QueryRow(ctx, automationSelect+` WHERE a.workspace_id = $1 AND a.request_id = $2`, workspaceID, requestID))
	if err != nil {
		return AutomationRecord{}, mapNotFound(err)
	}
	return d.withTriggers(ctx, rec)
}

func replaceTriggers(ctx context.Context, tx pgx.Tx, automationID string, triggers []AutomationTriggerRow) error {
	if _, err := tx.Exec(ctx, `DELETE FROM automation_triggers WHERE automation_id = $1`, automationID); err != nil {
		return fmt.Errorf("clear triggers: %w", err)
	}
	for i, t := range triggers {
		if t.ID == "" {
			t.ID = uuid.NewString()
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO automation_triggers (id, automation_id, kind, cron, timezone, run_at, position, next_fire_at, last_fired_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		`, t.ID, automationID, t.Kind, t.Cron, t.Timezone, t.RunAt, i, t.NextFireAt, t.LastFiredAt); err != nil {
			return fmt.Errorf("insert trigger: %w", err)
		}
	}
	return nil
}

// GetAutomation reads one automation of workspaceID with its triggers.
func (d *DB) GetAutomation(ctx context.Context, workspaceID, id string) (AutomationRecord, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rec, err := scanAutomation(d.pool.QueryRow(ctx, automationSelect+` WHERE a.workspace_id = $1 AND a.id = $2`, workspaceID, strings.TrimSpace(id)))
	if err != nil {
		return AutomationRecord{}, mapNotFound(err)
	}
	return d.withTriggers(ctx, rec)
}

// GetAutomationAnyWorkspace reads an automation by id (the scheduler, which is not a caller).
func (d *DB) GetAutomationAnyWorkspace(ctx context.Context, id string) (AutomationRecord, error) {
	rec, err := scanAutomation(d.pool.QueryRow(ctx, automationSelect+` WHERE a.id = $1`, strings.TrimSpace(id)))
	if err != nil {
		return AutomationRecord{}, mapNotFound(err)
	}
	return d.withTriggers(ctx, rec)
}

// GetAutomationByOutcome reads the check automation of an outcome (TON-169).
func (d *DB) GetAutomationByOutcome(ctx context.Context, outcomeID string) (AutomationRecord, error) {
	rec, err := scanAutomation(d.pool.QueryRow(ctx, automationSelect+` WHERE a.outcome_id = $1`, strings.TrimSpace(outcomeID)))
	if err != nil {
		return AutomationRecord{}, mapNotFound(err)
	}
	return d.withTriggers(ctx, rec)
}

func (d *DB) withTriggers(ctx context.Context, rec AutomationRecord) (AutomationRecord, error) {
	m, err := d.triggersFor(ctx, []string{rec.ID})
	if err != nil {
		return AutomationRecord{}, err
	}
	rec.Triggers = m[rec.ID]
	return rec, nil
}

func (d *DB) triggersFor(ctx context.Context, ids []string) (map[string][]AutomationTriggerRow, error) {
	out := make(map[string][]AutomationTriggerRow, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, automation_id, kind, cron, timezone, run_at, position, next_fire_at, last_fired_at
		FROM automation_triggers WHERE automation_id = ANY($1) ORDER BY automation_id, position, created_at
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("list triggers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var t AutomationTriggerRow
		if err := rows.Scan(&t.ID, &t.AutomationID, &t.Kind, &t.Cron, &t.Timezone, &t.RunAt, &t.Position, &t.NextFireAt, &t.LastFiredAt); err != nil {
			return nil, err
		}
		out[t.AutomationID] = append(out[t.AutomationID], t)
	}
	return out, rows.Err()
}

// ListAutomations lists automations of a workspace, newest first.
func (d *DB) ListAutomations(ctx context.Context, f AutomationFilter) ([]AutomationRecord, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	where := []string{"a.workspace_id = $1"}
	args := []any{f.WorkspaceID}
	if v := strings.TrimSpace(f.CaptainID); v != "" {
		args = append(args, v)
		where = append(where, fmt.Sprintf("a.captain_id = $%d", len(args)))
	}
	if v := strings.TrimSpace(f.ProjectID); v != "" {
		args = append(args, v)
		where = append(where, fmt.Sprintf("a.project_id = $%d", len(args)))
	}
	switch f.Enabled {
	case "on":
		where = append(where, "a.enabled")
	case "off":
		where = append(where, "NOT a.enabled")
	}
	args = append(args, limit)
	rows, err := d.pool.Query(ctx, automationSelect+` WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY a.created_at DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("list automations: %w", err)
	}
	defer rows.Close()
	var out []AutomationRecord
	var ids []string
	for rows.Next() {
		rec, err := scanAutomation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
		ids = append(ids, rec.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	trig, err := d.triggersFor(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Triggers = trig[out[i].ID]
	}
	return out, nil
}

// UpdateAutomation writes every column of a (the caller merged its patch) and, when triggers
// is non-nil, replaces the trigger list.
func (d *DB) UpdateAutomation(ctx context.Context, a AutomationRow, triggers []AutomationTriggerRow) (AutomationRecord, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return AutomationRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var oldEnabled bool
	var oldApproval string
	if err := tx.QueryRow(ctx, `SELECT enabled, approval FROM automations WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		a.WorkspaceID, a.ID).Scan(&oldEnabled, &oldApproval); err != nil {
		return AutomationRecord{}, mapNotFound(err)
	}
	stateChanged := !a.Enabled || oldEnabled != a.Enabled || oldApproval != a.Approval ||
		(a.Approval != "" && a.Approval != string(protocol.AutomationApprovalApproved))
	updatedAtExpr := `NOW()`
	if stateChanged {
		// Advance updated_at strictly past every existing run's created_at so an in-flight run
		// from before a disable / re-enable / unapprove can never re-arm retry_at after commit.
		updatedAtExpr = `GREATEST(clock_timestamp(), COALESCE((SELECT MAX(created_at) FROM automation_runs WHERE automation_id = $2), updated_at) + interval '1 microsecond')`
	}
	tag, err := tx.Exec(ctx, `
		UPDATE automations SET name=$3, description=$4, instructions=$5, target_kind=$6, captain_id=$7,
			project_id=$8, thread_mode=$9, standing_thread_id=$10, run_as_user_id=$11, enabled=$12,
			disabled_reason=$13, approval=$14, harness=$15, model_key=$16, route_id=$17, max_runs_per_day=$18,
			preflight=$19, notify_on_failure=$20, outcome_metric=$21, updated_at=`+updatedAtExpr+`
		WHERE workspace_id=$1 AND id=$2
	`, a.WorkspaceID, a.ID, a.Name, a.Description, a.Instructions, a.TargetKind, nullableString(a.CaptainID),
		nullableString(a.ProjectID), a.ThreadMode, nullableString(a.StandingThreadID), nullableString(a.RunAsUserID),
		a.Enabled, a.DisabledReason, a.Approval, a.Harness, a.ModelKey, a.RouteID, a.MaxRunsPerDay, a.Preflight,
		a.NotifyOnFailure, a.OutcomeMetric)
	if err != nil {
		return AutomationRecord{}, fmt.Errorf("update automation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return AutomationRecord{}, ErrNotFound
	}
	if stateChanged {
		if _, err := tx.Exec(ctx, `UPDATE automation_runs SET retry_at = NULL WHERE automation_id = $1 AND retry_at IS NOT NULL`, a.ID); err != nil {
			return AutomationRecord{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE automation_runs SET status = 'skipped', reason = 'Automation disabled', finished_at = NOW()
			WHERE automation_id = $1 AND trigger_kind = 'retry' AND status = 'queued' AND turn_id IS NULL
		`, a.ID); err != nil {
			return AutomationRecord{}, err
		}
	}
	if triggers != nil {
		if err := replaceTriggers(ctx, tx, a.ID, triggers); err != nil {
			return AutomationRecord{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return AutomationRecord{}, err
	}
	return d.GetAutomation(ctx, a.WorkspaceID, a.ID)
}

// SetAutomationStandingThread records the thread single mode reuses (without bumping updated_at,
// since this is an internal runtime pointer rather than an enable/disable/config edit).
func (d *DB) SetAutomationStandingThread(ctx context.Context, id, threadID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE automations SET standing_thread_id = $2 WHERE id = $1`, id, nullableString(threadID))
	return err
}

// DisableAutomation turns an automation off with a visible reason (the scheduler, when its
// run-as user lost access) and atomically clears any pending retries.
func (d *DB) DisableAutomation(ctx context.Context, id, reason string) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE automations
		SET enabled = FALSE, disabled_reason = $2,
			updated_at = GREATEST(clock_timestamp(), COALESCE((SELECT MAX(created_at) FROM automation_runs WHERE automation_id = $1), updated_at) + interval '1 microsecond')
		WHERE id = $1
	`, id, reason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE automation_runs SET retry_at = NULL WHERE automation_id = $1 AND retry_at IS NOT NULL`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE automation_runs SET status = 'skipped', reason = 'Automation disabled', finished_at = NOW()
		WHERE automation_id = $1 AND trigger_kind = 'retry' AND status = 'queued' AND turn_id IS NULL
	`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteAutomation deletes an automation (triggers, runs and its wake-ups cascade).
func (d *DB) DeleteAutomation(ctx context.Context, workspaceID, id string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM automations WHERE workspace_id = $1 AND id = $2`, workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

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
			AND NOT EXISTS (SELECT 1 FROM turns t WHERE t.id = r.turn_id AND t.status IN ('queued', 'running'))
	`, olderThan)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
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

/* -------------------------------------------------------------------------- */
/* Wake-ups                                                                   */
/* -------------------------------------------------------------------------- */

const wakeupSelect = `SELECT w.id, w.workspace_id, w.thread_id, w.fire_at, w.message, w.source,
	COALESCE(w.automation_id, ''), COALESCE(w.outcome_id, ''), w.metric,
	COALESCE(w.created_by_user_id, ''), COALESCE(w.created_by_thread_id, ''), w.status, w.error,
	COALESCE(w.turn_id, ''), w.created_at, w.fired_at, COALESCE(t.code, ''), COALESCE(t.title, '')
	FROM thread_wakeups w LEFT JOIN threads t ON t.id = w.thread_id`

// WakeupRow is a stored wake-up with its workspace.
type WakeupRow struct {
	protocol.ThreadWakeup
	WorkspaceID string
}

func scanWakeup(row pgx.Row) (WakeupRow, error) {
	var w WakeupRow
	var fireAt, createdAt time.Time
	var firedAt *time.Time
	var source, status string
	err := row.Scan(&w.ID, &w.WorkspaceID, &w.ThreadID, &fireAt, &w.Message, &source,
		&w.AutomationID, &w.OutcomeID, &w.Metric, &w.CreatedByUserID, &w.CreatedByThreadID, &status, &w.Error,
		&w.TurnID, &createdAt, &firedAt, &w.ThreadCode, &w.ThreadTitle)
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
	if w.ID == "" {
		w.ID = uuid.NewString()
	}
	if w.Source == "" {
		w.Source = protocol.WakeupSourceTimer
	}
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at, message, source, automation_id, outcome_id,
			metric, created_by_user_id, created_by_thread_id, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'pending')
	`, w.ID, w.WorkspaceID, w.ThreadID, fireAt.UTC(), w.Message, string(w.Source), nullableString(w.AutomationID),
		nullableString(w.OutcomeID), w.Metric, nullableString(w.CreatedByUserID), nullableString(w.CreatedByThreadID)); err != nil {
		return WakeupRow{}, fmt.Errorf("insert wakeup: %w", err)
	}
	return d.GetWakeup(ctx, w.ID)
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
		UPDATE thread_wakeups SET status = 'pending', claimed_at = NULL
		WHERE status = 'delivering' AND claimed_at < $1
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
	var triggerID string
	var retryAt *time.Time
	var retryCount int
	var srcCreatedAt time.Time
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(trigger_id, ''), retry_at, retry_count, created_at
		FROM automation_runs WHERE id = $1 AND automation_id = $2 FOR UPDATE
	`, sourceRunID, automationID).Scan(&triggerID, &retryAt, &retryCount, &srcCreatedAt); err != nil {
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
			}
			err := tx.QueryRow(ctx, `
				INSERT INTO automation_runs (id, automation_id, workspace_id, trigger_id, trigger_kind, status, reason, folded,
					scheduled_for, retry_count, finished_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
				ON CONFLICT (automation_id, scheduled_for) WHERE scheduled_for IS NOT NULL DO NOTHING
				RETURNING created_at
			`, skipped.ID, skipped.AutomationID, skipped.WorkspaceID, nullableString(skipped.TriggerID),
				skipped.TriggerKind, skipped.Status, skipped.Reason, skipped.Folded,
				skipped.ScheduledFor, skipped.RetryCount, skipped.FinishedAt).Scan(&skipped.CreatedAt)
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
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO automation_runs (id, automation_id, workspace_id, trigger_id, trigger_kind, status, reason, folded,
			scheduled_for, retry_count)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (automation_id, scheduled_for) WHERE scheduled_for IS NOT NULL DO NOTHING
		RETURNING created_at
	`, nextRun.ID, nextRun.AutomationID, nextRun.WorkspaceID, nullableString(nextRun.TriggerID),
		nextRun.TriggerKind, nextRun.Status, nextRun.Reason, nextRun.Folded,
		nextRun.ScheduledFor, nextRun.RetryCount).Scan(&nextRun.CreatedAt)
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
