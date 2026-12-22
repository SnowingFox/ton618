package db_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// holdStore ends a hold after the test: turn_hold is one row for the whole database.
func holdStore(t *testing.T) (*db.DB, protocol.Thread) {
	t.Helper()
	store := openTestDB(t)
	end := func() { _, _ = store.EndTurnHold(context.Background(), "test") }
	end()
	t.Cleanup(end)
	return store, newWorkstreamRow(t, store, db.DefaultWorkspaceID)
}

func TestTurnHoldRefusesNewTurns(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	h, err := store.StartTurnHold(ctx, "u-op", 0)
	if err != nil || !h.Active || h.StartedBy != "u-op" || time.Until(*h.HeldUntil) < 14*time.Minute || time.Until(*h.HeldUntil) > 15*time.Minute {
		t.Fatalf("hold = %+v, %v, want 15 minutes by default", h, err)
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "no"}); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("CreateTurn while held = %v, want ErrTurnsHeld", err)
	}
	if turns, _ := store.ListTurns(ctx, th.ID); len(turns) != 0 {
		t.Fatalf("turns = %+v", turns)
	}
	// A second hold returns the one that is on. Only an explicit change moves its end.
	if again, err := store.StartTurnHold(ctx, "u-other", 60); err != nil || again.StartedBy != "u-op" || !again.HeldUntil.Equal(*h.HeldUntil) {
		t.Fatalf("second hold = %+v, %v, want the first one unchanged", again, err)
	}
	if h, err = store.ChangeTurnHoldEnd(ctx, "u-other", 60); err != nil || h.StartedBy != "u-op" || time.Until(*h.HeldUntil) < 59*time.Minute {
		t.Fatalf("changed end = %+v, %v", h, err)
	}
	if h, err := store.EndTurnHold(ctx, "u-other"); err != nil || h.Active || h.EndedReason != db.TurnHoldResumed || h.EndedBy != "u-other" {
		t.Fatalf("end = %+v %v", h, err)
	}
	if h, err := store.EndTurnHold(ctx, "u-late"); err != nil || h.EndedBy != "u-other" {
		t.Fatalf("a second end = %+v, %v, want it to change nothing", h, err)
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "yes"}); err != nil {
		t.Fatalf("CreateTurn after the hold: %v", err)
	}
	for _, minutes := range []int{-1, 61, 1 << 30} {
		if _, err := store.StartTurnHold(ctx, "u-op", minutes); !errors.Is(err, db.ErrTurnHoldInput) {
			t.Errorf("a hold of %d minutes = %v, want it refused", minutes, err)
		}
	}
	if _, err := store.StartTurnHold(ctx, " ", 5); !errors.Is(err, db.ErrTurnHoldInput) {
		t.Errorf("a hold by nobody = %v, want it refused", err)
	}
}

// setHoldEnd moves the end of the hold to d from now: the functions take whole minutes.
func setHoldEnd(t *testing.T, store *db.DB, d time.Duration) {
	t.Helper()
	if _, err := store.Pool().Exec(context.Background(), `UPDATE turn_hold SET held_until = clock_timestamp() + make_interval(secs => $1) WHERE id`, d.Seconds()); err != nil {
		t.Fatal(err)
	}
}

