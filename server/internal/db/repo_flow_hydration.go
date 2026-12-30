package db

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
		args := []any{issueIDs}
		clause := issueViewerSQL(ctx, &args)
		irows, err := d.pool.Query(ctx, `SELECT `+issueSelectColsAliased+` FROM issues i WHERE i.id = ANY($1) AND `+clause, args...)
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

	waking, err := d.threadsWithPendingWake(ctx, threadIDs)
	if err != nil {
		return err
	}
	worked, err := d.threadsWithFinishedTurn(ctx, threadIDs)
	if err != nil {
		return err
	}
	facts, err := d.loadFlowStepFacts(ctx, ids)
	if err != nil {
		return err
	}
	delivered, err := d.flowNudgesDelivered(ctx, ids)
	if err != nil {
		return err
	}
	reopened, err := d.flowsReopenedByPerson(ctx, ids)
	if err != nil {
		return err
	}
	closeWindows, err := d.flowCloseWindows(ctx, ids)
	if err != nil {
		return err
	}
	lastActivity := make(map[string]time.Time)
	stepActivity := make(map[string]flowStepActivity, len(steps))
	for _, r := range steps {
		st := r.step
		captainID := ""
		if i, ok := idx[r.flowID]; ok {
			captainID = flows[i].CaptainID
		}
		act := stepActivityOf(r.updated, issues[r.issueID], issueActivity[r.issueID], r.threadID, captainID, threads, threadActivity)
		// Crew that set a `ton wake` comes back by itself, and crew that never finished a turn may
		// not have started: the long window still applies to both. Only the step's crew counts
		// (its own thread and its issue's assignee, never the captain), the same set
		// stepActivityOf watches.
		if act.Quiet {
			anyWaking, anyWorked := false, false
			for _, tid := range stepCrewIDs(r.threadID, issues[r.issueID].AssignedThreadID, captainID) {
				anyWaking = anyWaking || waking[tid]
				anyWorked = anyWorked || worked[tid]
			}
			act.Quiet = !anyWaking && anyWorked
		}
		stepActivity[st.ID] = act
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
	now, windows := time.Now(), d.FlowIdleWindows()
	for i := range flows {
		deriveFlowStatusesWith(&flows[i], facts)
		readyActivity(flows[i].Steps, stepActivity)
		for j := range flows[i].Steps {
			st := &flows[i].Steps[j]
			st.Idle = deriveStepIdle(flows[i].State, *st, stepActivity[st.ID], now, windows)
			if st.Idle != nil {
				// "The captain has been asked" only once a nudge for this idle window was delivered.
				at, ok := delivered[flows[i].ID+"\x00"+st.Key]
				st.Idle.Nudged = ok && !at.Before(stepActivity[st.ID].Last)
			}
		}
		if t, ok := lastActivity[flows[i].ID]; ok {
			if t.UTC().Format(time.RFC3339Nano) > flows[i].UpdatedAt {
				flows[i].LastActivityAt = formatTS(t)
			}
		}
		// A person reopened it once: ton618 never closes it again; when every step is finished and
		// no crew is at work, it waits for a person (or the captain's explicit close).
		if f := &flows[i]; f.State == protocol.FlowStateActive && f.Complete && reopened[f.ID] && !flowBusy(*f, facts) {
			f.AwaitingClose = true
			f.AwaitingCloseSince = formatTS(closeWindows[f.ID])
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
	crew, released, waiting := 0, 0, 0
	for _, tid := range stepCrewIDs(threadID, iss.AssignedThreadID, captainID) {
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
		case isAwaitingOwnerThreadStatus(string(th.Status)):
			waiting++
		}
	}
	act.Released = crew > 0 && released == crew
	// TON-350: crew that finished its turn (or crashed) runs nothing until someone moves it, so the
	// shorter window applies; crew waiting on the owner, and steps with no crew, keep the long one.
	act.Quiet = crew > 0 && !act.Live && waiting == 0 && !act.Released
	return act
}

// stepCrewIDs is a step's crew: its own thread and its issue's assignee, each once, never the
// captain (it runs for many reasons, so its activity says nothing about this step).
func stepCrewIDs(threadID, assigneeID, captainID string) []string {
	var out []string
	for _, tid := range []string{threadID, assigneeID} {
		if tid != "" && tid != captainID && (len(out) == 0 || out[0] != tid) {
			out = append(out, tid)
		}
	}
	return out
}

// readyActivity starts a ready gate step's clock when its last predecessor moved (TON-350): the
// step itself may have been drawn hours before the work before it finished.
func readyActivity(steps []protocol.FlowStep, acts map[string]flowStepActivity) {
	byKey := make(map[string]string, len(steps))
	for _, st := range steps {
		byKey[st.Key] = st.ID
	}
	for _, st := range steps {
		if !st.Ready {
			continue
		}
		act := acts[st.ID]
		for _, k := range st.After {
			if p, ok := acts[byKey[k]]; ok && p.Last.After(act.Last) {
				act.Last = p.Last
			}
		}
		acts[st.ID] = act
	}
}

// threadsWithPendingWake returns which of the threads have a wake-up still to fire.
func (d *DB) threadsWithPendingWake(ctx context.Context, threadIDs []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(threadIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT thread_id FROM thread_wakeups
		WHERE thread_id = ANY($1) AND status IN ('pending', 'delivering')`, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("load flow crew wake-ups: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan flow crew wake-up: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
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
	IssueID   string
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
		SELECT f.id, f.code, f.title, COALESCE(s.issue_id, ''), s.key, s.title,
			COALESCE((SELECT array_agg(p.key ORDER BY p.key) FROM flow_edges e JOIN flow_steps p ON p.id = e.from_step_id WHERE e.to_step_id = s.id), '{}'),
			COALESCE((SELECT array_agg(n.key ORDER BY n.key) FROM flow_edges e JOIN flow_steps n ON n.id = e.to_step_id WHERE e.from_step_id = s.id), '{}')
		FROM flow_steps s JOIN flows f ON f.id = s.flow_id
		JOIN threads t ON t.id = s.thread_id AND t.workspace_id = f.workspace_id
		WHERE s.thread_id = $1 AND f.state = 'active'
		  AND (t.captain_id IS NULL OR f.captain_id = t.captain_id)
		ORDER BY f.number ASC, s.position ASC`, threadID)
	if err != nil {
		return nil, fmt.Errorf("flow steps for thread: %w", err)
	}
	defer rows.Close()
	var out []FlowStepRef
	for rows.Next() {
		var r FlowStepRef
		if err := rows.Scan(&r.FlowID, &r.FlowCode, &r.FlowTitle, &r.IssueID, &r.StepKey, &r.StepTitle, &r.After, &r.Next); err != nil {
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
