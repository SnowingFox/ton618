package db

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// MaxFlowSteps bounds one flow's size: a flow is a readable plan, not a task database.
const MaxFlowSteps = 40

// FlowValidationError is a bad flow write (unknown step, cycle, bad status). Handlers map it to
// 400 so the CLI can print the message as-is.
type FlowValidationError struct{ Msg string }

func (e *FlowValidationError) Error() string { return e.Msg }

func flowInvalid(format string, args ...any) error {
	return &FlowValidationError{Msg: fmt.Sprintf(format, args...)}
}

// IsFlowValidationError reports whether err is a FlowValidationError.
func IsFlowValidationError(err error) bool {
	var v *FlowValidationError
	return errors.As(err, &v)
}

// FlowFilter configures ListFlows.
type FlowFilter struct {
	WorkspaceID string
	CaptainID   string
	// State: active | done | cancelled | finished (done or cancelled) | all ("" = all).
	State string
	// ThreadID matches flows with a step linked to that thread.
	ThreadID string
	// IssueID matches flows with a step linked to that issue.
	IssueID string
	// IDs restricts to these flows (an outcome's plan).
	IDs   []string
	Limit int
}

// FlowStepInput is a resolved step spec (issue/thread are ids; "-" clears on apply).
type FlowStepInput struct {
	Key      string
	Title    string
	After    []string
	HasAfter bool
	Status   string
	HasNote  bool
	Note     string
	IssueID  string
	ThreadID string
}

// NewFlow is what CreateFlow stores.
type NewFlow struct {
	WorkspaceID      string
	CaptainID        string
	Title            string
	Summary          string
	RequestText      string
	RequestThreadID  string
	RequestTurnID    string
	RequestTurnIndex int
	RequestAt        *time.Time
	Steps            []FlowStepInput
}

const flowSelectCols = `f.id, f.workspace_id, f.captain_id, f.code, f.number, f.title, f.summary,
	f.request_text, f.request_thread_id, f.request_turn_id, f.request_turn_index, f.request_at,
	f.state, f.created_by_kind, f.created_by_id, f.created_by_name, f.created_at, f.updated_at, f.closed_at,
	COALESCE(rt.code, ''), COALESCE(rt.title, ''), (rt.integration_bot_id IS NOT NULL),
	COALESCE((SELECT o.code FROM outcomes o WHERE o.flow_id = f.id ORDER BY o.created_at DESC LIMIT 1), '')`

const flowFromJoin = `FROM flows f LEFT JOIN threads rt ON rt.id = f.request_thread_id`

func scanFlow(row pgx.Row) (protocol.Flow, error) {
	var f protocol.Flow
	var reqThreadID *string
	var reqAt, closedAt *time.Time
	var createdAt, updatedAt time.Time
	var state, createdByKind string
	err := row.Scan(&f.ID, &f.WorkspaceID, &f.CaptainID, &f.Code, &f.Number, &f.Title, &f.Summary,
		&f.Request.Text, &reqThreadID, &f.Request.TurnID, &f.Request.TurnIndex, &reqAt,
		&state, &createdByKind, &f.CreatedByID, &f.CreatedByName, &createdAt, &updatedAt, &closedAt,
		&f.Request.ThreadCode, &f.Request.ThreadTitle, &f.Request.Integration, &f.OutcomeCode)
	if err != nil {
		return protocol.Flow{}, err
	}
	f.Request.ThreadID = derefString(reqThreadID)
	if reqAt != nil {
		f.Request.At = formatTS(*reqAt)
	}
	if !f.Request.Integration {
		f.Request.ThreadTitle = ""
	}
	f.State = protocol.FlowState(state)
	f.CreatedByKind = protocol.IssueActorKind(createdByKind)
	f.CreatedAt = formatTS(createdAt)
	f.UpdatedAt = formatTS(updatedAt)
	f.LastActivityAt = f.UpdatedAt
	if closedAt != nil {
		f.ClosedAt = formatTS(*closedAt)
	}
	f.Steps = []protocol.FlowStep{}
	return f, nil
}

// ListFlows returns flows newest-activity first, hydrated with steps and derived status.
func (d *DB) ListFlows(ctx context.Context, filter FlowFilter) ([]protocol.Flow, error) {
	if filter.WorkspaceID == "" {
		filter.WorkspaceID = DefaultWorkspaceID
	}
	args := []any{filter.WorkspaceID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	conds := []string{"f.workspace_id = $1"}
	if c := strings.TrimSpace(filter.CaptainID); c != "" {
		conds = append(conds, "f.captain_id = "+addArg(c))
	}
	switch st := strings.ToLower(strings.TrimSpace(filter.State)); st {
	case "", "all":
	case "finished", "closed":
		conds = append(conds, "f.state IN ('done', 'cancelled')")
	default:
		norm := protocol.NormalizeFlowState(st)
		if !protocol.IsValidFlowState(norm) {
			return nil, flowInvalid("invalid flow state %q (active, done, cancelled, finished, all)", filter.State)
		}
		conds = append(conds, "f.state = "+addArg(string(norm)))
	}
	if t := strings.TrimSpace(filter.ThreadID); t != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = f.id AND s.thread_id = "+addArg(t)+")")
	}
	if i := strings.TrimSpace(filter.IssueID); i != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = f.id AND s.issue_id = "+addArg(i)+")")
	}
	if len(filter.IDs) > 0 {
		conds = append(conds, "f.id = ANY("+addArg(filter.IDs)+")")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.pool.Query(ctx, `SELECT `+flowSelectCols+` `+flowFromJoin+`
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY GREATEST(
			f.updated_at,
			COALESCE((SELECT MAX(t.last_activity_at) FROM flow_steps s JOIN threads t ON t.id = s.thread_id WHERE s.flow_id = f.id), f.updated_at),
			COALESCE((SELECT MAX(i.updated_at) FROM flow_steps s JOIN issues i ON i.id = s.issue_id WHERE s.flow_id = f.id), f.updated_at)
		) DESC, f.number DESC
		LIMIT `+addArg(limit), args...)
	if err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	var out []protocol.Flow
	for rows.Next() {
		f, err := scanFlow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan flow: %w", err)
		}
		out = append(out, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate flows: %w", err)
	}
	if err := d.hydrateFlows(ctx, out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []protocol.Flow{}
	}
	return out, nil
}

