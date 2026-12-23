package turn_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-381: a message to a busy thread is steered or queued, never refused, and arrives in order.

const busyThread = "th-busy"

// busyTurn is a running turn whose agent answers a message with steerErr (nil = it takes it).
type busyTurn struct {
	*steerableFakeTurn
	mu       sync.Mutex
	steerErr error
	closed   bool
}

func (t *busyTurn) AcceptsInput() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.closed
}

func (t *busyTurn) SteerWithOptions(ctx context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	t.mu.Lock()
	err := t.steerErr
	t.mu.Unlock()
	if err != nil {
		return harness.SteerReceipt{}, err
	}
	return t.steerableFakeTurn.SteerWithOptions(ctx, in)
}

func (t *busyTurn) set(closed bool, err error) {
	t.mu.Lock()
	t.closed, t.steerErr = closed, err
	t.mu.Unlock()
}

// busyRunner starts busy turns, or turns without any input (exec), and lets the test end them.
type busyRunner struct {
	exec    bool
	started chan *busyTurn
	finish  chan struct{}
}

func (r *busyRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *busyRunner) StartTurn(ctx context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	bt := &busyTurn{steerableFakeTurn: &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}}
	go func() {
		select {
		case <-r.finish:
		case <-ctx.Done():
		}
		bt.out = &harness.TurnOutcome{FinalText: "ok"}
		close(bt.done)
	}()
	defer func() { r.started <- bt }()
	if r.exec {
		return execTurn{bt}, nil
	}
	return bt, nil
}

// execTurn hides everything but the plain turn, like codex exec and opencode run.
type execTurn struct{ t *busyTurn }

func (e execTurn) Steer(context.Context, string) error { return harness.ErrInputRefused }
func (e execTurn) Cancel(ctx context.Context) error    { return e.t.Cancel(ctx) }
func (e execTurn) Wait() (*harness.TurnOutcome, error) { return e.t.Wait() }

type busyEnv struct {
	t     *testing.T
	store *queueMemStore
	coord *turn.Coordinator
	r     *busyRunner
}

func newBusyEnv(t *testing.T, exec bool) *busyEnv {
	t.Helper()
	base := newMemStore()
	base.threads[busyThread] = protocol.Thread{ID: busyThread, WorkspaceID: "default", Title: "busy", TargetID: "local-target", Cwd: "/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle, CreatedByUserID: "u-alice"}
	e := &busyEnv{t: t, store: &queueMemStore{memStore: base}, r: &busyRunner{exec: exec, started: make(chan *busyTurn, 16), finish: make(chan struct{}, 16)}}
	reg := harness.NewRegistry(nil)
	reg.Register(e.r)
	e.coord = turn.NewCoordinator(e.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e.coord.Shutdown(ctx)
	})
	return e
}

func (e *busyEnv) send(in turn.StartTurnInput) (turn.SendResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return e.coord.SendOrSteer(ctx, busyThread, in)
}

func (e *busyEnv) start(msg string) *busyTurn {
	e.t.Helper()
	if res, err := e.send(turn.StartTurnInput{Message: msg, UserID: "u-alice"}); err != nil || res.Turn == nil {
		e.t.Fatalf("start %q = %+v, %v", msg, res, err)
	}
	return e.next()
}

func (e *busyEnv) next() *busyTurn {
	e.t.Helper()
	select {
	case bt := <-e.r.started:
		time.Sleep(20 * time.Millisecond) // the coordinator takes over the started turn
		return bt
	case <-time.After(5 * time.Second):
		e.t.Fatal("no turn started")
		return nil
	}
}

func (e *busyEnv) queued(in turn.StartTurnInput) {
	e.t.Helper()
	if res, err := e.send(in); err != nil || res.Queued == nil || res.Turn != nil || res.Steer != nil || res.Queued.Held {
		e.t.Fatalf("send %q = %+v, %v, want it queued", in.Message, res, err)
	}
}

func (e *busyEnv) messages() []string {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	var turns []protocol.TurnRecord
	for _, tr := range e.store.turns {
		turns = append(turns, tr)
	}
	slices.SortFunc(turns, func(a, b protocol.TurnRecord) int { return a.TurnIndex - b.TurnIndex })
	var out []string
	for _, tr := range turns {
		out = append(out, tr.UserMessage)
	}
	return out
}

func (e *busyEnv) want(want ...string) {
	e.t.Helper()
	if got := e.messages(); !slices.Equal(got, want) {
		e.t.Fatalf("turns = %q, want %q", got, want)
	}
}

