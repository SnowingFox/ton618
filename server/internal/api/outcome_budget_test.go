package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestComputeOutcomeBudgetLifetime(t *testing.T) {
	b := computeOutcomeBudget(outcomeBudgetInput{OneTimeUSD: 240, Approved: true, SpentLifetime: 131.4, Now: time.Now()})
	if b.TotalUSD != 240 || b.SpentUSD != 131.4 || b.LeftUSD != 108.6 {
		t.Fatalf("lifetime budget = %+v", b)
	}
	if lvl := outcomeBudgetLevel(b); lvl != "ok" {
		t.Fatalf("level = %s, want ok", lvl)
	}
	b = computeOutcomeBudget(outcomeBudgetInput{OneTimeUSD: 100, Approved: true, SpentLifetime: 85})
	if outcomeBudgetLevel(b) != "low" {
		t.Fatalf("85 of 100 should be low, got %s", outcomeBudgetLevel(b))
	}
	b = computeOutcomeBudget(outcomeBudgetInput{OneTimeUSD: 100, Approved: true, SpentLifetime: 112})
	if b.LeftUSD != 0 || outcomeBudgetLevel(b) != "out" {
		t.Fatalf("overspent budget = %+v level %s", b, outcomeBudgetLevel(b))
	}
}

func TestComputeOutcomeBudgetNotApproved(t *testing.T) {
	b := computeOutcomeBudget(outcomeBudgetInput{OneTimeUSD: 0, Approved: false, SpentLifetime: 3.2})
	if b.Approved || b.TotalUSD != 0 || b.SpentUSD != 3.2 || outcomeBudgetLevel(b) != "none" {
		t.Fatalf("unapproved = %+v", b)
	}
	// Measuring and planning without a budget never pauses.
	if outcomeShouldPause(protocol.OutcomeScoping, b) {
		t.Fatal("a scoping outcome without budget must not pause")
	}
}

func TestComputeOutcomeBudgetMonthlyCycles(t *testing.T) {
	anchor := time.Date(2026, 10, 3, 9, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	start, next, index := outcomeCycleStart("monthly", anchor, now)
	if !start.Equal(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)) || !next.Equal(time.Date(2027, 1, 3, 9, 0, 0, 0, time.UTC)) || index != 2 {
		t.Fatalf("cycle = %v → %v (#%d)", start, next, index)
	}
	// Cycles of $8: Oct spent $20 (12 over), Nov $10 (2 over): $14 came out of the $240.
	b := computeOutcomeBudget(outcomeBudgetInput{
		OneTimeUSD: 240, RecurringUSD: 8, Period: "monthly", Approved: true, Anchor: anchor, Now: now,
		SpentLifetime: 35, SpentByCycle: []float64{20, 10, 5},
	})
	if b.TotalUSD != 234 || b.SpentUSD != 5 || b.LeftUSD != 229 || b.NextResetAt == "" {
		t.Fatalf("monthly budget = %+v", b)
	}
}

// Unused recurring money never covers a later cycle's overspend (TON-169 review #5).
func TestComputeOutcomeBudgetNoRollOver(t *testing.T) {
	anchor := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name               string
		byCycle            []float64
		lifetime           float64
		total, spent, left float64
	}{
		// $50/mo + $100 one-time. Cycle 0 spent $0, cycle 1 (current) spent $100: its own $50
		// plus $50 of the one-time amount. Cycle 0's unused $50 is gone.
		{"cycle0 $0, cycle1 $100", []float64{0, 100}, 100, 150, 100, 50},
		// Cycle 0 overspent by $30 → $70 one-time left; cycle 1 has $70 + $50.
		{"cycle0 overspent", []float64{80, 10}, 90, 120, 10, 110},
		// Spend before the first approval (planning) came out of the one-time amount.
		{"pre-approval spend", []float64{0, 0}, 25, 125, 0, 125},
		{"nothing spent", []float64{0, 0}, 0, 150, 0, 150},
	}
	for _, c := range cases {
		b := computeOutcomeBudget(outcomeBudgetInput{
			OneTimeUSD: 100, RecurringUSD: 50, Period: "monthly", Approved: true, Anchor: anchor, Now: now,
			SpentLifetime: c.lifetime, SpentByCycle: c.byCycle,
		})
		if b.TotalUSD != c.total || b.SpentUSD != c.spent || b.LeftUSD != c.left {
			t.Errorf("%s: total %v spent %v left %v, want %v/%v/%v", c.name, b.TotalUSD, b.SpentUSD, b.LeftUSD, c.total, c.spent, c.left)
		}
	}
}

