package turn_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// pauseOnClaimStore wraps queueMemStore to pause DrainThreadQueue right AFTER ClaimThreadQueuedRun
// commits (when the DB queue is empty!) so tests can deterministically inject racing SendOrQueue /
// StartTurn calls into the exact historical jump-ahead window (TON-306).
type pauseOnClaimStore struct {
	*queueMemStore
	mu           sync.Mutex
	armOnce      bool
	claimed      chan struct{}
	releaseClaim chan struct{}
}

func (s *pauseOnClaimStore) ClaimThreadQueuedRun(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error) {
	run, err := s.queueMemStore.ClaimThreadQueuedRun(ctx, threadID)
	if err != nil || len(run) == 0 {
		return run, err
	}
	s.mu.Lock()
	armed := s.armOnce
	s.armOnce = false
	claimed := s.claimed
	release := s.releaseClaim
	s.mu.Unlock()
	if armed {
		close(claimed)
		<-release
	}
	return run, nil
}

func newPausingWorkstreamEnv(t *testing.T) (*workstreamEnv, *pauseOnClaimStore) {
	t.Helper()
	base := newWorkstreamEnv(t)
	ps := &pauseOnClaimStore{
		queueMemStore: base.store,
		claimed:       make(chan struct{}),
		releaseClaim:  make(chan struct{}),
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		base.mu.Lock()
		base.prompts = append(base.prompts, req.Prompt)
		base.mu.Unlock()
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
		base.started <- req.TurnID
		go func() {
			select {
			case <-base.release:
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
			ft.out = &harness.TurnOutcome{FinalText: "ok"}
			close(ft.done)
		}()
		return ft
	}})
	base.coord = turn.NewCoordinator(ps, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, base.bc, nil)
	base.coord.SetWorkstreamPeopleProvider(func(context.Context, protocol.Thread) []turn.WorkstreamPerson {
		return []turn.WorkstreamPerson{
			{UserID: "u-alice", Name: "Alice", Owner: true},
			{UserID: "u-bob", Name: "Bob"},
			{UserID: "u-cat", Name: "Cat"},
		}
	})
	return base, ps
}

// TON-306: while DrainThreadQueue has committed ClaimThreadQueuedRun (leaving the DB queue empty)
// and has not yet launched the drained turn, a racing SendOrQueue from newcomer Cat MUST NOT jump
// ahead of Bob's drained queued turn.
func TestWorkstreamDrainPreventsSendOrQueueJumpAhead(t *testing.T) {
	e, ps := newPausingWorkstreamEnv(t)
	ctx := context.Background()

	// 1. Alice starts turn 1.
	res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "alice first", UserID: "u-alice"})
	if err != nil || res.Turn == nil {
		t.Fatalf("alice start: %+v %v", res, err)
	}
	e.waitStarted(t)

	// 2. Bob enqueues while Alice runs.
	resB, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "bob queued", UserID: "u-bob"})
	if err != nil || resB.Queued == nil {
		t.Fatalf("bob queue: %+v %v", resB, err)
	}

	// 3. Arm claim pause, then finish Alice's turn so DrainThreadQueue claims Bob and pauses with DB queue empty.
	ps.mu.Lock()
	ps.armOnce = true
	ps.mu.Unlock()
	e.release <- struct{}{}

	select {
	case <-ps.claimed:
	case <-time.After(5 * time.Second):
		t.Fatal("DrainThreadQueue did not reach ClaimThreadQueuedRun")
	}

	// 4. Cat sends concurrently while DB queue is empty and DrainThreadQueue is mid-claim.
	catDone := make(chan turn.QueueResult, 1)
	catErr := make(chan error, 1)
	go func() {
		r, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "cat newcomer", UserID: "u-cat"})
		if err != nil {
			catErr <- err
			return
		}
		catDone <- r
	}()

	// Give Cat time to hit the per-thread drain mutex; Cat must not bypass into a started turn.
	time.Sleep(40 * time.Millisecond)
	select {
	case <-e.started:
		t.Fatal("newcomer Cat started a turn ahead of drained Bob")
	default:
	}

	// 5. Release DrainThreadQueue: Bob MUST start turn 2, and Cat MUST be queued behind Bob.
	close(ps.releaseClaim)
	e.waitStarted(t)

	select {
	case err := <-catErr:
		t.Fatalf("cat SendOrQueue error: %v", err)
	case r := <-catDone:
		if r.Queued == nil || r.Turn != nil {
			t.Fatalf("cat must be queued behind Bob, got %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cat SendOrQueue did not complete")
	}

	// Finish Bob's turn -> Cat drains as turn 3.
	e.release <- struct{}{}
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitAllIdle(ctx); err != nil {
		t.Fatalf("WaitAllIdle: %v", err)
	}

	got := e.turnUsers()
	want := []string{"u-alice", "u-bob", "u-cat"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("turn order = %v, want strict FIFO %v", got, want)
	}
}

