package turn_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// promptLog is a runner that keeps what its agents were told.
type promptLog struct {
	harness.Runner
	mu   sync.Mutex
	told map[string]string // turn id -> prompt
}

func (p *promptLog) StartTurn(ctx context.Context, on target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	p.mu.Lock()
	p.told[req.TurnID] = req.Prompt
	p.mu.Unlock()
	return p.Runner.StartTurn(ctx, on, req, cb)
}

type cutEnv struct {
	*holdEnv
	log *promptLog
}

func newCutEnv(t *testing.T) *cutEnv {
	e := &cutEnv{holdEnv: newHoldEnv(t), log: &promptLog{told: map[string]string{}}}
	e.wrap = func(r harness.Runner) harness.Runner { e.log.Runner = r; return e.log }
	return e
}

func (e *cutEnv) told(turnID string) string {
	e.log.mu.Lock()
	defer e.log.mu.Unlock()
	return e.log.told[turnID]
}

func (e *cutEnv) queue(th protocol.Thread, message string, source *protocol.MessageSource) {
	e.t.Helper()
	if _, err := e.store.EnqueueThreadMessage(context.Background(), protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: db.DefaultUserID, Message: message, Source: source}, e.ws); err != nil {
		e.t.Fatal(err)
	}
}

// crash is a turn that the next start of the server ends, with a person's message that waited behind it, and
// one of each of these kinds.
func (e *cutEnv) crash(th protocol.Thread, message string, kinds ...protocol.MessageSourceKind) (cutTurn string) {
	e.t.Helper()
	ctx := context.Background()
	tr, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", UserID: db.DefaultUserID, Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.queue(th, message, nil)
	for _, kind := range kinds {
		e.queue(th, string(kind), &protocol.MessageSource{Kind: kind})
	}
	if _, err := e.store.ReconcileOrphanedTurns(ctx, map[string]string{th.ID: ""}); err != nil {
		e.t.Fatal(err)
	}
	return tr.ID
}

func (e *cutEnv) waiting(threadID string) (out []string) {
	e.t.Helper()
	list, err := e.store.ListThreadQueuedMessages(context.Background(), threadID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, q := range list {
		out = append(out, q.AfterCut+" "+q.Message)
	}
	return out
}

func (e *cutEnv) ended(threadID string) {
	e.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		turns, err := e.store.ListTurns(context.Background(), threadID)
		if err != nil {
			e.t.Fatal(err)
		}
		if turns[len(turns)-1].Status != protocol.TurnStatusRunning {
			return
		}
	}
	e.t.Fatal("the turn did not end")
}

const cutNote = "[The last run in this thread was cut"

// A turn is cut, nobody knows whether its agent ended. An automatic turn runs in between and ends. What
// waited before the cut still waits, until a person sends it, once.
func TestWaitingMessagesStayAfterACutUntilAPersonSendsThem(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	cut := e.crash(th, "early")
	c := e.server()

	c.DrainThreadQueue(context.Background(), th.ID)
	c.SweepQueues(context.Background())
	e.noneStarted()

	timer := &protocol.MessageSource{Kind: protocol.MessageSourceTimer}
	res, err := c.SendOrSteer(context.Background(), th.ID, turn.StartTurnInput{Message: "timer", Source: timer, AutoWake: true})
	if err != nil || res.Turn == nil {
		t.Fatalf("an automatic turn starts as before: %+v, %v", res, err)
	}
	if id := e.waitStarted(); !strings.Contains(e.told(id), cutNote) {
		t.Errorf("its agent is not told about the cut run:\n%s", e.told(id))
	}
	e.finish <- struct{}{}
	e.ended(th.ID)
	c.DrainThreadQueue(context.Background(), th.ID)
	c.SweepQueues(context.Background())
	e.noneStarted()
	if got := e.waiting(th.ID); len(got) != 1 || got[0] != cut+" early" {
		t.Fatalf("waiting: %q", got)
	}

	if sent, err := c.SendAfterCut(context.Background(), th.ID, "another-turn"); err != nil || sent {
		t.Fatalf("a click on another hold: %v, %v", sent, err)
	}
	e.noneStarted()
	if sent, err := c.SendAfterCut(context.Background(), th.ID, cut); err != nil || !sent {
		t.Fatalf("send: %v, %v", sent, err)
	}
	if id := e.waitStarted(); strings.Contains(e.told(id), cutNote) {
		t.Error("the note is for the first run after the cut")
	}
	if sent, err := c.SendAfterCut(context.Background(), th.ID, cut); err != nil || sent {
		t.Fatalf("the second click: %v, %v", sent, err)
	}
	e.finish <- struct{}{}
	e.ended(th.ID)
	if got := e.messages(th.ID); len(got) != 3 || got[2] != "early" {
		t.Fatalf("turns: %q", got)
	}
}

