package api

import (
	"math"
	"sort"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Outcome budget math (TON-169, TON-288). An approved budget is a one-time startup amount plus an
// optional recurring amount per week or month that resets each cycle: unused recurring money does
// not roll over, and spend beyond a cycle's recurring amount draws the one-time amount down.
//
// Cycles start at the recurring schedule's anchor and repeat every period (monthly rollovers clamp
// month-end dates like Jan 31 -> Feb 28 / Feb 29, Mar 31, Apr 30). Recurring rate changes take
// effect strictly from their approval timestamp so raising a recurring rate never retroactively
// credits past cycles or resurrects already-spent one-time funds.

// addMonthsClamped advances anchor by months calendar months while clamping the day of month to
// the target month's last day (avoiding Go AddDate's Jan 31 -> Mar 3 drift).
func addMonthsClamped(anchor time.Time, months int) time.Time {
	y, m, d := anchor.Date()
	totalMonths := y*12 + int(m-1) + months
	targetYear := totalMonths / 12
	targetMonthIdx := totalMonths % 12
	if targetMonthIdx < 0 {
		targetMonthIdx += 12
		targetYear--
	}
	targetMonth := time.Month(targetMonthIdx + 1)
	lastDay := time.Date(targetYear, targetMonth+1, 0, 0, 0, 0, 0, anchor.Location()).Day()
	if d > lastDay {
		d = lastDay
	}
	return time.Date(targetYear, targetMonth, d, anchor.Hour(), anchor.Minute(), anchor.Second(), anchor.Nanosecond(), anchor.Location())
}

func outcomeCycleStep(period string, anchor time.Time, n int) time.Time {
	if period == "weekly" {
		return anchor.Add(time.Duration(n) * 7 * 24 * time.Hour)
	}
	return addMonthsClamped(anchor, n)
}

// outcomeCycleStart returns the start of the cycle containing now and the next reset, for a
// recurring period anchored at anchor. Zero times when there is no recurring period.
func outcomeCycleStart(period string, anchor, now time.Time) (start, next time.Time, index int) {
	if period != "weekly" && period != "monthly" || anchor.IsZero() || now.Before(anchor) {
		return time.Time{}, time.Time{}, 0
	}
	if period == "weekly" {
		index = int(now.Sub(anchor) / (7 * 24 * time.Hour))
	} else {
		index = (now.Year()-anchor.Year())*12 + int(now.Month()-anchor.Month())
		if index < 0 {
			index = 0
		}
		for index > 0 && outcomeCycleStep(period, anchor, index).After(now) {
			index--
		}
		for !outcomeCycleStep(period, anchor, index+1).After(now) {
			index++
		}
	}
	start = outcomeCycleStep(period, anchor, index)
	return start, outcomeCycleStep(period, anchor, index+1), index
}

// outcomeBudgetRateChange is one approved recurring schedule effective from EffectiveAt.
type outcomeBudgetRateChange struct {
	EffectiveAt     time.Time
	RecurringUSD    float64
	RecurringPeriod string
}

// outcomeBudgetInput is everything the budget needs besides the stored amounts.
type outcomeBudgetInput struct {
	OneTimeUSD   float64
	RecurringUSD float64
	Period       string
	Approved     bool
	// Anchor is the first budget approval (cycles start here when History is empty).
	Anchor time.Time
	Now    time.Time
	// SpentLifetime is every counted turn since tracking started.
	SpentLifetime float64
	// SpentByCycle is the spend of each recurring cycle since the anchor, oldest first; the last
	// entry is the current cycle. Spend before the anchor (measuring for free) is not in it.
	// Used when History is empty (unit tests / legacy fallback).
	SpentByCycle []float64
	// TimedCosts are exact-timestamp usage costs since spend_since (no hour truncation).
	TimedCosts []timedCost
	// History is the chronological sequence of approved recurring rates (effective-from).
	History []outcomeBudgetRateChange
}

// computeOutcomeBudget fills the budget numbers the cards show.
//
// With a recurring amount, every cycle gets its effective RecurringUSD; whatever a cycle spends
// above it comes out of the one-time amount, and unused recurring money is gone when the cycle
// ends (it never covers a later cycle's overspend). Spend before the first approval also draws the
// one-time amount. The card shows the current cycle: total = one-time left at its start + the
// cycle's recurring allowance, spent = this cycle's spend.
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
	if len(in.History) > 0 {
		return computeOutcomeBudgetWithHistory(in, b)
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

type budgetEpoch struct {
	anchor    time.Time
	end       time.Time // zero for the final active epoch
	period    string    // "" (non-recurring) | "weekly" | "monthly"
	recurring bool
	changes   []outcomeBudgetRateChange
}

func buildBudgetEpochs(history []outcomeBudgetRateChange) []budgetEpoch {
	sorted := make([]outcomeBudgetRateChange, len(history))
	copy(sorted, history)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].EffectiveAt.Before(sorted[j].EffectiveAt)
	})
	var epochs []budgetEpoch
	for _, ch := range sorted {
		isRec := ch.RecurringUSD > 0 && (ch.RecurringPeriod == "weekly" || ch.RecurringPeriod == "monthly")
		period := ""
		if isRec {
			period = ch.RecurringPeriod
		}
		if len(epochs) == 0 {
			epochs = append(epochs, budgetEpoch{
				anchor: ch.EffectiveAt, period: period, recurring: isRec,
				changes: []outcomeBudgetRateChange{ch},
			})
			continue
		}
		last := &epochs[len(epochs)-1]
		if last.recurring != isRec || last.period != period {
			last.end = ch.EffectiveAt
			epochs = append(epochs, budgetEpoch{
				anchor: ch.EffectiveAt, period: period, recurring: isRec,
				changes: []outcomeBudgetRateChange{ch},
			})
			continue
		}
		last.changes = append(last.changes, ch)
	}
	return epochs
}

