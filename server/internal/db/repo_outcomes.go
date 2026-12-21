package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Outcomes (TON-169): a captain's measurable goal. The task plan is a flow (outcomes.flow_id);
// spend is the estimated cost of turns in the outcome's threads since tracking started, computed
// by the API layer from ThreadUsageSummaries-style pricing (OutcomeSpendThreads + OutcomeSpend).

// OutcomeValidationError is a client error (400).
type OutcomeValidationError struct{ Msg string }

func (e *OutcomeValidationError) Error() string { return e.Msg }

func outcomeInvalid(format string, args ...any) error {
	return &OutcomeValidationError{Msg: fmt.Sprintf(format, args...)}
}

// IsOutcomeValidationError reports whether err is an OutcomeValidationError.
func IsOutcomeValidationError(err error) bool {
	var v *OutcomeValidationError
	return errors.As(err, &v)
}

// MaxOutcomeReadings bounds one outcome's history (hourly checks for ~2 years).
const MaxOutcomeReadings = 20000

// MaxOutcomeEvents is how many of the newest events a detail returns.
const MaxOutcomeEvents = 2000

// OutcomeFilter selects outcomes for ListOutcomes.
type OutcomeFilter struct {
	WorkspaceID string
	CaptainID   string
	// Status: "" / all (everything but dismissed), open, closed, or one status.
	Status string
	// Statuses, when non-empty, filters to this exact set of statuses (overrides Status).
	Statuses []protocol.OutcomeStatus
	// CreatedByID / NotCreatedByID: "Started by you" / "by others".
	CreatedByID    string
	NotCreatedByID string
	// HasKickoffFilter matches outcomes linked to a specific chat command turn (and optional steer).
	HasKickoffFilter bool
	KickoffTurnID    string
	KickoffSteerID   string
	Limit            int
}

// NewOutcome is what CreateOutcome stores.
type NewOutcome struct {
	WorkspaceID string
	CaptainID   string
	Title       string
	Goal        string
	Metric      string
	Unit        string
	Direction   string
	// Kind: one_time (default) | ongoing (TON-179).
	Kind     string
	Baseline *float64
	Target   *float64
	Cadence  string
	Status   protocol.OutcomeStatus
	// Suggested budget, stored on the unified approval card (TON-226).
	SuggestOneTime   float64
	SuggestRecurring float64
	SuggestPeriod    string
	BudgetTiers      []protocol.OutcomeBudgetTier
	Machine          string
	MachineLabel     string
	Models           string
	Proof            string
	Summary          string
	// Card placement.
	ThreadID string
	TurnID   string
	// Kickoff: the person's "new outcome" message on the captain thread (TON-176), if any.
	Kickoff *OutcomeKickoff
	// KickoffSource binds kickoff lookup strictly to the calling turn (and optional steer) that
	// issued the `/outcomes new` command, never scanning older turns by recency (TON-336).
	KickoffSource *OutcomeKickoffSource
	// IdempotentKickoff, when true and a resolved kickoff source is already claimed by a live
	// (non-dismissed) outcome on this captain, returns that existing outcome instead of creating a
	// second one.
	IdempotentKickoff bool
}

// OutcomeKickoffSource identifies the exact captain turn (and optional steer) that issued a
// `/outcomes new` command.
type OutcomeKickoffSource struct {
	TurnID  string
	SteerID string
}

// OutcomeKickoff is a person's "new outcome" command message: a turn, or a steer inside one.
type OutcomeKickoff struct {
	ThreadID string
	TurnID   string
	SteerID  string
	At       time.Time
}

// OutcomeRequest is a decision waiting on (or taken by) the owner.
type OutcomeRequest struct {
	ID            string
	OutcomeID     string
	Kind          string // track | budget | complete
	State         string // pending | accepted | declined
	Payload       map[string]any
	Decision      map[string]any
	ThreadID      string
	TurnID        string
	FromKind      string
	FromID        string
	FromName      string
	DecidedByName string
	CreatedAt     time.Time
	DecidedAt     *time.Time
}

// OutcomeBudgetChange is one approved budget snapshot in chronological order (from outcome_events).
// Used to compute recurring cycle allowances effective-from each approval without retroactively
// crediting earlier cycles (TON-288).
type OutcomeBudgetChange struct {
	EffectiveAt     time.Time
	OneTimeDeltaUSD float64
	RecurringUSD    float64
	RecurringPeriod string
}

