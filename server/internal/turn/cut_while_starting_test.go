package turn_test

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// cuttableServer is a server whose way to the database can be cut. e.store has its own way, which stays.
func (e *holdEnv) cuttableServer() (*turn.Coordinator, *testdb.Cuttable) {
	e.t.Helper()
	way := testdb.NewCuttable(e.t, testdb.DSN(e.t))
	store, err := db.Open(context.Background(), way.DSN)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(store.Close)
	c := e.serverOn(store)
	e.t.Cleanup(way.Back) // before the server stops
	return c, way
}

// ranOnce checks that the thread's turns are these messages, each once and completed, and that nothing waits.
func (e *holdEnv) ranOnce(c *turn.Coordinator, threadID string, messages ...string) {
	e.t.Helper()
	ctx := context.Background()
	for range messages {
		e.waitStarted()
		e.finish <- struct{}{}
		for deadline := time.Now().Add(5 * time.Second); c.IsTurnActive(threadID); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				e.t.Fatal("the turn did not end")
			}
		}
		c.DrainThreadQueue(ctx, threadID)
	}
	turns, err := e.store.ListTurns(ctx, threadID)
	if err != nil {
		e.t.Fatal(err)
	}
	if len(turns) != len(messages) {
		e.t.Fatalf("%d turns, want %d", len(turns), len(messages))
	}
	for i, tr := range turns {
		if tr.UserMessage != messages[i] || tr.Status != protocol.TurnStatusCompleted {
			e.t.Errorf("turn %d is %q and %s, want %q completed", i+1, tr.UserMessage, tr.Status, messages[i])
		}
	}
	if left, err := e.store.ListThreadQueuedMessages(ctx, threadID); err != nil || len(left) != 0 {
		e.t.Errorf("%d messages still wait, %v", len(left), err)
	}
}

// The connection breaks while a waiting message becomes a turn (TON-414). The database has stored the turn, so
// its agent runs, and the message behind it follows.
func TestAWaitingMessageRunsWhenItsStartIsCutDuringCommit(t *testing.T) {
	e := newHoldEnv(t)
	c, way := e.cuttableServer()
	ctx := context.Background()
	th := e.thread(false)
	e.hold(c)
	fast := true // other settings keep the two apart
	e.keep(c, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID})
	e.keep(c, th.ID, turn.StartTurnInput{Message: "second", UserID: db.DefaultUserID, FastMode: &fast})
	if _, err := e.store.EndTurnHold(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	cutDuringCommit(e, way, "turns", func() { c.DrainThreadQueue(ctx, th.ID) })
	e.ranOnce(c, th.ID, "first", "second")
}

// The same for a message that starts at once.
func TestAMessageRunsWhenItsStartIsCutDuringCommit(t *testing.T) {
	e := newHoldEnv(t)
	c, way := e.cuttableServer()
	th := e.thread(false)
	cutDuringCommit(e, way, "turns", func() {
		if res, err := c.SendOrSteer(context.Background(), th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID}); err != nil || res.Turn == nil {
			t.Errorf("send: %+v, %v", res, err)
		}
	})
	e.ranOnce(c, th.ID, "first")
}

// lostStart is a database whose answer to the start of a turn is lost once.
type lostStart struct {
	*db.DB
	stored bool
	lose   func()
	asked  func() // while the server finds out what became of the start
	once   sync.Once
}

func (s *lostStart) StartedTurn(ctx context.Context, threadID, turnID string) (protocol.TurnRecord, error) {
	if s.asked != nil {
		s.asked()
	}
	return s.DB.StartedTurn(ctx, threadID, turnID)
}

func (s *lostStart) StartThreadTurn(ctx context.Context, next protocol.TurnRecord, queued []string, settings *protocol.Thread) (rec protocol.TurnRecord, err error) {
	first := false
	s.once.Do(func() { first = true })
	if !first {
		return s.DB.StartThreadTurn(ctx, next, queued, settings)
	}
	if s.stored {
		if _, err := s.DB.StartThreadTurn(ctx, next, queued, settings); err != nil {
			return protocol.TurnRecord{}, err
		}
	}
	s.lose()
	return protocol.TurnRecord{}, fmt.Errorf("commit: %w: %w", db.ErrCommitUnknown, io.ErrUnexpectedEOF)
}

