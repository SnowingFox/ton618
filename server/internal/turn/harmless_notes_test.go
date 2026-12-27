package turn_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// What comes along with a person's own message, and what that makes of it (TON-541).

var inTheApp = func(person string) protocol.Cause {
	return protocol.Cause{By: person, Via: protocol.SignInWeb, Directly: true}
}

func (e *payEnv) sends(in turn.StartTurnInput) turn.SendResult {
	e.t.Helper()
	res, err := e.c.SendOrSteer(context.Background(), e.bot.ID, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

// says is Alice's own message in the app. The turn that it starts goes on until endTurn.
func (e *payEnv) says(text string, intent protocol.TurnIntent) (turnID string) {
	e.t.Helper()
	e.sends(turn.StartTurnInput{Message: text, UserID: e.alice, Intent: intent}.CausedAs(inTheApp(e.alice)))
	return e.waitStarted()
}

func (e *payEnv) cause(turnID string) protocol.Cause {
	e.t.Helper()
	tr, err := e.store.GetTurn(context.Background(), turnID)
	if err != nil {
		e.t.Fatal(err)
	}
	return tr.Cause()
}

func (e *payEnv) puts(message string, cause protocol.Cause, change func(*db.Note)) {
	e.t.Helper()
	n := db.Note{ThreadID: e.bot.ID, WorkspaceID: e.ws, UserID: e.alice, Message: message, CausedBy: cause.By, CausedVia: cause.Via, CausedDirectly: cause.Directly,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID, NoOthers: true}}
	if change != nil {
		change(&n)
	}
	if _, err := e.store.PutNote(context.Background(), n); err != nil {
		e.t.Fatal(err)
	}
}

// staysBehind: two messages of Alice in a row, and neither turn reads any of these.
func (e *payEnv) staysBehind(texts ...string) {
	e.t.Helper()
	for _, message := range []string{"first message", "second message"} {
		id := e.says(message, "")
		for _, text := range texts {
			if told := e.told(id); strings.Contains(told, text) {
				e.t.Fatalf("%s: the agent was told %q, and %q has to wait", message, told, text)
			}
		}
		if got := e.cause(id); got != inTheApp(e.alice) {
			e.t.Fatalf("%s: caused by %+v, want it to stay her own", message, got)
		}
		e.endTurn(e.c, e.bot.ID)
	}
}

// readsNow: Alice presses Read now. A turn of its own reads these, and counts for no more than they do.
func (e *payEnv) readsNow(texts ...string) {
	e.t.Helper()
	e.readsNowAs(protocol.Cause{By: e.alice}, texts...)
}

func (e *payEnv) readsNowAs(want protocol.Cause, texts ...string) {
	e.t.Helper()
	id := e.says("Read what is waiting for you.", protocol.TurnIntentReadWaiting)
	e.reads(id, append([]string{"Read what is waiting for you."}, texts...)...)
	if got := e.cause(id); got != want {
		e.t.Fatalf("caused by %+v, want %+v", got, want)
	}
}

// Rule 1: what Alice's own crew reports, with a sign-in as good as hers now, and what the server wrote itself.
func TestHarmlessNotesLeaveAMessageItsSignIn(t *testing.T) {
	for name, needs := range map[string]bool{"any route": false, "a route that needs a person": true} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if needs {
				e.needsPerson()
			}
			e.puts("msg-hers", inTheApp(e.alice).Follows(), nil)
			e.puts("msg-server", protocol.Cause{}, func(n *db.Note) {
				n.Source = &protocol.MessageSource{Kind: protocol.MessageSourceOutcome, ServerText: protocol.ServerTextBudget}
			})
			id := e.says("from alice", "")
			e.reads(id, "from alice", "msg-hers", "msg-server")
			if got := e.cause(id); got != inTheApp(e.alice) {
				t.Fatalf("caused by %+v, want it to stay her own", got)
			}
		})
	}
}

