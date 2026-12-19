package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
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

// ErrOutcomeOpen: the captain already has an open outcome.
var ErrOutcomeOpen = errors.New("this captain already has an open outcome")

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
	// CreatedByID / NotCreatedByID: "Started by you" / "by others".
	CreatedByID    string
	NotCreatedByID string
	Limit          int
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

type outcomeRow struct {
	o                 protocol.Outcome
	flowID            string
	oneTime, rec      float64
	period            string
	budgetApprovedAt  *time.Time
	spendSince        *time.Time
	budgetWarnedAt    *time.Time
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
}

func (r *outcomeRow) state() OutcomeState {
	return OutcomeState{
		Outcome: r.o, FlowID: r.flowID, BudgetApprovedAt: r.budgetApprovedAt,
		SpendSince: r.spendSince, BudgetWarnedAt: r.budgetWarnedAt,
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
	switch s := strings.TrimSpace(f.Status); s {
	case "", "all":
		where = append(where, "o.status <> 'dismissed'")
	case "open":
		add("o.status = ANY($%d)", outcomeStatusStrings(protocol.OpenOutcomeStatuses))
	case "closed":
		where = append(where, "o.status IN ('completed', 'stopped')")
	case "any":
	default:
		add("o.status = $%d", s)
	}
	if f.CreatedByID != "" {
		add("o.created_by_id = $%d", f.CreatedByID)
	}
	if f.NotCreatedByID != "" {
		add("o.created_by_id <> $%d", f.NotCreatedByID)
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT ` + outcomeCols + ` ` + outcomeFrom + ` WHERE ` + strings.Join(where, " AND ") +
		fmt.Sprintf(` ORDER BY o.updated_at DESC LIMIT %d`, limit)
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

// GetOpenOutcomeForCaptain returns the captain's open outcome, ErrNotFound when none.
func (d *DB) GetOpenOutcomeForCaptain(ctx context.Context, captainID string) (OutcomeState, error) {
	var id, ws string
	err := d.pool.QueryRow(ctx, `SELECT id, workspace_id FROM outcomes WHERE captain_id = $1 AND status = ANY($2)
		ORDER BY updated_at DESC LIMIT 1`, captainID, outcomeStatusStrings(protocol.OpenOutcomeStatuses)).Scan(&id, &ws)
	if err != nil {
		return OutcomeState{}, mapNotFound(err)
	}
	return d.GetOutcome(ctx, ws, id)
}

// hydrateOutcomes fills readings (the last `recent` per outcome; 0 = all), current value,
// week change, progress, tasks (from the flow + outcome_tasks), links and pending requests.
func (d *DB) hydrateOutcomes(ctx context.Context, list []*outcomeRow, recent int) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, len(list))
	byID := make(map[string]*outcomeRow, len(list))
	for i, r := range list {
		ids[i] = r.o.ID
		byID[r.o.ID] = r
	}

	// Readings: newest first, cut per outcome, then reversed to oldest first.
	// Lists (recent > 0) load the last 90 days (the board's widest range), capped at recent rows
	// per outcome so an hourly metric stays bounded; details load everything.
	q := `SELECT id, outcome_id, value, note, source, measured_at, recorded_by_name FROM (
			SELECT m.*, ROW_NUMBER() OVER (PARTITION BY m.outcome_id ORDER BY m.measured_at DESC, m.created_at DESC) AS rn
			FROM outcome_measurements m WHERE m.outcome_id = ANY($1)) x`
	args := []any{ids}
	if recent > 0 {
		q += ` WHERE rn <= $2 AND measured_at >= NOW() - interval '90 days'`
		args = append(args, recent)
	}
	q += ` ORDER BY outcome_id, measured_at ASC, created_at ASC`
	rows, err := d.pool.Query(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("load outcome readings: %w", err)
	}
	for rows.Next() {
		var rd protocol.OutcomeReading
		var oid string
		var at time.Time
		if err := rows.Scan(&rd.ID, &oid, &rd.Value, &rd.Note, &rd.Source, &at, &rd.RecordedByName); err != nil {
			rows.Close()
			return fmt.Errorf("scan outcome reading: %w", err)
		}
		rd.MeasuredAt = formatTS(at)
		if r := byID[oid]; r != nil {
			r.o.Readings = append(r.o.Readings, rd)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range list {
		fillOutcomeNumbers(&r.o, time.Now())
	}
	// Current and week change from SQL, not from the (windowed) readings: the latest reading, and
	// the latest one at or before latest − 7 days (hourly metrics have far more than a list loads).
	if err := d.fillOutcomeWeekChange(ctx, list, ids); err != nil {
		return err
	}

	// Tasks: flow steps (title, derived status) + effect/cost.
	flowIDs := []string{}
	for _, r := range list {
		if r.flowID != "" {
			flowIDs = append(flowIDs, r.flowID)
		}
	}
	effects := map[string]map[string][2]any{}
	erows, err := d.pool.Query(ctx, `SELECT outcome_id, step_key, effect, cost_usd FROM outcome_tasks WHERE outcome_id = ANY($1)`, ids)
	if err != nil {
		return fmt.Errorf("load outcome tasks: %w", err)
	}
	for erows.Next() {
		var oid, key, effect string
		var cost float64
		if err := erows.Scan(&oid, &key, &effect, &cost); err != nil {
			erows.Close()
			return err
		}
		if effects[oid] == nil {
			effects[oid] = map[string][2]any{}
		}
		effects[oid][key] = [2]any{effect, cost}
	}
	erows.Close()
	flowThreads := map[string][]protocol.FlowStepThreadRef{}
	flowIssues := map[string][]protocol.FlowStepIssueRef{}
	if len(flowIDs) > 0 {
		flows, err := d.ListFlows(ctx, FlowFilter{WorkspaceID: list[0].o.WorkspaceID, IDs: flowIDs, State: "all", Limit: len(flowIDs)})
		if err != nil {
			return fmt.Errorf("load outcome plans: %w", err)
		}
		flowByID := map[string]protocol.Flow{}
		for _, f := range flows {
			flowByID[f.ID] = f
		}
		for _, r := range list {
			f, ok := flowByID[r.flowID]
			if !ok {
				continue
			}
			for _, st := range f.Steps {
				t := protocol.OutcomeTask{Key: st.Key, Title: st.Title, Status: st.Status, After: st.After, Note: st.Note}
				if th := st.Thread; th != nil {
					t.ThreadID, t.ThreadCode = th.ID, th.Code
				} else if st.Issue != nil && st.Issue.Assignee != nil {
					t.ThreadID, t.ThreadCode = st.Issue.Assignee.ID, st.Issue.Assignee.Code
				}
				if e, ok := effects[r.o.ID][st.Key]; ok {
					t.Effect, _ = e[0].(string)
					t.CostUSD, _ = e[1].(float64)
				}
				r.o.Tasks = append(r.o.Tasks, t)
				if st.Thread != nil {
					flowThreads[r.o.ID] = append(flowThreads[r.o.ID], *st.Thread)
				}
				if st.Issue != nil {
					flowIssues[r.o.ID] = append(flowIssues[r.o.ID], *st.Issue)
					if st.Issue.Assignee != nil {
						flowThreads[r.o.ID] = append(flowThreads[r.o.ID], *st.Issue.Assignee)
					}
				}
			}
		}
	}

	// Links: flow step threads/issues + outcome_links, deduped.
	lrows, err := d.pool.Query(ctx, `
		SELECT l.outcome_id, l.kind, l.via, COALESCE(t.id, ''), COALESCE(t.code, ''), COALESCE(t.title, ''),
			COALESCE(t.status, ''), t.last_activity_at, COALESCE(i.id, ''), COALESCE(i.code, ''), COALESCE(i.title, ''),
			COALESCE(i.status, '')
		FROM outcome_links l
		LEFT JOIN threads t ON t.id = l.thread_id
		LEFT JOIN issues i ON i.id = l.issue_id
		WHERE l.outcome_id = ANY($1)
		ORDER BY l.created_at ASC`, ids)
	if err != nil {
		return fmt.Errorf("load outcome links: %w", err)
	}
	type linkRow struct {
		oid, kind, via, tid, tcode, ttitle, tstatus, iid, icode, ititle, istatus string
		tact                                                                     *time.Time
	}
	var links []linkRow
	for lrows.Next() {
		var l linkRow
		if err := lrows.Scan(&l.oid, &l.kind, &l.via, &l.tid, &l.tcode, &l.ttitle, &l.tstatus, &l.tact,
			&l.iid, &l.icode, &l.ititle, &l.istatus); err != nil {
			lrows.Close()
			return err
		}
		links = append(links, l)
	}
	lrows.Close()
	for _, r := range list {
		seen := map[string]bool{}
		for _, t := range flowThreads[r.o.ID] {
			if t.ID == "" || seen["t:"+t.ID] {
				continue
			}
			seen["t:"+t.ID] = true
			r.o.Links = append(r.o.Links, protocol.OutcomeLink{Kind: "thread", ID: t.ID, Code: t.Code, Title: t.Title,
				Status: string(t.Status), LastActivityAt: t.LastActivityAt, Via: "started"})
		}
		for _, l := range links {
			if l.oid != r.o.ID {
				continue
			}
			if l.tid != "" && !seen["t:"+l.tid] {
				seen["t:"+l.tid] = true
				link := protocol.OutcomeLink{Kind: "thread", ID: l.tid, Code: l.tcode, Title: l.ttitle, Status: l.tstatus, Via: l.via}
				if l.tact != nil {
					link.LastActivityAt = formatTS(*l.tact)
				}
				r.o.Links = append(r.o.Links, link)
			}
		}
		for _, i := range flowIssues[r.o.ID] {
			if seen["i:"+i.ID] {
				continue
			}
			seen["i:"+i.ID] = true
			r.o.Links = append(r.o.Links, protocol.OutcomeLink{Kind: "issue", ID: i.ID, Code: i.Code, Title: i.Title, Status: string(i.Status)})
		}
		for _, l := range links {
			if l.oid != r.o.ID || l.iid == "" || seen["i:"+l.iid] {
				continue
			}
			seen["i:"+l.iid] = true
			r.o.Links = append(r.o.Links, protocol.OutcomeLink{Kind: "issue", ID: l.iid, Code: l.icode, Title: l.ititle, Status: l.istatus, Via: l.via})
		}
	}

	// Pending requests.
	reqs, err := d.listOutcomeRequests(ctx, ids, true)
	if err != nil {
		return err
	}
	for _, rq := range reqs {
		r := byID[rq.OutcomeID]
		if r == nil {
			continue
		}
		switch rq.Kind {
		case "budget":
			br := &protocol.OutcomeBudgetRequest{
				ID: rq.ID, RequestedByName: rq.FromName, RequestedAt: formatTS(rq.CreatedAt),
				ThreadID: rq.ThreadID, TurnID: rq.TurnID,
			}
			br.OneTimeUSD, _ = rq.Payload["oneTimeUsd"].(float64)
			br.RecurringUSD, _ = rq.Payload["recurringUsd"].(float64)
			br.RecurringPeriod, _ = rq.Payload["recurringPeriod"].(string)
			br.Reason, _ = rq.Payload["reason"].(string)
			br.Auto, _ = rq.Payload["auto"].(bool)
			r.o.Budget.PendingRequest = br
		case "complete":
			rep := &protocol.OutcomeReport{At: formatTS(rq.CreatedAt)}
			rep.Summary, _ = rq.Payload["summary"].(string)
			if ev, ok := rq.Payload["evidence"].([]any); ok {
				for _, e := range ev {
					if s, ok := e.(string); ok {
						rep.Evidence = append(rep.Evidence, s)
					}
				}
			}
			r.o.PendingCompletion = rep
		case "approve":
			ar := &protocol.OutcomeApprovalRequest{
				ID: rq.ID, RequestedByName: rq.FromName, RequestedAt: formatTS(rq.CreatedAt),
				ThreadID: rq.ThreadID, TurnID: rq.TurnID,
			}
			ar.Tiers = decodeOutcomeBudgetTiers(rq.Payload["tiers"])
			ar.RecurringUSD, _ = rq.Payload["recurringUsd"].(float64)
			ar.RecurringPeriod, _ = rq.Payload["recurringPeriod"].(string)
			ar.Summary, _ = rq.Payload["summary"].(string)
			ar.Machine, _ = rq.Payload["machine"].(string)
			ar.MachineLabel, _ = rq.Payload["machineLabel"].(string)
			ar.Models, _ = rq.Payload["models"].(string)
			ar.Proof, _ = rq.Payload["proof"].(string)
			if len(ar.Tiers) == 0 {
				one, _ := rq.Payload["oneTimeUsd"].(float64)
				ar.Tiers = protocol.DefaultOutcomeBudgetTiers(one, ar.RecurringUSD, ar.RecurringPeriod)
			}
			r.o.PendingApproval = ar
			r.o.ProposedThreadID = rq.ThreadID
			r.o.ProposedTurnID = rq.TurnID
		case "track":
			r.o.ProposedThreadID = rq.ThreadID
			r.o.ProposedTurnID = rq.TurnID
		}
	}
	return nil
}

func decodeOutcomeBudgetTiers(raw any) []protocol.OutcomeBudgetTier {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]protocol.OutcomeBudgetTier, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		t := protocol.OutcomeBudgetTier{}
		t.OneTimeUSD, _ = m["oneTimeUsd"].(float64)
		t.RecurringUSD, _ = m["recurringUsd"].(float64)
		t.RecurringPeriod, _ = m["recurringPeriod"].(string)
		t.Label, _ = m["label"].(string)
		t.Suggested, _ = m["suggested"].(bool)
		out = append(out, t)
	}
	return out
}

// fillOutcomeWeekChange sets Current, WeekChange and Progress per outcome from SQL.
func (d *DB) fillOutcomeWeekChange(ctx context.Context, list []*outcomeRow, ids []string) error {
	rows, err := d.pool.Query(ctx, `
		WITH latest AS (
			SELECT DISTINCT ON (outcome_id) outcome_id, value, measured_at
			FROM outcome_measurements WHERE outcome_id = ANY($1)
			ORDER BY outcome_id, measured_at DESC, created_at DESC
		)
		SELECT l.outcome_id, l.value,
			(SELECT m.value FROM outcome_measurements m
			  WHERE m.outcome_id = l.outcome_id AND m.measured_at <= l.measured_at - interval '7 days'
			  ORDER BY m.measured_at DESC, m.created_at DESC LIMIT 1),
			(SELECT m.value FROM outcome_measurements m
			  WHERE m.outcome_id = l.outcome_id ORDER BY m.measured_at ASC, m.created_at ASC LIMIT 1)
		FROM latest l`, ids)
	if err != nil {
		return fmt.Errorf("outcome week change: %w", err)
	}
	defer rows.Close()
	byID := make(map[string]*outcomeRow, len(list))
	for _, r := range list {
		byID[r.o.ID] = r
	}
	for rows.Next() {
		var oid string
		var cur float64
		var weekAgo, first *float64
		if err := rows.Scan(&oid, &cur, &weekAgo, &first); err != nil {
			return err
		}
		r := byID[oid]
		if r == nil {
			continue
		}
		c := cur
		r.o.Current = &c
		prev := weekAgo
		if prev == nil && first != nil && *first != cur {
			prev = first // less than a week of history: change since the first reading
		}
		r.o.WeekChange = nil
		if prev != nil {
			ch := math.Round((cur-*prev)*1000) / 1000
			r.o.WeekChange = &ch
		}
		r.o.Progress = protocol.OutcomeProgress(r.o.Baseline, r.o.Target, r.o.Current)
	}
	return rows.Err()
}

// fillOutcomeNumbers computes current, week change and progress from the readings.
func fillOutcomeNumbers(o *protocol.Outcome, now time.Time) {
	o.Current, o.WeekChange, o.Progress = nil, nil, nil
	n := len(o.Readings)
	if n == 0 {
		return
	}
	last := o.Readings[n-1]
	cur := last.Value
	o.Current = &cur
	lastAt, err := time.Parse(time.RFC3339Nano, last.MeasuredAt)
	if err != nil {
		lastAt = now
	}
	cutoff := lastAt.Add(-7 * 24 * time.Hour)
	var prev *protocol.OutcomeReading
	for i := range o.Readings[:n-1] {
		at, err := time.Parse(time.RFC3339Nano, o.Readings[i].MeasuredAt)
		if err != nil {
			continue
		}
		if !at.After(cutoff) {
			prev = &o.Readings[i]
		}
	}
	if prev == nil && n > 1 {
		prev = &o.Readings[0]
	}
	if prev != nil {
		ch := math.Round((cur-prev.Value)*1000) / 1000
		o.WeekChange = &ch
	}
	o.Progress = protocol.OutcomeProgress(o.Baseline, o.Target, o.Current)
}

// nextOutcomeCode reserves OC-n in the workspace.
func nextOutcomeCode(ctx context.Context, tx pgx.Tx, workspaceID string) (string, int, error) {
	var num int
	if err := tx.QueryRow(ctx, `UPDATE workspaces SET next_outcome_number = next_outcome_number + 1
		WHERE id = $1 RETURNING next_outcome_number - 1`, workspaceID).Scan(&num); err != nil {
		return "", 0, mapNotFound(err)
	}
	for {
		code := fmt.Sprintf("OC-%d", num)
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM outcomes WHERE workspace_id = $1 AND code = $2)`,
			workspaceID, code).Scan(&exists); err != nil {
			return "", 0, err
		}
		if !exists {
			return code, num, nil
		}
		num++
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET next_outcome_number = $2 WHERE id = $1`, workspaceID, num+1); err != nil {
			return "", 0, err
		}
	}
}

// CreateOutcome stores a proposed (or, for people, tracked) outcome. A proposal also stores a
// pending "track" request (the card) and, when amounts were suggested, keeps them on it.
func (d *DB) CreateOutcome(ctx context.Context, in NewOutcome) (OutcomeState, error) {
	if in.WorkspaceID == "" {
		in.WorkspaceID = DefaultWorkspaceID
	}
	in.Metric = strings.TrimSpace(in.Metric)
	if in.Metric == "" {
		return OutcomeState{}, outcomeInvalid("an outcome needs a metric")
	}
	if len(in.Metric) > 200 {
		return OutcomeState{}, outcomeInvalid("metric name is too long")
	}
	in.Direction = protocol.NormalizeOutcomeDirection(in.Direction)
	if in.Direction == "" {
		return OutcomeState{}, outcomeInvalid("direction is lower or higher")
	}
	in.Cadence = protocol.NormalizeOutcomeCadence(in.Cadence)
	if in.Cadence == "invalid" {
		return OutcomeState{}, outcomeInvalid("cadence is hourly, daily or weekly")
	}
	in.Kind = protocol.NormalizeOutcomeKind(in.Kind)
	switch in.Kind {
	case "invalid":
		return OutcomeState{}, outcomeInvalid("kind is one_time or ongoing")
	case "":
		in.Kind = protocol.OutcomeKindOneTime
	}
	in.SuggestPeriod = protocol.NormalizeBudgetPeriod(in.SuggestPeriod)
	if in.SuggestPeriod == "invalid" {
		return OutcomeState{}, outcomeInvalid("recurring period is weekly or monthly")
	}
	if err := validAmount(in.SuggestOneTime); err != nil {
		return OutcomeState{}, err
	}
	if err := validAmount(in.SuggestRecurring); err != nil {
		return OutcomeState{}, err
	}
	if in.SuggestRecurring > 0 && in.SuggestPeriod == "" {
		in.SuggestPeriod = "monthly"
	}
	tiers, err := normalizeBudgetTiers(in.BudgetTiers, in.SuggestOneTime, in.SuggestRecurring, in.SuggestPeriod)
	if err != nil {
		return OutcomeState{}, err
	}
	in.Proof = strings.TrimSpace(in.Proof)
	if len(in.Proof) > 1000 {
		return OutcomeState{}, outcomeInvalid("proof is too long (1000 characters at most)")
	}
	in.Machine = strings.TrimSpace(in.Machine)
	if len(in.Machine) > 120 {
		return OutcomeState{}, outcomeInvalid("machine is too long")
	}
	in.MachineLabel = strings.TrimSpace(in.MachineLabel)
	if in.MachineLabel == "" && in.Machine != "" {
		in.MachineLabel = protocol.FormatOutcomeMachineLabel(in.Machine)
	}
	in.MachineLabel = truncateUTF8(in.MachineLabel, 160)
	in.Models = strings.TrimSpace(in.Models)
	if len(in.Models) > 200 {
		return OutcomeState{}, outcomeInvalid("models is too long")
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		summary = strings.TrimSpace(in.Goal)
	}
	summary = truncateUTF8(summary, 2000)
	if err := validNumber(in.Baseline, "baseline"); err != nil {
		return OutcomeState{}, err
	}
	if err := validNumber(in.Target, "target"); err != nil {
		return OutcomeState{}, err
	}
	if in.Status == "" {
		in.Status = protocol.OutcomeProposed
	}
	if in.Status != protocol.OutcomeProposed && in.Status != protocol.OutcomeScoping {
		return OutcomeState{}, outcomeInvalid("a new outcome is proposed or scoping")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = in.Metric
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeState{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.Status == protocol.OutcomeScoping {
		if err := ensureNoOpenOutcome(ctx, tx, in.CaptainID, ""); err != nil {
			return OutcomeState{}, err
		}
	} else {
		// A captain proposes again: the previous unanswered proposal is superseded.
		if _, err := tx.Exec(ctx, `UPDATE outcomes SET status = 'dismissed', closed_at = NOW(), updated_at = NOW()
			WHERE captain_id = $1 AND status = 'proposed'`, in.CaptainID); err != nil {
			return OutcomeState{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
			WHERE state = 'pending' AND outcome_id IN (SELECT id FROM outcomes WHERE captain_id = $1 AND status = 'dismissed')`, in.CaptainID); err != nil {
			return OutcomeState{}, err
		}
	}
	code, num, err := nextOutcomeCode(ctx, tx, in.WorkspaceID)
	if err != nil {
		return OutcomeState{}, err
	}
	actor := issueActorFromContext(ctx)
	id := uuid.NewString()
	now := time.Now().UTC()
	var approvedID, approvedName string
	var approvedAt, spendSince *time.Time
	if in.Status == protocol.OutcomeScoping {
		approvedID, approvedName, approvedAt, spendSince = actor.ID, actor.Name, &now, &now
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, goal, metric, unit, direction,
			baseline, target, status, cadence, created_by_kind, created_by_id, created_by_name,
			approved_by_id, approved_by_name, approved_at, spend_since, created_at, updated_at, goal_kind,
			proof, machine, machine_label, models)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$22,$23,$24,$25,$26,$27)`,
		id, in.WorkspaceID, in.CaptainID, code, num, title, strings.TrimSpace(in.Goal), in.Metric,
		strings.TrimSpace(in.Unit), in.Direction, in.Baseline, in.Target, string(in.Status), in.Cadence,
		string(actor.Kind), actor.ID, actor.Name, approvedID, approvedName, approvedAt, spendSince, now, in.Kind,
		in.Proof, in.Machine, in.MachineLabel, in.Models); err != nil {
		if isUniqueViolation(err) {
			return OutcomeState{}, ErrOutcomeOpen
		}
		return OutcomeState{}, fmt.Errorf("insert outcome: %w", err)
	}
	if in.Baseline != nil && in.Status == protocol.OutcomeScoping {
		// A tracked outcome starts its history at the baseline.
		if err := insertReadingTx(ctx, tx, id, *in.Baseline, "baseline", "", now, actor); err != nil {
			return OutcomeState{}, err
		}
	}
	if k := in.Kickoff; k != nil && k.ThreadID != "" && k.TurnID != "" {
		if _, err := tx.Exec(ctx, `UPDATE outcomes SET kickoff_thread_id = $2, kickoff_turn_id = $3, kickoff_steer_id = $4 WHERE id = $1`,
			id, k.ThreadID, k.TurnID, k.SteerID); err != nil {
			return OutcomeState{}, fmt.Errorf("link outcome kickoff: %w", err)
		}
		// First in the Activity: when (and where) the person asked for it.
		data, _ := json.Marshal(map[string]any{"threadId": k.ThreadID, "turnId": k.TurnID, "steerId": k.SteerID})
		if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
			actor_name, summary, data, created_at) VALUES ($1,$2,$3,'started_from_chat','user','','','',$4,$5)`,
			uuid.NewString(), id, in.WorkspaceID, data, k.At); err != nil {
			return OutcomeState{}, fmt.Errorf("insert outcome kickoff event: %w", err)
		}
	}
	if err := emitOutcomeEventTx(ctx, tx, id, in.WorkspaceID, actor, string(in.Status), "", map[string]any{
		"metric": in.Metric, "baseline": in.Baseline, "target": in.Target, "kind": in.Kind,
	}); err != nil {
		return OutcomeState{}, err
	}
	if in.Status == protocol.OutcomeProposed {
		suggested, _ := protocol.SuggestedOutcomeTier(tiers)
		payload := map[string]any{
			"metric":     in.Metric,
			"unit":       in.Unit,
			"direction":  in.Direction,
			"kind":       in.Kind,
			"tiers":      tiers,
			"oneTimeUsd": suggested.OneTimeUSD,
		}
		// Only set top-level recurringUsd when it is a proposal-wide default (not from a single mixed tier).
		if in.SuggestRecurring > 0 {
			payload["recurringUsd"] = in.SuggestRecurring
			payload["recurringPeriod"] = in.SuggestPeriod
		}
		if in.Baseline != nil {
			payload["baseline"] = *in.Baseline
		}
		if in.Target != nil {
			payload["target"] = *in.Target
		}
		if in.Cadence != "" {
			payload["cadence"] = in.Cadence
		}
		if summary != "" {
			payload["summary"] = summary
		}
		if in.Machine != "" {
			payload["machine"] = in.Machine
		}
		if in.MachineLabel != "" {
			payload["machineLabel"] = in.MachineLabel
		}
		if in.Models != "" {
			payload["models"] = in.Models
		}
		if in.Proof != "" {
			payload["proof"] = in.Proof
		}
		if _, err := insertRequestTx(ctx, tx, id, in.WorkspaceID, "approve", payload, in.ThreadID, in.TurnID, actor); err != nil {
			return OutcomeState{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return OutcomeState{}, err
	}
	return d.GetOutcome(ctx, in.WorkspaceID, id)
}

func normalizeBudgetTiers(in []protocol.OutcomeBudgetTier, fallbackOneTime, fallbackRec float64, fallbackPeriod string) ([]protocol.OutcomeBudgetTier, error) {
	generated := len(in) == 0
	if generated {
		in = protocol.DefaultOutcomeBudgetTiers(fallbackOneTime, fallbackRec, fallbackPeriod)
	}
	if len(in) > 3 {
		return nil, outcomeInvalid("at most 3 budget tiers may be proposed (Custom is always option 4)")
	}
	out := make([]protocol.OutcomeBudgetTier, 0, len(in))
	suggestedIdx := -1
	for i, t := range in {
		if err := validAmount(t.OneTimeUSD); err != nil {
			return nil, err
		}
		if err := validAmount(t.RecurringUSD); err != nil {
			return nil, err
		}
		rec := t.RecurringUSD
		period := protocol.NormalizeBudgetPeriod(t.RecurringPeriod)
		if period == "invalid" {
			return nil, outcomeInvalid("tier %d: recurring period is weekly or monthly", i+1)
		}
		if !generated && rec == 0 && fallbackRec > 0 {
			rec = fallbackRec
			period = fallbackPeriod
		}
		if rec > 0 && period == "" {
			period = "monthly"
		}
		if t.OneTimeUSD == 0 && rec == 0 {
			return nil, outcomeInvalid("tier %d: budget amount must be greater than $0", i+1)
		}
		label := strings.TrimSpace(t.Label)
		if label == "" {
			label = fmt.Sprintf("Tier %d", i+1)
		}
		label = truncateUTF8(label, 100)
		isSuggested := t.Suggested && suggestedIdx < 0
		if isSuggested {
			suggestedIdx = i
		}
		out = append(out, protocol.OutcomeBudgetTier{
			OneTimeUSD:      t.OneTimeUSD,
			RecurringUSD:    rec,
			RecurringPeriod: period,
			Label:           label,
			Suggested:       isSuggested,
		})
	}
	out = protocol.DedupeOutcomeBudgetTiers(out)
	hasSuggested := false
	for _, t := range out {
		if t.Suggested {
			hasSuggested = true
			break
		}
	}
	if !hasSuggested && len(out) > 0 {
		out[len(out)/2].Suggested = true
	}
	return out, nil
}

func validAmount(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > protocol.MaxOutcomeBudgetUSD {
		return outcomeInvalid("budget amounts are between $0 and $1,000,000")
	}
	return nil
}

// truncateUTF8 caps s at maxRunes Unicode code points without splitting multi-byte UTF-8 sequences.
func truncateUTF8(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func validNumber(v *float64, name string) error {
	if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
		return outcomeInvalid("%s must be a number", name)
	}
	return nil
}

func ensureNoOpenOutcome(ctx context.Context, tx pgx.Tx, captainID, exceptID string) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE captain_id = $1 AND status = ANY($2) AND id <> $3`,
		captainID, outcomeStatusStrings(protocol.OpenOutcomeStatuses), exceptID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrOutcomeOpen
	}
	return nil
}

func insertReadingTx(ctx context.Context, tx pgx.Tx, outcomeID string, value float64, note, source string, at time.Time, actor IssueActor) error {
	_, err := tx.Exec(ctx, `INSERT INTO outcome_measurements (id, outcome_id, value, note, source, measured_at,
		recorded_by_kind, recorded_by_id, recorded_by_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, value, note, source, at, string(actor.Kind), actor.ID, actor.Name)
	if err != nil {
		return fmt.Errorf("insert outcome reading: %w", err)
	}
	return nil
}

