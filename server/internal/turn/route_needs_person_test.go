package turn_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// needsPerson makes every route one that needs a confirmed person.
func (e *payEnv) needsPerson() {
	e.c.SetRouteNeedsPerson(func(context.Context, string, string, string, string) bool { return true })
}

// budget is a wake that nobody is known to have caused.
func (e *payEnv) budget() turn.SendResult {
	e.t.Helper()
	res, err := e.c.Wake(context.Background(), e.bot.ID, turn.StartTurnInput{Message: "msg-budget", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceOutcome}}, "")
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

// Alice's turn runs, and something that nobody is known to have caused comes for the thread. It joins, as ever. On a
// route that needs a person it waits, starts nothing after that turn either, and Alice's next message brings it along.
func TestAnUnknownCauseAndARunningTurn(t *testing.T) {
	ctx := context.Background()
	for name, needs := range map[string]bool{"any route": false, "a route that needs a person": true} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if needs {
				e.needsPerson()
			}
			first := e.writes(e.alice, e.bot, "alice begins")
			news := turn.StartTurnInput{Message: "news", UserID: e.alice, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourcePullRequest}}
			if err := e.c.TellRunningTurn(ctx, e.bot.ID, news); errors.Is(err, turn.ErrNotNow) != needs || (err != nil && !needs) {
				t.Fatalf("news: %v", err)
			}
			if res := e.budget(); (res.Queued != nil) != needs || (res.Steer != nil) == needs {
				t.Fatalf("budget: %+v", res)
			}
			if res, err := e.c.SendOrSteer(ctx, e.bot.ID, turn.StartTurnInput{Message: "one more thing", UserID: e.alice, CausedBy: e.alice}); err != nil || res.Steer == nil {
				t.Fatalf("Alice's next message: %+v, %v, want it in her turn", res, err)
			}
			if got := e.causedBy(first); got != e.alice {
				t.Fatalf("her turn: caused by %q", got)
			}
			if !needs {
				return
			}
			e.endTurn(e.c, e.bot.ID)
			e.c.DrainThreadQueue(ctx, e.bot.ID)
			e.noneStarted()
			if n := e.count(`read_at IS NULL AND NOT for_owner`); n != 1 {
				t.Fatalf("%d wait, want the budget", n)
			}
			e.staysBehind("msg-budget")
			e.readsNow("msg-budget", turn.UnconfirmedNote)
		})
	}
}

// What such a route refuses starts no turn, so none fails and no wake is used up. It is kept, whatever way it came.
func TestWhatARouteRefusesWaitsUnread(t *testing.T) {
	ctx := context.Background()
	e := newPayEnv(t)
	e.needsPerson()
	if res := e.budget(); res.Turn != nil || res.Queued == nil || res.Queued.Waits != protocol.QueuedWaitsNextTurn {
		t.Fatalf("budget: %+v, want it to wait", res)
	}
	e.crewEnded(e.crew, e.alice, "", "failed") // delivered at once
	if _, err := e.store.PutNote(ctx, db.Note{ThreadID: e.bot.ID, WorkspaceID: e.ws, UserID: e.alice, Message: "msg-window", Wakes: true,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}}); err != nil {
		t.Fatal(err)
	}
	e.captainStays(3)
	if n := e.c.AutoWakes(e.bot.ID); n != 0 {
		t.Fatalf("%d wakes counted", n)
	}
	news := turn.StartTurnInput{Message: "news", UserID: e.alice, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourcePullRequest}}
	if err := e.c.StartIdle(ctx, e.bot.ID, news); !errors.Is(err, turn.ErrNotNow) {
		t.Fatalf("news: %v", err)
	}
	plan := true
	for _, in := range []turn.StartTurnInput{{Message: "/compact"}, {Message: "plan it", PlanMode: &plan}} { // neither can be one message among others
		if _, err := e.c.SendOrSteer(ctx, e.bot.ID, in); !errors.Is(err, turn.ErrNeedsPerson) {
			t.Fatalf("%q: %v", in.Message, err)
		}
	}
	e.staysBehind("msg-budget", "[failed]", "msg-window")
	e.readsNow("msg-budget", "[failed]", "msg-window")
}

