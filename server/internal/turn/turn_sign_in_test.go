package turn_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// signInEnv is payEnv with real turn tokens and with what the agents were given.
type signInEnv struct {
	*payEnv
	tokens *auth.Service
	agents *agentLog
}

type agentLog struct {
	harness.Runner
	mu sync.Mutex
	cb map[string]harness.Callbacks // turn id -> its agent
}

func (l *agentLog) StartTurn(ctx context.Context, on target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	l.mu.Lock()
	l.cb[req.TurnID] = cb
	l.mu.Unlock()
	return l.Runner.StartTurn(ctx, on, req, cb)
}

func (l *agentLog) agent(turnID string) harness.Callbacks {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cb[turnID]
}

func newSignInEnv(t *testing.T) *signInEnv {
	e := &signInEnv{payEnv: newPayEnv(t), agents: &agentLog{cb: map[string]harness.Callbacks{}}}
	e.tokens = auth.NewService(e.store, kv.NewMemory(), config.Config{AuthMode: "jwt"}, auth.Options{})
	wrap := e.wrap
	e.wrap = func(r harness.Runner) harness.Runner { e.agents.Runner = wrap(r); return e.agents }
	e.c = e.openServer()
	e.c.SetTurnTokenIssuer(e.tokens)
	return e
}

func (e *signInEnv) alices(via protocol.SignIn, directly bool) protocol.Cause {
	return protocol.Cause{By: e.alice, Via: via, Directly: directly}
}

// starts sends Alice's message and returns the turn it starts and a token of it.
func (e *signInEnv) starts(to protocol.Thread, c protocol.Cause) (turnID, token string) {
	e.t.Helper()
	if _, err := e.c.SendOrSteer(context.Background(), to.ID, turn.StartTurnInput{Message: "start", UserID: e.alice}.CausedAs(c)); err != nil {
		e.t.Fatal(err)
	}
	id := e.waitStarted()
	token, err := e.tokens.IssueTurnTokenForUser(auth.WithCauseOf(context.Background(), c), e.ws, e.alice, to.ID, id, "", "", time.Hour)
	if err != nil {
		e.t.Fatal(err)
	}
	return id, token
}

func (e *signInEnv) cause(turnID string) protocol.Cause {
	e.t.Helper()
	c, err := e.store.TurnCause(context.Background(), turnID)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *signInEnv) tokenCause(token string) protocol.Cause {
	e.t.Helper()
	p, err := e.tokens.ResolveToken(context.Background(), token)
	if err != nil {
		e.t.Fatal(err)
	}
	return p.Cause()
}

// What joins a running turn makes its cause weaker, on the turn and in its token, and nothing makes it stronger again.
func TestWhatJoinsATurnMakesItsCauseWeaker(t *testing.T) {
	e := newSignInEnv(t)
	ctx := context.Background()
	id, token := e.starts(e.crew, e.alices(protocol.SignInWeb, true))
	for _, step := range []struct {
		name         string
		joins, wants protocol.Cause
	}{
		{"her own, from the desktop app", e.alices(protocol.SignInDesktop, true), e.alices(protocol.SignInWeb, true)},
		{"an agent of hers, from such a turn", e.alices(protocol.SignInWeb, false), e.alices(protocol.SignInWeb, false)},
		{"her CLI", e.alices(protocol.SignInCLI, true), e.alices(protocol.SignInCLI, false)},
		{"an API key of hers", e.alices(protocol.SignInAPIKey, true), e.alices(protocol.SignInAPIKey, false)},
		{"the browser again", e.alices(protocol.SignInWeb, true), e.alices(protocol.SignInAPIKey, false)},
		{"nobody in particular", protocol.Cause{}, e.alices(protocol.SignInUnknown, false)},
		{"the browser once more", e.alices(protocol.SignInWeb, true), e.alices(protocol.SignInUnknown, false)},
	} {
		res, err := e.c.SendOrSteer(ctx, e.crew.ID, turn.StartTurnInput{Message: step.name, UserID: e.alice}.CausedAs(step.joins))
		if err != nil || res.Steer == nil {
			t.Fatalf("%s: %+v, %v", step.name, res, err)
		}
		if row, tok := e.cause(id), e.tokenCause(token); row != step.wants || tok != step.wants {
			t.Errorf("%s: the turn has %+v, its token %+v, want %+v", step.name, row, tok, step.wants)
		}
	}
}

