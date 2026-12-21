package db

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
	ctx = WithIssueActor(ctx, IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"})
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
		// "claimed" until the wake is out (MarkFlowIdleNudgesDelivered): the UI only says the
		// captain was asked once it was (TON-350 L2). The claim still spends the window.
		if err := w.emit(ctx, protocol.FlowEventStepIdle, key, flowNudgeClaimed, formatTS(c.Since)); err != nil {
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

// flowNudgeClaimed / flowNudgeDelivered mark a step_idle row's from_value: claimed under the flow
// lock, delivered once the captain's wake was accepted. Rows older binaries wrote have "" (the
// wake may have failed): they spend the window but never count as delivered.
const (
	flowNudgeClaimed   = "claimed"
	flowNudgeDelivered = "delivered"
)

// MarkFlowIdleNudgesDelivered records that the wake for these claimed steps reached the captain.
func (d *DB) MarkFlowIdleNudgesDelivered(ctx context.Context, flowID string, keys []string, since time.Time) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := d.pool.Exec(ctx, `UPDATE flow_events SET from_value = $4
		WHERE flow_id = $1 AND kind = $2 AND step_key = ANY($3) AND from_value = $5 AND created_at >= $6`,
		flowID, string(protocol.FlowEventStepIdle), keys, flowNudgeDelivered, flowNudgeClaimed, since)
	if err != nil {
		return fmt.Errorf("mark idle nudges delivered: %w", err)
	}
	return nil
}

// ClaimFlowCloseNudge claims the one close reminder of a finished, person-reopened flow for this
// window (TON-350 review v6: its own event kind, never a step key). Under the flow row lock it
// rechecks that the flow still awaits a person's close (active, reopened by a person, every step
// finished, no crew at work), re-reads the window start from the latest status event
// (flowCloseWindowSinceSQL, v7) and claims only once readyAfter has passed since it. A flow closed,
// given open work, or with a status event after the sweep listed it, is skipped: a later sweep
// claims it once its new window is due. The external wake happens outside, after.
func (d *DB) ClaimFlowCloseNudge(ctx context.Context, flowID string, humanAt, now time.Time, readyAfter, after time.Duration) (bool, error) {
	ctx = WithIssueActor(ctx, IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"})
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var awaiting bool
	var since time.Time
	if err := tx.QueryRow(ctx, `
		WITH steps AS (SELECT `+stepFactColsSQL+` `+flowStepJoinsSQL+` WHERE s.flow_id = $1)
		SELECT f.state = 'active' AND `+flowReopenedByPersonSQL+`
			AND EXISTS (SELECT 1 FROM steps)
			AND NOT EXISTS (SELECT 1 FROM steps WHERE (`+stepFinishedSQL+`) IS NOT TRUE OR lv OR wt),
			`+flowCloseWindowSinceSQL+`
		FROM flows f WHERE f.id = $1`, flowID).Scan(&awaiting, &since); err != nil {
		return false, fmt.Errorf("recheck close nudge: %w", err)
	}
	if !awaiting || readyAfter <= 0 || now.Sub(since) < readyAfter {
		return false, nil
	}
	var last *time.Time
	if err := tx.QueryRow(ctx, `SELECT MAX(created_at) FROM flow_events
		WHERE flow_id = $1 AND kind = $2 AND created_at >= $3`,
		flowID, string(protocol.FlowEventCloseNudge), since).Scan(&last); err != nil {
		return false, fmt.Errorf("check close nudge: %w", err)
	}
	if !FlowIdleNudgeDue(last, humanAt, now, after) {
		return false, nil
	}
	if err := w.emit(ctx, protocol.FlowEventCloseNudge, "", flowNudgeClaimed, formatTS(since)); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit close nudge: %w", err)
	}
	return true, nil
}

// MarkFlowCloseNudgeDelivered records that the close reminder reached the captain.
func (d *DB) MarkFlowCloseNudgeDelivered(ctx context.Context, flowID string, since time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE flow_events SET from_value = $3
		WHERE flow_id = $1 AND kind = $2 AND from_value = $4 AND created_at >= $5`,
		flowID, string(protocol.FlowEventCloseNudge), flowNudgeDelivered, flowNudgeClaimed, since)
	if err != nil {
		return fmt.Errorf("mark close nudge delivered: %w", err)
	}
	return nil
}
