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

// OutcomeEventInput is one event to append.
type OutcomeEventInput struct {
	Kind    string
	Summary string
	Data    map[string]any
}

// OutcomeUpdate is a partial update of an outcome's goal and lifecycle fields.
type OutcomeUpdate struct {
	Title        *string
	Goal         *string
	Metric       *string
	Unit         *string
	Direction    *string
	Kind         *string
	Baseline     *float64
	Target       *float64
	Cadence      *string
	Proof        *string
	Machine      *string
	MachineLabel *string
	Models       *string
	Status       *protocol.OutcomeStatus
	FlowID       *string
	CheckID      *string
	Report       *protocol.OutcomeReport
	SpendSince   *time.Time
	// Budget changes (approval).
	BudgetOneTime   *float64
	BudgetRecurring *float64
	BudgetPeriod    *string
	BudgetApproved  bool
	Approved        bool // Track goal: approved_by/at
	WarnedNow   bool
	ClearWarned bool
	// AllowedStatuses, when non-empty, requires the outcome's current status (checked atomically
	// under the row lock AND in the UPDATE WHERE clause) to be one of these, else returns ErrConflict.
	AllowedStatuses []protocol.OutcomeStatus
	// BeforeApproval applies it only while no budget is approved, else returns ErrConflict.
	BeforeApproval bool
	// CancelPendingReason, when non-empty, declines pending outcome_requests inside the same tx.
	CancelPendingReason string
	Events              []OutcomeEventInput
}

