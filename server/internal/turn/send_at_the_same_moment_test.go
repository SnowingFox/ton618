package turn_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// askedPeer runs no turn. The first time it is asked, something else happens before it answers.
type askedPeer struct {
	drainingPeer
	asked atomic.Bool
	first func()
}

func (p *askedPeer) ActiveTurnID(string) string {
	if p.asked.CompareAndSwap(false, true) {
		p.first()
	}
	return ""
}

func (p *askedPeer) DrainingTurnCount() int { return 0 }

// Two messages reach an idle thread at the same moment (TON-461). The second one looks for a turn and sees none, then
// the first one starts its turn. The second one joins that turn at once: it is not one that is ending.
func TestAMessageJoinsATurnThatHasJustStarted(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	store.threads["thr-same"] = protocol.Thread{ID: "thr-same", WorkspaceID: "default", Title: "same moment", TargetID: "local-target", Cwd: "/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
	release := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
		go func() {
			<-release
			ft.out = &harness.TurnOutcome{}
			close(ft.done)
		}()
		return ft
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	var first turn.SendResult
	coord.SetPeerProxy(&askedPeer{first: func() {
		var err error
		if first, err = coord.SendOrSteer(ctx, "thr-same", turn.StartTurnInput{Message: "first"}); err != nil {
			t.Errorf("the first message: %v", err)
		}
	}})
	began := time.Now()
	second, err := coord.SendOrSteer(ctx, "thr-same", turn.StartTurnInput{Message: "second"})
	took := time.Since(began)
	close(release)
	_ = coord.WaitThreadIdle(ctx, "thr-same")
	if err != nil || first.Turn == nil || second.Steer == nil || second.Steer.TurnID != first.Turn.ID {
		t.Fatalf("after %v the second message is %+v, %v; want it in the turn of the first, %+v", took, second, err, first)
	}
}
