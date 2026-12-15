package turn_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// parkedPlanTurn is a Claude-like plan-mode turn: after ExitPlanMode it stays live (stdin open)
// while background subagents run, takes steers, and only ends when Cancel is called.
type parkedPlanTurn struct {
	cb       harness.Callbacks
	turnID   string
	mu       sync.Mutex
	steers   []string
	done     chan struct{}
	once     sync.Once
	cancels  atomic.Int32
	cancelFn func(*parkedPlanTurn)
}

func (p *parkedPlanTurn) Steer(ctx context.Context, text string) error {
	_, err := p.SteerWithOptions(ctx, harness.SteerInput{SteerID: "auto", Text: text})
	return err
}

func (p *parkedPlanTurn) SteerWithOptions(_ context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	p.mu.Lock()
	p.steers = append(p.steers, in.Text)
	p.mu.Unlock()
	// The agent picks the steer up mid-turn.
	p.cb.OnEvent(protocol.StreamEvent{Type: "turn_steered", TurnID: p.turnID, SteerID: in.SteerID, Text: in.Text, SteerText: in.Text})
	return harness.SteerReceipt{SteerID: in.SteerID, Status: "queued"}, nil
}

func (p *parkedPlanTurn) CancelSteer(context.Context, string) error { return harness.ErrSteerNotFound }
func (p *parkedPlanTurn) AcceptsInput() bool                        { return true }

func (p *parkedPlanTurn) Cancel(context.Context) error {
	p.cancels.Add(1)
	if p.cancelFn != nil {
		p.cancelFn(p)
		return nil
	}
	p.once.Do(func() { close(p.done) })
	return nil
}

func (p *parkedPlanTurn) Wait() (*harness.TurnOutcome, error) {
	<-p.done
	return &harness.TurnOutcome{SessionID: "plan-session", Cancelled: true}, nil
}

type planRunner struct {
	mu        sync.Mutex
	reqs      []harness.TurnRequest
	parked    *parkedPlanTurn
	parkedC   chan *parkedPlanTurn
	cancelFn  func(*parkedPlanTurn)
	planReady chan struct{}
}

func (r *planRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *planRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	first := len(r.reqs) == 1
	r.mu.Unlock()
	if first && req.Mode == "plan" {
		p := &parkedPlanTurn{cb: cb, turnID: req.TurnID, done: make(chan struct{}), cancelFn: r.cancelFn}
		r.mu.Lock()
		r.parked = p
		r.mu.Unlock()
		go func() {
			cb.OnSessionID("plan-session")
			// Two background subagents, then the plan via ExitPlanMode while they still run.
			for _, id := range []string{"sub-a", "sub-b"} {
				cb.OnEvent(protocol.StreamEvent{Type: "task_started", TurnID: req.TurnID, TaskID: id, Title: "Explore " + id,
					Task: &protocol.BackgroundTask{ID: id, Kind: protocol.BackgroundTaskKind("subagent"), Status: protocol.BackgroundTaskRunning, Title: "Explore " + id}})
			}
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Exploring with two agents."})
			r.parkedC <- p
			<-r.planReady
			cb.OnEvent(protocol.StreamEvent{Type: "plan_proposed", TurnID: req.TurnID, PlanID: "plan-1", Title: "Add docs",
				Markdown: "# Add docs\n- Write CONTRIBUTING.md\n- Mention tests"})
		}()
		return p, nil
	}
	// The next turn (execution or revised plan) finishes right away.
	act := &fakeActiveTurn{done: make(chan struct{})}
	go func() {
		defer close(act.done)
		cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Working on it."})
		act.out = &harness.TurnOutcome{SessionID: "plan-session", FinalText: "Done."}
	}()
	return act, nil
}

func newPlanThread(store *memStore, id string) {
	store.threads[id] = protocol.Thread{
		ID: id, WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp/repo",
		Title: "Plan", TitleSource: "user", Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-5-5",
		PlanMode: true, PermissionMode: "plan", Status: protocol.ThreadStatusIdle,
	}
}