func sumCostsInWindow(costs []timedCost, start, end time.Time, openEnd bool) float64 {
	sum := 0.0
	for _, c := range costs {
		if !start.IsZero() && c.At.Before(start) {
			continue
		}
		if !openEnd && !c.At.Before(end) {
			continue
		}
		sum += c.USD
	}
	return sum
}

// evalCycleWindow accounts for one cycle [cStart, cEnd) (or [cStart, +inf) when openEnd is true)
// splitting at any rate changes strictly inside the cycle so a mid-cycle increase applies only
// to subsequent spend and never retroactively converts spent one-time funds into rollover.
func evalCycleWindow(costs []timedCost, changes []outcomeBudgetRateChange, cStart, cEnd, cutoff time.Time, openEnd bool) (spend, recurringUsed, overflow, endRate float64) {
	rate := changes[0].RecurringUSD
	var mids []outcomeBudgetRateChange
	for _, ch := range changes {
		if !ch.EffectiveAt.After(cStart) {
			rate = ch.RecurringUSD
			continue
		}
		if !openEnd && !ch.EffectiveAt.Before(cEnd) {
			break
		}
		if openEnd && !cutoff.IsZero() && ch.EffectiveAt.After(cutoff) {
			break
		}
		mids = append(mids, ch)
	}
	curStart := cStart
	curRate := rate
	for _, ch := range mids {
		subSpend := sumCostsInWindow(costs, curStart, ch.EffectiveAt, false)
		avail := math.Max(0, curRate-recurringUsed)
		used := math.Min(subSpend, avail)
		recurringUsed += used
		overflow += subSpend - used
		spend += subSpend
		curStart = ch.EffectiveAt
		curRate = ch.RecurringUSD
	}
	subSpend := sumCostsInWindow(costs, curStart, cEnd, openEnd)
	avail := math.Max(0, curRate-recurringUsed)
	used := math.Min(subSpend, avail)
	recurringUsed += used
	overflow += subSpend - used
	spend += subSpend
	return spend, recurringUsed, overflow, curRate
}

func computeOutcomeBudgetWithHistory(in outcomeBudgetInput, b protocol.OutcomeBudget) protocol.OutcomeBudget {
	epochs := buildBudgetEpochs(in.History)
	if len(epochs) == 0 {
		return b
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	// Pre-approval spend (before first approval) draws from one-time funds.
	overflow := 0.0
	for _, c := range in.TimedCosts {
		if c.At.Before(epochs[0].anchor) {
			overflow += c.USD
		}
	}
	// Filter active epoch for `now`: process all epochs that started on or before `now` (always at
	// least epochs[0] in case of minor clock skew right after approval).
	activeIdx := 0
	for i := 1; i < len(epochs); i++ {
		if !epochs[i].anchor.After(now) {
			activeIdx = i
		}
	}
	for i := 0; i < activeIdx; i++ {
		ep := epochs[i]
		if !ep.recurring {
			overflow += sumCostsInWindow(in.TimedCosts, ep.anchor, ep.end, false)
			continue
		}
		for j := 0; ; j++ {
			cStart := outcomeCycleStep(ep.period, ep.anchor, j)
			if !cStart.Before(ep.end) {
				break
			}
			cEnd := outcomeCycleStep(ep.period, ep.anchor, j+1)
			if cEnd.After(ep.end) {
				cEnd = ep.end
			}
			_, _, cycOverflow, _ := evalCycleWindow(in.TimedCosts, ep.changes, cStart, cEnd, ep.end, false)
			overflow += cycOverflow
		}
	}

	active := epochs[activeIdx]
	if !active.recurring {
		curSpend := sumCostsInWindow(in.TimedCosts, active.anchor, time.Time{}, true)
		oneTimeLeft := math.Max(0, in.OneTimeUSD-overflow)
		b.TotalUSD = round2(oneTimeLeft)
		b.SpentUSD = round2(curSpend)
		b.LeftUSD = round2(math.Max(0, b.TotalUSD-b.SpentUSD))
		return b
	}
	effNow := now
	if effNow.Before(active.anchor) {
		effNow = active.anchor
	}
	start, next, curIdx := outcomeCycleStart(active.period, active.anchor, effNow)
	for j := 0; j < curIdx; j++ {
		cStart := outcomeCycleStep(active.period, active.anchor, j)
		cEnd := outcomeCycleStep(active.period, active.anchor, j+1)
		_, _, cycOverflow, _ := evalCycleWindow(in.TimedCosts, active.changes, cStart, cEnd, cEnd, false)
		overflow += cycOverflow
	}
	curSpend, recurringUsed, _, curRate := evalCycleWindow(in.TimedCosts, active.changes, start, next, effNow, true)
	oneTimeLeft := math.Max(0, in.OneTimeUSD-overflow)
	effectiveRecCap := math.Max(recurringUsed, curRate)
	b.TotalUSD = round2(oneTimeLeft + effectiveRecCap)
	b.SpentUSD = round2(curSpend)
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
		out = append(out, outcomeCycleStep(period, anchor, i))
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
