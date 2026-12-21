package db

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Step facts (TON-350 review). Display, settling and the sweep must agree on what a step is, so
// every rule that decides whether automation may act lives here once, as SQL over one join:
// s = flow_steps, f = flows, i = the step's issue (visible rows only), t = the step's thread,
// a = the issue's assignee.

const flowStepJoinsSQL = `FROM flow_steps s
	JOIN flows f ON f.id = s.flow_id
	LEFT JOIN issues i ON i.id = s.issue_id AND i.deleted_private_thread_id IS NULL
		AND (i.workstream_id IS NULL OR (i.captain_id = i.workstream_id AND i.assigned_thread_id = i.workstream_id))
	LEFT JOIN threads t ON t.id = s.thread_id
	LEFT JOIN threads a ON a.id = i.assigned_thread_id`

// issueClosedAtSQL is when issue i last became done or cancelled, from immutable evidence only: its
// latest status_changed event into a closed status, else its creation when it was created closed
// (no status event since). NULL when unknown. updated_at is never used: ordinary edits move it.
const issueClosedAtSQL = `COALESCE(
	(SELECT MAX(ie.created_at) FROM issue_events ie
		WHERE ie.issue_id = i.id AND ie.kind = 'status_changed' AND ie.to_value IN ('done', 'cancelled')),
	CASE WHEN NOT EXISTS (SELECT 1 FROM issue_events ie WHERE ie.issue_id = i.id AND ie.kind = 'status_changed')
		THEN i.created_at END)`

// stepPinStaleSQL: the step's open manual status was set by its captain or crew (never a person)
// before its linked issue last closed. Only such a pin may be dropped; a person's pin, one set
// after the close, or one whose order against the close is unknown is a decision and stands.
const stepPinStaleSQL = `(s.status_override IS NOT NULL AND s.status_override NOT IN ('done', 'cancelled')
	AND i.status IN ('done', 'cancelled')
	AND COALESCE((
		SELECT e.actor_kind IN ('bot', 'thread') AND e.created_at < ` + issueClosedAtSQL + `
		FROM flow_events e
		WHERE e.flow_id = s.flow_id AND e.step_key = s.key AND e.kind IN ('step_status', 'step_added')
		ORDER BY e.created_at DESC LIMIT 1), FALSE))`

// stepLiveSQL: a crew thread of the step (its own, or its issue's assignee; never the captain) is
// running.
const stepLiveSQL = `((t.id IS NOT NULL AND t.id <> f.captain_id AND NOT t.archived AND t.status = 'running')
	OR (a.id IS NOT NULL AND a.id <> f.captain_id AND NOT a.archived AND a.status = 'running'))`

// stepWaitingSQL: the step waits on a person: a crew thread awaits an approval, question or plan,
// or its issue has a pending ask.
const stepWaitingSQL = `((t.id IS NOT NULL AND t.id <> f.captain_id AND NOT t.archived AND t.status IN ` + awaitingOwnerThreadStatusesSQL + `)
	OR (a.id IS NOT NULL AND a.id <> f.captain_id AND NOT a.archived AND a.status IN ` + awaitingOwnerThreadStatusesSQL + `)
	OR (i.id IS NOT NULL AND EXISTS (SELECT 1 FROM issue_asks q WHERE q.issue_id = i.id AND q.status = 'pending')))`

// stepFinishedSQL mirrors deriveOneStep for done and cancelled, given the columns ov (override),
// ps (pin stale), lv (live), wt (waiting), iid/ist (issue), tarch (thread archived) and ast
// (assignee status): a finished override; else (no override, or a stale one) a closed issue
// with no live or waiting crew, or a released thread with no issue or a todo issue.
const stepFinishedSQL = `(ov IN ('done', 'cancelled')
	OR ((ov IS NULL OR ps) AND (
		(ist IN ('done', 'cancelled') AND NOT wt AND NOT lv)
		OR (COALESCE(tarch, FALSE) AND (iid IS NULL OR (ist = 'todo' AND COALESCE(ast, '') NOT IN ` + awaitingOwnerThreadStatusesSQL + `))))))`

// stepFactColsSQL selects the raw columns stepFinishedSQL reads, per step.
const stepFactColsSQL = `s.id AS sid, s.flow_id AS fid, s.status_override AS ov, ` + stepPinStaleSQL + ` AS ps,
	` + stepLiveSQL + ` AS lv, ` + stepWaitingSQL + ` AS wt,
	i.id AS iid, i.status AS ist, t.archived AS tarch, a.status AS ast`

// flowReopenedByPersonSQL: a person (actor_kind user, never the captain, crew or ton618) reopened
// f at some point. From then on automation never closes f again: only a person, or the captain's
// explicit `ton flows close`, does (TON-350 review v5 product rule; v6: a captain's reopen keeps
// auto-close). When every step is finished such a
// flow is "awaiting close" and the captain is nudged instead.
const flowReopenedByPersonSQL = `EXISTS (SELECT 1 FROM flow_events r WHERE r.flow_id = f.id
	AND r.kind = 'state_changed' AND r.to_value = 'active' AND r.actor_kind = 'user')`

// flowAutoCloseBlockedSQL: a finished flow f stays open while a proposal waits, while it is an
// open outcome's plan, or for good once a person reopened it (flowReopenedByPersonSQL).
const flowAutoCloseBlockedSQL = `(
	EXISTS (SELECT 1 FROM flow_proposals p WHERE p.flow_id = f.id AND p.state = 'pending')
	OR EXISTS (SELECT 1 FROM outcomes o WHERE o.flow_id = f.id AND o.status NOT IN ('completed', 'stopped', 'dismissed'))
	OR ` + flowReopenedByPersonSQL + `)`

