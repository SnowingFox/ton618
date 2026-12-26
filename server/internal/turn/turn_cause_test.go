package turn_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func (e *payEnv) causedBy(turnID string) string {
	e.t.Helper()
	tr, err := e.store.GetTurn(context.Background(), turnID)
	if err != nil {
		e.t.Fatal(err)
	}
	return tr.CausedBy
}

// crewEnded saves the end of a crew turn that acted for person and that causedBy is confirmed to have caused.
func (e *payEnv) crewEnded(crew protocol.Thread, person, causedBy, status string) protocol.TurnRecord {
	e.t.Helper()
	tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: crew.ID, UserID: person, CausedBy: causedBy, UserMessage: "work", Status: protocol.TurnStatusCompleted})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.c.SaveCrewTurnEnd(context.Background(), tr, status); err != nil {
		e.t.Fatal(err)
	}
	e.c.FlushPendingCrewWakes()
	return tr
}

// room is Alice's workstream with Bob as a member.
func (e *payEnv) room() protocol.Thread {
	e.t.Helper()
	th := e.owned(true)
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE threads SET captain_kind = 'workstream', captain_id = NULL, editor_user_ids = $2 WHERE id = $1`, th.ID, []string{e.bob}); err != nil {
		e.t.Fatal(err)
	}
	th, err := e.store.GetThread(context.Background(), th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return th
}

// A turn stores who is confirmed to have caused it, and whoever forgets to say it gets "not known", not the person it
// acts for.
func TestATurnStoresWhoCausedIt(t *testing.T) {
	ctx := context.Background()
	for name, by := range map[string]string{"confirmed": "alice", "not known": ""} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if by != "" {
				by = e.alice
			}
			start := func(to protocol.Thread, in turn.StartTurnInput) string {
				t.Helper()
				in.UserID, in.CausedBy = e.alice, by
				if _, err := e.c.SendOrSteer(ctx, to.ID, in); err != nil {
					t.Fatal(err)
				}
				return e.waitStarted()
			}
			if got := e.causedBy(start(e.other, turn.StartTurnInput{Message: "a"})); got != by {
				t.Fatalf("direct: %q, want %q", got, by)
			}
			// Waiting in the queue keeps it, and messages with another cause don't join.
			e.hold(e.c)
			for _, m := range []turn.StartTurnInput{{Message: "one", UserID: e.alice, CausedBy: by}, {Message: "two", UserID: e.alice, CausedBy: e.bob}} {
				if res, err := e.c.SendOrSteer(ctx, e.crew.ID, m); err != nil || res.Queued == nil {
					t.Fatalf("held: %+v, %v", res, err)
				}
			}
			if _, err := e.c.ResumeTurns(ctx, "u-op"); err != nil {
				t.Fatal(err)
			}
			e.c.SweepQueues(ctx)
			id := e.waitStarted()
			if got, msgs := e.causedBy(id), e.messages(e.crew.ID); got != by || len(msgs) != 1 || msgs[0] != "one" {
				t.Fatalf("queued: %q for %q, want %q for one message", got, msgs, by)
			}
			// A crew update carries what the crew turn has, at once and after the merge window.
			e.crewEnded(e.other, e.alice, by, "failed")
			if got := e.causedBy(e.waitStarted()); got != by {
				t.Fatalf("crew update: %q, want %q", got, by)
			}
		})
	}
}

func TestTheCauseSurvivesTheMergeWindow(t *testing.T) {
	e := newPayEnv(t)
	e.writes(e.alice, e.other, "still working") // so nothing ends the batch
	e.crewEnded(e.crew, e.alice, e.alice, "completed")
	e.noneStarted()
	e.windowOver(e.c)
	id := e.waitStarted()
	if tr, err := e.store.GetTurn(context.Background(), id); err != nil || tr.ThreadID != e.bot.ID || tr.CausedBy != e.alice || tr.UserID != e.alice {
		t.Fatalf("turn = %+v, %v, want one that Alice caused", tr, err)
	}
}

// Bob may write to Alice's captain, and his turn runs there. What Alice's crew reports gets a turn of its own.
func TestTheOwnersCrewDoesNotGoIntoAnotherPersonsTurn(t *testing.T) {
	e := newPayEnv(t)
	his := e.writes(e.bob, e.bot, "from bob")
	e.crewEnded(e.other, e.alice, e.alice, "failed") // a failure doesn't wait for others
	e.c.WaitCrewWakes(context.Background())
	var events int
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM thread_events WHERE turn_id = $1 AND payload::text LIKE '%[crew update]%'`, his).Scan(&events); err != nil || events != 0 {
		t.Fatalf("Bob's turn took the update: %d, %v", events, err)
	}
	e.endTurn(e.c, e.bot.ID)
	id := e.waitStarted()
	e.reads(id, "[failed]")
	if tr, err := e.store.GetTurn(context.Background(), id); err != nil || tr.UserID != e.alice {
		t.Fatalf("turn = %+v, %v, want it on Alice's account", tr, err)
	}
}

