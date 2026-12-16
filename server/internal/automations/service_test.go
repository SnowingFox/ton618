package automations_test

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func openDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = config.DefaultDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unreachable at %s: %v", dsn, err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return store
}

// fakeSend records deliveries and returns a fake turn id.
type fakeSend struct {
	mu    sync.Mutex
	calls []turn.StartTurnInput
	to    []string
	err   error
}

func (f *fakeSend) send(_ context.Context, threadID string, in turn.StartTurnInput) (turn.SendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return turn.SendResult{}, f.err
	}
	f.calls = append(f.calls, in)
	f.to = append(f.to, threadID)
	return turn.SendResult{Turn: &protocol.TurnRecord{ID: "turn-" + uuid.NewString()[:8], ThreadID: threadID}}, nil
}

func (f *fakeSend) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fixture struct {
	store   *db.DB
	captain protocol.Thread
	send    *fakeSend
	clock   *time.Time
	svc     *automations.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store := openDB(t)
	ctx := context.Background()
	// Start from a clean slate of due work in this throwaway database.
	_, _ = store.Pool().Exec(ctx, `UPDATE automation_triggers SET next_fire_at = NULL`)
	_, _ = store.Pool().Exec(ctx, `UPDATE thread_wakeups SET status = 'cancelled' WHERE status = 'pending'`)
	cap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Captain " + uuid.NewString()[:6],
		IsCaptain: true, CreatedByUserID: db.DefaultUserID, Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create captain: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), cap.ID) })
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	f := &fixture{store: store, captain: cap, send: &fakeSend{}, clock: &now}
	f.svc = automations.NewService(store, automations.Hooks{Send: f.send.send}, automations.Options{
		Now:  func() time.Time { return *f.clock },
		Tick: 20 * time.Millisecond, LeaderRetry: 20 * time.Millisecond,
		Logf: func(string, ...any) {},
	})
	return f
}

func (f *fixture) automation(t *testing.T, row db.AutomationRow, triggers ...db.AutomationTriggerRow) db.AutomationRecord {
	t.Helper()
	if row.WorkspaceID == "" {
		row.WorkspaceID = db.DefaultWorkspaceID
	}
	if row.TargetKind == "" {
		row.TargetKind = string(protocol.AutomationTargetCaptain)
		row.CaptainID = f.captain.ID
	}
	if row.ThreadMode == "" {
		row.ThreadMode = string(protocol.AutomationThreadSingle)
	}
	if row.Name == "" {
		row.Name = "Sweep " + uuid.NewString()[:6]
	}
	if row.Instructions == "" {
		row.Instructions = "Do the thing"
	}
	row.RunAsUserID = db.DefaultUserID
	row.Enabled = true
	rec, _, err := f.store.CreateAutomation(context.Background(), row, triggers)
	if err != nil {
		t.Fatalf("create automation: %v", err)
	}
	t.Cleanup(func() { _ = f.store.DeleteAutomation(context.Background(), rec.WorkspaceID, rec.ID) })
	return rec
}

func ptr(t time.Time) *time.Time { return &t }

// A schedule that came due three times while the server was down fires once, records the
// folded count, and moves its cursor past now.
func TestSchedulerFoldsMissedRuns(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	a := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "schedule", Cron: "0 9 * * *", Timezone: "UTC", NextFireAt: &due})

	f.svc.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("deliveries = %d, want 1", f.send.count())
	}
	if f.send.to[0] != f.captain.ID {
		t.Fatalf("single-mode captain run went to %s", f.send.to[0])
	}
	in := f.send.calls[0]
	if in.UserID != db.DefaultUserID || !in.AutoWake || in.Source == nil || in.Source.Kind != protocol.MessageSourceAutomation || in.Source.AutomationID != a.ID {
		t.Fatalf("delivery = %+v source=%+v", in, in.Source)
	}
	runs, _ := f.store.ListAutomationRuns(ctx, a.ID, 10)
	if len(runs) != 1 || runs[0].Folded != 3 || runs[0].Status != "running" || runs[0].ScheduledFor == nil || !runs[0].ScheduledFor.Equal(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("runs = %+v", runs)
	}
	got, _ := f.store.GetAutomationAnyWorkspace(ctx, a.ID)
	if got.Triggers[0].NextFireAt == nil || !got.Triggers[0].NextFireAt.Equal(time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("cursor = %v", got.Triggers[0].NextFireAt)
	}
	// A second tick at the same time fires nothing.
	f.svc.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("double fire: %d", f.send.count())
	}
}

// Over max_runs_per_day a run is recorded as skipped with a visible reason, and nothing is sent.
func TestSchedulerCapRecordsSkipped(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.automation(t, db.AutomationRow{MaxRunsPerDay: 1}, db.AutomationTriggerRow{Kind: "manual"})
	if _, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual"}); err != nil {
		t.Fatal(err)
	}
	run, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "skipped" || run.Reason != "Daily cap of 1 run reached" {
		t.Fatalf("second run = %+v", run)
	}
	if f.send.count() != 1 {
		t.Fatalf("deliveries = %d", f.send.count())
	}
	// Test runs ignore the cap.
	if r, _ := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "test"}); r.Status == "skipped" {
		t.Fatalf("test run was capped: %+v", r)
	}
}