// strongStore can't store a weaker cause.
type strongStore struct{ openComputer }

func (strongStore) WeakenTurnCause(context.Context, string, protocol.Cause) error {
	return errors.New("the database is away")
}

// A message whose weaker cause can't be stored stays out of the turn. It waits, and gets a turn of its own.
func TestAMessageThatCantWeakenTheTurnStaysOut(t *testing.T) {
	e := newSignInEnv(t)
	e.c = e.serverOn(strongStore{openComputer{e.store}})
	e.c.SetTurnTokenIssuer(e.tokens)
	web, cli := e.alices(protocol.SignInWeb, true), e.alices(protocol.SignInCLI, true)
	id, token := e.starts(e.crew, web)
	res, err := e.c.SendOrSteer(context.Background(), e.crew.ID, turn.StartTurnInput{Message: "from the CLI", UserID: e.alice}.CausedAs(cli))
	if err != nil || res.Queued == nil {
		t.Fatalf("it doesn't wait: %+v, %v", res, err)
	}
	if row, tok := e.cause(id), e.tokenCause(token); row != web || tok != web {
		t.Errorf("the turn has %+v, its token %+v", row, tok)
	}
	e.finish <- struct{}{}
	next := e.waitStarted()
	if got := e.cause(next); next == id || got != cli {
		t.Errorf("its own turn has %+v, want %+v", got, cli)
	}
}

// An answer and an approval join the turn too.
func TestAnAnswerAndAnApprovalMakeTheCauseWeaker(t *testing.T) {
	e := newSignInEnv(t)
	id, token := e.starts(e.crew, e.alices(protocol.SignInWeb, true))
	done := make(chan error, 2)
	until := func(try func() error) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			err := try()
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	as := func(c protocol.Cause) context.Context {
		return auth.WithCauseOf(turn.WithSender(context.Background(), e.alice), c)
	}
	go func() {
		_, _, err := e.agents.agent(id).OnQuestion(context.Background(), harness.QuestionRequest{QuestionID: "q", Questions: []protocol.QuestionItem{{ID: "a", Prompt: "Which?"}}})
		done <- err
	}()
	until(func() error {
		return e.c.AnswerQuestion(as(e.alices(protocol.SignInCLI, true)), e.crew.ID, "q", protocol.QuestionAnswers{"a": []string{"this"}}, false)
	})
	if want, row, tok := e.alices(protocol.SignInCLI, true), e.cause(id), e.tokenCause(token); row != want || tok != want {
		t.Errorf("after the answer: %+v, token %+v, want %+v", row, tok, want)
	}
	go func() {
		_, err := e.agents.agent(id).OnApproval(context.Background(), harness.ApprovalRequest{ApprovalID: "p", ToolName: "Bash"})
		done <- err
	}()
	until(func() error {
		return e.c.DecideApproval(as(e.alices(protocol.SignInAPIKey, false)), e.crew.ID, "p", protocol.ApprovalDecisionApprove)
	})
	if want, row, tok := e.alices(protocol.SignInAPIKey, false), e.cause(id), e.tokenCause(token); row != want || tok != want {
		t.Errorf("after the approval: %+v, token %+v, want %+v", row, tok, want)
	}
}

