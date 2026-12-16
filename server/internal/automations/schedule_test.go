package automations

import (
	"strings"
	"testing"
	"time"
)

func mustSchedule(t *testing.T, expr, tz string) *Schedule {
	t.Helper()
	s, err := ParseSchedule(expr, tz)
	if err != nil {
		t.Fatalf("ParseSchedule(%q, %q): %v", expr, tz, err)
	}
	return s
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseScheduleRejects(t *testing.T) {
	for _, tc := range []struct{ expr, tz, want string }{
		{"*/2 * * * *", "UTC", "every 5 minutes"},
		{"* * * * *", "UTC", "every 5 minutes"},
		{"0 9 * *", "UTC", "5 fields"},
		{"@every 10m", "UTC", "@every"},
		{"TZ=UTC 0 9 * * *", "", "separately"},
		{"0 9 * * *", "Mars/Olympus", "unknown timezone"},
		{"0 9 * * *", "Local", "ambiguous"},
		{"0 0 30 2 *", "UTC", "never runs"},
		{"", "UTC", "needs a cron"},
		// Restricted to some days or months, still every minute on those (review #3).
		{"* * 15-31 * *", "UTC", "every 5 minutes"},
		{"* * * 7 *", "UTC", "every 5 minutes"},
		{"*/2 * * 12 *", "Asia/Shanghai", "every 5 minutes"},
		{"* 3 * * 0", "UTC", "every 5 minutes"},
	} {
		_, err := ParseSchedule(tc.expr, tc.tz)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParseSchedule(%q, %q) = %v, want error containing %q", tc.expr, tc.tz, err, tc.want)
		}
	}
	// Exactly every 5 minutes is allowed; so are descriptors.
	mustSchedule(t, "*/5 * * * *", "UTC")
	mustSchedule(t, "@daily", "Asia/Shanghai")
	mustSchedule(t, "*/5 9-17 * 7 1-5", "UTC")
	mustSchedule(t, "0 9 15-31 * *", "UTC")
}

func TestScheduleNextInZone(t *testing.T) {
	s := mustSchedule(t, "0 9 * * 1-5", "Asia/Shanghai")
	// Wed 2026-12-16 12:00Z = 20:00 Shanghai: next is Thu 09:00 Shanghai = 01:00Z.
	if got := s.Next(at(t, "2026-12-16T12:00:00Z")); !got.Equal(at(t, "2026-12-17T01:00:00Z")) {
		t.Fatalf("next weekday = %v", got)
	}
	// Fri 09:00 Shanghai → Mon 09:00 Shanghai.
	if got := s.Next(at(t, "2026-12-18T01:00:00Z")); !got.Equal(at(t, "2026-12-21T01:00:00Z")) {
		t.Fatalf("after Friday = %v", got)
	}
}