// Only one of two scheduler processes on the same database holds the leader lock; when the
// leader stops, the other takes over. Neither double-fires a due trigger.
func TestSchedulerSingleLeader(t *testing.T) {
	f := newFixture(t)
	other := automations.NewService(f.store, automations.Hooks{Send: f.send.send}, automations.Options{
		Now:  func() time.Time { return *f.clock },
		Tick: 20 * time.Millisecond, LeaderRetry: 20 * time.Millisecond,
		Logf: func(string, ...any) {},
	})
	due := f.clock.Add(-time.Minute)
	f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "schedule", Cron: "0 9 * * *", Timezone: "UTC", NextFireAt: &due})

	ctxA, stopA := context.WithCancel(context.Background())
	ctxB, stopB := context.WithCancel(context.Background())
	defer stopB()
	f.svc.Start(ctxA)
	other.Start(ctxB)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !(f.svc.IsLeader() || other.IsLeader()) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if f.svc.IsLeader() == other.IsLeader() {
		t.Fatalf("leaders: a=%v b=%v", f.svc.IsLeader(), other.IsLeader())
	}
	if f.send.count() != 1 {
		t.Fatalf("deliveries = %d, want exactly 1", f.send.count())
	}
	wasA := f.svc.IsLeader()
	if wasA {
		stopA()
	} else {
		stopB()
	}
	survivor := other
	if !wasA {
		survivor = f.svc
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !survivor.IsLeader() {
		time.Sleep(10 * time.Millisecond)
	}
	if !survivor.IsLeader() {
		t.Fatal("the other process never took over")
	}
	stopA()
}

// A timer wake-up fires once, as the person who set it, with a timer source; it survives a
// restart because it lives in the database.
func TestWakeupDelivery(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	w, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{
		WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, FireAt: f.clock.Add(2 * time.Hour),
		Message: "Check the deploy", CreatedBy: db.DefaultUserID,
	})
	if err != nil {
		t.Fatal(err)
	}
	th, _ := f.store.GetThread(ctx, f.captain.ID)
	if th.Waiting == nil || th.Waiting.WakeupID != w.ID || th.Waiting.Reason != "Reminder you set" {
		t.Fatalf("waiting = %+v", th.Waiting)
	}

	// "Restart": a brand-new service on the same database, two hours later.
	later := f.clock.Add(2*time.Hour + time.Second)
	restarted := automations.NewService(f.store, automations.Hooks{Send: f.send.send}, automations.Options{
		Now: func() time.Time { return later }, Logf: func(string, ...any) {},
	})
	restarted.Tick(ctx)
	restarted.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("deliveries = %d", f.send.count())
	}
	in := f.send.calls[0]
	if in.UserID != db.DefaultUserID || in.Source == nil || in.Source.Kind != protocol.MessageSourceTimer || in.Source.WakeupID != w.ID {
		t.Fatalf("delivery = %+v %+v", in, in.Source)
	}
	got, _ := f.store.GetWakeup(ctx, w.ID)
	if got.Status != protocol.WakeupFired || got.TurnID == "" {
		t.Fatalf("wakeup after fire = %+v", got)
	}
	th, _ = f.store.GetThread(ctx, f.captain.ID)
	if th.Waiting != nil {
		t.Fatalf("still waiting after fire: %+v", th.Waiting)
	}
}

func TestWakeupLimitsAndStop(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, FireAt: f.clock.Add(8 * 24 * time.Hour), Message: "x"}); err == nil {
		t.Fatal("8 days out accepted")
	}
	for i := 0; i < 2; i++ {
		if _, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, FireAt: f.clock.Add(time.Duration(i+1) * time.Hour), Message: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := f.svc.CancelThreadWakeups(ctx, db.DefaultWorkspaceID, f.captain.ID)
	if err != nil || n != 2 {
		t.Fatalf("stop = %d %v", n, err)
	}
	later := f.clock.Add(3 * time.Hour)
	*f.clock = later
	f.svc.Tick(ctx)
	if f.send.count() != 0 {
		t.Fatalf("cancelled wake-ups fired: %d", f.send.count())
	}
}

// A run whose run-as user lost access fails, and the automation turns itself off with the reason.
func TestRunAsRecheckDisables(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var checked atomic.Int32
	f.svc.SetHooks(automations.Hooks{
		Send: f.send.send,
		CheckRunAs: func(context.Context, db.AutomationRecord) error {
			checked.Add(1)
			return errString("Its run-as person is no longer in the workspace")
		},
	})
	a := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "manual"})
	run, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "failed" || checked.Load() != 1 || f.send.count() != 0 {
		t.Fatalf("run = %+v checked=%d sent=%d", run, checked.Load(), f.send.count())
	}
	got, _ := f.store.GetAutomationAnyWorkspace(ctx, a.ID)
	if got.Enabled || got.DisabledReason != "Its run-as person is no longer in the workspace" {
		t.Fatalf("automation = enabled %v reason %q", got.Enabled, got.DisabledReason)
	}
}

