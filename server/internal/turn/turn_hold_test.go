package turn_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// holdEnv runs servers (coordinators) on one real database, where the hold lives.
type holdEnv struct {
	t       *testing.T
	store   *db.DB
	ws      string
	started chan string   // turn ids
	finish  chan struct{} // ends one turn
	wrap    func(harness.Runner) harness.Runner
}

func newHoldEnv(t *testing.T) *holdEnv {
	t.Helper()
	store, _ := cloudFixture(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"thread_queued_messages", "crew_updates", "turn_hold_log", "thread_notes", "cloud_place_queue"} {
		if _, err := store.Pool().Exec(ctx, `DELETE FROM `+table); err != nil {
			t.Fatal(err)
		}
	}
	end := func() { _, _ = store.EndTurnHold(context.Background(), "test") }
	end()
	t.Cleanup(end)
	return &holdEnv{t: t, store: store, ws: db.DefaultWorkspaceID, started: make(chan string, 64), finish: make(chan struct{}, 64)}
}

func (e *holdEnv) server() *turn.Coordinator { return e.serverOn(e.store) }

func (e *holdEnv) serverOn(store turn.Store) *turn.Coordinator {
	return e.serverWith(store, &stubTarget{})
}

func (e *holdEnv) serverWith(store turn.Store, computer target.ExecutionTarget) *turn.Coordinator {
	return e.serverWithNodes(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: computer}})
}

func (e *holdEnv) serverOnNodes(nodes turn.NodeResolver) *turn.Coordinator { return e.serverWithNodes(e.store, nodes) }

func (e *holdEnv) serverWithNodes(store turn.Store, nodes turn.NodeResolver) *turn.Coordinator {
	e.t.Helper()
	reg := harness.NewRegistry(nil)
	var runner harness.Runner = &steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
		e.started <- req.TurnID
		go func() {
			select {
			case <-e.finish:
			case <-ctx.Done():
			}
			ft.out = &harness.TurnOutcome{FinalText: "ok"}
			close(ft.done)
		}()
		return ft
	}}
	if e.wrap != nil {
		runner = e.wrap(runner)
	}
	reg.Register(runner)
	c := turn.NewCoordinator(store, nodes, reg, &captureBroadcaster{}, nil)
	e.t.Cleanup(func() { e.stop(c) })
	return c
}

func (e *holdEnv) stop(c *turn.Coordinator) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.Shutdown(ctx)
}

func (e *holdEnv) thread(captain bool) protocol.Thread {
	e.t.Helper()
	th, err := e.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: e.ws, TargetID: db.DefaultLocalTargetID, Cwd: "/tmp",
		Title: "hold", TitleSource: "user", Harness: protocol.HarnessClaudeCode, CreatedByUserID: db.DefaultUserID, IsCaptain: captain})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
	return th
}

func (e *holdEnv) hold(c *turn.Coordinator) {
	e.t.Helper()
	if st, err := c.HoldTurns(context.Background(), "u-op", 1); err != nil || !st.Active {
		e.t.Fatalf("hold: %+v, %v", st, err)
	}
}

func (e *holdEnv) keep(c *turn.Coordinator, threadID string, in turn.StartTurnInput) {
	e.t.Helper()
	res, err := c.SendOrSteer(context.Background(), threadID, in)
	if err != nil || res.Queued == nil || res.Turn != nil || !res.Queued.Held {
		e.t.Fatalf("send while held = %+v, %v, want it stored", res, err)
	}
}

func (e *holdEnv) messages(threadID string) []string {
	e.t.Helper()
	turns, err := e.store.ListTurns(context.Background(), threadID)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, tr := range turns {
		out = append(out, tr.UserMessage)
	}
	return out
}

func (e *holdEnv) waitStarted() string {
	e.t.Helper()
	select {
	case id := <-e.started:
		return id
	case <-time.After(5 * time.Second):
		e.t.Fatal("no turn started")
		return ""
	}
}

func (e *holdEnv) noneStarted() {
	e.t.Helper()
	select {
	case id := <-e.started:
		e.t.Fatalf("turn %s started while turns are held", id)
	case <-time.After(60 * time.Millisecond):
	}
}

