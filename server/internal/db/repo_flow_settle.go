package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Flow freshness (TON-350). A flow's steps follow their links, but two things kept a flow saying
// "running" after its work landed: a captain's manual status outlived its issue closing, and a
// flow whose steps were all finished stayed open until someone closed it.
//
// Automation stays conservative (TON-350 review). SettleFlow may only:
//   - drop an open pin the captain or crew set before its linked issue closed (step_unpinned);
//   - close a flow whose steps are all done or cancelled with no live work, no one waiting on a
//     person, no pending proposal, no open outcome, and no reopen by a person that nothing has
//     moved since (auto_closed);
//   - reopen a flow it closed itself once work comes back.
//
// Anything a person did wins: their pins, closes and reopens are never undone. The rules live in
// repo_flow_step_facts.go so display, settling and the sweep agree.
//
// Request paths never settle (TON-350 review v4): a write commits, marks the flow dirty in memory
// (SetOnFlowDirty) and returns. The server's single flow reconciler drains those marks and a
// periodic sweep (ListUnsettledFlowIDs), settling one flow per short transaction.

// flowSystemActor is who settles flows in the timeline.
var flowSystemActor = IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"}

// flowSettleLockTimeout bounds how long the reconciler waits for a flow or step row someone else
// holds; it marks the flow again and retries later.
const flowSettleLockTimeout = "1s"

// FlowSettleResult says what SettleFlow changed.
type FlowSettleResult struct {
	// Unpinned lists the steps whose stale manual status was dropped.
	Unpinned []string
	// Closed: every step was finished with no live work, so the flow was closed.
	Closed bool
	// Reopened: a flow ton618 closed had open work again, so it was reopened.
	Reopened bool
}

// Changed reports whether SettleFlow wrote anything.
func (r FlowSettleResult) Changed() bool { return len(r.Unpinned) > 0 || r.Closed || r.Reopened }

// SettleFlow brings one flow up to date in one short transaction. Only the flow reconciler calls
// it (never a request). It never waits on a row someone else holds: step rows, then the flow row,
// are taken with NOWAIT, and on contention it returns ErrFlowBusy so the reconciler marks the flow
// again with backoff. See the rules above.
func (d *DB) SettleFlow(ctx context.Context, flowID string) (FlowSettleResult, error) {
	var res FlowSettleResult
	ctx = WithIssueActor(ctx, flowSystemActor)
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return res, fmt.Errorf("begin settle flow: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+flowSettleLockTimeout+"'"); err != nil {
		return res, err
	}
	// Lock order (TON-350 review v5 M6): never wait while holding the flow row, or a person's edit
	// on the same flow would queue behind us. Take the stale step rows first, then the flow row,
	// both with NOWAIT: any contention rolls back at once and the reconciler retries the flow.
	// The flow row lock rechecks the state; the pins are recomputed under it.
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM flows WHERE id = $1`, flowID).Scan(&state); err != nil {
		return res, mapNotFound(err)
	}
	var pins []stalePin
	if state == string(protocol.FlowStateActive) {
		if pins, err = stalePinsTx(ctx, tx, flowID); err != nil {
			return res, err
		}
		if len(pins) > 0 {
			ids := make([]string, len(pins))
			for i, p := range pins {
				ids[i] = p.id
			}
			// A crew delete (ON DELETE SET NULL) can hold a step row without the flow row.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM flow_steps WHERE id = ANY($1) FOR UPDATE NOWAIT`, ids); err != nil {
				return res, settleLockErr(err)
			}
		}
	}
	var wsID string
	if err := tx.QueryRow(ctx, `SELECT workspace_id, state FROM flows WHERE id = $1 FOR UPDATE NOWAIT`, flowID).Scan(&wsID, &state); err != nil {
		return res, settleLockErr(err)
	}
	w := &flowEventWriter{tx: tx, flowID: flowID, workspaceID: wsID, actor: flowSystemActor, now: time.Now().UTC()}
	if state == string(protocol.FlowStateActive) {
		locked := make(map[string]bool, len(pins))
		for _, p := range pins {
			locked[p.id] = true
		}
		fresh, err := stalePinsTx(ctx, tx, flowID)
		if err != nil {
			return res, err
		}
		pins = pins[:0]
		for _, p := range fresh {
			if !locked[p.id] {
				return res, ErrFlowBusy // a pin went stale between the two reads: retry the flow
			}
			pins = append(pins, p)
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
	var finished, total int
	var busy, blocked, auto bool
	if err := tx.QueryRow(ctx, `
		WITH steps AS (SELECT `+stepFactColsSQL+` `+flowStepJoinsSQL+` WHERE s.flow_id = $1)
		SELECT (SELECT COUNT(*) FROM steps), (SELECT COUNT(*) FROM steps WHERE `+stepFinishedSQL+`),
			EXISTS (SELECT 1 FROM steps WHERE lv OR wt), `+flowAutoCloseBlockedSQL+`, `+flowClosedByAutomationSQL+`
		FROM flows f WHERE f.id = $1`, flowID).Scan(&total, &finished, &busy, &blocked, &auto); err != nil {
		return res, fmt.Errorf("check flow settle: %w", err)
	}
	switch {
	// Close only when nothing runs or waits on a person anywhere in the flow, even under a step
	// someone already marked done.
	case state == string(protocol.FlowStateActive) && total > 0 && finished == total && !busy && !blocked:
		if _, err := tx.Exec(ctx, `UPDATE flows SET state = 'done', closed_at = NOW(), updated_at = NOW() WHERE id = $1`, flowID); err != nil {
			return res, fmt.Errorf("auto-close flow: %w", err)
		}
		if err := w.emit(ctx, protocol.FlowEventAutoClosed, "", state, string(protocol.FlowStateDone)); err != nil {
			return res, err
		}
		res.Closed = true
	case state == string(protocol.FlowStateDone) && finished < total && auto:
		if _, err := tx.Exec(ctx, `UPDATE flows SET state = 'active', closed_at = NULL, updated_at = NOW() WHERE id = $1`, flowID); err != nil {
			return res, fmt.Errorf("reopen flow: %w", err)
		}
		if err := w.emit(ctx, protocol.FlowEventStateChanged, "", state, string(protocol.FlowStateActive)); err != nil {
			return res, err
		}
		res.Reopened = true
	}
	if !res.Changed() {
		return res, nil
	}
	if len(res.Unpinned) > 0 && !res.Closed && !res.Reopened {
		if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit settle flow: %w", err)
	}
	return res, nil
}

// ErrFlowBusy: another writer holds the flow or one of its steps; settling gives up and the
// sweep retries.
var ErrFlowBusy = errors.New("flow is busy")

// settleLockErr maps a lock that was not granted (NOWAIT, or lock_timeout on anything else) to
// ErrFlowBusy.
func settleLockErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		return ErrFlowBusy
	}
	return mapNotFound(err)
}