// DST: wall-clock schedules keep their local time across both changes; a time inside the
// spring-forward gap runs right after it; a time in the repeated fall-back hour runs once.
// Interval schedules (hour = *) keep their absolute spacing.
func TestScheduleDST(t *testing.T) {
	ny := "America/New_York"
	daily9 := mustSchedule(t, "0 9 * * *", ny)
	// 2026-03-08 is spring forward in New York (02:00 → 03:00): 09:00 EDT = 13:00Z the day of,
	// 14:00Z the day before (EST).
	if got := daily9.Next(at(t, "2026-03-07T15:00:00Z")); !got.Equal(at(t, "2026-03-08T13:00:00Z")) {
		t.Fatalf("09:00 on spring-forward day = %v", got)
	}
	// 2026-11-01 is fall back (02:00 → 01:00): 09:00 EST = 14:00Z.
	if got := daily9.Next(at(t, "2026-10-31T14:00:00Z")); !got.Equal(at(t, "2026-11-01T14:00:00Z")) {
		t.Fatalf("09:00 on fall-back day = %v", got)
	}

	gap := mustSchedule(t, "30 2 * * *", ny)
	// 02:30 does not exist on 2026-03-08: it runs at 03:30 EDT (07:30Z), once.
	first := gap.Next(at(t, "2026-03-07T12:00:00Z"))
	if !first.Equal(at(t, "2026-03-08T07:30:00Z")) {
		t.Fatalf("02:30 in the gap = %v, want 03:30 EDT", first)
	}
	if next := gap.Next(first); !next.Equal(at(t, "2026-03-09T06:30:00Z")) {
		t.Fatalf("after the gap day = %v", next)
	}

	repeat := mustSchedule(t, "30 1 * * *", ny)
	// 01:30 happens twice on 2026-11-01 (EDT then EST): it runs once, at the first.
	a := repeat.Next(at(t, "2026-10-31T12:00:00Z"))
	if !a.Equal(at(t, "2026-11-01T05:30:00Z")) {
		t.Fatalf("first 01:30 = %v", a)
	}
	if b := repeat.Next(a); !b.Equal(at(t, "2026-11-02T06:30:00Z")) {
		t.Fatalf("repeated hour ran twice: next = %v", b)
	}

	every15 := mustSchedule(t, "*/15 * * * *", ny)
	// Across the fall-back hour the 15-minute spacing holds in absolute time.
	cur := at(t, "2026-11-01T05:00:00Z")
	for i := 0; i < 12; i++ {
		n := every15.Next(cur)
		if d := n.Sub(cur); d != 15*time.Minute {
			t.Fatalf("step %d: gap %v at %v", i, d, n)
		}
		cur = n
	}
}

// Runs missed while the server was down fold into one run, and the cursor moves past now.
func TestScheduleFold(t *testing.T) {
	s := mustSchedule(t, "0 9 * * *", "UTC")
	due := at(t, "2026-12-10T09:00:00Z")
	now := at(t, "2026-12-13T12:00:00Z")
	count, latest, next := s.Fold(due, now)
	if count != 4 || !latest.Equal(at(t, "2026-12-13T09:00:00Z")) || !next.Equal(at(t, "2026-12-14T09:00:00Z")) {
		t.Fatalf("fold = %d %v %v", count, latest, next)
	}
	// Not due yet: nothing to fire.
	if c, _, n := s.Fold(at(t, "2026-12-20T09:00:00Z"), now); c != 0 || !n.Equal(at(t, "2026-12-20T09:00:00Z")) {
		t.Fatalf("not due = %d %v", c, n)
	}
}

func TestDescribe(t *testing.T) {
	for expr, want := range map[string]string{
		"0 9 * * 1-5":  "Weekdays at 9:00 AM Asia/Shanghai",
		"30 10 * * 1":  "Every Monday at 10:30 AM Asia/Shanghai",
		"0 2 * * *":    "Daily at 2:00 AM Asia/Shanghai",
		"15 * * * *":   "Hourly at :15",
		"*/30 * * * *": "Every 30 minutes",
		"0 16 * * 5":   "Every Friday at 4:00 PM Asia/Shanghai",
		"0 9 1 * *":    "Monthly on day 1 at 9:00 AM Asia/Shanghai",
		"0 9 * * 1,3":  "Mon, Wed at 9:00 AM Asia/Shanghai",
		"7 3 2 6 *":    "Cron 7 3 2 6 * Asia/Shanghai",
	} {
		if got := Describe(expr, "Asia/Shanghai"); got != want {
			t.Errorf("Describe(%q) = %q, want %q", expr, got, want)
		}
	}
}

func TestValidateWakeTime(t *testing.T) {
	now := at(t, "2026-12-16T12:00:00Z")
	if err := ValidateWakeTime(now.Add(2*time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := ValidateWakeTime(now.Add(8*24*time.Hour), now); err == nil {
		t.Fatal("8 days out should be refused")
	}
	if err := ValidateWakeTime(now.Add(10*time.Second), now); err == nil {
		t.Fatal("10s out should be refused")
	}
}
