package turn_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Messages that wait in a thread when it is archived (TON-645).

func fromThread(th protocol.Thread) *protocol.MessageSource {
	return &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: th.ID}
}

func (e *cutEnv) setArchived(th protocol.Thread, archived bool) {
	e.t.Helper()
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE threads SET archived = $2, status = CASE WHEN $2 THEN 'archived' ELSE 'idle' END, updated_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, th.ID, archived); err != nil {
		e.t.Fatal(err)
	}
}

// givenBack are the texts that wait as notes for a thread's next turn.
func (e *cutEnv) givenBack(th protocol.Thread) (out []string) {
	e.t.Helper()
	rows, err := e.store.Pool().Query(context.Background(), `SELECT message FROM thread_notes WHERE thread_id = $1 AND read_at IS NULL ORDER BY seq`, th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, text)
	}
	return out
}

func (e *cutEnv) gaveBackOnce(th protocol.Thread, texts ...string) {
	e.t.Helper()
	got := e.givenBack(th)
	if len(got) != len(texts) {
		e.t.Fatalf("the sender got %q, want %d notes", got, len(texts))
	}
	for i, text := range texts {
		if !strings.Contains(got[i], "> "+text) || !strings.Contains(got[i], db.ReasonThreadArchived) {
			e.t.Errorf("note %d = %q, want %q with the reason", i, got[i], text)
		}
	}
}

func TestAnArchivedThreadGivesItsMessagesBack(t *testing.T) {
	e := newCutEnv(t)
	c, ctx := e.server(), context.Background()
	th, sender := e.thread(false), e.thread(false)
	e.queue(th, "[message from TH-1 \"Lead\"]\nline one\nline two", fromThread(sender))
	e.queue(th, "from a person", nil)
	e.queue(th, "a reminder", &protocol.MessageSource{Kind: protocol.MessageSourceTimer})
	e.queue(th, "a comment", &protocol.MessageSource{Kind: protocol.MessageSourceIssueComment})
	e.queue(th, "news of crew", &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate})
	e.setArchived(th, true)

	if n := c.SettleArchived(ctx, th.ID); n != 3 {
		t.Errorf("%d messages were not delivered, want those of the thread, the person and the comment", n)
	}
	e.gaveBackOnce(sender, "line one\n> line two")
	if text := e.givenBack(sender)[0]; strings.Contains(text, "Lead") {
		t.Errorf("the note still has the line with its sender: %q", text)
	}
	if got := e.givenBack(th); len(got) != 1 || got[0] != "news of crew" {
		t.Errorf("kept for a later turn: %q", got)
	}
	q, err := e.store.ListThreadQueuedMessages(ctx, th.ID)
	if err != nil || len(q) != 1 || q[0].Message != "from a person" || q[0].StartError != db.ReasonThreadArchived {
		t.Fatalf("in the queue: %+v, %v, want the person's message with the reason", q, err)
	}

	// Again, by any server, changes nothing. Brought back, nothing of it runs.
	if n := c.SettleArchived(ctx, th.ID); n != 0 {
		t.Errorf("%d a second time", n)
	}
	e.setArchived(th, false)
	c.SweepQueues(ctx)
	e.noneStarted()
	e.gaveBackOnce(sender, "line one\n> line two")
}

// Nobody settled it: the server stopped in between, or it was archived by an older one.
func TestTheNextServerSettlesArchivedThreads(t *testing.T) {
	for name, hold := range map[string]bool{"as usual": false, "while turns are held": true} {
		t.Run(name, func(t *testing.T) {
			e := newCutEnv(t)
			ctx := context.Background()
			th, sender := e.thread(false), e.thread(false)
			first := e.server()
			e.queue(th, "msg", fromThread(sender))
			e.setArchived(th, true)
			e.stop(first)

			c := e.server()
			if hold {
				e.hold(c)
			}
			c.SweepQueues(ctx)
			c.SweepQueues(ctx)
			e.noneStarted()
			e.gaveBackOnce(sender, "msg")
			if left := e.waiting(th.ID); len(left) != 0 {
				t.Errorf("still waiting: %q", left)
			}
		})
	}
}

// Brought back before anybody settled it: the thread reads its messages as if nothing had happened.
func TestAThreadBroughtBackInTimeKeepsItsMessages(t *testing.T) {
	e := newCutEnv(t)
	c, ctx := e.server(), context.Background()
	th, sender := e.thread(false), e.thread(false)
	e.queue(th, "msg", fromThread(sender))
	e.setArchived(th, true)
	e.setArchived(th, false)
	if n := c.SettleArchived(ctx, th.ID); n != 0 {
		t.Errorf("%d given back", n)
	}
	c.SweepQueues(ctx)
	e.ranOnce(c, th.ID, "msg")
	if got := e.givenBack(sender); len(got) != 0 {
		t.Errorf("delivered and given back: %q", got)
	}
}