type stalePin struct{ id, key, override, code, status string }

// stalePinsTx lists the flow's pins automation may drop (stepPinStaleSQL).
func stalePinsTx(ctx context.Context, tx pgx.Tx, flowID string) ([]stalePin, error) {
	rows, err := tx.Query(ctx, `SELECT s.id, s.key, s.status_override, i.code, i.status
		`+flowStepJoinsSQL+` WHERE s.flow_id = $1 AND `+stepPinStaleSQL+`
		ORDER BY s.position, s.key`, flowID)
	if err != nil {
		return nil, fmt.Errorf("load stale step pins: %w", err)
	}
	defer rows.Close()
	var pins []stalePin
	for rows.Next() {
		var p stalePin
		if err := rows.Scan(&p.id, &p.key, &p.override, &p.code, &p.status); err != nil {
			return nil, fmt.Errorf("scan stale step pin: %w", err)
		}
		pins = append(pins, p)
	}
	return pins, rows.Err()
}

// FlowDirtyFunc hears that flows may need settling (TON-350 review v4): an issue's status
// changed (issueID set) or a flow's plan or state changed (flowID set). It must only mark the
// work in memory and return: no database, no locks, no broadcasts. The server's flow reconciler
// settles marked flows on its own goroutine.
type FlowDirtyFunc func(flowID, issueID string)

// SetOnFlowDirty registers the in-memory marker (the server's flow reconciler).
func (d *DB) SetOnFlowDirty(fn FlowDirtyFunc) { d.onFlowDirty.Store(&fn) }

// markFlowDirty tells the reconciler a flow may need settling. Never blocks, never touches the
// database: request paths call it after their commit and return.
func (d *DB) markFlowDirty(flowID string) {
	if fn := d.onFlowDirty.Load(); fn != nil && *fn != nil && flowID != "" {
		(*fn)(flowID, "")
	}
}

// markIssueFlowsDirty tells the reconciler that an issue's status changed; it resolves the
// issue's flows itself.
func (d *DB) markIssueFlowsDirty(issueID string, before, after protocol.IssueStatus) {
	if before == after || issueID == "" {
		return
	}
	if fn := d.onFlowDirty.Load(); fn != nil && *fn != nil {
		(*fn)("", issueID)
	}
}

// FlowIDsForIssue returns the flows with a step linked to the issue (the reconciler resolves an
// issue mark with it).
func (d *DB) FlowIDsForIssue(ctx context.Context, issueID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT flow_id FROM flow_steps WHERE issue_id = $1`, issueID)
	if err != nil {
		return nil, fmt.Errorf("flows for issue: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// commitAndMarkFlow commits a plan or step write and marks the flow for the reconciler.
func (d *DB) commitAndMarkFlow(ctx context.Context, tx pgx.Tx, flowID string) error {
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	d.markFlowDirty(flowID)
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

// ListUnsettledFlowIDs pages, by id after the cursor, through flows SettleFlow would change:
// active flows with a stale pin or every step finished and nothing blocking the close, and flows
// automation closed that have open work again. Every protection is applied in the query, so a
// protected flow never takes a slot, and nothing is locked here (SettleFlow rechecks under lock).
// next is "" on the last page.
func (d *DB) ListUnsettledFlowIDs(ctx context.Context, after string, limit int) (ids []string, next string, err error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := d.pool.Query(ctx, `
		WITH steps AS (SELECT `+stepFactColsSQL+` `+flowStepJoinsSQL+`
			WHERE f.state IN ('active', 'done') AND f.id > $1),
		per AS (SELECT fid, COUNT(*) AS total, COUNT(*) FILTER (WHERE `+stepFinishedSQL+`) AS finished,
			BOOL_OR(ps) AS stale, BOOL_OR(lv OR wt) AS busy FROM steps GROUP BY fid)
		SELECT f.id FROM flows f JOIN per ON per.fid = f.id
		WHERE (f.state = 'active' AND (per.stale OR (per.finished = per.total AND NOT per.busy AND NOT `+flowAutoCloseBlockedSQL+`)))
		   OR (f.state = 'done' AND per.finished < per.total AND `+flowClosedByAutomationSQL+`)
		ORDER BY f.id
		LIMIT $2`, after, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("list unsettled flows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, "", fmt.Errorf("scan unsettled flow: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(ids) > limit {
		ids = ids[:limit]
		next = ids[limit-1]
	}
	return ids, next, nil
}
