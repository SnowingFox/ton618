package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// loadOutcomeBudgetHistory loads chronological budget_approved events for outcomeIDs in one query.
func (d *DB) loadOutcomeBudgetHistory(ctx context.Context, outcomeIDs []string) (map[string][]OutcomeBudgetChange, error) {
	out := make(map[string][]OutcomeBudgetChange, len(outcomeIDs))
	if len(outcomeIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT outcome_id, created_at, data
		FROM outcome_events
		WHERE outcome_id = ANY($1) AND kind = 'budget_approved'
		ORDER BY outcome_id, created_at ASC, id ASC`, outcomeIDs)
	if err != nil {
		return nil, fmt.Errorf("load outcome budget history: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var oid string
		var at time.Time
		var raw []byte
		if err := rows.Scan(&oid, &at, &raw); err != nil {
			return nil, err
		}
		ch := OutcomeBudgetChange{EffectiveAt: at.UTC()}
		if len(raw) > 0 {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				ch.OneTimeDeltaUSD, _ = m["oneTimeUsd"].(float64)
				ch.RecurringUSD, _ = m["recurringUsd"].(float64)
				if p, ok := m["recurringPeriod"].(string); ok {
					ch.RecurringPeriod = protocol.NormalizeBudgetPeriod(p)
					if ch.RecurringPeriod == "invalid" {
						ch.RecurringPeriod = ""
					}
				}
			}
		}
		out[oid] = append(out[oid], ch)
	}
	return out, rows.Err()
}

// OpenOutcomesForSpendCheck lists outcomes the budget loop watches in every workspace: running
// ones with an approved budget, and budget-paused ones (a new cycle may resume them). Uses a lean
// batched query set (no readings history or full flow hydration) to avoid N+1 load (TON-282).
func (d *DB) OpenOutcomesForSpendCheck(ctx context.Context) ([]OutcomeState, error) {
	return d.loadOutcomesForSpendCheck(ctx,
		`WHERE status IN ('running', 'met_monitoring', 'paused_budget') AND budget_approved_at IS NOT NULL`)
}

// GetOutcomeForSpendCheck loads one outcome with only the fields needed for budget/spend checks.
func (d *DB) GetOutcomeForSpendCheck(ctx context.Context, outcomeID string) (OutcomeState, error) {
	list, err := d.loadOutcomesForSpendCheck(ctx, `WHERE id = $1`, strings.TrimSpace(outcomeID))
	if err != nil {
		return OutcomeState{}, err
	}
	if len(list) == 0 {
		return OutcomeState{}, ErrNotFound
	}
	return list[0], nil
}

// GetOpenOutcomeForCaptainSpendCheck loads the captain's open outcome with lean spend-check fields.
func (d *DB) GetOpenOutcomeForCaptainSpendCheck(ctx context.Context, captainID string) (OutcomeState, error) {
	list, err := d.loadOutcomesForSpendCheck(ctx,
		`WHERE captain_id = $1 AND status = ANY($2) ORDER BY updated_at DESC LIMIT 1`,
		strings.TrimSpace(captainID), outcomeStatusStrings(protocol.OpenOutcomeStatuses))
	if err != nil {
		return OutcomeState{}, err
	}
	if len(list) == 0 {
		return OutcomeState{}, ErrNotFound
	}
	return list[0], nil
}

// GetNonClosedOutcomeForCaptainByRef loads a non-closed outcome of captainID by id or code (OC-n)
// with lean spend-check fields (includes proposed outcomes for crew gate checks).
func (d *DB) GetNonClosedOutcomeForCaptainByRef(ctx context.Context, captainID, ref string) (OutcomeState, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return OutcomeState{}, ErrNotFound
	}
	list, err := d.loadOutcomesForSpendCheck(ctx,
		`WHERE captain_id = $1 AND status NOT IN ('completed', 'stopped', 'dismissed')
			AND (id = $2 OR UPPER(code) = UPPER($2))
		ORDER BY updated_at DESC LIMIT 1`,
		strings.TrimSpace(captainID), ref)
	if err != nil {
		return OutcomeState{}, err
	}
	if len(list) == 0 {
		return OutcomeState{}, ErrNotFound
	}
	return list[0], nil
}

// GetNonClosedOutcomeForCaptainByFlow loads a non-closed outcome of captainID bound to flowID
// with lean spend-check fields.
func (d *DB) GetNonClosedOutcomeForCaptainByFlow(ctx context.Context, captainID, flowID string) (OutcomeState, error) {
	flowID = strings.TrimSpace(flowID)
	if flowID == "" {
		return OutcomeState{}, ErrNotFound
	}
	list, err := d.loadOutcomesForSpendCheck(ctx,
		`WHERE captain_id = $1 AND flow_id = $2 AND status NOT IN ('completed', 'stopped', 'dismissed')
		ORDER BY updated_at DESC LIMIT 1`,
		strings.TrimSpace(captainID), flowID)
	if err != nil {
		return OutcomeState{}, err
	}
	if len(list) == 0 {
		return OutcomeState{}, ErrNotFound
	}
	return list[0], nil
}

// GetNonClosedOutcomeForCaptainByIssue loads a non-closed outcome of captainID whose plan flow has
// a step linked to issueID, with lean spend-check fields.
func (d *DB) GetNonClosedOutcomeForCaptainByIssue(ctx context.Context, captainID, issueID string) (OutcomeState, error) {
	issueID = strings.TrimSpace(issueID)
	if issueID == "" {
		return OutcomeState{}, ErrNotFound
	}
	list, err := d.loadOutcomesForSpendCheck(ctx,
		`WHERE captain_id = $1 AND status NOT IN ('completed', 'stopped', 'dismissed')
			AND flow_id IS NOT NULL
			AND EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = outcomes.flow_id AND s.issue_id = $2)
		ORDER BY updated_at DESC LIMIT 1`,
		strings.TrimSpace(captainID), issueID)
	if err != nil {
		return OutcomeState{}, err
	}
	if len(list) == 0 {
		return OutcomeState{}, ErrNotFound
	}
	return list[0], nil
}

func (d *DB) loadOutcomesForSpendCheck(ctx context.Context, filterSQL string, args ...any) ([]OutcomeState, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, captain_id, code, metric, unit, direction, goal_kind, target, status,
			COALESCE(flow_id, ''), budget_one_time_usd, budget_recurring_usd, budget_period,
			budget_approved_at, spend_since, budget_warned_at
		FROM outcomes `+filterSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("spend-check outcomes: %w", err)
	}
	var out []OutcomeState
	var ids []string
	var approvedIDs []string
	byID := map[string]int{}
	for rows.Next() {
		var st OutcomeState
		var status string
		var oneTime, rec float64
		var period string
		if err := rows.Scan(&st.Outcome.ID, &st.Outcome.WorkspaceID, &st.Outcome.CaptainID, &st.Outcome.Code,
			&st.Outcome.Metric, &st.Outcome.Unit, &st.Outcome.Direction, &st.Outcome.Kind, &st.Outcome.Target,
			&status, &st.FlowID, &oneTime, &rec, &period, &st.BudgetApprovedAt, &st.SpendSince, &st.BudgetWarnedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan spend-check outcome: %w", err)
		}
		st.Outcome.Status = protocol.OutcomeStatus(status)
		st.Outcome.Budget = protocol.OutcomeBudget{
			OneTimeUSD:      oneTime,
			RecurringUSD:    rec,
			RecurringPeriod: period,
			Approved:        st.BudgetApprovedAt != nil,
		}
		st.Outcome.Tasks = []protocol.OutcomeTask{}
		st.Outcome.Readings = []protocol.OutcomeReading{}
		st.Outcome.Links = []protocol.OutcomeLink{}
		byID[st.Outcome.ID] = len(out)
		ids = append(ids, st.Outcome.ID)
		if st.BudgetApprovedAt != nil {
			approvedIDs = append(approvedIDs, st.Outcome.ID)
		}
		out = append(out, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}

	// 1. Latest reading per outcome (DISTINCT ON: at most 1 row per outcome, never 20,000).
	mrows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (outcome_id) outcome_id, value
		FROM outcome_measurements
		WHERE outcome_id = ANY($1)
		ORDER BY outcome_id, measured_at DESC, created_at DESC`, ids)
	if err != nil {
		return nil, fmt.Errorf("spend-check latest readings: %w", err)
	}
	for mrows.Next() {
		var oid string
		var val float64
		if err := mrows.Scan(&oid, &val); err != nil {
			mrows.Close()
			return nil, err
		}
		if idx, ok := byID[oid]; ok {
			v := val
			out[idx].Outcome.Current = &v
		}
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return nil, err
	}

	// 2. Spend thread IDs across direct outcome_links, plan flow_steps, and flow_step issue assignees.
	trows, err := d.pool.Query(ctx, `
		SELECT outcome_id, thread_id FROM (
			SELECT l.outcome_id, l.thread_id
			FROM outcome_links l
			WHERE l.outcome_id = ANY($1) AND l.thread_id IS NOT NULL
			UNION
			SELECT o.id AS outcome_id, s.thread_id
			FROM outcomes o
			JOIN flow_steps s ON s.flow_id = o.flow_id
			WHERE o.id = ANY($1) AND s.thread_id IS NOT NULL
			UNION
			SELECT o.id AS outcome_id, i.assigned_thread_id AS thread_id
			FROM outcomes o
			JOIN flow_steps s ON s.flow_id = o.flow_id
			JOIN issues i ON i.id = s.issue_id
			WHERE o.id = ANY($1) AND i.assigned_thread_id IS NOT NULL
		) t`, ids)
	if err != nil {
		return nil, fmt.Errorf("spend-check linked threads: %w", err)
	}
	for trows.Next() {
		var oid, tid string
		if err := trows.Scan(&oid, &tid); err != nil {
			trows.Close()
			return nil, err
		}
		if idx, ok := byID[oid]; ok && tid != "" {
			out[idx].Outcome.Links = append(out[idx].Outcome.Links, protocol.OutcomeLink{Kind: "thread", ID: tid})
		}
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return nil, err
	}

	// 3. Pending budget requests only.
	rrows, err := d.pool.Query(ctx, `
		SELECT id, outcome_id, payload, COALESCE(thread_id, ''), turn_id, from_name, created_at
		FROM outcome_requests
		WHERE outcome_id = ANY($1) AND kind = 'budget' AND state = 'pending'
		ORDER BY created_at ASC`, ids)
	if err != nil {
		return nil, fmt.Errorf("spend-check pending budget requests: %w", err)
	}
	for rrows.Next() {
		var rid, oid, tid, turnID, fromName string
		var raw []byte
		var createdAt time.Time
		if err := rrows.Scan(&rid, &oid, &raw, &tid, &turnID, &fromName, &createdAt); err != nil {
			rrows.Close()
			return nil, err
		}
		idx, ok := byID[oid]
		if !ok {
			continue
		}
		br := &protocol.OutcomeBudgetRequest{
			ID: rid, RequestedByName: fromName, RequestedAt: formatTS(createdAt),
			ThreadID: tid, TurnID: turnID,
		}
		if len(raw) > 0 {
			var payload map[string]any
			if json.Unmarshal(raw, &payload) == nil {
				br.OneTimeUSD, _ = payload["oneTimeUsd"].(float64)
				br.RecurringUSD, _ = payload["recurringUsd"].(float64)
				br.RecurringPeriod, _ = payload["recurringPeriod"].(string)
				br.Reason, _ = payload["reason"].(string)
				br.Auto, _ = payload["auto"].(bool)
			}
		}
		out[idx].Outcome.Budget.PendingRequest = br
	}
	rrows.Close()
	if err := rrows.Err(); err != nil {
		return nil, err
	}

	// 4. Budget approval rate history (batched for approved outcomes).
	if len(approvedIDs) > 0 {
		hist, err := d.loadOutcomeBudgetHistory(ctx, approvedIDs)
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].BudgetHistory = hist[out[i].Outcome.ID]
		}
	}
	return out, nil
}