// A hold nobody ends stops by itself, and one server reports it.
func TestTurnHoldExpires(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	if _, err := store.StartTurnHold(ctx, "u-op", 1); err != nil {
		t.Fatal(err)
	}
	if h, _ := store.ExpireTurnHold(ctx); !h.Active {
		t.Fatal("expired before its time")
	}
	setHoldEnd(t, store, 100*time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "after"}); err != nil {
		t.Fatalf("CreateTurn after the time is over: %v", err)
	}
	if _, err := store.TakeTurnHoldChanges(ctx); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var reports []db.TurnHoldChange
	for range 5 {
		wg.Go(func() {
			if h, err := store.ExpireTurnHold(ctx); err != nil || h.Active || h.EndedReason != db.TurnHoldExpired {
				t.Errorf("expire = %+v, %v", h, err)
			}
			got, err := store.TakeTurnHoldChanges(ctx)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			reports = append(reports, got...)
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(reports) != 1 || reports[0].Action != "expired" {
		t.Fatalf("%d reports of the end, want 1: %+v", len(reports), reports)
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
		if _, err := store.StartTurnHold(ctx, "u-op", 1); err != nil {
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
		if _, err := store.EndTurnHold(ctx, "u-op"); err != nil {
			t.Fatal(err)
		}
	}
}

// Queued messages leave the queue exactly when their turn exists.
func TestStartThreadTurnIsOneStep(t *testing.T) {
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
	n, err := store.TurnHoldStatus(ctx)
	if err != nil || n.WaitingMessages < 1 || n.WaitingThreads < 1 {
		t.Fatalf("counts = %+v, %v", n, err)
	}
	turn := protocol.TurnRecord{ThreadID: th.ID, UserMessage: "later", Status: protocol.TurnStatusRunning}
	if _, err := store.StartTurnHold(ctx, "u-op", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartThreadTurn(ctx, turn, []string{q.ID}, nil); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("while held: %v", err)
	}
	if list, _ := store.ListThreadQueuedMessages(ctx, th.ID); len(list) != 1 {
		t.Fatalf("a refused turn took the message: %+v", list)
	}
	if _, err := store.EndTurnHold(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	started := 0
	for range 6 { // two servers and their sweepers
		wg.Go(func() {
			_, err := store.StartThreadTurn(ctx, turn, []string{q.ID}, nil)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				started++
			case !errors.Is(err, db.ErrQueuedMessageGone) && !errors.Is(err, db.ErrThreadBusy):
				t.Errorf("StartThreadTurn: %v", err)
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
	turn, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "m"}, []string{runMsg}, nil)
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
	if _, err := store.StartTurnHold(ctx, "u-op", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EndTurnHold(ctx, "u-op"); err != nil {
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

// psql runs a statement the way a deploy script does, in a session of its own.
func psql(t *testing.T, store *db.DB, role, q string, args ...any) error {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, store.Pool().Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if role != "" {
		if _, err := conn.Exec(ctx, `SET ROLE `+role); err != nil {
			t.Fatal(err)
		}
	}
	_, err = conn.Exec(ctx, q, args...)
	return err
}

// The server and a deploy script use the same functions: the limits, what a second hold does, and the log.
func TestHoldHasOneRule(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	if _, err := store.TakeTurnHoldChanges(ctx); err != nil {
		t.Fatal(err)
	}
	for _, minutes := range []string{"0", "61", "-5"} {
		if err := psql(t, store, "", `SELECT * FROM turn_hold_start('deploy script', `+minutes+`)`); err == nil || !strings.Contains(err.Error(), "1 to 60 minutes") {
			t.Errorf("%s minutes in psql = %v, want it refused", minutes, err)
		}
	}
	running, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "still going", Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err := psql(t, store, "", `SELECT * FROM turn_hold_start('deploy script', 60, 'install 1.4.2')`); err != nil {
		t.Fatal(err)
	}
	h, err := store.TurnHoldStatus(ctx)
	if err != nil || !h.Active || h.Ready || h.StartedBy != "deploy script" || h.Reason != "install 1.4.2" || h.RunningTurns < 1 || time.Until(*h.HeldUntil) < 59*time.Minute {
		t.Fatalf("the server sees %+v, %v", h, err)
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "no"}); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("a turn during a script's hold = %v", err)
	}
	// The operator looks at it, and a second hold by accident changes nothing.
	if again, err := store.StartTurnHold(ctx, "u-op", 5); err != nil || again.StartedBy != "deploy script" || !again.HeldUntil.Equal(*h.HeldUntil) || again.RunningTurns != h.RunningTurns {
		t.Fatalf("second hold = %+v, %v", again, err)
	}
	if err := psql(t, store, "", `SELECT * FROM turn_hold_start('deploy script', 30, 'restart', change_end => TRUE)`); err != nil {
		t.Fatal(err)
	}
	if h, err = store.EndTurnHold(ctx, "u-op"); err != nil || h.Active || h.EndedBy != "u-op" {
		t.Fatalf("the operator ends a script's hold: %+v, %v", h, err)
	}
	for range 2 {
		if err := psql(t, store, "", `SELECT * FROM turn_hold_end('deploy script')`); err != nil {
			t.Fatalf("resume twice: %v", err)
		}
	}
	changes, err := store.TakeTurnHoldChanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range changes {
		got = append(got, c.Action+"/"+c.By+"/"+c.Reason)
	}
	want := []string{"hold/deploy script/install 1.4.2", "change_end/deploy script/restart", "resume/u-op/install 1.4.2"}
	if !slices.Equal(got, want) || changes[0].RunningTurns < 1 || changes[0].HeldUntil == nil {
		t.Fatalf("log = %q, want %q", got, want)
	}
	if _, err := store.UpdateTurnStatus(ctx, running.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
		t.Fatal(err)
	}
}

// The functions give nobody a right they don't have: only the database's own role may call them, and they
// run with the caller's rights.
func TestHoldFunctionsGiveNoNewRight(t *testing.T) {
	store, _ := holdStore(t)
	ctx := context.Background()
	role := fmt.Sprintf("ton618_test_other_%d", time.Now().UnixNano())
	if _, err := store.Pool().Exec(ctx, `CREATE ROLE `+role+` NOLOGIN`); err != nil {
		t.Skipf("this test database's role can't create another one: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DROP ROLE `+role) })
	for _, q := range []string{`SELECT * FROM turn_hold_start('x', 5)`, `SELECT * FROM turn_hold_end('x')`, `SELECT * FROM turn_hold_expire()`, `SELECT * FROM turn_hold_status`} {
		var pgErr *pgconn.PgError
		if err := psql(t, store, role, q); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("another role: %s = %v, want permission denied", q, err)
		}
	}
	var definer, functions int
	if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE prosecdef), COUNT(*) FROM pg_proc WHERE proname LIKE 'turn_hold%' AND pronamespace = 'public'::regnamespace`).Scan(&definer, &functions); err != nil || definer != 0 || functions != 4 {
		t.Fatalf("%d of %d functions run with their owner's rights, %v", definer, functions, err)
	}
}

// One turn per thread takes from its queue, on any number of servers. A turn that a dead server left as
// running holds the queue until the start-up check ends it. An older leftover never does.
func TestQueueWaitsForTheRunningTurn(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	add := func(text string) []string {
		q, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: "u", Message: text}, th.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		return []string{q.ID}
	}
	start := func(text string, ids []string) error {
		_, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: text, Status: protocol.TurnStatusRunning}, ids, nil)
		return err
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "old leftover", Status: protocol.TurnStatusRunning}); err != nil {
		t.Fatal(err)
	}
	last, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "last", Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	one, two := add("one"), add("two")
	if err := start("one", one); !errors.Is(err, db.ErrThreadBusy) {
		t.Fatalf("while the last turn runs = %v, want ErrThreadBusy", err)
	}
	if _, err := store.UpdateTurnStatus(ctx, last.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := start("one", one); err != nil {
		t.Fatalf("after it ended: %v", err)
	}
	// The server dies here. The next one ends what it left as running, then the queue goes on.
	if err := start("two", two); !errors.Is(err, db.ErrThreadBusy) {
		t.Fatalf("while a left turn says running = %v", err)
	}
	if list, _ := store.ListThreadQueuedMessages(ctx, th.ID); len(list) != 1 {
		t.Fatalf("queue = %+v", list)
	}
	if _, err := store.ReconcileOrphanedActiveStateForThreads(ctx, []string{th.ID}); err != nil {
		t.Fatal(err)
	}
	if err := start("two", two); err != nil {
		t.Fatalf("after the start-up check: %v", err)
	}
	if waiting, turnID, err := store.FindQueuedMessage(ctx, th.ID, two[0]); err != nil || waiting || turnID == "" {
		t.Fatalf("message two = %v %q %v, want its turn", waiting, turnID, err)
	}
}

// A start that is refused changes nothing in the thread.
func TestRefusedStartLeavesTheThreadAlone(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	changed := th
	changed.PlanMode, changed.FastMode, changed.ModelKey = true, true, "other-model"
	same := func(when string) {
		t.Helper()
		got, err := store.GetThread(ctx, th.ID)
		if err != nil || got.PlanMode != th.PlanMode || got.FastMode != th.FastMode || got.ModelKey != th.ModelKey || got.Status != th.Status {
			t.Fatalf("%s: thread = %+v, %v", when, got, err)
		}
	}
	turn := protocol.TurnRecord{ThreadID: th.ID, UserMessage: "m", Status: protocol.TurnStatusRunning}
	if _, err := store.StartThreadTurn(ctx, turn, []string{"withdrawn"}, &changed); !errors.Is(err, db.ErrQueuedMessageGone) {
		t.Fatalf("withdrawn = %v", err)
	}
	same("withdrawn")
	if _, err := store.StartTurnHold(ctx, "u-op", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartThreadTurn(ctx, turn, nil, &changed); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("held = %v", err)
	}
	same("held")
	if _, err := store.EndTurnHold(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartThreadTurn(ctx, turn, nil, &changed); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetThread(ctx, th.ID); !got.PlanMode || !got.FastMode || got.ModelKey != "other-model" || got.Status != protocol.ThreadStatusRunning || got.Title != th.Title {
		t.Fatalf("after the start: %+v", got)
	}
}

// A stored crew update goes to its captain once, by whichever server brings it.
func TestCrewUpdateArrivesOnce(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	u := db.CrewUpdate{ID: "cu-" + th.ID, BotID: th.ID, ThreadID: "crew", Status: "completed", Summary: "done"}
	var err error
	if u.Seq, err = store.PutCrewUpdate(ctx, u); err != nil {
		t.Fatal(err)
	}
	if left, err := store.TakeLeftCrewUpdates(ctx, time.Minute, time.Hour); err != nil || slices.Contains(left, u) {
		t.Fatalf("a fresh update was taken from its server: %+v, %v", left, err)
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE crew_updates SET taken_at = taken_at - INTERVAL '2 minutes' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if left, err := store.TakeLeftCrewUpdates(ctx, time.Minute, time.Hour); err != nil || !slices.Contains(left, u) {
		t.Fatalf("left updates = %+v, %v", left, err)
	}
	src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Items: []protocol.MessageSourceItem{{ThreadID: "crew", UpdateID: u.ID}}}
	msg := protocol.QueuedMessage{ThreadID: th.ID, Message: "[crew update]", Source: src, Held: true}
	if _, err := store.EnqueueThreadMessage(ctx, msg, th.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnqueueThreadMessage(ctx, msg, th.WorkspaceID); !errors.Is(err, db.ErrCrewUpdateGone) {
		t.Fatalf("a second delivery = %v", err)
	}
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "[crew update]", Source: src}); !errors.Is(err, db.ErrCrewUpdateGone) {
		t.Fatalf("a second delivery as a turn = %v", err)
	}
}

// A message that carries an update which is gone settles nothing. A delivered update takes the older ones
// about the same crew thread along, never a newer one or another thread's.
func TestCrewUpdatesSettleAllOrNothing(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	put := func(name, crew string) string {
		t.Helper()
		id := name + "-" + th.ID
		if _, err := store.PutCrewUpdate(ctx, db.CrewUpdate{ID: id, BotID: th.ID, ThreadID: crew, Status: "completed"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	deliver := func(ids ...string) error {
		src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate}
		for _, id := range ids {
			src.Items = append(src.Items, protocol.MessageSourceItem{UpdateID: id})
		}
		_, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, Message: "[crew update]", Source: src, Held: true}, th.WorkspaceID)
		return err
	}
	older, middle, newer, other := put("older", "crew"), put("middle", "crew"), put("newer", "crew"), put("other", "other-crew")
	all := []string{older, middle, newer, other}
	left := func(want ...string) {
		t.Helper()
		got, err := store.CrewUpdatesLeft(ctx, all)
		slices.Sort(got)
		slices.Sort(want)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("left = %q, %v, want %q", got, err, want)
		}
	}
	if err := deliver(other, "gone"); !errors.Is(err, db.ErrCrewUpdateGone) {
		t.Fatalf("with one that is gone = %v", err)
	}
	left(all...)
	if q, _ := store.ListThreadQueuedMessages(ctx, th.ID); len(q) != 0 {
		t.Fatalf("a refused message was stored: %+v", q)
	}
	if err := deliver(middle); err != nil {
		t.Fatal(err)
	}
	left(newer, other)
}

// A sandbox start is either refused by the hold or seen by it.
func TestHoldSeesSandboxStarts(t *testing.T) {
	store, _ := holdStore(t)
	ctx := context.Background()
	if err := store.BeginCloudStart(ctx, "start-1"); err != nil {
		t.Fatal(err)
	}
	h, err := store.StartTurnHold(ctx, "u-op", 1)
	if err != nil || h.StartingSandboxes < 1 || h.Ready {
		t.Fatalf("hold during a start = %+v, %v, want it not ready", h, err)
	}
	if err := store.BeginCloudStart(ctx, "start-2"); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("a start during the hold = %v", err)
	}
	if err := store.EndCloudStart(ctx, "start-1"); err != nil {
		t.Fatal(err)
	}
	if after, err := store.TurnHoldStatus(ctx); err != nil || after.StartingSandboxes != h.StartingSandboxes-1 {
		t.Fatalf("after it = %+v, %v", after, err)
	}
}
