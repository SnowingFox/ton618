package db_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// holdStore ends a hold after the test: turn_hold is one row for the whole database.
func holdStore(t *testing.T) (*db.DB, protocol.Thread) {
	t.Helper()
	store := openTestDB(t)
	end := func() { _, _, _ = store.EndTurnHold(context.Background()) }
	end()
	t.Cleanup(end)
	return store, newWorkstreamRow(t, store, db.DefaultWorkspaceID)
}

func TestTurnHoldRefusesNewTurns(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	h, err := store.StartTurnHold(ctx, "u-op", 15*time.Minute)
	if err != nil || !h.Active || h.StartedBy != "u-op" || time.Until(*h.HeldUntil) < 14*time.Minute {
		t.Fatalf("hold = %+v, %v", h, err)
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "no"}); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("CreateTurn while held = %v, want ErrTurnsHeld", err)
	}
	if turns, _ := store.ListTurns(ctx, th.ID); len(turns) != 0 {
		t.Fatalf("turns = %+v", turns)
	}
	// Holding again changes the end, not who started it. One caller ends it.
	if h, err = store.StartTurnHold(ctx, "u-other", time.Hour); err != nil || h.StartedBy != "u-op" || time.Until(*h.HeldUntil) < 59*time.Minute {
		t.Fatalf("longer hold = %+v, %v", h, err)
	}
	if h, ended, err := store.EndTurnHold(ctx); err != nil || !ended || h.Active || h.EndedReason != db.TurnHoldResumed {
		t.Fatalf("end = %+v %v %v", h, ended, err)
	}
	if _, ended, _ := store.EndTurnHold(ctx); ended {
		t.Fatal("a hold that is off ended again")
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "yes"}); err != nil {
		t.Fatalf("CreateTurn after the hold: %v", err)
	}
}