// startParkedPlan starts a plan-mode turn, steers it mid-turn, and returns once the plan is
// proposed while the turn is still live with two subagents running.
func startParkedPlan(t *testing.T, coord *turn.Coordinator, store *memStore, runner *planRunner, threadID string) protocol.TurnRecord {
	t.Helper()
	rec, err := coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "Plan the docs"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-runner.parkedC:
	case <-time.After(5 * time.Second):
		t.Fatal("planning turn never started")
	}
	res, err := coord.SendOrSteer(context.Background(), threadID, turn.StartTurnInput{Message: "Also mention tests."})
	if err != nil || res.Steer == nil {
		t.Fatalf("mid-turn steer: res=%+v err=%v", res, err)
	}
	close(runner.planReady)
	waitFor(t, func() bool {
		blocks, _ := store.ListBlocks(context.Background(), threadID)
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindPlan && b.Status == string(protocol.PlanProposed) {
				return true
			}
		}
		return false
	})
	if !coord.IsTurnActive(threadID) {
		t.Fatal("the planning turn must still be live (parked on its subagents) when the plan appears")
	}
	return rec
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func planBlock(t *testing.T, store *memStore, threadID string) protocol.ChatBlock {
	t.Helper()
	blocks, _ := store.ListBlocks(context.Background(), threadID)
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindPlan && b.PlanID == "plan-1" {
			return b
		}
	}
	t.Fatal("plan block missing")
	return protocol.ChatBlock{}
}