func insertReadingWithEventTx(ctx context.Context, tx pgx.Tx, outcomeID, workspaceID string, value float64, note, source string, at time.Time, actor IssueActor) error {
	if len(note) > 2000 {
		note = note[:2000]
	}
	note = strings.TrimSpace(note)
	source = strings.TrimSpace(source)
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_measurements (id, outcome_id, value, note, source, measured_at,
		recorded_by_kind, recorded_by_id, recorded_by_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, outcomeID, value, note, source, at, string(actor.Kind), actor.ID, actor.Name); err != nil {
		return fmt.Errorf("insert outcome reading: %w", err)
	}
	raw, _ := json.Marshal(map[string]any{"value": value, "readingId": id})
	evAt := at
	if evAt.After(time.Now()) {
		evAt = time.Now()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
		actor_name, summary, data, created_at) VALUES ($1,$2,$3,'reading',$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, workspaceID, string(actor.Kind), actor.ID, actor.Name, note, raw, evAt); err != nil {
		return fmt.Errorf("insert outcome reading event: %w", err)
	}
	return nil
}

func firstNonEmptyOutcomeStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// resolveBaselineAndEvalTargetTx runs inside a transaction holding a FOR UPDATE lock on outcomes.
// It resolves the effective current value (latest reading if one exists, otherwise inserts the
// baseline reading when baseline != nil) and evaluates whether the target is already met.
func resolveBaselineAndEvalTargetTx(
	ctx context.Context,
	tx pgx.Tx,
	outcomeID, workspaceID, direction string,
	baseline, target *float64,
	proof string,
	actor IssueActor,
) (met bool, err error) {
	var latest float64
	err = tx.QueryRow(ctx, `SELECT value FROM outcome_measurements
		WHERE outcome_id = $1 ORDER BY measured_at DESC, created_at DESC LIMIT 1`, outcomeID).Scan(&latest)
	var effectiveCurrent *float64
	switch {
	case err == nil:
		effectiveCurrent = &latest
	case errors.Is(err, pgx.ErrNoRows):
		if baseline != nil {
			baseNote := firstNonEmptyOutcomeStr(proof, "baseline")
			if err := insertReadingWithEventTx(ctx, tx, outcomeID, workspaceID, *baseline, baseNote, "baseline", time.Now().UTC(), actor); err != nil {
				return false, err
			}
			v := *baseline
			effectiveCurrent = &v
		}
	default:
		return false, err
	}
	return protocol.OutcomeTargetMet(direction, target, effectiveCurrent), nil
}

