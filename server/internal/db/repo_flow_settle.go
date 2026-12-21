package db

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Flow freshness (TON-350). A flow's steps follow their links, but two things kept a flow saying
// "running" after its work landed: a manual status pinned on a step outlived its issue closing,
// and a flow whose steps were all finished stayed open until someone closed it. SettleFlow fixes
// both, in one place, after any change that can finish work (an issue closing, a step change).
//
// It never finishes work by itself: it only drops pins that an issue's own close made stale, and
// closes a flow whose every step already reads done or cancelled.

// flowSystemActor is who settles flows in the timeline.
var flowSystemActor = IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"}

// FlowSettleResult says what SettleFlow changed.
type FlowSettleResult struct {
	// Unpinned lists the steps whose manual status was dropped.
	Unpinned []string
	// Closed: every step was finished, so the flow was closed.
	Closed bool
	// Reopened: an automatically closed flow had open work again, so it was reopened.
	Reopened bool
}

// Changed reports whether SettleFlow wrote anything.
func (r FlowSettleResult) Changed() bool { return len(r.Unpinned) > 0 || r.Closed || r.Reopened }

// SettleFlow brings one flow up to date with its links, under the flow row lock:
//   - an open manual status (todo, in_progress, in_review, needs_you) on a step whose linked
//     issue is done or cancelled is dropped, so the step follows the issue (step_unpinned);
//   - an active flow whose steps are all done or cancelled is closed (auto_closed), unless it
//     is an open outcome's plan, has pending proposals, or a person reopened it after ton618
//     last closed it;
//   - a flow ton618 closed that has open work again (a step added or reopened) is reopened.
//
// Closed flows a person closed are never touched.
func (d *DB) SettleFlow(ctx context.Context, flowID string) (FlowSettleResult, error) {
	var res FlowSettleResult
	ctx = WithIssueActor(ctx, flowSystemActor)
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM flows WHERE id = $1`, flowID).Scan(&state); err != nil {
		return res, mapNotFound(err)
	}
	if state == string(protocol.FlowStateActive) {
		rows, err := tx.Query(ctx, `
			SELECT s.id, s.key, s.status_override, i.code, i.status
			FROM flow_steps s JOIN issues i ON i.id = s.issue_id
			WHERE s.flow_id = $1 AND s.status_override IS NOT NULL
			  AND s.status_override NOT IN ('done', 'cancelled')
			  AND i.status IN ('done', 'cancelled')
			ORDER BY s.position, s.key`, flowID)
		if err != nil {
			return res, fmt.Errorf("load stale step pins: %w", err)
		}
		type pin struct{ id, key, override, code, status string }
		var pins []pin
		for rows.Next() {
			var p pin
			if err := rows.Scan(&p.id, &p.key, &p.override, &p.code, &p.status); err != nil {
				rows.Close()
				return res, fmt.Errorf("scan stale step pin: %w", err)
			}
			pins = append(pins, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}
		for _, p := range pins {
			if _, err := tx.Exec(ctx, `UPDATE flow_steps SET status_override = NULL,
				finished_at = COALESCE(finished_at, NOW()), updated_at = NOW() WHERE id = $1`, p.id); err != nil {
				return res, fmt.Errorf("drop stale step pin: %w", err)
			}
			if err := w.emit(ctx, protocol.FlowEventStepUnpinned, p.key, p.override, strings.TrimSpace(p.code+" "+p.status)); err != nil {
				return res, err
			}
			res.Unpinned = append(res.Unpinned, p.key)
		}
	}
	finished, total, err := flowFinishedTx(ctx, tx, flowID)
	if err != nil {
		return res, err
	}
	switch {
	case state == string(protocol.FlowStateActive) && total > 0 && finished == total:
		ok, err := flowMayAutoCloseTx(ctx, tx, flowID)
		if err != nil {
			return res, err
		}
		if ok {
			if _, err := tx.Exec(ctx, `UPDATE flows SET state = 'done', closed_at = NOW(), updated_at = NOW() WHERE id = $1`, flowID); err != nil {
				return res, fmt.Errorf("auto-close flow: %w", err)
			}
			if err := w.emit(ctx, protocol.FlowEventAutoClosed, "", state, string(protocol.FlowStateDone)); err != nil {
				return res, err
			}
			res.Closed = true
		}
	case state == string(protocol.FlowStateDone) && finished < total:
		auto, err := flowLastClosedByTon618Tx(ctx, tx, flowID)
		if err != nil {
			return res, err
		}
		if auto {
			if _, err := tx.Exec(ctx, `UPDATE flows SET state = 'active', closed_at = NULL, updated_at = NOW() WHERE id = $1`, flowID); err != nil {
				return res, fmt.Errorf("reopen flow: %w", err)
			}
			if err := w.emit(ctx, protocol.FlowEventStateChanged, "", state, string(protocol.FlowStateActive)); err != nil {
				return res, err
			}
			res.Reopened = true
		}
	}
	if !res.Changed() {
		return res, nil
	}
	if len(res.Unpinned) > 0 && !res.Closed && !res.Reopened {
		if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = $2 WHERE id = $1`, flowID, time.Now().UTC()); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit settle flow: %w", err)
	}
	return res, nil
}