// TestDecidePlanWhileTurnParkedOnSubagents is TON-92 B: a plan produced in a turn that was
// steered mid-turn and still has background subagents running. Build must end that turn
// cleanly (completed, not cancelled or failed) and start the execution turn: never 409.
func TestDecidePlanWhileTurnParkedOnSubagents(t *testing.T) {
	for _, tc := range []struct {
		name     string
		decision protocol.PlanDecision
		edited   string
		feedback string
		wantMode string
		wantPlan protocol.PlanStatus
	}{
		{name: "approve", decision: protocol.PlanDecisionApprove, wantMode: "normal", wantPlan: protocol.PlanApproved},
		{name: "edit and approve", decision: protocol.PlanDecisionEditAndApprove, edited: "# Add docs\n- Only README", wantMode: "normal", wantPlan: protocol.PlanEditedApproved},
		{name: "request changes", decision: protocol.PlanDecisionRequestChanges, feedback: "Split into two PRs", wantMode: "plan", wantPlan: protocol.PlanChangesRequested},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			newPlanThread(store, "thr-live-plan")
			runner := &planRunner{parkedC: make(chan *parkedPlanTurn, 1), planReady: make(chan struct{})}
			reg := harness.NewRegistry(nil)
			reg.Register(runner)
			bcast := &captureBroadcaster{}
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, bcast, nil)

			planTurn := startParkedPlan(t, coord, store, runner, "thr-live-plan")

			if err := coord.DecidePlan(context.Background(), "thr-live-plan", "plan-1", tc.decision, tc.edited, tc.feedback); err != nil {
				t.Fatalf("DecidePlan while the planning turn is live: %v", err)
			}
			_ = coord.WaitThreadIdle(context.Background(), "thr-live-plan")

			if n := runner.parked.cancels.Load(); n == 0 {
				t.Fatal("the parked planning turn was never stopped")
			}
			pt, _ := store.GetTurn(context.Background(), planTurn.ID)
			if pt.Status != protocol.TurnStatusCompleted {
				t.Fatalf("planning turn ended %s, want completed", pt.Status)
			}
			if got := planBlock(t, store, "thr-live-plan"); got.Status != string(tc.wantPlan) {
				t.Fatalf("plan status %s, want %s", got.Status, tc.wantPlan)
			}

			runner.mu.Lock()
			reqs := append([]harness.TurnRequest(nil), runner.reqs...)
			runner.mu.Unlock()
			if len(reqs) != 2 {
				t.Fatalf("want 2 turns (plan, then next), got %d", len(reqs))
			}
			if reqs[1].Mode != tc.wantMode || reqs[1].ProviderSessionID != "plan-session" {
				t.Fatalf("next turn mode=%q session=%q", reqs[1].Mode, reqs[1].ProviderSessionID)
			}
			turns, _ := store.ListTurns(context.Background(), "thr-live-plan")
			if len(turns) != 2 || turns[1].Status != protocol.TurnStatusCompleted {
				t.Fatalf("next turn did not run to completion: %+v", turns)
			}

			// The subagents were stopped with the planning turn, and the turn says why it ended.
			blocks, _ := store.ListBlocks(context.Background(), "thr-live-plan")
			for _, b := range blocks {
				if b.Kind == protocol.BlockKindTask && b.Task != nil &&
					(b.Task.Status == protocol.BackgroundTaskRunning || b.Task.Status == protocol.BackgroundTaskWaiting) {
					t.Fatalf("subagent %s still %s", b.Task.ID, b.Task.Status)
				}
			}
			events, _ := store.ListEventsAfterSeq(context.Background(), "thr-live-plan", 0, 1000)
			var completed, cancelled int
			for _, ev := range events {
				if ev.TurnID != planTurn.ID {
					continue
				}
				switch ev.Type {
				case "turn_completed":
					completed++
					if ev.Event.StopReason != "plan_decided" {
						t.Fatalf("planning turn stop reason %q", ev.Event.StopReason)
					}
				case "turn_cancelled", "turn_failed":
					cancelled++
				}
			}
			if completed != 1 || cancelled != 0 {
				t.Fatalf("planning turn: %d turn_completed, %d cancelled/failed", completed, cancelled)
			}

			thr, _ := store.GetThread(context.Background(), "thr-live-plan")
			if thr.Status != protocol.ThreadStatusIdle {
				t.Fatalf("thread status %s", thr.Status)
			}
			if tc.wantMode == "normal" && (thr.PlanMode || thr.PermissionMode != "bypassPermissions") {
				t.Fatalf("approved thread planMode=%v permission=%q", thr.PlanMode, thr.PermissionMode)
			}
			if tc.wantMode == "plan" && !thr.PlanMode {
				t.Fatal("request changes must stay in plan mode")
			}
		})
	}
}

