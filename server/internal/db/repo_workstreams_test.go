package db_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-228: a workstream row keeps its kind; queued member messages come back in order, a run is
// one sender's consecutive messages, claims never double-deliver, and the home snapshot is capped.

// ensureTestUser makes a user row (the turns and threads foreign keys need one).
func ensureTestUser(t *testing.T, store *db.DB, id string) {
	t.Helper()
	if _, err := store.Pool().Exec(context.Background(), `
		INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $3, $1)
		ON CONFLICT (id) DO NOTHING`, id, db.DefaultWorkspaceID, id+"@example.test"); err != nil {
		t.Fatalf("user %s: %v", id, err)
	}
}

func newWorkstreamRow(t *testing.T, store *db.DB, ws string) protocol.Thread {
	t.Helper()
	ctx := context.Background()
	ensureTestUser(t, store, "u-bob")
	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
		Title: "Billing v2", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, EditorUserIDs: []string{"u-bob"},
	})
	if err != nil {
		t.Fatalf("create workstream: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID) })
	return th
}

func TestWorkstreamKindPersists(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	got, err := store.GetThread(ctx, th.ID)
	if err != nil || got.CaptainKind != protocol.CaptainKindWorkstream || !protocol.IsWorkstream(got) {
		t.Fatalf("kind = %q (%v)", got.CaptainKind, err)
	}
	// A non-captain never keeps a captain kind.
	plain, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "x", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainKind: protocol.CaptainKindWorkstream})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, plain.ID) })
	if plain.CaptainKind != "" {
		t.Fatalf("plain thread kind = %q", plain.CaptainKind)
	}
	ids, err := store.ListWorkstreamIDsForMember(ctx, db.DefaultWorkspaceID, "u-bob")
	if err != nil || !contains(ids, th.ID) {
		t.Fatalf("member workstreams = %v (%v)", ids, err)
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func TestQueuedMessagesRunsAndClaims(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	enq := func(user, text string, intent protocol.TurnIntent) protocol.QueuedMessage {
		q, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: user, Message: text, Intent: intent,
			Attachments: []protocol.TurnAttachment{{ID: "a-" + text, Kind: "file", Name: text + ".txt"}}}, th.WorkspaceID)
		if err != nil {
			t.Fatalf("enqueue %s: %v", text, err)
		}
		return q
	}
	enq("u-bob", "one", "")
	enq("u-bob", "two", "")
	enq("u-cat", "three", "")
	enq("u-bob", "four", "")
	list, err := store.ListThreadQueuedMessages(ctx, th.ID)
	if err != nil || len(list) != 4 || list[0].Message != "one" || list[3].Message != "four" || len(list[0].Attachments) != 1 {
		t.Fatalf("list = %+v (%v)", list, err)
	}

	take := func() []protocol.QueuedMessage {
		t.Helper()
		run, err := store.NextQueuedRun(ctx, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(run))
		for i, q := range run {
			ids[i] = q.ID
		}
		tr, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "run"}, ids, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.UpdateTurnStatus(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
			t.Fatal(err)
		}
		return run
	}
	// Reading the next run takes nothing.
	if run, err := store.NextQueuedRun(ctx, th.ID); err != nil || len(run) != 2 {
		t.Fatalf("next run = %+v (%v)", run, err)
	}
	if run := take(); len(run) != 2 || run[0].Message != "one" || run[1].Message != "two" {
		t.Fatalf("first run = %+v", run)
	}
	if run := take(); len(run) != 1 || run[0].SenderUserID != "u-cat" {
		t.Fatalf("second run = %+v", run)
	}

	// Withdraw: only the sender (or moderation with no sender).
	four := enq("u-bob", "five", "")
	if ok, _ := store.DeleteThreadQueuedMessage(ctx, th.ID, four.ID, "u-cat"); ok {
		t.Fatal("cat withdrew bob's message")
	}
	if ok, _ := store.DeleteThreadQueuedMessage(ctx, th.ID, four.ID, "u-bob"); !ok {
		t.Fatal("bob could not withdraw")
	}
	// Leaving drops what they queued.
	changed, err := store.DeleteUserQueuedMessages(ctx, th.WorkspaceID, "", "u-bob")
	if err != nil || len(changed) != 1 || changed[0] != th.ID {
		t.Fatalf("drop bob = %v (%v)", changed, err)
	}
	if list, _ := store.ListThreadQueuedMessages(ctx, th.ID); len(list) != 0 {
		t.Fatalf("queue after drop = %+v", list)
	}
}

func TestQueuedRunNeverMergesCommandsOrOrigins(t *testing.T) {
	lark := &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark"}
	q := []protocol.QueuedMessage{
		{ID: "1", SenderUserID: "u-bob", Message: "a"},
		{ID: "2", SenderUserID: "u-bob", Message: "b", Source: lark},
	}
	if run := db.QueuedRun(q); len(run) != 1 {
		t.Fatalf("app + lark merged: %+v", run)
	}
	q = []protocol.QueuedMessage{
		{ID: "1", SenderUserID: "u-bob", Message: "/outcomes new x", Intent: protocol.TurnIntentOutcomeNew},
		{ID: "2", SenderUserID: "u-bob", Message: "b"},
	}
	if run := db.QueuedRun(q); len(run) != 1 {
		t.Fatalf("command merged: %+v", run)
	}
	if run := db.QueuedRun(nil); run != nil {
		t.Fatalf("empty = %+v", run)
	}
}