// Everything that would start a turn waits, survives a restart, and runs once in its old order.
func TestHeldWorkSurvivesARestartAndRunsInOrder(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	first := e.server()
	bot := e.thread(true)
	e.hold(first)

	fast := true
	e.keep(first, bot.ID, turn.StartTurnInput{Message: "one", UserID: db.DefaultUserID, FastMode: &fast})
	e.keep(first, bot.ID, turn.StartTurnInput{Message: "from an agent", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "th-x"}})
	first.DeliverForwardedCrewWake(bot.ID, "[crew update] a", &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate})
	first.DeliverForwardedCrewWake(bot.ID, "[crew update] b", &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate})
	e.keep(first, bot.ID, turn.StartTurnInput{Message: "timer", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceTimer}})
	if err := first.CompactThread(ctx, bot.ID); err != nil {
		t.Fatalf("compact while held: %v", err)
	}
	e.keep(first, bot.ID, turn.StartTurnInput{Message: "two", UserID: db.DefaultUserID})
	want := []string{"one", "from an agent", "[crew update] a", "[crew update] b", "timer", "/compact", "two"}

	st, err := first.TurnHoldStatus(ctx)
	if err != nil || st.WaitingMessages != len(want) || st.WaitingThreads != 1 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if th, _ := e.store.GetThread(ctx, bot.ID); th.Status != protocol.ThreadStatusIdle {
		t.Fatalf("thread status = %s", th.Status)
	}
	first.SweepQueues(ctx)
	e.noneStarted()

	e.stop(first)
	second := e.server()
	if !second.TurnsHeld(ctx) {
		t.Fatal("the hold did not survive the restart")
	}
	second.SweepQueues(ctx)
	e.noneStarted()
	if got := e.messages(bot.ID); len(got) != 0 {
		t.Fatalf("turns while held: %q", got)
	}

	if _, err := second.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	// Written after the hold: it waits behind the stored ones.
	if res, err := second.SendOrSteer(ctx, bot.ID, turn.StartTurnInput{Message: "three", UserID: db.DefaultUserID}); err != nil || res.Queued == nil || res.Queued.Held {
		t.Fatalf("send after the hold = %+v, %v", res, err)
	}
	for i := range want {
		second.SweepQueues(ctx)
		second.SweepQueues(ctx)
		e.waitStarted()
		if i == len(want)-1 {
			break // "two" and "three" are one person's messages in a row: one turn
		}
		e.finish <- struct{}{}
		if err := second.WaitThreadIdle(ctx, bot.ID); err != nil {
			t.Fatal(err)
		}
	}
	want[len(want)-1] = "two\n\nthree"
	if got := e.messages(bot.ID); !slices.Equal(got, want) {
		t.Fatalf("turns = %q, want %q", got, want)
	}
	if turns, _ := e.store.ListTurns(ctx, bot.ID); !turns[0].FastMode {
		t.Fatal("the first message lost the settings it was sent with")
	}
	if q := second.QueuedMessages(ctx, bot.ID); len(q) != 0 {
		t.Fatalf("still queued: %+v", q)
	}
}

// A running turn goes on: it takes messages and can be stopped. What needs a new turn waits.
func TestRunningTurnDuringAHold(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	th := e.thread(false)
	if _, err := c.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.hold(c)
	if res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "also this", UserID: db.DefaultUserID}); err != nil || res.Steer == nil {
		t.Fatalf("a message to a running turn = %+v, %v, want a steer", res, err)
	}
	if st, _ := c.TurnHoldStatus(ctx); st.RunningTurns < 1 {
		t.Fatalf("status = %+v", st)
	}
	if err := c.CancelTurn(ctx, th.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := c.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	e.keep(c, th.ID, turn.StartTurnInput{Message: "next", UserID: db.DefaultUserID})
	c.SweepQueues(ctx)
	e.noneStarted()
}

// After a hold the threads start a few at a time, the longest waiting first, each once, although two
// servers look at the queues.
func TestHeldThreadsStartGradually(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	a, b := e.server(), e.server()
	e.hold(a)
	var threads []protocol.Thread
	for i := range 7 {
		th := e.thread(false)
		threads = append(threads, th)
		e.keep([]*turn.Coordinator{a, b}[i%2], th.ID, turn.StartTurnInput{Message: fmt.Sprint("m", i), UserID: db.DefaultUserID})
	}
	if _, err := b.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	a.SweepQueues(ctx)
	running := func() (n int) {
		for _, th := range threads {
			n += len(e.messages(th.ID))
		}
		return n
	}
	if n := running(); n != 2 || len(e.messages(threads[0].ID)) != 1 || len(e.messages(threads[1].ID)) != 1 {
		t.Fatalf("%d turns after one round, want the two that waited longest", n)
	}
	for range 5 {
		var wg sync.WaitGroup
		wg.Go(func() { a.SweepQueues(ctx) })
		wg.Go(func() { b.SweepQueues(ctx) })
		wg.Wait()
	}
	for i, th := range threads {
		if got := e.messages(th.ID); !slices.Equal(got, []string{fmt.Sprint("m", i)}) {
			t.Fatalf("thread %d ran %q", i, got)
		}
	}
}

