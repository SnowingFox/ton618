package api

import (
	"math"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Outcome budget math (TON-169). An approved budget is a one-time startup amount plus an
// optional recurring amount per week or month that resets each cycle: unused recurring money does
// not roll over, and spend beyond a cycle's recurring amount draws the one-time amount down.
//
// Cycles start at the budget's anchor (first approval) and repeat every period. For display the
// card shows the current cycle: available = one-time left at the cycle's start + the recurring
// amount, spent = this cycle's spend.

// outcomeCycleStart returns the start of the cycle containing now and the next reset, for a
// recurring period anchored at anchor. Zero times when there is no recurring period.
func outcomeCycleStart(period string, anchor, now time.Time) (start, next time.Time, index int) {
	if period != "weekly" && period != "monthly" || anchor.IsZero() || now.Before(anchor) {
		return time.Time{}, time.Time{}, 0
	}
	step := func(t time.Time, n int) time.Time {
		if period == "weekly" {
			return t.Add(time.Duration(n) * 7 * 24 * time.Hour)
		}
		return t.AddDate(0, n, 0)
	}
	if period == "weekly" {
		index = int(now.Sub(anchor) / (7 * 24 * time.Hour))
	} else {
		index = (now.Year()-anchor.Year())*12 + int(now.Month()-anchor.Month())
		if step(anchor, index).After(now) {
			index--
		}
		if index < 0 {
			index = 0
		}
	}
	start = step(anchor, index)
	return start, step(anchor, index+1), index
}

// outcomeBudgetInput is everything the budget needs besides the stored amounts.
type outcomeBudgetInput struct {
	OneTimeUSD   float64
	RecurringUSD float64
	Period       string
	Approved     bool
	// Anchor is the first budget approval (cycles start here).
	Anchor time.Time
	Now    time.Time
	// SpentLifetime is every counted turn since tracking started.
	SpentLifetime float64
	// SpentByCycle is the spend of each recurring cycle since the anchor, oldest first; the last
	// entry is the current cycle. Spend before the anchor (measuring for free) is not in it.
	// Empty without a recurring period.
	SpentByCycle []float64
}

// computeOutcomeBudget fills the budget numbers the cards show.
//
// With a recurring amount, every cycle gets RecurringUSD; whatever a cycle spends above it comes
// out of the one-time amount, and unused recurring money is gone when the cycle ends (it never
// covers a later cycle's overspend). Spend before the first approval also draws the one-time
// amount. The card shows the current cycle: total = one-time left at its start + the recurring
// amount, spent = this cycle's spend.
func computeOutcomeBudget(in outcomeBudgetInput) protocol.OutcomeBudget {
	b := protocol.OutcomeBudget{
		OneTimeUSD:      round2(in.OneTimeUSD),
		RecurringUSD:    round2(in.RecurringUSD),
		RecurringPeriod: in.Period,
		Approved:        in.Approved,
	}
	if !in.Approved {
		b.SpentUSD = round2(in.SpentLifetime)
		return b
	}
	if in.RecurringUSD <= 0 || (in.Period != "weekly" && in.Period != "monthly") {
		b.TotalUSD = round2(in.OneTimeUSD)
		b.SpentUSD = round2(in.SpentLifetime)
		b.LeftUSD = round2(math.Max(0, b.TotalUSD-b.SpentUSD))
		return b
	}
	start, next, _ := outcomeCycleStart(in.Period, in.Anchor, in.Now)
	cycles := in.SpentByCycle
	current := 0.0
	if len(cycles) > 0 {
		current = cycles[len(cycles)-1]
		cycles = cycles[:len(cycles)-1]
	}
	inCycles := current
	for _, c := range cycles {
		inCycles += c
	}
	// Spend before the anchor (planning, before the first approval) came out of the one-time amount.
	overflow := math.Max(0, in.SpentLifetime-inCycles)
	for _, c := range cycles {
		overflow += math.Max(0, c-in.RecurringUSD)
	}
	oneTimeLeft := math.Max(0, in.OneTimeUSD-overflow)
	b.TotalUSD = round2(oneTimeLeft + in.RecurringUSD)
	b.SpentUSD = round2(current)
	b.LeftUSD = round2(math.Max(0, b.TotalUSD-b.SpentUSD))
	if !start.IsZero() {
		b.PeriodStart = formatOutcomeTS(start)
		b.NextResetAt = formatOutcomeTS(next)
	}
	return b
}

// outcomeCycleBounds lists the start of every recurring cycle from the anchor up to now (the
// last one is the current cycle).
func outcomeCycleBounds(period string, anchor, now time.Time) []time.Time {
	_, _, index := outcomeCycleStart(period, anchor, now)
	if anchor.IsZero() || (period != "weekly" && period != "monthly") || now.Before(anchor) {
		return nil
	}
	out := make([]time.Time, 0, index+1)
	for i := 0; i <= index; i++ {
		if period == "weekly" {
			out = append(out, anchor.Add(time.Duration(i)*7*24*time.Hour))
		} else {
			out = append(out, anchor.AddDate(0, i, 0))
		}
	}
	return out
}

// bucketSpendByCycle sums timed costs into the cycles starting at bounds (costs before the
// first bound are left out; they count as pre-approval spend).
func bucketSpendByCycle(bounds []time.Time, costs []timedCost) []float64 {
	out := make([]float64, len(bounds))
	for _, c := range costs {
		for i := len(bounds) - 1; i >= 0; i-- {
			if !c.At.Before(bounds[i]) {
				out[i] += c.USD
				break
			}
		}
	}
	return out
}

// timedCost is one priced usage row and when it happened.
type timedCost struct {
	At  time.Time
	USD float64
}

// outcomeBudgetLevel: "none" (no approved budget), "ok", "low" (≥ 80% spent: a quiet heads-up),
// "out" (nothing left: pause crew work).
func outcomeBudgetLevel(b protocol.OutcomeBudget) string {
	if !b.Approved || b.TotalUSD <= 0 {
		if b.Approved {
			return "out"
		}
		return "none"
	}
	if b.LeftUSD <= 0 {
		return "out"
	}
	if b.SpentUSD >= b.TotalUSD*0.8 {
		return "low"
	}
	return "ok"
}

// outcomeShouldPause: a running outcome with an approved budget pauses once nothing is left.
func outcomeShouldPause(status protocol.OutcomeStatus, b protocol.OutcomeBudget) bool {
	return protocol.MayStartCrewWork(status) && b.Approved && outcomeBudgetLevel(b) == "out"
}

// outcomeShouldResume: a budget-paused outcome resumes once money is available again (more
// budget approved, or a new cycle started).
func outcomeShouldResume(status protocol.OutcomeStatus, b protocol.OutcomeBudget) bool {
	return status == protocol.OutcomePausedBudget && b.Approved && b.LeftUSD > 0
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func formatOutcomeTS(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
