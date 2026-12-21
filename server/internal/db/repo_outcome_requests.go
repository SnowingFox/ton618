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

func insertRequestTx(ctx context.Context, tx pgx.Tx, outcomeID, workspaceID, kind string, payload map[string]any, threadID, turnID string, actor IssueActor) (string, error) {
	// For unapproved outcomes, initial approval/budget/track requests are mutually exclusive:
	// supersede ANY competing pending initial request under the outcome row lock so a migrated or
	// unapproved goal never ends up with two competing pending initial requests.
	supersedeKinds := []string{kind}
	if kind == "approve" || kind == "budget" || kind == "track" {
		var status string
		var budgetApprovedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT status, budget_approved_at FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).
			Scan(&status, &budgetApprovedAt); err != nil {
			return "", mapNotFound(err)
		}
		if budgetApprovedAt == nil || status == string(protocol.OutcomeProposed) ||
			status == string(protocol.OutcomeScoping) || status == string(protocol.OutcomeAwaitingApproval) {
			supersedeKinds = []string{"track", "budget", "approve"}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
		WHERE outcome_id = $1 AND kind = ANY($2) AND state = 'pending'`, outcomeID, supersedeKinds); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(payload)
	id := uuid.NewString()
	_, err := tx.Exec(ctx, `INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, payload, thread_id, turn_id,
		from_kind, from_id, from_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, outcomeID, workspaceID, kind, raw, nullableString(threadID), turnID, string(actor.Kind), actor.ID, actor.Name)
	if err != nil {
		return "", fmt.Errorf("insert outcome request: %w", err)
	}
	return id, nil
}

func (d *DB) listOutcomeRequests(ctx context.Context, outcomeIDs []string, pendingOnly bool) ([]OutcomeRequest, error) {
	q := `SELECT id, outcome_id, kind, state, payload, decision, COALESCE(thread_id, ''), turn_id, from_kind, from_id,
		from_name, decided_by_name, created_at, decided_at FROM outcome_requests WHERE outcome_id = ANY($1)`
	if pendingOnly {
		q += ` AND state = 'pending'`
	}
	q += ` ORDER BY created_at ASC`
	rows, err := d.pool.Query(ctx, q, outcomeIDs)
	if err != nil {
		return nil, fmt.Errorf("load outcome requests: %w", err)
	}
	defer rows.Close()
	var out []OutcomeRequest
	for rows.Next() {
		rq, err := scanOutcomeRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rq)
	}
	return out, rows.Err()
}

func scanOutcomeRequest(row pgx.Row) (OutcomeRequest, error) {
	var rq OutcomeRequest
	var payload, decision []byte
	if err := row.Scan(&rq.ID, &rq.OutcomeID, &rq.Kind, &rq.State, &payload, &decision, &rq.ThreadID, &rq.TurnID,
		&rq.FromKind, &rq.FromID, &rq.FromName, &rq.DecidedByName, &rq.CreatedAt, &rq.DecidedAt); err != nil {
		return OutcomeRequest{}, fmt.Errorf("scan outcome request: %w", err)
	}
	rq.Payload = map[string]any{}
	_ = json.Unmarshal(payload, &rq.Payload)
	if len(decision) > 0 {
		_ = json.Unmarshal(decision, &rq.Decision)
	}
	return rq, nil
}

// GetOutcomeRequest loads one request (any state).
func (d *DB) GetOutcomeRequest(ctx context.Context, id string) (OutcomeRequest, error) {
	row := d.pool.QueryRow(ctx, `SELECT id, outcome_id, kind, state, payload, decision, COALESCE(thread_id, ''), turn_id,
		from_kind, from_id, from_name, decided_by_name, created_at, decided_at FROM outcome_requests WHERE id = $1`, id)
	rq, err := scanOutcomeRequest(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || strings.Contains(err.Error(), "no rows") {
			return OutcomeRequest{}, ErrNotFound
		}
		return OutcomeRequest{}, err
	}
	return rq, nil
}

// ListOutcomeRequests returns every request of an outcome (cards in the transcript show their
// final state too).
func (d *DB) ListOutcomeRequests(ctx context.Context, outcomeID string) ([]OutcomeRequest, error) {
	return d.listOutcomeRequests(ctx, []string{outcomeID}, false)
}