// Bob's own message on such a route is confirmed for him, and never for Alice.
func TestARouteThatNeedsAPersonAsksForTheOneWhoPays(t *testing.T) {
	e := newPayEnv(t)
	e.needsPerson()
	res, err := e.c.SendOrSteer(context.Background(), e.crew.ID, turn.StartTurnInput{Message: "msg-mixed", UserID: e.alice, CausedBy: e.bob})
	if err != nil || res.Queued == nil || res.Queued.Waits == "" {
		t.Fatalf("Bob's doing on Alice's account: %+v, %v, want it to wait", res, err)
	}
	if by := e.causedBy(e.writes(e.bob, e.crew, "from bob")); by != e.bob {
		t.Fatalf("caused by %q", by)
	}
}

// A turn that starts by itself takes along only what its confirmed person caused, whichever route it is on. The rest
// waits, also what lost its time because its own turn could not start. A message that Alice writes reads all of it.
func TestATurnThatStartsByItselfTakesOnlyItsOwnCause(t *testing.T) {
	ctx := context.Background()
	e := newPayEnv(t)
	put := func(n db.Note) string {
		t.Helper()
		n.ThreadID, n.WorkspaceID, n.UserID, n.Source = e.bot.ID, e.ws, e.alice, &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}
		q, err := e.store.PutNote(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		return q.ID
	}
	failed := put(db.Note{Message: "msg-failed", Wakes: true})
	if queued, _, err := e.store.QueueDueNote(ctx, e.bot.ID); err != nil || !queued {
		t.Fatalf("queued %v, %v", queued, err)
	}
	if rest, err := e.store.NoteAgain(ctx, e.bot.ID, []string{failed}); err != nil || len(rest) != 0 {
		t.Fatalf("%q, %v", rest, err)
	}
	e.endedFor(e.bob, "completed")
	put(db.Note{Message: "msg-unknown"})
	put(db.Note{Message: "msg-hers", CausedBy: e.alice})
	put(db.Note{Message: "msg-bobs", CausedBy: e.alice, ForOwner: true})
	e.captainStays(5)

	e.crewEnded(e.other, e.alice, e.alice, "failed")
	id := e.waitStarted()
	e.reads(id, "[failed]", "msg-hers")
	for _, text := range []string{"msg-failed", "msg-unknown", "msg-bobs", turn.WaitedNote} {
		if told := e.told(id); strings.Contains(told, text) {
			t.Errorf("the turn of Alice's crew was told %q: %q", text, told)
		}
	}
	if by := e.causedBy(id); by != e.alice {
		t.Fatalf("caused by %q", by)
	}
	e.endTurn(e.c, e.bot.ID)
	e.budget() // of unknown cause: it takes what is like it, but not what waits for Alice
	id = e.waitStarted()
	e.reads(id, "msg-budget", "msg-failed", "msg-unknown")
	if told := e.told(id); strings.Contains(told, "msg-bobs") || strings.Contains(told, turn.WaitedNote) {
		t.Errorf("the budget's turn was told %q", told)
	}
	e.endTurn(e.c, e.bot.ID)
	e.aliceReads(turn.WaitedNote, "msg-bobs")
}

// One batch of crew updates, one of them of unknown cause: together they are not confirmed. On a route that needs a
// person Alice's one starts a turn, and the other one waits.
func TestABatchIsConfirmedOnlyAsAWhole(t *testing.T) {
	for name, needs := range map[string]bool{"any route": false, "a route that needs a person": true} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if needs {
				e.needsPerson()
			}
			ctx := context.Background()
			for _, w := range []struct {
				crew protocol.Thread
				by   string
			}{{e.crew, e.alice}, {e.other, ""}} {
				tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: w.crew.ID, UserID: e.alice, CausedBy: w.by, UserMessage: "work", Status: protocol.TurnStatusCompleted})
				if err != nil {
					t.Fatal(err)
				}
				if err := e.c.SaveCrewTurnEnd(ctx, tr, "failed"); err != nil {
					t.Fatal(err)
				}
			}
			e.c.FlushPendingCrewWakes()
			by := e.causedBy(e.waitStarted())
			if !needs {
				if by != "" {
					t.Fatalf("caused by %q", by)
				}
				return
			}
			e.endTurn(e.c, e.bot.ID)
			e.c.DrainThreadQueue(ctx, e.bot.ID)
			e.noneStarted()
			if n := e.count(`read_at IS NULL`); by != e.alice || n != 1 {
				t.Fatalf("caused by %q, %d wait", by, n)
			}
		})
	}
}
