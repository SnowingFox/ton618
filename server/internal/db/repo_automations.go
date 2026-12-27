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

// Automations and durable wake-ups (TON-168). Validation of cron, timezones, targets and
// permissions lives in internal/automations and the API; these repository files only store rows.

// ErrDuplicateRun is returned by CreateAutomationRun when a run for the same scheduled time
// already exists (another server generation fired it).
var ErrDuplicateRun = errors.New("automation run already recorded for that time")

// ErrIdempotencyConflict is returned by CreateAutomation when a RequestID collides with a row
// belonging to another actor.
var ErrIdempotencyConflict = errors.New("idempotency key was already used for another automation")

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
	// CausedVia is how the person it runs as was signed in when they made, approved or last changed it, the weakest of these.
	CausedVia protocol.SignIn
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
	a.created_at, a.updated_at, a.caused_via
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
		&a.CreatedAt, &a.UpdatedAt, &a.CausedVia)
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

// automationRequestKey namespaces a caller's Idempotency-Key by creating actor (and drafting
// captain thread) so workspace members cannot collide on, leak, or pre-squat each other's keys
// against idx_automations_request (workspace_id, request_id) (TON-280).
func automationRequestKey(a AutomationRow) string {
	rid := strings.TrimSpace(a.RequestID)
	if rid == "" {
		return ""
	}
	actor := strings.TrimSpace(a.CreatedByUserID)
	if actor == "" {
		actor = strings.TrimSpace(a.RunAsUserID)
	}
	th := strings.TrimSpace(a.CreatedByThreadID)
	if actor != "" || th != "" {
		return fmt.Sprintf("v1:%d:%s:%d:%s:%s", len(actor), actor, len(th), th, rid)
	}
	return rid
}

func automationRequestOwnerMatches(existing AutomationRecord, a AutomationRow) bool {
	if existing.CreatedByThreadID != strings.TrimSpace(a.CreatedByThreadID) {
		return false
	}
	if wantCreator := strings.TrimSpace(a.CreatedByUserID); wantCreator != "" {
		return existing.CreatedByUserID == wantCreator
	}
	if wantRunAs := strings.TrimSpace(a.RunAsUserID); wantRunAs != "" {
		return existing.CreatedByUserID == "" && existing.RunAsUserID == wantRunAs
	}
	return existing.CreatedByUserID == ""
}

