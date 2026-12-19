package automations_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestIsQuotaOrRateLimitError(t *testing.T) {
	yes := []struct{ code, msg string }{
		{"rate_limited", ""},
		{"quota_exceeded", ""},
		{"supply_exhausted", "Official models are temporarily unavailable"},
		{"", "API Error: 429 Too Many Requests"},
		{"", "You have exhausted your capacity on this model. Your quota will reset after 2h15m30s."},
		{"", "Quota exceeded; model available again at 2026-12-19T14:30:00Z"},
		{"", "You've hit your limit · resets 5pm (UTC)"},
		{"user_gateway_error", "HTTP 429 rate_limit_error: retry in 42s"},
	}
	for _, tc := range yes {
		if !automations.IsQuotaOrRateLimitError(tc.code, tc.msg) {
			t.Errorf("expected quota/429 match for code=%q msg=%q", tc.code, tc.msg)
		}
	}

	no := []struct{ code, msg string }{
		{"", ""},
		{"auth_error", "401 Unauthorized: invalid API key"},
		{"", "The captain is archived"},
		{"crew_limit", "HTTP 429 crew_limit: maxConcurrentCrew reached"},
		{"", "write failed: disk quota exceeded"},
		{"", "exit status 1"},
	}
	for _, tc := range no {
		if automations.IsQuotaOrRateLimitError(tc.code, tc.msg) {
			t.Errorf("unexpected quota/429 match for code=%q msg=%q", tc.code, tc.msg)
		}
	}
}

func TestParseQuotaResetTime(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		msg  string
		want time.Time
		ok   bool
	}{
		{
			name: "reset after compound duration",
			msg:  "You have exhausted your capacity on this model. Your quota will reset after 2h15m30s.",
			want: now.Add(2*time.Hour + 15*time.Minute + 30*time.Second),
			ok:   true,
		},
		{
			name: "reset after spaced words",
			msg:  "Quota limit hit, resets in 1 hour 20 minutes",
			want: now.Add(80 * time.Minute),
			ok:   true,
		},
		{
			name: "retry after bare seconds",
			msg:  "429 Too Many Requests. Retry-After: 120",
			want: now.Add(120 * time.Second),
			ok:   true,
		},
		{
			name: "available again at RFC3339",
			msg:  "Quota reached. Model will be available again at 2026-12-19T14:30:00Z.",
			want: time.Date(2026, 12, 19, 14, 30, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "available again at SQL datetime UTC+8",
			msg:  "Quota exhausted, available again at 2026-12-19 21:00:00 UTC+8",
			want: time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "resets time of day UTC",
			msg:  "You've hit your limit · resets 3pm (UTC)",
			want: time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "available again at earlier time rolls to next day",
			msg:  "Quota limit reached, available again at 07:30 UTC",
			want: time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "month day year time",
			msg:  "Limit exceeded; available again at Dec 19, 2026 2:15 PM UTC",
			want: time.Date(2026, 12, 19, 14, 15, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "trailing cap mention does not inflate relative duration",
			msg:  "Rate limit exceeded: try again in 1m (24h cap reached)",
			want: now.Add(1 * time.Minute),
			ok:   true,
		},
		{
			name: "plain 429 without reset time",
			msg:  "API Error: 429 Too Many Requests",
			ok:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := automations.ParseQuotaResetTime(tc.msg, now)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (got %v)", ok, tc.ok, got)
			}
			if ok && !got.Equal(tc.want) {
				t.Fatalf("got %s, want %s", got.Format(time.RFC3339), tc.want.Format(time.RFC3339))
			}
		})
	}

	// Yearless month+day rolls forward across New Year (Dec 31 -> Jan 1 next year).
	dec31 := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	gotNY, okNY := automations.ParseQuotaResetTime("You've hit your limit · resets Jan 1 at 3am UTC", dec31)
	wantNY := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	if !okNY || !gotNY.Equal(wantNY) {
		t.Fatalf("new year rollover: ok=%v got=%s want=%s", okNY, gotNY, wantNY)
	}
}

