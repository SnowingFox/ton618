package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomeCaptainCannotUnlinkToSelfResume verifies TON-288 (1):
// A captain agent must NOT be able to call unlink:true on a spent crew thread to drop computed
// spend, withdraw the owner's budget card, and self-resume paused_budget -> running.
// Only a human manager (owner/editor/admin) may unlink threads.
func TestOutcomeCaptainCannotUnlinkToSelfResume(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-unlink-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	base, target := 30.0, 10.0
	o := decode(f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Latency", Unit: "ms", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40,
	}).Body.Bytes())
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID,
	}).Body.Bytes())

	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Visibility: "workspace", Title: "Spent crew", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/links", protocol.LinkOutcomeRequest{Thread: crew.ID}); rec.Code != http.StatusOK {
		t.Fatalf("captain link: %d %s", rec.Code, rec.Body)
	}
	spend(t, f, crew.ID, 55.0)
	st, _ := f.store.GetOutcome(ctx, ws, o.ID)
	f.srv.applyOutcomeBudget(ctx, st)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomePausedBudget || st.Outcome.Budget.PendingRequest == nil {
		t.Fatalf("expected paused_budget with pending request, got %s %+v", st.Outcome.Status, st.Outcome.Budget.PendingRequest)
	}

	// Captain agent tries to unlink spent crew thread -> MUST be 403 Forbidden!
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/links", protocol.LinkOutcomeRequest{
		Thread: crew.ID, Unlink: true,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("TON-288 BYPASS: captain unlink returned %d %s, want 403", rec.Code, rec.Body)
	}
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomePausedBudget || st.Outcome.Budget.PendingRequest == nil {
		t.Fatalf("outcome state changed after refused captain unlink: %s %+v", st.Outcome.Status, st.Outcome.Budget.PendingRequest)
	}

	// Human owner/manager CAN still unlink a mistakenly linked thread.
	rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/links", protocol.LinkOutcomeRequest{
		Thread: crew.ID, Unlink: true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("owner unlink: want 200, got %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeRunning || o.Budget.PendingRequest != nil {
		t.Fatalf("after owner unlink: status=%s pending=%+v, want running & nil", o.Status, o.Budget.PendingRequest)
	}
}

