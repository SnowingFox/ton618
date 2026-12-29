package turn_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// money is a workspace with credits or without, for turns on the route "official" and in Cloud.
type money struct{ gone atomic.Bool }

var noCredits = protocol.WorkPause{Code: "out_of_credits", Message: "Paused, no credits"}

func (m *money) pause(_ context.Context, w turn.PausedWork) (*protocol.WorkPause, bool, error) {
	if !m.gone.Load() {
		return nil, true, nil
	}
	if w.RouteID != "official" && !w.Cloud {
		return nil, false, nil
	}
	p := noCredits
	return &p, false, nil
}

func (e *holdEnv) onCredits(turnID string) (on bool) {
	e.t.Helper()
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT on_credits FROM turns WHERE id = $1`, turnID).Scan(&on); err != nil {
		e.t.Fatal(err)
	}
	return on
}

// Without credits whatever would start a billed turn waits: a person's message, an automation, an update of the crew. It
// survives a restart, says why, and goes on after a top-up, in order. An own route never waits.
func TestWorkWaitsWithoutCredits(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	m := &money{}
	m.gone.Store(true)
	first := e.server()
	first.SetWorkPause(m.pause)
	th, own := e.thread(false), e.thread(false)
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET route_id = 'official' WHERE id = $1`, th.ID); err != nil {
		t.Fatal(err)
	}
	send := func(c *turn.Coordinator, in turn.StartTurnInput) {
		t.Helper()
		res, err := c.SendOrSteer(ctx, th.ID, in)
		if err != nil || res.Queued == nil || res.Queued.Held {
			t.Fatalf("send %q = %+v, %v", in.Message, res, err)
		}
	}
	send(first, turn.StartTurnInput{Message: "one", UserID: db.DefaultUserID})
	send(first, turn.StartTurnInput{Message: "automation", AutoWake: true, UserID: db.DefaultUserID, Source: &protocol.MessageSource{Kind: protocol.MessageSourceAutomation}})
	first.SweepQueues(ctx)
	if tr, err := first.StartTurn(ctx, own.ID, turn.StartTurnInput{Message: "mine", UserID: db.DefaultUserID}); err != nil {
		t.Fatalf("an own agent on an own computer: %v", err)
	} else if id := e.waitStarted(); id != tr.ID {
		t.Fatalf("%s started, want %s", id, tr.ID)
	}
	e.finish <- struct{}{}
	if err := first.WaitThreadIdle(ctx, own.ID); err != nil {
		t.Fatal(err)
	}
	e.noneStarted()
	e.stop(first)

	second := e.server()
	second.SetWorkPause(m.pause)
	list := second.QueuedMessages(ctx, th.ID)
	if len(list) != 2 || list[0].Paused == nil || list[0].Paused.Code != noCredits.Code || list[1].Paused == nil || list[0].Held {
		t.Fatalf("after the restart: %+v", list)
	}
	second.SweepQueues(ctx)
	e.noneStarted()

	m.gone.Store(false) // the top-up
	second.LookAtPausedAgain()
	for i, want := range []string{"one", "automation"} {
		second.SweepQueues(ctx)
		id := e.waitStarted()
		tr, err := e.store.GetTurn(ctx, id)
		if err != nil || tr.UserMessage != want || !e.onCredits(id) {
			t.Fatalf("turn %d: %q, on credits %v, %v", i, tr.UserMessage, e.onCredits(id), err)
		}
		if q := second.QueuedMessages(ctx, th.ID); len(q) != 1-i || len(q) == 1 && q[0].Paused != nil {
			t.Errorf("after turn %d: %+v", i, q)
		}
		e.finish <- struct{}{}
		if i == 0 {
			continue // its end starts the next
		}
		if err := second.WaitThreadIdle(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *placeWaitEnv) inLine() bool {
	e.t.Helper()
	rows, err := e.store.ListCloudPlaceWaits(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return slices.ContainsFunc(rows, func(r db.CloudPlaceWait) bool { return r.ThreadID == e.th.ID })
}

// A turn that waits for a machine when the server stops starts again on the next one: once, in its old place, with what was
// sent behind it. Nobody has to press Retry.
func TestAWaitingTurnStartsAgainAfterARestart(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute)
	ctx := context.Background()
	old := e.start(e.c)
	e.waitsForPlace()
	if res, err := e.c.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID}); err != nil || res.Queued == nil {
		t.Fatalf("send = %+v, %v", res, err)
	}
	e.stop(e.c) // cuts both turns: the one that works and the one that waits
	if got, err := e.store.GetTurn(ctx, old.ID); err != nil || got.ErrorCode != turn.ServerRestartedCode {
		t.Fatalf("the cut turn: %s %q, %v", got.Status, got.ErrorCode, err)
	}
	next := e.server()
	next.SweepQueues(ctx)
	id := e.waitStarted()
	got, err := e.store.GetTurn(ctx, id)
	if err != nil || got.ThreadID != e.th.ID || got.UserMessage != "work" || id == old.ID {
		t.Fatalf("after the restart: turn %s (before %s) of thread %s (want %s), %q %s, %v", id, old.ID, got.ThreadID, e.th.ID, got.UserMessage, got.Status, err)
	}
	if msgs := e.messages(e.th.ID); len(msgs) != 1 {
		t.Errorf("turns of the thread: %q, want the one", msgs)
	}
	next.SweepQueues(ctx)
	e.finish <- struct{}{}
	follow := e.waitStarted()
	if got, err := e.store.GetTurn(ctx, follow); err != nil || got.UserMessage != "and this" {
		t.Errorf("then: %q, %v", got.UserMessage, err)
	}
	if e.inLine() {
		t.Error("it is still in the line")
	}
	e.finish <- struct{}{}
	_ = next.WaitThreadIdle(ctx, e.th.ID)
}