func TestComputeQuotaRetryAtBufferAndBackoff(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

	// Parsed duration gets +30s buffer.
	at, parsed := automations.ComputeQuotaRetryAt("quota will reset after 45m", 0, now)
	if !parsed || !at.Equal(now.Add(45*time.Minute+automations.QuotaRetryBuffer)) {
		t.Fatalf("parsed=%v at=%s", parsed, at)
	}

	// Unparseable 429 backs off: 5m, 15m, 45m.
	for i, want := range []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute} {
		at, parsed := automations.ComputeQuotaRetryAt("API Error: 429 Too Many Requests", i, now)
		if parsed || !at.Equal(now.Add(want)) {
			t.Fatalf("attempt %d: parsed=%v at=%s want +%s", i, parsed, at, want)
		}
	}

	// Far-future duration clamps to 24h.
	at, parsed = automations.ComputeQuotaRetryAt("reset after 72h", 0, now)
	if !parsed || !at.Equal(now.Add(automations.MaxQuotaRetryDelay)) {
		t.Fatalf("clamp: parsed=%v at=%s", parsed, at)
	}
}

// End-to-end DB scheduler test: a daily outcome check (max_runs_per_day=1) fails on a 429 with
// `reset after 2h15m`, schedules a retry at reset+30s, does NOT fire early, DOES fire after the
// reset (bypassing the daily cap because it retries today's failed run), and succeeds.
func TestScheduledAutomationRetriesAfterQuotaReset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// Daily check at 09:00 UTC, capped at 1 run per day (like a daily outcome check).
	due := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	*f.clock = due
	a := f.automation(t, db.AutomationRow{MaxRunsPerDay: 1}, db.AutomationTriggerRow{
		Kind: "schedule", Cron: "0 9 * * *", Timezone: "UTC", NextFireAt: &due,
	})

	// 1. Trigger fires at 09:00 UTC. Create a real turn row in Postgres matching the fake turn id.
	f.svc.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("initial deliveries = %d, want 1", f.send.count())
	}
	runs, _ := f.store.ListAutomationRuns(ctx, a.ID, 10)
	if len(runs) != 1 || runs[0].Status != "running" {
		t.Fatalf("initial runs = %+v", runs)
	}
	firstRun := runs[0]
	// Insert a matching failed turn (429 quota error with reset after 2h15m).
	_, err := f.store.Pool().Exec(ctx, `
		INSERT INTO turns (id, thread_id, user_message, harness, status, error_code, error_message)
		VALUES ($1, $2, 'check', 'claude-code', 'failed', 'rate_limited',
			'API Error: 429 Your quota will reset after 2h15m.')
	`, firstRun.TurnID, f.captain.ID)
	if err != nil {
		t.Fatalf("insert failed turn: %v", err)
	}

	// 2. Finalize on next tick at 09:01 UTC -> failed run gets retry_at = 11:16:30 UTC!
	*f.clock = time.Date(2026, 12, 19, 9, 1, 0, 0, time.UTC)
	f.svc.Tick(ctx)
	runs, _ = f.store.ListAutomationRuns(ctx, a.ID, 10)
	if runs[0].Status != "failed" || runs[0].RetryAt == nil {
		t.Fatalf("expected failed run with retry_at, got %+v", runs[0])
	}
	wantRetry := time.Date(2026, 12, 19, 11, 16, 30, 0, time.UTC)
	if !runs[0].RetryAt.Equal(wantRetry) {
		t.Fatalf("retry_at = %s, want %s", runs[0].RetryAt.UTC(), wantRetry)
	}

	// 3. Before reset time (11:15 UTC): must NOT fire early.
	*f.clock = time.Date(2026, 12, 19, 11, 15, 0, 0, time.UTC)
	f.svc.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("fired early before reset: count = %d", f.send.count())
	}

	// 4. After reset time (11:17 UTC): fires retry even with MaxRunsPerDay=1!
	*f.clock = time.Date(2026, 12, 19, 11, 17, 0, 0, time.UTC)
	f.svc.Tick(ctx)
	if f.send.count() != 2 {
		t.Fatalf("after reset: deliveries = %d, want 2", f.send.count())
	}
	runs, _ = f.store.ListAutomationRuns(ctx, a.ID, 10)
	if len(runs) != 2 || runs[0].TriggerKind != "retry" || runs[0].RetryCount != 1 || runs[0].Status != "running" {
		t.Fatalf("retry run = %+v", runs[0])
	}
	// Original run's retry_at was cleared on claim so it won't fire twice.
	if runs[1].RetryAt != nil {
		t.Fatalf("old run retry_at should be cleared, got %v", runs[1].RetryAt)
	}
}

