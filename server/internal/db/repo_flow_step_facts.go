package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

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

// flowHeldByReopenSQL: the latest reopen of f was not ton618's (a person, the captain), and the
// durable history shows no open work since. Open work after the reopen r is any of:
//
//   - a linked issue entered an open status (status_changed to anything but done or cancelled),
//     on a step that follows its issue (no pin, or a stale one);
//
//   - a linked crew thread (the step's own or its issue's assignee, never the captain) started a
//     turn;
//
//   - a step got an explicit open status (step_status to anything but done or cancelled), or an
//     open step was added.
//
//   - a pin was cleared (auto) while the step's issue was open at that moment (its status then,
//     read from the issue's own status history), or on an unlinked step with live crew;
//
//   - work was already open at the reopen: the reopen write records that in its own transaction
//     (reopened_open, recordReopenedWithOpenWorkTx), so it is part of the reopen's history.
//
// Nothing here depends on the reconciler seeing the open moment: work that opens and finishes
// between two reconciles still counts. Pin housekeeping (step_unpinned, done/cancelled pins, auto
// clears over a closed issue), issue changes hidden by a pin, and title or note edits never count.
const flowHeldByReopenSQL = `COALESCE((
	SELECT r.actor_kind <> 'system' AND NOT (
		EXISTS (SELECT 1 FROM flow_events o WHERE o.flow_id = f.id AND o.kind = 'reopened_open' AND o.created_at >= r.created_at)
		OR EXISTS (SELECT 1 FROM flow_steps s3 JOIN issue_events ie ON ie.issue_id = s3.issue_id
			WHERE s3.flow_id = f.id AND ie.kind = 'status_changed' AND ie.created_at > r.created_at
			  AND ie.to_value NOT IN ('done', 'cancelled')
			  AND (s3.status_override IS NULL OR EXISTS (SELECT 1 FROM steps st WHERE st.sid = s3.id AND st.ps)))
		OR EXISTS (SELECT 1 FROM flow_steps s3
			LEFT JOIN issues i3 ON i3.id = s3.issue_id
			JOIN turns tu ON tu.thread_id IN (s3.thread_id, i3.assigned_thread_id)
			WHERE s3.flow_id = f.id AND tu.thread_id <> f.captain_id AND tu.created_at > r.created_at)
		OR EXISTS (SELECT 1 FROM flow_events x WHERE x.flow_id = f.id AND x.created_at > r.created_at
			AND ((x.kind = 'step_status' AND x.to_value NOT IN ('done', 'cancelled', 'auto'))
				OR (x.kind = 'step_added' AND NOT EXISTS (SELECT 1 FROM flow_steps s4 WHERE s4.flow_id = f.id
					AND s4.key = x.step_key AND s4.status_override IN ('done', 'cancelled')))
				OR (x.kind = 'step_status' AND x.to_value = 'auto' AND EXISTS (
					SELECT 1 FROM flow_steps s5 LEFT JOIN issues i5 ON i5.id = s5.issue_id
					LEFT JOIN threads t5 ON t5.id = s5.thread_id
					WHERE s5.flow_id = f.id AND s5.key = x.step_key AND (
						(i5.id IS NOT NULL AND COALESCE(
							(SELECT ie.to_value FROM issue_events ie WHERE ie.issue_id = i5.id AND ie.kind = 'status_changed'
								AND ie.created_at <= x.created_at ORDER BY ie.created_at DESC LIMIT 1),
							(SELECT ie.from_value FROM issue_events ie WHERE ie.issue_id = i5.id AND ie.kind = 'status_changed'
								AND ie.created_at > x.created_at ORDER BY ie.created_at ASC LIMIT 1),
							i5.status) NOT IN ('done', 'cancelled'))
						OR (i5.id IS NULL AND NOT COALESCE(t5.archived, FALSE)))))))
	)
	FROM flow_events r WHERE r.flow_id = f.id AND r.kind = 'state_changed' AND r.to_value = 'active'
	ORDER BY r.created_at DESC LIMIT 1), FALSE)`

// flowAutoCloseBlockedSQL: a finished flow f stays open while a proposal waits, while it is an
// open outcome's plan, or while a reopen holds it (flowHeldByReopenSQL). Needs the steps CTE
// (stepFactColsSQL) in scope.
const flowAutoCloseBlockedSQL = `(
	EXISTS (SELECT 1 FROM flow_proposals p WHERE p.flow_id = f.id AND p.state = 'pending')
	OR EXISTS (SELECT 1 FROM outcomes o WHERE o.flow_id = f.id AND o.status NOT IN ('completed', 'stopped', 'dismissed'))
	OR ` + flowHeldByReopenSQL + `)`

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

// flowEventReopenedOpen is written by a reopen, in the reopen's own transaction, when the flow had
// unfinished or live work at that moment (see flowHeldByReopenSQL). Never listed in the timeline.
const flowEventReopenedOpen protocol.FlowEventKind = "reopened_open"

// recordReopenedWithOpenWorkTx records, inside the reopen's transaction, whether the flow had open
// work right then: a step not finished, or crew that runs or waits on a person.
func recordReopenedWithOpenWorkTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string) error {
	var open bool
	if err := tx.QueryRow(ctx, `
		WITH steps AS (SELECT `+stepFactColsSQL+` `+flowStepJoinsSQL+` WHERE s.flow_id = $1)
		SELECT EXISTS (SELECT 1 FROM steps WHERE NOT `+stepFinishedSQL+` OR lv OR wt)`, flowID).Scan(&open); err != nil {
		return fmt.Errorf("check open work at reopen: %w", err)
	}
	if !open {
		return nil
	}
	return w.emit(ctx, flowEventReopenedOpen, "", "", "")
}