// UpdateOutcome applies u in one transaction with its events.
func (d *DB) UpdateOutcome(ctx context.Context, outcomeID string, u OutcomeUpdate) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := updateOutcomeTx(ctx, tx, outcomeID, u); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func updateOutcomeTx(ctx context.Context, tx pgx.Tx, outcomeID string, u OutcomeUpdate) error {
	var ws, currentStatus string
	var approved bool
	if err := tx.QueryRow(ctx, `SELECT workspace_id, status, budget_approved_at IS NOT NULL FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).
		Scan(&ws, &currentStatus, &approved); err != nil {
		return mapNotFound(err)
	}
	if u.BeforeApproval && approved {
		return ErrConflict
	}
	if len(u.AllowedStatuses) > 0 {
		allowed := false
		for _, s := range u.AllowedStatuses {
			if string(s) == currentStatus {
				allowed = true
				break
			}
		}
		if !allowed {
			return ErrConflict
		}
	}
	sets := []string{"updated_at = NOW()"}
	args := []any{outcomeID}
	set := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if u.Title != nil {
		t := strings.TrimSpace(*u.Title)
		if t == "" {
			return outcomeInvalid("title can't be empty")
		}
		set("title", t)
	}
	if u.Goal != nil {
		set("goal", strings.TrimSpace(*u.Goal))
	}
	if u.Metric != nil {
		m := strings.TrimSpace(*u.Metric)
		if m == "" {
			return outcomeInvalid("metric can't be empty")
		}
		if len(m) > 200 {
			return outcomeInvalid("metric is too long (200 characters at most)")
		}
		set("metric", m)
	}
	if u.Unit != nil {
		set("unit", strings.TrimSpace(*u.Unit))
	}
	if u.Direction != nil {
		dir := protocol.NormalizeOutcomeDirection(*u.Direction)
		if dir == "" {
			return outcomeInvalid("direction is lower or higher")
		}
		set("direction", dir)
	}
	if u.Kind != nil {
		k := protocol.NormalizeOutcomeKind(*u.Kind)
		if k == "" || k == "invalid" {
			return outcomeInvalid("kind is one_time or ongoing")
		}
		set("goal_kind", k)
	}
	if u.Baseline != nil {
		if err := validNumber(u.Baseline, "baseline"); err != nil {
			return err
		}
		set("baseline", *u.Baseline)
	}
	if u.Target != nil {
		if err := validNumber(u.Target, "target"); err != nil {
			return err
		}
		set("target", *u.Target)
	}
	if u.Cadence != nil {
		c := protocol.NormalizeOutcomeCadence(*u.Cadence)
		if c == "invalid" {
			return outcomeInvalid("cadence is hourly, daily or weekly")
		}
		set("cadence", c)
	}
	if u.Proof != nil {
		p := strings.TrimSpace(*u.Proof)
		if len(p) > 1000 {
			return outcomeInvalid("proof is too long (1000 characters at most)")
		}
		set("proof", p)
	}
	if u.Machine != nil {
		m := strings.TrimSpace(*u.Machine)
		if len(m) > 120 {
			return outcomeInvalid("machine is too long")
		}
		set("machine", m)
	}
	if u.MachineLabel != nil {
		ml := truncateUTF8(strings.TrimSpace(*u.MachineLabel), 160)
		set("machine_label", ml)
	}
	if u.Models != nil {
		md := strings.TrimSpace(*u.Models)
		if len(md) > 200 {
			return outcomeInvalid("models is too long")
		}
		set("models", md)
	}
	if u.FlowID != nil {
		set("flow_id", nullableString(*u.FlowID))
	}
	if u.CheckID != nil {
		set("check_automation_id", nullableString(*u.CheckID))
	}
	if u.Report != nil {
		raw, _ := json.Marshal(u.Report)
		set("report", raw)
	}
	if u.SpendSince != nil {
		set("spend_since", *u.SpendSince)
	}
	if u.BudgetOneTime != nil {
		if err := validAmount(*u.BudgetOneTime); err != nil {
			return err
		}
		set("budget_one_time_usd", *u.BudgetOneTime)
	}
	if u.BudgetRecurring != nil {
		if err := validAmount(*u.BudgetRecurring); err != nil {
			return err
		}
		set("budget_recurring_usd", *u.BudgetRecurring)
	}
	if u.BudgetPeriod != nil {
		p := protocol.NormalizeBudgetPeriod(*u.BudgetPeriod)
		if p == "invalid" {
			return outcomeInvalid("recurring period is weekly or monthly")
		}
		set("budget_period", p)
	}
	actor := issueActorFromContext(ctx)
	now := time.Now().UTC()
	if u.BudgetApproved {
		args = append(args, now)
		sets = append(sets, fmt.Sprintf("budget_approved_at = COALESCE(budget_approved_at, $%d)", len(args)))
	}
	if u.Approved {
		set("approved_by_id", actor.ID)
		set("approved_by_name", actor.Name)
		args = append(args, now)
		n := len(args)
		sets = append(sets, fmt.Sprintf("approved_at = $%d", n), fmt.Sprintf("spend_since = COALESCE(spend_since, $%d)", n))
	}
	if u.WarnedNow {
		sets = append(sets, "budget_warned_at = NOW()")
	}
	if u.ClearWarned {
		sets = append(sets, "budget_warned_at = NULL")
	}
	if u.Status != nil {
		next := *u.Status
		if !protocol.IsValidOutcomeStatus(next) {
			return outcomeInvalid("unknown status %q", next)
		}
		set("status", string(next))
		if protocol.IsClosedOutcome(next) {
			sets = append(sets, "closed_at = COALESCE(closed_at, NOW())")
		} else {
			sets = append(sets, "closed_at = NULL")
		}
	}
	whereSQL := ` WHERE id = $1`
	if len(u.AllowedStatuses) > 0 {
		args = append(args, outcomeStatusStrings(u.AllowedStatuses))
		whereSQL += fmt.Sprintf(` AND status = ANY($%d)`, len(args))
	}
	var updatedID string
	if err := tx.QueryRow(ctx, `UPDATE outcomes SET `+strings.Join(sets, ", ")+whereSQL+` RETURNING id`, args...).Scan(&updatedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return fmt.Errorf("update outcome: %w", err)
	}
	if u.CancelPendingReason != "" {
		if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = $2
			WHERE outcome_id = $1 AND state = 'pending'`, outcomeID, u.CancelPendingReason); err != nil {
			return fmt.Errorf("cancel pending outcome requests: %w", err)
		}
	}
	// Keep any pending unified approval request payload in sync with updated goal/proof/machine/models fields (TON-226).
	if u.Status == nil {
		patch := map[string]any{}
		if u.Metric != nil {
			patch["metric"] = strings.TrimSpace(*u.Metric)
		}
		if u.Unit != nil {
			patch["unit"] = strings.TrimSpace(*u.Unit)
		}
		if u.Direction != nil {
			patch["direction"] = protocol.NormalizeOutcomeDirection(*u.Direction)
		}
		if u.Kind != nil {
			patch["kind"] = protocol.NormalizeOutcomeKind(*u.Kind)
		}
		if u.Baseline != nil {
			patch["baseline"] = *u.Baseline
		}
		if u.Target != nil {
			patch["target"] = *u.Target
		}
		if u.Cadence != nil {
			patch["cadence"] = protocol.NormalizeOutcomeCadence(*u.Cadence)
		}
		if u.Goal != nil {
			patch["summary"] = truncateUTF8(strings.TrimSpace(*u.Goal), 2000)
		}
		if u.Proof != nil {
			patch["proof"] = strings.TrimSpace(*u.Proof)
		}
		if u.Machine != nil {
			patch["machine"] = strings.TrimSpace(*u.Machine)
		}
		if u.MachineLabel != nil {
			patch["machineLabel"] = truncateUTF8(strings.TrimSpace(*u.MachineLabel), 160)
		}
		if u.Models != nil {
			patch["models"] = strings.TrimSpace(*u.Models)
		}
		if len(patch) > 0 {
			rawPatch, _ := json.Marshal(patch)
			if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET payload = payload || $2::jsonb
				WHERE outcome_id = $1 AND kind = 'approve' AND state = 'pending'`, outcomeID, rawPatch); err != nil {
				return fmt.Errorf("sync pending approval payload: %w", err)
			}
		}
	}
	for _, ev := range u.Events {
		if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, actor, ev.Kind, ev.Summary, ev.Data, now); err != nil {
			return err
		}
	}
	return nil
}

// DecideOutcomeTransitionInput configures DecideOutcomeTransition.
type DecideOutcomeTransitionInput struct {
	OutcomeID               string
	AllowedStatuses         []protocol.OutcomeStatus
	RequireUnapprovedBudget bool
	// RequestID pins the decision to a single pending request row (when non-empty).
	RequestID             string
	RequestKinds          []string
	CancelKinds           []string
	RequirePendingRequest bool
	Accept                bool
	Decision              map[string]any
	Update                OutcomeUpdate
	// EvalBaselineAndTarget resolves effective current (latest reading, else inserts baseline
	// reading once) under the outcome row lock and sets Update.Status to met_monitoring when the
	// target is already met (running otherwise).
	EvalBaselineAndTarget bool
}

// DecideOutcomeTransitionResult reports the decided request id and resulting status.
type DecideOutcomeTransitionResult struct {
	RequestID string
	Status    protocol.OutcomeStatus
}

// DecideOutcomeTransition atomically checks the outcome's current status (and optional unapproved
// budget requirement) under a row lock, decides the matching pending request (pinning to RequestID
// when provided), supersedes sibling pending requests in CancelKinds, optionally records the
// baseline reading & evaluates target-met, and applies Update in one transaction.
// Returns ErrConflict when the outcome already transitioned or no matching pending request exists.
func (d *DB) DecideOutcomeTransition(ctx context.Context, in DecideOutcomeTransitionInput) (DecideOutcomeTransitionResult, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return DecideOutcomeTransitionResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ws, status, direction, proof, goalKind string
	var budgetApprovedAt *time.Time
	var baseline, target *float64
	if err := tx.QueryRow(ctx, `SELECT workspace_id, status, budget_approved_at, direction, baseline, target, proof, goal_kind
		FROM outcomes WHERE id = $1 FOR UPDATE`, in.OutcomeID).
		Scan(&ws, &status, &budgetApprovedAt, &direction, &baseline, &target, &proof, &goalKind); err != nil {
		return DecideOutcomeTransitionResult{}, mapNotFound(err)
	}
	allowed := false
	for _, s := range in.AllowedStatuses {
		if string(s) == status {
			allowed = true
			break
		}
	}
	if !allowed || (in.RequireUnapprovedBudget && budgetApprovedAt != nil) {
		return DecideOutcomeTransitionResult{}, ErrConflict
	}

	actor := issueActorFromContext(ctx)
	state := "declined"
	if in.Accept {
		state = "accepted"
	}
	var raw []byte
	if in.Decision != nil {
		raw, _ = json.Marshal(in.Decision)
	}
	decidedID := ""
	if reqID := strings.TrimSpace(in.RequestID); reqID != "" {
		err := tx.QueryRow(ctx, `UPDATE outcome_requests SET state = $4, decision = $5, decided_by_id = $6,
			decided_by_name = $7, decided_at = NOW()
			WHERE id = $1 AND outcome_id = $2 AND kind = ANY($3) AND state = 'pending'
			RETURNING id`, reqID, in.OutcomeID, in.RequestKinds, state, raw, actor.ID, actor.Name).Scan(&decidedID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return DecideOutcomeTransitionResult{}, ErrConflict
			}
			return DecideOutcomeTransitionResult{}, err
		}
	} else {
		for _, kind := range in.RequestKinds {
			var rid string
			err := tx.QueryRow(ctx, `UPDATE outcome_requests SET state = $3, decision = $4, decided_by_id = $5,
				decided_by_name = $6, decided_at = NOW()
				WHERE id = (
					SELECT id FROM outcome_requests
					WHERE outcome_id = $1 AND kind = $2 AND state = 'pending'
					ORDER BY created_at DESC LIMIT 1
				)
				RETURNING id`, in.OutcomeID, kind, state, raw, actor.ID, actor.Name).Scan(&rid)
			if err == nil {
				decidedID = rid
				break
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return DecideOutcomeTransitionResult{}, err
			}
		}
		if decidedID == "" && in.RequirePendingRequest {
			return DecideOutcomeTransitionResult{}, ErrConflict
		}
	}
	if len(in.CancelKinds) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
			WHERE outcome_id = $1 AND state = 'pending' AND kind = ANY($2) AND id <> $3`,
			in.OutcomeID, in.CancelKinds, decidedID); err != nil {
			return DecideOutcomeTransitionResult{}, err
		}
	}
	u := in.Update
	if in.EvalBaselineAndTarget {
		met, err := resolveBaselineAndEvalTargetTx(ctx, tx, in.OutcomeID, ws, direction, baseline, target, proof, actor)
		if err != nil {
			return DecideOutcomeTransitionResult{}, err
		}
		next := protocol.OutcomeRunning
		if met {
			next = protocol.OutcomeMetMonitoring
			u.Events = append(u.Events, OutcomeEventInput{Kind: "met", Data: map[string]any{"kind": goalKind}})
		}
		u.Status = &next
	}
	if err := updateOutcomeTx(ctx, tx, in.OutcomeID, u); err != nil {
		return DecideOutcomeTransitionResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return DecideOutcomeTransitionResult{}, err
	}
	finalStatus := protocol.OutcomeStatus(status)
	if u.Status != nil {
		finalStatus = *u.Status
	}
	return DecideOutcomeTransitionResult{RequestID: decidedID, Status: finalStatus}, nil
}