// Non-quota failures and user-cancelled turns must NOT schedule a retry, and quota retries stop
// after MaxQuotaRetries.
func TestAutomationRetryGuards(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	*f.clock = now

	a := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})

	// Non-quota delivery error -> no retry.
	f.send.err = errors.New("invalid API key")
	run1, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	got1, _ := f.store.GetAutomationRun(ctx, run1.ID)
	if got1.Status != string(protocol.AutomationRunFailed) || got1.RetryAt != nil {
		t.Fatalf("non-quota failure must not schedule retry: %+v", got1)
	}

	// Delivery 429 with `available again at` schedules retry, up to MaxQuotaRetries.
	f.send.err = errors.New("HTTP 429 quota exhausted, available again at 2026-12-19T10:00:00Z")
	run2, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	got2, _ := f.store.GetAutomationRun(ctx, run2.ID)
	wantAt := time.Date(2026, 12, 19, 10, 0, 30, 0, time.UTC)
	if got2.RetryAt == nil || !got2.RetryAt.Equal(wantAt) {
		t.Fatalf("delivery 429 retry_at = %v, want %s", got2.RetryAt, wantAt)
	}

	// At RetryCount == MaxQuotaRetries, no further retry is scheduled.
	runMax, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "retry", RetryCount: automations.MaxQuotaRetries})
	if err != nil {
		t.Fatal(err)
	}
	gotMax, _ := f.store.GetAutomationRun(ctx, runMax.ID)
	if gotMax.RetryAt != nil {
		t.Fatalf("must stop retrying after MaxQuotaRetries: %+v", gotMax)
	}

	// Disabling the automation clears pending retries.
	if err := f.svc.SetEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	got2After, _ := f.store.GetAutomationRun(ctx, run2.ID)
	if got2After.RetryAt != nil {
		t.Fatalf("disabling automation must clear pending retry_at: %+v", got2After.RetryAt)
	}

	// Retries do not double-count against MaxRunsPerDay for subsequent scheduled runs on the same day.
	f.send.err = nil
	a2 := f.automation(t, db.AutomationRow{MaxRunsPerDay: 2}, db.AutomationTriggerRow{Kind: "manual"})
	rInit, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil || rInit.Status != string(protocol.AutomationRunRunning) {
		t.Fatalf("init run = %+v err=%v", rInit, err)
	}
	rRetry, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "retry", RetryCount: 1})
	if err != nil || rRetry.Status != string(protocol.AutomationRunRunning) {
		t.Fatalf("retry run = %+v err=%v", rRetry, err)
	}
	rAfternoon, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil || rAfternoon.Status != string(protocol.AutomationRunRunning) {
		t.Fatalf("afternoon run should NOT be skipped by morning retry: %+v err=%v", rAfternoon, err)
	}
	rThird, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil || rThird.Status != string(protocol.AutomationRunSkipped) {
		t.Fatalf("third scheduled run should hit cap of 2: %+v err=%v", rThird, err)
	}
}