// The thread is cut again before anybody looked: the old button sends nothing, the new one everything.
func TestAStaleClickCannotSendWhatWaitsForANewerCut(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	ctx := context.Background()
	c := e.server()
	// A turn of an even earlier server that still says running is cut with it. The last one counts.
	if _, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "leftover", Status: protocol.TurnStatusRunning}); err != nil {
		t.Fatal(err)
	}
	first := e.crash(th, "one")
	if got := e.waiting(th.ID); len(got) != 1 || got[0] != first+" one" {
		t.Fatalf("after the first cut: %q", got)
	}
	second := e.crash(th, "two")
	if got := e.waiting(th.ID); len(got) != 2 || got[0] != second+" one" || got[1] != second+" two" {
		t.Fatalf("after the second cut: %q", got)
	}
	if sent, err := c.SendAfterCut(ctx, th.ID, first); err != nil || sent {
		t.Fatalf("the stale click: %v, %v", sent, err)
	}
	e.noneStarted()
	if sent, err := c.SendAfterCut(ctx, th.ID, second); err != nil || !sent {
		t.Fatalf("send: %v, %v", sent, err)
	}
	e.waitStarted()
	if got := e.messages(th.ID); !strings.Contains(got[len(got)-1], "one") || !strings.Contains(got[len(got)-1], "two") {
		t.Errorf("sent: %q", got)
	}
}

// A hold of new turns that ends must not start what waits after a cut, and what a person sends now goes on
// as before.
func TestAHoldAndANewMessageLeaveTheCutQueueAlone(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	ctx := context.Background()
	c := e.server()
	tr, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.queue(th, "old", nil)
	e.hold(c)
	if _, err := e.store.ReconcileOrphanedTurns(ctx, map[string]string{th.ID: ""}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	c.SweepQueues(context.Background())
	e.noneStarted()
	res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "now", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("a message sent now: %+v, %v", res, err)
	}
	if id := e.waitStarted(); id != res.Turn.ID || !strings.Contains(e.told(id), cutNote) {
		t.Errorf("turn %s was told:\n%s", id, e.told(id))
	}
	if got := e.waiting(th.ID); len(got) != 1 || got[0] != tr.ID+" old" {
		t.Fatalf("waiting: %q", got)
	}
}

