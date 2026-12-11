package turn_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// slowWorktreeTarget blocks EnsureWorktree like a cold `git worktree add` on a remote target.
type slowWorktreeTarget struct {
	stubTarget
	delay time.Duration
}

func (s *slowWorktreeTarget) EnsureWorktree(ctx context.Context, _, branch string) (string, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return "/tmp/wt-" + branch, nil
}

func TestStartTurnReturnsBeforeSlowWorktree(t *testing.T) {
	store := newMemStore()
	store.projects["proj-1"] = protocol.Project{ID: "proj-1", Cwd: "/tmp/repo"}
	store.threads["thr-lat"] = protocol.Thread{ID: "thr-lat", WorkspaceID: "default", TargetID: "local-target", ProjectID: "proj-1",
		Branch: "feat-x", Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}

	cwdCh := make(chan string, 1)
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		cwdCh <- req.Cwd
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &slowWorktreeTarget{delay: 2 * time.Second}}}, reg, nil, nil)

	start := time.Now()
	rec, err := coord.StartTurn(context.Background(), "thr-lat", turn.StartTurnInput{Message: "hi"})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("StartTurn returned in %v", elapsed)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("StartTurn blocked on EnsureWorktree: %v", elapsed)
	}
	if !hasEvent(store, "thr-lat", rec.ID, "turn_started") {
		t.Fatal("turn_started must be emitted before StartTurn returns")
	}
	select {
	case cwd := <-cwdCh:
		if cwd != "/tmp/wt-feat-x" {
			t.Fatalf("harness should run in the ensured worktree, got %q", cwd)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("harness never launched")
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-lat")
	if th, _ := store.GetThread(context.Background(), "thr-lat"); th.WorktreePath != "/tmp/wt-feat-x" {
		t.Fatalf("worktree path not persisted: %+v", th)
	}
	if !hasEvent(store, "thr-lat", rec.ID, "turn_completed") {
		t.Fatal("turn never completed")
	}
}

func hasEvent(store *memStore, threadID, turnID, typ string) bool {
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, ev := range store.events[threadID] {
		if ev.TurnID == turnID && ev.Type == typ {
			return true
		}
	}
	return false
}

type failingRunner struct{}

func (failingRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (failingRunner) StartTurn(context.Context, target.ExecutionTarget, harness.TurnRequest, harness.Callbacks) (harness.ActiveTurn, error) {
	return nil, errors.New("claude: executable not found")
}

// A failure in the async launch ends the turn with turn_failed (clear message) and frees the slot.
func TestStartTurnAsyncLaunchFailureEmitsTurnFailed(t *testing.T) {
	store := newMemStore()
	store.threads["thr-fail"] = protocol.Thread{ID: "thr-fail", WorkspaceID: "default", TargetID: "local-target",
		Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(failingRunner{})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "thr-fail", turn.StartTurnInput{Message: "hi"})
	if err != nil {
		t.Fatalf("launch failures are reported asynchronously, got %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-fail")
	var failed *protocol.StreamEvent
	store.mu.Lock()
	for _, ev := range store.events["thr-fail"] {
		if ev.TurnID == rec.ID && ev.Type == "turn_failed" {
			e := ev.Event
			failed = &e
		}
	}
	store.mu.Unlock()
	if failed == nil || failed.Code != "start_turn_failed" || !strings.Contains(failed.Message, "executable not found") {
		t.Fatalf("expected turn_failed with the launch error, got %+v", failed)
	}
	if coord.IsTurnActive("thr-fail") {
		t.Fatal("slot must be released after a failed launch")
	}
	if tr, _ := store.GetTurn(context.Background(), rec.ID); tr.Status != protocol.TurnStatusFailed {
		t.Fatalf("turn record should be failed: %+v", tr)
	}
}

// Cancelling while the worktree is still being prepared ends the turn without starting the harness.
func TestCancelDuringLaunchEndsTurn(t *testing.T) {
	store := newMemStore()
	store.projects["proj-1"] = protocol.Project{ID: "proj-1", Cwd: "/tmp/repo"}
	store.threads["thr-cl"] = protocol.Thread{ID: "thr-cl", WorkspaceID: "default", TargetID: "local-target", ProjectID: "proj-1",
		Branch: "b", Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	var started atomic.Bool
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		started.Store(true)
		return &harness.TurnOutcome{}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &slowWorktreeTarget{delay: 2 * time.Second}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "thr-cl", turn.StartTurnInput{Message: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if err := coord.CancelTurn(context.Background(), "thr-cl"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := coord.WaitThreadIdle(ctx, "thr-cl"); err != nil {
		t.Fatalf("cancel during launch should end the turn promptly: %v", err)
	}
	if started.Load() {
		t.Fatal("harness must not start after cancel")
	}
	if !hasEvent(store, "thr-cl", rec.ID, "turn_cancelled") {
		t.Fatal("expected turn_cancelled")
	}
}