// Drafts waiting for approval never fire.
func TestPendingApprovalNeverFires(t *testing.T) {
	f := newFixture(t)
	due := f.clock.Add(-time.Minute)
	a := f.automation(t, db.AutomationRow{Approval: "pending"}, db.AutomationTriggerRow{Kind: "schedule", Cron: "0 9 * * *", Timezone: "UTC", NextFireAt: &due})
	_ = a
	f.svc.Tick(context.Background())
	if f.send.count() != 0 {
		t.Fatalf("pending draft fired")
	}
}

// Outcome checks (TON-169): one automation per outcome, updated in place, delivered with an
// outcome source.
func TestEnsureOutcomeCheck(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	oid := "oc-" + uuid.NewString()[:8]
	id1, err := f.svc.EnsureOutcomeCheck(ctx, automations.OutcomeCheck{WorkspaceID: db.DefaultWorkspaceID, CaptainID: f.captain.ID, OutcomeID: oid, Metric: "CI p90", Cron: "0 9 * * *", TZ: "UTC", Prompt: "Measure", RunAsUserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.svc.RemoveOutcomeCheck(context.Background(), id1) })
	id2, err := f.svc.EnsureOutcomeCheck(ctx, automations.OutcomeCheck{WorkspaceID: db.DefaultWorkspaceID, CaptainID: f.captain.ID, OutcomeID: oid, Metric: "CI p90", Cron: "0 * * * *", TZ: "UTC", Prompt: "Measure hourly", RunAsUserID: db.DefaultUserID})
	if err != nil || id2 != id1 {
		t.Fatalf("second ensure = %s %v (want %s)", id2, err, id1)
	}
	a, _ := f.store.GetAutomationAnyWorkspace(ctx, id1)
	if a.Triggers[0].Cron != "0 * * * *" || a.Instructions != "Measure hourly" {
		t.Fatalf("not updated: %+v", a)
	}
	if _, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "schedule", ScheduledFor: ptr(*f.clock)}); err != nil {
		t.Fatal(err)
	}
	src := f.send.calls[0].Source
	if src.Kind != protocol.MessageSourceOutcome || src.OutcomeID != oid || src.Metric != "CI p90" {
		t.Fatalf("source = %+v", src)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// Review #12: a wake-up claimed by a process that died before delivering it is not lost: the
// next leader puts it back and delivers it once.
func TestWakeupClaimedButNotDeliveredIsRequeued(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	w, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{
		WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, FireAt: f.clock.Add(2 * time.Minute),
		Message: "Check CI", CreatedBy: db.DefaultUserID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A process claims it and dies before delivery.
	claimed, err := f.store.ClaimDueWakeups(ctx, f.clock.Add(3*time.Minute), 10)
	if err != nil || len(claimed) != 1 || claimed[0].Status != protocol.WakeupDelivering {
		t.Fatalf("claim = %+v %v", claimed, err)
	}
	// It is still waiting from the thread's point of view? No: it is neither pending nor fired.
	got, _ := f.store.GetWakeup(ctx, w.ID)
	if got.Status != protocol.WakeupDelivering {
		t.Fatalf("status after claim = %s", got.Status)
	}
	// A new leader, a while later, re-queues and delivers it.
	later := f.clock.Add(10 * time.Minute)
	next := automations.NewService(f.store, automations.Hooks{Send: f.send.send}, automations.Options{Now: func() time.Time { return later }, Logf: func(string, ...any) {}})
	next.RecoverStale(ctx)
	next.Tick(ctx)
	next.Tick(ctx)
	if f.send.count() != 1 {
		t.Fatalf("deliveries = %d, want 1", f.send.count())
	}
	got, _ = f.store.GetWakeup(ctx, w.ID)
	if got.Status != protocol.WakeupFired || got.TurnID == "" {
		t.Fatalf("after recovery = %+v", got)
	}
}

// Review #5: deleting an automation keeps its run threads marked (hidden), not ordinary.
func TestRunThreadsKeepTheirMarkerAfterDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.automation(t, db.AutomationRow{})
	th, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "run", AutomationID: a.ID, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), th.ID) })
	if err := f.store.DeleteAutomation(ctx, a.WorkspaceID, a.ID); err != nil {
		t.Fatal(err)
	}
	hidden, err := f.store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, Automations: "hidden", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range hidden {
		if x.ID == th.ID {
			t.Fatal("run thread became an ordinary thread after its automation was deleted")
		}
	}
	only, _ := f.store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, Automations: "only", Limit: 500})
	found := false
	for _, x := range only {
		found = found || x.ID == th.ID
	}
	if !found {
		t.Fatal("run thread missing from automations=only")
	}
}