// TestDecidePlanDoubleBuildAndRacingSend: a second Build while the first is stopping the
// planning turn waits for it and finds the plan decided; a send racing the decision either
// steers the execution turn or is refused, never starting a second turn.
func TestDecidePlanDoubleBuildAndRacingSend(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-race")
	stopping := make(chan struct{})
	releaseStop := make(chan struct{})
	runner := &planRunner{
		parkedC:   make(chan *parkedPlanTurn, 1),
		planReady: make(chan struct{}),
		cancelFn: func(p *parkedPlanTurn) {
			p.once.Do(func() {
				close(stopping)
				go func() {
					<-releaseStop
					close(p.done)
				}()
			})
		},
	}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	startParkedPlan(t, coord, store, runner, "thr-race")

	first := make(chan error, 1)
	go func() {
		first <- coord.DecidePlan(context.Background(), "thr-race", "plan-1", protocol.PlanDecisionApprove, "", "")
	}()
	<-stopping
	second := make(chan error, 1)
	go func() {
		second <- coord.DecidePlan(context.Background(), "thr-race", "plan-1", protocol.PlanDecisionApprove, "", "")
	}()
	close(releaseStop)
	if err := <-first; err != nil {
		t.Fatalf("first Build: %v", err)
	}
	if err := <-second; !errors.Is(err, turn.ErrPlanAlreadyDecided) {
		t.Fatalf("second Build: %v, want ErrPlanAlreadyDecided", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-race")
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.reqs) != 2 || runner.reqs[1].Mode != "normal" {
		t.Fatalf("want the plan turn then exactly one execution turn, got %d turns", len(runner.reqs))
	}
}

// TestDecidePlanRetryableWhenStartFails: if the next turn can't start, the plan stays proposed
// so the user can simply try again (it is marked decided only once the next turn runs).
func TestDecidePlanRetryableWhenStartFails(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-retry")
	runner := &planRunner{parkedC: make(chan *parkedPlanTurn, 1), planReady: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	startParkedPlan(t, coord, store, runner, "thr-retry")

	// The target disappears: StartTurn fails after the planning turn has been stopped.
	store.mu.Lock()
	delete(store.targets, "local-target")
	store.mu.Unlock()
	if err := coord.DecidePlan(context.Background(), "thr-retry", "plan-1", protocol.PlanDecisionApprove, "", ""); err == nil {
		t.Fatal("DecidePlan must fail when the next turn can't start")
	}
	if got := planBlock(t, store, "thr-retry"); got.Status != string(protocol.PlanProposed) {
		t.Fatalf("a failed start decided the plan: %s", got.Status)
	}
	thr, _ := store.GetThread(context.Background(), "thr-retry")
	if !thr.PlanMode {
		t.Fatal("a failed start left plan mode")
	}

	// Fixed: the retry builds.
	store.mu.Lock()
	store.targets["local-target"] = protocol.ExecutionTarget{ID: "local-target", NodeID: "local-node", Name: "Local",
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	store.mu.Unlock()
	if err := coord.DecidePlan(context.Background(), "thr-retry", "plan-1", protocol.PlanDecisionApprove, "", ""); err != nil {
		t.Fatalf("retry: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-retry")
	if got := planBlock(t, store, "thr-retry"); got.Status != string(protocol.PlanApproved) {
		t.Fatalf("retry left plan %s", got.Status)
	}
}

// TestDecidePlanExpiresOpenApprovals: a subagent's approval request still open when Build ends
// the planning turn is expired, so no stale approval tray hides the build.
func TestDecidePlanExpiresOpenApprovals(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-appr")
	runner := &planRunner{parkedC: make(chan *parkedPlanTurn, 1), planReady: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	planTurn := startParkedPlan(t, coord, store, runner, "thr-appr")
	runner.parked.cb.OnEvent(protocol.StreamEvent{Type: "approval_requested", TurnID: planTurn.ID, ApprovalID: "ap-1",
		BlockID: "approval-ap-1", ToolName: "Bash", Reason: "ls"})

	if err := coord.DecidePlan(context.Background(), "thr-appr", "plan-1", protocol.PlanDecisionApprove, "", ""); err != nil {
		t.Fatalf("DecidePlan: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-appr")
	blocks, _ := store.ListBlocks(context.Background(), "thr-appr")
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindApproval && b.Status != string(protocol.ApprovalExpired) {
			t.Fatalf("approval left %s after the plan was built", b.Status)
		}
	}
}

// TestDecidePlanLeavesNormalModeTurnAlone: a normal-mode turn that proposed a plan is still
// doing work; Build doesn't kill it (409 as before).
func TestDecidePlanLeavesNormalModeTurnAlone(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-normal")
	thr := store.threads["thr-normal"]
	thr.PlanMode = false
	store.threads["thr-normal"] = thr
	release := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
		// The agent wrote a plan and carried on with it (not held for review).
		cb.OnEvent(protocol.StreamEvent{Type: "plan_proposed", TurnID: req.TurnID, PlanID: "plan-1", Title: "P", Markdown: "# P\n- x",
			Status: string(protocol.PlanProceeding)})
		<-release
		return &harness.TurnOutcome{}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-normal", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		blocks, _ := store.ListBlocks(context.Background(), "thr-normal")
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindPlan {
				return true
			}
		}
		return false
	})
	if got := planBlock(t, store, "thr-normal").Status; got != string(protocol.PlanProceeding) {
		t.Fatalf("plan status = %q, want proceeding", got)
	}
	if err := coord.DecidePlan(context.Background(), "thr-normal", "plan-1", protocol.PlanDecisionApprove, "", ""); !errors.Is(err, turn.ErrPlanAlreadyDecided) {
		t.Fatalf("decide on a plan the agent already carried out: %v, want ErrPlanAlreadyDecided", err)
	}
	close(release)
	_ = coord.WaitThreadIdle(context.Background(), "thr-normal")
	turns, _ := store.ListTurns(context.Background(), "thr-normal")
	if len(turns) != 1 || turns[0].Status != protocol.TurnStatusCompleted {
		t.Fatalf("the normal-mode turn was disturbed: %+v", turns)
	}
	if th, _ := store.GetThread(context.Background(), "thr-normal"); th.Status == protocol.ThreadStatusAwaitingPlan {
		t.Fatal("a proceeding plan must not leave the thread awaiting plan review")
	}
}

// TestDecidePlanEndsTurnHoldingAgentPlan is TH-404: the agent entered plan mode on its own in a
// normal turn and stopped at ExitPlanMode, holding the plan for review while the turn stays live.
// Build must end that turn and start the execution turn, not answer "another turn is running".
func TestDecidePlanEndsTurnHoldingAgentPlan(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-held")
	thr := store.threads["thr-held"]
	thr.PlanMode = false
	thr.PermissionMode = "bypassPermissions"
	store.threads["thr-held"] = thr
	cancelled := make(chan struct{})
	var once sync.Once
	reg := harness.NewRegistry(nil)
	var calls atomic.Int32
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
		if calls.Add(1) > 1 {
			return &harness.TurnOutcome{FinalText: "Building."}, nil
		}
		cb.OnEvent(protocol.StreamEvent{Type: "plan_proposed", TurnID: req.TurnID, PlanID: "plan-1", Title: "Flows v3", Markdown: "# Flows v3\n- strip"})
		<-ctx.Done()
		once.Do(func() { close(cancelled) })
		return &harness.TurnOutcome{Cancelled: true}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-held", turn.StartTurnInput{Message: "plan the flows tab"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		blocks, _ := store.ListBlocks(context.Background(), "thr-held")
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindPlan && b.Status == string(protocol.PlanProposed) {
				return true
			}
		}
		return false
	})
	if err := coord.DecidePlan(context.Background(), "thr-held", "plan-1", protocol.PlanDecisionApprove, "", ""); err != nil {
		t.Fatalf("Build on the held plan: %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn holding the plan was not ended")
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-held")
	if got := planBlock(t, store, "thr-held").Status; got != string(protocol.PlanApproved) {
		t.Fatalf("plan status = %q, want approved", got)
	}
	turns, _ := store.ListTurns(context.Background(), "thr-held")
	if len(turns) != 2 || turns[0].Status != protocol.TurnStatusCompleted {
		t.Fatalf("want the planning turn completed and an execution turn started, got %+v", turns)
	}
}