// A captain coordinates and must not stand still: everything goes on there, and its agent is told.
func TestCaptainsAndWorkstreamsGoOnAfterACut(t *testing.T) {
	for _, kind := range []string{"", protocol.CaptainKindWorkstream} {
		t.Run("kind "+kind, func(t *testing.T) {
			e := newCutEnv(t)
			ctx := context.Background()
			th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.DefaultLocalTargetID, Cwd: "/tmp", Title: "room", TitleSource: "user",
				Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: kind, CreatedByUserID: db.DefaultUserID})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
			e.crash(th, "from a person", protocol.MessageSourceCrewUpdate, protocol.MessageSourceTimer)
			c := e.server()
			for i, want := range []string{"from a person", "crew_update", "timer"} {
				c.SweepQueues(ctx)
				id := e.waitStarted()
				if told := e.told(id); !strings.Contains(told, want) || strings.Contains(told, cutNote) != (i == 0) {
					t.Errorf("turn %d, want %q and the note only in the first:\n%s", i+1, want, told)
				}
				e.finish <- struct{}{}
				if err := c.WaitThreadIdle(ctx, th.ID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// Elsewhere only what a person or another agent sent waits. A timer goes on, past the ones before it.
func TestAutomaticMessagesGoOnAfterACut(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	cut := e.crash(th, "from a person", protocol.MessageSourceThread, protocol.MessageSourceConnector, protocol.MessageSourceIssueComment, protocol.MessageSourceTimer)
	c := e.server()
	c.SweepQueues(context.Background())
	if told := e.told(e.waitStarted()); !strings.Contains(told, "timer") || !strings.Contains(told, cutNote) {
		t.Errorf("told:\n%s", told)
	}
	if got := e.waiting(th.ID); len(got) != 4 || got[0] != cut+" from a person" || got[1] != cut+" thread" || got[2] != cut+" connector" || got[3] != cut+" issue_comment" {
		t.Errorf("waiting: %q", got)
	}
}

// Retry replaces the cut turn. Its agent still has to hear that the run was cut.
func TestRetryOfACutTurnTellsTheAgent(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	cut := e.crash(th, "next")
	c := e.server()
	tr, err := c.EditTurn(context.Background(), th.ID, cut, "work", turn.StartTurnInput{UserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	if told := e.told(tr.ID); strings.Count(told, cutNote) != 1 || !strings.Contains(told, "work") {
		t.Errorf("told:\n%s", told)
	}
	if tr.UserMessage != "work" {
		t.Errorf("the person's message is %q", tr.UserMessage)
	}
}

// The server stops as planned. Only agents that have all exited by themselves let the queue go on.
func TestPlannedStopWritesDownWhetherTheAgentEnded(t *testing.T) {
	for name, tc := range map[string]struct {
		exits   []error // one per process of the agent
		stopped bool
	}{
		"it exited":                      {[]error{nil}, true},
		"every process of it exited":     {[]error{nil, nil}, true},
		"one of them is not known":       {[]error{nil, errors.New("lost")}, false},
		"nothing says that it ever ran":  {nil, false},
		"it does not end before the end": {[]error{context.DeadlineExceeded}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutEnv(t)
			e.wrap = func(r harness.Runner) harness.Runner { return &exitingRunner{Runner: r, exits: tc.exits} }
			defer turn.SetAgentExitWait(200 * time.Millisecond)()
			th := e.thread(false)
			c := e.server()
			res, err := c.SendOrSteer(context.Background(), th.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID})
			if err != nil {
				t.Fatal(err)
			}
			e.waitStarted()
			e.queue(th, "next", nil)
			e.stop(c)
			var stopped *bool
			if err := e.store.Pool().QueryRow(context.Background(), `SELECT agent_stopped FROM turns WHERE id = $1`, res.Turn.ID).Scan(&stopped); err != nil || stopped == nil || *stopped != tc.stopped {
				t.Fatalf("agent_stopped = %v, %v, want %v", stopped, err, tc.stopped)
			}
			e.server().SweepQueues(context.Background())
			if !tc.stopped {
				e.noneStarted()
				if got := e.waiting(th.ID); len(got) != 1 || got[0] != res.Turn.ID+" next" {
					t.Fatalf("waiting: %q", got)
				}
				return
			}
			e.waitStarted()
		})
	}
}

// A server is lost during a reload while a newer turn already runs here: only the lost turn is cut.
func TestALostServersTurnLeavesANewerOneAlone(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	ctx := context.Background()
	old, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "old", Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.queue(th, "early", nil)
	c := e.server()
	newer, err := c.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "new", UserID: db.DefaultUserID}) // a message would wait behind "early"
	if err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	if _, err := e.store.ReconcileOrphanedTurns(ctx, map[string]string{th.ID: old.ID}); err != nil {
		t.Fatal(err)
	}
	if tr, err := e.store.GetTurn(ctx, newer.ID); err != nil || tr.Status != protocol.TurnStatusRunning {
		t.Errorf("the newer turn is %s, %v", tr.Status, err)
	}
	if got := e.waiting(th.ID); len(got) != 1 || got[0] != old.ID+" early" {
		t.Errorf("waiting: %q", got)
	}
}

// Only the agent itself proves that it has ended. The usage check before it does not.
func TestAHelperIsNoProofOfTheAgentsEnd(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	ctx := context.Background()
	if err := e.store.UpdateThreadSessionID(ctx, th.ID, "session", true); err != nil {
		t.Fatal(err)
	}
	checking := make(chan struct{})
	defer turn.SetPreTurnCompactorForTest(turn.PreTurnCompactor{
		Usage: func(ctx context.Context, _ target.ExecutionTarget, req harness.TurnRequest) (*protocol.ThreadContextUsage, error) {
			if req.Agents != nil {
				req.Agents.Started()(true)
			}
			close(checking)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		Compact: func(context.Context, target.ExecutionTarget, harness.TurnRequest) (*harness.ClaudeCompactResult, error) {
			return nil, nil
		},
	})()
	c := e.server()
	res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("start: %+v, %v", res, err)
	}
	<-checking
	e.queue(th, "next", nil)
	e.stop(c)
	if got := e.waiting(th.ID); len(got) != 1 || got[0] != res.Turn.ID+" next" {
		t.Errorf("waiting: %q", got)
	}
}

// What waits for a person is no queue for a new message: it starts at once with its own options, also when
// the queue is full of such messages. A workstream can hold them from before it became one.
func TestANewMessageKeepsItsOptionsPastTheOnesThatWait(t *testing.T) {
	for _, n := range []int{1, db.MaxQueuedMessagesPerThread} {
		e := newCutEnv(t)
		ctx := context.Background()
		th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.DefaultLocalTargetID, Cwd: "/tmp", Title: "room", TitleSource: "user",
			Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, CreatedByUserID: db.DefaultUserID})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
		for range n {
			e.queue(th, "waits", nil)
		}
		if _, err := e.store.Pool().Exec(ctx, `UPDATE thread_queued_messages SET after_cut = 'cut' WHERE thread_id = $1`, th.ID); err != nil {
			t.Fatal(err)
		}
		plan := true
		res, err := e.server().SendOrQueue(ctx, th.ID, turn.StartTurnInput{Message: "a plan", UserID: db.DefaultUserID, PlanMode: &plan})
		if err != nil || res.Turn == nil || !res.Turn.PlanMode {
			t.Fatalf("with %d waiting: %+v, %v", n, res, err)
		}
		e.waitStarted()
		if got := e.waiting(th.ID); len(got) != n {
			t.Errorf("%d of %d still wait", len(got), n)
		}
	}
}

