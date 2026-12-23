package turn_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/testdb"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// sayingRunner is an agent that says what the test tells it to say.
type sayingRunner struct {
	harness.Runner
	callbacks chan harness.Callbacks
}

func (r sayingRunner) StartTurn(ctx context.Context, tgt target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	r.callbacks <- cb
	return r.Runner.StartTurn(ctx, tgt, req, cb)
}

// awayEnv is a server whose way to the database can be cut. e.store has its own way, which stays.
type awayEnv struct {
	*holdEnv
	way   *testdb.Cuttable
	c     *turn.Coordinator
	th    protocol.Thread
	turn  protocol.TurnRecord
	agent harness.Callbacks
	said  int
}

func newAwayEnv(t *testing.T, wrap ...func(*db.DB) turn.Store) *awayEnv {
	e := &awayEnv{holdEnv: newHoldEnv(t), way: testdb.NewCuttable(t, testdb.DSN(t))}
	store, err := db.Open(context.Background(), e.way.DSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	callbacks := make(chan harness.Callbacks, 1)
	e.wrap = func(r harness.Runner) harness.Runner { return sayingRunner{r, callbacks} }
	var on turn.Store = store
	for _, w := range wrap {
		on = w(store)
	}
	e.th, e.c = e.thread(false), e.serverOn(on)
	t.Cleanup(e.way.Back) // before the server stops
	res, err := e.c.SendOrSteer(context.Background(), e.th.ID, turn.StartTurnInput{Message: "count", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("start: %+v, %v", res, err)
	}
	e.turn, e.agent = *res.Turn, <-callbacks
	e.waitStarted()
	return e
}

// say lets the agent write n words, a tool call after every third one.
func (e *awayEnv) say(n int) {
	for range n {
		e.agent.OnEvent(protocol.StreamEvent{Type: "text_delta", Delta: fmt.Sprintf("w%d ", e.said)})
		if e.said++; e.said%3 == 0 {
			call := fmt.Sprintf("call-%d", e.said)
			e.agent.OnEvent(protocol.StreamEvent{Type: "tool_call_started", CallID: call, ToolName: "Bash", Input: map[string]any{"command": "true"}})
			e.agent.OnEvent(protocol.StreamEvent{Type: "tool_call_completed", CallID: call, ToolName: "Bash", Status: string(protocol.ToolCallCompleted)})
		}
	}
}

// waitEnded waits until the server has let go of the turn: its end is stored before its last event.
func (e *awayEnv) waitEnded() protocol.TurnRecord {
	e.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		tr, err := e.store.GetTurn(context.Background(), e.turn.ID)
		if err != nil {
			e.t.Fatal(err)
		}
		if tr.Status != protocol.TurnStatusRunning && tr.Status != protocol.TurnStatusQueued && !e.c.IsTurnActive(e.th.ID) {
			return tr
		}
		if time.Now().After(deadline) {
			e.t.Fatal("the turn did not end")
		}
	}
}

// nothingMissing checks the log and the transcript: every word once and in order, no number left out.
func (e *awayEnv) nothingMissing() {
	e.t.Helper()
	ctx := context.Background()
	var want, logged, shown strings.Builder
	for i := range e.said {
		fmt.Fprintf(&want, "w%d ", i)
	}
	events, err := e.store.ListEventsAfterSeq(ctx, e.th.ID, 0, 2000)
	if err != nil {
		e.t.Fatal(err)
	}
	last := ""
	for i, rec := range events {
		if rec.Seq != int64(i+1) {
			e.t.Errorf("event %d has number %d", i+1, rec.Seq)
		}
		if rec.Type == "text_delta" {
			logged.WriteString(rec.Event.Delta)
		}
		last = rec.Type
	}
	blocks, err := e.store.ListBlocks(ctx, e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	tools := 0
	for _, b := range blocks {
		switch b.Kind {
		case protocol.BlockKindText:
			shown.WriteString(b.Content)
		case protocol.BlockKindToolCall:
			tools++
		}
	}
	if logged.String() != want.String() {
		e.t.Errorf("the log has  %q\nwant %q", logged.String(), want.String())
	}
	if shown.String() != want.String() || tools != e.said/3 {
		e.t.Errorf("the chat shows %q and %d tools\nwant %q and %d", shown.String(), tools, want.String(), e.said/3)
	}
	if last != "turn_completed" {
		e.t.Errorf("the last event is %q", last)
	}
}

// Only the database is away while an agent works on.
func TestWhatAnAgentWritesWhileTheDatabaseIsAwayIsKept(t *testing.T) {
	e := newAwayEnv(t)
	e.say(4)
	e.way.Cut()
	e.say(7)
	e.way.Back()
	e.say(4)
	e.finish <- struct{}{}
	if tr := e.waitEnded(); tr.Status != protocol.TurnStatusCompleted {
		t.Errorf("the turn is %s", tr.Status)
	}
	e.nothingMissing()
}

// The agent is done before the database is back: the end of the turn waits for what came before it.
func TestATurnThatEndsWhileTheDatabaseIsAwayIsKept(t *testing.T) {
	e := newAwayEnv(t)
	e.say(2)
	e.way.Cut()
	e.say(7)
	e.finish <- struct{}{}
	time.Sleep(700 * time.Millisecond) // longer than the tries to store an end
	e.way.Back()
	if tr := e.waitEnded(); tr.Status != protocol.TurnStatusCompleted {
		t.Errorf("the turn is %s", tr.Status)
	}
	e.nothingMissing()
}

// An agent that writes more than fits waits until the database is back. Nothing is thrown away.
func TestTheAgentWaitsWhenTooMuchIsHeld(t *testing.T) {
	t.Cleanup(turn.SetMaxHeldBytes(600))
	e := newAwayEnv(t)
	e.say(1)
	e.way.Cut()
	done := make(chan struct{})
	go func() { defer close(done); e.say(60) }()
	select {
	case <-done:
		t.Error("the agent did not wait")
	case <-time.After(400 * time.Millisecond):
	}
	e.way.Back()
	<-done
	e.finish <- struct{}{}
	e.waitEnded()
	e.nothingMissing()
}

// lostAnswers stores every event, and for each second one the connection breaks before the answer comes.
type lostAnswers struct {
	*db.DB
	n int // the turn's own order guards it
}

func (s *lostAnswers) AppendEventAt(ctx context.Context, threadID, turnID, typ string, payload any, at time.Time) (protocol.ThreadEventRecord, error) {
	rec, err := s.DB.AppendEventAt(ctx, threadID, turnID, typ, payload, at)
	if s.n++; err == nil && s.n%2 == 0 {
		return protocol.ThreadEventRecord{}, io.ErrUnexpectedEOF
	}
	return rec, err
}

func TestAnEventWhoseAnswerWasLostIsNotStoredTwice(t *testing.T) {
	e := newAwayEnv(t, func(store *db.DB) turn.Store { return &lostAnswers{DB: store} })
	e.say(7)
	e.finish <- struct{}{}
	e.waitEnded()
	e.nothingMissing()
}

// cutDuringCommit cuts the way to the database while it commits what do writes into table. The commit goes
// through only when the second try waits for it.
func (e *awayEnv) cutDuringCommit(table string, do func()) {
	cutDuringCommit(e.holdEnv, e.way, table, do)
}

func cutDuringCommit(e *holdEnv, way *testdb.Cuttable, table string, do func()) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := e.store.Pool()
	drop := `DROP TRIGGER IF EXISTS test_slow_commit ON ` + table + `; DROP FUNCTION IF EXISTS test_slow_commit()`
	e.t.Cleanup(func() { _, _ = pool.Exec(context.Background(), drop) })
	if _, err := pool.Exec(ctx, drop+`;
		CREATE FUNCTION test_slow_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(809391); RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER test_slow_commit AFTER INSERT ON `+table+` DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION test_slow_commit()`); err != nil {
		e.t.Fatal(err)
	}
	gate, err := pool.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(context.Background()) }()
	if _, err := gate.Exec(ctx, `SELECT pg_advisory_xact_lock(809391)`); err != nil {
		e.t.Fatal(err)
	}
	waitsFor := func(what, where string) {
		e.t.Helper()
		for waits := false; !waits; time.Sleep(10 * time.Millisecond) {
			if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_locks l JOIN pg_stat_activity a USING (pid) WHERE a.datname = current_database() AND NOT l.granted AND `+where+`)`).Scan(&waits); err != nil {
				e.t.Fatalf("%s does not wait: %v", what, err)
			}
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); do() }()
	waitsFor("the first try's commit", `l.locktype = 'advisory' AND l.objid = 809391`)
	way.Cut()
	// The driver asks the database to cancel what a broken connection was doing. With that the first try would be
	// undone, so its request has to find the way still cut.
	time.Sleep(500 * time.Millisecond)
	way.Back()
	waitsFor("the second try", `l.locktype IN ('transactionid', 'tuple')`)
	if err := gate.Rollback(ctx); err != nil {
		e.t.Fatal(err)
	}
	<-done
}

// The second try can't see an event that is still being committed: it has to wait for that commit.
func TestAnEventThatIsStillBeingCommittedIsNotStoredTwice(t *testing.T) {
	e := newAwayEnv(t)
	e.cutDuringCommit("thread_events", func() { e.say(1) })
	e.finish <- struct{}{}
	e.waitEnded()
	e.nothingMissing()
}

// The same for what a turn has cost.
func TestACostThatIsStillBeingCommittedIsNotCountedTwice(t *testing.T) {
	e := newAwayEnv(t)
	e.cutDuringCommit("turn_usage", func() {
		e.agent.OnEvent(protocol.StreamEvent{Type: "turn_usage", Usage: &protocol.TurnUsage{InputTokens: 10, OutputTokens: 5, CostUSD: 2}})
	})
	e.finish <- struct{}{}
	e.waitEnded()
	var rows int
	var total float64
	if err := e.store.Pool().QueryRow(context.Background(), `
		SELECT (SELECT COUNT(*) FROM turn_usage WHERE turn_id = $1), total_cost_usd FROM threads WHERE id = $2`, e.turn.ID, e.th.ID).Scan(&rows, &total); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || total != 2 {
		t.Errorf("%d rows and a cost of %v, want 1 and 2", rows, total)
	}
}

// A question asked meanwhile is there, and the thread waits for its answer, once the database is back.
func TestAQuestionAskedWhileTheDatabaseIsAwayIsAsked(t *testing.T) {
	e := newAwayEnv(t)
	ctx := context.Background()
	e.way.Cut()
	answered := make(chan bool, 1)
	go func() {
		_, skipped, err := e.agent.OnQuestion(ctx, harness.QuestionRequest{QuestionID: "q1", Questions: []protocol.QuestionItem{{ID: "a", Prompt: "Which one?"}}})
		answered <- err == nil && !skipped
	}()
	time.Sleep(200 * time.Millisecond)
	e.way.Back()
	status := func() protocol.ThreadStatus {
		th, err := e.store.GetThread(ctx, e.th.ID)
		if err != nil {
			t.Fatal(err)
		}
		return th.Status
	}
	for deadline := time.Now().Add(5 * time.Second); status() != protocol.ThreadStatusAwaitingQuestion; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the thread is %s", status())
		}
	}
	// The thread says that it waits a moment before the server takes an answer.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		err := e.c.AnswerQuestion(ctx, e.th.ID, "q1", protocol.QuestionAnswers{"a": []string{"this"}}, false)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	if !<-answered {
		t.Error("the agent did not get the answer")
	}
}

// A server that stops while the database is away still stops in its time.
func TestAServerStopsWhileTheDatabaseIsAway(t *testing.T) {
	e := newAwayEnv(t)
	e.way.Cut()
	e.say(3)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	began := time.Now()
	e.c.Shutdown(ctx)
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("it took %s", took)
	}
}