// TestOutcomeLiveBudgetGateOnOutcomeFlagAndExistingCrewSends verifies TON-288 (2):
//   - POST /api/threads with outcomeId (--outcome, no flowId) is gated when unapproved/paused/live-exhausted;
//   - Live spend (before the 60s watcher ticks and updates cached status) immediately blocks crew
//     creation (--flow and --outcome) AND sends to existing linked crew threads (POST /turns and POST /messages);
//   - Crew messaging its captain thread is NOT blocked.
func TestOutcomeLiveBudgetGateOnOutcomeFlagAndExistingCrewSends(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-gate-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	// 1. Proposed outcome (no budget approved yet): POST /api/threads with outcomeId MUST be refused with 409!
	base, target := 10.0, 2.0
	o := decode(f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Errors", Unit: "/hr", Baseline: &base, Target: &target, BudgetOneTimeUSD: 25,
	}).Body.Bytes())
	if rec := f.do(capTok, ws, "POST", "/api/threads", map[string]any{
		"title":     "Sneaky crew on proposed outcome",
		"captainId": captain.ID,
		"outcomeId": o.Code,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("TON-288 BYPASS: create crew with --outcome on proposed outcome returned %d %s, want 409", rec.Code, rec.Body)
	}

	// Approve outcome with $25 budget and set a plan flow.
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID,
	}).Body.Bytes())
	o = decode(f.do(capTok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{
		Tasks: []protocol.OutcomeTask{{Key: "fix", Title: "Fix errors"}},
	}).Body.Bytes())
	st, _ := f.store.GetOutcome(ctx, ws, o.ID)
	plan, err := f.store.GetFlow(ctx, ws, st.FlowID)
	if err != nil {
		t.Fatal(err)
	}

	// Create one legitimate crew thread while budget is healthy ($0 / $25).
	rCrew := f.do(capTok, ws, "POST", "/api/threads", map[string]any{
		"title":     "Worker 1",
		"captainId": captain.ID,
		"outcomeId": o.Code,
	})
	if rCrew.Code != http.StatusCreated {
		t.Fatalf("create crew while budget ok: %d %s", rCrew.Code, rCrew.Body)
	}
	var crew protocol.Thread
	_ = json.Unmarshal(rCrew.Body.Bytes(), &crew)

	// 2. Crew spends $30 > $25 budget, WITHOUT running applyOutcomeBudget so cached DB status is STILL running!
	spend(t, f, crew.ID, 30.0)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomeRunning {
		t.Fatalf("expected cached status still running before watcher, got %s", st.Outcome.Status)
	}

	// Live gate MUST block POST /api/threads with --flow!
	if rec := f.do(capTok, ws, "POST", "/api/threads", map[string]any{
		"title":     "Worker 2 via flow",
		"captainId": captain.ID,
		"flowId":    plan.Code,
		"flowStep":  "fix",
	}); rec.Code != http.StatusConflict {
		t.Fatalf("TON-288 BYPASS: create crew with --flow after live overspend returned %d %s, want 409", rec.Code, rec.Body)
	}
	// Live gate MUST block POST /api/threads with --outcome!
	if rec := f.do(capTok, ws, "POST", "/api/threads", map[string]any{
		"title":     "Worker 2 via outcomeId",
		"captainId": captain.ID,
		"outcomeId": o.Code,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("TON-288 BYPASS: create crew with --outcome after live overspend returned %d %s, want 409", rec.Code, rec.Body)
	}
	// Live gate MUST block POST /api/threads/{crew}/turns (handleSendTurn)!
	if rec := f.do(capTok, ws, "POST", "/api/threads/"+crew.ID+"/turns", map[string]any{
		"message": "keep spending",
	}); rec.Code != http.StatusConflict {
		t.Fatalf("TON-288 BYPASS: handleSendTurn to overspent linked crew returned %d %s, want 409", rec.Code, rec.Body)
	}
	// Live gate MUST block POST /api/threads/{crew}/messages (handleSendThreadMessage / ton threads tell)!
	if rec := f.do(capTok, ws, "POST", "/api/threads/"+crew.ID+"/messages", map[string]any{
		"message": "keep spending via tell",
	}); rec.Code != http.StatusConflict {
		t.Fatalf("TON-288 BYPASS: handleSendThreadMessage to overspent linked crew returned %d %s, want 409", rec.Code, rec.Body)
	}
	// Live gate MUST block POST /api/threads/{crew}/steer (handleSteerTurn)!
	if rec := f.do(capTok, ws, "POST", "/api/threads/"+crew.ID+"/steer", map[string]any{
		"text": "keep steering",
	}); rec.Code != http.StatusConflict {
		t.Fatalf("TON-288 BYPASS: handleSteerTurn to overspent linked crew returned %d %s, want 409", rec.Code, rec.Body)
	}
	// Captain's own thread MUST NOT be blocked by outcomeThreadGate (crew can still report back).
	if msg, err := f.srv.outcomeThreadGate(ctx, captain); err != nil || msg != "" {
		t.Fatalf("captain thread must never be blocked by outcomeThreadGate, got msg=%q err=%v", msg, err)
	}
}