// An answer or an approval that no turn waits for is refused, and the turn that runs stays as it is.
func TestAnAnswerToNoQuestionLeavesTheTurnAlone(t *testing.T) {
	e := newSignInEnv(t)
	web := e.alices(protocol.SignInWeb, true)
	id, token := e.starts(e.crew, web)
	ctx := auth.WithCauseOf(turn.WithSender(context.Background(), e.alice), e.alices(protocol.SignInCLI, true))
	if err := e.c.AnswerQuestion(ctx, e.crew.ID, "of an earlier turn", protocol.QuestionAnswers{"a": []string{"this"}}, false); !errors.Is(err, turn.ErrPendingNotFound) {
		t.Errorf("the answer: %v", err)
	}
	if err := e.c.DecideApproval(ctx, e.crew.ID, "of an earlier turn", protocol.ApprovalDecisionApprove); !errors.Is(err, turn.ErrPendingNotFound) {
		t.Errorf("the approval: %v", err)
	}
	if row, tok := e.cause(id), e.tokenCause(token); row != web || tok != web {
		t.Errorf("the turn has %+v, its token %+v, want %+v", row, tok, web)
	}
}

// Messages that waited run together in one turn, which has the weakest of them. Notes that a turn reads count too.
func TestWhatWaitedGivesTheTurnTheWeakestCause(t *testing.T) {
	e := newSignInEnv(t)
	ctx := context.Background()
	e.hold(e.c)
	for _, via := range []protocol.SignIn{protocol.SignInWeb, protocol.SignInCLI, protocol.SignInDesktop} {
		if res, err := e.c.SendOrSteer(ctx, e.crew.ID, turn.StartTurnInput{Message: string(via), UserID: e.alice}.CausedAs(e.alices(via, true))); err != nil || res.Queued == nil {
			t.Fatalf("held: %+v, %v", res, err)
		}
	}
	if _, err := e.c.ResumeTurns(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	e.c.SweepQueues(ctx)
	id := e.waitStarted()
	if got, msgs := e.cause(id), e.messages(e.crew.ID); got != e.alices(protocol.SignInCLI, true) || len(msgs) != 1 {
		t.Errorf("%+v for %q", got, msgs)
	}
	e.endTurn(e.c, e.crew.ID)

	note := turn.StartTurnInput{Message: "for your information", UserID: e.alice, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}}
	if _, err := e.c.Tell(ctx, e.bot.ID, note.CausedAs(e.alices(protocol.SignInAPIKey, false)), turn.TellNoReply); err != nil {
		t.Fatal(err)
	}
	e.noneStarted()
	reader, _ := e.starts(e.bot, e.alices(protocol.SignInWeb, true))
	e.reads(reader, "start", "for your information")
	if got := e.cause(reader); got != e.alices(protocol.SignInAPIKey, false) {
		t.Errorf("the turn that read the note has %+v", got)
	}
}

// What a crew turn reports goes back to its cause, and is never the person's own message. Several updates have the weakest.
func TestACrewUpdateCarriesTheCauseOn(t *testing.T) {
	e := newSignInEnv(t)
	ended := func(crew protocol.Thread, c protocol.Cause, status string) {
		t.Helper()
		tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: crew.ID, UserID: e.alice, CausedBy: c.By, CausedVia: c.Via, CausedDirectly: c.Directly, UserMessage: "work", Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.c.SaveCrewTurnEnd(context.Background(), tr, status); err != nil {
			t.Fatal(err)
		}
	}
	ended(e.crew, e.alices(protocol.SignInWeb, true), "failed")
	e.c.FlushPendingCrewWakes()
	if got := e.cause(e.waitStarted()); got != e.alices(protocol.SignInWeb, false) {
		t.Errorf("one update: %+v", got)
	}
	e.endTurn(e.c, e.bot.ID)
	ended(e.crew, e.alices(protocol.SignInDesktop, true), "failed")
	ended(e.other, e.alices(protocol.SignInCLI, true), "failed")
	e.c.FlushPendingCrewWakes()
	if got := e.cause(e.waitStarted()); got != e.alices(protocol.SignInCLI, false) {
		t.Errorf("two updates: %+v", got)
	}
}