func TestQueueCapAndConcurrentClaims(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	for i := 0; i < db.MaxQueuedMessagesPerThread; i++ {
		// Alternate senders so each claim takes one message.
		user := []string{"u-bob", "u-cat"}[i%2]
		if _, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: user, Message: fmt.Sprint(i)}, th.WorkspaceID); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	if _, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: "u-bob", Message: "over"}, th.WorkspaceID); !errors.Is(err, db.ErrQueueFull) {
		t.Fatalf("over the cap: %v", err)
	}
	seen := make(chan string, db.MaxQueuedMessagesPerThread)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			for {
				run, err := store.NextQueuedRun(ctx, th.ID)
				if err != nil || len(run) == 0 {
					return
				}
				var tr protocol.TurnRecord
				tr, err = store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: run[0].Message, TurnIndex: 1}, []string{run[0].ID}, nil)
				switch {
				case err == nil:
					seen <- run[0].ID
					if _, err := store.UpdateTurnStatus(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
						t.Error(err)
						return
					}
				case !errors.Is(err, db.ErrQueuedMessageGone) && !errors.Is(err, db.ErrThreadBusy):
					t.Errorf("StartThreadTurn: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
	close(seen)
	got := map[string]bool{}
	for id := range seen {
		if got[id] {
			t.Fatalf("message %s ran twice", id)
		}
		got[id] = true
	}
	if len(got) != db.MaxQueuedMessagesPerThread {
		t.Fatalf("ran %d of %d", len(got), db.MaxQueuedMessagesPerThread)
	}
}

func TestBotHomeSnapshotCapped(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	if _, found, err := store.GetBotHomeSnapshot(ctx, th.ID); err != nil || found {
		t.Fatalf("fresh row: found=%v err=%v", found, err)
	}
	big := strings.Repeat("n", db.MaxBotHomeSnapshotBytes)
	if err := store.SaveBotHomeSnapshot(ctx, th.ID, db.BotHomeSnapshot{Soul: "soul", Memory: "- fact", CrewRules: "crew", Notes: big}); err != nil {
		t.Fatal(err)
	}
	snap, found, err := store.GetBotHomeSnapshot(ctx, th.ID)
	if err != nil || !found || snap.Soul != "soul" || snap.Memory != "- fact" || snap.CrewRules != "crew" || snap.Notes != "" || snap.SavedAt == "" {
		t.Fatalf("snapshot = soul %q memory %q crew %q notes %d (%v)", snap.Soul, snap.Memory, snap.CrewRules, len(snap.Notes), err)
	}
	fit := db.FitBotHomeSnapshot(db.BotHomeSnapshot{Soul: big + "x"})
	if fit.Size() > db.MaxBotHomeSnapshotBytes {
		t.Fatalf("soul alone not cut: %d", fit.Size())
	}
}

func TestLastMessageTimes(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	for i, u := range []string{db.DefaultUserID, "u-bob", db.DefaultUserID} {
		if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: u, TurnIndex: i + 1, UserMessage: "m",
			Status: protocol.TurnStatusCompleted, StartedAt: time.Now().Add(time.Duration(i) * time.Second).UTC().Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	times, err := store.LastMessageTimes(ctx, th.ID)
	if err != nil || times["u-bob"] == "" || times[db.DefaultUserID] == "" {
		t.Fatalf("times = %v (%v)", times, err)
	}
}

func TestSetWorkstreamGoalIsNarrow(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	// A live turn stored a session id after the request read the row.
	if err := store.UpdateThreadSessionID(ctx, th.ID, "sess-live", false); err != nil {
		t.Fatal(err)
	}
	got, err := store.SetWorkstreamGoal(ctx, th.ID, "Retire v1 by Feb 7", "Retire v1 by Feb 7")
	if err != nil {
		t.Fatal(err)
	}
	if got.HarnessSessionID != "sess-live" || got.BotConfig == nil || got.BotConfig.Workstream == nil ||
		got.BotConfig.Workstream.Goal != "Retire v1 by Feb 7" || got.CaptainDescription != "Retire v1 by Feb 7" {
		t.Fatalf("after goal update: session %q cfg %+v desc %q", got.HarnessSessionID, got.BotConfig, got.CaptainDescription)
	}
}

func TestReassignCrewCreator(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	crew, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		CreatedByUserID: "u-bob", EditorUserIDs: []string{db.DefaultUserID}, CaptainID: ws.ID, Title: "crew",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, crew.ID) })
	moved, err := store.ReassignCrewCreator(ctx, ws.ID, "u-bob", db.DefaultUserID)
	if err != nil || len(moved) != 1 || moved[0].CreatedByUserID != db.DefaultUserID || len(moved[0].EditorUserIDs) != 0 {
		t.Fatalf("moved = %+v (%v)", moved, err)
	}
}
