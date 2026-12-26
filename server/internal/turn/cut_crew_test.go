package turn_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Three crew threads of a captain were cut, and one that somebody had stopped. One has gone on since. The captain hears of
// the other two in one message, once, also when a second server looks at the same time (TON-514).
func TestACaptainHearsOnceWhichCrewDidNotGoOn(t *testing.T) {
	ctx := context.Background()
	e := newHoldEnv(t)
	if _, err := e.store.Pool().Exec(ctx, `DELETE FROM cut_crew_turns`); err != nil {
		t.Fatal(err)
	}
	a, b := e.server(), e.server()
	for _, c := range []*turn.Coordinator{a, b} {
		c.SetCrewWakeDebounce(time.Hour) // only the test delivers
	}
	bot, first := e.crew()
	crew := map[string]protocol.Thread{"waits": first}
	for _, name := range []string{"waits too", "went on", "stopped", "without a captain"} {
		th := e.thread(false)
		if name != "without a captain" {
			th.CaptainID = bot.ID
		}
		if _, err := e.store.UpdateThread(ctx, th); err != nil {
			t.Fatal(err)
		}
		crew[name] = th
	}
	work := func(th protocol.Thread) {
		t.Helper()
		if _, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: db.DefaultUserID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, th := range crew {
		work(th)
	}
	if err := e.store.DontContinue(ctx, crew["stopped"].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ReconcileAtStart(ctx, nil, db.ServerStart{BootID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	work(crew["went on"])

	if err := a.TellCutCrew(ctx); err != nil || len(e.delivered(a, bot.ID)) != 0 {
		t.Fatalf("told at once: %q, %v", e.delivered(a, bot.ID), err)
	}
	e.hold(a) // so what the captain gets stays in its queue
	for _, c := range []*turn.Coordinator{a, b, a} {
		if err := c.TellCutCrewNow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a.FlushPendingCrewWakes()
	b.FlushPendingCrewWakes()
	q := a.QueuedMessages(ctx, bot.ID)
	if len(q) != 1 || q[0].Source == nil || len(q[0].Source.Items) != 2 {
		t.Fatalf("the captain got %+v, want one message about two threads", q)
	}
	for _, item := range q[0].Source.Items {
		if (item.ThreadID != crew["waits"].ID && item.ThreadID != crew["waits too"].ID) || item.Status != "interrupted" || item.Summary == "" {
			t.Errorf("told about %+v", item)
		}
	}
	if q[0].Source.Report == protocol.CrewReportRoutine {
		t.Error("the owner's chat would hide it")
	}
	if left, err := e.store.CutCrewLeft(ctx, 0); err != nil || len(left) != 0 {
		t.Errorf("still to tell: %+v, %v", left, err)
	}
}

// A thread that will go on by itself, or with a message that waits, is no news. It is once that is over.
func TestCrewThatWillGoOnIsNoNews(t *testing.T) {
	ctx := context.Background()
	e := newHoldEnv(t)
	_, crew := e.crew()
	tr, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserID: db.DefaultUserID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET harness_session_id = 'session' WHERE id = $1`, crew.ID); err != nil {
		t.Fatal(err)
	}
	// A planned stop: the thread may go on for three hours.
	if err := e.store.EndCutTurn(ctx, tr.ID, protocol.TurnStatusCancelled, turn.ServerRestartedCode, "", nil, true, db.GoOn{UserID: db.DefaultUserID, TargetID: crew.TargetID}); err != nil {
		t.Fatal(err)
	}
	news := func() bool {
		t.Helper()
		left, err := e.store.CutCrewLeft(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range left {
			if l.TurnID == tr.ID {
				return true
			}
		}
		return false
	}
	if news() {
		t.Error("it waits to go on by itself")
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE turns_to_continue SET until = clock_timestamp() - INTERVAL '1 second' WHERE turn_id = $1`, tr.ID); err != nil {
		t.Fatal(err)
	}
	q, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: crew.ID, SenderUserID: db.DefaultUserID, Message: "next"}, e.ws)
	if err != nil {
		t.Fatal(err)
	}
	if news() {
		t.Error("a message is about to start it")
	}
	if _, err := e.store.DeleteThreadQueuedMessage(ctx, crew.ID, q.ID, ""); err != nil {
		t.Fatal(err)
	}
	if !news() {
		t.Error("nothing starts it any more, and nobody hears of it")
	}
}