// CountFlows returns the exact number of flows matching workspace, captain and state.
func (d *DB) CountFlows(ctx context.Context, workspaceID, captainID, state string) (int, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	args := []any{workspaceID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	conds := []string{"workspace_id = $1"}
	if c := strings.TrimSpace(captainID); c != "" {
		conds = append(conds, "captain_id = "+addArg(c))
	}
	switch st := strings.ToLower(strings.TrimSpace(state)); st {
	case "", "all":
	case "finished", "closed":
		conds = append(conds, "state IN ('done', 'cancelled')")
	default:
		norm := protocol.NormalizeFlowState(st)
		if !protocol.IsValidFlowState(norm) {
			return 0, flowInvalid("invalid flow state %q (active, done, cancelled, finished, all)", state)
		}
		conds = append(conds, "state = "+addArg(string(norm)))
	}
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM flows WHERE `+strings.Join(conds, " AND "), args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count flows: %w", err)
	}
	return n, nil
}

// GetFlow loads one flow by id or code (FL-n), hydrated.
func (d *DB) GetFlow(ctx context.Context, workspaceID, idOrCode string) (protocol.Flow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return protocol.Flow{}, ErrNotFound
	}
	f, err := scanFlow(d.pool.QueryRow(ctx, `SELECT `+flowSelectCols+` `+flowFromJoin+`
		WHERE f.workspace_id = $1 AND (f.id = $2 OR UPPER(f.code) = UPPER($2))
		ORDER BY (f.id = $2) DESC LIMIT 1`, workspaceID, idOrCode))
	if err != nil {
		return protocol.Flow{}, mapNotFound(err)
	}
	batch := []protocol.Flow{f}
	if err := d.hydrateFlows(ctx, batch); err != nil {
		return protocol.Flow{}, err
	}
	return batch[0], nil
}

// hydrateFlows batch-loads steps, edges, linked issues (with their PR links) and threads, then
// derives every step's status and the flow rollups.
func (d *DB) hydrateFlows(ctx context.Context, flows []protocol.Flow) error {
	if len(flows) == 0 {
		return nil
	}
	ids := make([]string, len(flows))
	idx := make(map[string]int, len(flows))
	for i := range flows {
		ids[i] = flows[i].ID
		idx[flows[i].ID] = i
	}
	type stepRow struct {
		flowID, issueID, threadID string
		step                      protocol.FlowStep
		updated                   time.Time
	}
	rows, err := d.pool.Query(ctx, `
		SELECT s.id, s.flow_id, s.key, s.title, s.position, COALESCE(s.status_override, ''), s.note,
			COALESCE(s.issue_id, ''), COALESCE(s.thread_id, ''), s.started_at, s.finished_at, s.updated_at
		FROM flow_steps s
		WHERE s.flow_id = ANY($1)
		ORDER BY s.position ASC, s.key ASC`, ids)
	if err != nil {
		return fmt.Errorf("load flow steps: %w", err)
	}
	var steps []stepRow
	stepKeyByID := make(map[string]string)
	for rows.Next() {
		var r stepRow
		var override string
		var startedAt, finishedAt *time.Time
		var updatedAt time.Time
		if err := rows.Scan(&r.step.ID, &r.flowID, &r.step.Key, &r.step.Title, &r.step.Position, &override,
			&r.step.Note, &r.issueID, &r.threadID, &startedAt, &finishedAt, &updatedAt); err != nil {
			rows.Close()
			return fmt.Errorf("scan flow step: %w", err)
		}
		r.step.Override = protocol.NormalizeFlowStepStatus(override) // folds pre-036 values (blocked, working, …)
		if startedAt != nil {
			r.step.StartedAt = formatTS(*startedAt)
		}
		if finishedAt != nil {
			r.step.FinishedAt = formatTS(*finishedAt)
		}
		r.step.UpdatedAt = formatTS(updatedAt)
		r.updated = updatedAt
		r.step.After = []string{}
		stepKeyByID[r.step.ID] = r.step.Key
		steps = append(steps, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate flow steps: %w", err)
	}

	afterByStep := make(map[string][]string)
	edgeRows, err := d.pool.Query(ctx, `SELECT from_step_id, to_step_id FROM flow_edges WHERE flow_id = ANY($1)`, ids)
	if err != nil {
		return fmt.Errorf("load flow edges: %w", err)
	}
	for edgeRows.Next() {
		var from, to string
		if err := edgeRows.Scan(&from, &to); err != nil {
			edgeRows.Close()
			return fmt.Errorf("scan flow edge: %w", err)
		}
		if k, ok := stepKeyByID[from]; ok {
			afterByStep[to] = append(afterByStep[to], k)
		}
	}
	edgeRows.Close()
	if err := edgeRows.Err(); err != nil {
		return fmt.Errorf("iterate flow edges: %w", err)
	}

	var issueIDs, threadIDs []string
	for _, r := range steps {
		if r.issueID != "" {
			issueIDs = append(issueIDs, r.issueID)
		}
		if r.threadID != "" {
			threadIDs = append(threadIDs, r.threadID)
		}
	}
	issues := make(map[string]protocol.Issue)
	if len(issueIDs) > 0 {
		irows, err := d.pool.Query(ctx, `SELECT `+issueSelectCols+` FROM issues WHERE id = ANY($1)`, issueIDs)
		if err != nil {
			return fmt.Errorf("load flow issues: %w", err)
		}
		var list []protocol.Issue
		for irows.Next() {
			iss, err := scanIssue(irows)
			if err != nil {
				irows.Close()
				return fmt.Errorf("scan flow issue: %w", err)
			}
			list = append(list, iss)
		}
		irows.Close()
		if err := irows.Err(); err != nil {
			return fmt.Errorf("iterate flow issues: %w", err)
		}
		if err := d.hydrateIssues(ctx, list); err != nil {
			return err
		}
		for _, iss := range list {
			issues[iss.ID] = iss
			// The issue's assignee rides along with the step threads (one query for both).
			if iss.AssignedThreadID != "" {
				threadIDs = append(threadIDs, iss.AssignedThreadID)
			}
		}
	}
	issueActivity, err := d.issueLastEventAt(ctx, issueIDs)
	if err != nil {
		return err
	}
	threads := make(map[string]protocol.FlowStepThreadRef)
	threadActivity := make(map[string]time.Time)
	if len(threadIDs) > 0 {
		trows, err := d.pool.Query(ctx, `
			SELECT id, code, title, status, model_key, archived, last_activity_at
			FROM threads WHERE id = ANY($1)`, threadIDs)
		if err != nil {
			return fmt.Errorf("load flow threads: %w", err)
		}
		for trows.Next() {
			var t protocol.FlowStepThreadRef
			var status string
			var last time.Time
			if err := trows.Scan(&t.ID, &t.Code, &t.Title, &status, &t.ModelKey, &t.Archived, &last); err != nil {
				trows.Close()
				return fmt.Errorf("scan flow thread: %w", err)
			}
			t.Status = protocol.ThreadStatus(status)
			t.LastActivityAt = formatTS(last)
			threads[t.ID] = t
			threadActivity[t.ID] = last
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return fmt.Errorf("iterate flow threads: %w", err)
		}
	}

	lastActivity := make(map[string]time.Time)
	stepActivity := make(map[string]flowStepActivity, len(steps))
	for _, r := range steps {
		st := r.step
		captainID := ""
		if i, ok := idx[r.flowID]; ok {
			captainID = flows[i].CaptainID
		}
		stepActivity[st.ID] = stepActivityOf(r.updated, issues[r.issueID], issueActivity[r.issueID], r.threadID, captainID, threads, threadActivity)
		if a := afterByStep[st.ID]; len(a) > 0 {
			sort.Strings(a)
			st.After = a
		}
		if iss, ok := issues[r.issueID]; ok {
			st.Issue = &protocol.FlowStepIssueRef{
				ID: iss.ID, Code: iss.Code, Title: iss.Title, Status: iss.Status, NeedsYou: iss.NeedsYou,
				SubIssueCount: iss.SubIssueCount, SubIssueDoneCount: iss.SubIssueDoneCount, PRCount: iss.PRCount,
			}
			if th, ok := threads[iss.AssignedThreadID]; ok {
				cp := th
				st.Issue.Assignee = &cp
			}
			for _, l := range iss.Links {
				if l.Kind == protocol.IssueLinkPR && l.PRURL != "" {
					st.PRs = append(st.PRs, protocol.FlowStepPR{Repo: l.Repo, Number: l.PRNumber, URL: l.PRURL})
				}
			}
		}
		if th, ok := threads[r.threadID]; ok {
			cp := th
			st.Thread = &cp
			if t := threadActivity[r.threadID]; t.After(lastActivity[r.flowID]) {
				lastActivity[r.flowID] = t
			}
		}
		if i, ok := idx[r.flowID]; ok {
			flows[i].Steps = append(flows[i].Steps, st)
		}
	}
	if err := d.hydrateFlowProposals(ctx, flows, ids, idx); err != nil {
		return err
	}
	now, idleAfter := time.Now(), d.FlowIdleAfter()
	for i := range flows {
		deriveFlowStatuses(&flows[i])
		for j := range flows[i].Steps {
			st := &flows[i].Steps[j]
			st.Idle = deriveStepIdle(flows[i].State, *st, stepActivity[st.ID], now, idleAfter)
		}
		if t, ok := lastActivity[flows[i].ID]; ok {
			if t.UTC().Format(time.RFC3339Nano) > flows[i].UpdatedAt {
				flows[i].LastActivityAt = formatTS(t)
			}
		}
	}
	return nil
}

// stepActivityOf gathers what decides whether a step sits idle (TON-205): its own last change,
// its issue's (fields, plus comments, links and status changes through issue events), and its
// crew threads' activity and liveness. The captain is never crew: its turns say nothing about
// this step.
func stepActivityOf(stepUpdated time.Time, iss protocol.Issue, issueEvent time.Time, threadID, captainID string,
	threads map[string]protocol.FlowStepThreadRef, threadActivity map[string]time.Time) flowStepActivity {
	act := flowStepActivity{Last: stepUpdated}
	bump := func(t time.Time) {
		if t.After(act.Last) {
			act.Last = t
		}
	}
	if iss.ID != "" {
		if t, err := time.Parse(time.RFC3339Nano, iss.UpdatedAt); err == nil {
			bump(t)
		}
		bump(issueEvent)
	}
	crew, released := 0, 0
	for i, tid := range []string{threadID, iss.AssignedThreadID} {
		if tid == "" || tid == captainID || (i == 1 && tid == threadID) {
			continue
		}
		th, ok := threads[tid]
		if !ok {
			continue
		}
		crew++
		bump(threadActivity[tid])
		switch {
		case th.Archived:
			released++
		case isLiveCrewStatus(th.Status):
			act.Live = true
		}
	}
	act.Released = crew > 0 && released == crew
	return act
}

// issueLastEventAt returns each issue's latest issue event (comments, links, status changes).
func (d *DB) issueLastEventAt(ctx context.Context, issueIDs []string) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(issueIDs))
	if len(issueIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT issue_id, MAX(created_at) FROM issue_events WHERE issue_id = ANY($1) GROUP BY issue_id`, issueIDs)
	if err != nil {
		return nil, fmt.Errorf("load flow issue activity: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("scan flow issue activity: %w", err)
		}
		out[id] = at
	}
	return out, rows.Err()
}

