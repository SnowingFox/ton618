package turn_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// noteEnv is an idle captain with a crew thread, and one more crew thread at work, so nothing ends the batch.
type noteEnv struct {
	*cutEnv
	c               *turn.Coordinator
	bot, crew, busy protocol.Thread
}

func newNoteEnv(t *testing.T) *noteEnv {
	e := &noteEnv{cutEnv: newCutEnv(t)}
	e.c = e.waitingServer()
	e.bot, e.crew = e.holdEnv.crew()
	e.busy = e.crewOf(e.bot)
	e.runTurn(e.c, e.busy.ID, "work")
	return e
}

func (e *noteEnv) waitingServer() *turn.Coordinator {
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour) // only the test delivers
	c.SetMergeWindow(time.Hour)
	return c
}

func (e *noteEnv) tell(to, from protocol.Thread, turnID, text string, mode turn.TellMode) turn.SendResult {
	e.t.Helper()
	res, err := e.c.Tell(context.Background(), to.ID, turn.StartTurnInput{Message: text, UserID: db.DefaultUserID, AutoWake: true, Source: &protocol.MessageSource{
		Kind: protocol.MessageSourceThread, ThreadID: from.ID, TurnID: turnID, Report: protocol.CrewReportRoutine, NoReply: mode == turn.TellNoReply}}, mode)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *noteEnv) crewEnds(status string) {
	e.t.Helper()
	e.holdEnv.ended(e.c, e.crew.ID, status)
	e.c.FlushPendingCrewWakes()
}

// windowOver lets the window of everything that waits end, and has these servers look.
func (e *noteEnv) windowOver(servers ...*turn.Coordinator) {
	e.t.Helper()
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE thread_notes SET due_at = clock_timestamp() WHERE due_at IS NOT NULL`); err != nil {
		e.t.Fatal(err)
	}
	for _, c := range servers {
		c.SweepQueues(context.Background())
	}
}

func (e *noteEnv) count(where string) (n int) {
	e.t.Helper()
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM thread_notes WHERE thread_id = ANY($1) AND `+where, []string{e.bot.ID, e.crew.ID}).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// reads checks that the agent of a turn got these texts, each once and in this order.
func (e *noteEnv) reads(turnID string, texts ...string) {
	e.t.Helper()
	prompt, at := e.told(turnID), -1
	for _, text := range texts {
		i := strings.Index(prompt, text)
		if i <= at || strings.Count(prompt, text) != 1 {
			e.t.Fatalf("the agent was told %q, want %q once each, in order", prompt, texts)
		}
		at = i
	}
	for until := time.Now().Add(5 * time.Second); e.count(`read_at IS NULL AND turn_id <> ''`) > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			e.t.Fatal("what the agent has is not marked as read")
		}
	}
}

