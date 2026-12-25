package turn_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// backgroundTurn has a background command: a first Stop ends only what its main agent does.
type backgroundTurn struct {
	done        chan struct{}
	interrupted atomic.Int32
	cancelled   atomic.Int32
}

func (b *backgroundTurn) Steer(context.Context, string) error { return nil }
func (b *backgroundTurn) InterruptMain(context.Context) (bool, error) {
	b.interrupted.Add(1)
	return true, nil
}
func (b *backgroundTurn) Cancel(context.Context) error {
	if b.cancelled.Add(1) == 1 {
		close(b.done)
	}
	return nil
}
func (b *backgroundTurn) Wait() (*harness.TurnOutcome, error) {
	<-b.done
	return nil, context.Canceled
}

type backgroundRunner struct{ t *backgroundTurn }

func (r backgroundRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (r backgroundRunner) StartTurn(context.Context, target.ExecutionTarget, harness.TurnRequest, harness.Callbacks) (harness.ActiveTurn, error) {
	return r.t, nil
}

// Stop keeps the background work of a turn. The work of a deleted thread ends as a whole.
func TestStopAllEndsBackgroundWorkToo(t *testing.T) {
	store := newMemStore()
	store.targets["dev"] = protocol.ExecutionTarget{ID: "dev", Name: "laptop", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "dev", Cwd: t.TempDir(), Title: "t", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
	live := &backgroundTurn{done: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(backgroundRunner{live})
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.StartTurn(ctx, "th", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	for c.ActiveHarnessTurn("th") == nil { // a Stop while it starts ends everything
		if ctx.Err() != nil {
			t.Fatal("the turn does not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := c.CancelTurn(ctx, "th"); err != nil || live.interrupted.Load() != 1 {
		t.Fatalf("stop: %v, interrupted %d times", err, live.interrupted.Load())
	}
	if live.cancelled.Load() != 0 || !c.IsTurnActive("th") {
		t.Fatal("Stop ended the background work")
	}
	if err := c.StopAll(ctx, "th"); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(ctx, "th"); err != nil || live.cancelled.Load() == 0 {
		t.Fatalf("the background work goes on: %v", err)
	}
}
