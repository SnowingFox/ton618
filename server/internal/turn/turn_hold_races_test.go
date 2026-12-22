package turn_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Two servers that don't know each other take one turn at a time from a thread's queue. A turn that a dead
// server left as running holds the queue until the start-up check, or the repair of a stuck thread.
func TestTwoServersOneThread(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	a, b := e.server(), e.server()
	th := e.thread(false)
	e.hold(a)
	e.keep(a, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID})
	e.keep(b, th.ID, turn.StartTurnInput{Message: "/compact", UserID: db.DefaultUserID})
	e.keep(a, th.ID, turn.StartTurnInput{Message: "last", UserID: db.DefaultUserID})
	if _, err := a.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	a.SweepQueues(ctx)
	first := e.waitStarted()
	b.SweepQueues(ctx)
	e.noneStarted()
	if q := b.QueuedMessages(ctx, th.ID); len(q) != 2 || b.IsTurnActive(th.ID) {
		t.Fatalf("queue while the first turn runs on the other server = %+v", q)
	}
	e.finish <- struct{}{}
	if err := a.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	b.SweepQueues(ctx)
	if second := e.waitStarted(); second == first {
		t.Fatal("the same turn started again")
	}

	// b dies with its turn: the row stays "running".
	if _, err := e.store.Pool().Exec(ctx, `UPDATE turns SET status = 'completed' WHERE thread_id = $1`, th.ID); err != nil {
		t.Fatal(err)
	}
	e.finish <- struct{}{}
	if err := b.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE turns SET status = 'running' WHERE thread_id = $1 AND user_message = '/compact'`, th.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdateThreadStatus(ctx, th.ID, protocol.ThreadStatusRunning); err != nil {
		t.Fatal(err)
	}
	a.SweepQueues(ctx)
	e.noneStarted()
	if err := a.ReconcileStaleRunningThread(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	a.SweepQueues(ctx)
	e.waitStarted()
	if got := e.messages(th.ID); !slices.Equal(got, []string{"first", "/compact", "last"}) {
		t.Fatalf("turns = %q", got)
	}
}

// All servers together start two threads per round.
func TestQueueStartsAreGradualAcrossServers(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	a, b := e.server(), e.server()
	e.hold(a)
	for range 6 {
		e.keep(a, e.thread(false).ID, turn.StartTurnInput{Message: "m", UserID: db.DefaultUserID})
	}
	if _, err := a.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `UPDATE queue_sweep SET at = '-infinity'`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, c := range []*turn.Coordinator{a, b, a, b} {
		wg.Go(func() { c.SweepQueuesAfter(ctx, time.Minute) })
	}
	wg.Wait()
	for range 2 {
		e.waitStarted()
	}
	e.noneStarted()
}

func (e *holdEnv) crew() (bot, crew protocol.Thread) {
	e.t.Helper()
	bot, crew = e.thread(true), e.thread(false)
	crew.CaptainID = bot.ID
	if _, err := e.store.UpdateThread(context.Background(), crew); err != nil {
		e.t.Fatal(err)
	}
	return bot, crew
}

func (e *holdEnv) oneCrewUpdate(threadID string) {
	e.t.Helper()
	q := e.server().QueuedMessages(context.Background(), threadID)
	if len(q) != 1 || q[0].Source == nil || q[0].Source.Kind != protocol.MessageSourceCrewUpdate {
		e.t.Fatalf("the captain's queue after the restart = %+v, want the update once", q)
	}
}

// "No turn is running" means that a clean stop loses nothing: here it comes while a finished crew turn
// is between its last snapshot and its captain.
func TestStopWhileACrewTurnFinishes(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour)
	bot, crew := e.crew()
	seen, cont := make(chan struct{}), make(chan struct{})
	var once, release sync.Once
	resume := func() { release.Do(func() { close(cont) }) }
	defer resume()
	c.SetOnThreadSnapshot(func(th protocol.Thread) {
		if th.ID == crew.ID && !c.IsTurnActive(th.ID) {
			once.Do(func() { close(seen); <-cont })
		}
	})
	if _, err := c.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.hold(c)
	e.finish <- struct{}{}
	<-seen
	if n := c.ActiveCount(); n != 1 {
		t.Fatalf("%d turns in this process while one is being finished", n)
	}
	timer := time.AfterFunc(200*time.Millisecond, resume)
	defer timer.Stop()
	e.stop(c)
	e.oneCrewUpdate(bot.ID)
}

// The same while the update is on its way: the stop waits for it.
func TestStopWhileACrewUpdateIsDelivered(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	c.SetCrewWakeDebounce(15 * time.Millisecond)
	bot, crew := e.crew()
	if _, err := c.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.hold(c)
	tx, err := e.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var latch sync.Once
	release := func() { latch.Do(func() { _ = tx.Rollback(ctx) }) }
	defer release()
	if _, err := tx.Exec(ctx, "SELECT id FROM threads WHERE id = $1 FOR UPDATE", bot.ID); err != nil {
		t.Fatal(err)
	}
	pid := int32(tx.Conn().PgConn().PID())
	e.finish <- struct{}{}
	for until := time.Now().Add(4 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var blocked bool
		if err := e.store.Pool().QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND $1 = ANY(pg_blocking_pids(pid)))", pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the delivery never reached the captain's thread")
		}
	}
	timer := time.AfterFunc(300*time.Millisecond, release)
	defer timer.Stop()
	e.stop(c)
	e.oneCrewUpdate(bot.ID)
}

// A server that dies hard, without a hold, right after a crew turn: the next one tells the captain.
func TestCrewUpdateSurvivesACrash(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	dead := e.server()
	dead.SetCrewWakeDebounce(time.Hour) // it never gets to deliver
	bot, crew := e.crew()
	if _, err := dead.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.finish <- struct{}{}
	if err := dead.WaitThreadIdle(ctx, crew.ID); err != nil {
		t.Fatal(err)
	}
	next := e.server()
	next.SetCrewWakeDebounce(time.Millisecond)
	next.SendLeftCrewUpdates(ctx)
	e.noneStarted() // it may still be on its way there
	if _, err := e.store.Pool().Exec(ctx, `UPDATE crew_updates SET taken_at = taken_at - INTERVAL '2 minutes' WHERE bot_id = $1`, bot.ID); err != nil {
		t.Fatal(err)
	}
	next.SendLeftCrewUpdates(ctx)
	e.waitStarted()
	if got := e.messages(bot.ID); len(got) != 1 || !strings.HasPrefix(got[0], "[crew update]") {
		t.Fatalf("captain turns = %q", got)
	}
	dead.FlushPendingCrewWakes() // the first server was only slow: no second one
	next.SendLeftCrewUpdates(ctx)
	e.noneStarted()
	if got := e.messages(bot.ID); len(got) != 1 {
		t.Fatalf("captain turns = %q, want one", got)
	}
}

// failingStore is a database where some calls fail.
type failingStore struct {
	*db.DB
	endFails, putFails, readFails atomic.Bool
	captain                       string
}

var errAway = errors.New("the database is away")

func (s *failingStore) UpdateTurnStatus(ctx context.Context, id string, st protocol.TurnStatus, code, msg string, ms *int64) (protocol.TurnRecord, error) {
	if s.endFails.Load() {
		return protocol.TurnRecord{}, errAway
	}
	return s.DB.UpdateTurnStatus(ctx, id, st, code, msg, ms)
}

func (s *failingStore) PutCrewUpdate(ctx context.Context, u db.CrewUpdate) (int64, error) {
	if s.putFails.Load() {
		return 0, errAway
	}
	return s.DB.PutCrewUpdate(ctx, u)
}

func (s *failingStore) GetThread(ctx context.Context, id string) (protocol.Thread, error) {
	if id == s.captain && s.readFails.Load() {
		return protocol.Thread{}, errAway
	}
	return s.DB.GetThread(ctx, id)
}

// While the end of a crew turn or its update can't be saved, the turn counts as running, and the hold is
// not ready. Later both are saved without a restart, and the captain hears of it once.
func TestTurnEndIsSavedLater(t *testing.T) {
	for name, fails := range map[string]func(*failingStore) *atomic.Bool{
		"the end":     func(s *failingStore) *atomic.Bool { return &s.endFails },
		"the update":  func(s *failingStore) *atomic.Bool { return &s.putFails },
		"the captain": func(s *failingStore) *atomic.Bool { return &s.readFails },
	} {
		t.Run(name, func(t *testing.T) {
			e := newHoldEnv(t)
			ctx := context.Background()
			bot, crew := e.crew()
			store := &failingStore{DB: e.store, captain: bot.ID}
			c := e.serverOn(store)
			c.SetCrewWakeDebounce(time.Hour)
			if _, err := c.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
				t.Fatal(err)
			}
			e.waitStarted()
			e.hold(c)
			down := fails(store)
			down.Store(true)
			e.finish <- struct{}{}
			if err := c.WaitThreadIdle(ctx, crew.ID); err != nil {
				t.Fatal(err)
			}
			c.RetryTurnEnds(ctx)
			if err := c.ReconcileStaleRunningThread(ctx, crew.ID); err != nil { // the fleet view must not end it either
				t.Fatal(err)
			}
			st, err := c.TurnHoldStatus(ctx)
			if unsaved := down != &store.endFails; err != nil || st.Ready || st.RunningTurns < 1 || (st.UnsavedUpdates == 1) != unsaved {
				t.Fatalf("status = %+v, %v, want the turn to count as running", st, err)
			}
			if st, err := e.store.TurnHoldStatus(ctx); err != nil || st.Ready {
				t.Fatalf("what a deploy script sees = %+v, %v", st, err)
			}
			down.Store(false)
			c.RetryTurnEnds(ctx)
			if turns, _ := e.store.ListTurns(ctx, crew.ID); len(turns) != 1 || turns[0].Status != protocol.TurnStatusCompleted {
				t.Fatalf("turns = %+v", turns)
			}
			if st, err := c.TurnHoldStatus(ctx); err != nil || st.UnsavedUpdates != 0 {
				t.Fatalf("status afterwards = %+v, %v", st, err)
			}
			e.stop(c)
			e.oneCrewUpdate(bot.ID)
		})
	}
}

// A server that stops anyway says which thread's update is lost.
func TestLostCrewUpdateIsLogged(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	bot, crew := e.crew()
	store := &failingStore{DB: e.store, captain: bot.ID}
	store.putFails.Store(true)
	c := e.serverOn(store)
	if _, err := c.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.finish <- struct{}{}
	if err := c.WaitThreadIdle(ctx, crew.ID); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	e.stop(c)
	if !strings.Contains(out.String(), "thread "+crew.ID+": LOST") {
		t.Fatalf("log = %q", out.String())
	}
}

// age makes a crew thread's stored updates old enough for another server to take over.
func (e *holdEnv) age(crewID string) {
	e.t.Helper()
	if tag, err := e.store.Pool().Exec(context.Background(), `UPDATE crew_updates SET taken_at = taken_at - INTERVAL '2 minutes' WHERE thread_id = $1`, crewID); err != nil || tag.RowsAffected() == 0 {
		e.t.Fatalf("age: %v, %v", tag, err)
	}
}

// delivered is the status of every crew thread in the captain's queue, in order.
func (e *holdEnv) delivered(c *turn.Coordinator, botID string) (out []string) {
	for _, m := range c.QueuedMessages(context.Background(), botID) {
		for _, item := range m.Source.Items {
			out = append(out, item.ThreadID+" "+item.Status)
		}
	}
	return out
}

// Two crew threads report. Another server takes over and delivers the first update before the first server
// delivers both: each arrives once.
func TestCrewUpdateOfABatchDeliveredElsewhere(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	a, b := e.server(), e.server()
	a.SetCrewWakeDebounce(time.Hour)
	b.SetCrewWakeDebounce(time.Hour)
	bot, first := e.crew()
	second := e.thread(false)
	second.CaptainID = bot.ID
	if _, err := e.store.UpdateThread(ctx, second); err != nil {
		t.Fatal(err)
	}
	for _, th := range []protocol.Thread{first, second} {
		if _, err := a.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
			t.Fatal(err)
		}
		e.waitStarted()
		e.finish <- struct{}{}
		if err := a.WaitThreadIdle(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.hold(a)
	e.age(first.ID)
	b.SendLeftCrewUpdates(ctx)
	b.FlushPendingCrewWakes()
	a.FlushPendingCrewWakes()
	if got, want := e.delivered(a, bot.ID), []string{first.ID + " completed", second.ID + " completed"}; !slices.Equal(got, want) {
		t.Fatalf("delivered %q, want %q", got, want)
	}
}

// An older update that is taken over never replaces a newer one, and one that is still on its way is not
// lost when the same server takes it over from itself.
func TestTakenOverUpdatesNeverReplaceNewerOnes(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour)
	bot, crew := e.crew()
	if _, err := e.store.PutCrewUpdate(ctx, db.CrewUpdate{ID: "old-" + crew.ID, BotID: bot.ID, ThreadID: crew.ID, Status: "failed", Summary: "before the restart"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	e.hold(c)
	e.finish <- struct{}{}
	if err := c.WaitThreadIdle(ctx, crew.ID); err != nil {
		t.Fatal(err)
	}
	e.age(crew.ID) // both: the old one and the one on its way
	c.SendLeftCrewUpdates(ctx)
	c.FlushPendingCrewWakes()
	if got, want := e.delivered(c, bot.ID), []string{crew.ID + " completed"}; !slices.Equal(got, want) {
		t.Fatalf("delivered %q, want %q", got, want)
	}
	var left int
	if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM crew_updates WHERE bot_id = $1`, bot.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d updates left, %v", left, err)
	}
}

