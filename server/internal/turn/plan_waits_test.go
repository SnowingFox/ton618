package turn_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-535: a plan sent to a busy thread waits like every other message. It is always a turn of its own.

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

// plans says of each turn, in order, whether it ran as a plan.
func (e *busyEnv) plans() []bool {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	var turns []protocol.TurnRecord
	for _, tr := range e.store.turns {
		turns = append(turns, tr)
	}
	slices.SortFunc(turns, func(a, b protocol.TurnRecord) int { return a.TurnIndex - b.TurnIndex })
	var out []bool
	for _, tr := range turns {
		out = append(out, tr.PlanMode)
	}
	return out
}

// The running turn takes messages, but not the plan. What was sent before it runs before it.
func TestPlanWaitsForATurnOfItsOwn(t *testing.T) {
	for name, exec := range map[string]bool{"a turn that takes messages": false, "a turn without input": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newBusyEnv(t, exec)
			live := e.start("go")
			e.queued(turn.StartTurnInput{Message: "from bob", UserID: "u-bob", PlanMode: no()})
			e.queued(turn.StartTurnInput{Message: "plan it", UserID: "u-bob", PlanMode: yes()})
			if len(live.steers) != 0 {
				t.Fatalf("the running turn took %v", live.steers)
			}
			for range 2 {
				e.r.finish <- struct{}{}
				e.next()
			}
			e.want("go", "from bob", "plan it")
			if got := e.plans(); !slices.Equal(got, []bool{false, false, true}) {
				t.Fatalf("ran as plans: %v", got)
			}
		})
	}
}

// What its sender adds while the plan waits belongs to the plan, as it does once the plan runs: a turn of
// its own would start working before the person has decided about the plan.
func TestAMessageBehindAWaitingPlanJoinsIt(t *testing.T) {
	e := newBusyEnv(t, false)
	live := e.start("go")
	e.queued(turn.StartTurnInput{Message: "plan it", UserID: "u-alice", PlanMode: yes()})
	e.queued(turn.StartTurnInput{Message: "and the tests", UserID: "u-alice", PlanMode: no()})
	if len(live.steers) != 0 {
		t.Fatalf("the running turn took %v", live.steers)
	}
	e.r.finish <- struct{}{}
	e.next()
	e.want("go", "plan it\n\nand the tests")
	if got := e.plans(); !slices.Equal(got, []bool{false, true}) {
		t.Fatalf("ran as plans: %v", got)
	}
}

func TestQueuedRunOfAPlan(t *testing.T) {
	msg := func(user string, plan *bool) protocol.QueuedMessage {
		return protocol.QueuedMessage{SenderUserID: user, Message: "m", Options: &protocol.QueuedTurnOptions{ModelKey: "m", PlanMode: plan}}
	}
	for name, tc := range map[string]struct {
		queue []protocol.QueuedMessage
		want  int
	}{
		"a plan behind a message":          {[]protocol.QueuedMessage{msg("u", no()), msg("u", yes())}, 1},
		"a message behind a plan":          {[]protocol.QueuedMessage{msg("u", yes()), msg("u", no()), msg("u", nil), {SenderUserID: "u", Message: "m"}}, 4},
		"another person's behind a plan":   {[]protocol.QueuedMessage{msg("u", yes()), msg("v", no())}, 1},
		"one that names no model":          {[]protocol.QueuedMessage{msg("u", yes()), {SenderUserID: "u", Message: "m", Options: &protocol.QueuedTurnOptions{PlanMode: no()}}}, 2},
		"another model's behind a plan":    {[]protocol.QueuedMessage{msg("u", yes()), {SenderUserID: "u", Message: "m", Options: &protocol.QueuedTurnOptions{ModelKey: "other"}}}, 1},
		"a message without a plan setting": {[]protocol.QueuedMessage{msg("u", no()), msg("u", nil)}, 1},
	} {
		if run := db.QueuedRun(tc.queue); len(run) != tc.want {
			t.Errorf("%s: %d messages in one turn, want %d", name, len(run), tc.want)
		}
	}
}

// Behind another member's turn a message runs with the workstream's settings. A plan stays a plan, and the
// next person's message is not one because of it.
func TestWorkstreamPlanBehindAnotherMembersTurn(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	send := func(user, text string, plan *bool) turn.QueueResult {
		t.Helper()
		res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: text, UserID: user, PlanMode: plan})
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		return res
	}
	send("u-alice", "go", no())
	e.waitStarted(t)
	if res := send("u-bob", "plan it", yes()); res.Queued == nil || !res.Queued.PlanMode {
		t.Fatalf("bob's plan = %+v, want it to wait as a plan", res)
	}
	send("u-cat", "after it", nil) // it says nothing about a plan
	for range 2 {
		e.release <- struct{}{}
		e.waitStarted(t)
	}
	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	ran := map[string]bool{}
	for _, tr := range e.store.turns {
		ran[tr.UserMessage] = tr.PlanMode
	}
	if len(ran) != 3 || ran["go"] || !ran["plan it"] || ran["after it"] {
		t.Fatalf("ran as plans: %v", ran)
	}
}

// The same in a thread of one person: what an agent or an automation sends says nothing about a plan.
func TestAMessageBehindAWaitingPlanIsNoPlan(t *testing.T) {
	e := newBusyEnv(t, false)
	e.start("go")
	e.queued(turn.StartTurnInput{Message: "plan it", UserID: "u-alice", PlanMode: yes()})
	e.queued(turn.StartTurnInput{Message: "a report", UserID: "u-bob"})
	for range 2 {
		e.r.finish <- struct{}{}
		e.next()
	}
	e.want("go", "plan it", "a report")
	if got := e.plans(); !slices.Equal(got, []bool{false, true, false}) {
		t.Fatalf("ran as plans: %v", got)
	}
}

// A thread that is being deleted or archived takes no plan either, also when messages wait there already.
func TestPlanToARetiringThreadIsRefused(t *testing.T) {
	for _, before := range []int{0, 1} {
		t.Run(fmt.Sprintf("%d waiting", before), func(t *testing.T) { planToARetiringThread(t, before) })
	}
}

func planToARetiringThread(t *testing.T, before int) {
	e := newBusyEnv(t, false)
	for range before {
		if _, err := e.store.EnqueueThreadMessage(context.Background(), protocol.QueuedMessage{ThreadID: busyThread, SenderUserID: "u-bob", Message: "one"}, "default"); err != nil {
			t.Fatal(err)
		}
	}
	release, ok := e.coord.AcquireThreadIdle(busyThread)
	if !ok {
		t.Fatal("the thread is not idle")
	}
	defer release()
	if res, err := e.send(turn.StartTurnInput{Message: "plan it", UserID: "u-alice", PlanMode: yes()}); !errors.Is(err, turn.ErrThreadRetiring) || res.Queued != nil {
		t.Fatalf("send = %+v, %v, want ErrThreadRetiring", res, err)
	}
	time.Sleep(20 * time.Millisecond)
	if list, _ := e.store.ListThreadQueuedMessages(context.Background(), busyThread); len(list) != before {
		t.Fatalf("waiting = %+v", list)
	}
}
