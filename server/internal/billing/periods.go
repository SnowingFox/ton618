package billing

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// The periods of an account are a month each and are counted from its anchor: the moment when its plan began, or what Stripe
// counts from. So they keep the day of the anchor, also after a shorter month (TON-646).

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// addMonths adds n calendar months, clamping the day to the target month's length (Jan 31
// + 1 month = Feb 28/29, not Mar 3).
func addMonths(t time.Time, n int) time.Time {
	t = t.UTC()
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}

// monthsTo is the number of the first period end of anchor that is after t.
func monthsTo(anchor, t time.Time) int {
	anchor, t = anchor.UTC(), t.UTC()
	n := (t.Year()-anchor.Year())*12 + int(t.Month()-anchor.Month()) - 1
	for !addMonths(anchor, n).After(t) {
		n++
	}
	return n
}

// onAnchor: a period of anchor starts and another one ends at t.
func onAnchor(anchor, t time.Time) bool { return addMonths(anchor, monthsTo(anchor, t)-1).Equal(t) }

// shortestPeriod: a period that an older version ended on a wrong day is followed by one of more than a month, not by one of
// a few days with everything included again.
const shortestPeriod = 15 * 24 * time.Hour

// nextPeriod is the period that contains now (now ≥ end), after one that ended at end. It starts where that one ended. When
// nobody looked for longer than a month, it is the last of the periods since then, and the ones between are left out.
func nextPeriod(anchor, end, now time.Time) (time.Time, time.Time) {
	n := monthsTo(anchor, end)
	if addMonths(anchor, n).Sub(end) < shortestPeriod {
		n++
	}
	start := end
	for !now.Before(addMonths(anchor, n)) {
		start = addMonths(anchor, n)
		n++
	}
	return start, addMonths(anchor, n)
}

// periodAnchor finds what the periods of the account are counted from. The stored anchor holds while it explains the current
// period. Else the account is from an older version, or one that still drains has changed its plan: then it is the last change
// of the plan, and without one the first period that the ledger knows. A period ends or starts on the day of its anchor, or
// on the last day of a shorter month, so the later day of the two is the one.
func periodAnchor(ctx context.Context, tx *db.BillingTx, acct *db.BillingAccount) (time.Time, error) {
	start, end := acct.PeriodStart, acct.PeriodEnd
	if a := acct.PeriodAnchor; a != nil && (onAnchor(*a, start) || onAnchor(*a, end)) {
		return *a, nil
	}
	changed, err := tx.LastPlanChange(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if changed != nil {
		return *changed, nil
	}
	if s, e, found, err := tx.FirstPeriodReset(ctx); err != nil {
		return time.Time{}, err
	} else if found {
		start, end = s, e
	}
	if end.UTC().Day() > start.UTC().Day() {
		return end, nil
	}
	return start, nil
}

// beginPeriods starts the periods of a new plan at now.
func beginPeriods(a *db.BillingAccount, now time.Time) {
	now = now.UTC().Truncate(time.Microsecond) // as the database keeps it
	a.PeriodAnchor = &now
	a.PeriodStart, a.PeriodEnd = now, addMonths(now, 1)
	a.MachineMinutesUsed, a.ModelMicrosUsed = 0, 0
}