// The note goes to the first agent that can read it, once: not to a slash command, and not twice on Retry.
func TestTheNoteReachesOneAgent(t *testing.T) {
	e := newCutEnv(t)
	th := e.thread(false)
	ctx := context.Background()
	e.crash(th, "one")
	cut := e.crash(th, "two")
	c := e.server()
	for _, step := range []struct {
		message string
		notes   int
	}{{"/compact", 0}, {"now", 1}, {"again", 0}} {
		var id string
		if step.message == "now" {
			tr, err := c.EditTurn(ctx, th.ID, cut, step.message, turn.StartTurnInput{UserID: db.DefaultUserID})
			if err != nil {
				t.Fatal(err)
			}
			id = tr.ID
		} else if res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: step.message, UserID: db.DefaultUserID}); err != nil || res.Turn == nil {
			t.Fatalf("%s: %+v, %v", step.message, res, err)
		} else {
			id = res.Turn.ID
		}
		e.waitStarted()
		if n := strings.Count(e.told(id), cutNote); n != step.notes {
			t.Errorf("%s: %d notes, want %d:\n%s", step.message, n, step.notes, e.told(id))
		}
		e.finish <- struct{}{}
		if err := c.WaitThreadIdle(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// workingRunner is an agent that has begun and that ends when it is asked to.
type workingRunner struct{ harness.Runner }

func (r workingRunner) StartTurn(ctx context.Context, on target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	req.Agents.Started()(true)
	cb.OnSessionID("session")
	cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "on it"})
	active, err := r.Runner.StartTurn(ctx, on, req, cb)
	return cancelledTurn{active}, err
}

