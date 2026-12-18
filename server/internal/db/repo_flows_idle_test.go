package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-205: idle steps come from existing updated_at columns; a change resets the clock; the
// nudge is claimed once per idle window and never moves the clock itself.
func TestFlowIdleStepsAndNudgeClaims(t *testing.T) {
	store := openIssuesTestStore(t)
	store.SetFlowIdleAfter(12 * time.Hour)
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
	bot := mk("Idle Bot "+suffix, true, "")
	runner := mk("Idle Runner "+suffix, false, bot.ID)
	gone := mk("Idle Gone "+suffix, false, bot.ID)
	iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Idle " + suffix, CaptainID: bot.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })

	botCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title})
	f, err := store.CreateFlow(botCtx, db.NewFlow{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: bot.ID, Title: "CI p90 " + suffix,
		Steps: []db.FlowStepInput{
			{Key: "runner-size", Title: "Bigger runner", Status: "needs_you", HasNote: true, Note: "等合入后白天样本再决定"},
			{Key: "cache", Title: "Turbo cache", Status: "in_progress"},
			{Key: "live", Title: "Live crew", ThreadID: runner.ID},
			{Key: "released", Title: "Released crew", IssueID: iss.ID, ThreadID: gone.ID},
			{Key: "later", Title: "Later", Status: "todo"},
		},
	})
	if err != nil {
		t.Fatalf("CreateFlow: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteFlow(context.Background(), f.ID) })

	pool := store.Pool()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old := time.Now().Add(-14 * time.Hour)
	exec(`UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`, f.ID, old)
	exec(`UPDATE threads SET last_activity_at = $2 WHERE id = ANY($1)`, []string{runner.ID, gone.ID}, old)
	exec(`UPDATE threads SET status = 'running' WHERE id = $1`, runner.ID)
	exec(`UPDATE threads SET archived = TRUE WHERE id = $1`, gone.ID)
	exec(`UPDATE issues SET updated_at = $2 WHERE id = $1`, iss.ID, old)
	exec(`UPDATE issue_events SET created_at = $2 WHERE issue_id = $1`, iss.ID, old)

	load := func() map[string]protocol.FlowStep {
		t.Helper()
		got, err := store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
		if err != nil {
			t.Fatalf("GetFlow: %v", err)
		}
		out := map[string]protocol.FlowStep{}
		for _, s := range got.Steps {
			out[s.Key] = s
		}
		return out
	}
	steps := load()
	if s := steps["runner-size"]; s.Status != protocol.IssueStatusNeedsYou || s.Idle == nil || s.Idle.Released {
		t.Fatalf("runner-size = %s idle %+v, want needs_you idle", s.Status, s.Idle)
	}
	if s := steps["cache"]; s.Idle == nil {
		t.Fatal("cache (in_progress 14h) should be idle")
	}
	if s := steps["live"]; s.Status != protocol.IssueStatusInProgress || s.Idle != nil {
		t.Fatalf("a running crew is never idle: %s %+v", s.Status, s.Idle)
	}
	if s := steps["released"]; s.Status != protocol.IssueStatusInProgress || s.Idle == nil || !s.Idle.Released {
		t.Fatalf("released crew + open issue = %s idle %+v, want in_progress (from the issue), idle released", s.Status, s.Idle)
	}
	if s := steps["later"]; s.Idle != nil {
		t.Fatal("todo is never idle")
	}

	// A note on the step is a change: its clock restarts.
	note := "still waiting on daytime samples"
	if err := store.UpdateFlowStep(botCtx, f.ID, "cache", db.StepPatch{Note: &note}, nil, nil); err != nil {
		t.Fatalf("UpdateFlowStep: %v", err)
	}
	if s := load()["cache"]; s.Idle != nil {
		t.Fatalf("a changed step is not idle: %+v", s.Idle)
	}
	// A comment on the step's issue is activity too.
	if _, err := store.AddIssueComment(botCtx, protocol.IssueComment{IssueID: iss.ID, AuthorKind: "bot", AuthorID: bot.ID, AuthorName: bot.Title, Body: "picking it up"}); err != nil {
		t.Fatalf("AddIssueComment: %v", err)
	}
	if s := load()["released"]; s.Idle == nil || !s.Idle.Released {
		t.Fatalf("released crew stays idle whatever the activity: %+v", s.Idle)
	}

	// One nudge per step per window.
	since := old.Truncate(time.Microsecond)
	now := time.Now()
	claims := []db.FlowIdleClaim{{Key: "runner-size", Since: since}}
	got, err := store.ClaimFlowIdleNudges(ctx, f.ID, claims, time.Time{}, now, 12*time.Hour)
	if err != nil || len(got) != 1 || got[0] != "runner-size" {
		t.Fatalf("first claim = %v, %v", got, err)
	}
	if got, err := store.ClaimFlowIdleNudges(ctx, f.ID, claims, time.Time{}, now, 12*time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("second claim in the same window = %v, %v", got, err)
	}
	// The nudge leaves no trace on the step's clock.
	if s := load()["runner-size"]; s.Idle == nil || s.Idle.Since != since.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("the nudge must not reset the idle clock: %+v", s.Idle)
	}
	// A person talking to the captain long enough ago re-arms it.
	if got, _ := store.ClaimFlowIdleNudges(ctx, f.ID, claims, now.Add(time.Hour), now.Add(14*time.Hour), 12*time.Hour); len(got) != 1 {
		t.Fatalf("human turn 13h before: claim = %v", got)
	}
	// A step change opens a new window.
	exec(`UPDATE flow_steps SET updated_at = $3 WHERE flow_id = $1 AND key = $2`, f.ID, "runner-size", time.Now().Add(time.Second))
	later := time.Now().Add(time.Second).Truncate(time.Microsecond)
	if got, _ := store.ClaimFlowIdleNudges(ctx, f.ID, []db.FlowIdleClaim{{Key: "runner-size", Since: later}}, time.Time{}, now, 12*time.Hour); len(got) != 1 {
		t.Fatalf("new window: claim = %v", got)
	}

	// Closing the flow: nothing is idle any more.
	done := "done"
	if err := store.UpdateFlow(botCtx, f.ID, nil, nil, &done); err != nil {
		t.Fatalf("UpdateFlow: %v", err)
	}
	for k, s := range load() {
		if s.Idle != nil {
			t.Fatalf("closed flow step %s still idle", k)
		}
	}
}