// A hold nobody ends stops by itself, and one server reports it.
func TestTurnHoldExpires(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	if _, err := store.StartTurnHold(ctx, "u-op", 150*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, ended, _ := store.ExpireTurnHold(ctx); ended {
		t.Fatal("expired before its time")
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "after"}); err != nil {
		t.Fatalf("CreateTurn after the time is over: %v", err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	reports := 0
	for range 5 {
		wg.Go(func() {
			if h, ended, err := store.ExpireTurnHold(ctx); err == nil && ended && h.EndedReason == db.TurnHoldExpired {
				mu.Lock()
				reports++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if reports != 1 {
		t.Fatalf("%d servers reported the end, want 1", reports)
	}
}

// Turns that are being created when the hold starts: none appears after StartTurnHold returned.
func TestTurnHoldLeavesNoTurnBehind(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	for range 10 {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "race", TurnIndex: 1}); err != nil && !errors.Is(err, db.ErrTurnsHeld) {
					t.Errorf("CreateTurn: %v", err)
				}
			})
		}
		if _, err := store.StartTurnHold(ctx, "u-op", time.Minute); err != nil {
			t.Fatal(err)
		}
		atHold, err := store.ListTurns(ctx, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if after, _ := store.ListTurns(ctx, th.ID); len(after) != len(atHold) {
			t.Fatalf("%d turns when the hold began, %d afterwards", len(atHold), len(after))
		}
		if _, _, err := store.EndTurnHold(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// Queued messages leave the queue exactly when their turn exists.
func TestCreateQueuedTurnIsOneStep(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	plan := true
	q, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: "u-bob", Message: "later", Held: true,
		Options: &protocol.QueuedTurnOptions{ModelKey: "m", PlanMode: &plan}}, th.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.ListThreadQueuedMessages(ctx, th.ID)
	if err != nil || len(list) != 1 || !list[0].Held || list[0].Options == nil || list[0].Options.ModelKey != "m" || !*list[0].Options.PlanMode {
		t.Fatalf("queue = %+v, %v", list, err)
	}
	n, err := store.CountTurnHold(ctx)
	if err != nil || n.WaitingMessages < 1 || n.WaitingThreads < 1 {
		t.Fatalf("counts = %+v, %v", n, err)
	}
	turn := protocol.TurnRecord{ThreadID: th.ID, UserMessage: "later"}
	if _, err := store.StartTurnHold(ctx, "u-op", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateQueuedTurn(ctx, turn, []string{q.ID}); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("while held: %v", err)
	}
	if list, _ := store.ListThreadQueuedMessages(ctx, th.ID); len(list) != 1 {
		t.Fatalf("a refused turn took the message: %+v", list)
	}
	if _, _, err := store.EndTurnHold(ctx); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	started := 0
	for range 6 { // two servers and their sweepers
		wg.Go(func() {
			_, err := store.CreateQueuedTurn(ctx, turn, []string{q.ID})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				started++
			case !errors.Is(err, db.ErrQueuedMessageGone):
				t.Errorf("CreateQueuedTurn: %v", err)
			}
		})
	}
	wg.Wait()
	turns, _ := store.ListTurns(ctx, th.ID)
	if list, _ := store.ListThreadQueuedMessages(ctx, th.ID); started != 1 || len(turns) != 1 || len(list) != 0 {
		t.Fatalf("started %d, turns %d, queued %d, want 1, 1, 0", started, len(turns), len(list))
	}
}

// Automation runs, timers and crew updates never melt into one turn, nor do messages with
// different settings.
func TestQueuedRunKeepsHeldWorkApart(t *testing.T) {
	src := func(kind protocol.MessageSourceKind) *protocol.MessageSource {
		return &protocol.MessageSource{Kind: kind}
	}
	for name, q := range map[string][]protocol.QueuedMessage{
		"crew updates": {{Source: src(protocol.MessageSourceCrewUpdate)}, {Source: src(protocol.MessageSourceCrewUpdate)}},
		"automations":  {{Source: src(protocol.MessageSourceAutomation)}, {Source: src(protocol.MessageSourceAutomation)}},
		"timers":       {{Source: src(protocol.MessageSourceTimer)}, {Source: src(protocol.MessageSourceTimer)}},
		"settings":     {{SenderUserID: "u"}, {SenderUserID: "u", Options: &protocol.QueuedTurnOptions{ModelKey: "m"}}},
	} {
		if run := db.QueuedRun(q); len(run) != 1 {
			t.Errorf("%s: %d messages in one turn", name, len(run))
		}
	}
	if run := db.QueuedRun([]protocol.QueuedMessage{{SenderUserID: "u", Message: "/compact"}, {SenderUserID: "u", Message: "hi"}}); len(run) != 1 {
		t.Errorf("a command and a message became one turn")
	}
	if run := db.QueuedRun([]protocol.QueuedMessage{{SenderUserID: "u"}, {SenderUserID: "u"}}); len(run) != 2 {
		t.Errorf("a person's two messages = %d in one turn, want 2", len(run))
	}
}

// A stored automation run and timer: linked to their turn when it starts, never retried or fired a
// second time while they wait, and ended with a reason when they are withdrawn.
func TestHeldAutomationRunsOnce(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	get := func(q, id string) (status, turnID string) {
		t.Helper()
		if err := store.Pool().QueryRow(ctx, q, id).Scan(&status, &turnID); err != nil {
			t.Fatal(err)
		}
		return status, turnID
	}
	const runQ = `SELECT status, COALESCE(turn_id, '') FROM automation_runs WHERE id = $1`
	const wakeQ = `SELECT status, COALESCE(turn_id, '') FROM thread_wakeups WHERE id = $1`
	a, _, err := store.CreateAutomation(ctx, db.AutomationRow{WorkspaceID: th.WorkspaceID, Name: "nightly", Instructions: "go", TargetKind: "captain", CaptainID: th.ID, ThreadMode: "single", Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateAutomationRun(ctx, db.AutomationRunRow{AutomationID: a.ID, WorkspaceID: th.WorkspaceID, TriggerKind: "retry", Status: "queued"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE automation_runs SET created_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, run.ID)
	wake := "wake-" + th.ID
	exec(`INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at, status, claimed_at) VALUES ($1, $2, $3, NOW(), 'delivering', NOW() - INTERVAL '1 hour')`, wake, th.WorkspaceID, th.ID)
	hold := func(src *protocol.MessageSource) string {
		t.Helper()
		q, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, Message: "m", Held: true, Source: src}, th.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		return q.ID
	}
	runMsg := hold(&protocol.MessageSource{Kind: protocol.MessageSourceAutomation, RunID: run.ID})
	wakeMsg := hold(&protocol.MessageSource{Kind: protocol.MessageSourceTimer, WakeupID: wake})

	// A new server takes over the schedule while they wait.
	if _, err := store.FailStaleAutomationRuns(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RequeueStaleWakeups(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if retries, err := store.ListQueuedAutomationRetries(ctx, 50); err != nil || slices.ContainsFunc(retries, func(r db.AutomationRunRow) bool { return r.ID == run.ID }) {
		t.Fatalf("a stored run is retried: %+v, %v", retries, err)
	}
	if st, _ := get(runQ, run.ID); st != "queued" {
		t.Fatalf("run while it waits: %s", st)
	}
	if st, _ := get(wakeQ, wake); st != "delivering" {
		t.Fatalf("timer while it waits: %s", st)
	}
	turn, err := store.CreateQueuedTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "m"}, []string{runMsg})
	if err != nil {
		t.Fatal(err)
	}
	if st, id := get(runQ, run.ID); st != "running" || id != turn.ID {
		t.Fatalf("run after its turn started: %s %q, want running %q", st, id, turn.ID)
	}
	if ok, err := store.DeleteThreadQueuedMessage(ctx, th.ID, wakeMsg, ""); err != nil || !ok {
		t.Fatalf("withdraw: %v %v", ok, err)
	}
	if st, _ := get(wakeQ, wake); st != "failed" {
		t.Fatalf("withdrawn timer: %s", st)
	}
}

// Messages that wait behind a running turn wait for the hold too. One that can't start is kept
// without blocking the rest.
func TestHoldTakesOverTheQueue(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	add := func(text string) string {
		q, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: "u-" + text, Message: text}, th.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		return q.ID
	}
	first := add("one")
	add("two")
	if wait, err := store.ThreadMustWait(ctx, th.ID); err != nil || wait {
		t.Fatalf("before the hold: %v %v", wait, err)
	}
	if _, err := store.StartTurnHold(ctx, "u-op", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EndTurnHold(ctx); err != nil {
		t.Fatal(err)
	}
	if wait, _ := store.ThreadMustWait(ctx, th.ID); !wait {
		t.Fatal("a new message would run before the waiting ones")
	}
	if err := store.SetQueuedStartError(ctx, th.ID, []string{first}, "node is offline"); err != nil {
		t.Fatal(err)
	}
	if run, err := store.NextQueuedRun(ctx, th.ID); err != nil || len(run) != 1 || run[0].Message != "two" {
		t.Fatalf("next run = %+v, %v", run, err)
	}
	if list, _ := store.ListThreadQueuedMessages(ctx, th.ID); len(list) != 2 || list[0].StartError != "node is offline" || list[0].Held {
		t.Fatalf("queue = %+v", list)
	}
}