type outcomeRow struct {
	o                 protocol.Outcome
	flowID            string
	oneTime, rec      float64
	period            string
	budgetApprovedAt  *time.Time
	spendSince        *time.Time
	budgetWarnedAt    *time.Time
	budgetHistory     []OutcomeBudgetChange
	report            []byte
	captainAvatar     []byte
	captainCode       string
	captainTitle      string
	captainStatus     string
	createdByKind     string
	closedAt          *time.Time
	approvedAt        *time.Time
	createdAt         time.Time
	updatedAt         time.Time
	checkAutomationID *string
}

const outcomeCols = `o.id, o.workspace_id, o.captain_id, o.code, o.title, o.goal, o.metric, o.unit, o.direction,
	o.baseline, o.target, o.status, o.cadence, o.check_automation_id, COALESCE(o.flow_id, ''),
	o.budget_one_time_usd, o.budget_recurring_usd, o.budget_period, o.budget_approved_at, o.spend_since,
	o.budget_warned_at, o.report, o.created_by_kind, o.created_by_id, o.created_by_name,
	o.approved_by_name, o.approved_at, o.created_at, o.updated_at, o.closed_at,
	COALESCE(c.code, ''), COALESCE(c.title, ''), c.captain_avatar, COALESCE(c.status, ''),
	o.kickoff_thread_id, o.kickoff_turn_id, o.kickoff_steer_id, o.goal_kind,
	o.proof, o.machine, o.machine_label, o.models`

const outcomeFrom = `FROM outcomes o LEFT JOIN threads c ON c.id = o.captain_id`

func scanOutcomeRow(row pgx.Row) (*outcomeRow, error) {
	r := &outcomeRow{}
	var status string
	err := row.Scan(&r.o.ID, &r.o.WorkspaceID, &r.o.CaptainID, &r.o.Code, &r.o.Title, &r.o.Goal, &r.o.Metric,
		&r.o.Unit, &r.o.Direction, &r.o.Baseline, &r.o.Target, &status, &r.o.Cadence, &r.checkAutomationID,
		&r.flowID, &r.oneTime, &r.rec, &r.period, &r.budgetApprovedAt, &r.spendSince, &r.budgetWarnedAt,
		&r.report, &r.createdByKind, &r.o.CreatedByID, &r.o.CreatedByName, &r.o.ApprovedByName, &r.approvedAt,
		&r.createdAt, &r.updatedAt, &r.closedAt, &r.captainCode, &r.captainTitle, &r.captainAvatar, &r.captainStatus,
		&r.o.KickoffThreadID, &r.o.KickoffTurnID, &r.o.KickoffSteerID, &r.o.Kind,
		&r.o.Proof, &r.o.Machine, &r.o.MachineLabel, &r.o.Models)
	if err != nil {
		return nil, err
	}
	r.o.Status = protocol.OutcomeStatus(status)
	r.o.CheckAutomationID = derefString(r.checkAutomationID)
	r.o.CreatedByKind = protocol.IssueActorKind(r.createdByKind)
	r.o.CreatedAt = formatTS(r.createdAt)
	r.o.UpdatedAt = formatTS(r.updatedAt)
	if r.closedAt != nil {
		r.o.ClosedAt = formatTS(*r.closedAt)
	}
	if r.approvedAt != nil {
		r.o.ApprovedAt = formatTS(*r.approvedAt)
	}
	ref := &protocol.OutcomeCaptainRef{ID: r.o.CaptainID, Code: r.captainCode, Title: r.captainTitle, Status: r.captainStatus}
	if len(r.captainAvatar) > 0 && string(r.captainAvatar) != "null" {
		var av protocol.CaptainAvatar
		if json.Unmarshal(r.captainAvatar, &av) == nil && av.Value != "" {
			ref.Avatar = &av
		}
	}
	r.o.Captain = ref
	if len(r.report) > 0 && string(r.report) != "null" {
		var rep protocol.OutcomeReport
		if json.Unmarshal(r.report, &rep) == nil {
			r.o.Report = &rep
		}
	}
	r.o.Budget = protocol.OutcomeBudget{
		OneTimeUSD:      r.oneTime,
		RecurringUSD:    r.rec,
		RecurringPeriod: r.period,
		Approved:        r.budgetApprovedAt != nil,
	}
	r.o.Tasks = []protocol.OutcomeTask{}
	r.o.Readings = []protocol.OutcomeReading{}
	r.o.Links = []protocol.OutcomeLink{}
	return r, nil
}