// flowEventWriter appends flow_events rows inside the write's transaction.
type flowEventWriter struct {
	tx          pgx.Tx
	flowID      string
	workspaceID string
	actor       IssueActor
	now         time.Time
	seq         int
}

func (w *flowEventWriter) emit(ctx context.Context, kind protocol.FlowEventKind, stepKey, from, to string) error {
	at := w.now.Add(time.Duration(w.seq) * time.Microsecond)
	w.seq++
	_, err := w.tx.Exec(ctx, `
		INSERT INTO flow_events (id, flow_id, workspace_id, kind, actor_kind, actor_id, actor_name,
			step_key, from_value, to_value, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		uuid.NewString(), w.flowID, w.workspaceID, string(kind), string(w.actor.Kind),
		strings.TrimSpace(w.actor.ID), strings.TrimSpace(w.actor.Name), stepKey, from, to, at)
	if err != nil {
		return fmt.Errorf("insert flow event: %w", err)
	}
	return nil
}

// CreateFlow allocates the next FL-n code and inserts the flow with its steps and edges.
func (d *DB) CreateFlow(ctx context.Context, in NewFlow) (protocol.Flow, error) {
	if in.WorkspaceID == "" {
		in.WorkspaceID = DefaultWorkspaceID
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return protocol.Flow{}, flowInvalid("flow title is required")
	}
	if strings.TrimSpace(in.CaptainID) == "" {
		return protocol.Flow{}, flowInvalid("flow captain is required")
	}
	if len(in.Steps) > MaxFlowSteps {
		return protocol.Flow{}, flowInvalid("a flow has at most %d steps", MaxFlowSteps)
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Flow{}, fmt.Errorf("begin create flow tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var num int
	if err := tx.QueryRow(ctx, `
		UPDATE workspaces SET next_flow_number = next_flow_number + 1
		WHERE id = $1 RETURNING next_flow_number - 1`, in.WorkspaceID).Scan(&num); err != nil {
		return protocol.Flow{}, mapNotFound(err)
	}
	code := fmt.Sprintf("FL-%d", num)
	for {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM flows WHERE workspace_id = $1 AND code = $2)`,
			in.WorkspaceID, code).Scan(&exists); err != nil {
			return protocol.Flow{}, fmt.Errorf("check flow code: %w", err)
		}
		if !exists {
			break
		}
		num++
		code = fmt.Sprintf("FL-%d", num)
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET next_flow_number = $2 WHERE id = $1`, in.WorkspaceID, num+1); err != nil {
			return protocol.Flow{}, fmt.Errorf("advance flow counter: %w", err)
		}
	}

	actor := issueActorFromContext(ctx)
	now := time.Now().UTC()
	id := uuid.NewString()
	reqTurnIndex := in.RequestTurnIndex
	if strings.TrimSpace(in.RequestTurnID) == "" {
		reqTurnIndex = -1
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO flows (id, workspace_id, captain_id, code, number, title, summary,
			request_text, request_thread_id, request_turn_id, request_turn_index, request_at,
			state, created_by_kind, created_by_id, created_by_name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'active', $13, $14, $15, $16, $16)`,
		id, in.WorkspaceID, in.CaptainID, code, num, title, strings.TrimSpace(in.Summary),
		strings.TrimSpace(in.RequestText), nullableString(in.RequestThreadID), strings.TrimSpace(in.RequestTurnID),
		reqTurnIndex, in.RequestAt, string(actor.Kind), actor.ID, actor.Name, now); err != nil {
		return protocol.Flow{}, fmt.Errorf("insert flow: %w", err)
	}
	w := &flowEventWriter{tx: tx, flowID: id, workspaceID: in.WorkspaceID, actor: actor, now: now}
	if err := w.emit(ctx, protocol.FlowEventCreated, "", "", title); err != nil {
		return protocol.Flow{}, err
	}
	if err := applyFlowStepsTx(ctx, tx, w, id, in.Steps, false, true); err != nil {
		return protocol.Flow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Flow{}, fmt.Errorf("commit create flow: %w", err)
	}
	return d.GetFlow(ctx, in.WorkspaceID, id)
}