func TestBucketSpendByCycle(t *testing.T) {
	anchor := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	bounds := outcomeCycleBounds("monthly", anchor, now)
	if len(bounds) != 2 {
		t.Fatalf("bounds = %v", bounds)
	}
	got := bucketSpendByCycle(bounds, []timedCost{
		{At: anchor.Add(-time.Hour), USD: 7}, // before approval: not in any cycle
		{At: anchor.Add(time.Hour), USD: 10},
		{At: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), USD: 4},
		{At: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), USD: 1},
	})
	if got[0] != 10 || got[1] != 5 {
		t.Fatalf("buckets = %v", got)
	}
}

func TestComputeOutcomeBudgetWeeklyReset(t *testing.T) {
	anchor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	now := anchor.Add(15 * 24 * time.Hour)
	_, _, index := outcomeCycleStart("weekly", anchor, now)
	if index != 2 {
		t.Fatalf("weekly index = %d, want 2", index)
	}
	// One-time used up in earlier weeks; a fresh week brings the recurring $20 back.
	b := computeOutcomeBudget(outcomeBudgetInput{
		OneTimeUSD: 120, RecurringUSD: 20, Period: "weekly", Approved: true, Anchor: anchor, Now: now,
		SpentLifetime: 200, SpentByCycle: []float64{120, 80, 0},
	})
	if b.TotalUSD != 20 || b.LeftUSD != 20 {
		t.Fatalf("weekly reset budget = %+v", b)
	}
	if !outcomeShouldResume(protocol.OutcomePausedBudget, b) {
		t.Fatal("a budget-paused outcome resumes when a new cycle brings money")
	}
	if outcomeShouldResume(protocol.OutcomePaused, b) {
		t.Fatal("a manual pause never resumes on its own (TON-169 review #1)")
	}
}

func TestOutcomePauseRules(t *testing.T) {
	out := protocol.OutcomeBudget{Approved: true, TotalUSD: 100, SpentUSD: 100, LeftUSD: 0}
	for _, st := range []protocol.OutcomeStatus{protocol.OutcomeRunning, protocol.OutcomeMetMonitoring} {
		if !outcomeShouldPause(st, out) {
			t.Fatalf("%s with no budget left should pause", st)
		}
	}
	for _, st := range []protocol.OutcomeStatus{protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval, protocol.OutcomePausedBudget, protocol.OutcomePaused, protocol.OutcomeCompleted} {
		if outcomeShouldPause(st, out) {
			t.Fatalf("%s should not pause again", st)
		}
	}
	if outcomeShouldResume(protocol.OutcomePausedBudget, out) {
		t.Fatal("no money: stay paused")
	}
}

func TestOutcomeTurnMayWrite(t *testing.T) {
	allowed := []struct{ method, path string }{
		{"POST", "/api/outcomes"},
		{"PATCH", "/api/outcomes/OC-1"},
		{"POST", "/api/outcomes/OC-1/readings"},
		{"PATCH", "/api/outcomes/OC-1/readings/r1"},
		{"DELETE", "/api/outcomes/OC-1/readings/r1"},
		{"PUT", "/api/outcomes/OC-1/tasks"},
		{"POST", "/api/outcomes/OC-1/budget/request"},
		{"POST", "/api/outcomes/OC-1/complete"},
		{"POST", "/api/outcomes/OC-1/links"},
		{"GET", "/api/outcomes"},
		{"GET", "/api/outcomes/OC-1"},
		{"GET", "/api/outcomes/OC-1/requests/r1"},
	}
	sc := TurnScope{ThreadID: "t1"}
	for _, c := range allowed {
		if !TurnTokenMayCall(c.method, c.path, sc) {
			t.Errorf("%s %s should be allowed for turn tokens", c.method, c.path)
		}
	}
	refused := []struct{ method, path string }{
		{"POST", "/api/outcomes/OC-1/approve"},
		{"POST", "/api/outcomes/OC-1/track"},
		{"POST", "/api/outcomes/OC-1/dismiss"},
		{"POST", "/api/outcomes/OC-1/pause"},
		{"POST", "/api/outcomes/OC-1/resume"},
		{"POST", "/api/outcomes/OC-1/stop"},
		{"POST", "/api/outcomes/OC-1/budget/decide"},
		{"DELETE", "/api/outcomes/OC-1"},
	}
	for _, c := range refused {
		if TurnTokenMayCall(c.method, c.path, sc) {
			t.Errorf("%s %s must be refused for turn tokens (decisions are people's)", c.method, c.path)
		}
	}
}