// Whatever the running turn does with a message it does not take, the message runs right after it.
func TestMessageToABusyThreadIsNeverRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		exec   bool
		closed bool
		err    error
	}{
		"codex exec takes no input":     {exec: true},
		"the turn closes its input":     {closed: true},
		"the agent refuses the message": {err: fmt.Errorf("%w: not now", harness.ErrInputRefused)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newBusyEnv(t, tc.exec)
			e.start("go").set(tc.closed, tc.err)
			e.queued(turn.StartTurnInput{Message: "one", UserID: "u-alice"})
			e.queued(turn.StartTurnInput{Message: "/two", UserID: "u-alice"})
			e.queued(turn.StartTurnInput{Message: "three", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "th-x"}})
			for range 3 {
				e.r.finish <- struct{}{}
				e.next()
			}
			e.want("go", "one", "/two", "three")
		})
	}
}

// Without a wait: nobody has to hold the line until the turn ends.
func TestMessageToExecIsQueuedAtOnce(t *testing.T) {
	e := newBusyEnv(t, true)
	e.start("go")
	at := time.Now()
	e.queued(turn.StartTurnInput{Message: "one", UserID: "u-alice"})
	if d := time.Since(at); d > time.Second {
		t.Fatalf("queued after %s", d)
	}
}

// Another person's message waits for a turn of its own. The person whose turn it is can go on adding to
// it, but nobody passes a message of their own.
func TestAnotherPersonsMessageWaits(t *testing.T) {
	e := newBusyEnv(t, false)
	live := e.start("go")
	e.queued(turn.StartTurnInput{Message: "from bob", UserID: "u-bob"})
	if res, err := e.send(turn.StartTurnInput{Message: "also this", UserID: "u-alice"}); err != nil || res.Steer == nil {
		t.Fatalf("alice's own turn = %+v, %v, want a steer", res, err)
	}
	live.set(false, harness.ErrInputRefused)
	e.queued(turn.StartTurnInput{Message: "alice 2", UserID: "u-alice"})
	live.set(false, nil)
	e.queued(turn.StartTurnInput{Message: "alice 3", UserID: "u-alice"})
	for range 2 {
		e.r.finish <- struct{}{}
		e.next()
	}
	e.want("go", "from bob", "alice 2\n\nalice 3")
}

// The agent took the bytes and never said so: queueing the message could deliver it twice.
func TestUnconfirmedMessageIsNotQueued(t *testing.T) {
	e := newBusyEnv(t, false)
	e.start("go").set(false, harness.ErrInputUnknown)
	if res, err := e.send(turn.StartTurnInput{Message: "one", UserID: "u-alice"}); !errors.Is(err, harness.ErrInputUnknown) || res.Queued != nil {
		t.Fatalf("send = %+v, %v, want ErrInputUnknown", res, err)
	}
}

// A plan needs an idle thread: it is refused while a turn runs and while messages wait.
func TestPlanIsNeverQueued(t *testing.T) {
	e := newBusyEnv(t, true)
	e.start("go")
	plan := true
	for _, waiting := range []bool{false, true} {
		if waiting {
			e.queued(turn.StartTurnInput{Message: "one", UserID: "u-alice"})
		}
		if res, err := e.send(turn.StartTurnInput{Message: "plan it", UserID: "u-alice", PlanMode: &plan}); !errors.Is(err, turn.ErrPlanNeedsIdle) || res.Queued != nil {
			t.Fatalf("plan, waiting %v = %+v, %v", waiting, res, err)
		}
	}
}

// A queued message runs with the model and settings it was sent with.
func TestQueuedMessageKeepsItsSettings(t *testing.T) {
	e := newBusyEnv(t, true)
	e.start("go")
	fast := true
	e.queued(turn.StartTurnInput{Message: "one", UserID: "u-alice", ModelKey: "claude-sonnet-5-6", FastMode: &fast})
	e.r.finish <- struct{}{}
	e.next()
	if th, _ := e.store.GetThread(context.Background(), busyThread); th.ModelKey != "claude-sonnet-5-6" || !th.FastMode {
		t.Fatalf("ran with %s, fast %v", th.ModelKey, th.FastMode)
	}
}

// Steering starts no turn, and what the running turn doesn't take runs next.
func TestSteerOrQueue(t *testing.T) {
	e := newBusyEnv(t, true)
	ctx := context.Background()
	in := turn.StartTurnInput{Message: "one", UserID: "u-alice"}
	if res, err := e.coord.SteerOrQueue(ctx, busyThread, in); !errors.Is(err, turn.ErrNoActiveTurn) || res.Turn != nil {
		t.Fatalf("idle = %+v, %v, want ErrNoActiveTurn", res, err)
	}
	e.start("go")
	if res, err := e.coord.SteerOrQueue(ctx, busyThread, in); err != nil || res.Queued == nil {
		t.Fatalf("exec = %+v, %v, want it queued", res, err)
	}
	e.r.finish <- struct{}{}
	e.next()
	e.want("go", "one")
}