// A message that is taken back while its turn starts changes nothing in the thread.
func TestWithdrawWhileTheQueueStarts(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	th := e.thread(false)
	e.hold(c)
	plan := true
	e.keep(c, th.ID, turn.StartTurnInput{Message: "take me back", UserID: db.DefaultUserID, PlanMode: &plan})
	id := c.QueuedMessages(ctx, th.ID)[0].ID
	if _, err := c.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	withdrawn := false
	c.SetQueuedSenderCheck(func(ctx context.Context, _ protocol.Thread, uid string) (err error) {
		withdrawn, err = c.WithdrawQueued(ctx, th.ID, id, uid)
		return err
	})
	c.SweepQueues(ctx)
	got, err := e.store.GetThread(ctx, th.ID)
	if err != nil || !withdrawn || len(e.messages(th.ID)) != 0 || got.PlanMode || got.Status != protocol.ThreadStatusIdle {
		t.Fatalf("withdrawn %v, turns %q, plan mode %v, status %s, %v", withdrawn, e.messages(th.ID), got.PlanMode, got.Status, err)
	}
}

// A hold that a deploy script sets in the database: the server notices it, tells viewers and reports it
// once, with who and why.
func TestServerNoticesAHoldFromTheDatabase(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	a, b := e.server(), e.server()
	a.SweepQueues(ctx)
	b.SweepQueues(ctx)
	var mu sync.Mutex
	var got []string
	for _, c := range []*turn.Coordinator{a, b} {
		c.SetOnTurnHoldChanged(func(ch db.TurnHoldChange) {
			mu.Lock()
			got = append(got, ch.Action+" "+ch.By+" "+ch.Reason)
			mu.Unlock()
		})
	}
	if _, err := e.store.Pool().Exec(ctx, `SELECT turn_hold_start('deploy script', 5, 'install 1.4.2')`); err != nil {
		t.Fatal(err)
	}
	a.SweepQueues(ctx)
	b.SweepQueues(ctx)
	a.SweepQueues(ctx)
	if _, err := e.store.Pool().Exec(ctx, `SELECT turn_hold_end('deploy script')`); err != nil {
		t.Fatal(err)
	}
	b.SweepQueues(ctx)
	a.SweepQueues(ctx)
	want := []string{"hold deploy script install 1.4.2", "resume deploy script install 1.4.2"}
	if !slices.Equal(got, want) {
		t.Fatalf("reported %q, want %q", got, want)
	}
}

// Another member's message that waits behind a running turn keeps the workstream's settings (no hold).
func TestQueuedMemberMessageKeepsTheThreadsSettings(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "first", UserID: "u-alice"}); err != nil || res.Turn == nil {
		t.Fatalf("first: %+v, %v", res, err)
	}
	e.waitStarted(t)
	before, _ := e.store.GetThread(ctx, wsThreadID)
	fast := !before.FastMode
	if res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "second", UserID: "u-bob", FastMode: &fast}); err != nil || res.Queued == nil || res.Queued.Held {
		t.Fatalf("second: %+v, %v", res, err)
	}
	for range 2 {
		e.release <- struct{}{}
	}
	e.waitStarted(t)
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}
	if after, _ := e.store.GetThread(ctx, wsThreadID); after.FastMode != before.FastMode {
		t.Fatal("a queued message changed the workstream's fast mode")
	}
}