// OutcomeState is the raw stored state the API needs for budget math and permissions.
type OutcomeState struct {
	Outcome          protocol.Outcome
	FlowID           string
	BudgetApprovedAt *time.Time
	SpendSince       *time.Time
	BudgetWarnedAt   *time.Time
	BudgetHistory    []OutcomeBudgetChange
}

func (r *outcomeRow) state() OutcomeState {
	return OutcomeState{
		Outcome: r.o, FlowID: r.flowID, BudgetApprovedAt: r.budgetApprovedAt,
		SpendSince: r.spendSince, BudgetWarnedAt: r.budgetWarnedAt, BudgetHistory: r.budgetHistory,
	}
}

// ListOutcomes returns outcomes, newest activity first, hydrated with recent readings, tasks,
// links and pending requests. Budget spend is filled by the caller (it needs pricing).
func (d *DB) ListOutcomes(ctx context.Context, f OutcomeFilter) ([]OutcomeState, error) {
	where := []string{"o.workspace_id = $1"}
	args := []any{f.WorkspaceID}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.CaptainID != "" {
		add("o.captain_id = $%d", f.CaptainID)
	}
	uncapped := false
	if len(f.Statuses) > 0 {
		add("o.status = ANY($%d)", outcomeStatusStrings(f.Statuses))
		uncapped = true
	} else {
		switch s := strings.TrimSpace(f.Status); s {
		case "", "all":
			where = append(where, "o.status <> 'dismissed'")
		case "open":
			add("o.status = ANY($%d)", outcomeStatusStrings(protocol.OpenOutcomeStatuses))
			uncapped = true
		case "active":
			statuses := append([]protocol.OutcomeStatus{protocol.OutcomeProposed}, protocol.OpenOutcomeStatuses...)
			add("o.status = ANY($%d)", outcomeStatusStrings(statuses))
			uncapped = true
		case "closed":
			where = append(where, "o.status IN ('completed', 'stopped')")
		case "any":
		default:
			add("o.status = $%d", s)
		}
	}
	if f.CreatedByID != "" {
		add("o.created_by_id = $%d", f.CreatedByID)
	}
	if f.NotCreatedByID != "" {
		add("o.created_by_id <> $%d", f.NotCreatedByID)
	}
	if f.HasKickoffFilter {
		add("o.kickoff_turn_id = $%d", f.KickoffTurnID)
		add("o.kickoff_steer_id = $%d", f.KickoffSteerID)
	}
	limitSQL := ""
	if uncapped {
		if f.Limit > 0 {
			limit := f.Limit
			if limit > 2000 {
				limit = 2000
			}
			limitSQL = fmt.Sprintf(` LIMIT %d`, limit)
		}
	} else {
		limit := f.Limit
		if limit <= 0 || limit > 200 {
			limit = 100
		}
		limitSQL = fmt.Sprintf(` LIMIT %d`, limit)
	}
	orderSQL := ` ORDER BY CASE
		WHEN o.status IN ('proposed', 'awaiting_approval', 'paused_budget')
			OR EXISTS (SELECT 1 FROM outcome_requests r WHERE r.outcome_id = o.id AND r.state = 'pending')
			THEN 0
		WHEN o.status IN ('scoping', 'running', 'met_monitoring', 'paused')
			THEN 1
		ELSE 2
	END ASC, o.updated_at DESC`
	q := `SELECT ` + outcomeCols + ` ` + outcomeFrom + ` WHERE ` + strings.Join(where, " AND ") + orderSQL + limitSQL
	rows, err := d.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list outcomes: %w", err)
	}
	var out []*outcomeRow
	for rows.Next() {
		r, err := scanOutcomeRow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan outcome: %w", err)
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.hydrateOutcomes(ctx, out, 2000); err != nil {
		return nil, err
	}
	res := make([]OutcomeState, len(out))
	for i, r := range out {
		res[i] = r.state()
	}
	return res, nil
}

func outcomeStatusStrings(list []protocol.OutcomeStatus) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = string(s)
	}
	return out
}

// GetOutcome loads one outcome by id or code (OC-n), hydrated with every reading.
func (d *DB) GetOutcome(ctx context.Context, workspaceID, ref string) (OutcomeState, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return OutcomeState{}, ErrNotFound
	}
	row := d.pool.QueryRow(ctx, `SELECT `+outcomeCols+` `+outcomeFrom+`
		WHERE o.workspace_id = $1 AND (o.id = $2 OR UPPER(o.code) = UPPER($2))`, workspaceID, ref)
	r, err := scanOutcomeRow(row)
	if err != nil {
		return OutcomeState{}, mapNotFound(err)
	}
	if err := d.hydrateOutcomes(ctx, []*outcomeRow{r}, 0); err != nil {
		return OutcomeState{}, err
	}
	return r.state(), nil
}