// Whoever sent the message leaves at that moment, for example by closing the page. The turn is stored, so it runs.
func TestAMessageRunsWhenItsSenderLeavesDuringCommit(t *testing.T) {
	e := newHoldEnv(t)
	ctx, leave := context.WithCancel(context.Background())
	c := e.serverOn(&lostStart{DB: e.store, stored: true, lose: leave})
	th := e.thread(false)
	if res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID}); err != nil || res.Turn == nil {
		t.Errorf("send: %+v, %v", res, err)
	}
	e.ranOnce(c, th.ID, "first")
	events, err := e.store.ListEventsAfterSeq(context.Background(), th.ID, 0, 10)
	if err != nil || len(events) == 0 || events[0].Type != "turn_started" {
		t.Errorf("the log does not begin with the start of the turn: %+v, %v", events, err)
	}
}

// The database has undone the start: the waiting message is still there and runs with the next try.
func TestAWaitingMessageStaysWhenItsStartWasUndone(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.serverOn(&lostStart{DB: e.store, lose: func() {}})
	th := e.thread(false)
	e.hold(c)
	e.keep(c, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID})
	if _, err := e.store.EndTurnHold(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	c.DrainThreadQueue(ctx, th.ID)
	e.noneStarted()
	if left, err := e.store.ListThreadQueuedMessages(ctx, th.ID); err != nil || len(left) != 1 {
		t.Fatalf("%d messages wait, want 1, %v", len(left), err)
	}
	c.DrainThreadQueue(ctx, th.ID)
	e.ranOnce(c, th.ID, "first")
}

// The server stops while it still can't find out: it stops in its time and says that the message did not start.
func TestAServerStopsWhileAStartIsNotKnown(t *testing.T) {
	e := newHoldEnv(t)
	way := testdb.NewCuttable(t, testdb.DSN(t))
	store, err := db.Open(context.Background(), way.DSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	cut := make(chan struct{})
	c := e.serverOn(&lostStart{DB: store, stored: true, lose: func() { way.Cut(); close(cut) }})
	th := e.thread(false)
	sent := make(chan error, 1)
	go func() {
		_, err := c.SendOrSteer(context.Background(), th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID})
		sent <- err
	}()
	<-cut
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c.Shutdown(ctx)
	select {
	case err := <-sent:
		if !db.Away(err) {
			t.Errorf("the sender hears %v", err)
		}
	case <-time.After(time.Second):
		t.Error("the sender still waits")
	}
	e.noneStarted()
}

// The page is loaded again as the database comes back, and the server looks for threads that are stuck. This one
// is not: its turn is stored, and the agent is about to start.
func TestAStartThatIsNotKnownYetIsNotTakenForStuck(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	store := &lostStart{DB: e.store, stored: true, lose: func() {}}
	c, th := e.serverOn(store), e.thread(false)
	store.asked = func() {
		if err := c.ReconcileStaleRunningThread(ctx, th.ID); err == nil {
			t.Error("the thread was taken for stuck")
		}
	}
	if _, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID}); err != nil {
		t.Errorf("send: %v", err)
	}
	e.ranOnce(c, th.ID, "first")
}

// Somebody presses Stop in that moment: no agent starts.
func TestStopWhileAStartIsNotKnown(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	store := &lostStart{DB: e.store, stored: true, lose: func() {}}
	c, th := e.serverOn(store), e.thread(false)
	store.asked = func() {
		if err := c.CancelTurn(ctx, th.ID); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}
	res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("send: %+v, %v", res, err)
	}
	e.noneStarted()
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.WaitThreadIdle(waitCtx, th.ID); err != nil {
		t.Fatal(err)
	}
	if tr, err := e.store.GetTurn(ctx, res.Turn.ID); err != nil || tr.Status != protocol.TurnStatusCancelled {
		t.Errorf("the turn is %s, %v", tr.Status, err)
	}
}
