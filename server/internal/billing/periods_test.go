package billing_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// Periods keep the day on which the plan began (TON-646).

// onDay is the day of a plan in a month, or the month's last one. Worked out without the code under test.
func onDay(year int, month time.Month, day, hour int) time.Time {
	t := time.Date(year, month, day, hour, 0, 0, 0, time.UTC)
	for want := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC).Month(); t.Month() != want; {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// planFrom is a workspace whose plan begins at the clock's time.
func planFrom(t *testing.T, store *db.DB, l *billing.Ledger) string {
	t.Helper()
	ws := newWorkspaceAt(t, store)
	if _, err := l.ChangePlan(context.Background(), ws, billing.PlanPro, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	return ws
}

func wantPeriod(t *testing.T, when string, a billing.AccountView, start, end time.Time) {
	t.Helper()
	if !a.PeriodStart.Equal(start) || !a.PeriodEnd.Equal(end) {
		t.Fatalf("%s: %s to %s, want %s to %s", when, a.PeriodStart, a.PeriodEnd, start, end)
	}
}

func countEntries(t *testing.T, store *db.DB, ws, kind string) (n int) {
	t.Helper()
	if err := store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM billing_ledger WHERE workspace_id = $1 AND entry_type = $2`, ws, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Every day on which a plan can begin, over four years with a leap year.
func TestPeriodsKeepTheDayOfThePlan(t *testing.T) {
	store := openTestDB(t)
	const months = 48
	for day := 1; day <= 31; day++ {
		t.Run(fmt.Sprintf("day %d", day), func(t *testing.T) {
			began := time.Date(2026, 12, day, 10, 0, 0, 0, time.UTC)
			clk := newClock(began)
			l := newLedger(store, billing.Options{Now: clk.Now})
			ws := planFrom(t, store, l)
			at := func(n int) time.Time { return onDay(2026, time.Month(12+n), day, 10) }
			for n := range months {
				use(t, l, ws, fmt.Sprintf("%s-%d", ws, n), 100)
				a := account(t, l, ws)
				wantPeriod(t, fmt.Sprintf("month %d", n), a, at(n), at(n+1))
				if a.MachineMinutesUsed != 100 {
					t.Fatalf("month %d: %d minutes used, want its own 100", n, a.MachineMinutesUsed)
				}
				clk.Set(a.PeriodEnd.Add(-time.Microsecond))
				wantPeriod(t, "just before its end", account(t, l, ws), at(n), at(n+1))
				clk.Set(a.PeriodEnd)
			}
			if n := countEntries(t, store, ws, billing.EntryPlanGrant); n != months {
				t.Errorf("the included part was given %d times in %d months", n, months)
			}
		})
	}
}

func use(t *testing.T, l *billing.Ledger, ws, key string, minutes int64) {
	t.Helper()
	if err := l.RecordMachineUsage(context.Background(), machineUsage(ws, key, minutes)); err != nil {
		t.Fatal(err)
	}
}

// Nobody looked for more than two months: one new period, on the day of the plan, with the included part once.
func TestPeriodAfterAServerWasOff(t *testing.T) {
	store := openTestDB(t)
	for _, day := range []int{1, 15, 28, 29, 30, 31} {
		clk := newClock(time.Date(2026, 12, day, 10, 0, 0, 0, time.UTC))
		l := newLedger(store, billing.Options{Now: clk.Now})
		ws := planFrom(t, store, l)
		for _, c := range []struct {
			now  time.Time
			from time.Month // the month in which the period began, from January 2027 on
		}{
			{onDay(2027, 3, day, 10).Add(5 * time.Hour), 3},
			{onDay(2027, 6, day, 10).Add(-time.Hour), 5},
			{onDay(2028, 2, day, 10), 14},
		} {
			clk.Set(c.now)
			wantPeriod(t, fmt.Sprintf("day %d at %s", day, c.now), account(t, l, ws), onDay(2027, c.from, day, 10), onDay(2027, c.from+1, day, 10))
		}
		if n := countEntries(t, store, ws, billing.EntryPlanGrant); n != 4 {
			t.Errorf("day %d: the included part was given %d times, want 4", day, n)
		}
	}
}

// Two servers meet the end of a period at the same moment.
func TestTwoServersBeginAPeriodOnce(t *testing.T) {
	store := openTestDB(t)
	clk := newClock(time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC))
	servers := []*billing.Ledger{newLedger(store, billing.Options{Now: clk.Now}), newLedger(store, billing.Options{Now: clk.Now})}
	ws := planFrom(t, store, servers[0])
	const months = 14
	for n := 1; n <= months; n++ {
		clk.Set(onDay(2027, time.Month(1+n), 31, 8))
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if i%2 == 0 {
					if _, err := servers[i/2%2].GetAccount(context.Background(), ws); err != nil {
						t.Error(err)
					}
				} else if err := servers[i/2%2].RecordMachineUsage(context.Background(), machineUsage(ws, fmt.Sprintf("%s-%d-%d", ws, n, i), 10)); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		a := account(t, servers[0], ws)
		wantPeriod(t, fmt.Sprintf("month %d", n), a, onDay(2027, time.Month(1+n), 31, 8), onDay(2027, time.Month(2+n), 31, 8))
		if a.MachineMinutesUsed != 40 {
			t.Fatalf("month %d: %d minutes used, want 40", n, a.MachineMinutesUsed)
		}
	}
	if grants, resets := countEntries(t, store, ws, billing.EntryPlanGrant), countEntries(t, store, ws, billing.EntryPeriodReset); grants != months+1 || resets != months {
		t.Errorf("%d grants and %d resets in %d months", grants, resets, months)
	}
}

// Another plan starts a new day.
func TestAnotherPlanStartsANewDay(t *testing.T) {
	store := openTestDB(t)
	clk := newClock(time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC))
	l := newLedger(store, billing.Options{Now: clk.Now})
	ws := planFrom(t, store, l)
	clk.Set(time.Date(2027, 2, 12, 9, 0, 0, 0, time.UTC))
	if _, err := l.ChangePlan(context.Background(), ws, billing.PlanMax, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	for n := range 6 {
		start := onDay(2027, time.Month(2+n), 12, 9)
		clk.Set(start)
		wantPeriod(t, fmt.Sprintf("month %d", n), account(t, l, ws), start, onDay(2027, time.Month(3+n), 12, 9))
	}
}

// Accounts of an older version have no anchor. Their current period stays as it is, and the one after it finds the day again.
func TestOldAccountsFindTheirDay(t *testing.T) {
	store, ctx := openTestDB(t), context.Background()
	at := func(m time.Month, d, h int) time.Time { return time.Date(2027, m, d, h, 0, 0, 0, time.UTC) }
	day := func(t time.Time) *time.Time { return &t }
	type period struct{ start, end time.Time }
	for name, tc := range map[string]struct {
		changed *time.Time // the plan change in the ledger
		first   *period    // the first period_reset in the ledger
		now     period
		next    []time.Time // the ends of the periods after it
	}{
		"a plan of December 30 whose periods have moved": {changed: day(at(0, 30, 10)), now: period{at(3, 30, 10), at(4, 28, 10)}, next: []time.Time{at(5, 30, 10), at(6, 30, 10)}},
		"the same in its period of two days":             {changed: day(at(0, 30, 10)), now: period{at(4, 28, 10), at(4, 30, 10)}, next: []time.Time{at(5, 30, 10), at(6, 30, 10)}},
		"a plan of January 31 in February":               {changed: day(at(1, 31, 8)), now: period{at(1, 31, 8), at(2, 28, 8)}, next: []time.Time{at(3, 31, 8), at(4, 30, 8), at(5, 31, 8)}},
		"calendar months, never changed":                 {now: period{at(1, 1, 0), at(2, 1, 0)}, next: []time.Time{at(3, 1, 0), at(4, 1, 0)}},
		"a database in another time zone":                {now: period{at(1, 31, 16), at(2, 28, 16)}, next: []time.Time{at(3, 31, 16), at(4, 30, 16), at(5, 31, 16)}},
		"the same, its first period is in the ledger": {first: &period{at(1, 31, 16), at(2, 28, 16)}, now: period{at(3, 31, 16), at(4, 28, 16)},
			next: []time.Time{at(5, 31, 16), at(6, 30, 16), at(7, 31, 16)}},
	} {
		t.Run(name, func(t *testing.T) {
			clk := newClock(tc.now.start.Add(time.Hour))
			l := newLedger(store, billing.Options{Now: clk.Now})
			ws := newWorkspaceAt(t, store)
			exec(t, store, `INSERT INTO billing_accounts (workspace_id, plan_id, period_start, period_end, machine_minutes_used) VALUES ($1, 'pro', $2, $3, 7)`, ws, tc.now.start, tc.now.end)
			if tc.changed != nil {
				exec(t, store, `INSERT INTO billing_ledger (workspace_id, entry_type, idempotency_key, created_at) VALUES ($1, 'plan_change', 'change-' || $1, $2)`, ws, *tc.changed)
			}
			if tc.first != nil {
				exec(t, store, `INSERT INTO billing_ledger (workspace_id, entry_type, idempotency_key, created_at, quantity) VALUES ($1, 'period_reset', 'reset-' || $1, $2, jsonb_build_object('periodStart', $2::timestamptz, 'periodEnd', $3::timestamptz))`, ws, tc.first.start, tc.first.end)
			}
			use(t, l, ws, "now-"+ws, 3)
			a := account(t, l, ws)
			wantPeriod(t, "the current period", a, tc.now.start, tc.now.end)
			if a.MachineMinutesUsed != 10 {
				t.Errorf("%d minutes used, want 10", a.MachineMinutesUsed)
			}
			start := tc.now.end
			for _, end := range tc.next {
				clk.Set(start)
				wantPeriod(t, "then", account(t, l, ws), start, end)
				start = end
			}
		})
	}

	// A server from before this rule still runs and changes the plan: it leaves the old anchor behind.
	clk := newClock(at(1, 31, 8))
	l := newLedger(store, billing.Options{Now: clk.Now})
	ws := planFrom(t, store, l)
	exec(t, store, `UPDATE billing_accounts SET plan_id = 'max', period_start = $2, period_end = $3 WHERE workspace_id = $1`, ws, at(2, 14, 9), at(3, 14, 9))
	if _, err := store.Pool().Exec(ctx, `INSERT INTO billing_ledger (workspace_id, entry_type, idempotency_key, created_at) VALUES ($1, 'plan_change', 'older-' || $1, $2)`, ws, at(2, 14, 9)); err != nil {
		t.Fatal(err)
	}
	clk.Set(at(3, 14, 9))
	wantPeriod(t, "after an older server changed the plan", account(t, l, ws), at(3, 14, 9), at(4, 14, 9))
}