// Rule 2: everything else. Where nothing needs a confirmed person it comes along and weakens the turn. Else it stays behind
// Alice's messages, however many she writes, until she reads it herself.
func TestWhatWeakensStaysBehindWhereAPersonIsNeeded(t *testing.T) {
	for note, put := range map[string]func(e *payEnv){
		"another person's update": func(e *payEnv) { e.puts("msg-x", protocol.Cause{}, func(n *db.Note) { n.ForOwner = true }) },
		"a weaker sign-in":        func(e *payEnv) { e.puts("msg-x", protocol.Cause{By: e.alice}, nil) },
		"a name that somebody else may have chosen": func(e *payEnv) {
			e.puts("msg-x", inTheApp(e.alice).Follows(), func(n *db.Note) { n.Source.NoOthers = false })
		},
		"text of outsiders": func(e *payEnv) {
			e.puts("msg-x", protocol.Cause{}, func(n *db.Note) { n.Source = &protocol.MessageSource{Kind: protocol.MessageSourcePullRequest} })
		},
		"a kind of the server that is new": func(e *payEnv) {
			e.puts("msg-x", protocol.Cause{}, func(n *db.Note) {
				n.Source = &protocol.MessageSource{Kind: "something_new", ServerText: "something_new"}
			})
		},
	} {
		for where, set := range map[string]func(e *payEnv){
			"":      func(*payEnv) {},
			"route": (*payEnv).needsPerson,
			"a host": func(e *payEnv) {
				e.c.SetHostNeedsPerson(func(_ context.Context, th protocol.Thread) bool { return th.ID == e.bot.ID })
			},
		} {
			t.Run(note+", needed by: "+where, func(t *testing.T) {
				e := newPayEnv(t)
				weaker := protocol.Cause{By: e.alice}
				if strings.HasPrefix(note, "a name") {
					weaker = inTheApp(e.alice).Follows() // her own crew's doing, but not her own message any more
				}
				set(e)
				put(e)
				e.puts("msg-hers", inTheApp(e.alice).Follows(), nil)
				if where == "" {
					id := e.says("from alice", "")
					e.reads(id, "from alice", "msg-x", "msg-hers")
					if got := e.cause(id); got != weaker {
						t.Fatalf("caused by %+v, want %+v", got, weaker)
					}
					e.endTurn(e.c, e.bot.ID)
					// The cause is a fact about one turn: the next message is her own again.
					if got := e.cause(e.says("and now", "")); got != inTheApp(e.alice) {
						t.Fatalf("the next turn: caused by %+v", got)
					}
					return
				}
				id := e.says("from alice", "")
				e.reads(id, "from alice", "msg-hers") // what is harmless comes along, past what waits
				if told := e.told(id); strings.Contains(told, "msg-x") {
					t.Fatalf("the agent was told %q", told)
				}
				e.endTurn(e.c, e.bot.ID)
				e.staysBehind("msg-x")
				e.readsNowAs(weaker, "msg-x")
				e.endTurn(e.c, e.bot.ID)
				if n := e.count(`read_at IS NULL`); n != 0 {
					t.Fatalf("%d still wait", n)
				}
			})
		}
	}
}

// A turn that runs has taken its notes already. Read now waits for its end, and then reads what waits.
func TestReadNowGetsATurnOfItsOwn(t *testing.T) {
	ctx := context.Background()
	e := newPayEnv(t)
	e.needsPerson()
	e.puts("msg-bob", protocol.Cause{By: e.bob, Via: protocol.SignInWeb}, func(n *db.Note) { n.ForOwner = true })
	first := e.says("from alice", "")
	if res := e.sends(turn.StartTurnInput{Message: "one more thing", UserID: e.alice}.CausedAs(inTheApp(e.alice))); res.Steer == nil {
		t.Fatalf("an ordinary message: %+v, want it in her turn", res)
	}
	res := e.sends(turn.StartTurnInput{Message: "Read what is waiting for you.", UserID: e.alice, Intent: protocol.TurnIntentReadWaiting}.CausedAs(inTheApp(e.alice)))
	if res.Queued == nil || res.Steer != nil {
		t.Fatalf("Read now: %+v, want it behind her turn", res)
	}
	e.endTurn(e.c, e.bot.ID)
	e.c.DrainThreadQueue(ctx, e.bot.ID)
	e.reads(e.waitStarted(), "Read what is waiting for you.", "msg-bob")
	if told := e.told(first); strings.Contains(told, "msg-bob") {
		t.Fatalf("her first turn was told %q", told)
	}
	if got := e.cause(first); got != inTheApp(e.alice) {
		t.Fatalf("her first turn: caused by %+v", got)
	}
}

// More waits than one turn reads. Read now begins with what the page offers, also behind fifty older notes that it doesn't
// offer: harmless ones, those that come along on any route, and those that start a turn of their own soon.
func TestReadNowBeginsWithWhatItOffers(t *testing.T) {
	for name, tc := range map[string]struct {
		needs bool
		older func(*db.Note)
		comes bool // the rest comes along with the next message
	}{
		"harmless ones, any route":                   {false, nil, true},
		"harmless ones, a route that needs a person": {true, nil, true},
		"with somebody's name, any route":            {false, func(n *db.Note) { n.Source.NoOthers = false }, true},
		"start a turn, a route that needs a person":  {true, func(n *db.Note) { n.Source.NoOthers, n.Wakes, n.Within = false, true, time.Hour }, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if tc.needs {
				e.needsPerson()
			}
			for i := range 50 {
				e.puts(fmt.Sprintf("msg-hers-%02d.", i), inTheApp(e.alice).Follows(), tc.older)
			}
			for _, his := range []string{"msg-bob-1.", "msg-bob-2."} {
				e.puts(his, protocol.Cause{}, func(n *db.Note) { n.ForOwner = true })
			}
			e.readsNow("msg-hers-00.", "msg-hers-47.", "msg-bob-1.", "msg-bob-2.")
			e.endTurn(e.c, e.bot.ID)
			if n := e.count(`read_at IS NULL`); n != 2 {
				t.Fatalf("%d wait, want the 2 that had no room", n)
			}
			if tc.comes {
				e.reads(e.says("and now", ""), "and now", "msg-hers-48.", "msg-hers-49.")
			}
		})
	}
}

