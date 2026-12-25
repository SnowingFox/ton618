package api

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type fakeIdleWaker struct {
	mu      sync.Mutex
	busy    map[string]bool
	capped  map[string]bool
	wakes   []string
	sources []*protocol.MessageSource
	to      []string
	causes  []string
	// beforeEligible runs once, on the first eligibility check (a change landing between the
	// sweep's list and its claim).
	beforeEligible func()
}

func (f *fakeIdleWaker) CanAutoWakeCaptain(_ context.Context, id string) bool {
	f.mu.Lock()
	hook := f.beforeEligible
	f.beforeEligible = nil
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.capped[id]
}

func (f *fakeIdleWaker) ActiveTurnID(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy[id] {
		return "turn-1"
	}
	return ""
}

func (f *fakeIdleWaker) AutoWakeCaptain(_ context.Context, id, msg string, src *protocol.MessageSource, causedBy string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.to = append(f.to, id)
	f.wakes = append(f.wakes, msg)
	f.sources = append(f.sources, src)
	f.causes = append(f.causes, causedBy)
	return nil
}

func (f *fakeIdleWaker) wakesFor(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i, to := range f.to {
		if to == id {
			out = append(out, f.wakes[i])
		}
	}
	return out
}

// TON-205: the sweep wakes the owning captain once per idle window, coalesced per flow, skips a
// captain mid-turn or over the auto-wake cap without spending the nudge, and never touches a
// step's status.
func TestSweepIdleFlowSteps(t *testing.T) {
	store := openAPITestDB(t)
	store.SetFlowIdleAfter(12 * time.Hour)
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{Config: cfg, DB: store})
	waker := &fakeIdleWaker{busy: map[string]bool{}, capped: map[string]bool{}}
	srv.flowIdleWaker = waker
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	mk := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: title,
			Harness: protocol.HarnessClaudeCode, IsCaptain: captain, CaptainID: captainID,
		})
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	arch := mk("arch "+suffix, true, "")
	runner := mk("runner "+suffix, false, arch.ID)
	busyCap := mk("busy "+suffix, true, "")

	mkFlow := func(captain protocol.Thread, title string, steps []db.FlowStepInput) protocol.Flow {
		t.Helper()
		f, err := store.CreateFlow(db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: captain.ID, Name: captain.Title}), db.NewFlow{
			WorkspaceID: db.DefaultWorkspaceID, CaptainID: captain.ID, Title: title, Steps: steps,
		})
		if err != nil {
			t.Fatalf("CreateFlow: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteFlow(context.Background(), f.ID) })
		return f
	}
	ci := mkFlow(arch, "CI p90 "+suffix, []db.FlowStepInput{
		{Key: "shallow", Title: "Shallow clone", Status: "done"},
		{Key: "runner-size", Title: "Bigger runner", Status: "needs_you", HasNote: true, Note: "等合入后白天样本再决定"},
		{Key: "cache", Title: "Turbo cache", Status: "in_progress"},
		{Key: "live", Title: "Live crew", ThreadID: runner.ID},
	})
	docs := mkFlow(arch, "Docs "+suffix, []db.FlowStepInput{{Key: "guide", Title: "Guide", Status: "in_progress"}})
	other := mkFlow(busyCap, "Other "+suffix, []db.FlowStepInput{{Key: "x", Title: "X", Status: "in_progress"}})

	old := time.Now().Add(-14 * time.Hour)
	for _, f := range []protocol.Flow{ci, docs, other} {
		if _, err := store.Pool().Exec(ctx, `UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`, f.ID, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE threads SET status = 'running', last_activity_at = $2 WHERE id = $1`, runner.ID, old); err != nil {
		t.Fatal(err)
	}
	waker.busy[busyCap.ID] = true

	now := time.Now()
	srv.SweepIdleFlowSteps(ctx, now)
	got := waker.wakesFor(arch.ID)
	if len(got) != 1 {
		t.Fatalf("arch wakes = %d, want 1 (coalesced): %q", len(got), got)
	}
	msg := got[0]
	for _, want := range []string{
		"[flow stale] " + ci.Code + ", " + docs.Code,
		"- " + ci.Code + " runner-size: needs you for 14h, no activity. Note: 等合入后白天样本再决定",
		"- " + ci.Code + " cache: in progress for 14h, no activity.",
		"- " + docs.Code + " guide: in progress for 14h, no activity.",
		"Update each: done / cancelled / todo with a note + wake / keep needs_you with what you need",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("wake missing %q:\n%s", want, msg)
		}
	}
	for _, unwanted := range []string{"shallow", " live:"} {
		if strings.Contains(msg, unwanted) {
			t.Errorf("wake should not list %q (finished / running crew):\n%s", unwanted, msg)
		}
	}
	if src := waker.sources[0]; src == nil || src.Kind != protocol.MessageSourceFlow || src.Title != ci.Code+", "+docs.Code {
		t.Fatalf("source = %+v", src)
	}
	if n := len(waker.wakesFor(busyCap.ID)); n != 0 {
		t.Fatalf("a captain mid-turn is not woken (got %d)", n)
	}

	// Same window: no second nudge.
	srv.SweepIdleFlowSteps(ctx, now.Add(10*time.Minute))
	if n := len(waker.wakesFor(arch.ID)); n != 1 {
		t.Fatalf("second sweep woke arch again (%d wakes)", n)
	}
	// The busy captain finished its turn: its nudge was not spent while it was busy.
	waker.mu.Lock()
	waker.busy[busyCap.ID] = false
	waker.mu.Unlock()
	srv.SweepIdleFlowSteps(ctx, now.Add(10*time.Minute))
	if n := len(waker.wakesFor(busyCap.ID)); n != 1 {
		t.Fatalf("busy captain wakes after its turn = %d, want 1", n)
	}

	// Hours pass: the nudges above happened 13.5h ago, inside the steps' first idle window.
	if _, err := store.Pool().Exec(ctx, `UPDATE flow_events SET created_at = $2 WHERE flow_id = ANY($1) AND kind = 'step_idle'`,
		[]string{ci.ID, docs.ID, other.ID}, now.Add(-13*time.Hour-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// A step change opens a new window: the captain is nudged again only once it is idle again.
	note := "picked up again"
	if err := store.UpdateFlowStep(db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: arch.ID}), ci.ID, "cache", db.StepPatch{Note: &note}, nil, nil); err != nil {
		t.Fatal(err)
	}
	srv.SweepIdleFlowSteps(ctx, now.Add(20*time.Minute))
	if n := len(waker.wakesFor(arch.ID)); n != 1 {
		t.Fatalf("a freshly changed step must not nudge (%d wakes)", n)
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE flow_steps SET updated_at = $3 WHERE flow_id = $1 AND key = $2`, ci.ID, "cache", now.Add(-13*time.Hour)); err != nil {
		t.Fatal(err)
	}
	srv.SweepIdleFlowSteps(ctx, now.Add(30*time.Minute))
	wakes := waker.wakesFor(arch.ID)
	if len(wakes) != 2 || !strings.Contains(wakes[1], ci.Code+" cache: in progress for 13h") || strings.Contains(wakes[1], "runner-size") {
		t.Fatalf("new window wakes = %q", wakes)
	}
	if !strings.Contains(wakes[1], "Update it: done / cancelled / todo with a note + wake / keep needs_you with what you need (`ton flows step set "+ci.Code+" cache --status <s> --note '...'`).") {
		t.Fatalf("single-step wake wording:\n%s", wakes[1])
	}

	// Over the auto-wake cap: nothing is sent or spent.
	if _, err := store.Pool().Exec(ctx, `UPDATE flow_steps SET updated_at = $3 WHERE flow_id = $1 AND key = $2`, docs.ID, "guide", now.Add(-13*time.Hour+time.Minute)); err != nil {
		t.Fatal(err)
	}
	waker.mu.Lock()
	waker.capped[arch.ID] = true
	waker.mu.Unlock()
	srv.SweepIdleFlowSteps(ctx, now.Add(40*time.Minute))
	if n := len(waker.wakesFor(arch.ID)); n != 2 {
		t.Fatalf("capped captain woken (%d wakes)", n)
	}
	waker.mu.Lock()
	waker.capped[arch.ID] = false
	waker.mu.Unlock()
	srv.SweepIdleFlowSteps(ctx, now.Add(50*time.Minute))
	if wakes := waker.wakesFor(arch.ID); len(wakes) != 3 || !strings.Contains(wakes[2], docs.Code+" guide") {
		t.Fatalf("after the cap reset: %q", wakes)
	}

	// Statuses are never changed by the sweep.
	f, err := store.GetFlow(ctx, db.DefaultWorkspaceID, ci.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range f.Steps {
		if s.Key == "runner-size" && (s.Status != protocol.IssueStatusNeedsYou || s.Override != protocol.IssueStatusNeedsYou) {
			t.Fatalf("runner-size status changed: %s / %s", s.Status, s.Override)
		}
	}
	// The nudges are in the flow's timeline.
	evs, err := store.ListFlowEvents(ctx, ci.ID)
	if err != nil {
		t.Fatal(err)
	}
	idle := 0
	for _, ev := range evs {
		if ev.Kind == protocol.FlowEventStepIdle {
			idle++
		}
	}
	if idle != 3 {
		t.Fatalf("step_idle events = %d, want 3 (runner-size, cache, cache again)", idle)
	}
}

func TestFormatFlowIdleWakeReleasedCrew(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	f := protocol.Flow{Code: "FL-15"}
	st := protocol.FlowStep{
		Key: "fix", Status: protocol.IssueStatusInProgress,
		Issue:  &protocol.FlowStepIssueRef{Code: "TON-9", Status: protocol.IssueStatusInProgress},
		Thread: &protocol.FlowStepThreadRef{Code: "TH-40", Archived: true},
		Idle:   &protocol.FlowStepIdle{Since: now.Add(-3 * time.Hour).Format(time.RFC3339Nano), Released: true},
	}
	msg, _ := formatFlowIdleWake([]idleNudge{{flow: f, step: st}}, now)
	want := "[flow stale] FL-15\n" +
		"- FL-15 fix: in progress for 3h, crew TH-40 released (TON-9 still in progress).\n" +
		"Update it: done / cancelled / todo with a note + wake / keep needs_you with what you need (`ton flows step set FL-15 fix --status <s> --note '...'`).\n" +
		"A step linked to an issue or crew follows it: prefer `--status auto` over a manual status."
	if msg != want {
		t.Fatalf("wake =\n%s\nwant\n%s", msg, want)
	}
	for d, want := range map[time.Duration]string{30 * time.Second: "1m", 45 * time.Minute: "45m", 14 * time.Hour: "14h", 50 * time.Hour: "2d 2h", 72 * time.Hour: "3d"} {
		if got := idleAgo(d); got != want {
			t.Errorf("idleAgo(%v) = %q, want %q", d, got, want)
		}
	}
}

// TON-350: a ready gate step (everything before it finished, nothing linked) nudges after the
// ready window, and work whose crew finished its turn after the quiet window; work with no crew
// still waits the long window. The sweep also settles flows whose work finished behind its back.
func TestSweepNudgesReadyGatesAndQuietCrewSooner(t *testing.T) {
	store := openAPITestDB(t)
	store.SetFlowIdleWindows(db.FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour})
	t.Cleanup(func() { store.SetFlowIdleAfter(12 * time.Hour) })
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{Config: cfg, DB: store})
	waker := &fakeIdleWaker{busy: map[string]bool{}, capped: map[string]bool{}}
	srv.flowIdleWaker = waker
	ctx := context.Background()
	suffix := uuid.NewString()[:6]
	mk := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: title,
			Harness: protocol.HarnessClaudeCode, IsCaptain: captain, CaptainID: captainID,
		})
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	captain := mk("ton618 "+suffix, true, "")
	crew := mk("crew "+suffix, false, captain.ID)
	botCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: captain.ID, Name: captain.Title})
	f, err := store.CreateFlow(botCtx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: captain.ID, Title: "UI round " + suffix, Steps: []db.FlowStepInput{
		{Key: "device-ui", Title: "Device dialog", Status: "done"},
		{Key: "setup", Title: "Setup step", ThreadID: crew.ID},
		{Key: "experiment", Title: "Long experiment", Status: "in_progress"},
		{Key: "review", Title: "Review & ship", After: []string{"device-ui"}, HasAfter: true},
	}})
	if err != nil {
		t.Fatalf("CreateFlow: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteFlow(context.Background(), f.ID) })
	old := time.Now().Add(-3 * time.Hour)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`, f.ID, old)
	exec(`UPDATE threads SET status = 'idle', last_activity_at = $2 WHERE id = $1`, crew.ID, old)
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ID: uuid.NewString(), ThreadID: crew.ID, UserMessage: "go",
		Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE threads SET status = 'idle', last_activity_at = $2 WHERE id = $1`, crew.ID, old)

	// Eligible but not yet woken (the captain is mid-turn): idle, but nobody was asked.
	waker.busy[captain.ID] = true
	srv.SweepIdleFlowSteps(ctx, time.Now())
	pending, err := store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range pending.Steps {
		if s.Idle != nil && s.Idle.Nudged {
			t.Fatalf("%s says nudged before any wake: %+v", s.Key, s.Idle)
		}
	}
	waker.busy[captain.ID] = false

	now := time.Now()
	srv.SweepIdleFlowSteps(ctx, now)
	wakes := waker.wakesFor(captain.ID)
	if len(wakes) != 1 {
		t.Fatalf("wakes = %q, want 1", wakes)
	}
	msg := wakes[0]
	for _, want := range []string{
		"- " + f.Code + " setup: in progress for 3h, crew " + crew.Code + " finished its turn, no activity.",
		"- " + f.Code + " review: ready for 3h: everything before it is finished and nothing is linked to it.",
		"Ready steps: start them now",
		"prefer `--status auto` over a manual status",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("wake missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "experiment") {
		t.Errorf("a manual step with no crew keeps the 12h window:\n%s", msg)
	}
	// TON-350 L2: the step says the captain was asked only once the wake went out.
	afterWake, err := store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range afterWake.Steps {
		if (s.Key == "setup" || s.Key == "review") && (s.Idle == nil || !s.Idle.Nudged) {
			t.Errorf("%s: delivered nudge not marked: %+v", s.Key, s.Idle)
		}
	}

	// Work that finished behind ton618's back (a direct status fix): the flow reconciler's sweep
	// closes the flow (the idle sweep only nudges).
	exec(`UPDATE flow_steps SET status_override = 'done' WHERE flow_id = $1`, f.ID)
	srv.reconcileFlowsOnce(ctx)
	got, err := store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != protocol.FlowStateDone {
		t.Fatalf("finished flow state = %s, want closed by the reconciler", got.State)
	}
}
