package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestImplicitPlanCapture covers when a plan-mode turn that ended without ExitPlanMode may be
// turned into a plan card: never for claude-code (it has a real ExitPlanMode tool), and for
// other harnesses only for a clean turn whose final message actually looks like a plan.
func TestImplicitPlanCapture(t *testing.T) {
	interim := "Three exploration agents are running in parallel. I'll write the plan once they report back."
	realPlan := "# Auth plan\n- Add middleware\n- Add tests"

	cases := []struct {
		name       string
		harness    protocol.HarnessID
		finalText  string
		cancelled  bool
		openTask   bool
		wantPlan   bool
		wantStatus protocol.ThreadStatus
	}{
		{name: "claude-code interim chatter", harness: protocol.HarnessClaudeCode, finalText: interim},
		{name: "claude-code even with a plan-shaped message", harness: protocol.HarnessClaudeCode, finalText: realPlan},
		{name: "codex short chatter", harness: protocol.HarnessCodex, finalText: interim},
		{name: "codex markdown plan", harness: protocol.HarnessCodex, finalText: realPlan, wantPlan: true},
		{name: "codex long prose", harness: protocol.HarnessCodex, finalText: strings.Repeat("Change the handler. ", 15), wantPlan: true},
		{name: "opencode cancelled", harness: protocol.HarnessOpenCode, finalText: realPlan, cancelled: true},
		{name: "codex with background work still running", harness: protocol.HarnessCodex, finalText: realPlan, openTask: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			threadID := "thr-implicit"
			store.threads[threadID] = protocol.Thread{
				ID:          threadID,
				WorkspaceID: "default",
				TargetID:    "local-target",
				Cwd:         "/tmp/repo",
				Harness:     tc.harness,
				ModelKey:    "m",
				PlanMode:    true,
				Status:      protocol.ThreadStatusIdle,
			}
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{
				id: tc.harness,
				run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
					cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: tc.finalText})
					if tc.openTask {
						cb.OnEvent(protocol.StreamEvent{Type: "task_started", TurnID: req.TurnID, TaskID: "bg-1", Title: "Explore"})
					}
					return &harness.TurnOutcome{FinalText: tc.finalText, Cancelled: tc.cancelled}, nil
				},
			})
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
			if _, err := coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "Plan it"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			_ = coord.WaitThreadIdle(context.Background(), threadID)

			blocks, _ := store.ListBlocks(context.Background(), threadID)
			gotPlan := false
			for _, b := range blocks {
				if b.Kind == protocol.BlockKindPlan {
					gotPlan = true
				}
			}
			if gotPlan != tc.wantPlan {
				t.Fatalf("plan block created=%v, want %v", gotPlan, tc.wantPlan)
			}
			thr, _ := store.GetThread(context.Background(), threadID)
			if tc.wantPlan && thr.Status != protocol.ThreadStatusAwaitingPlan {
				t.Fatalf("expected awaiting_plan, got %s", thr.Status)
			}
			if !tc.wantPlan && thr.Status == protocol.ThreadStatusAwaitingPlan {
				t.Fatalf("thread must not await a plan that was never proposed")
			}
		})
	}
}

type gatedCreateTurnStore struct {
	*memStore
	onCreate func()
}

func (s *gatedCreateTurnStore) StartThreadTurn(ctx context.Context, rec protocol.TurnRecord, queued []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	if s.onCreate != nil {
		s.onCreate()
	}
	return s.memStore.StartThreadTurn(ctx, rec, queued, settings)
}

// TON-305(3a): endPlanningTurn and EmitActionCard must read managedTurn fields under c.mu.RLock
// so concurrent calls while StartTurn populates the placeholder slot never data-race under -race.
func TestEndPlanningTurnAndEmitActionCardRaceWithStartTurn(t *testing.T) {
	for iter := 0; iter < 10; iter++ {
		enteredCreate := make(chan struct{}, 1)
		releaseCreate := make(chan struct{})

		base := newMemStore()
		threadID := "thr-race-mt"
		base.threads[threadID] = protocol.Thread{
			ID:          threadID,
			WorkspaceID: "default",
			TargetID:    "local-target",
			Cwd:         "/tmp/repo",
			Harness:     protocol.HarnessClaudeCode,
			ModelKey:    "m",
			PlanMode:    true,
			Status:      protocol.ThreadStatusIdle,
		}
		base.blocks[threadID] = map[string]protocol.ChatBlock{
			"plan-1": {
				ID:       "plan-1",
				ThreadID: threadID,
				TurnID:   "turn-old",
				Kind:     protocol.BlockKindPlan,
				PlanID:   "plan-1",
				Status:   string(protocol.PlanProposed),
				Markdown: "# Plan\n- Step 1",
			},
		}
		store := &gatedCreateTurnStore{
			memStore: base,
			onCreate: func() {
				select {
				case enteredCreate <- struct{}{}:
				default:
				}
				<-releaseCreate
			},
		}

		reg := harness.NewRegistry(nil)
		reg.Register(&fakeRunner{
			id: protocol.HarnessClaudeCode,
			run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				return &harness.TurnOutcome{}, nil
			},
		})
		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

		startDone := make(chan error, 1)
		go func() {
			_, err := coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "start"})
			startDone <- err
		}()

		<-enteredCreate

		// Hammer EmitActionCard and DecidePlan (which calls endPlanningTurn) right as StartTurn
		// finishes CreateTurn and writes placeholder.turnID / planMode / normalizer under c.mu.
		var wg sync.WaitGroup
		stop := make(chan struct{})
		for g := 0; g < 2; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
						_ = coord.EmitActionCard(context.Background(), threadID, map[string]any{"requestId": "req-1"})
						_ = coord.DecidePlan(context.Background(), threadID, "plan-1", protocol.PlanDecisionApprove, "", "")
					}
				}
			}()
		}

		time.Sleep(2 * time.Millisecond)
		close(releaseCreate)
		if err := <-startDone; err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("StartTurn: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
		close(stop)
		wg.Wait()
		_ = coord.WaitThreadIdle(context.Background(), threadID)
	}
}
