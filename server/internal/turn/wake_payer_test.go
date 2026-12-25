package turn_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// payEnv is Alice's captain with two crew threads. Bob may write to the crew.
type payEnv struct {
	*noteEnv
	alice, bob string
	other      protocol.Thread
}

// openComputer is a computer that belongs to nobody: everybody may use the login on it.
type openComputer struct{ *db.DB }

func (openComputer) GetNode(_ context.Context, id string) (protocol.NodeInfo, error) {
	return protocol.NodeInfo{ID: id, Kind: "server"}, nil
}

func (e *payEnv) openServer() *turn.Coordinator {
	c := e.serverOn(openComputer{e.store})
	c.SetCrewWakeDebounce(time.Hour) // only the test delivers
	c.SetMergeWindow(time.Hour)
	return c
}

func newPayEnv(t *testing.T) *payEnv {
	e := &payEnv{noteEnv: &noteEnv{cutEnv: newCutEnv(t)}}
	person := func(name string) string {
		u, err := e.store.CreateUser(context.Background(), protocol.User{WorkspaceID: e.ws, Name: name, Email: name + "-" + uuid.NewString()[:8] + "@t.test", Role: "member"})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	e.alice, e.bob = person("alice"), person("bob")
	e.c = e.openServer()
	e.bot = e.owned(true)
	e.crew, e.other = e.owned(false), e.owned(false)
	return e
}

// owned is a thread of Alice's: her captain, or crew of it.
func (e *payEnv) owned(captain bool) protocol.Thread {
	e.t.Helper()
	th := e.thread(captain)
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE threads SET created_by_user_id = $2, captain_id = NULLIF($3, '') WHERE id = $1`, th.ID, e.alice, e.bot.ID); err != nil {
		e.t.Fatal(err)
	}
	th, err := e.store.GetThread(context.Background(), th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return th
}

// writes sends a person's message, and returns the turn it starts.
func (e *payEnv) writes(person string, to protocol.Thread, text string) string {
	e.t.Helper()
	if _, err := e.c.SendOrSteer(context.Background(), to.ID, turn.StartTurnInput{Message: text, UserID: person, CausedBy: person}); err != nil {
		e.t.Fatal(err)
	}
	return e.waitStarted()
}

func (e *payEnv) tells(person string, to, from protocol.Thread, text string, mode turn.TellMode) turn.SendResult {
	e.t.Helper()
	res, err := e.c.Tell(context.Background(), to.ID, turn.StartTurnInput{Message: text, UserID: person, AutoWake: true,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: from.ID}}, mode)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

// crewDone ends the turn of a crew thread and delivers what its captain hears.
func (e *payEnv) crewDone(crew protocol.Thread) {
	e.t.Helper()
	e.endTurn(e.c, crew.ID)
	e.c.FlushPendingCrewWakes()
}

// captainStays: no turn of the captain has started, not even after the window.
func (e *payEnv) captainStays(waiting int) {
	e.t.Helper()
	e.windowOver(e.c)
	e.noneStarted()
	if got := e.messages(e.bot.ID); len(got) != 0 {
		e.t.Fatalf("the captain ran %q", got)
	}
	if n := e.count(`read_at IS NULL`); n != waiting {
		e.t.Fatalf("%d wait, want %d", n, waiting)
	}
}

// aliceReads: Alice's next message brings these along, on her account.
func (e *payEnv) aliceReads(texts ...string) {
	e.t.Helper()
	id := e.writes(e.alice, e.bot, "from alice")
	e.reads(id, append([]string{"from alice"}, texts...)...)
	if tr, err := e.store.GetTurn(context.Background(), id); err != nil || tr.UserID != e.alice {
		e.t.Fatalf("the turn acts for %q, %v, want Alice", tr.UserID, err)
	}
}

// What Bob sets off in Alice's crew starts no turn of her captain. It is read with her next one.
func TestAnotherPersonsWorkDoesNotWakeTheCaptain(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		do    func(e *payEnv)
		waits int
		reads []string
	}{
		"his message to the crew, the end of the batch": {func(e *payEnv) {
			e.writes(e.bob, e.crew, "do this")
			e.crewDone(e.crew)
		}, 1, []string{"[completed]", turn.WaitedNote}},
		"a chain of two crew": {func(e *payEnv) {
			e.writes(e.bob, e.crew, "do this")
			e.tells(e.bob, e.other, e.crew, "please do it", turn.TellRoutine)
			e.waitStarted()
			e.finish <- struct{}{}
			e.finish <- struct{}{}
			for _, crew := range []protocol.Thread{e.crew, e.other} {
				if err := e.c.WaitThreadIdle(ctx, crew.ID); err != nil {
					e.t.Fatal(err)
				}
			}
			e.c.FlushPendingCrewWakes()
		}, 2, nil},
		"a failure": {func(e *payEnv) { e.endedFor(e.bob, "failed") }, 1, []string{"[failed]"}},
		"a question": {func(e *payEnv) {
			e.writes(e.bob, e.crew, "do this")
			th, err := e.store.GetThread(ctx, e.crew.ID)
			if err != nil {
				e.t.Fatal(err)
			}
			e.c.ReportCrewProgress(ctx, e.bot.ID, protocol.TurnRecord{ID: th.LastTurnID, ThreadID: e.crew.ID, TurnIndex: 1}, "question_requested")
			e.c.FlushPendingCrewWakes()
		}, 1, []string{"[question_requested]"}},
		"a tell":           {func(e *payEnv) { e.tells(e.bob, e.bot, e.crew, "msg-tell", turn.TellRoutine) }, 1, []string{"msg-tell"}},
		"--now and --done": {func(e *payEnv) { e.tells(e.bob, e.bot, e.crew, "msg-now", turn.TellNow) }, 1, []string{"msg-now"}},
		"a server wake": {func(e *payEnv) {
			if err := e.c.AutoWakeCaptain(ctx, e.bot.ID, "msg-flow", &protocol.MessageSource{Kind: protocol.MessageSourceFlow}, e.bob); err != nil {
				e.t.Fatal(err)
			}
		}, 1, []string{"msg-flow"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			tc.do(e)
			e.captainStays(tc.waits)
			if n := e.c.AutoWakes(e.bot.ID); n != 0 {
				t.Fatalf("%d wakes counted for what only waits", n)
			}
			e.aliceReads(tc.reads...)
			if n := e.count(`read_at IS NULL`); n != 0 {
				t.Fatalf("%d still wait", n)
			}
		})
	}
}

// endedFor saves how a crew turn that acted for person ended.
func (e *payEnv) endedFor(person, status string) {
	e.t.Helper()
	tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: e.crew.ID, UserID: person, UserMessage: "work", Status: protocol.TurnStatusCompleted})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.c.SaveCrewTurnEnd(context.Background(), tr, status); err != nil {
		e.t.Fatal(err)
	}
	e.c.FlushPendingCrewWakes()
}

// Alice's own crew wakes her captain as before. What Bob set off goes on waiting until she writes.
func TestTheOwnersCrewWakesAsBefore(t *testing.T) {
	e := newPayEnv(t)
	e.tells(e.bob, e.bot, e.crew, "msg-bob", turn.TellRoutine)
	e.captainStays(1)
	e.writes(e.alice, e.other, "do this")
	e.crewDone(e.other)
	id := e.waitStarted()
	e.reads(id, "[crew update]")
	if told := e.told(id); strings.Contains(told, "msg-bob") {
		t.Fatalf("a turn that started by itself was told %q", told)
	}
	if tr, err := e.store.GetTurn(context.Background(), id); err != nil || tr.UserID != e.alice || tr.Source.Report != protocol.CrewReportDone {
		t.Fatalf("turn = %+v, %v, want an update that ends the batch, for Alice", tr, err)
	}
	if n := e.c.AutoWakes(e.bot.ID); n != 1 {
		t.Fatalf("%d wakes counted, want 1", n)
	}
	e.endTurn(e.c, e.bot.ID)
	e.aliceReads("msg-bob")
}

// Both report in one batch: Alice's crew starts one turn, about hers. The other one waits until she writes.
func TestABatchOfTwoPeople(t *testing.T) {
	e := newPayEnv(t)
	e.writes(e.bob, e.crew, "do this")
	e.writes(e.alice, e.other, "do that")
	e.finish <- struct{}{}
	e.finish <- struct{}{}
	for _, crew := range []protocol.Thread{e.crew, e.other} {
		if err := e.c.WaitThreadIdle(context.Background(), crew.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.c.FlushPendingCrewWakes()
	id := e.waitStarted()
	e.reads(id, "- "+e.other.Code+" ")
	if told := e.told(id); strings.Contains(told, "- "+e.crew.Code+" ") {
		t.Fatalf("a turn that started by itself was told %q", told)
	}
	e.endTurn(e.c, e.bot.ID)
	e.windowOver(e.c)
	e.noneStarted()
	e.aliceReads("- " + e.crew.Code + " ")
}

// Bob's crew is still at work when Alice's last crew ends: her captain hears that her batch is over, because
// nothing else will wake it.
func TestAnotherPersonsCrewDoesNotKeepTheBatchOpen(t *testing.T) {
	e := newPayEnv(t)
	c, end := e.serverEndingByThread()
	c.SetStoreForTest(openComputer{e.store})
	c.SetCrewWakeDebounce(time.Hour)
	c.SetMergeWindow(time.Hour)
	e.c = c
	e.writes(e.bob, e.crew, "do this")
	e.writes(e.alice, e.other, "do that")
	end(e.other.ID)
	c.FlushPendingCrewWakes()
	e.waitStarted()
	if got := e.updates(e.bot.ID); len(got) != 1 || got[0].Source.Report != protocol.CrewReportDone {
		t.Fatalf("updates = %+v, want the end of the batch", got)
	}
}

// What waits survives a restart, the newest update about a crew takes the place of the one before it, and a turn
// that acts for Bob doesn't read what is for Alice.
func TestWhatWaitsForTheOwner(t *testing.T) {
	e := newPayEnv(t)
	e.endedFor(e.bob, "completed")
	e.endedFor(e.bob, "failed")
	e.captainStays(1)
	e.stop(e.c)
	e.c = e.openServer()
	id := e.writes(e.bob, e.bot, "from bob")
	if got := e.told(id); strings.Contains(got, "[crew update]") {
		t.Fatalf("Bob's turn was told %q", got)
	}
	e.endTurn(e.c, e.bot.ID)
	e.aliceReads("[failed]")
}

func TestWakeActsFor(t *testing.T) {
	e := newPayEnv(t)
	ctx := context.Background()
	chat := e.owned(false)
	chat.IntegrationBotID = e.bot.ID
	if _, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: chat.ID, UserID: e.bob, UserMessage: "hi", Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	room := e.bot
	room.CaptainKind, room.EditorUserIDs = protocol.CaptainKindWorkstream, []string{e.bob}
	old := e.bot
	old.CreatedByUserID = ""
	for name, tc := range map[string]struct {
		thread protocol.Thread
		by     string
		user   string
		starts bool
	}{
		"captain, nobody":                  {e.bot, "", e.alice, true},
		"captain, its owner":               {e.bot, e.alice, e.alice, true},
		"captain, another person":          {e.bot, e.bob, "", false},
		"captain without a stored owner":   {old, e.bob, "", true},
		"workstream, a member":             {room, e.bob, e.bob, true},
		"workstream, no member":            {room, "somebody", "", false},
		"chat, who wrote there":            {chat, e.bob, e.bob, true},
		"chat, the owner":                  {chat, e.alice, e.alice, true},
		"chat, somebody who never wrote":   {chat, "somebody", "", false},
		"crew thread, whoever sends to it": {e.crew, e.bob, e.bob, true},
	} {
		if user, starts, err := e.c.WakeActsFor(ctx, tc.thread, tc.by); err != nil || user != tc.user || starts != tc.starts {
			t.Errorf("%s: %q, %v, %v, want %q, %v", name, user, starts, err, tc.user, tc.starts)
		}
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET captain_kind = 'workstream' WHERE id = $1`, e.other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET is_captain = TRUE WHERE id = $1`, e.other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Tell(ctx, e.other.ID, turn.StartTurnInput{Message: "x", UserID: e.bob}, turn.TellNoReply); err != turn.ErrWorkstreamNotMember {
		t.Fatalf("a message to a workstream from outside: %v", err)
	}
	// A file would have to load in Alice's turn, and fail it when it can't.
	_, err := e.c.Tell(ctx, e.bot.ID, turn.StartTurnInput{Message: "x", UserID: e.bob, Attachments: []protocol.TurnAttachment{{Kind: "file", Name: "a", BlobID: "b"}}}, turn.TellRoutine)
	if err != turn.ErrWaitsWithoutFiles {
		t.Fatalf("a message with a file: %v", err)
	}
}

// crewTurn is a turn of the crew thread that acted for person.
func (e *payEnv) crewTurn(person string) protocol.TurnRecord {
	e.t.Helper()
	tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: e.crew.ID, UserID: person, UserMessage: "work", Status: protocol.TurnStatusCompleted})
	if err != nil {
		e.t.Fatal(err)
	}
	return tr
}

// An older server scheduled an update, or queued it, without looking at who set it off. The new one looks before it
// starts, and in a batch of both people Alice's part still wakes her captain.
func TestWakesOfAnOlderServer(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"scheduled", "queued"} {
		for name, people := range map[string][]string{"bob": {"bob"}, "alice": {"alice"}, "both": {"bob", "alice"}} {
			t.Run(how+", "+name, func(t *testing.T) {
				e := newPayEnv(t)
				src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Report: protocol.CrewReportRoutine}
				for _, who := range people {
					tr := e.crewTurn(map[string]string{"alice": e.alice, "bob": e.bob}[who])
					src.Items = append(src.Items, protocol.MessageSourceItem{ThreadID: e.crew.ID, Status: "completed", TurnID: tr.ID})
				}
				var err error
				if how == "scheduled" {
					_, err = e.store.PutNote(ctx, db.Note{ThreadID: e.bot.ID, WorkspaceID: e.ws, Message: "[crew update] old", Source: src, Wakes: true})
				} else {
					_, err = e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: e.bot.ID, Message: "[crew update] old", Source: src}, e.ws)
				}
				if err != nil {
					t.Fatal(err)
				}
				if name == "bob" {
					e.captainStays(1)
					if q := e.c.QueuedMessages(ctx, e.bot.ID); len(q) != 0 {
						t.Fatalf("still queued: %+v", q)
					}
					e.aliceReads("[crew update] old", turn.WaitedNote)
					return
				}
				e.windowOver(e.c)
				id := e.waitStarted()
				if tr, err := e.store.GetTurn(ctx, id); err != nil || tr.ThreadID != e.bot.ID || turn.TurnActingUser(e.bot, tr.UserID) != e.alice {
					t.Fatalf("turn = %+v, %v, want the captain on Alice's account", tr, err)
				}
			})
		}
	}
}

// A message of Bob's agent that an older server queued for the captain waits too, without its files.
func TestQueuedMessageOfAnotherPerson(t *testing.T) {
	e := newPayEnv(t)
	if _, err := e.store.EnqueueThreadMessage(context.Background(), protocol.QueuedMessage{ThreadID: e.bot.ID, SenderUserID: e.bob, Message: "msg-queued",
		Attachments: []protocol.TurnAttachment{{Kind: "file", Name: "a", BlobID: "b"}}, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}}, e.ws); err != nil {
		t.Fatal(err)
	}
	e.captainStays(1)
	e.aliceReads("msg-queued", "its files are not part of this message")
}

// The cap on wakes without a person gives up on wakes. What starts none waits for Alice as always.
func TestAnotherPersonsUpdateAtTheWakeCap(t *testing.T) {
	e := newPayEnv(t)
	for range 10 {
		e.c.CountAutoWake(e.bot.ID)
	}
	e.writes(e.alice, e.other, "still working")
	e.endedFor(e.bob, "failed")
	e.captainStays(1)
	e.aliceReads("[failed]")
}

// The updates of a crew arrive in any order. The one that waits is the newest by the order of the turns, and how a
// turn ended beats what happened on its way.
func TestALateUpdateDoesNotReplaceANewerOne(t *testing.T) {
	e := newPayEnv(t)
	ctx := context.Background()
	question := func(tr protocol.TurnRecord) {
		e.c.ReportCrewProgress(ctx, e.bot.ID, tr, "question_requested")
		e.c.FlushPendingCrewWakes()
	}
	first, second := e.crewTurn(e.bob), e.crewTurn(e.bob)
	question(first)
	e.captainStays(1)
	if err := e.c.SaveCrewTurnEnd(ctx, second, "failed"); err != nil {
		t.Fatal(err)
	}
	e.c.FlushPendingCrewWakes()
	question(first)
	question(second)
	e.captainStays(1)
	e.aliceReads("[failed]")
}