func emitOutcomeEventTx(ctx context.Context, tx pgx.Tx, outcomeID, workspaceID string, actor IssueActor, kind, summary string, data map[string]any) error {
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
	_, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
		actor_name, summary, data) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, workspaceID, kind, string(actor.Kind), actor.ID, actor.Name, summary, raw)
	if err != nil {
		return fmt.Errorf("insert outcome event: %w", err)
	}
	return nil
}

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
	FlowID     *string
	CheckID    *string
	Report     *protocol.OutcomeReport
	SpendSince *time.Time
	// Budget changes (approval).
	BudgetOneTime   *float64
	BudgetRecurring *float64
	BudgetPeriod    *string
	BudgetApproved  bool
	Approved        bool // Track goal: approved_by/at
	WarnedNow       bool
	ClearWarned     bool
	Events          []OutcomeEventInput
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
	var ws, captainID, status string
	if err := tx.QueryRow(ctx, `SELECT workspace_id, captain_id, status FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).
		Scan(&ws, &captainID, &status); err != nil {
		return mapNotFound(err)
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
		if protocol.IsOpenOutcome(next) && !protocol.IsOpenOutcome(protocol.OutcomeStatus(status)) {
			if err := ensureNoOpenOutcome(ctx, tx, captainID, outcomeID); err != nil {
				return err
			}
		}
		set("status", string(next))
		if protocol.IsClosedOutcome(next) {
			sets = append(sets, "closed_at = COALESCE(closed_at, NOW())")
		} else {
			sets = append(sets, "closed_at = NULL")
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...); err != nil {
		if isUniqueViolation(err) {
			return ErrOutcomeOpen
		}
		return fmt.Errorf("update outcome: %w", err)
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
		if err := emitOutcomeEventTx(ctx, tx, outcomeID, ws, actor, ev.Kind, ev.Summary, ev.Data); err != nil {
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

// CreateOutcomeRequest stores a pending decision (replacing a pending one of the same kind).
func (d *DB) CreateOutcomeRequest(ctx context.Context, outcomeID, kind string, payload map[string]any, threadID, turnID string, ev *OutcomeEventInput) (OutcomeRequest, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeRequest{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws string
	if err := tx.QueryRow(ctx, `SELECT workspace_id FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).Scan(&ws); err != nil {
		return OutcomeRequest{}, mapNotFound(err)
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
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
		return OutcomeRequest{}, err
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

// RecordOutcomeReading appends a reading (and its event).
func (d *DB) RecordOutcomeReading(ctx context.Context, outcomeID string, value float64, note, source string, at time.Time) (protocol.OutcomeReading, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return protocol.OutcomeReading{}, outcomeInvalid("value must be a number")
	}
	if len(note) > 2000 {
		note = note[:2000]
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.OutcomeReading{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws string
	var count int
	if err := tx.QueryRow(ctx, `SELECT o.workspace_id, (SELECT COUNT(*) FROM outcome_measurements m WHERE m.outcome_id = o.id)
		FROM outcomes o WHERE o.id = $1 FOR UPDATE`, outcomeID).Scan(&ws, &count); err != nil {
		return protocol.OutcomeReading{}, mapNotFound(err)
	}
	if count >= MaxOutcomeReadings {
		return protocol.OutcomeReading{}, outcomeInvalid("this outcome has %d readings; edit or delete old ones first", count)
	}
	actor := issueActorFromContext(ctx)
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_measurements (id, outcome_id, value, note, source, measured_at,
		recorded_by_kind, recorded_by_id, recorded_by_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, outcomeID, value, strings.TrimSpace(note), strings.TrimSpace(source), at, string(actor.Kind), actor.ID, actor.Name); err != nil {
		return protocol.OutcomeReading{}, fmt.Errorf("insert outcome reading: %w", err)
	}
	// The activity row sits at the time it was measured (a backfilled history reads in order).
	raw, _ := json.Marshal(map[string]any{"value": value, "readingId": id})
	evAt := at
	if evAt.After(time.Now()) {
		evAt = time.Now()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
		actor_name, summary, data, created_at) VALUES ($1,$2,$3,'reading',$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, ws, string(actor.Kind), actor.ID, actor.Name, strings.TrimSpace(note), raw, evAt); err != nil {
		return protocol.OutcomeReading{}, fmt.Errorf("insert outcome event: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
		return protocol.OutcomeReading{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.OutcomeReading{}, err
	}
	return protocol.OutcomeReading{ID: id, Value: value, Note: strings.TrimSpace(note), Source: strings.TrimSpace(source),
		MeasuredAt: formatTS(at), RecordedByName: actor.Name}, nil
}

// EditOutcomeReading changes or deletes a reading.
func (d *DB) EditOutcomeReading(ctx context.Context, outcomeID, readingID string, value *float64, note *string, at *time.Time, del bool) error {
	if del {
		tag, err := d.pool.Exec(ctx, `DELETE FROM outcome_measurements WHERE id = $1 AND outcome_id = $2`, readingID, outcomeID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}
	if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0)) {
		return outcomeInvalid("value must be a number")
	}
	tag, err := d.pool.Exec(ctx, `UPDATE outcome_measurements SET value = COALESCE($3, value), note = COALESCE($4, note),
		measured_at = COALESCE($5, measured_at) WHERE id = $1 AND outcome_id = $2`, readingID, outcomeID, value, note, at)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListOutcomeReadings returns every reading, oldest first (optionally since a time).
func (d *DB) ListOutcomeReadings(ctx context.Context, outcomeID string) ([]protocol.OutcomeReading, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, value, note, source, measured_at, recorded_by_name FROM outcome_measurements
		WHERE outcome_id = $1 ORDER BY measured_at ASC, created_at ASC`, outcomeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.OutcomeReading{}
	for rows.Next() {
		var r protocol.OutcomeReading
		var at time.Time
		if err := rows.Scan(&r.ID, &r.Value, &r.Note, &r.Source, &at, &r.RecordedByName); err != nil {
			return nil, err
		}
		r.MeasuredAt = formatTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListOutcomeEvents returns the activity, oldest first.
func (d *DB) ListOutcomeEvents(ctx context.Context, outcomeID string) ([]protocol.OutcomeEvent, error) {
	// The newest MaxOutcomeEvents, returned oldest first (a long-running hourly outcome has far
	// more; the oldest fall off, never the newest).
	rows, err := d.pool.Query(ctx, `SELECT id, kind, actor_kind, actor_id, actor_name, summary, data, created_at FROM (
		SELECT * FROM outcome_events WHERE outcome_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2) e
		ORDER BY created_at ASC, id ASC`, outcomeID, MaxOutcomeEvents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.OutcomeEvent{}
	for rows.Next() {
		var ev protocol.OutcomeEvent
		var actorKind string
		var data []byte
		var at time.Time
		if err := rows.Scan(&ev.ID, &ev.Kind, &actorKind, &ev.ActorID, &ev.ActorName, &ev.Summary, &data, &at); err != nil {
			return nil, err
		}
		ev.OutcomeID = outcomeID
		ev.ActorKind = protocol.IssueActorKind(actorKind)
		ev.CreatedAt = formatTS(at)
		if len(data) > 0 {
			_ = json.Unmarshal(data, &ev.Data)
		}
		// Events that point at a conversation carry it in data (started_from_chat, crew_started).
		ev.ThreadID, _ = ev.Data["threadId"].(string)
		ev.TurnID, _ = ev.Data["turnId"].(string)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// LinkOutcome links a thread or issue (via started|linked). Unlink removes it.
func (d *DB) LinkOutcome(ctx context.Context, outcomeID, threadID, issueID, via string, unlink bool) error {
	if threadID == "" && issueID == "" {
		return outcomeInvalid("link a thread or an issue")
	}
	if via == "" {
		via = "linked"
	}
	if unlink {
		_, err := d.pool.Exec(ctx, `DELETE FROM outcome_links WHERE outcome_id = $1 AND
			(($2 <> '' AND thread_id = $2) OR ($3 <> '' AND issue_id = $3))`, outcomeID, threadID, issueID)
		return err
	}
	kind := "thread"
	if issueID != "" {
		kind = "issue"
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO outcome_links (outcome_id, kind, thread_id, issue_id, via)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, outcomeID, kind, nullableString(threadID), nullableString(issueID), via)
	return err
}

// SetOutcomeTaskMeta upserts each task's effect and cost estimate.
func (d *DB) SetOutcomeTaskMeta(ctx context.Context, outcomeID string, tasks []protocol.OutcomeTask, prune bool) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	keys := make([]string, 0, len(tasks))
	for _, t := range tasks {
		if err := validAmount(t.CostUSD); err != nil {
			return err
		}
		keys = append(keys, t.Key)
		if _, err := tx.Exec(ctx, `INSERT INTO outcome_tasks (outcome_id, step_key, effect, cost_usd) VALUES ($1,$2,$3,$4)
			ON CONFLICT (outcome_id, step_key) DO UPDATE SET effect = EXCLUDED.effect, cost_usd = EXCLUDED.cost_usd`,
			outcomeID, t.Key, strings.TrimSpace(t.Effect), t.CostUSD); err != nil {
			return err
		}
	}
	if prune {
		if _, err := tx.Exec(ctx, `DELETE FROM outcome_tasks WHERE outcome_id = $1 AND NOT (step_key = ANY($2))`, outcomeID, keys); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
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

// OutcomeForThread returns the open outcome a thread works for: one it is linked to, else the
// outcome whose plan flow has a step on it. "" when none.
func (d *DB) OutcomeForThread(ctx context.Context, threadID string) (string, error) {
	var id string
	err := d.pool.QueryRow(ctx, `
		SELECT o.id FROM outcomes o
		WHERE o.status = ANY($2) AND (
			EXISTS (SELECT 1 FROM outcome_links l WHERE l.outcome_id = o.id AND l.thread_id = $1)
			OR (o.flow_id IS NOT NULL AND EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = o.flow_id AND s.thread_id = $1)))
		ORDER BY o.updated_at DESC LIMIT 1`, threadID, outcomeStatusStrings(protocol.OpenOutcomeStatuses)).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return id, nil
}

// OutcomeSpendThreads lists the threads whose turns count against the outcome: linked threads,
// the plan's step threads and issue assignees. The captain's own chat is not crew work.
func (d *DB) OutcomeSpendThreads(ctx context.Context, o protocol.Outcome) []string {
	seen := map[string]bool{}
	var ids []string
	for _, l := range o.Links {
		if l.Kind == "thread" && l.ID != "" && l.ID != o.CaptainID && !seen[l.ID] {
			seen[l.ID] = true
			ids = append(ids, l.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// OutcomeUsageRow is the usage of one (thread, model, hour) since a time.
type OutcomeUsageRow struct {
	ThreadID string
	ModelKey string
	// At is the hour the usage was recorded in (budget cycles split on it).
	At       time.Time
	Counters protocol.UsageCounters
	CostUSD  float64
}

// OutcomeUsageSince aggregates turn_usage of the threads since `from` per thread and model
// (the same grouping as ThreadUsageSummaries, so zero-cost rows can be priced by the caller).
func (d *DB) OutcomeUsageSince(ctx context.Context, ids []string, from time.Time) ([]OutcomeUsageRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT u.thread_id,
			COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), NULLIF(TRIM(th.model_key), ''), ''),
			date_trunc('hour', u.created_at),
			COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.output_tokens), 0),
			COALESCE(SUM(u.cache_read_tokens), 0), COALESCE(SUM(u.cache_write_tokens), 0),
			COALESCE(SUM(u.cost_usd), 0)
		FROM turn_usage u
		JOIN turns t ON t.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		WHERE u.thread_id = ANY($1) AND u.created_at >= $2
		GROUP BY 1, 2, 3`, ids, from)
	if err != nil {
		return nil, fmt.Errorf("outcome usage: %w", err)
	}
	defer rows.Close()
	var out []OutcomeUsageRow
	for rows.Next() {
		var r OutcomeUsageRow
		if err := rows.Scan(&r.ThreadID, &r.ModelKey, &r.At, &r.Counters.Input, &r.Counters.Output,
			&r.Counters.CacheRead, &r.Counters.CacheWrite, &r.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OpenOutcomesForSpendCheck lists outcomes the budget loop watches in every workspace: running
// ones with an approved budget, and budget-paused ones (a new cycle may resume them).
func (d *DB) OpenOutcomesForSpendCheck(ctx context.Context) ([]OutcomeState, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, workspace_id FROM outcomes WHERE status IN ('running', 'met_monitoring', 'paused_budget')
		AND budget_approved_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	type ref struct{ id, ws string }
	var refs []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.id, &r.ws); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, r)
	}
	rows.Close()
	out := make([]OutcomeState, 0, len(refs))
	for _, r := range refs {
		st, err := d.GetOutcome(ctx, r.ws, r.id)
		if err == nil {
			out = append(out, st)
		}
	}
	return out, nil
}

// OutcomeKickoffWindow is how long after a person's "new outcome" message a captain's proposal
// still counts as its answer.
const OutcomeKickoffWindow = 7 * 24 * time.Hour

// LatestOutcomeKickoff is the newest "new outcome" command (TON-176) on a captain thread within
// OutcomeKickoffWindow: a turn marked intent=outcome_new, or a steer block carrying it. A kickoff
// already claimed by a tracked outcome (anything past proposed/dismissed) is skipped, so a later
// unrelated proposal never links back to an old request. Nil when there is none.
func (d *DB) LatestOutcomeKickoff(ctx context.Context, captainID string) (*OutcomeKickoff, error) {
	since := time.Now().UTC().Add(-OutcomeKickoffWindow)
	var k OutcomeKickoff
	err := d.pool.QueryRow(ctx, `
		SELECT thread_id, turn_id, steer_id, at FROM (
			SELECT t.thread_id, t.id AS turn_id, '' AS steer_id, t.started_at AS at
			FROM turns t WHERE t.thread_id = $1 AND t.intent = $2 AND t.started_at >= $3
			UNION ALL
			SELECT b.thread_id, b.turn_id, COALESCE(b.payload->>'steerId', ''), b.created_at
			FROM thread_blocks b
			WHERE b.thread_id = $1 AND b.kind = 'steer' AND b.turn_id IS NOT NULL
				AND b.payload->>'intent' = $2 AND b.created_at >= $3
		) k
		WHERE NOT EXISTS (
			SELECT 1 FROM outcomes o WHERE o.captain_id = $1 AND o.kickoff_turn_id = k.turn_id
				AND o.kickoff_steer_id = k.steer_id AND o.status NOT IN ('proposed', 'dismissed'))
		ORDER BY at DESC LIMIT 1`,
		captainID, string(protocol.TurnIntentOutcomeNew), since).Scan(&k.ThreadID, &k.TurnID, &k.SteerID, &k.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find outcome kickoff: %w", err)
	}
	return &k, nil
}