// Two servers, a turn that starts and the archive at the same time: each message is delivered or comes back, never both.
func TestNoMessageIsDeliveredAndGivenBack(t *testing.T) {
	e := newCutEnv(t)
	a, b, ctx := e.server(), e.server(), context.Background()
	delivered := 0
	for i := range 40 {
		th, sender := e.thread(false), e.thread(false)
		e.queue(th, "msg", fromThread(sender))
		var wg sync.WaitGroup
		wg.Go(func() {
			time.Sleep(time.Duration(i%8) * time.Millisecond)
			e.setArchived(th, true)
			a.SettleArchived(ctx, th.ID)
		})
		wg.Go(func() { a.DrainThreadQueue(ctx, th.ID) })
		wg.Go(func() { b.DrainThreadQueue(ctx, th.ID) })
		wg.Go(func() { b.SettleArchived(ctx, th.ID) })
		wg.Wait()
		a.SettleArchived(ctx, th.ID)
		ran, back, left := len(e.messages(th.ID)), len(e.givenBack(sender)), len(e.waiting(th.ID))
		if ran+back != 1 || left != 0 {
			t.Fatalf("round %d: %d turns, %d given back, %d waiting", i, ran, back, left)
		}
		if delivered += ran; ran == 1 {
			e.waitStarted()
			e.finish <- struct{}{}
			if err := a.WaitReported(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			if err := b.WaitReported(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("%d of 40 were delivered, the others came back", delivered)
}

// A message that an idle captain would have read with others comes back too. A one-way message stays for its next turn.
func TestAnArchivedCaptainGivesBackWhatWaitsForOthers(t *testing.T) {
	e := newNoteEnv(t)
	ctx := context.Background()
	e.tell(e.bot, e.crew, "", "msg-question", turn.TellRoutine)
	e.tell(e.bot, e.crew, "", "msg-one-way", turn.TellNoReply)
	e.setArchived(e.bot, true)
	e.windowOver(e.c)
	e.noneStarted()
	e.gaveBackOnce(e.crew, "msg-question")
	if got := e.givenBack(e.bot); len(got) != 1 || !strings.Contains(got[0], "msg-one-way") {
		t.Errorf("the captain keeps %q", got)
	}
	// Its sender reads the note with its next turn, and it starts none.
	e.c.SweepQueues(ctx)
	e.noneStarted()
	if _, err := e.c.SendOrSteer(ctx, e.crew.ID, turn.StartTurnInput{Message: "go on", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.reads(e.waitStarted(), "go on", "msg-question")
}

// In a captain that another person had write, the note waits for a message of its owner (TON-499).
func TestAMessageOfAnotherPersonComesBackForTheOwner(t *testing.T) {
	e := newPayEnv(t)
	ctx := context.Background()
	for _, person := range []string{e.bob, e.alice} {
		if _, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: e.crew.ID, SenderUserID: person, CausedBy: person, Message: "by " + person, Source: fromThread(e.bot)}, e.ws); err != nil {
			t.Fatal(err)
		}
	}
	e.setArchived(e.crew, true)
	if n := e.c.SettleArchived(ctx, e.crew.ID); n != 2 {
		t.Fatalf("%d given back", n)
	}
	for person, forOwner := range map[string]bool{e.bob: true, e.alice: false} {
		var user string
		var waits bool
		if err := e.store.Pool().QueryRow(ctx, `SELECT user_id, for_owner FROM thread_notes WHERE thread_id = $1 AND caused_by = $2`, e.bot.ID, person).Scan(&user, &waits); err != nil {
			t.Fatal(err)
		}
		if user != e.alice || waits != forOwner {
			t.Errorf("by %s: read by %s, waits for the owner %v", person, user, waits)
		}
	}
}

// A server read the queue just before the thread was archived: its start takes nothing any more, before and after the messages
// were settled, and also once the thread is back.
func TestNoTurnStartsWithAMessageOfAnArchivedThread(t *testing.T) {
	e := newCutEnv(t)
	ctx := context.Background()
	th := e.thread(false)
	e.queue(th, "msg", nil)
	run, err := e.store.NextQueuedRun(ctx, th.ID)
	if err != nil || len(run) != 1 {
		t.Fatalf("%+v, %v", run, err)
	}
	refused := func(when string) {
		t.Helper()
		_, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "msg", Status: protocol.TurnStatusRunning}, []string{run[0].ID}, nil)
		if !errors.Is(err, db.ErrQueuedMessageGone) || len(e.messages(th.ID)) != 0 {
			t.Fatalf("%s: %v, turns %q", when, err, e.messages(th.ID))
		}
	}
	e.setArchived(th, true)
	refused("archived")
	if _, err := e.store.SettleArchivedQueue(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	refused("settled")
	e.setArchived(th, false)
	refused("brought back")
}

// Whoever archives the thread settles it and hears the number: the sweeper of any server leaves them the time.
func TestTheSweeperLeavesAFreshArchiveAlone(t *testing.T) {
	e := newCutEnv(t)
	c, ctx := e.server(), context.Background()
	th, sender := e.thread(false), e.thread(false)
	e.queue(th, "msg", fromThread(sender))
	e.setArchived(th, true)
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET updated_at = NOW() WHERE id = $1`, th.ID); err != nil {
		t.Fatal(err)
	}
	c.SweepQueues(ctx)
	if n := c.SettleArchived(ctx, th.ID); n != 1 {
		t.Errorf("whoever archived it hears of %d messages, want 1", n)
	}
	e.gaveBackOnce(sender, "msg")
}

// A chat with several waiting messages hears once that they were not read.
func TestAChatIsAnsweredOnce(t *testing.T) {
	e := newCutEnv(t)
	c := e.server()
	th := e.thread(false)
	for _, m := range [][2]string{{"one", "om_1"}, {"one", "om_2"}, {"two", "om_3"}, {"one", "om_4"}} {
		e.queue(th, m[1], &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: m[0], ExternalMessageID: m[1]})
	}
	told := make(chan []*protocol.MessageSource, 2)
	c.SetOnMessagesDropped(func(_ protocol.Thread, sources []*protocol.MessageSource, failure bool, reason string) {
		if !failure || reason != db.ReasonThreadArchived {
			t.Errorf("failure %v, %q", failure, reason)
		}
		told <- sources
	})
	e.setArchived(th, true)
	if n := c.SettleArchived(context.Background(), th.ID); n != 4 {
		t.Errorf("%d messages, want 4", n)
	}
	got := <-told
	if len(got) != 2 || got[0].ConversationID != "two" || got[1].ExternalMessageID != "om_4" || strings.Join(got[1].MergedMessageIDs, " ") != "om_1 om_2" {
		t.Errorf("told %+v", got)
	}
}

// What a thread sent and believes to be read comes back as well: a job that could not start, and a message that a turn did
// not read before it ended. They come back without the line that said why they waited.
func TestMessagesThatWerePutAsideComeBack(t *testing.T) {
	e := newCutEnv(t)
	c, ctx := e.server(), context.Background()
	th, sender := e.thread(false), e.thread(false)
	e.queue(th, "msg-job", fromThread(sender))
	run, err := e.store.NextQueuedRun(ctx, th.ID)
	if err != nil || len(run) != 1 {
		t.Fatalf("%+v, %v", run, err)
	}
	run[0].Message += "\n" + turn.NotStartedNote
	if err := e.store.PutAside(ctx, th.ID, run, db.DefaultUserID, false); err != nil {
		t.Fatal(err)
	}
	tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.PutNoteOfTurn(ctx, "note-"+tr.ID, tr.ID, db.Note{ThreadID: th.ID, WorkspaceID: e.ws, UserID: db.DefaultUserID, Message: "msg-unread", Source: fromThread(sender)}); err != nil {
		t.Fatal(err)
	}
	e.setArchived(th, true)
	if n := c.SettleArchived(ctx, th.ID); n != 1 {
		t.Errorf("%d messages, want the job: the turn can still read the other one", n)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE turns SET status = 'cancelled' WHERE id = $1`, tr.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.store.GiveNotesBack(ctx, th.ID, tr.ID, false); err != nil {
		t.Fatal(err)
	}
	c.SweepQueues(ctx)
	e.gaveBackOnce(sender, "msg-job", "msg-unread")
	if text := e.givenBack(sender)[0]; strings.Contains(text, "[ton618:") {
		t.Errorf("it says why it waited there: %q", text)
	}
	// What came back to a thread that is archived too stays there.
	e.setArchived(sender, true)
	c.SweepQueues(ctx)
	e.gaveBackOnce(sender, "msg-job", "msg-unread")
	if got := e.givenBack(th); len(got) != 0 {
		t.Errorf("sent back again: %q", got)
	}
}

// A message that waited for the owner of an archived captain, because Bob set it off, waits for the owner at its sender too.
func TestWhatWaitedForAnOwnerStillDoes(t *testing.T) {
	e := newPayEnv(t)
	ctx := context.Background()
	asker := e.owned(true)
	if _, err := e.c.Tell(ctx, e.bot.ID, turn.StartTurnInput{Message: "msg-bob", UserID: e.bob, CausedBy: e.bob, AutoWake: true, Source: fromThread(asker)}, turn.TellRoutine); err != nil {
		t.Fatal(err)
	}
	e.setArchived(e.bot, true)
	if n := e.c.SettleArchived(ctx, e.bot.ID); n != 1 {
		t.Fatalf("%d messages", n)
	}
	var user, text string
	var waits bool
	if err := e.store.Pool().QueryRow(ctx, `SELECT user_id, for_owner, message FROM thread_notes WHERE thread_id = $1`, asker.ID).Scan(&user, &waits, &text); err != nil {
		t.Fatal(err)
	}
	if user != e.alice || !waits || !strings.Contains(text, "> msg-bob") || strings.Contains(text, turn.WaitedNote) {
		t.Errorf("read by %s, waits for the owner %v: %q", user, waits, text)
	}
}

// A chat whose message waited for months is not answered any more.
func TestAnOldChatIsNotAnswered(t *testing.T) {
	e := newCutEnv(t)
	c, ctx := e.server(), context.Background()
	th := e.thread(false)
	for _, id := range []string{"old", "new"} {
		e.queue(th, id, &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: id, ExternalMessageID: id})
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE thread_queued_messages SET created_at = NOW() - INTERVAL '120 days' WHERE thread_id = $1 AND message = 'old'`, th.ID); err != nil {
		t.Fatal(err)
	}
	told := make(chan string, 4)
	c.SetOnMessagesDropped(func(_ protocol.Thread, sources []*protocol.MessageSource, answer bool, _ string) {
		for _, s := range sources {
			told <- fmt.Sprintf("%s %v", s.ConversationID, answer)
		}
	})
	e.setArchived(th, true)
	c.SettleArchived(ctx, th.ID)
	if a, b := <-told, <-told; a != "old false" || b != "new true" {
		t.Errorf("told %q, %q", a, b)
	}
}

// A message that comes back keeps who caused it and how they were signed in, and it is never their own message any more. The
// turn that reads it counts for no more than that (TON-528). Nobody known stays nobody known.
func TestAReturnedMessageKeepsItsCause(t *testing.T) {
	for name, tc := range map[string]struct {
		cause func(alice string) protocol.Cause
		via   protocol.SignIn // of Alice's turn in the app after it has read the message
	}{
		"Alice, in the app": {inTheApp, protocol.SignInWeb},
		"Alice, in a chat":  {func(alice string) protocol.Cause { return protocol.Cause{By: alice, Via: protocol.SignInChat} }, protocol.SignInChat},
		"nobody known":      {func(string) protocol.Cause { return protocol.Cause{} }, protocol.SignInUnknown},
	} {
		for _, where := range []string{"the queue", "a note"} {
			t.Run(name+", from "+where, func(t *testing.T) {
				e := newPayEnv(t)
				ctx := context.Background()
				cause := tc.cause(e.alice)
				var err error
				if where == "the queue" {
					_, err = e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: e.crew.ID, SenderUserID: e.alice, Message: "msg-back", Source: fromThread(e.bot),
						CausedBy: cause.By, CausedVia: cause.Via, CausedDirectly: cause.Directly}, e.ws)
				} else {
					_, err = e.store.PutNote(ctx, db.Note{ThreadID: e.crew.ID, WorkspaceID: e.ws, UserID: e.alice, Message: "msg-back", Source: fromThread(e.bot),
						CausedBy: cause.By, CausedVia: cause.Via, CausedDirectly: cause.Directly})
				}
				if err != nil {
					t.Fatal(err)
				}
				e.setArchived(e.crew, true)
				if n := e.c.SettleArchived(ctx, e.crew.ID); n != 1 {
					t.Fatalf("%d messages came back", n)
				}
				var got protocol.Cause
				if err := e.store.Pool().QueryRow(ctx, `SELECT caused_by, caused_via, caused_directly FROM thread_notes WHERE thread_id = $1`, e.bot.ID).Scan(&got.By, &got.Via, &got.Directly); err != nil {
					t.Fatal(err)
				}
				if want := cause.Follows(); got != want {
					t.Errorf("it came back with %+v, want %+v", got, want)
				}

				// A turn that starts by itself reads only what has its own cause.
				wake := turn.StartTurnInput{Message: "a reminder", UserID: e.alice, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceTimer}}
				e.sends(wake.CausedAs(inTheApp(e.alice).Follows()))
				id := e.waitStarted()
				if read := strings.Contains(e.told(id), "msg-back"); read != (cause.By != "") {
					t.Errorf("a turn that Alice caused has read it: %v", read)
				}
				if cause.By == "" { // it still waits, for her own message
					e.endTurn(e.c, e.bot.ID)
					id = e.says("from alice", "")
					e.reads(id, "from alice", "msg-back")
				}
				if got, want := e.cause(id), (protocol.Cause{By: e.alice, Via: tc.via}); got != want {
					t.Errorf("the turn that read it was caused by %+v, want %+v", got, want)
				}
			})
		}
	}
}