// ListPendingOutcomeRequestsForCaptains returns pending requests of the captains' outcomes
// (BotOverview "Needs you").
func (d *DB) ListPendingOutcomeRequestsForCaptains(ctx context.Context, captainIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(captainIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT o.captain_id, COUNT(*) FROM outcome_requests r JOIN outcomes o ON o.id = r.outcome_id
		WHERE r.state = 'pending' AND o.captain_id = ANY($1) GROUP BY 1`, captainIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// CreateOutcomeRequestOptions configures atomic status validation and an optional status
// transition inside CreateOutcomeRequestWithOptions (under the outcome FOR UPDATE row lock).
type CreateOutcomeRequestOptions struct {
	AllowedStatuses []protocol.OutcomeStatus
	TransitionFrom  protocol.OutcomeStatus
	TransitionTo    protocol.OutcomeStatus
}

// CreateOutcomeRequest stores a pending decision (replacing a pending one of the same kind).
func (d *DB) CreateOutcomeRequest(ctx context.Context, outcomeID, kind string, payload map[string]any, threadID, turnID string, ev *OutcomeEventInput) (OutcomeRequest, error) {
	return d.CreateOutcomeRequestWithOptions(ctx, outcomeID, kind, payload, threadID, turnID, ev, CreateOutcomeRequestOptions{})
}

// CreateOutcomeRequestWithOptions atomically locks the outcome row, verifies AllowedStatuses
// (returning ErrConflict if already closed/transitioned), stores the pending request and event,
// and optionally advances TransitionFrom -> TransitionTo in one transaction (TON-336).
func (d *DB) CreateOutcomeRequestWithOptions(
	ctx context.Context,
	outcomeID, kind string,
	payload map[string]any,
	threadID, turnID string,
	ev *OutcomeEventInput,
	opts CreateOutcomeRequestOptions,
) (OutcomeRequest, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeRequest{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws, status string
	if err := tx.QueryRow(ctx, `SELECT workspace_id, status FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).Scan(&ws, &status); err != nil {
		return OutcomeRequest{}, mapNotFound(err)
	}
	if len(opts.AllowedStatuses) > 0 {
		allowed := false
		for _, s := range opts.AllowedStatuses {
			if string(s) == status {
				allowed = true
				break
			}
		}
		if !allowed {
			return OutcomeRequest{}, ErrConflict
		}
	}
	actor := issueActorFromContext(ctx)
	id, err := insertRequestTx(ctx, tx, outcomeID, ws, kind, payload, threadID, turnID, actor)
	if err != nil {
		return OutcomeRequest{}, err
	}
	if ev != nil {
		if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, actor, ev.Kind, ev.Summary, ev.Data); err != nil {
			return OutcomeRequest{}, err
		}
	}
	if opts.TransitionFrom != "" && opts.TransitionTo != "" && status == string(opts.TransitionFrom) {
		var updatedID string
		if err := tx.QueryRow(ctx, `UPDATE outcomes SET status = $2, updated_at = NOW() WHERE id = $1 AND status = $3 RETURNING id`,
			outcomeID, string(opts.TransitionTo), string(opts.TransitionFrom)).Scan(&updatedID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return OutcomeRequest{}, ErrConflict
			}
			if isUniqueViolation(err) {
				return OutcomeRequest{}, fmt.Errorf("%w: %w", ErrConflict, err)
			}
			return OutcomeRequest{}, err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
			return OutcomeRequest{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return OutcomeRequest{}, err
	}
	return d.GetOutcomeRequest(ctx, id)
}

