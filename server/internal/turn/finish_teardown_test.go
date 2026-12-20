package turn_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type gatedDriveSyncer struct {
	mu      sync.Mutex
	calls   int
	started chan struct{}
	release chan struct{}
}

func (g *gatedDriveSyncer) SyncSandboxPull(context.Context, target.ExecutionTarget, string, string, string) (int, error) {
	return 0, nil
}

func (g *gatedDriveSyncer) SyncSandboxPush(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, error) {
	return 0, nil
}

func (g *gatedDriveSyncer) SyncSandboxBidirectional(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, int, error) {
	g.mu.Lock()
	g.calls++
	call := g.calls
	g.mu.Unlock()
	if call == 1 {
		close(g.started)
		<-g.release
	}
	return 1, 0, nil
}

func (g *gatedDriveSyncer) ClearDisallowedSandboxDrive(context.Context, target.ExecutionTarget, string, bool) (bool, error) {
	return false, nil
}

// TON-283: finishTurn must run m.beforeRelease() (Cloud Drive sync + git push) and release
// resources BEFORE emitting turn_completed / setting ThreadStatusIdle / broadcasting idle, so
// follow-up messages sent after turn_completed / idle never hit spurious 409 turn_already_active.
func TestCloudTurnTeardownRunsBeforeTurnCompletedAndIdle(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)
	e := newCloudTurnEnv(t, remote, nil)

	// Attach a captain to th-cloud so syncCloudDriveTurnEnd runs inside m.beforeRelease().
	e.f.store.mu.Lock()
	th := e.f.store.threads["th-cloud"]
	th.CaptainID = "cap-teardown"
	e.f.store.threads["th-cloud"] = th
	e.f.store.threads["cap-teardown"] = protocol.Thread{
		ID: "cap-teardown", WorkspaceID: th.WorkspaceID, IsCaptain: true,
		Visibility: "workspace", Title: "Captain", Harness: protocol.HarnessClaudeCode,
	}
	e.f.store.mu.Unlock()

	syncer := &gatedDriveSyncer{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	e.coord.SetDriveSyncer(syncer)

	first, err := e.coord.SendOrSteer(ctx, "th-cloud", turn.StartTurnInput{Message: "first turn"})
	if err != nil || first.Turn == nil {
		t.Fatalf("first SendOrSteer: %+v err=%v", first, err)
	}

	// Wait until harness exited and m.beforeRelease() (Drive sync) is actively executing.
	select {
	case <-syncer.started:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for turn-end Drive sync to start")
	}

	// Give any premature emission a brief moment so a broken ordering surfaces deterministically.
	time.Sleep(50 * time.Millisecond)

	// While m.beforeRelease() is still running, the turn must NOT look idle or completed!
	e.bc.mu.Lock()
	for _, ev := range e.bc.threadEv {
		if ev.Event.Type == "turn_completed" && ev.TurnID == first.Turn.ID {
			e.bc.mu.Unlock()
			close(syncer.release)
			t.Fatal("turn_completed was emitted BEFORE m.beforeRelease() finished")
		}
	}
	for _, ev := range e.bc.wsEv {
		if ev.Type == "thread.updated" && ev.ThreadID == "th-cloud" && ev.Thread != nil && ev.Thread.Status == protocol.ThreadStatusIdle {
			e.bc.mu.Unlock()
			close(syncer.release)
			t.Fatal("thread.updated (status: idle) was broadcast BEFORE m.beforeRelease() finished")
		}
	}
	e.bc.mu.Unlock()

	curThread, err := e.f.store.GetThread(ctx, "th-cloud")
	if err != nil {
		close(syncer.release)
		t.Fatal(err)
	}
	if curThread.Status != protocol.ThreadStatusRunning {
		close(syncer.release)
		t.Fatalf("thread status during beforeRelease = %s, want running", curThread.Status)
	}

	// Release teardown, wait for turn_completed (NOT WaitThreadIdle!), and immediately send follow-up.
	close(syncer.release)
	deadline := time.Now().Add(10 * time.Second)
	sawCompleted := false
	for !sawCompleted && time.Now().Before(deadline) {
		e.bc.mu.Lock()
		for _, ev := range e.bc.threadEv {
			if ev.Event.Type == "turn_completed" && ev.TurnID == first.Turn.ID {
				sawCompleted = true
				break
			}
		}
		e.bc.mu.Unlock()
		if !sawCompleted {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !sawCompleted {
		t.Fatal("timed out waiting for turn_completed after teardown finished")
	}

	// Immediate follow-up right as turn_completed arrives must NEVER return 409 ErrTurnAlreadyActive!
	second, err := e.coord.SendOrSteer(ctx, "th-cloud", turn.StartTurnInput{Message: "follow-up right after turn_completed"})
	if err != nil {
		t.Fatalf("follow-up SendOrSteer right after turn_completed failed: %v", err)
	}
	if second.Turn == nil || second.Turn.ID == first.Turn.ID {
		t.Fatalf("expected a new turn for follow-up, got %+v", second)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatalf("WaitThreadIdle(second): %v", err)
	}
}

// TON-283: When a turn's input stream has closed (!canSteer) while the turn is still finishing
// (IsTurnActive), SendOrSteer must wait briefly via waitTurnSettled before calling StartTurn
// instead of immediately failing with spurious 409 ErrTurnAlreadyActive.
func TestSendOrSteerWaitsForClosingTurnWithClosedInput(t *testing.T) {
	store := newMemStore()
	store.threads["thr-closing"] = protocol.Thread{
		ID:          "thr-closing",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Closing",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	releaseFirst := make(chan struct{})
	firstStarted := make(chan struct{})
	var firstTurn *inputGatedTurn
	var starts atomic.Int32

	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			n := starts.Add(1)
			ft := &steerableFakeTurn{
				steers: map[string]string{}, consumed: map[string]bool{},
				cb: cb, turnID: req.TurnID, done: make(chan struct{}),
			}
			gt := &inputGatedTurn{steerableFakeTurn: ft}
			if n == 1 {
				firstTurn = gt
				close(firstStarted)
				go func() {
					<-releaseFirst
					ft.out = &harness.TurnOutcome{}
					close(ft.done)
				}()
			} else {
				ft.out = &harness.TurnOutcome{}
				close(ft.done)
			}
			return ft
		},
	})
	wrapped := &wrapRunner{
		inner: reg,
		wrap: func(a harness.ActiveTurn) harness.ActiveTurn {
			if starts.Load() == 1 && firstTurn != nil {
				return firstTurn
			}
			return a
		},
	}
	reg2 := harness.NewRegistry(nil)
	reg2.Register(wrapped)

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg2, nil, nil)
	first, err := coord.SendOrSteer(context.Background(), "thr-closing", turn.StartTurnInput{Message: "one"})
	if err != nil || first.Turn == nil {
		t.Fatalf("first SendOrSteer: %+v err=%v", first, err)
	}
	select {
	case <-firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first turn did not start")
	}

	// Simulate closing input right before process exits: AcceptsInput() is false, slot still held,
	// and the turn finishes 120ms later.
	firstTurn.closed.Store(true)
	go func() {
		time.Sleep(120 * time.Millisecond)
		close(releaseFirst)
	}()

	second, err := coord.SendOrSteer(context.Background(), "thr-closing", turn.StartTurnInput{Message: "two"})
	if err != nil {
		t.Fatalf("SendOrSteer on closing turn must wait and start next turn, got err=%v", err)
	}
	if second.Turn == nil || second.Turn.ID == first.Turn.ID {
		t.Fatalf("expected new turn after closing turn settled, got %+v", second)
	}
	if err := coord.WaitThreadIdle(context.Background(), "thr-closing"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	if starts.Load() != 2 {
		t.Fatalf("harness starts = %d, want 2", starts.Load())
	}
}
