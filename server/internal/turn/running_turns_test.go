package turn_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A deletion answers before it stops anything. A turn that starts after it, in a restored thread, is not its business.
func TestOnlyTheTurnsOfThatMomentAreStopped(t *testing.T) {
	store := newMemStore()
	store.targets["dev"] = protocol.ExecutionTarget{ID: "dev", Name: "laptop", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "dev", Cwd: t.TempDir(), Title: "t", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
	first, second := &backgroundTurn{done: make(chan struct{})}, &backgroundTurn{done: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(backgroundRunner{first})
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := func() {
		t.Helper()
		if _, err := c.StartTurn(ctx, "th", turn.StartTurnInput{Message: "go"}); err != nil {
			t.Fatal(err)
		}
		for c.ActiveHarnessTurn("th") == nil {
			if ctx.Err() != nil {
				t.Fatal("the turn does not start")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	start()
	running := c.RunningTurns([]string{"th", "idle"})
	if len(running) != 1 || running[0].ThreadID != "th" {
		t.Fatalf("running: %+v", running)
	}
	if err := running[0].StopAll(ctx); err != nil || first.interrupted.Load() != 0 || first.cancelled.Load() == 0 {
		t.Fatalf("stop: %v, interrupted %d, cancelled %d", err, first.interrupted.Load(), first.cancelled.Load())
	}
	if err := running[0].Wait(ctx); err != nil {
		t.Fatal(err)
	}
	reg.Register(backgroundRunner{second})
	start()
	if err := running[0].StopAll(ctx); !errors.Is(err, turn.ErrNoActiveTurn) || second.cancelled.Load() != 0 || !c.IsTurnActive("th") {
		t.Fatalf("the later turn was stopped: %v", err)
	}
	if err := c.StopAll(ctx, "th"); err != nil {
		t.Fatal(err)
	}
	_ = c.WaitThreadIdle(ctx, "th")
}