// flowClosedByAutomationSQL: f's latest close was ton618's, so ton618 may reopen it. A close by
// anyone else (a person, the captain's `ton flows close`) stands.
const flowClosedByAutomationSQL = `COALESCE((
	SELECT e.kind = 'auto_closed' FROM flow_events e
	WHERE e.flow_id = f.id AND e.kind IN ('auto_closed', 'state_changed')
	ORDER BY e.created_at DESC LIMIT 1), FALSE)`

// stepFacts is what deriveOneStep needs beyond a step's links.
type stepFacts struct {
	// pinStale: an open pin the captain or crew set before the linked issue closed.
	pinStale bool
	// live: a crew thread runs. waiting: a crew thread or the issue waits on a person.
	live, waiting bool
}

// loadFlowStepFacts reads stepFacts for every step of the flows, keyed by step id.
func (d *DB) loadFlowStepFacts(ctx context.Context, flowIDs []string) (map[string]stepFacts, error) {
	out := make(map[string]stepFacts)
	if len(flowIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT s.id, `+stepPinStaleSQL+`, `+stepLiveSQL+`, `+stepWaitingSQL+`
		`+flowStepJoinsSQL+` WHERE s.flow_id = ANY($1)`, flowIDs)
	if err != nil {
		return nil, fmt.Errorf("load flow step facts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var f stepFacts
		if err := rows.Scan(&id, &f.pinStale, &f.live, &f.waiting); err != nil {
			return nil, fmt.Errorf("scan flow step facts: %w", err)
		}
		out[id] = f
	}
	return out, rows.Err()
}

// threadsWithFinishedTurn returns which threads have completed at least one turn (a crew that
// never did has not "finished its turn", TON-350 L1).
func (d *DB) threadsWithFinishedTurn(ctx context.Context, threadIDs []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(threadIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT x.id FROM unnest($1::text[]) AS x(id)
		WHERE EXISTS (SELECT 1 FROM turns WHERE thread_id = x.id AND status = 'completed')`, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("load crew finished turns: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan crew finished turn: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// flowNudgesDelivered returns, per flow and step key, when ton618 last delivered an idle nudge
// to the captain (TON-350 L2). Only a "delivered" record counts: a claim still in flight, a wake
// that was refused, and rows older binaries wrote (empty marker, delivery unknown) do not. Every
// step_idle row still spends its window (ClaimFlowIdleNudges).
func (d *DB) flowNudgesDelivered(ctx context.Context, flowIDs []string) (map[string]time.Time, error) {
	out := make(map[string]time.Time)
	if len(flowIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT flow_id, step_key, MAX(created_at) FROM flow_events
		WHERE flow_id = ANY($1) AND kind = 'step_idle' AND from_value = 'delivered'
		GROUP BY flow_id, step_key`, flowIDs)
	if err != nil {
		return nil, fmt.Errorf("load delivered flow nudges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var flowID, key string
		var at time.Time
		if err := rows.Scan(&flowID, &key, &at); err != nil {
			return nil, fmt.Errorf("scan delivered flow nudge: %w", err)
		}
		out[flowID+"\x00"+key] = at
	}
	return out, rows.Err()
}

// flowsReopenedByPerson returns which flows a person reopened at some point
// (flowReopenedByPersonSQL).
func (d *DB) flowsReopenedByPerson(ctx context.Context, flowIDs []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(flowIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT flow_id FROM flow_events
		WHERE flow_id = ANY($1) AND kind = 'state_changed' AND to_value = 'active' AND actor_kind = 'user'`, flowIDs)
	if err != nil {
		return nil, fmt.Errorf("load reopened flows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan reopened flow: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// flowBusy: a crew of the flow runs or waits on a person (stepFacts live/waiting).
func flowBusy(f protocol.Flow, facts map[string]stepFacts) bool {
	for _, st := range f.Steps {
		if fx := facts[st.ID]; fx.live || fx.waiting {
			return true
		}
	}
	return false
}

// flowCloseWindowSinceSQL is when f's close window starts (TON-350 review v7): its latest status
// event, from event data only. Status events here are a step status changed, added, removed or
// unpinned; the flow state changed; or a linked issue's status changed. Note and title edits never
// move it. Both the hydrated AwaitingCloseSince and the close-reminder claim (under the flow lock)
// read it, so they always agree.
const flowCloseWindowSinceSQL = `COALESCE(GREATEST(
	(SELECT MAX(e.created_at) FROM flow_events e WHERE e.flow_id = f.id
		AND e.kind IN ('step_status', 'step_added', 'step_removed', 'step_unpinned', 'state_changed')),
	(SELECT MAX(ie.created_at) FROM flow_steps s6 JOIN issue_events ie ON ie.issue_id = s6.issue_id
		WHERE s6.flow_id = f.id AND ie.kind = 'status_changed')), f.created_at)`

// flowCloseWindows returns each flow's close window start (flowCloseWindowSinceSQL).
func (d *DB) flowCloseWindows(ctx context.Context, flowIDs []string) (map[string]time.Time, error) {
	out := make(map[string]time.Time)
	if len(flowIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT f.id, `+flowCloseWindowSinceSQL+` FROM flows f WHERE f.id = ANY($1)`, flowIDs)
	if err != nil {
		return nil, fmt.Errorf("load flow close windows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("scan flow close window: %w", err)
		}
		out[id] = at
	}
	return out, rows.Err()
}