// Which threads a planned stop lets go on by themselves.
func TestPlannedStopLetsTheThreadGoOn(t *testing.T) {
	for name, tc := range map[string]struct {
		off, silent, stopped, chat bool
		want                       int
	}{
		"an agent that worked":         {want: 1},
		"switched off":                 {off: true},
		"an agent that had not begun":  {silent: true},
		"somebody pressed Stop before": {stopped: true},
		"a chat wrote to it meanwhile": {chat: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutEnv(t)
			e.wrap = func(r harness.Runner) harness.Runner {
				if tc.silent {
					return &exitingRunner{Runner: r, exits: []error{nil}}
				}
				return workingRunner{r}
			}
			ctx := context.Background()
			if _, err := e.store.Pool().Exec(ctx, `DELETE FROM turns_to_continue`); err != nil {
				t.Fatal(err)
			}
			th := e.thread(false)
			c := e.server()
			c.SetContinueAfterRestart(!tc.off)
			res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID})
			if err != nil || res.Turn == nil {
				t.Fatalf("start: %+v, %v", res, err)
			}
			e.waitStarted()
			if tc.stopped {
				turn.PressStop(c, th.ID)
			}
			if tc.chat {
				turn.SteerFromChat(c, th.ID)
			}
			e.stop(c)
			list, err := e.store.TurnsToContinue(ctx)
			if err != nil || len(list) != tc.want {
				t.Fatalf("goes on: %+v, %v, want %d", list, err, tc.want)
			}
			if tc.want == 1 && list[0] != (db.TurnToContinue{ThreadID: th.ID, TurnID: res.Turn.ID, UserID: db.DefaultUserID, TargetID: th.TargetID}) {
				t.Errorf("goes on as %+v", list[0])
			}
		})
	}
}

// slowEnd holds the first end of a cut turn back until it is released.
type slowEnd struct {
	*db.DB
	writing, release chan struct{}
	once             sync.Once
}

func (s *slowEnd) EndCutTurn(ctx context.Context, id string, status protocol.TurnStatus, code, message string, ms *int64, stopped bool, goOn db.GoOn) error {
	s.once.Do(func() { close(s.writing); <-s.release })
	return s.DB.EndCutTurn(ctx, id, status, code, message, ms, stopped, goOn)
}

// Somebody presses Stop while the server that stops is already writing down that the thread goes on.
func TestStopWhileTheEndOfACutTurnIsWritten(t *testing.T) {
	e := newCutEnv(t)
	e.wrap = func(r harness.Runner) harness.Runner { return workingRunner{r} }
	slow := &slowEnd{DB: e.store, writing: make(chan struct{}), release: make(chan struct{})}
	ctx := context.Background()
	th := e.thread(false)
	c := e.serverOn(slow)
	c.SetContinueAfterRestart(true)
	res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("start: %+v, %v", res, err)
	}
	e.waitStarted()
	done := make(chan struct{})
	go func() { defer close(done); e.stop(c) }()
	<-slow.writing
	err = c.CancelTurn(ctx, th.ID)
	close(slow.release)
	<-done
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if list, err := e.store.TurnsToContinue(ctx); err != nil || slices.ContainsFunc(list, func(w db.TurnToContinue) bool { return w.TurnID == res.Turn.ID }) {
		t.Errorf("Stop said ok, and the thread goes on: %+v, %v", list, err)
	}
}

// otherServerEnds writes the end of a turn that another server cut right after a Stop has looked for it here.
type otherServerEnds struct {
	*db.DB
	end  func()
	once sync.Once
}

func (s *otherServerEnds) DontContinue(ctx context.Context, threadID string) error {
	err := s.DB.DontContinue(ctx, threadID)
	s.once.Do(s.end)
	return err
}