// Nobody resumes: the hold ends at its time, and the work runs.
func TestHoldEndsByItself(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	th := e.thread(false)
	e.hold(c)
	e.keep(c, th.ID, turn.StartTurnInput{Message: "later", UserID: db.DefaultUserID})
	if _, err := e.store.Pool().Exec(ctx, `UPDATE turn_hold SET held_until = clock_timestamp() + INTERVAL '400 milliseconds' WHERE id`); err != nil {
		t.Fatal(err)
	}
	c.SweepQueues(ctx)
	e.noneStarted()
	time.Sleep(400 * time.Millisecond)
	c.SweepQueues(ctx)
	e.waitStarted()
	if st, err := c.TurnHoldStatus(ctx); err != nil || st.Active || st.EndedReason != db.TurnHoldExpired || st.WaitingMessages != 0 {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

// A stored message that can't start doesn't block the thread, and its sender still sees the text.
func TestHeldMessageThatCannotStart(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	lost := true
	c.SetQueuedSenderCheck(func(context.Context, protocol.Thread, string) error {
		if lost {
			return turn.ErrSenderLostAccess
		}
		return nil
	})
	th := e.thread(false)
	e.hold(c)
	e.keep(c, th.ID, turn.StartTurnInput{Message: "no access", UserID: db.DefaultUserID})
	if _, err := c.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	c.SweepQueues(ctx)
	e.noneStarted()
	q := c.QueuedMessages(ctx, th.ID)
	if len(q) != 1 || q[0].Message != "no access" || !strings.Contains(q[0].StartError, "can no longer write") || q[0].Held {
		t.Fatalf("queue = %+v", q)
	}
	lost = false
	if res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "works", UserID: db.DefaultUserID}); err != nil || res.Turn == nil {
		t.Fatalf("the next message = %+v, %v", res, err)
	}
	e.waitStarted()
}

// Cloud is off after going back to an older version: what waits for Cloud is kept.
func TestHeldCloudWorkWaitsForCloud(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	if _, err := e.store.EnsureCloudTarget(ctx, e.ws); err != nil {
		t.Fatal(err)
	}
	th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.CloudTargetID(e.ws), Title: "cloud", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	e.hold(c)
	e.keep(c, th.ID, turn.StartTurnInput{Message: "in cloud", UserID: db.DefaultUserID})
	if _, err := c.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		c.SweepQueues(ctx)
	}
	if q := c.QueuedMessages(ctx, th.ID); len(q) != 1 || q[0].StartError != "" {
		t.Fatalf("queue = %+v", q)
	}
}

// A turn that slips past the first look is still refused where it is created.
func TestHoldBeginsWhileATurnStarts(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	var threads []protocol.Thread
	for range 6 {
		threads = append(threads, e.thread(false))
	}
	var wg sync.WaitGroup
	for _, th := range threads {
		wg.Go(func() {
			res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "race", UserID: db.DefaultUserID})
			if err != nil || (res.Turn == nil) == (res.Queued == nil) {
				t.Errorf("send = %+v, %v", res, err)
			}
		})
	}
	e.hold(c)
	n := func() (n int) {
		for _, th := range threads {
			n += len(e.messages(th.ID))
		}
		return n
	}
	atHold := n()
	wg.Wait()
	waiting := 0
	for _, th := range threads {
		waiting += len(c.QueuedMessages(ctx, th.ID))
	}
	if n() != atHold || atHold+waiting != len(threads) {
		t.Fatalf("%d turns when the hold began, %d now, %d waiting, of %d", atHold, n(), waiting, len(threads))
	}
	if _, err := c.StartTurn(ctx, threads[0].ID, turn.StartTurnInput{Message: "direct"}); !errors.Is(err, db.ErrTurnsHeld) {
		t.Fatalf("StartTurn while held = %v", err)
	}
}

// A crew turn ends during the hold, and the server stops before its captain was told: the update is
// stored for the next server.
func TestCrewUpdateDuringAHoldSurvivesTheRestart(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	first := e.server()
	first.SetCrewWakeDebounce(time.Hour)
	bot, crew := e.thread(true), e.thread(false)
	crew.CaptainID = bot.ID
	if _, err := e.store.UpdateThread(ctx, crew); err != nil {
		t.Fatal(err)
	}
	if _, err := first.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.hold(first)
	e.finish <- struct{}{}
	if err := first.WaitThreadIdle(ctx, crew.ID); err != nil {
		t.Fatal(err)
	}
	e.stop(first)
	second := e.server()
	q := second.QueuedMessages(ctx, bot.ID)
	if len(q) != 1 || q[0].Source == nil || q[0].Source.Kind != protocol.MessageSourceCrewUpdate {
		t.Fatalf("the captain's queue after the restart = %+v", q)
	}
	if _, err := second.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	second.SweepQueues(ctx)
	e.waitStarted()
	if got := e.messages(bot.ID); len(got) != 1 || !strings.HasPrefix(got[0], "[crew update]") {
		t.Fatalf("captain turns = %q", got)
	}
}