// DecideOutcomeRequest locks the outcome row, verifies that requestID is still pending with the
// expected kind (returning ErrConflict if already decided, superseded, dismissed, or missing),
// optionally resolves baseline & target-met when approving, and applies u in the same transaction.
func (d *DB) DecideOutcomeRequest(
	ctx context.Context,
	outcomeID, requestID, expectedKind string,
	accept bool,
	decision map[string]any,
	u OutcomeUpdate,
	evalBaselineAndTarget bool,
) (OutcomeRequest, protocol.OutcomeStatus, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeRequest{}, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ws, status, direction, proof, goalKind string
	var baseline, target *float64
	if err := tx.QueryRow(ctx, `SELECT workspace_id, status, direction, baseline, target, proof, goal_kind
		FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).
		Scan(&ws, &status, &direction, &baseline, &target, &proof, &goalKind); err != nil {
		return OutcomeRequest{}, "", mapNotFound(err)
	}
	state := "declined"
	if accept {
		state = "accepted"
	}
	actor := issueActorFromContext(ctx)
	var raw []byte
	if decision != nil {
		raw, _ = json.Marshal(decision)
	}
	var updatedID string
	if err := tx.QueryRow(ctx, `UPDATE outcome_requests SET state = $4, decision = $5, decided_by_id = $6,
		decided_by_name = $7, decided_at = NOW()
		WHERE id = $1 AND outcome_id = $2 AND ($3 = '' OR kind = $3) AND state = 'pending'
		RETURNING id`,
		requestID, outcomeID, expectedKind, state, raw, actor.ID, actor.Name).Scan(&updatedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OutcomeRequest{}, "", ErrConflict
		}
		return OutcomeRequest{}, "", err
	}
	if accept && evalBaselineAndTarget && u.Status != nil &&
		(*u.Status == protocol.OutcomeRunning || *u.Status == protocol.OutcomeMetMonitoring) {
		met, err := resolveBaselineAndEvalTargetTx(ctx, tx, outcomeID, ws, direction, baseline, target, proof, actor)
		if err != nil {
			return OutcomeRequest{}, "", err
		}
		next := protocol.OutcomeRunning
		if met {
			next = protocol.OutcomeMetMonitoring
			if protocol.OutcomeStatus(status) != protocol.OutcomeMetMonitoring {
				u.Events = append(u.Events, OutcomeEventInput{Kind: "met", Data: map[string]any{"kind": goalKind}})
			}
		}
		u.Status = &next
	}
	if err := updateOutcomeTx(ctx, tx, outcomeID, u); err != nil {
		return OutcomeRequest{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return OutcomeRequest{}, "", err
	}
	finalStatus := protocol.OutcomeStatus(status)
	if u.Status != nil {
		finalStatus = *u.Status
	}
	rq, err := d.GetOutcomeRequest(ctx, requestID)
	return rq, finalStatus, err
}

// FillOutcomeRequest replaces a pending request's payload (the captain writing the acceptance
// report into the completion card the server posted at the target, TON-179). threadID/turnID
// place the card when it had no turn yet ("" keeps the current placement). ErrNotFound when it is
// no longer pending.
func (d *DB) FillOutcomeRequest(ctx context.Context, requestID string, payload map[string]any, threadID, turnID string, ev *OutcomeEventInput) (OutcomeRequest, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeRequest{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	raw, _ := json.Marshal(payload)
	var outcomeID, ws string
	if err := tx.QueryRow(ctx, `UPDATE outcome_requests SET payload = $2,
			thread_id = CASE WHEN $3 = '' THEN thread_id ELSE $3 END,
			turn_id = CASE WHEN $4 = '' THEN turn_id ELSE $4 END
		WHERE id = $1 AND state = 'pending' RETURNING outcome_id, workspace_id`,
		requestID, raw, threadID, turnID).Scan(&outcomeID, &ws); err != nil {
		return OutcomeRequest{}, mapNotFound(err)
	}
	if ev != nil {
		if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, issueActorFromContext(ctx), ev.Kind, ev.Summary, ev.Data); err != nil {
			return OutcomeRequest{}, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
		return OutcomeRequest{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OutcomeRequest{}, err
	}
	return d.GetOutcomeRequest(ctx, requestID)
}

// PostOutcomeCompletionCard stores the completion card of a one-time outcome at its target
// (TON-179): a pending "complete" request the captain fills with its acceptance report. Written
// only while the outcome is a one-time goal in met_monitoring, no completion card is pending, and
// no person chose "Keep monitoring" on an earlier one (the captain can still propose with
// `ton outcomes complete`). created=false when nothing was written. The outcome row is locked, so
// concurrent readings post one card.
func (d *DB) PostOutcomeCompletionCard(ctx context.Context, outcomeID string, payload map[string]any, threadID, turnID string) (OutcomeRequest, bool, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeRequest{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws, status, kind string
	if err := tx.QueryRow(ctx, `SELECT workspace_id, status, goal_kind FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).
		Scan(&ws, &status, &kind); err != nil {
		return OutcomeRequest{}, false, mapNotFound(err)
	}
	if protocol.OutcomeStatus(status) != protocol.OutcomeMetMonitoring || protocol.IsOngoingOutcome(kind) {
		return OutcomeRequest{}, false, nil
	}
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM outcome_requests WHERE outcome_id = $1 AND kind = 'complete'
		AND (state = 'pending' OR (state = 'declined' AND decision->>'keep' = 'true')))`, outcomeID).Scan(&blocked); err != nil {
		return OutcomeRequest{}, false, err
	}
	if blocked {
		return OutcomeRequest{}, false, nil
	}
	id, err := insertRequestTx(ctx, tx, outcomeID, ws, "complete", payload, threadID, turnID, issueActorFromContext(ctx))
	if err != nil {
		return OutcomeRequest{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
		return OutcomeRequest{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OutcomeRequest{}, false, err
	}
	rq, err := d.GetOutcomeRequest(ctx, id)
	return rq, err == nil, err
}

// WithdrawAutoBudgetRequest resolves a pending AUTOMATIC budget request as "withdrawn" (its
// reason is gone: spend fell back under the total) with an Activity line. A captain-made request
// is never touched (payload.auto must be true). ok=false when nothing was withdrawn.
func (d *DB) WithdrawAutoBudgetRequest(ctx context.Context, outcomeID, requestID, why string) (bool, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws string
	if err := tx.QueryRow(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'withdrawn',
			decision = jsonb_build_object('withdrawn', true, 'reason', $3::text)
		WHERE id = $1 AND outcome_id = $2 AND kind = 'budget' AND state = 'pending' AND (payload->>'auto') = 'true'
		RETURNING workspace_id`, requestID, outcomeID, why).Scan(&ws); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, issueActorFromContext(ctx), "budget_withdrawn", "Budget request withdrawn: "+why, nil); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// CancelPendingOutcomeRequests declines every pending request (stop / complete / dismiss).
func (d *DB) CancelPendingOutcomeRequests(ctx context.Context, outcomeID, reason string) error {
	_, err := d.pool.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = $2
		WHERE outcome_id = $1 AND state = 'pending'`, outcomeID, reason)
	return err
}