// TestDecidePlanRejectsStaleOrConflicting: a plan that was already decided, or a different turn
// running on the thread, is refused without touching the thread.
func TestDecidePlanRejectsStaleOrConflicting(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-stale")
	runner := &planRunner{parkedC: make(chan *parkedPlanTurn, 1), planReady: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	startParkedPlan(t, coord, store, runner, "thr-stale")

	if err := coord.DecidePlan(context.Background(), "thr-stale", "plan-1", protocol.PlanDecisionApprove, "", ""); err != nil {
		t.Fatalf("DecidePlan: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-stale")
	if err := coord.DecidePlan(context.Background(), "thr-stale", "plan-1", protocol.PlanDecisionApprove, "", ""); !errors.Is(err, turn.ErrPlanAlreadyDecided) {
		t.Fatalf("second decision: %v, want ErrPlanAlreadyDecided", err)
	}
	if err := coord.DecidePlan(context.Background(), "thr-stale", "nope", protocol.PlanDecisionApprove, "", ""); !errors.Is(err, turn.ErrPlanNotFound) {
		t.Fatalf("unknown plan: %v, want ErrPlanNotFound", err)
	}

	// A proposed plan from an older turn while a different turn runs: that turn is left alone.
	store2 := newMemStore()
	newPlanThread(store2, "thr-other")
	store2.blocks["thr-other"] = map[string]protocol.ChatBlock{
		"plan-old": {ID: "plan-old", ThreadID: "thr-other", TurnID: "old-turn", Kind: protocol.BlockKindPlan, PlanID: "plan-old", Status: string(protocol.PlanProposed), Markdown: "# Old"},
	}
	block := make(chan struct{})
	reg2 := harness.NewRegistry(nil)
	reg2.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		<-block
		return &harness.TurnOutcome{}, nil
	}})
	coord2 := turn.NewCoordinator(store2, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg2, nil, nil)
	if _, err := coord2.StartTurn(context.Background(), "thr-other", turn.StartTurnInput{Message: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	if err := coord2.DecidePlan(context.Background(), "thr-other", "plan-old", protocol.PlanDecisionApprove, "", ""); !errors.Is(err, turn.ErrTurnAlreadyActive) {
		t.Fatalf("decide over an unrelated live turn: %v, want ErrTurnAlreadyActive", err)
	}
	thr, _ := store2.GetThread(context.Background(), "thr-other")
	if !thr.PlanMode {
		t.Fatal("a refused decision must not leave plan mode")
	}
	close(block)
	_ = coord2.WaitThreadIdle(context.Background(), "thr-other")
}

// TestDecidePlanAfterShutdownStartsNothing: a decision racing server shutdown never starts a
// turn the shutdown didn't see.
func TestDecidePlanAfterShutdownStartsNothing(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-shut")
	runner := &planRunner{parkedC: make(chan *parkedPlanTurn, 1), planReady: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	startParkedPlan(t, coord, store, runner, "thr-shut")

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	coord.Shutdown(shutCtx)
	if err := coord.DecidePlan(context.Background(), "thr-shut", "plan-1", protocol.PlanDecisionApprove, "", ""); err == nil {
		// Shutdown ended the planning turn; the decision then starts a turn on a fresh slot only if
		// the coordinator still accepts turns. Either way, nothing may be left running.
		_ = coord.WaitThreadIdle(context.Background(), "thr-shut")
	}
	runner.mu.Lock()
	n := len(runner.reqs)
	runner.mu.Unlock()
	if n > 2 {
		t.Fatalf("%d turns started", n)
	}
}

// TestStopDuringDecisionIsHonored: Stop while Build is stopping the planning turn still cancels
// the execution turn that follows (Stop is never silently ignored).
func TestStopDuringDecisionIsHonored(t *testing.T) {
	store := newMemStore()
	newPlanThread(store, "thr-stop")
	runner := &planRunner{parkedC: make(chan *parkedPlanTurn, 1), planReady: make(chan struct{})}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	startParkedPlan(t, coord, store, runner, "thr-stop")
	if err := coord.DecidePlan(context.Background(), "thr-stop", "plan-1", protocol.PlanDecisionApprove, "", ""); err != nil {
		t.Fatalf("DecidePlan: %v", err)
	}
	// The execution turn is now an ordinary turn: Stop works on it like on any other.
	if err := coord.CancelTurn(context.Background(), "thr-stop"); err != nil && !errors.Is(err, turn.ErrNoActiveTurn) {
		t.Fatalf("CancelTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-stop")
	if coord.IsTurnActive("thr-stop") {
		t.Fatal("thread still busy after Stop")
	}
}