// CreateAutomation stores an automation and its triggers in one transaction. A RequestID that
// was used before by the same actor in the workspace returns the existing automation (created=false).
func (d *DB) CreateAutomation(ctx context.Context, a AutomationRow, triggers []AutomationTriggerRow) (AutomationRecord, bool, error) {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.WorkspaceID == "" {
		a.WorkspaceID = DefaultWorkspaceID
	}
	rawRID := strings.TrimSpace(a.RequestID)
	scopedRID := automationRequestKey(a)
	if scopedRID != "" {
		if existing, err := d.getAutomationByRequest(ctx, a.WorkspaceID, scopedRID, rawRID, a); err == nil {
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
			notify_on_failure, outcome_id, outcome_metric, request_id, caused_via)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26)
	`, a.ID, a.WorkspaceID, a.Name, a.Description, a.Instructions, a.TargetKind, nullableString(a.CaptainID),
		nullableString(a.ProjectID), a.ThreadMode, nullableString(a.StandingThreadID), nullableString(a.RunAsUserID),
		nullableString(a.CreatedByUserID), nullableString(a.CreatedByThreadID), a.Enabled, a.DisabledReason,
		a.Approval, a.Harness, a.ModelKey, a.RouteID, a.MaxRunsPerDay, a.Preflight, a.NotifyOnFailure,
		nullableString(a.OutcomeID), a.OutcomeMetric, nullableString(scopedRID), string(a.CausedVia))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			(pgErr.ConstraintName == "" || pgErr.ConstraintName == "idx_automations_request") && scopedRID != "" {
			_ = tx.Rollback(ctx)
			existing, gErr := d.getAutomationByRequest(ctx, a.WorkspaceID, scopedRID, rawRID, a)
			if gErr != nil {
				if errors.Is(gErr, ErrNotFound) {
					return AutomationRecord{}, false, ErrIdempotencyConflict
				}
				return AutomationRecord{}, false, gErr
			}
			if !automationRequestOwnerMatches(existing, a) {
				return AutomationRecord{}, false, ErrIdempotencyConflict
			}
			return existing, false, nil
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

func (d *DB) getAutomationByRequest(ctx context.Context, workspaceID, scopedKey, rawKey string, a AutomationRow) (AutomationRecord, error) {
	rec, err := scanAutomation(d.pool.QueryRow(ctx, automationSelect+` WHERE a.workspace_id = $1 AND a.request_id = $2`, workspaceID, scopedKey))
	if err == nil {
		if !automationRequestOwnerMatches(rec, a) {
			return AutomationRecord{}, ErrNotFound
		}
		return d.withTriggers(ctx, rec)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return AutomationRecord{}, err
	}
	// Legacy unscoped rows stored raw request_id: only match when created by the exact same actor.
	if rawKey != "" && rawKey != scopedKey {
		rec, err = scanAutomation(d.pool.QueryRow(ctx, automationSelect+
			` WHERE a.workspace_id = $1 AND a.request_id = $2 AND COALESCE(a.created_by_user_id, '') = $3 AND COALESCE(a.created_by_thread_id, '') = $4`,
			workspaceID, rawKey, strings.TrimSpace(a.CreatedByUserID), strings.TrimSpace(a.CreatedByThreadID)))
		if err == nil {
			if !automationRequestOwnerMatches(rec, a) {
				return AutomationRecord{}, ErrNotFound
			}
			return d.withTriggers(ctx, rec)
		}
	}
	return AutomationRecord{}, mapNotFound(err)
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

// UpdateAutomation writes every column of a (the caller merged its patch) and, when triggers is non-nil, replaces the trigger
// list. read is AutomationRecord.UpdatedAt of what the patch was merged into: when that isn't the stored state any more, it is
// refused with ErrConflict, so that an older copy never brings back what somebody has changed or switched off.
func (d *DB) UpdateAutomation(ctx context.Context, a AutomationRow, read time.Time, triggers []AutomationTriggerRow) (AutomationRecord, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return AutomationRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var oldEnabled bool
	var oldApproval string
	var oldVia protocol.SignIn
	var stored time.Time
	if err := tx.QueryRow(ctx, `SELECT enabled, approval, caused_via, updated_at FROM automations WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		a.WorkspaceID, a.ID).Scan(&oldEnabled, &oldApproval, &oldVia, &stored); err != nil {
		return AutomationRecord{}, mapNotFound(err)
	}
	if !stored.Equal(read) {
		return AutomationRecord{}, ErrConflict
	}
	a.CausedVia = oldVia.Weaker(a.CausedVia) // it only gets weaker, also beside another change
	stateChanged := !a.Enabled || oldEnabled != a.Enabled || oldApproval != a.Approval ||
		(a.Approval != "" && a.Approval != string(protocol.AutomationApprovalApproved))
	updatedAtExpr := `GREATEST(NOW(), updated_at + interval '1 microsecond')` // every change has its own
	if stateChanged {
		// Advance updated_at strictly past every existing run's created_at so an in-flight run
		// from before a disable / re-enable / unapprove can never re-arm retry_at after commit.
		updatedAtExpr = `GREATEST(clock_timestamp(), COALESCE((SELECT MAX(created_at) FROM automation_runs WHERE automation_id = $2), updated_at) + interval '1 microsecond')`
	}
	tag, err := tx.Exec(ctx, `
		UPDATE automations SET name=$3, description=$4, instructions=$5, target_kind=$6, captain_id=$7,
			project_id=$8, thread_mode=$9, standing_thread_id=$10, run_as_user_id=$11, enabled=$12,
			disabled_reason=$13, approval=$14, harness=$15, model_key=$16, route_id=$17, max_runs_per_day=$18,
			preflight=$19, notify_on_failure=$20, outcome_metric=$21, caused_via=$22, updated_at=`+updatedAtExpr+`
		WHERE workspace_id=$1 AND id=$2
	`, a.WorkspaceID, a.ID, a.Name, a.Description, a.Instructions, a.TargetKind, nullableString(a.CaptainID),
		nullableString(a.ProjectID), a.ThreadMode, nullableString(a.StandingThreadID), nullableString(a.RunAsUserID),
		a.Enabled, a.DisabledReason, a.Approval, a.Harness, a.ModelKey, a.RouteID, a.MaxRunsPerDay, a.Preflight,
		a.NotifyOnFailure, a.OutcomeMetric, string(a.CausedVia))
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