// sandboxMoney is money for the sandboxes only: the credits ended after the turn had started.
type sandboxMoney struct {
	sandbox.NoopBilling
	*money
}

func (m sandboxMoney) AdmitSandbox(context.Context, string, string) (bool, string, string) {
	return !m.gone.Load(), noCredits.Code, noCredits.Message
}

// The credits end between the start of a turn and its sandbox: it waits, says why, and starts after the top-up. From then on it
// may finish below zero like any other.
func TestATurnWaitsForCreditsBeforeItsSandbox(t *testing.T) {
	t.Cleanup(turn.SetPlaceWaitForTest(20*time.Millisecond, time.Minute))
	m := &money{}
	m.gone.Store(true)
	waitBilling = sandboxMoney{money: m}
	t.Cleanup(func() { waitBilling = nil })
	e := newGitWaitEnv(t, func(int) (turn.GitAccess, error) { return mayRead, nil })
	c := e.server()
	tr := e.start(c) // nobody has told the turn itself
	c.SetWorkPause(m.pause)
	e.waitsFor(noCredits.Message)
	th, err := e.store.GetThread(context.Background(), e.th.ID)
	if err != nil || th.CheckoutStatus.Place == nil || th.CheckoutStatus.Place.Scope != protocol.CloudPlaceCredits || th.CheckoutStatus.Place.Pause == nil || e.sandboxes() != 0 {
		t.Fatalf("while it waits: %+v, %v", th.CheckoutStatus, err)
	}
	if e.onCredits(tr.ID) {
		t.Error("it is on credits before the top-up")
	}
	m.gone.Store(false)
	if id := e.waitStarted(); id != tr.ID || !e.onCredits(id) {
		t.Errorf("%s started, want %s; on credits: %v", id, tr.ID, e.onCredits(id))
	}
	e.finish <- struct{}{}
	if got, _ := e.ends(c, tr.ID); got.Status != protocol.TurnStatusCompleted {
		t.Errorf("the turn: %s %q", got.Status, got.ErrorMessage)
	}
}

// Stopped while it waits, or archived while no server ran: it doesn't come back.
func TestAStoppedTurnLeavesTheLine(t *testing.T) {
	e := newPlaceWaitEnv(t, time.Minute)
	ctx := context.Background()
	tr := e.start(e.c)
	e.waitsForPlace()
	if err := e.c.CancelTurn(ctx, e.th.ID); err != nil {
		t.Fatal(err)
	}
	e.ends(e.c, tr.ID)
	if e.inLine() {
		t.Error("it is in the line after Stop")
	}
	again := e.start(e.c)
	e.waitsForPlace()
	e.stop(e.c)
	if !e.inLine() {
		t.Error("the stop of the server took its place")
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET archived = TRUE WHERE id = $1`, e.th.ID); err != nil {
		t.Fatal(err)
	}
	e.server().SweepQueues(ctx)
	if got, err := e.store.GetTurn(ctx, again.ID); err != nil || got.ErrorCode != turn.ServerRestartedCode || e.inLine() {
		t.Errorf("the turn of an archived thread: %s %q, in the line %v, %v", got.Status, got.ErrorCode, e.inLine(), err)
	}
}