// After a hot reload the old server cuts a turn while Stop has reached the new one. By the time the new one
// asks for the turn, it is over there. The old one is from before migration 128, so it does not know turns.stop_asked.
func TestStopWhileTheOldServerCutsTheTurn(t *testing.T) {
	e := newCutEnv(t)
	ctx := context.Background()
	th := e.thread(false)
	if err := e.store.UpdateThreadSessionID(ctx, th.ID, "session", true); err != nil {
		t.Fatal(err)
	}
	cut, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Harness: th.Harness, Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	waits := func() bool {
		list, err := e.store.TurnsToContinue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(list, func(w db.TurnToContinue) bool { return w.TurnID == cut.ID })
	}
	c := e.serverOn(&otherServerEnds{DB: e.store, end: func() {
		if _, err := e.store.Pool().Exec(ctx, `UPDATE turns SET stop_asked = FALSE WHERE id = $1`, cut.ID); err != nil {
			t.Error(err)
		}
		if err := e.store.EndCutTurn(ctx, cut.ID, protocol.TurnStatusCancelled, turn.ServerRestartedCode, "", nil, true, db.GoOn{UserID: db.DefaultUserID, TargetID: th.TargetID}); err != nil {
			t.Error(err)
		}
		if err := e.store.UpdateThreadStatus(ctx, th.ID, protocol.ThreadStatusIdle); err != nil {
			t.Error(err)
		}
		if !waits() {
			t.Error("the old server let nothing go on: else this proves nothing")
		}
	}})
	if err := c.CancelTurn(ctx, th.ID); err != nil && !errors.Is(err, turn.ErrNoActiveTurn) {
		t.Fatalf("Stop: %v", err)
	}
	if waits() {
		t.Error("Stop said ok, and the thread goes on")
	}
}

// blockedRunner is still starting its agent when the server stops.
type blockedRunner struct {
	harness.Runner
	starting chan struct{}
}

func (r *blockedRunner) StartTurn(ctx context.Context, _ target.ExecutionTarget, _ harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	close(r.starting)
	<-ctx.Done()
	return nil, ctx.Err()
}

// A message whose run was cut before the agent began is not lost: it stays in the thread as an interrupted
// turn, which offers Retry, and Retry sends it.
func TestMessageOfARunThatNeverBeganStaysAndCanBeSentAgain(t *testing.T) {
	e := newCutEnv(t)
	blocked := &blockedRunner{starting: make(chan struct{})}
	plain := e.wrap
	e.wrap = func(r harness.Runner) harness.Runner { blocked.Runner = r; return blocked }
	th := e.thread(false)
	c := e.server()
	res, err := c.SendOrSteer(context.Background(), th.ID, turn.StartTurnInput{Message: "please fix it", UserID: db.DefaultUserID})
	if err != nil || res.Turn == nil {
		t.Fatalf("start: %+v, %v", res, err)
	}
	<-blocked.starting
	e.stop(c)
	tr, err := e.store.GetTurn(context.Background(), res.Turn.ID)
	if err != nil || tr.UserMessage != "please fix it" || tr.Status != protocol.TurnStatusCancelled || tr.ErrorCode != turn.ServerRestartedCode {
		t.Fatalf("the interrupted turn is %+v, %v", tr, err)
	}
	e.wrap = plain
	again, err := e.server().EditTurn(context.Background(), th.ID, tr.ID, tr.UserMessage, turn.StartTurnInput{UserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	if got := e.messages(th.ID); len(got) != 1 || got[0] != "please fix it" || !strings.Contains(e.told(again.ID), "please fix it") {
		t.Errorf("turns %q, told:\n%s", got, e.told(again.ID))
	}
}

// exitingRunner notes how the processes of its agent end.
type exitingRunner struct {
	harness.Runner
	exits []error
}

type cancelledTurn struct{ harness.ActiveTurn }

func (t cancelledTurn) Wait() (*harness.TurnOutcome, error) {
	_, err := t.ActiveTurn.Wait()
	return &harness.TurnOutcome{Cancelled: true}, err
}

func (r *exitingRunner) StartTurn(ctx context.Context, on target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	for _, exit := range r.exits {
		ended := req.Agents.Started()
		if exit != context.DeadlineExceeded {
			ended(exit == nil)
		}
	}
	active, err := r.Runner.StartTurn(ctx, on, req, cb)
	return cancelledTurn{active}, err
}