// Retry sends the old message again: that is no better than the message was.
func TestARetryIsNoStrongerThanTheMessage(t *testing.T) {
	e := newSignInEnv(t)
	ctx := context.Background()
	for _, tc := range []struct{ was, retry, want protocol.Cause }{
		{e.alices(protocol.SignInAPIKey, true), e.alices(protocol.SignInWeb, true), e.alices(protocol.SignInAPIKey, true)},
		{e.alices(protocol.SignInWeb, true), e.alices(protocol.SignInCLI, true), e.alices(protocol.SignInCLI, true)},
		{protocol.Cause{}, e.alices(protocol.SignInWeb, true), e.alices(protocol.SignInUnknown, false)},
	} {
		th := e.owned(false)
		tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: e.alice, CausedBy: tc.was.By, CausedVia: tc.was.Via, CausedDirectly: tc.was.Directly, UserMessage: "hello", Status: protocol.TurnStatusRunning})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.Pool().Exec(ctx, `UPDATE turns SET status = 'failed', error_code = $2 WHERE id = $1`, tr.ID, turn.ErrorCodeCheckoutFailed); err != nil {
			t.Fatal(err)
		}
		again, err := e.c.RetryCheckout(ctx, th.ID, turn.StartTurnInput{UserID: e.alice}.CausedAs(tc.retry))
		if err != nil {
			t.Fatal(err)
		}
		e.waitStarted()
		if got := e.cause(again.ID); got != tc.want {
			t.Errorf("%+v, sent again as %+v: %+v, want %+v", tc.was, tc.retry, got, tc.want)
		}
	}
}

// causeMemStore is slowStartStore with the cause of its turns.
type causeMemStore struct{ *slowStartStore }

func (s causeMemStore) WeakenTurnCause(_ context.Context, turnID string, c protocol.Cause) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := s.turns[turnID]
	tr.CausedVia, tr.CausedDirectly = c.Via, c.Directly
	s.turns[turnID] = tr
	return nil
}

// A message that comes while the turn prepares its folder is part of its first prompt: the turn is weaker before its agent runs.
func TestAMessageToAPreparingTurnMakesItWeakerBeforeItsAgentRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, thr := context.Background(), "thr-"+uuid.NewString() // new for each run: a thread's lock belongs to one test clock
		store := causeMemStore{&slowStartStore{queueMemStore: &queueMemStore{memStore: newMemStore()}}}
		store.projects["proj"] = protocol.Project{ID: "proj", Cwd: "/repo"}
		store.threads[thr] = protocol.Thread{ID: thr, WorkspaceID: "default", Title: "t", TitleSource: "user", TargetID: "local-target", ProjectID: "proj",
			Branch: "feat", Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
		atStart := make(chan protocol.Cause, 4) // one per agent
		reg := harness.NewRegistry(nil)
		defer reg.Pool().CloseAll()
		reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			tr, _ := store.GetTurn(ctx, req.TurnID)
			atStart <- tr.Cause()
			ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{}), out: &harness.TurnOutcome{}}
			close(ft.done)
			return ft
		}})
		c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &slowWorktreeTarget{delay: 10 * time.Second}}}, reg, nil, nil)
		web := protocol.Cause{By: "alice", Via: protocol.SignInWeb, Directly: true}
		if _, err := c.StartTurn(ctx, thr, turn.StartTurnInput{Message: "first", UserID: "alice"}.CausedAs(web)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		cli := protocol.Cause{By: "alice", Via: protocol.SignInCLI, Directly: true}
		if res, err := c.SendOrSteer(ctx, thr, turn.StartTurnInput{Message: "second", UserID: "alice"}.CausedAs(cli)); err != nil || res.Steer == nil {
			t.Fatalf("second: %+v, %v", res, err)
		}
		time.Sleep(time.Minute)
		if n := len(atStart); n != 1 {
			t.Fatalf("%d agents started, want one", n)
		}
		if got := <-atStart; got != cli {
			t.Errorf("the agent started with %+v, want %+v", got, cli)
		}
	})
}
