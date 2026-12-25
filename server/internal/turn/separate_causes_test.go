package turn_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Alice's turn runs, and something that nobody is known to have caused comes for the thread. With separate causes it
// waits for a turn of its own, and Alice goes on writing into hers. By default it joins, as before.
func TestAnUnknownCauseAndARunningTurn(t *testing.T) {
	ctx := context.Background()
	for name, apart := range map[string]bool{"default": false, "separate causes": true} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			e.c.SetSeparateCauses(apart)
			mine := turn.StartTurnInput{Message: "from alice", UserID: e.alice, CausedBy: e.alice}
			if _, err := e.c.SendOrSteer(ctx, e.bot.ID, mine); err != nil {
				t.Fatal(err)
			}
			first := e.waitStarted()
			news := turn.StartTurnInput{Message: "news", UserID: e.alice, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourcePullRequest}}
			if err := e.c.TellRunningTurn(ctx, e.bot.ID, news); errors.Is(err, turn.ErrNotNow) != apart || (err != nil && !apart) {
				t.Fatalf("news: %v", err)
			}
			res, err := e.c.Wake(ctx, e.bot.ID, turn.StartTurnInput{Message: "msg-budget", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceOutcome}}, "")
			if err != nil || (res.Queued != nil) != apart || (res.Steer != nil) == apart {
				t.Fatalf("budget: %+v, %v", res, err)
			}
			mine.Message = "and one more thing"
			if res, err := e.c.SendOrSteer(ctx, e.bot.ID, mine); err != nil || res.Steer == nil {
				t.Fatalf("Alice's next message: %+v, %v, want it in her turn", res, err)
			}
			if got := e.causedBy(first); got != e.alice {
				t.Fatalf("her turn: caused by %q", got)
			}
			if !apart {
				return
			}
			e.endTurn(e.c, e.bot.ID)
			if tr, err := e.store.GetTurn(ctx, e.waitStarted()); err != nil || tr.UserMessage != "msg-budget" || tr.CausedBy != "" {
				t.Fatalf("next turn = %+v, %v, want the budget, caused by nobody known", tr, err)
			}
		})
	}
}

// What a turn reads at its start: with separate causes not what would start a turn of its own and has another cause.
// What only waits for the owner's next turn is read in any case.
func TestSeparateCausesOfWhatWaits(t *testing.T) {
	e := newPayEnv(t)
	ctx := context.Background()
	e.c.SetSeparateCauses(true)
	for _, n := range []db.Note{{Message: "msg-unknown", Wakes: true}, {Message: "msg-hers", Wakes: true, CausedBy: e.alice}, {Message: "msg-for-her"}} {
		n.ThreadID, n.WorkspaceID, n.UserID, n.Source = e.bot.ID, e.ws, e.alice, &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}
		if _, err := e.store.PutNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.c.SendOrSteer(ctx, e.bot.ID, turn.StartTurnInput{Message: "from alice", UserID: e.alice, CausedBy: e.alice}); err != nil {
		t.Fatal(err)
	}
	e.reads(e.waitStarted(), "from alice", "msg-hers", "msg-for-her")
	if n := e.count(`read_at IS NULL`); n != 1 {
		t.Fatalf("%d wait, want the unknown one", n)
	}
	e.endTurn(e.c, e.bot.ID)
	e.windowOver(e.c)
	if tr, err := e.store.GetTurn(ctx, e.waitStarted()); err != nil || tr.UserMessage != "msg-unknown" || tr.CausedBy != "" {
		t.Fatalf("next turn = %+v, %v", tr, err)
	}
}

// One batch of crew updates, one of them of unknown cause: together they are not confirmed, apart Alice's one is.
func TestABatchIsConfirmedOnlyAsAWhole(t *testing.T) {
	for name, apart := range map[string]bool{"default": false, "separate causes": true} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			e.c.SetSeparateCauses(apart)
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
			got := []string{e.causedBy(e.waitStarted())}
			if apart {
				e.endTurn(e.c, e.bot.ID)
				got = append(got, e.causedBy(e.waitStarted()))
			}
			if want := map[bool]int{false: 0, true: 1}[apart]; len(got) != want+1 || got[len(got)-1] != "" || (apart && got[0] != e.alice) {
				t.Fatalf("caused by %q", got)
			}
		})
	}
}