// flowFinishedTx counts the flow's steps and how many read done or cancelled, inside the
// transaction after any pins were dropped. It mirrors deriveOneStep for the finished statuses: a
// finished override; else a finished linked issue; else, with no other override, a released
// (archived) linked thread when there is no issue or the issue is still todo.
func flowFinishedTx(ctx context.Context, tx pgx.Tx, flowID string) (finished, total int, err error) {
	err = tx.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE
			s.status_override IN ('done', 'cancelled')
			OR i.status IN ('done', 'cancelled')
			OR (s.status_override IS NULL AND t.archived AND (i.id IS NULL OR (i.status = 'todo'
				AND COALESCE(a.status, '') NOT IN ('awaiting_approval', 'awaiting_question', 'awaiting_plan')))))
		FROM flow_steps s
		LEFT JOIN issues i ON i.id = s.issue_id
		LEFT JOIN threads t ON t.id = s.thread_id
		LEFT JOIN threads a ON a.id = i.assigned_thread_id
		WHERE s.flow_id = $1`, flowID).Scan(&total, &finished)
	if err != nil {
		return 0, 0, fmt.Errorf("count finished flow steps: %w", err)
	}
	return finished, total, nil
}

// flowMayAutoCloseTx: no pending proposal, not an open outcome's plan, and no person reopened the
// flow since its steps or their issues last changed (a reopen stands until the work moves again,
// so "reopen to add a step" is not undone by the next sweep).
func flowMayAutoCloseTx(ctx context.Context, tx pgx.Tx, flowID string) (bool, error) {
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM flow_proposals WHERE flow_id = $1 AND state = 'pending')
		OR EXISTS (SELECT 1 FROM outcomes WHERE flow_id = $1 AND status NOT IN ('completed', 'stopped', 'dismissed'))
		OR COALESCE((
			SELECT MAX(r.created_at) FROM flow_events r
			WHERE r.flow_id = $1 AND r.kind = 'state_changed' AND r.to_value = 'active' AND r.actor_kind <> 'system'
		) > (
			SELECT GREATEST(MAX(s.updated_at), MAX(i.updated_at)) FROM flow_steps s
			LEFT JOIN issues i ON i.id = s.issue_id WHERE s.flow_id = $1
		), FALSE)`,
		flowID).Scan(&blocked)
	if err != nil {
		return false, fmt.Errorf("check flow auto-close: %w", err)
	}
	return !blocked, nil
}

// flowLastClosedByTon618Tx: the flow's latest close was ton618's (auto_closed after any person's
// state change), so ton618 may reopen it when work comes back.
func flowLastClosedByTon618Tx(ctx context.Context, tx pgx.Tx, flowID string) (bool, error) {
	var auto bool
	err := tx.QueryRow(ctx, `SELECT COALESCE((
		SELECT kind = 'auto_closed' FROM flow_events
		WHERE flow_id = $1 AND kind IN ('auto_closed', 'state_changed')
		ORDER BY created_at DESC LIMIT 1), FALSE)`, flowID).Scan(&auto)
	if err != nil {
		return false, fmt.Errorf("check flow auto-closed: %w", err)
	}
	return auto, nil
}

