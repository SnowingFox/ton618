package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-499: a reminder about a step that another person moved last names that person, so it starts no turn on the
// account of the captain's owner. The owner's own steps, and those only the captain moved, wake it as before. In a
// workstream every reminder names its person, also the creator: without a name it runs as whoever wrote last.
func TestIdleReminderNamesWhoMovedTheStep(t *testing.T) {
	t.Run("captain", func(t *testing.T) { idleReminderNames(t, false, "bob his", "nobody own,hers") })
	t.Run("workstream", func(t *testing.T) { idleReminderNames(t, true, "alice hers", "bob his", "nobody own") })
}

func idleReminderNames(t *testing.T, room bool, want ...string) {
	t.Helper()
	store := openAPITestDB(t)
	store.SetFlowIdleAfter(12 * time.Hour)
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{Config: cfg, DB: store})
	waker := &fakeIdleWaker{busy: map[string]bool{}, capped: map[string]bool{}}
	srv.flowIdleWaker = waker
	ctx := context.Background()

	person := func(name string) string {
		u, err := store.CreateUser(ctx, protocol.User{WorkspaceID: db.DefaultWorkspaceID, Name: name, Email: name + "-" + uuid.NewString()[:8] + "@t.test", Role: "member"})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	alice, bob := person("alice"), person("bob")
	thread := func(captainID string) protocol.Thread {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "t",
			Harness: protocol.HarnessClaudeCode, IsCaptain: captainID == "", CaptainID: captainID, CreatedByUserID: alice})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	captain := thread("")
	if room {
		if _, err := store.Pool().Exec(ctx, `UPDATE threads SET captain_kind = 'workstream' WHERE id = $1`, captain.ID); err != nil {
			t.Fatal(err)
		}
	}
	hers, his := thread(captain.ID), thread(captain.ID)
	old := time.Now().Add(-14 * time.Hour)
	for th, by := range map[string]string{hers.ID: alice, his.ID: bob} {
		if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th, UserID: by, UserMessage: "go", Status: protocol.TurnStatusCompleted}); err != nil {
			t.Fatal(err)
		}
	}
	f, err := store.CreateFlow(db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: captain.ID}), db.NewFlow{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: captain.ID, Title: "f", Steps: []db.FlowStepInput{
			{Key: "own", Title: "own", Status: "in_progress"},
			{Key: "hers", Title: "hers", Status: "in_progress", ThreadID: hers.ID},
			{Key: "his", Title: "his", Status: "in_progress", ThreadID: his.ID},
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteFlow(context.Background(), f.ID) })
	for _, q := range []string{`UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`, `UPDATE threads SET last_activity_at = $2 WHERE captain_id = (SELECT captain_id FROM flows WHERE id = $1)`} {
		if _, err := store.Pool().Exec(ctx, q, f.ID, old); err != nil {
			t.Fatal(err)
		}
	}
	srv.SweepIdleFlowSteps(ctx, time.Now())

	var got []string
	for i, to := range waker.to {
		if to != captain.ID {
			continue
		}
		var steps []string
		for _, key := range []string{"own", "hers", "his"} {
			if strings.Contains(waker.wakes[i], "- "+f.Code+" "+key+":") {
				steps = append(steps, key)
			}
		}
		got = append(got, map[string]string{"": "nobody", alice: "alice", bob: "bob"}[waker.causes[i]]+" "+strings.Join(steps, ","))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("reminders = %q, want %q", got, want)
	}
	// Alice changes his step by hand: from then on it is her doing.
	if _, err := store.Pool().Exec(ctx, `INSERT INTO flow_events (id, flow_id, workspace_id, kind, actor_kind, actor_id, step_key, created_at)
		VALUES ($1, $2, $3, 'step_status', 'user', $4, 'his', NOW() + INTERVAL '1 second')`, uuid.NewString(), f.ID, db.DefaultWorkspaceID, alice); err != nil {
		t.Fatal(err)
	}
	if who, err := store.LastMover(ctx, db.Moved{ThreadIDs: []string{his.ID}, FlowID: f.ID, StepKeys: []string{"his"}}); err != nil || who != alice {
		t.Fatalf("last mover = %q, %v, want Alice", who, err)
	}
	if who, err := store.LastMover(ctx, db.Moved{FlowID: f.ID, StepKeys: []string{"own"}}); err != nil || who != "" {
		t.Fatalf("last mover of a step only the captain moved = %q, %v", who, err)
	}
}