// TON-306: reserving c.active[threadID] BEFORE ClaimThreadQueuedRun also blocks direct StartTurn
// callers from stealing the slot mid-drain.
func TestWorkstreamDrainPreventsDirectStartTurnJumpAhead(t *testing.T) {
	e, ps := newPausingWorkstreamEnv(t)
	ctx := context.Background()

	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "alice", UserID: "u-alice"}); err != nil {
		t.Fatalf("alice: %v", err)
	}
	e.waitStarted(t)
	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "bob", UserID: "u-bob"}); err != nil {
		t.Fatalf("bob: %v", err)
	}

	ps.mu.Lock()
	ps.armOnce = true
	ps.mu.Unlock()
	e.release <- struct{}{}

	select {
	case <-ps.claimed:
	case <-time.After(5 * time.Second):
		t.Fatal("DrainThreadQueue did not reach ClaimThreadQueuedRun")
	}

	// Direct StartTurn while DrainThreadQueue is mid-claim MUST be rejected with ErrTurnAlreadyActive.
	if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: "direct jump", UserID: "u-cat"}); !errors.Is(err, turn.ErrTurnAlreadyActive) {
		t.Fatalf("direct StartTurn mid-drain = %v, want ErrTurnAlreadyActive", err)
	}

	close(ps.releaseClaim)
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitAllIdle(ctx); err != nil {
		t.Fatalf("WaitAllIdle: %v", err)
	}
	got := e.turnUsers()
	if len(got) != 2 || got[0] != "u-alice" || got[1] != "u-bob" {
		t.Fatalf("turn order = %v, want [u-alice u-bob]", got)
	}
}

type nonSteerableTurn struct {
	done chan struct{}
	out  *harness.TurnOutcome
}

func (n *nonSteerableTurn) Wait() (*harness.TurnOutcome, error) {
	<-n.done
	return n.out, nil
}
func (n *nonSteerableTurn) Steer(context.Context, string) error { return errors.New("unsupported") }
func (n *nonSteerableTurn) Cancel(context.Context) error        { return nil }

type nonSteerableRunner struct {
	id     protocol.HarnessID
	onTurn func(context.Context, harness.TurnRequest) *nonSteerableTurn
}

func (r *nonSteerableRunner) ID() protocol.HarnessID { return r.id }
func (r *nonSteerableRunner) StartTurn(ctx context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	return r.onTurn(ctx, req), nil
}

// TON-306: if Alice's live turn stops accepting steers while Bob is already waiting in the queue,
// Alice's SendOrQueue MUST enqueue behind Bob instead of falling through to StartTurn ahead of Bob.
func TestWorkstreamClosingTurnOwnerCannotJumpAheadOfQueue(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()

	// Use a non-steerable runner so Alice's active turn cannot accept steers.
	reg := harness.NewRegistry(nil)
	reg.Register(&nonSteerableRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest) *nonSteerableTurn {
		e.started <- req.TurnID
		ft := &nonSteerableTurn{done: make(chan struct{})}
		go func() {
			select {
			case <-e.release:
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
			ft.out = &harness.TurnOutcome{FinalText: "ok"}
			close(ft.done)
		}()
		return ft
	}})
	e.coord = turn.NewCoordinator(e.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, e.bc, nil)

	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "alice 1", UserID: "u-alice"}); err != nil {
		t.Fatalf("alice 1: %v", err)
	}
	e.waitStarted(t)
	// Bob queues behind Alice 1.
	resB, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "bob 2", UserID: "u-bob"})
	if err != nil || resB.Queued == nil {
		t.Fatalf("bob queue: %+v %v", resB, err)
	}
	// Alice sends a follow-up while her turn is non-steerable and Bob is queued: MUST queue behind Bob.
	resA2, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "alice 3", UserID: "u-alice"})
	if err != nil || resA2.Queued == nil {
		t.Fatalf("alice follow-up must queue behind Bob when live turn cannot steer, got %+v %v", resA2, err)
	}

	// Finish Alice 1 -> Bob 2 -> Alice 3.
	e.release <- struct{}{}
	e.waitStarted(t)
	e.release <- struct{}{}
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitAllIdle(ctx); err != nil {
		t.Fatalf("WaitAllIdle: %v", err)
	}
	got := e.turnUsers()
	if len(got) != 3 || got[0] != "u-alice" || got[1] != "u-bob" || got[2] != "u-alice" {
		t.Fatalf("turn order = %v, want [u-alice u-bob u-alice]", got)
	}
}
