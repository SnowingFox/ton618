package db

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
	// per outcome so an hourly metric stays bounded; details load everything without window sorting.
	var q string
	args := []any{ids}
	if recent > 0 {
		q = `SELECT id, outcome_id, value, note, source, measured_at, recorded_by_name FROM (
				SELECT m.*, ROW_NUMBER() OVER (PARTITION BY m.outcome_id ORDER BY m.measured_at DESC, m.created_at DESC) AS rn
				FROM outcome_measurements m WHERE m.outcome_id = ANY($1)) x
			WHERE rn <= $2 AND measured_at >= NOW() - interval '90 days'
			ORDER BY outcome_id, measured_at ASC, created_at ASC`
		args = append(args, recent)
	} else {
		q = `SELECT id, outcome_id, value, note, source, measured_at, recorded_by_name
			FROM outcome_measurements WHERE outcome_id = ANY($1)
			ORDER BY outcome_id, measured_at ASC, created_at ASC`
	}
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
	if err := erows.Err(); err != nil {
		return err
	}
	flowThreads := map[string][]protocol.FlowStepThreadRef{}
	flowIssues := map[string][]protocol.FlowStepIssueRef{}
	if len(flowIDs) > 0 {
		flowByID := make(map[string]protocol.Flow, len(flowIDs))
		for start := 0; start < len(flowIDs); start += 200 {
			end := start + 200
			if end > len(flowIDs) {
				end = len(flowIDs)
			}
			chunk := flowIDs[start:end]
			flows, err := d.ListFlows(ctx, FlowFilter{WorkspaceID: list[0].o.WorkspaceID, IDs: chunk, State: "all", Limit: len(chunk)})
			if err != nil {
				return fmt.Errorf("load outcome plans: %w", err)
			}
			for _, f := range flows {
				flowByID[f.ID] = f
			}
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
	linkArgs := []any{ids}
	issueClause := issueViewerSQL(ctx, &linkArgs)
	lrows, err := d.pool.Query(ctx, `
		SELECT l.outcome_id, l.kind, l.via, COALESCE(t.id, ''), COALESCE(t.code, ''), COALESCE(t.title, ''),
			COALESCE(t.status, ''), t.last_activity_at, COALESCE(i.id, ''), COALESCE(i.code, ''), COALESCE(i.title, ''),
			COALESCE(i.status, '')
		FROM outcome_links l
		LEFT JOIN threads t ON t.id = l.thread_id
		LEFT JOIN issues i ON i.id = l.issue_id AND `+issueClause+`
		WHERE l.outcome_id = ANY($1)
		ORDER BY l.created_at ASC`, linkArgs...)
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
	if err := lrows.Err(); err != nil {
		return err
	}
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
				link := protocol.OutcomeLink{Kind: "thread", ID: l.tid, Code: l.tcode, Title: l.ttitle, Status: l.tstatus, Via: l.via, Linked: true}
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
			r.o.Links = append(r.o.Links, protocol.OutcomeLink{Kind: "issue", ID: l.iid, Code: l.icode, Title: l.ititle, Status: l.istatus, Via: l.via, Linked: true})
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
		case "proof":
			pr := &protocol.OutcomeProofRequest{ID: rq.ID, RequestedByName: rq.FromName, RequestedAt: formatTS(rq.CreatedAt)}
			pr.Proof, _ = rq.Payload["proof"].(string)
			r.o.PendingProof = pr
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

	// Budget approval rate history (TON-288): batched for approved outcomes only.
	var approvedIDs []string
	for _, r := range list {
		if r.budgetApprovedAt != nil {
			approvedIDs = append(approvedIDs, r.o.ID)
		}
	}
	if len(approvedIDs) > 0 {
		hist, err := d.loadOutcomeBudgetHistory(ctx, approvedIDs)
		if err != nil {
			return err
		}
		for _, r := range list {
			r.budgetHistory = hist[r.o.ID]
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