// ListOpenOutcomesForCaptain returns every open outcome owned by the captain, newest activity first.
func (d *DB) ListOpenOutcomesForCaptain(ctx context.Context, captainID string) ([]OutcomeState, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+outcomeCols+` `+outcomeFrom+`
		WHERE o.captain_id = $1 AND o.status = ANY($2)
		ORDER BY o.updated_at DESC`, strings.TrimSpace(captainID), outcomeStatusStrings(protocol.OpenOutcomeStatuses))
	if err != nil {
		return nil, fmt.Errorf("list open outcomes for captain: %w", err)
	}
	var out []*outcomeRow
	for rows.Next() {
		r, err := scanOutcomeRow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan outcome: %w", err)
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.hydrateOutcomes(ctx, out, 2000); err != nil {
		return nil, err
	}
	res := make([]OutcomeState, len(out))
	for i, r := range out {
		res[i] = r.state()
	}
	return res, nil
}

// DeleteOutcome removes an outcome and its history (the plan flow stays).
func (d *DB) DeleteOutcome(ctx context.Context, outcomeID string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM outcomes WHERE id = $1`, outcomeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// OutcomeKickoffWindow is how long after a person's "new outcome" message a captain's proposal
// still counts as its answer.
const OutcomeKickoffWindow = 7 * 24 * time.Hour

// resolveOutcomeKickoffForTurnTx looks up the `/outcomes new` command strictly on (captainID, turnID)
// (and optional steerID). It NEVER scans earlier turns by recency. When steerID is empty and the
// turn has more than one outcome_new command (e.g. multiple steers), it returns nil so ambiguous
// proposals stay unlinked instead of misattributing to the wrong command (TON-336).
func resolveOutcomeKickoffForTurnTx(ctx context.Context, tx pgx.Tx, captainID, turnID, steerID string) (*OutcomeKickoff, error) {
	captainID = strings.TrimSpace(captainID)
	turnID = strings.TrimSpace(turnID)
	steerID = strings.TrimSpace(steerID)
	if captainID == "" || turnID == "" {
		return nil, nil
	}
	if steerID != "" {
		var k OutcomeKickoff
		err := tx.QueryRow(ctx, `
			SELECT b.thread_id, b.turn_id, COALESCE(b.payload->>'steerId', ''), b.created_at
			FROM thread_blocks b
			WHERE b.thread_id = $1 AND b.turn_id = $2 AND b.kind = 'steer'
				AND b.payload->>'intent' = $3 AND COALESCE(b.payload->>'steerId', '') = $4
			ORDER BY b.created_at DESC LIMIT 1`,
			captainID, turnID, string(protocol.TurnIntentOutcomeNew), steerID).
			Scan(&k.ThreadID, &k.TurnID, &k.SteerID, &k.At)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("find outcome steer kickoff: %w", err)
		}
		return &k, nil
	}

	rows, err := tx.Query(ctx, `
		SELECT thread_id, turn_id, steer_id, at FROM (
			SELECT t.thread_id, t.id AS turn_id, '' AS steer_id, t.started_at AS at
			FROM turns t
			WHERE t.id = $2 AND t.thread_id = $1 AND t.intent = $3
			UNION ALL
			SELECT b.thread_id, b.turn_id, COALESCE(b.payload->>'steerId', ''), b.created_at
			FROM thread_blocks b
			WHERE b.thread_id = $1 AND b.turn_id = $2 AND b.kind = 'steer'
				AND b.payload->>'intent' = $3
		) k
		ORDER BY at ASC`,
		captainID, turnID, string(protocol.TurnIntentOutcomeNew))
	if err != nil {
		return nil, fmt.Errorf("find outcome turn kickoff: %w", err)
	}
	defer rows.Close()
	var matches []OutcomeKickoff
	for rows.Next() {
		var k OutcomeKickoff
		if err := rows.Scan(&k.ThreadID, &k.TurnID, &k.SteerID, &k.At); err != nil {
			return nil, err
		}
		matches = append(matches, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(matches) != 1 {
		// 0 = regular turn without an outcome_new command; >1 = ambiguous multi-steer turn.
		return nil, nil
	}
	k := matches[0]
	return &k, nil
}