// Finding 46: Generated default budget tiers must stay within MaxOutcomeBudgetUSD and deduplicate
// tiers that collapse to the same amounts at the boundary.
func TestDefaultOutcomeBudgetTiersRespectApprovalLimit(t *testing.T) {
	tiers := protocol.DefaultOutcomeBudgetTiers(800_000, 0, "")
	if len(tiers) != 3 || tiers[0].OneTimeUSD != 280_000 || tiers[1].OneTimeUSD != 800_000 || tiers[2].OneTimeUSD != protocol.MaxOutcomeBudgetUSD {
		t.Fatalf("800k tiers = %+v", tiers)
	}

	maxTiers := protocol.DefaultOutcomeBudgetTiers(protocol.MaxOutcomeBudgetUSD, 0, "")
	if len(maxTiers) != 2 || maxTiers[0].OneTimeUSD != 350_000 || maxTiers[1].OneTimeUSD != protocol.MaxOutcomeBudgetUSD || !maxTiers[1].Suggested {
		t.Fatalf("1M tiers should dedupe to 2, got %+v", maxTiers)
	}

	recLarge := protocol.DefaultOutcomeBudgetTiers(0, 700_000, "monthly")
	if len(recLarge) != 3 || recLarge[2].RecurringUSD != protocol.MaxOutcomeBudgetUSD {
		t.Fatalf("700k/mo tiers = %+v", recLarge)
	}

	recMax := protocol.DefaultOutcomeBudgetTiers(0, protocol.MaxOutcomeBudgetUSD, "weekly")
	if len(recMax) != 2 || recMax[0].RecurringUSD != 500_000 || recMax[1].RecurringUSD != protocol.MaxOutcomeBudgetUSD || !recMax[1].Suggested {
		t.Fatalf("1M/wk tiers should dedupe to 2, got %+v", recMax)
	}

	tiny := protocol.DefaultOutcomeBudgetTiers(1, 0, "")
	if len(tiny) != 2 || tiny[0].OneTimeUSD != 1 || !tiny[0].Suggested || tiny[1].OneTimeUSD <= 1 {
		t.Fatalf("$1 tiers should not duplicate Pilot=$1, got %+v", tiny)
	}
}

// Finding 12: DecideOutcomeBudget enforces requestId matching and refuses stale approvals when
// a budget request was dismissed, already decided, or replaced with a different recurring schedule.
func TestDecideOutcomeBudgetStaleRequestAndRecurringValidation(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-db-"+randomHex(3), "", "", 0)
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

	base, target := 10.0, 5.0
	o := decode(f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Latency", Unit: "ms", Direction: "lower", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40,
	}).Body.Bytes())
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID,
	}).Body.Bytes())

	// Top-up request r1: $50 one-time only.
	o = decode(f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{
		OneTimeUSD: 50, Reason: "Need more",
	}).Body.Bytes())
	r1ID := o.Budget.PendingRequest.ID

	// Unsolicited recurringUsd on a one-time-only request must 400.
	badRec := 100.0
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		RequestID: r1ID, Approve: true, RecurringUSD: &badRec,
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsolicited recurring: %d %s, want 400", rec.Code, rec.Body)
	}

	// Captain replaces r1 with r2: $50 + $800/wk.
	o = decode(f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{
		OneTimeUSD: 50, RecurringUSD: 800, RecurringPeriod: "weekly", Reason: "Weekly runs",
	}).Body.Bytes())
	r2ID := o.Budget.PendingRequest.ID
	if r2ID == r1ID {
		t.Fatal("expected replacement request to get a new id")
	}

	// Stale approval referencing r1ID must 409 Conflict!
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		RequestID: r1ID, Approve: true,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("stale requestId decide: %d %s, want 409", rec.Code, rec.Body)
	}

	// Stale override omitting recurringUsd against r2 ($50 + $800/wk) must 409 Conflict!
	fifty := 50.0
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		Approve: true, OneTimeUSD: &fifty,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("override omitting recurring against recurring request: %d %s, want 409", rec.Code, rec.Body)
	}

	// Decline r2 cleanly, then ensure approving r2 again returns 409 Conflict!
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		RequestID: r2ID, Approve: false,
	}); rec.Code != http.StatusOK {
		t.Fatalf("decline r2: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		RequestID: r2ID, Approve: true,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("approve already-declined r2: %d %s, want 409", rec.Code, rec.Body)
	}
}