type storedStep struct {
	id, key, title, override, note, issueID, threadID string
	position                                          int
	after                                             []string
}

func loadStepsTx(ctx context.Context, tx pgx.Tx, flowID string) (map[string]*storedStep, []string, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, key, title, position, COALESCE(status_override, ''), note,
			COALESCE(issue_id, ''), COALESCE(thread_id, '')
		FROM flow_steps WHERE flow_id = $1 ORDER BY position ASC, key ASC`, flowID)
	if err != nil {
		return nil, nil, fmt.Errorf("load flow steps: %w", err)
	}
	byKey := make(map[string]*storedStep)
	var order []string
	byID := make(map[string]*storedStep)
	for rows.Next() {
		s := &storedStep{}
		if err := rows.Scan(&s.id, &s.key, &s.title, &s.position, &s.override, &s.note, &s.issueID, &s.threadID); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan flow step: %w", err)
		}
		byKey[s.key] = s
		byID[s.id] = s
		order = append(order, s.key)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	erows, err := tx.Query(ctx, `SELECT from_step_id, to_step_id FROM flow_edges WHERE flow_id = $1`, flowID)
	if err != nil {
		return nil, nil, fmt.Errorf("load flow edges: %w", err)
	}
	for erows.Next() {
		var from, to string
		if err := erows.Scan(&from, &to); err != nil {
			erows.Close()
			return nil, nil, err
		}
		if f, ok := byID[from]; ok {
			if t, ok := byID[to]; ok {
				t.after = append(t.after, f.key)
			}
		}
	}
	erows.Close()
	return byKey, order, erows.Err()
}

// applyFlowStepsTx upserts steps by key and rewrites edges. With prune, stored steps absent
// from specs are removed. creating=true writes step_added events without the noise of per-field
// changes.
func applyFlowStepsTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string, specs []FlowStepInput, prune, creating bool) error {
	byKey, order, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(specs))
	maxPos := 0
	for _, s := range byKey {
		if s.position > maxPos {
			maxPos = s.position
		}
	}
	// Validate keys and the resulting graph before writing anything.
	finalAfter := make(map[string][]string, len(byKey)+len(specs))
	for k, s := range byKey {
		finalAfter[k] = append([]string(nil), s.after...)
	}
	for i := range specs {
		sp := &specs[i]
		sp.Key = NormalizeFlowStepKey(sp.Key)
		if sp.Key == "" {
			return flowInvalid("step %d: key is required (letters, digits, '-')", i+1)
		}
		if seen[sp.Key] {
			return flowInvalid("step %q is listed twice", sp.Key)
		}
		seen[sp.Key] = true
		if _, exists := byKey[sp.Key]; !exists && strings.TrimSpace(sp.Title) == "" {
			return flowInvalid("step %q needs a title", sp.Key)
		}
		if sp.Status != "" {
			st := protocol.NormalizeFlowStepStatus(sp.Status)
			if st != "" && !protocol.IsValidFlowStepOverride(st) {
				return flowInvalid("step %q: invalid status %q (needs_you, todo, in_progress, in_review, done, cancelled, auto)", sp.Key, sp.Status)
			}
		}
		if sp.HasAfter {
			var after []string
			for _, a := range sp.After {
				a = NormalizeFlowStepKey(a)
				if a == "" || a == sp.Key {
					continue
				}
				after = append(after, a)
			}
			finalAfter[sp.Key] = dedupeStrings(after)
		} else if _, ok := finalAfter[sp.Key]; !ok {
			finalAfter[sp.Key] = nil
		}
	}
	if prune {
		for k := range finalAfter {
			if !seen[k] {
				delete(finalAfter, k)
			}
		}
		for k, after := range finalAfter {
			kept := after[:0]
			for _, a := range after {
				if _, ok := finalAfter[a]; ok {
					kept = append(kept, a)
				}
			}
			finalAfter[k] = kept
		}
	}
	if len(finalAfter) > MaxFlowSteps {
		return flowInvalid("a flow has at most %d steps", MaxFlowSteps)
	}
	for k, after := range finalAfter {
		for _, a := range after {
			if _, ok := finalAfter[a]; !ok {
				return flowInvalid("step %q waits on unknown step %q", k, a)
			}
		}
	}
	if at, cyclic := flowHasCycle(finalAfter); cyclic {
		return flowInvalid("steps form a cycle through %q", at)
	}

	now := w.now
	if prune {
		for _, k := range order {
			if seen[k] {
				continue
			}
			if _, err := tx.Exec(ctx, `DELETE FROM flow_steps WHERE id = $1`, byKey[k].id); err != nil {
				return fmt.Errorf("delete flow step: %w", err)
			}
			if err := w.emit(ctx, protocol.FlowEventStepRemoved, k, byKey[k].title, ""); err != nil {
				return err
			}
			delete(byKey, k)
		}
	}
	for _, sp := range specs {
		cur, exists := byKey[sp.Key]
		override := protocol.NormalizeFlowStepStatus(sp.Status)
		if !exists {
			maxPos++
			s := &storedStep{id: uuid.NewString(), key: sp.Key, title: strings.TrimSpace(sp.Title), position: maxPos,
				override: string(override), note: strings.TrimSpace(sp.Note)}
			if sp.IssueID != "-" {
				s.issueID = sp.IssueID
			}
			if sp.ThreadID != "-" {
				s.threadID = sp.ThreadID
			}
			var started *time.Time
			if s.threadID != "" || override == protocol.IssueStatusInProgress {
				started = &now
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO flow_steps (id, flow_id, key, title, position, status_override, note, issue_id, thread_id,
					started_at, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`,
				s.id, flowID, s.key, s.title, s.position, nullableString(s.override), s.note,
				nullableString(s.issueID), nullableString(s.threadID), started, now); err != nil {
				if isUniqueViolation(err) {
					return flowInvalid("step %q already exists", s.key)
				}
				return fmt.Errorf("insert flow step: %w", err)
			}
			byKey[s.key] = s
			if err := w.emit(ctx, protocol.FlowEventStepAdded, s.key, "", s.title); err != nil {
				return err
			}
			if !creating && s.override != "" {
				if err := w.emit(ctx, protocol.FlowEventStepStatus, s.key, "", s.override); err != nil {
					return err
				}
			}
			continue
		}
		patch := StepPatch{}
		if t := strings.TrimSpace(sp.Title); t != "" && t != cur.title {
			patch.Title = &t
		}
		if sp.Status != "" && string(override) != cur.override {
			v := string(override)
			patch.Status = &v
		}
		if sp.HasNote {
			n := strings.TrimSpace(sp.Note)
			patch.Note = &n
		}
		if sp.IssueID != "" {
			v := sp.IssueID
			if v == "-" {
				v = ""
			}
			patch.IssueID = &v
		}
		if sp.ThreadID != "" {
			v := sp.ThreadID
			if v == "-" {
				v = ""
			}
			patch.ThreadID = &v
		}
		if err := updateStepTx(ctx, tx, w, cur, patch); err != nil {
			return err
		}
	}
	// Edges: rewrite for every step whose After was given, keeping others.
	for _, sp := range specs {
		if !sp.HasAfter {
			continue
		}
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, sp.Key, finalAfter[sp.Key], !creating); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE flows SET updated_at = $2 WHERE id = $1`, flowID, now)
	return err
}

func setStepAfterTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string, byKey map[string]*storedStep, key string, after []string, emit bool) error {
	s := byKey[key]
	if s == nil {
		return flowInvalid("unknown step %q", key)
	}
	before := append([]string(nil), s.after...)
	sort.Strings(before)
	next := append([]string(nil), after...)
	sort.Strings(next)
	if strings.Join(before, ",") == strings.Join(next, ",") {
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM flow_edges WHERE flow_id = $1 AND to_step_id = $2`, flowID, s.id); err != nil {
		return fmt.Errorf("clear flow edges: %w", err)
	}
	for _, a := range next {
		pred := byKey[a]
		if pred == nil {
			return flowInvalid("step %q waits on unknown step %q", key, a)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO flow_edges (flow_id, from_step_id, to_step_id) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, flowID, pred.id, s.id); err != nil {
			return fmt.Errorf("insert flow edge: %w", err)
		}
	}
	s.after = next
	if emit {
		return w.emit(ctx, protocol.FlowEventStepDeps, key, strings.Join(before, ","), strings.Join(next, ","))
	}
	return nil
}