// Bob's account is deleted, and turns.user_id with it. What he caused is still not Alice's.
func TestATurnOfADeletedPersonIsNotTheOwners(t *testing.T) {
	e := newPayEnv(t)
	tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: e.crew.ID, UserID: e.bob, CausedBy: e.bob, UserMessage: "work", Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, e.bob); err != nil {
		t.Fatal(err)
	}
	if who, err := e.c.TurnCause(context.Background(), e.crew, tr.ID); err != nil || who == e.alice {
		t.Fatalf("cause = %q, %v", who, err)
	}
}

// Nobody set it off (a budget starts a new cycle): the creator's account, not that of whoever wrote last.
func TestTheClockDoesNotRunOnTheLastWritersAccount(t *testing.T) {
	e := newPayEnv(t)
	room := e.room()
	e.writes(e.bob, room, "bob writes last")
	e.endTurn(e.c, room.ID)
	res, err := e.c.Wake(context.Background(), room.ID, turn.StartTurnInput{Message: "[outcome] new cycle", AutoWake: true,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceOutcome}}, "")
	if err != nil || res.Turn == nil || res.Turn.UserID != e.alice || res.Turn.CausedBy != "" {
		t.Fatalf("turn = %+v, %v, want Alice's account and nobody known", res.Turn, err)
	}
	e.waitStarted()
}

// Only the person who wrote a message sends it again.
func TestRetryDoesNotRunOnTheWritersAccount(t *testing.T) {
	e := newPayEnv(t)
	ctx := context.Background()
	room := e.room()
	tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: room.ID, UserID: e.alice, UserMessage: "from alice", Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE turns SET status = 'failed', error_code = $2 WHERE id = $1`, tr.ID, turn.ErrorCodeCheckoutFailed); err != nil {
		t.Fatal(err)
	}
	if err := e.c.MayRetry(ctx, room.ID, e.bob); !errors.Is(err, turn.ErrRetryNotYours) { // nor may Bob leave the code out for it
		t.Errorf("Bob may decide about somebody else's message: %v", err)
	}
	if _, err := e.c.RetryCheckout(ctx, room.ID, turn.StartTurnInput{UserID: e.bob, CausedBy: e.bob}); !errors.Is(err, turn.ErrRetryNotYours) {
		t.Fatalf("Bob's Retry: %v", err)
	}
	again, err := e.c.RetryCheckout(ctx, room.ID, turn.StartTurnInput{UserID: e.alice, CausedBy: e.alice})
	if err != nil || again.UserID != e.alice || again.CausedBy != e.alice {
		t.Fatalf("Alice's Retry: %+v, %v", again, err)
	}
	e.waitStarted()
}

// An approval lets a turn go on, like an answer.
func TestAnotherPersonDoesNotApproveInMyTurn(t *testing.T) {
	e := newPayEnv(t)
	e.writes(e.alice, e.crew, "from alice")
	if err := e.c.DecideApproval(turn.WithSender(context.Background(), e.bob), e.crew.ID, "a", protocol.ApprovalDecisionApprove); !errors.Is(err, turn.ErrTurnOwnerOnly) {
		t.Fatalf("Bob's approval: %v", err)
	}
	if err := e.c.DecideApproval(turn.WithSender(context.Background(), e.alice), e.crew.ID, "a", protocol.ApprovalDecisionApprove); errors.Is(err, turn.ErrTurnOwnerOnly) {
		t.Fatalf("Alice's approval: %v", err)
	}
}

// An update of Bob's that an older server scheduled starts no turn, so it uses up none of the ten wakes.
func TestAWakeThatStartsNothingIsNotCounted(t *testing.T) {
	e := newPayEnv(t)
	for name, person := range map[string]string{"bob": e.bob, "alice": e.alice} {
		before := e.c.AutoWakes(e.bot.ID)
		tr := e.crewTurn(person)
		if _, err := e.store.PutNote(context.Background(), db.Note{ThreadID: e.bot.ID, WorkspaceID: e.ws, Message: "[crew update] old", Wakes: true,
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Report: protocol.CrewReportRoutine, Items: []protocol.MessageSourceItem{{ThreadID: e.crew.ID, Status: "completed", TurnID: tr.ID}}}}); err != nil {
			t.Fatal(err)
		}
		e.windowOver(e.c)
		want := before
		if name == "alice" {
			e.waitStarted()
			e.endTurn(e.c, e.bot.ID)
			want++
		} else {
			e.noneStarted()
		}
		if got := e.c.AutoWakes(e.bot.ID); got != want {
			t.Fatalf("%s: %d wakes counted, want %d", name, got, want)
		}
	}
}

// A turn token names who caused the turn, and tells that apart from the person it acts for.
func TestATurnTokenNamesWhoCausedTheTurn(t *testing.T) {
	svc := auth.NewService(nil, nil, config.Config{AuthMode: "jwt"}, auth.Options{})
	for by, own := range map[string]bool{"": false, "u-bob": false, "u-alice": true} {
		tok, err := svc.IssueTurnTokenForUser(auth.WithCause(context.Background(), by), "ws", "u-alice", "th", "tu", "r", "byok", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		p, err := svc.ResolveToken(context.Background(), tok)
		if err != nil || p.CausedBy != by || p.CausedByItsUser() != own {
			t.Fatalf("caused by %q: %+v, %v", by, p, err)
		}
	}
}
