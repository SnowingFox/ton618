package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestTurnIntentOnTurnAndSteer (TON-176): a "new outcome" command is stored on its turn and
// on turn_started; sent while a turn runs it becomes a steer whose turn_steered event carries
// the intent. The harness only ever gets the plain "New outcome: …" text.
func TestTurnIntentOnTurnAndSteer(t *testing.T) {
	store := newMemStore()
	store.threads["thr-oc"] = protocol.Thread{
		ID: "thr-oc", WorkspaceID: "default", TargetID: "local-target", Title: "Captain", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	}
	release := make(chan struct{})
	running := make(chan struct{})
	var fake *steerableFakeTurn
	var prompts []string
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			prompts = append(prompts, req.Prompt)
			fake = &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			go func() {
				<-release
				fake.out = &harness.TurnOutcome{}
				close(fake.done)
			}()
			close(running)
			return fake
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx := context.Background()

	first, err := coord.SendOrSteer(ctx, "thr-oc", turn.StartTurnInput{Message: "New outcome: cut CI time", Intent: protocol.TurnIntentOutcomeNew})
	if err != nil || first.Turn == nil {
		t.Fatalf("send: %+v %v", first, err)
	}
	waitStarted(t, running)
	if first.Turn.Intent != protocol.TurnIntentOutcomeNew {
		t.Fatalf("turn intent = %q", first.Turn.Intent)
	}

	second, err := coord.SendOrSteer(ctx, "thr-oc", turn.StartTurnInput{Message: "New outcome: fewer flaky tests", Intent: protocol.TurnIntentOutcomeNew})
	if err != nil || second.Steer == nil {
		t.Fatalf("second send should steer: %+v %v", second, err)
	}
	if got := fake.steers[second.Steer.SteerID]; got != "New outcome: fewer flaky tests" {
		t.Fatalf("harness got %q", got)
	}
	fake.consume(second.Steer.SteerID)
	close(release)
	_ = coord.WaitThreadIdle(ctx, "thr-oc")

	if len(prompts) != 1 || prompts[0] == "" || prompts[0][0] == '/' {
		t.Fatalf("harness prompt must be plain text: %q", prompts)
	}
	evs, _ := store.ListEventsAfterSeq(ctx, "thr-oc", 0, 100)
	var started, steered bool
	for _, e := range evs {
		if e.Type == "turn_started" && e.Event.Intent == protocol.TurnIntentOutcomeNew {
			started = true
		}
		if e.Type == "turn_steered" && e.Event.SteerID == second.Steer.SteerID && e.Event.Intent == protocol.TurnIntentOutcomeNew {
			steered = true
		}
	}
	if !started || !steered {
		t.Fatalf("intent on events: turn_started=%v turn_steered=%v", started, steered)
	}
}
