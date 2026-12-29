package automations_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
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
		{"member_cap", "A personal spending cap is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised, or on Jan 1. Ada can raise it."},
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
			name: "comma-separated cap mention with larger unit does not inflate duration",
			msg:  "Rate limit exceeded: try again in 1m, 24h cap reached",
			want: now.Add(1 * time.Minute),
			ok:   true,
		},
		{
			name: "decimal hours duration",
			msg:  "Quota exhausted. Your quota will reset after 1.5 hours.",
			want: now.Add(90 * time.Minute),
			ok:   true,
		},
		{
			name: "decimal minutes duration",
			msg:  "Rate limit reached; try again in 2.5 minutes.",
			want: now.Add(2*time.Minute + 30*time.Second),
			ok:   true,
		},
		{
			name: "decimal compact hours duration",
			msg:  "Quota resets in 0.5h.",
			want: now.Add(30 * time.Minute),
			ok:   true,
		},
		{
			name: "compound duration with comma",
			msg:  "Quota will reset after 1 hour, 30 minutes.",
			want: now.Add(90 * time.Minute),
			ok:   true,
		},
		{
			name: "compound duration with spaces",
			msg:  "Quota will reset after 2h 15m 10s",
			want: now.Add(2*time.Hour + 15*time.Minute + 10*time.Second),
			ok:   true,
		},
		{
			name: "compound duration with and",
			msg:  "Quota resets in 1 day and 2 hours.",
			want: now.Add(26 * time.Hour),
			ok:   true,
		},
		{
			name: "compound duration with commas and and",
			msg:  "Quota resets after 1 day, 2 hours, and 30 minutes.",
			want: now.Add(26*time.Hour + 30*time.Minute),
			ok:   true,
		},
		{
			name: "HTTP Retry-After in parentheses",
			msg:  "HTTP 429 (Retry-After: 90)",
			want: now.Add(90 * time.Second),
			ok:   true,
		},
		{
			name: "HTTP Retry-After followed by period and prose",
			msg:  "Retry-After: 120. Please wait.",
			want: now.Add(120 * time.Second),
			ok:   true,
		},
		{
			name: "multiple cues on one line where second is Retry-After",
			msg:  "Your quota will reset after some time. Retry-After: 120",
			want: now.Add(120 * time.Second),
			ok:   true,
		},
		{
			name: "prose bare integer after reset after is NOT seconds",
			msg:  "Your quota will reset after 120",
			ok:   false,
		},
		{
			name: "prose bare integer with non-time unit is NOT seconds",
			msg:  "Rate limit exceeded: try again in 3 attempts",
			ok:   false,
		},
		{
			name: "prose retry after bare integer without header colon is NOT seconds",
			msg:  "Please retry after 120",
			ok:   false,
		},
		{
			name: "Retry-After followed by non-unit word is NOT seconds",
			msg:  "Retry-After: 120 requests",
			ok:   false,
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

	// Explicit multi-day reset windows (e.g. 72h, 7-day weekly quota) are preserved so retries
	// wake right after the real reset instead of burning all attempts on days 1-3.
	at, parsed = automations.ComputeQuotaRetryAt("reset after 72h", 0, now)
	if !parsed || !at.Equal(now.Add(72*time.Hour+automations.QuotaRetryBuffer)) {
		t.Fatalf("72h explicit reset: parsed=%v at=%s", parsed, at)
	}
	at, parsed = automations.ComputeQuotaRetryAt("quota will reset after 7 days", 0, now)
	if !parsed || !at.Equal(now.Add(7*24*time.Hour+automations.QuotaRetryBuffer)) {
		t.Fatalf("7d explicit reset: parsed=%v at=%s", parsed, at)
	}
	at, parsed = automations.ComputeQuotaRetryAt("available again at 2026-12-26T09:00:00Z", 0, now)
	wantWeekly := time.Date(2026, 12, 26, 9, 0, 30, 0, time.UTC)
	if !parsed || !at.Equal(wantWeekly) {
		t.Fatalf("weekly timestamp reset: parsed=%v at=%s want=%s", parsed, at, wantWeekly)
	}
	// Extreme explicit reset beyond 14 days clamps to MaxExplicitQuotaRetryDelay.
	at, parsed = automations.ComputeQuotaRetryAt("reset after 30 days", 0, now)
	if !parsed || !at.Equal(now.Add(automations.MaxExplicitQuotaRetryDelay)) {
		t.Fatalf("30d clamp: parsed=%v at=%s want=%s", parsed, at, now.Add(automations.MaxExplicitQuotaRetryDelay))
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
	// Once 2 runs are active/completed today, an extra retry also respects MaxRunsPerDay.
	rExtraRetry, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "retry", RetryCount: 1})
	if err != nil || rExtraRetry.Status != string(protocol.AutomationRunSkipped) {
		t.Fatalf("extra retry after daily cap filled should be skipped: %+v err=%v", rExtraRetry, err)
	}
}