// TestOutcomeExactCycleBoundarySpendNoHourTruncation verifies TON-288 (3a):
// OutcomeUsageSince must NOT truncate turn_usage.created_at to hour boundaries, which previously
// dropped up to 59 minutes of Cycle 0 / cycle-boundary spend when budget_approved_at was mid-hour.
func TestOutcomeExactCycleBoundarySpendNoHourTruncation(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-trunc-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	base, target := 10.0, 2.0
	o := decode(f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Spend Precision", Unit: "ms", Baseline: &base, Target: &target,
		BudgetOneTimeUSD: 0, BudgetRecurringUSD: 50, BudgetRecurringPeriod: "monthly",
	}).Body.Bytes())
	zero := 0.0
	recUSD := 50.0
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID, OneTimeUSD: &zero, RecurringUSD: &recUSD, RecurringPeriod: "monthly",
	}).Body.Bytes())

	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Visibility: "workspace", Title: "Cycle crew", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.LinkOutcome(ctx, o.ID, crew.ID, "", "started", false); err != nil {
		t.Fatal(err)
	}

	// Pin anchor mid-hour: 2026-10-15 10:30:00Z.
	anchor := time.Date(2026, 10, 15, 10, 30, 0, 0, time.UTC)
	if _, err := f.store.Pool().Exec(ctx, `UPDATE outcomes SET budget_approved_at = $2, spend_since = $2 WHERE id = $1`, o.ID, anchor); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE outcome_events SET created_at = $2 WHERE outcome_id = $1 AND kind = 'budget_approved'`, o.ID, anchor); err != nil {
		t.Fatal(err)
	}

	insertSpendAt := func(at time.Time, usd float64) {
		t.Helper()
		tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		u, err := f.store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: crew.ID, InputTokens: 10, OutputTokens: 10, CostUSD: usd})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `UPDATE turn_usage SET created_at = $2 WHERE id = $1`, u.ID, at); err != nil {
			t.Fatal(err)
		}
	}

	// Spend $50 at anchor + 10 minutes (10:40:00Z, same hour as 10:30:00Z).
	// Old date_trunc('hour') turned 10:40 -> 10:00 < 10:30, misclassifying it as pre-approval spend!
	insertSpendAt(anchor.Add(10*time.Minute), 50.0)
	st, err := f.store.GetOutcome(ctx, ws, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	b0, _, err := f.srv.outcomeBudgetNow(ctx, st, anchor.Add(20*time.Minute))
	if err != nil {
		t.Fatalf("outcomeBudgetNow Cycle 0: %v", err)
	}
	if b0.SpentUSD != 50.0 || b0.LeftUSD != 0.0 {
		t.Fatalf("TON-288 hour truncation bug (Cycle 0): got Spent=%.2f Left=%.2f, want Spent=50.00 Left=0.00", b0.SpentUSD, b0.LeftUSD)
	}

	// Spend $25 at Cycle 1 boundary + 10 minutes (2026-11-15 10:40:00Z).
	cycle1 := time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC)
	insertSpendAt(cycle1.Add(10*time.Minute), 25.0)
	b1, _, err := f.srv.outcomeBudgetNow(ctx, st, cycle1.Add(20*time.Minute))
	if err != nil {
		t.Fatalf("outcomeBudgetNow Cycle 1: %v", err)
	}
	if b1.SpentUSD != 25.0 || b1.LeftUSD != 25.0 {
		t.Fatalf("TON-288 hour truncation bug (Cycle 1): got Spent=%.2f Left=%.2f, want Spent=25.00 Left=25.00", b1.SpentUSD, b1.LeftUSD)
	}
}

// TestOutcomeRecurringRateHistoryAndClampedMonths verifies TON-288 (3b):
//   - Overwriting budget_recurring_usd on a top-up does NOT retroactively credit past cycles or
//     resurrect spent one-time funds;
//   - Mid-cycle recurring increases do NOT roll unused recurring funds into one-time funds on reset;
//   - Adding recurring later to a one-time-only outcome does NOT retroactively credit past spend;
//   - Monthly cycle boundaries clamp month-end dates (Jan 31 -> Feb 28 / Feb 29, Mar 31, Apr 30).
func TestOutcomeRecurringRateHistoryAndClampedMonths(t *testing.T) {
	// 1. Clamped monthly rollover on Jan 31 (non-leap 2026 & leap 2028).
	jan31 := time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)
	bounds := outcomeCycleBounds("monthly", jan31, time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC))
	wantBounds := []time.Time{
		time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC),
	}
	if len(bounds) != len(wantBounds) {
		t.Fatalf("clamped bounds len = %d (%v), want %d (%v)", len(bounds), bounds, len(wantBounds), wantBounds)
	}
	for i := range wantBounds {
		if !bounds[i].Equal(wantBounds[i]) {
			t.Fatalf("bounds[%d] = %v, want %v", i, bounds[i], wantBounds[i])
		}
	}
	// On March 2 (between Feb 28 and Mar 3), start MUST be Feb 28 (<= now) and next MUST be Mar 31!
	mar2 := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	start, next, idx := outcomeCycleStart("monthly", jan31, mar2)
	if !start.Equal(wantBounds[1]) || !next.Equal(wantBounds[2]) || idx != 1 {
		t.Fatalf("Jan 31 anchor on Mar 2: start=%v next=%v idx=%d, want Feb 28 -> Mar 31 (#1)", start, next, idx)
	}
	// Leap year: 2028-01-31 + 1 month = 2028-02-29.
	leapJan31 := time.Date(2028, 1, 31, 9, 0, 0, 0, time.UTC)
	_, leapNext, _ := outcomeCycleStart("monthly", leapJan31, time.Date(2028, 2, 10, 0, 0, 0, 0, time.UTC))
	if !leapNext.Equal(time.Date(2028, 2, 29, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("leap year Feb next = %v, want 2028-02-29", leapNext)
	}

	// 2. Full DB/API integration test: overwriting recurring rate in Cycle 1 MUST NOT resurrect
	// Cycle 0's spent one-time funds.
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-hist-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	base, target := 10.0, 2.0
	o := decode(f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Recurring Math", Unit: "ms", Baseline: &base, Target: &target,
		BudgetOneTimeUSD: 100, BudgetRecurringUSD: 20, BudgetRecurringPeriod: "monthly",
	}).Body.Bytes())
	one100, rec20 := 100.0, 20.0
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID, OneTimeUSD: &one100, RecurringUSD: &rec20, RecurringPeriod: "monthly",
	}).Body.Bytes())

	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Visibility: "workspace", Title: "History crew", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.LinkOutcome(ctx, o.ID, crew.ID, "", "started", false); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := f.store.Pool().Exec(ctx, `UPDATE outcomes SET budget_approved_at = $2, spend_since = $2 WHERE id = $1`, o.ID, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE outcome_events SET created_at = $2 WHERE outcome_id = $1 AND kind = 'budget_approved'`, o.ID, t0); err != nil {
		t.Fatal(err)
	}
	insertSpendAt := func(at time.Time, usd float64) {
		t.Helper()
		tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		u, err := f.store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: crew.ID, InputTokens: 10, OutputTokens: 10, CostUSD: usd})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `UPDATE turn_usage SET created_at = $2 WHERE id = $1`, u.ID, at); err != nil {
			t.Fatal(err)
		}
	}

	// Cycle 0 (Jan 2026): spend $120 ($20 recurring + ALL $100 one-time).
	insertSpendAt(time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), 120.0)
	// Cycle 1 (Feb 2026): spend $20 before rate raise.
	insertSpendAt(time.Date(2026, 2, 5, 0, 0, 0, 0, time.UTC), 20.0)

	// On Feb 10 (Cycle 1), captain requests raising recurring to $100/mo ($0 one-time) and owner approves.
	_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{
		OneTimeUSD: 0, RecurringUSD: 100, RecurringPeriod: "monthly", Reason: "Scale up",
	})
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		Approve: true,
	}).Body.Bytes())

	// Pin the second budget_approved event timestamp to Feb 10.
	tRaise := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)
	if _, err := f.store.Pool().Exec(ctx, `
		UPDATE outcome_events SET created_at = $2
		WHERE id = (SELECT id FROM outcome_events WHERE outcome_id = $1 AND kind = 'budget_approved' ORDER BY created_at DESC LIMIT 1)
	`, o.ID, tRaise); err != nil {
		t.Fatal(err)
	}

	st, err := f.store.GetOutcome(ctx, ws, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	// On Feb 15: Cycle 0's $100 one-time MUST stay spent ($0 left); Cycle 1 has $100 total, $20 spent, $80 left!
	bFeb15, _, err := f.srv.outcomeBudgetNow(ctx, st, time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("outcomeBudgetNow Feb 15: %v", err)
	}
	if bFeb15.TotalUSD != 100.0 || bFeb15.SpentUSD != 20.0 || bFeb15.LeftUSD != 80.0 {
		t.Fatalf("TON-288 retroactive recurring credit bug: got Total=%.2f Spent=%.2f Left=%.2f, want Total=100.00 Spent=20.00 Left=80.00",
			bFeb15.TotalUSD, bFeb15.SpentUSD, bFeb15.LeftUSD)
	}

	// 3. Mid-cycle raise after burning one-time in Cycle 0 must NOT roll unused recurring into one-time in Cycle 1.
	bMidNow := computeOutcomeBudget(outcomeBudgetInput{
		OneTimeUSD: 100, RecurringUSD: 100, Period: "monthly", Approved: true,
		Anchor: t0, Now: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
		TimedCosts: []timedCost{{At: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), USD: 120}},
		History: []outcomeBudgetRateChange{
			{EffectiveAt: t0, RecurringUSD: 20, RecurringPeriod: "monthly"},
			{EffectiveAt: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), RecurringUSD: 100, RecurringPeriod: "monthly"},
		},
	})
	if bMidNow.TotalUSD != 200 || bMidNow.SpentUSD != 120 || bMidNow.LeftUSD != 80 {
		t.Fatalf("mid-cycle raise during Cycle 0 = %+v, want total=200 spent=120 left=80", bMidNow)
	}
	bMidNext := computeOutcomeBudget(outcomeBudgetInput{
		OneTimeUSD: 100, RecurringUSD: 100, Period: "monthly", Approved: true,
		Anchor: t0, Now: time.Date(2026, 2, 5, 0, 0, 0, 0, time.UTC),
		TimedCosts: []timedCost{{At: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), USD: 120}},
		History: []outcomeBudgetRateChange{
			{EffectiveAt: t0, RecurringUSD: 20, RecurringPeriod: "monthly"},
			{EffectiveAt: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), RecurringUSD: 100, RecurringPeriod: "monthly"},
		},
	})
	if bMidNext.TotalUSD != 100 || bMidNext.SpentUSD != 0 || bMidNext.LeftUSD != 100 {
		t.Fatalf("mid-cycle raise rolled over into Cycle 1 = %+v, want total=100 spent=0 left=100", bMidNext)
	}

	// 4. Transition from one-time-only ($100, $0 recurring) to $50/mo recurring later must NOT
	// credit earlier spend against the later recurring schedule.
	tAddRec := time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC)
	bOneToRec := computeOutcomeBudget(outcomeBudgetInput{
		OneTimeUSD: 100, RecurringUSD: 50, Period: "monthly", Approved: true,
		Anchor: t0, Now: time.Date(2026, 2, 20, 0, 0, 0, 0, time.UTC),
		TimedCosts: []timedCost{{At: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), USD: 100}},
		History: []outcomeBudgetRateChange{
			{EffectiveAt: t0, RecurringUSD: 0, RecurringPeriod: ""},
			{EffectiveAt: tAddRec, RecurringUSD: 50, RecurringPeriod: "monthly"},
		},
	})
	if bOneToRec.TotalUSD != 50 || bOneToRec.SpentUSD != 0 || bOneToRec.LeftUSD != 50 {
		t.Fatalf("one-time -> recurring resurrected funds: %+v, want total=50 spent=0 left=50", bOneToRec)
	}

	// 5. Period switch (weekly -> monthly) preserves prior weekly overflow and re-anchors monthly.
	tSwitch := time.Date(2026, 1, 17, 0, 0, 0, 0, time.UTC)
	bPeriodSwitch := computeOutcomeBudget(outcomeBudgetInput{
		OneTimeUSD: 100, RecurringUSD: 80, Period: "monthly", Approved: true,
		Anchor: t0, Now: time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC),
		TimedCosts: []timedCost{
			{At: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), USD: 60},  // week 0: $40 overflow
			{At: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), USD: 15}, // week 1: $0 overflow
		},
		History: []outcomeBudgetRateChange{
			{EffectiveAt: t0, RecurringUSD: 20, RecurringPeriod: "weekly"},
			{EffectiveAt: tSwitch, RecurringUSD: 80, RecurringPeriod: "monthly"},
		},
	})
	if bPeriodSwitch.TotalUSD != 140 || bPeriodSwitch.SpentUSD != 0 || bPeriodSwitch.LeftUSD != 140 {
		t.Fatalf("weekly -> monthly switch = %+v, want total=140 spent=0 left=140", bPeriodSwitch)
	}

	// 6. TON-282: GET /api/outcomes/{id} returns full chronological readings without duplicate query loss,
	// and checkOutcomeBudgets runs cleanly on lean OpenOutcomesForSpendCheck.
	v1, v2 := 9.0, 4.0
	_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &v1})
	_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &v2})
	recGet := f.do(f.creatorTok, ws, "GET", "/api/outcomes/"+o.ID, nil)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET outcome: %d %s", recGet.Code, recGet.Body)
	}
	var detail protocol.OutcomeDetail
	if err := json.Unmarshal(recGet.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode outcome detail: %v", err)
	}
	if len(detail.Readings) != 3 || detail.Readings[0].Value != 10.0 || detail.Readings[1].Value != 9.0 || detail.Readings[2].Value != 4.0 {
		t.Fatalf("GET outcome readings = %+v, want [10, 9, 4]", detail.Readings)
	}
	f.srv.checkOutcomeBudgets(ctx)
}