// The server writes the title of the crew into what Alice's own crew reports. The report is harmless only while nobody else can
// have chosen it. The branch is in no report that waits: whoever works in the same folder can choose it.
func TestNamesOfOthersInAReport(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		set      string // SQL for the threads: $1 crew, $2 captain, $3 Bob
		mentions bool
		want     bool
	}{
		"only Alice":                       {`SELECT $1::text, $2::text, $3::text`, false, true},
		"Bob is an editor of the crew":     {`UPDATE threads SET editor_user_ids = ARRAY[$3] WHERE id = $1 AND $2 <> ''`, false, false},
		"Bob is an editor of the captain":  {`UPDATE threads SET editor_user_ids = ARRAY[$3] WHERE id = $2 AND $1 <> ''`, false, false},
		"Bob made the crew":                {`UPDATE threads SET created_by_user_id = $3 WHERE id = $1 AND $2 <> ''`, false, false},
		"the crew works for a chat":        {`UPDATE threads SET origin_thread_id = $2 WHERE id = $1 AND $3 <> ''`, false, false},
		"it mentions a thread by its name": {`SELECT $1::text, $2::text, $3::text`, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			if _, err := e.store.Pool().Exec(ctx, tc.set, e.crew.ID, e.bot.ID, e.bob); err != nil {
				t.Fatal(err)
			}
			if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET branch = 'bobs-words' WHERE id = $1`, e.crew.ID); err != nil {
				t.Fatal(err)
			}
			text := "[message from " + e.crew.Code + " \"the title\"]\nmsg-tell"
			if tc.mentions {
				text += " @thread:" + e.other.Code
			}
			res, err := e.c.Tell(ctx, e.bot.ID, turn.StartTurnInput{Message: text, UserID: e.alice, AutoWake: true,
				Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID, NoReply: true}}.CausedAs(inTheApp(e.alice).Follows()), turn.TellNoReply)
			if err != nil || res.Queued == nil {
				t.Fatalf("%+v, %v, want it to wait", res, err)
			}
			waits := 1
			if !tc.mentions {
				e.writes(e.alice, e.other, "still at work") // so the update of the crew is routine and waits
				tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: e.crew.ID, UserID: e.alice, CausedBy: e.alice, CausedVia: protocol.SignInWeb, UserMessage: "work", Status: protocol.TurnStatusCompleted})
				if err != nil {
					t.Fatal(err)
				}
				if err := e.c.SaveCrewTurnEnd(ctx, tr, "completed"); err != nil {
					t.Fatal(err)
				}
				e.c.FlushPendingCrewWakes()
				waits = 2
			}
			if n := e.count(`read_at IS NULL AND (source->>'noOthers' = 'true') IS ` + map[bool]string{true: "TRUE", false: "NOT TRUE"}[tc.want]); n != waits {
				t.Fatalf("%d of %d notes are marked as they should be", n, waits)
			}
			id := e.says("from alice", "")
			e.reads(id, "from alice", "msg-tell")
			if told := e.told(id); strings.Contains(told, "bobs-words") || strings.Contains(told, "[completed]") == tc.mentions {
				t.Fatalf("the agent was told %q", told)
			}
			if n := e.count(`source->'items'->0->>'branch' = 'bobs-words'`); n != waits-1 {
				t.Fatalf("%d reports have the branch for the page", n)
			}
			want := protocol.Cause{By: e.alice}
			if tc.want {
				want = inTheApp(e.alice)
			}
			if got := e.cause(id); got.By != want.By || got.Directly != want.Directly {
				t.Fatalf("caused by %+v, want %+v", got, want)
			}
		})
	}
}

// Read now fails before its agent starts, and what waited waits again. Retry reads it, but only when a person asks for that.
func TestRetryOfReadNow(t *testing.T) {
	ctx := context.Background()
	for name, directly := range map[string]bool{"Alice": true, "an agent of hers": false} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			e.needsPerson()
			e.puts("msg-bob", protocol.Cause{By: e.bob, Via: protocol.SignInWeb}, func(n *db.Note) { n.ForOwner = true })
			e.readsNow("msg-bob")
			e.endTurn(e.c, e.bot.ID)
			for _, q := range []string{`UPDATE thread_notes SET read_at = NULL, turn_id = '' WHERE thread_id = $1`,
				`UPDATE turns SET status = 'failed', error_code = '` + turn.ErrorCodeCheckoutFailed + `' WHERE thread_id = $1`} {
				if _, err := e.store.Pool().Exec(ctx, q, e.bot.ID); err != nil {
					t.Fatal(err)
				}
			}
			cause := inTheApp(e.alice)
			cause.Directly = directly
			if _, err := e.c.RetryCheckout(ctx, e.bot.ID, turn.StartTurnInput{UserID: e.alice}.CausedAs(cause)); err != nil {
				t.Fatal(err)
			}
			id := e.waitStarted()
			if told := e.told(id); strings.Contains(told, "msg-bob") != directly {
				t.Fatalf("the agent was told %q", told)
			}
		})
	}
}
