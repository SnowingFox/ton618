package turn_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// gatedGetThreadStore blocks the first GetThread after `arm` until `release` closes: the plan
// request's typed-mention resolution reads the thread there, after any early idle check.
type gatedGetThreadStore struct {
	*memStore
	mu      sync.Mutex
	armed   bool
	entered chan struct{}
	release chan struct{}
}

func (s *gatedGetThreadStore) arm() {
	s.mu.Lock()
	s.armed = true
	s.mu.Unlock()
}

func (s *gatedGetThreadStore) GetThread(ctx context.Context, id string) (protocol.Thread, error) {
	s.mu.Lock()
	hold := s.armed
	s.armed = false
	s.mu.Unlock()
	if hold {
		close(s.entered)
		<-s.release
	}
	return s.memStore.GetThread(ctx, id)
}

// TestPlanRequestNeverJoinsATurnThatStartsDuringPreparation (TON-349 review v3 H2): a normal
// turn that starts while a plan request is still being prepared (typed-mention resolution) must
// make the plan fail with ErrPlanNeedsIdle. The plan never reaches a steer or the preparing queue.
func TestPlanRequestNeverJoinsATurnThatStartsDuringPreparation(t *testing.T) {
	base := newMemStore()
	base.threads["crew-1"] = protocol.Thread{
		ID: "crew-1", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp/repo",
		Title: "Crew", Harness: protocol.HarnessClaudeCode, CaptainID: "cap-1", Status: protocol.ThreadStatusIdle,
	}
	store := &gatedGetThreadStore{memStore: base, entered: make(chan struct{}), release: make(chan struct{})}
	release := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx := context.Background()
	t.Cleanup(func() { close(release) })

	plan := true
	store.arm()
	type result struct {
		res turn.SendResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		// A typed mention makes the plan read the thread (the gate holds it there).
		res, err := coord.SendOrSteer(ctx, "crew-1", turn.StartTurnInput{Message: "Assess @thread:TH-9 first", PlanMode: &plan})
		done <- result{res, err}
	}()
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("plan request never reached typed-mention resolution")
	}

	// Meanwhile an ordinary turn starts on the thread.
	if _, err := coord.StartTurn(ctx, "crew-1", turn.StartTurnInput{Message: "Run the migration"}); err != nil {
		t.Fatalf("ordinary turn: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for coord.ActiveTurnID("crew-1") == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	close(store.release)

	select {
	case r := <-done:
		if !errors.Is(r.err, turn.ErrPlanNeedsIdle) {
			t.Fatalf("plan during a turn that started meanwhile: res=%+v err=%v, want ErrPlanNeedsIdle", r.res, r.err)
		}
		if r.res.Steer != nil {
			t.Fatalf("plan was steered into the ordinary turn: %+v", r.res.Steer)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("plan request never returned")
	}
}