// StepPatch is a partial step update; nil keeps the value. IssueID/ThreadID "" clears.
type StepPatch struct {
	Title    *string
	Status   *string
	Note     *string
	IssueID  *string
	ThreadID *string
}

func updateStepTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, cur *storedStep, p StepPatch) error {
	sets := []string{}
	args := []any{cur.id}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if p.Title != nil && strings.TrimSpace(*p.Title) != "" && strings.TrimSpace(*p.Title) != cur.title {
		t := strings.TrimSpace(*p.Title)
		add("title", t)
		if err := w.emit(ctx, protocol.FlowEventStepRenamed, cur.key, cur.title, t); err != nil {
			return err
		}
		cur.title = t
	}
	if p.Status != nil {
		st := protocol.NormalizeFlowStepStatus(*p.Status)
		if st != "" && !protocol.IsValidFlowStepOverride(st) {
			return flowInvalid("invalid status %q (needs_you, todo, in_progress, in_review, done, cancelled, auto)", *p.Status)
		}
		if string(st) != cur.override {
			add("status_override", nullableString(string(st)))
			to := string(st)
			if to == "" {
				to = "auto"
			}
			if err := w.emit(ctx, protocol.FlowEventStepStatus, cur.key, cur.override, to); err != nil {
				return err
			}
			switch st {
			case protocol.IssueStatusInProgress:
				sets = append(sets, "started_at = COALESCE(started_at, NOW())", "finished_at = NULL")
			case protocol.IssueStatusDone, protocol.IssueStatusCancelled:
				sets = append(sets, "finished_at = COALESCE(finished_at, NOW())")
			case "":
				sets = append(sets, "finished_at = NULL")
			}
			cur.override = string(st)
		}
	}
	if p.Note != nil {
		n := strings.TrimSpace(*p.Note)
		if n != cur.note {
			add("note", n)
			if n != "" {
				if err := w.emit(ctx, protocol.FlowEventStepNote, cur.key, "", n); err != nil {
					return err
				}
			}
			cur.note = n
		}
	}
	if p.IssueID != nil && strings.TrimSpace(*p.IssueID) != cur.issueID {
		v := strings.TrimSpace(*p.IssueID)
		add("issue_id", nullableString(v))
		code, _ := issueRefTx(ctx, tx, v)
		from, _ := issueRefTx(ctx, tx, cur.issueID)
		if err := w.emit(ctx, protocol.FlowEventStepLinked, cur.key, from, code); err != nil {
			return err
		}
		cur.issueID = v
	}
	if p.ThreadID != nil && strings.TrimSpace(*p.ThreadID) != cur.threadID {
		v := strings.TrimSpace(*p.ThreadID)
		add("thread_id", nullableString(v))
		if v != "" {
			sets = append(sets, "started_at = COALESCE(started_at, NOW())")
		}
		code, _ := threadRefTx(ctx, tx, v)
		from, _ := threadRefTx(ctx, tx, cur.threadID)
		if err := w.emit(ctx, protocol.FlowEventStepLinked, cur.key, from, code); err != nil {
			return err
		}
		cur.threadID = v
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at = NOW()")
	_, err := tx.Exec(ctx, `UPDATE flow_steps SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	if err != nil {
		return fmt.Errorf("update flow step: %w", err)
	}
	return nil
}

func (d *DB) beginFlowWrite(ctx context.Context, flowID string) (pgx.Tx, *flowEventWriter, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("begin flow tx: %w", err)
	}
	var wsID string
	if err := tx.QueryRow(ctx, `SELECT workspace_id FROM flows WHERE id = $1 FOR UPDATE`, flowID).Scan(&wsID); err != nil {
		_ = tx.Rollback(ctx)
		return nil, nil, mapNotFound(err)
	}
	w := &flowEventWriter{tx: tx, flowID: flowID, workspaceID: wsID, actor: issueActorFromContext(ctx), now: time.Now().UTC()}
	return tx, w, nil
}

// ApplyFlowSpec upserts steps by key (and with prune removes the rest), optionally renaming the
// flow or replacing its summary, in one transaction.
func (d *DB) ApplyFlowSpec(ctx context.Context, flowID string, title, summary *string, steps []FlowStepInput, prune bool) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := updateFlowFieldsTx(ctx, tx, w, title, summary, nil); err != nil {
		return err
	}
	if err := applyFlowStepsTx(ctx, tx, w, flowID, steps, prune, false); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpdateFlow changes a flow's title, summary or state.
func (d *DB) UpdateFlow(ctx context.Context, flowID string, title, summary, state *string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := updateFlowFieldsTx(ctx, tx, w, title, summary, state); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func updateFlowFieldsTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, title, summary, state *string) error {
	var curTitle, curSummary, curState string
	if err := tx.QueryRow(ctx, `SELECT title, summary, state FROM flows WHERE id = $1`, w.flowID).
		Scan(&curTitle, &curSummary, &curState); err != nil {
		return mapNotFound(err)
	}
	sets := []string{}
	args := []any{w.flowID}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if title != nil {
		t := strings.TrimSpace(*title)
		if t == "" {
			return flowInvalid("flow title cannot be empty")
		}
		if t != curTitle {
			add("title", t)
			if err := w.emit(ctx, protocol.FlowEventRenamed, "", curTitle, t); err != nil {
				return err
			}
		}
	}
	if summary != nil {
		s := strings.TrimSpace(*summary)
		if s != curSummary {
			add("summary", s)
			if s != "" {
				if err := w.emit(ctx, protocol.FlowEventSummary, "", "", s); err != nil {
					return err
				}
			}
		}
	}
	if state != nil {
		st := protocol.NormalizeFlowState(*state)
		if !protocol.IsValidFlowState(st) {
			return flowInvalid("invalid flow state %q (active, done, cancelled)", *state)
		}
		if string(st) != curState {
			add("state", string(st))
			if st == protocol.FlowStateActive {
				sets = append(sets, "closed_at = NULL")
			} else {
				sets = append(sets, "closed_at = NOW()")
			}
			if err := w.emit(ctx, protocol.FlowEventStateChanged, "", curState, string(st)); err != nil {
				return err
			}
		}
	}
	sets = append(sets, "updated_at = NOW()")
	_, err := tx.Exec(ctx, `UPDATE flows SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	return err
}

// UpdateFlowStep patches one step. after (when non-nil) replaces its predecessors; before lists
// steps that should now also wait on it.
func (d *DB) UpdateFlowStep(ctx context.Context, flowID, key string, patch StepPatch, after *[]string, before []string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	byKey, _, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	key = NormalizeFlowStepKey(key)
	cur := byKey[key]
	if cur == nil {
		return ErrNotFound
	}
	if err := updateStepTx(ctx, tx, w, cur, patch); err != nil {
		return err
	}
	if err := rewireTx(ctx, tx, w, flowID, byKey, key, after, before); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AddFlowStep inserts one step (after/before wire it into the graph).
func (d *DB) AddFlowStep(ctx context.Context, flowID string, spec FlowStepInput, before []string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	key := NormalizeFlowStepKey(spec.Key)
	if key == "" {
		key = NormalizeFlowStepKey(spec.Title)
	}
	spec.Key = key
	byKey, _, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	if _, exists := byKey[key]; exists {
		return flowInvalid("step %q already exists (use `galaxia flows step set`)", key)
	}
	if err := applyFlowStepsTx(ctx, tx, w, flowID, []FlowStepInput{spec}, false, false); err != nil {
		return err
	}
	if len(before) > 0 {
		byKey, _, err = loadStepsTx(ctx, tx, flowID)
		if err != nil {
			return err
		}
		if err := rewireTx(ctx, tx, w, flowID, byKey, key, nil, before); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// rewireTx sets key's predecessors (after != nil) and makes each step in before wait on key.
// Inserting between a step and its successor ("--after a --before b" where b waits on a) drops
// the now-redundant direct edge a→b so the chain reads a → key → b.
func rewireTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string, byKey map[string]*storedStep, key string, after *[]string, before []string) error {
	graph := make(map[string][]string, len(byKey))
	for k, s := range byKey {
		graph[k] = append([]string(nil), s.after...)
	}
	if after != nil {
		var next []string
		for _, a := range *after {
			a = NormalizeFlowStepKey(a)
			if a == "" || a == key {
				continue
			}
			if _, ok := byKey[a]; !ok {
				return flowInvalid("unknown step %q", a)
			}
			next = append(next, a)
		}
		graph[key] = dedupeStrings(next)
	}
	changedBefore := map[string]bool{}
	for _, b := range before {
		b = NormalizeFlowStepKey(b)
		if b == "" || b == key {
			continue
		}
		if _, ok := byKey[b]; !ok {
			return flowInvalid("unknown step %q", b)
		}
		preds := graph[b]
		var kept []string
		for _, p := range preds {
			if containsString(graph[key], p) {
				continue // a→b becomes a→key→b
			}
			kept = append(kept, p)
		}
		graph[b] = dedupeStrings(append(kept, key))
		changedBefore[b] = true
	}
	if at, cyclic := flowHasCycle(graph); cyclic {
		return flowInvalid("that would make a cycle through %q", at)
	}
	if after != nil {
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, key, graph[key], true); err != nil {
			return err
		}
	}
	for b := range changedBefore {
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, b, graph[b], true); err != nil {
			return err
		}
	}
	return nil
}

// RemoveFlowStep deletes a step; its successors inherit its predecessors so the chain stays
// connected (a → x → b becomes a → b).
func (d *DB) RemoveFlowStep(ctx context.Context, flowID, key string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	byKey, _, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	key = NormalizeFlowStepKey(key)
	cur := byKey[key]
	if cur == nil {
		return ErrNotFound
	}
	for k, s := range byKey {
		if k == key || !containsString(s.after, key) {
			continue
		}
		var next []string
		for _, a := range s.after {
			if a != key {
				next = append(next, a)
			}
		}
		next = dedupeStrings(append(next, cur.after...))
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, k, next, false); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM flow_steps WHERE id = $1`, cur.id); err != nil {
		return fmt.Errorf("delete flow step: %w", err)
	}
	if err := w.emit(ctx, protocol.FlowEventStepRemoved, key, cur.title, ""); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteFlow removes a flow and everything under it.
func (d *DB) DeleteFlow(ctx context.Context, flowID string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM flows WHERE id = $1`, flowID)
	if err != nil {
		return fmt.Errorf("delete flow: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListFlowEvents returns a flow's timeline, oldest first (newest 300).
func (d *DB) ListFlowEvents(ctx context.Context, flowID string) ([]protocol.FlowEvent, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, flow_id, kind, actor_kind, actor_id, actor_name, step_key, from_value, to_value, created_at
		FROM (
			SELECT * FROM flow_events WHERE flow_id = $1 ORDER BY created_at DESC LIMIT 300
		) e ORDER BY created_at ASC`, flowID)
	if err != nil {
		return nil, fmt.Errorf("list flow events: %w", err)
	}
	defer rows.Close()
	out := []protocol.FlowEvent{}
	for rows.Next() {
		var e protocol.FlowEvent
		var kind, actorKind string
		var at time.Time
		if err := rows.Scan(&e.ID, &e.FlowID, &kind, &actorKind, &e.ActorID, &e.ActorName, &e.StepKey, &e.From, &e.To, &at); err != nil {
			return nil, fmt.Errorf("scan flow event: %w", err)
		}
		e.Kind = protocol.FlowEventKind(kind)
		e.ActorKind = protocol.IssueActorKind(actorKind)
		e.CreatedAt = formatTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// FlowStepRef names a flow step a thread is linked to (for the crew brief).
type FlowStepRef struct {
	FlowID    string
	FlowCode  string
	FlowTitle string
	StepKey   string
	StepTitle string
	After     []string
	Next      []string
}

// ListFlowStepsForThread returns the active flow steps linked to a thread, with the step's
// predecessors and successors (keys).
func (d *DB) ListFlowStepsForThread(ctx context.Context, threadID string) ([]FlowStepRef, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT f.id, f.code, f.title, s.key, s.title,
			COALESCE((SELECT array_agg(p.key ORDER BY p.key) FROM flow_edges e JOIN flow_steps p ON p.id = e.from_step_id WHERE e.to_step_id = s.id), '{}'),
			COALESCE((SELECT array_agg(n.key ORDER BY n.key) FROM flow_edges e JOIN flow_steps n ON n.id = e.to_step_id WHERE e.from_step_id = s.id), '{}')
		FROM flow_steps s JOIN flows f ON f.id = s.flow_id
		WHERE s.thread_id = $1 AND f.state = 'active'
		ORDER BY f.number ASC, s.position ASC`, threadID)
	if err != nil {
		return nil, fmt.Errorf("flow steps for thread: %w", err)
	}
	defer rows.Close()
	var out []FlowStepRef
	for rows.Next() {
		var r FlowStepRef
		if err := rows.Scan(&r.FlowID, &r.FlowCode, &r.FlowTitle, &r.StepKey, &r.StepTitle, &r.After, &r.Next); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestOwnerTurn returns the newest turn of a thread a person sent, for a flow's request
// quote: typed by the owner (no source), or, in an integration thread (withConnector), a chat
// message delivered by a connector. Crew updates and agent messages never count.
func (d *DB) LatestOwnerTurn(ctx context.Context, threadID string, withConnector bool) (id string, index int, message string, at time.Time, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT id, turn_index, user_message, created_at
		FROM turns
		WHERE thread_id = $1 AND user_message <> ''
		  AND (source IS NULL OR ($2 AND source->>'kind' = 'connector'))
		ORDER BY turn_index DESC, created_at DESC
		LIMIT 1`, threadID, withConnector).Scan(&id, &index, &message, &at)
	if err != nil {
		return "", 0, "", time.Time{}, mapNotFound(err)
	}
	return id, index, message, at, nil
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ListActiveFlowsForIdleSweep returns active flows in every workspace, hydrated (so steps carry
// Idle), for the idle-step nudge (TON-205). Bounded: a flow is a readable plan, and a server
// carries few active ones.
func (d *DB) ListActiveFlowsForIdleSweep(ctx context.Context, limit int) ([]protocol.Flow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := d.pool.Query(ctx, `SELECT `+flowSelectCols+` `+flowFromJoin+`
		WHERE f.state = 'active'
		ORDER BY f.updated_at DESC, f.number DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list active flows: %w", err)
	}
	var out []protocol.Flow
	for rows.Next() {
		f, err := scanFlow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan flow: %w", err)
		}
		out = append(out, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate flows: %w", err)
	}
	if err := d.hydrateFlows(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// FlowIdleClaim is one idle step the sweep wants to nudge about: its key and the start of its
// idle window (the step's last activity).
type FlowIdleClaim struct {
	Key   string
	Since time.Time
}

// ClaimFlowIdleNudges records a nudge for each idle step that is due and returns the keys it
// claimed (TON-205). A step is due once per idle window: the window starts at the step's last
// activity, so any change on the step, its issue or its crew opens a new one. A person talking
// to the captain (humanAt) after the last nudge re-arms it, due again once the step has stayed
// idle for `after` past that turn. The flow row lock makes the claim atomic across server
// generations; the nudge leaves a `step_idle` event in the flow's timeline and touches neither
// the flow's nor the step's updated_at, so it never resets the clock.
func (d *DB) ClaimFlowIdleNudges(ctx context.Context, flowID string, claims []FlowIdleClaim, humanAt, now time.Time, after time.Duration) ([]string, error) {
	if len(claims) == 0 {
		return nil, nil
	}
	ctx = WithIssueActor(ctx, IssueActor{Kind: protocol.IssueActorSystem, Name: "galaxia"})
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var claimed []string
	for _, c := range claims {
		key := NormalizeFlowStepKey(c.Key)
		if key == "" {
			continue
		}
		var last *time.Time
		if err := tx.QueryRow(ctx, `SELECT MAX(created_at) FROM flow_events
			WHERE flow_id = $1 AND kind = $2 AND step_key = $3 AND created_at >= $4`,
			flowID, string(protocol.FlowEventStepIdle), key, c.Since).Scan(&last); err != nil {
			return nil, fmt.Errorf("check idle nudge: %w", err)
		}
		if !FlowIdleNudgeDue(last, humanAt, now, after) {
			continue
		}
		if err := w.emit(ctx, protocol.FlowEventStepIdle, key, "", formatTS(c.Since)); err != nil {
			return nil, err
		}
		claimed = append(claimed, key)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit idle nudges: %w", err)
	}
	return claimed, nil
}

// FlowIdleNudgeDue: an idle step not yet nudged in its window is due; one already nudged is due
// again only after a person talked to the captain since, and the step stayed idle `after` past it.
func FlowIdleNudgeDue(lastNudge *time.Time, humanAt, now time.Time, after time.Duration) bool {
	if lastNudge == nil {
		return true
	}
	return humanAt.After(*lastNudge) && now.Sub(humanAt) >= after
}

// LastHumanTurnAt is when a person last started a turn on the thread (turns without a source:
// no wake, crew update, automation or connector). Zero when none.
func (d *DB) LastHumanTurnAt(ctx context.Context, threadID string) (time.Time, error) {
	var at *time.Time
	if err := d.pool.QueryRow(ctx, `SELECT MAX(created_at) FROM turns WHERE thread_id = $1 AND source IS NULL`, threadID).Scan(&at); err != nil {
		return time.Time{}, fmt.Errorf("last human turn: %w", err)
	}
	if at == nil {
		return time.Time{}, nil
	}
	return *at, nil
}