// Finding 14: Multiple failures on the same automation coalesce to ONE pending retry_at,
// retries are suppressed if any newer run is queued/running/done, and retries enforce
// max_runs_per_day with deterministic scheduled_for.
func TestQuotaRetryCoalescingSuppressionAndDailyCap(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// 1. Coalescing: two hourly failures targeting the same 12:00 UTC reset produce ONE pending retry.
	*f.clock = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	a := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	f.send.err = errors.New("HTTP 429 quota exhausted, available again at 2026-12-19T12:00:00Z")

	r1, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	*f.clock = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	r2, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	g1, _ := f.store.GetAutomationRun(ctx, r1.ID)
	g2, _ := f.store.GetAutomationRun(ctx, r2.ID)
	wantAt := time.Date(2026, 12, 19, 12, 0, 30, 0, time.UTC)
	if g1.RetryAt != nil {
		t.Fatalf("older duplicate r1 retry_at must be cleared on coalesce, got %v", g1.RetryAt)
	}
	if g2.RetryAt == nil || !g2.RetryAt.Equal(wantAt) {
		t.Fatalf("newer r2 retry_at = %v, want %s", g2.RetryAt, wantAt)
	}

	// At reset (12:01 UTC), exactly ONE retry launches, with deterministic scheduled_for = 12:00:30 UTC.
	f.send.err = nil
	*f.clock = time.Date(2026, 12, 19, 12, 1, 0, 0, time.UTC)
	f.svc.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("expected exactly 1 coalesced retry delivery, got %d", f.send.count())
	}
	runs, _ := f.store.ListAutomationRuns(ctx, a.ID, 10)
	if runs[0].TriggerKind != "retry" || runs[0].ScheduledFor == nil || !runs[0].ScheduledFor.Equal(wantAt) {
		t.Fatalf("retry run missing deterministic scheduled_for: %+v", runs[0])
	}

	// 2. Suppression: a newer run in `running` (or `queued`) state suppresses a due retry!
	aSup := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	*f.clock = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	f.send.err = errors.New("HTTP 429 quota exhausted, available again at 2026-12-19T12:00:00Z")
	rFail, err := f.svc.Launch(ctx, aSup, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	f.send.err = nil
	// A newer manual run is currently running (not done yet).
	if _, err := f.svc.Launch(ctx, aSup, automations.LaunchInput{TriggerKind: "manual"}); err != nil {
		t.Fatal(err)
	}
	beforeCount := f.send.count()
	*f.clock = time.Date(2026, 12, 19, 12, 1, 0, 0, time.UTC)
	f.svc.Tick(ctx)
	if f.send.count() != beforeCount {
		t.Fatalf("retry must be suppressed while a newer run is running: deliveries %d -> %d", beforeCount, f.send.count())
	}
	rFailAfter, _ := f.store.GetAutomationRun(ctx, rFail.ID)
	if rFailAfter.RetryAt != nil {
		t.Fatalf("suppressed retry_at should be cleared, got %v", rFailAfter.RetryAt)
	}

	// 3. Daily cap: a retry from yesterday must not bypass today's MaxRunsPerDay when today's run already ran.
	aCap := f.automation(t, db.AutomationRow{MaxRunsPerDay: 1}, db.AutomationTriggerRow{Kind: "manual"})
	*f.clock = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	f.send.err = errors.New("HTTP 429 available again at 2026-12-19T12:00:00Z")
	rOld, err := f.svc.Launch(ctx, aCap, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	// Backdate rOld to yesterday (and keep automation.updated_at earlier so it's eligible).
	yesterday := time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC)
	if _, err := f.store.Pool().Exec(ctx, `UPDATE automations SET updated_at = $2 WHERE id = $1`, aCap.ID, yesterday.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE automation_runs SET created_at = $2 WHERE id = $1`, rOld.ID, yesterday); err != nil {
		t.Fatal(err)
	}
	// Today's run failed for a non-quota reason, consuming today's daily cap of 1.
	f.send.err = errors.New("invalid API key")
	if _, err := f.svc.Launch(ctx, aCap, automations.LaunchInput{TriggerKind: "schedule"}); err != nil {
		t.Fatal(err)
	}
	f.send.err = nil
	beforeCap := f.send.count()
	*f.clock = time.Date(2026, 12, 19, 12, 1, 0, 0, time.UTC)
	f.svc.Tick(ctx)
	if f.send.count() != beforeCap {
		t.Fatalf("yesterday's retry bypassed today's daily cap: deliveries %d -> %d", beforeCap, f.send.count())
	}
	capRuns, _ := f.store.ListAutomationRuns(ctx, aCap.ID, 10)
	if capRuns[0].TriggerKind != "retry" || capRuns[0].Status != string(protocol.AutomationRunSkipped) {
		t.Fatalf("expected skipped retry run for daily cap, got %+v", capRuns[0])
	}
}

// Finding 42: Claimed retries are atomically enqueued as durable `queued` runs in the same DB
// transaction that clears retry_at, and remaining due retries keep their retry_at intact so a
// process restart never loses queued or un-claimed retries.
func TestClaimedRetriesSurviveRestart(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	*f.clock = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

	a1 := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	a2 := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	f.send.err = errors.New("HTTP 429 available again at 2026-12-19T11:00:00Z")
	r1, err := f.svc.Launch(ctx, a1, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate process crashing right after atomically claiming & enqueueing a1's retry (before
	// Send runs!), while a2 has not been claimed yet.
	dueNow := time.Date(2026, 12, 19, 11, 1, 0, 0, time.UTC)
	dayStart := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	claimed, err := f.store.ClaimAndEnqueueAutomationRetry(ctx, a1.ID, r1.ID, dueNow, dayStart, automations.SkipReasonCap(0))
	if err != nil || claimed.Run == nil || claimed.Run.Status != string(protocol.AutomationRunQueued) {
		t.Fatalf("atomic claim = %+v err=%v", claimed, err)
	}
	// a1's source retry_at is cleared, a1's replacement run is durably `queued`, and a2's retry_at is still intact.
	r1After, _ := f.store.GetAutomationRun(ctx, r1.ID)
	r2After, _ := f.store.GetAutomationRun(ctx, r2.ID)
	if r1After.RetryAt != nil || r2After.RetryAt == nil {
		t.Fatalf("unexpected retry_at after partial crash: r1=%v r2=%v", r1After.RetryAt, r2After.RetryAt)
	}

	// Brand-new restarted scheduler takes over 15 minutes later and runs RecoverStale + Tick!
	f.send.err = nil
	restartTime := time.Date(2026, 12, 19, 11, 16, 0, 0, time.UTC)
	restarted := automations.NewService(f.store, automations.Hooks{Send: f.send.send}, automations.Options{
		Now:  func() time.Time { return restartTime },
		Logf: func(string, ...any) {},
	})
	restarted.RecoverStale(ctx)
	restarted.Tick(ctx)

	// BOTH a1 (resumed from its durable queued row) and a2 (claimed from untouched retry_at) must deliver!
	if f.send.count() != 2 {
		t.Fatalf("restarted deliveries = %d, want 2 (a1 queued retry + a2 untouched retry)", f.send.count())
	}
	gQueued, _ := f.store.GetAutomationRun(ctx, claimed.Run.ID)
	if gQueued.Status != string(protocol.AutomationRunRunning) || gQueued.TurnID == "" {
		t.Fatalf("a1 queued retry was not resumed on restart: %+v", gQueued)
	}
}

// Finding 43: A late 429 failure must never re-arm a disabled automation (or one that was disabled
// and re-enabled while the failed run was already in flight).
func TestLateQuotaFailureCannotRearmDisabledAutomation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	*f.clock = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

	// Case 1: Automation is disabled while Send is in flight -> Launch holds stale a.Enabled == true.
	a1 := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	svc1 := automations.NewService(f.store, automations.Hooks{
		Send: func(ctx context.Context, _ string, _ turn.StartTurnInput) (turn.SendResult, error) {
			if err := f.svc.SetEnabled(ctx, a1.ID, false); err != nil {
				t.Errorf("disable during Send: %v", err)
			}
			return turn.SendResult{}, errors.New("HTTP 429 quota exhausted, reset after 1h")
		},
	}, automations.Options{Now: func() time.Time { return *f.clock }, Logf: func(string, ...any) {}})

	run1, err := svc1.Launch(ctx, a1, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	got1, _ := f.store.GetAutomationRun(ctx, run1.ID)
	if got1.RetryAt != nil {
		t.Fatalf("late 429 re-armed disabled automation: %+v", got1)
	}

	// Case 2: Automation is disabled AND re-enabled while Send is in flight -> stale run must NOT schedule a retry.
	a2 := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	svc2 := automations.NewService(f.store, automations.Hooks{
		Send: func(ctx context.Context, _ string, _ turn.StartTurnInput) (turn.SendResult, error) {
			if err := f.svc.SetEnabled(ctx, a2.ID, false); err != nil {
				t.Errorf("disable during Send: %v", err)
			}
			if err := f.svc.SetEnabled(ctx, a2.ID, true); err != nil {
				t.Errorf("re-enable during Send: %v", err)
			}
			return turn.SendResult{}, errors.New("HTTP 429 quota exhausted, reset after 1h")
		},
	}, automations.Options{Now: func() time.Time { return *f.clock }, Logf: func(string, ...any) {}})

	run2, err := svc2.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	got2, _ := f.store.GetAutomationRun(ctx, run2.ID)
	if got2.RetryAt != nil {
		t.Fatalf("pre-disable run re-armed retry after disable/re-enable cycle: %+v", got2)
	}

	// Case 3: Turn finishes with 429 after automation was disabled -> finalizeRuns must not write retry_at.
	a3 := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	f.send.err = nil
	run3, err := f.svc.Launch(ctx, a3, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetEnabled(ctx, a3.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `
		INSERT INTO turns (id, thread_id, user_message, harness, status, error_code, error_message)
		VALUES ($1, $2, 'check', 'claude-code', 'failed', 'rate_limited', 'API Error: 429 reset after 1h')
	`, run3.TurnID, f.captain.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.Tick(ctx)
	got3, _ := f.store.GetAutomationRun(ctx, run3.ID)
	if got3.Status != string(protocol.AutomationRunFailed) || got3.RetryAt != nil {
		t.Fatalf("finalized 429 re-armed disabled automation: %+v", got3)
	}
}

// Finding 45 end-to-end: a 7-day weekly quota reset schedules ONE retry right after day 7 instead
// of burning all 3 attempts on days 1-3.
func TestWeeklyQuotaResetDoesNotBurnRetriesEarly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	day0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	*f.clock = day0

	a := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	f.send.err = errors.New("HTTP 429 Weekly quota reached. Your quota will reset after 7 days.")
	r, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := f.store.GetAutomationRun(ctx, r.ID)
	wantAt := day0.Add(7*24*time.Hour + automations.QuotaRetryBuffer)
	if got.RetryAt == nil || !got.RetryAt.Equal(wantAt) {
		t.Fatalf("weekly retry_at = %v, want %s", got.RetryAt, wantAt)
	}
	// Days 1..6: must NOT fire early and burn retry budget!
	f.send.err = nil
	for d := 1; d <= 6; d++ {
		*f.clock = day0.Add(time.Duration(d) * 24 * time.Hour)
		f.svc.Tick(ctx)
		if f.send.count() != 0 {
			t.Fatalf("burned retry early on day %d: deliveries=%d", d, f.send.count())
		}
	}
	// After Day 7 reset: fires once on attempt 1!
	*f.clock = wantAt.Add(time.Minute)
	f.svc.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("after 7-day reset: deliveries = %d, want 1", f.send.count())
	}
}
