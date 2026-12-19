package api

import (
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