func TestRoutineMessagesToACaptainBecomeOneTurn(t *testing.T) {
	e := newNoteEnv(t)
	if res := e.tell(e.bot, e.crew, "", "msg-one", turn.TellRoutine); res.Queued == nil || res.Queued.Waits != protocol.QueuedWaitsWindow {
		t.Fatalf("tell = %+v, want it to wait", res)
	}
	e.crewEnds("completed")
	e.tell(e.bot, e.busy, "", "msg-three", turn.TellRoutine)
	var ends int
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT COUNT(DISTINCT due_at) FROM thread_notes WHERE thread_id = $1`, e.bot.ID).Scan(&ends); err != nil || ends != 1 {
		t.Fatalf("%d ends of the window, %v, want the one of the first message", ends, err)
	}
	e.c.SweepQueues(context.Background())
	e.noneStarted()

	e.windowOver(e.c)
	id := e.waitStarted()
	e.reads(id, "msg-one", "[crew update]", "msg-three")
	if n := e.c.AutoWakes(e.bot.ID); n != 1 {
		t.Fatalf("%d wakes counted, want 1 for the turn", n)
	}
	blocks, err := e.store.ListBlocksForTurn(context.Background(), e.bot.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []protocol.MessageSourceKind
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindSteer && b.Source != nil {
			kinds = append(kinds, b.Source.Kind)
		}
	}
	if len(kinds) != 2 || kinds[0] != protocol.MessageSourceCrewUpdate || kinds[1] != protocol.MessageSourceThread {
		t.Fatalf("senders in the chat = %q", kinds)
	}
	if res := e.tell(e.bot, e.crew, "", "while it runs", turn.TellRoutine); res.Steer == nil {
		t.Fatalf("tell to a running captain = %+v, want it in the turn", res)
	}
	e.windowOver(e.c)
	e.noneStarted()
}

// These start a turn at once, and it takes what waits along.
func TestWhatNeverWaitsForOthers(t *testing.T) {
	for name, send := range map[string]func(e *noteEnv){
		"a person": func(e *noteEnv) {
			if _, err := e.c.SendOrSteer(context.Background(), e.bot.ID, turn.StartTurnInput{Message: "hello", UserID: db.DefaultUserID}); err != nil {
				e.t.Fatal(err)
			}
		},
		"now, done": func(e *noteEnv) { e.tell(e.bot, e.crew, "", "a leak", turn.TellNow) },
		"a failure": func(e *noteEnv) { e.crewEnds("failed") },
		"a question": func(e *noteEnv) {
			tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: e.crew.ID, UserMessage: "work", Status: protocol.TurnStatusCompleted})
			if err != nil {
				e.t.Fatal(err)
			}
			e.c.ReportCrewProgress(context.Background(), e.bot.ID, tr, "question_requested")
			e.c.FlushPendingCrewWakes()
		},
		"the end of a batch": func(e *noteEnv) {
			e.endTurn(e.c, e.busy.ID)
			e.c.FlushPendingCrewWakes()
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newNoteEnv(t)
			e.tell(e.bot, e.crew, "", "msg-waits", turn.TellRoutine)
			e.noneStarted()
			send(e)
			e.reads(e.waitStarted(), "msg-waits")
			e.windowOver(e.c)
			e.noneStarted()
		})
	}
}

// A crew that wrote to its captain and then ended that turn wakes it once. A one-way message is no such report.
func TestAMessageAndTheEndOfItsTurnAreOneEvent(t *testing.T) {
	for mode, wakes := range map[turn.TellMode]int{turn.TellRoutine: 1, turn.TellNoReply: 1} {
		e := newNoteEnv(t)
		tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: e.crew.ID, UserMessage: "work", Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		e.tell(e.bot, e.crew, tr.ID, "msg-told", mode)
		if err := e.c.SaveCrewTurnEnd(context.Background(), tr, "completed"); err != nil {
			t.Fatal(err)
		}
		e.c.FlushPendingCrewWakes()
		if all, due := e.count(`TRUE`), e.count(`due_at IS NOT NULL`); all != 2 || due != wakes {
			t.Fatalf("mode %d: %d wait and %d of them start a turn, want 2 and %d", mode, all, due, wakes)
		}
		if waits := e.count(`source->>'kind' = 'crew_update' AND due_at IS NOT NULL`); waits != int(mode)/int(turn.TellNoReply) {
			t.Fatalf("mode %d: the update starts a turn: %d", mode, waits)
		}
	}
}

func TestWaitingMessagesSurviveARestart(t *testing.T) {
	e := newNoteEnv(t)
	e.tell(e.bot, e.crew, "", "msg-one", turn.TellRoutine)
	e.crewEnds("completed")
	e.stop(e.c)
	a, b := e.waitingServer(), e.waitingServer()
	e.windowOver(a, b, a)
	e.reads(e.waitStarted(), "msg-one", "[crew update]")
	e.noneStarted()
	if got := e.messages(e.bot.ID); len(got) != 1 {
		t.Fatalf("captain turns = %q, want one", got)
	}
}

func TestOneWayMessage(t *testing.T) {
	e := newNoteEnv(t)
	ctx := context.Background()
	res := e.tell(e.crew, e.bot, "", "msg-live", turn.TellNoReply)
	if res.Queued == nil || res.Queued.Waits != protocol.QueuedWaitsNextTurn {
		t.Fatalf("one-way message = %+v, want it stored", res)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE thread_notes SET created_at = created_at - INTERVAL '3 days' WHERE thread_id = $1`, e.crew.ID); err != nil {
		t.Fatal(err)
	}
	e.windowOver(e.c)
	e.noneStarted()
	if found, waiting, _, err := e.store.FindNote(ctx, e.crew.ID, res.Queued.ID); err != nil || !found || !waiting {
		t.Fatalf("found %v, waiting %v, %v", found, waiting, err)
	}
	if _, err := e.c.SendOrSteer(ctx, e.crew.ID, turn.StartTurnInput{Message: "go on", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	id := e.waitStarted()
	e.reads(id, "go on", "msg-live")
	if _, waiting, by, err := e.store.FindNote(ctx, e.crew.ID, res.Queued.ID); err != nil || waiting || by != id {
		t.Fatalf("waiting %v, read by %q, %v, want %q", waiting, by, err, id)
	}
	if res := e.tell(e.crew, e.bot, "", "more", turn.TellNoReply); res.Steer == nil {
		t.Fatalf("one-way message to a running turn = %+v, want it in the turn", res)
	}
}

// A message belongs to one turn while that runs. It is free again when the turn ends without having read it, and
// nobody else's turn gets what a person's agent wrote.
func TestClaimsOfWaitingMessages(t *testing.T) {
	e := newNoteEnv(t)
	ctx := context.Background()
	e.tell(e.bot, e.crew, "", "from a person's agent", turn.TellRoutine)
	e.crewEnds("completed")
	first, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: e.bot.ID, UserMessage: "x", Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Another server has just started that turn, and it hasn't taken them yet.
	e.windowOver()
	if queued, _, err := e.store.QueueDueNote(ctx, e.bot.ID); err != nil || queued {
		t.Fatalf("queued %v, %v, want them left to the turn that starts", queued, err)
	}
	var taken []string
	take := func(turnID, user string, want int) {
		t.Helper()
		got, err := e.store.TakeNotes(ctx, e.bot.ID, turnID, user, nil, db.NoteChoice{})
		if err != nil || len(got) != want {
			t.Fatalf("%s took %d, %v, want %d", turnID, len(got), err, want)
		}
		taken = nil
		for _, n := range got {
			taken = append(taken, n.ID)
		}
	}
	take(first.ID, "somebody else", 0) // nor what the owner's own crew reports (TON-499)
	take(first.ID, db.DefaultUserID, 2)
	take("second", db.DefaultUserID, 0)
	if _, err := e.store.UpdateTurnStatus(ctx, first.ID, protocol.TurnStatusCancelled, "server_restarted", "", nil); err != nil {
		t.Fatal(err)
	}
	take("second", db.DefaultUserID, 2)
	if err := e.store.NotesRead(ctx, e.bot.ID, "second", taken); err != nil {
		t.Fatal(err)
	}
	take("third", db.DefaultUserID, 0)
}

// A turn that can't start doesn't take the messages with it: the next one reads them.
func TestWaitingMessageWhoseTurnCannotStart(t *testing.T) {
	e := newNoteEnv(t)
	ctx := context.Background()
	id := e.tell(e.bot, e.crew, "", "kept", turn.TellRoutine).Queued.ID
	e.windowOver()
	if queued, _, err := e.store.QueueDueNote(ctx, e.bot.ID); err != nil || !queued {
		t.Fatalf("queued %v, %v", queued, err)
	}
	if queued, _, err := e.store.QueueDueNote(ctx, e.bot.ID); err != nil || queued {
		t.Fatalf("queued twice: %v, %v", queued, err)
	}
	if rest, err := e.store.NoteAgain(ctx, e.bot.ID, []string{id, "other"}); err != nil || len(rest) != 1 || rest[0] != "other" {
		t.Fatalf("rest = %q, %v", rest, err)
	}
	if q := e.c.QueuedMessages(ctx, e.bot.ID); len(q) != 0 || e.count(`read_at IS NULL AND due_at IS NULL`) != 1 {
		t.Fatalf("queue = %+v, want the message to wait for the next turn", q)
	}
}

func TestMergeWindowSetting(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 90 * time.Second, "0": 0, "2m": 2 * time.Minute, "nonsense": 90 * time.Second, "-1s": 90 * time.Second, "1h": 90 * time.Second} {
		if got := turn.MergeWindow(func(string) string { return raw }); got != want {
			t.Errorf("%q = %s, want %s", raw, got, want)
		}
	}
}
