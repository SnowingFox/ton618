package db

import (
	"context"
	"errors"
	"fmt"
	"log"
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

// flowSystemActor is who settles flows in the timeline.
var flowSystemActor = IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"}

// flowSettleLockTimeout bounds how long settling waits for a flow row someone else holds; the
// sweep retries later, so a busy flow never stalls the write that triggered it.
const flowSettleLockTimeout = "2s"

// flowSettleTimeout bounds a follow-up settle after a committed write.
const flowSettleTimeout = 5 * time.Second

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

// SettleFlow brings one flow up to date under its row lock (waiting at most
// flowSettleLockTimeout; ErrFlowBusy when someone else holds it). See the rules above. The sweep
// uses it; follow-ups after a committed write use settleFlowNow, which never waits.
func (d *DB) SettleFlow(ctx context.Context, flowID string) (FlowSettleResult, error) {
	return d.settleFlow(ctx, flowID, false)
}

// settleFlowNow is SettleFlow without waiting for the flow row: when anyone holds it, it returns
// ErrFlowBusy at once and the sweep settles the flow later (TON-350 review v2 M6).
func (d *DB) settleFlowNow(ctx context.Context, flowID string) (FlowSettleResult, error) {
	return d.settleFlow(ctx, flowID, true)
}

func (d *DB) settleFlow(ctx context.Context, flowID string, nowait bool) (FlowSettleResult, error) {
	var res FlowSettleResult
	ctx = WithIssueActor(ctx, flowSystemActor)
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return res, fmt.Errorf("begin settle flow: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// The sweep waits a little for rows someone else holds; a follow-up after a committed write
	// never waits: every row it writes (the flow, then the steps) is taken with NOWAIT, and the
	// short lock_timeout caps anything else (TON-350 review v3 M6).
	timeout, lockMode := flowSettleLockTimeout, ` FOR UPDATE`
	if nowait {
		timeout, lockMode = flowSettleNowaitTimeout, ` FOR UPDATE NOWAIT`
	}
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+timeout+"'"); err != nil {
		return res, err
	}
	var wsID, state string
	if err := tx.QueryRow(ctx, `SELECT workspace_id, state FROM flows WHERE id = $1`+lockMode, flowID).Scan(&wsID, &state); err != nil {
		return res, settleLockErr(err)
	}
	w := &flowEventWriter{tx: tx, flowID: flowID, workspaceID: wsID, actor: flowSystemActor, now: time.Now().UTC()}
	if state == string(protocol.FlowStateActive) {
		pins, err := stalePinsTx(ctx, tx, flowID)
		if err != nil {
			return res, err
		}
		if len(pins) > 0 {
			ids := make([]string, len(pins))
			for i, p := range pins {
				ids[i] = p.id
			}
			// A crew delete (ON DELETE SET NULL) can hold a step row without the flow row.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM flow_steps WHERE id = ANY($1)`+lockMode, ids); err != nil {
				return res, settleLockErr(err)
			}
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
	var busy, blocked, held, auto bool
	if err := tx.QueryRow(ctx, `
		WITH steps AS (SELECT `+stepFactColsSQL+` `+flowStepJoinsSQL+` WHERE s.flow_id = $1)
		SELECT (SELECT COUNT(*) FROM steps), (SELECT COUNT(*) FROM steps WHERE `+stepFinishedSQL+`),
			EXISTS (SELECT 1 FROM steps WHERE lv OR wt), `+flowAutoCloseBlockedSQL+`, `+flowHeldByReopenSQL+`,
			`+flowClosedByAutomationSQL+`
		FROM flows f WHERE f.id = $1`, flowID).Scan(&total, &finished, &busy, &blocked, &held, &auto); err != nil {
		return res, fmt.Errorf("check flow settle: %w", err)
	}
	// A reopened flow showing open work: remember it, so finishing that work may close it again.
	marked := false
	if state == string(protocol.FlowStateActive) && held && finished < total {
		if err := w.emit(ctx, flowEventOpenWork, "", "", ""); err != nil {
			return res, err
		}
		marked = true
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
	if !res.Changed() && !marked {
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

// flowSettleNowaitTimeout caps any lock a follow-up settle might still meet (rows it writes are
// taken with NOWAIT).
const flowSettleNowaitTimeout = "100ms"

// flowEventOpenWork is the internal marker that a reopened flow showed open work (see
// flowHeldByReopenSQL). It is never listed in the flow's timeline.
const flowEventOpenWork protocol.FlowEventKind = "open_work"

// settleLockErr maps a lock that was not granted (NOWAIT, lock_timeout) to ErrFlowBusy.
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

// FlowSettledFunc is told about every flow SettleFlowsForIssue changed (the server broadcasts it).
type FlowSettledFunc func(flowID string, res FlowSettleResult)

// SetOnFlowSettled registers the callback for flows settled after an issue change.
func (d *DB) SetOnFlowSettled(fn FlowSettledFunc) { d.onFlowSettled.Store(&fn) }

// settleFlowsAfterIssueStatus settles the issue's flows when its status entered or left done or
// cancelled. Best effort, after the issue change committed: it never waits for a flow or step row
// someone else holds (busy flows go to the sweep), never returns an error, and runs within
// followUpContext's budget, stopping before the next flow once the caller is gone.
func (d *DB) settleFlowsAfterIssueStatus(ctx context.Context, issueID string, before, after protocol.IssueStatus) {
	if before == after || (!isClosedIssueStatus(before) && !isClosedIssueStatus(after)) {
		return
	}
	sctx, cancel, ok := followUpContext(ctx)
	if !ok {
		return // the caller is (nearly) out of time; the sweep settles it
	}
	defer cancel()
	d.settleFlowsForIssue(sctx, ctx, issueID, true)
}

// followUpContext is the budget for a settle after a committed write: detached from the caller's
// cancellation (a settle is its own transaction; running out only rolls it back), capped at
// flowSettleTimeout, and never more than half the caller's remaining time, so the caller's own
// result read always has room. ok is false when the caller has no time left to share.
func followUpContext(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	if ctx.Err() != nil {
		return nil, nil, false
	}
	budget := flowSettleTimeout
	if dl, has := ctx.Deadline(); has {
		half := time.Until(dl) / 2
		if half < 10*time.Millisecond {
			return nil, nil, false
		}
		if half < budget {
			budget = half
		}
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	return sctx, cancel, true
}

// SettleFlowsForIssue settles every flow with a step linked to issueID and reports the changed
// ones to the SetOnFlowSettled callback. It stops when ctx ends.
func (d *DB) SettleFlowsForIssue(ctx context.Context, issueID string) {
	d.settleFlowsForIssue(ctx, ctx, issueID, false)
}

// settleFlowsForIssue runs settles under ctx and stops before the next flow once ctx or caller
// ends. nowait: never wait for a busy flow (follow-ups after a committed write).
func (d *DB) settleFlowsForIssue(ctx, caller context.Context, issueID string, nowait bool) {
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
		if ctx.Err() != nil || caller.Err() != nil {
			return
		}
		d.settleAndNotify(ctx, id, nowait)
	}
}

// settleAndNotify settles one flow and tells the SetOnFlowSettled callback when it changed. A
// busy flow is skipped quietly: the sweep catches it up.
func (d *DB) settleAndNotify(ctx context.Context, flowID string, nowait bool) {
	settle := d.SettleFlow
	if nowait {
		settle = d.settleFlowNow
	}
	res, err := settle(ctx, flowID)
	if err != nil {
		if !errors.Is(err, ErrFlowBusy) && ctx.Err() == nil {
			log.Printf("flows: settle %s: %v", flowID, err)
		}
		return
	}
	if fn := d.onFlowSettled.Load(); res.Changed() && fn != nil && *fn != nil {
		(*fn)(flowID, res)
	}
}

// commitAndSettleFlow commits a plan or step write, then settles the flow (a step marked done may
// finish it; a step added to an automatically closed flow reopens it). The settle is bounded the
// same way as after an issue change and never fails the committed write.
func (d *DB) commitAndSettleFlow(ctx context.Context, tx pgx.Tx, flowID string) error {
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	sctx, cancel, ok := followUpContext(ctx)
	if !ok {
		return nil // the caller is (nearly) out of time; the sweep settles it
	}
	defer cancel()
	d.settleAndNotify(sctx, flowID, true)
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
// active flows with a stale pin or every step finished and nothing blocking the close, reopened
// flows showing open work not yet recorded (open_work), and flows automation closed that have
// open work again. Every protection is applied in the query, so a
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
		WHERE (f.state = 'active' AND (per.stale OR (per.finished = per.total AND NOT per.busy AND NOT `+flowAutoCloseBlockedSQL+`)
				OR (per.finished < per.total AND `+flowHeldByReopenSQL+`)))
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