// TestOutcomeBudgetGatesFailClosedOnDBErrors verifies YM-252-1:
// Transient DB errors in OutcomeUsageSince or outcome/flow lookups MUST fail closed (503 Service
// Unavailable / outcome_budget_check_failed) instead of treating spend as $0 or skipping gates,
// and applyOutcomeBudget must never resume paused_budget or withdraw auto budget cards on DB error.
func TestOutcomeBudgetGatesFailClosedOnDBErrors(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-fc-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	base, target := 10.0, 2.0
	o := decode(f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Errors", Unit: "/hr", Baseline: &base, Target: &target, BudgetOneTimeUSD: 25,
	}).Body.Bytes())
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID,
	}).Body.Bytes())
	o = decode(f.do(capTok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{
		Tasks: []protocol.OutcomeTask{{Key: "fix", Title: "Fix errors"}},
	}).Body.Bytes())
	st, err := f.store.GetOutcome(ctx, ws, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.GetFlow(ctx, ws, st.FlowID)
	if err != nil {
		t.Fatal(err)
	}
	iss, err := f.store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws, Title: "Plan step issue", CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE flow_steps SET issue_id = $1 WHERE flow_id = $2 AND key = 'fix'`, iss.ID, plan.ID); err != nil {
		t.Fatal(err)
	}

	rCrew := f.do(capTok, ws, "POST", "/api/threads", map[string]any{
		"title":     "Linked crew",
		"captainId": captain.ID,
		"outcomeId": o.Code,
	})
	if rCrew.Code != http.StatusCreated {
		t.Fatalf("create crew: %d %s", rCrew.Code, rCrew.Body)
	}
	var crew protocol.Thread
	_ = json.Unmarshal(rCrew.Body.Bytes(), &crew)

	// Exhaust budget ($30 > $25) while cached status stays running.
	spend(t, f, crew.ID, 30.0)
	st, err = f.store.GetOutcomeForSpendCheck(ctx, o.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Cancelled context (direct DB error propagation): every helper MUST return non-nil err.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := f.srv.outcomeSpend(canceledCtx, st.Outcome, *st.SpendSince); err == nil {
		t.Fatal("outcomeSpend must return error on DB failure, not $0 spend")
	}
	if _, _, err := f.srv.outcomeBudgetNow(canceledCtx, st, time.Now()); err == nil {
		t.Fatal("outcomeBudgetNow must return error on DB failure")
	}
	if _, err := f.srv.outcomeGateMessage(canceledCtx, st); err == nil {
		t.Fatal("outcomeGateMessage must return error on DB failure")
	}
	if _, err := f.srv.outcomeCrewGate(canceledCtx, captain.ID, "", o.Code, ""); err == nil {
		t.Fatal("outcomeCrewGate (--outcome) must return error on DB failure")
	}
	if _, err := f.srv.outcomeCrewGate(canceledCtx, captain.ID, plan.Code, "", ""); err == nil {
		t.Fatal("outcomeCrewGate (--flow) must return error on DB failure")
	}
	if _, err := f.srv.outcomeCrewGate(canceledCtx, captain.ID, "", "", iss.ID); err == nil {
		t.Fatal("outcomeCrewGate (--issue) must return error on DB failure")
	}
	if _, err := f.srv.outcomeThreadGate(canceledCtx, crew); err == nil {
		t.Fatal("outcomeThreadGate must return error on DB failure")
	}

	assertFailClosed503 := func(label string, method, path string, body any) {
		t.Helper()
		rec := f.do(capTok, ws, method, path, body)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), errCodeOutcomeBudgetCheckFailed) {
			t.Fatalf("YM-252-1 FAIL-OPEN on %s: got %d %s, want 503 %s", label, rec.Code, rec.Body, errCodeOutcomeBudgetCheckFailed)
		}
	}

	// 2. Real Postgres error in OutcomeUsageSince (turn_usage unavailable): ALL spend paths MUST 503!
	renameTable := func(from, to string) func() {
		t.Helper()
		if _, err := f.store.Pool().Exec(ctx, `ALTER TABLE `+from+` RENAME TO `+to); err != nil {
			t.Fatalf("rename %s -> %s: %v", from, to, err)
		}
		restored := false
		restore := func() {
			if restored {
				return
			}
			restored = true
			if _, err := f.store.Pool().Exec(context.Background(), `ALTER TABLE `+to+` RENAME TO `+from); err != nil {
				t.Errorf("restore %s -> %s: %v", to, from, err)
			}
		}
		t.Cleanup(restore)
		return restore
	}

	restoreUsage := renameTable("turn_usage", "turn_usage_ym252_hidden")
	assertFailClosed503("POST /threads --outcome (usage DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked crew outcome", "captainId": captain.ID, "outcomeId": o.Code,
	})
	assertFailClosed503("POST /threads --flow (usage DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked crew flow", "captainId": captain.ID, "flowId": plan.Code, "flowStep": "fix",
	})
	assertFailClosed503("POST /threads --issue (usage DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked crew issue", "captainId": captain.ID, "issueId": iss.ID,
	})
	assertFailClosed503("POST /threads/{crew}/turns (usage DB err)", "POST", "/api/threads/"+crew.ID+"/turns", map[string]any{
		"message": "must fail closed",
	})
	assertFailClosed503("POST /threads/{crew}/messages (usage DB err)", "POST", "/api/threads/"+crew.ID+"/messages", map[string]any{
		"message": "must fail closed via tell",
	})
	assertFailClosed503("POST /threads/{crew}/steer (usage DB err)", "POST", "/api/threads/"+crew.ID+"/steer", map[string]any{
		"text": "must fail closed via steer",
	})
	restoreUsage()

	// Pause the exhausted outcome normally, then verify applyOutcomeBudget does NOT withdraw its
	// auto budget card or resume paused_budget when OutcomeUsageSince fails!
	st, err = f.store.GetOutcomeForSpendCheck(ctx, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.applyOutcomeBudget(ctx, st)
	pausedSt, err := f.store.GetOutcomeForSpendCheck(ctx, o.ID)
	if err != nil || pausedSt.Outcome.Status != protocol.OutcomePausedBudget || pausedSt.Outcome.Budget.PendingRequest == nil {
		t.Fatalf("expected paused_budget with auto request, got status=%s req=%+v err=%v",
			pausedSt.Outcome.Status, pausedSt.Outcome.Budget.PendingRequest, err)
	}
	restoreUsage2 := renameTable("turn_usage", "turn_usage_ym252_hidden")
	f.srv.applyOutcomeBudget(ctx, pausedSt)
	restoreUsage2()
	afterErrSt, err := f.store.GetOutcomeForSpendCheck(ctx, o.ID)
	if err != nil || afterErrSt.Outcome.Status != protocol.OutcomePausedBudget || afterErrSt.Outcome.Budget.PendingRequest == nil {
		t.Fatalf("applyOutcomeBudget resumed or withdrew request on DB error: status=%s req=%+v err=%v",
			afterErrSt.Outcome.Status, afterErrSt.Outcome.Budget.PendingRequest, err)
	}

	// 3. Real Postgres error on flows lookup: --flow crew creation MUST fail closed with 503!
	restoreFlows := renameTable("flows", "flows_ym252_hidden")
	assertFailClosed503("POST /threads --flow (flows DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked flow err", "captainId": captain.ID, "flowId": plan.Code, "flowStep": "fix",
	})
	restoreFlows()

	// 4. Real Postgres error on outcomes lookup: ALL crew/thread gate paths MUST fail closed with 503!
	restoreOutcomes := renameTable("outcomes", "outcomes_ym252_hidden")
	assertFailClosed503("POST /threads --outcome (outcomes DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked outcome err", "captainId": captain.ID, "outcomeId": o.Code,
	})
	assertFailClosed503("POST /threads --flow (outcomes DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked flow outcome err", "captainId": captain.ID, "flowId": plan.Code, "flowStep": "fix",
	})
	assertFailClosed503("POST /threads --issue (outcomes DB err)", "POST", "/api/threads", map[string]any{
		"title": "Blocked issue outcome err", "captainId": captain.ID, "issueId": iss.ID,
	})
	assertFailClosed503("POST /threads/{crew}/turns (outcomes DB err)", "POST", "/api/threads/"+crew.ID+"/turns", map[string]any{
		"message": "blocked turns outcome err",
	})
	assertFailClosed503("POST /threads/{crew}/messages (outcomes DB err)", "POST", "/api/threads/"+crew.ID+"/messages", map[string]any{
		"message": "blocked messages outcome err",
	})
	restoreOutcomes()
}
