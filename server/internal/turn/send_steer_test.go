package turn_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// inputGatedTurn is a steerable fake whose input stream can be closed (like Claude Code's
// stdin after its final `result`).
type inputGatedTurn struct {
	*steerableFakeTurn
	closed atomic.Bool
}

func (a *inputGatedTurn) AcceptsInput() bool { return !a.closed.Load() }

// A message sent while a turn is live (e.g. Claude waiting on background subagents after an
// intermediate `result`, thread looking idle/awaiting_plan) is routed into that turn as a steer
// instead of failing with turn_already_active, and does not touch plan mode or start a turn.
func TestSendOrSteerRoutesToLiveTurn(t *testing.T) {
	store := newMemStore()
	store.threads["thr-ss"] = protocol.Thread{
		ID:          "thr-ss",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "T",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		PlanMode:    true,
		Status:      protocol.ThreadStatusIdle,
	}
	release := make(chan struct{})
	var fake *inputGatedTurn
	var starts atomic.Int32
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			starts.Add(1)
			ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			fake = &inputGatedTurn{steerableFakeTurn: ft}
			go func() {
				<-release
				ft.out = &harness.TurnOutcome{}
				close(ft.done)
			}()
			return ft
		},
	})
	// The runner returns the embedded fake; wrap it so the coordinator sees AcceptsInput.
	wrapped := &wrapRunner{inner: reg, wrap: func(a harness.ActiveTurn) harness.ActiveTurn { return fake }}
	reg2 := harness.NewRegistry(nil)
	reg2.Register(wrapped)

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg2, nil, nil)
	first, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "Plan it"})
	if err != nil || first.Turn == nil || first.Steer != nil {
		t.Fatalf("first send should start a turn: %+v err=%v", first, err)
	}
	// The thread looks idle/awaiting_plan to the UI while the turn waits on subagents.
	_ = store.UpdateThreadStatus(context.Background(), "thr-ss", protocol.ThreadStatusAwaitingPlan)

	planFalse := false
	second, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "Also check tests", PlanMode: &planFalse})
	if err != nil {
		t.Fatalf("send while active must not fail: %v", err)
	}
	if second.Steer == nil || second.Turn != nil || second.Steer.TurnID != first.Turn.ID || second.Steer.SteerID == "" {
		t.Fatalf("send while active should steer the live turn: %+v", second)
	}
	if got := fake.steers[second.Steer.SteerID]; got != "Also check tests" {
		t.Fatalf("steer text not delivered to harness: %q", got)
	}
	if starts.Load() != 1 {
		t.Fatalf("steering must not start a new turn, starts=%d", starts.Load())
	}
	if thr, _ := store.GetThread(context.Background(), "thr-ss"); !thr.PlanMode {
		t.Fatalf("steering must not flip the thread out of plan mode")
	}

	// Input closed (turn finishing): no steer; StartTurn still conflicts while the slot is held.
	fake.closed.Store(true)
	if _, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "late"}); !errors.Is(err, turn.ErrTurnAlreadyActive) {
		t.Fatalf("expected ErrTurnAlreadyActive when the live turn cannot take input, got %v", err)
	}

	close(release)
	_ = coord.WaitThreadIdle(context.Background(), "thr-ss")
	third, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "next"})
	if err != nil || third.Turn == nil {
		t.Fatalf("after the turn ends a send starts a new turn: %+v err=%v", third, err)
	}
	_ = coord.CancelTurn(context.Background(), "thr-ss")
}

type wrapRunner struct {
	inner *harness.Registry
	wrap  func(harness.ActiveTurn) harness.ActiveTurn
}

func (w *wrapRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (w *wrapRunner) StartTurn(ctx context.Context, tgt target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	act, err := w.inner.GetOrDefault(protocol.HarnessClaudeCode).StartTurn(ctx, tgt, req, cb)
	if err != nil {
		return nil, err
	}
	return w.wrap(act), nil
}

// Two concurrent POST /turns on an idle thread must never conflict: one starts the turn
// and the second waits for the launch and steers into it.
func TestConcurrentSendOrSteerNeverReturnsConflict(t *testing.T) {
	store := newMemStore()
	store.threads["thr-race"] = protocol.Thread{
		ID: "thr-race", WorkspaceID: "default", Title: "race", TargetID: "local-target", Cwd: "/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle,
	}
	release := make(chan struct{})
	var starts atomic.Int32
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			starts.Add(1)
			ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			go func() {
				<-release
				ft.out = &harness.TurnOutcome{}
				close(ft.done)
			}()
			return ft
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	var wg sync.WaitGroup
	results := make([]turn.SendResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = coord.SendOrSteer(context.Background(), "thr-race", turn.StartTurnInput{Message: "msg"})
		}(i)
	}
	wg.Wait()
	close(release)
	_ = coord.WaitThreadIdle(context.Background(), "thr-race")

	var started, steered int
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("SendOrSteer[%d] failed: %v", i, errs[i])
		}
		if results[i].Turn != nil {
			started++
		}
		if results[i].Steer != nil {
			steered++
		}
	}
	if started != 1 || steered != 1 || starts.Load() != 1 {
		t.Fatalf("expected 1 start + 1 steer, got started=%d steered=%d starts=%d", started, steered, starts.Load())
	}
}