// TransitionOutcome moves an outcome to `to` only while it is in one of `from` (a compare and set:
// the budget ticker and the turn-finished hook may race). It appends the events and, when
// budgetRequest is set and no budget request is pending, stores that request in the same
// transaction. ok=false (nothing written) when another writer already moved it.
func (d *DB) TransitionOutcome(ctx context.Context, outcomeID string, from []protocol.OutcomeStatus, to protocol.OutcomeStatus,
	clearWarned bool, events []OutcomeEventInput, budgetRequest map[string]any, threadID string) (ok bool, requestID string, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws string
	q := `UPDATE outcomes SET status = $3, updated_at = NOW()`
	if clearWarned {
		q += `, budget_warned_at = NULL`
	}
	q += ` WHERE id = $1 AND status = ANY($2) RETURNING workspace_id`
	if err := tx.QueryRow(ctx, q, outcomeID, outcomeStatusStrings(from), string(to)).Scan(&ws); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", nil
		}
		return false, "", err
	}
	actor := issueActorFromContext(ctx)
	for _, ev := range events {
		if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, actor, ev.Kind, ev.Summary, ev.Data); err != nil {
			return false, "", err
		}
	}
	if budgetRequest != nil {
		// A pending request (the captain's own amount and reason) wins over the automatic one.
		var pending int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM outcome_requests WHERE outcome_id = $1 AND kind = 'budget' AND state = 'pending'`,
			outcomeID).Scan(&pending); err != nil {
			return false, "", err
		}
		if pending == 0 {
			if requestID, err = insertRequestTx(ctx, tx, outcomeID, ws, "budget", budgetRequest, threadID, "", actor); err != nil {
				return false, "", err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, "", err
	}
	return true, requestID, nil
}

// MarkOutcomeBudgetWarned sets the 80% heads-up once (false when another writer already did).
func (d *DB) MarkOutcomeBudgetWarned(ctx context.Context, outcomeID string, data map[string]any) (bool, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws string
	if err := tx.QueryRow(ctx, `UPDATE outcomes SET budget_warned_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND budget_warned_at IS NULL RETURNING workspace_id`, outcomeID).Scan(&ws); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, issueActorFromContext(ctx), "budget_warning", "", data); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// AddOutcomeEvent appends one event.
func (d *DB) AddOutcomeEvent(ctx context.Context, outcomeID, workspaceID string, ev OutcomeEventInput) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := emitOutcomeEventTx(ctx, tx, outcomeID, workspaceID, issueActorFromContext(ctx), ev.Kind, ev.Summary, ev.Data); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func emitOutcomeEventTx(ctx context.Context, tx pgx.Tx, outcomeID, workspaceID string, actor IssueActor, kind, summary string, data map[string]any, at ...time.Time) error {
	var raw []byte
	if len(data) > 0 {
		clean := map[string]any{}
		for k, v := range data {
			switch x := v.(type) {
			case nil:
				continue
			case *float64:
				if x == nil {
					continue
				}
				clean[k] = *x
			default:
				clean[k] = v
			}
		}
		if len(clean) > 0 {
			raw, _ = json.Marshal(clean)
		}
	}
	ts := time.Now().UTC()
	if len(at) > 0 && !at[0].IsZero() {
		ts = at[0].UTC()
	}
	_, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
		actor_name, summary, data, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		uuid.NewString(), outcomeID, workspaceID, kind, string(actor.Kind), actor.ID, actor.Name, summary, raw, ts)
	if err != nil {
		return fmt.Errorf("insert outcome event: %w", err)
	}
	return nil
}