// FlowSettledFunc is told about every flow SettleFlowsForIssue changed (the server broadcasts it).
type FlowSettledFunc func(flowID string, res FlowSettleResult)

// SetOnFlowSettled registers the callback for flows settled after an issue change.
func (d *DB) SetOnFlowSettled(fn FlowSettledFunc) { d.onFlowSettled.Store(&fn) }

// settleFlowsAfterIssueStatus settles the issue's flows when its status became done or cancelled,
// or left them (an automatically closed flow reopens). Best effort: the issue change already
// committed; a failure is logged, never returned, and the next change or sweep retries.
func (d *DB) settleFlowsAfterIssueStatus(ctx context.Context, issueID string, before, after protocol.IssueStatus) {
	if before == after || (!isClosedIssueStatus(before) && !isClosedIssueStatus(after)) {
		return
	}
	d.SettleFlowsForIssue(context.WithoutCancel(ctx), issueID)
}

// SettleFlowsForIssue settles every flow with a step linked to issueID and reports the changed
// ones to the SetOnFlowSettled callback.
func (d *DB) SettleFlowsForIssue(ctx context.Context, issueID string) {
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT flow_id FROM flow_steps WHERE issue_id = $1`, issueID)
	if err != nil {
		log.Printf("flows: settle after issue %s: %v", issueID, err)
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		res, err := d.SettleFlow(ctx, id)
		if err != nil {
			log.Printf("flows: settle %s after issue %s: %v", id, issueID, err)
			continue
		}
		if fn := d.onFlowSettled.Load(); res.Changed() && fn != nil && *fn != nil {
			(*fn)(id, res)
		}
	}
}

// commitAndSettleFlow commits a plan or step write, then settles the flow (a step marked done may
// finish it; a step added to an automatically closed flow reopens it). Settling is best effort.
func (d *DB) commitAndSettleFlow(ctx context.Context, tx pgx.Tx, flowID string) error {
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if _, err := d.SettleFlow(context.WithoutCancel(ctx), flowID); err != nil {
		log.Printf("flows: settle %s: %v", flowID, err)
	}
	return nil
}

// GetFlowByID loads one flow by id in any workspace, hydrated (system paths: broadcasts, sweeps).
func (d *DB) GetFlowByID(ctx context.Context, flowID string) (protocol.Flow, error) {
	var wsID string
	if err := d.pool.QueryRow(ctx, `SELECT workspace_id FROM flows WHERE id = $1`, flowID).Scan(&wsID); err != nil {
		return protocol.Flow{}, mapNotFound(err)
	}
	return d.GetFlow(ctx, wsID, flowID)
}

// ListUnsettledFlowIDs returns active flows SettleFlow may change: a step still pins an open
// status while its linked issue is closed, or no step is left open (by the same rule as
// flowFinishedTx). SettleFlow decides; this only narrows the sweep. Bounded.
func (d *DB) ListUnsettledFlowIDs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := d.pool.Query(ctx, `
		SELECT f.id FROM flows f
		WHERE f.state = 'active' AND (
			EXISTS (SELECT 1 FROM flow_steps s JOIN issues i ON i.id = s.issue_id
				WHERE s.flow_id = f.id AND s.status_override IS NOT NULL
				  AND s.status_override NOT IN ('done', 'cancelled') AND i.status IN ('done', 'cancelled'))
			OR (EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = f.id)
				AND NOT EXISTS (
					SELECT 1 FROM flow_steps s
					LEFT JOIN issues i ON i.id = s.issue_id
					LEFT JOIN threads t ON t.id = s.thread_id
					LEFT JOIN threads a ON a.id = i.assigned_thread_id
					WHERE s.flow_id = f.id AND NOT (
						COALESCE(s.status_override IN ('done', 'cancelled'), FALSE)
						OR COALESCE(i.status IN ('done', 'cancelled'), FALSE)
						OR (s.status_override IS NULL AND COALESCE(t.archived, FALSE) AND (i.id IS NULL OR (i.status = 'todo'
							AND COALESCE(a.status, '') NOT IN ('awaiting_approval', 'awaiting_question', 'awaiting_plan'))))))))
		ORDER BY f.updated_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list unsettled flows: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan unsettled flow: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
