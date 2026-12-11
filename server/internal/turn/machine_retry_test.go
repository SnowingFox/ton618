package turn_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// switchableNodes is a NodeResolver whose machine node can drop and come back.
type switchableNodes struct {
	mu        sync.Mutex
	rt        node.NodeRuntime
	connected bool
}

func (n *switchableNodes) set(on bool) {
	n.mu.Lock()
	n.connected = on
	n.mu.Unlock()
}

func (n *switchableNodes) GetNode(string) (node.NodeRuntime, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.rt, n.connected
}
func (n *switchableNodes) DefaultNode() (node.NodeRuntime, bool) { return n.GetNode("") }

type fakeLease struct {
	mu       sync.Mutex
	released int
}

func (l *fakeLease) Release(context.Context) { l.mu.Lock(); l.released++; l.mu.Unlock() }
func (l *fakeLease) MachineID() string       { return "m1" }
func (l *fakeLease) Generation() int64       { return 1 }
func (l *fakeLease) count() int              { l.mu.Lock(); defer l.mu.Unlock(); return l.released }

// fakeGate stands in for the lifecycle controller: each EnsureReady hands out a lease and runs
// onEnsure (which typically brings the node back).
type fakeGate struct {
	mu       sync.Mutex
	turnIDs  []string
	leases   []*fakeLease
	onEnsure func(call int, progress machines.ProgressFunc) error
}

func (g *fakeGate) EnsureReady(_ context.Context, _, _, turnID string, progress machines.ProgressFunc) (machines.TurnLease, error) {
	g.mu.Lock()
	g.turnIDs = append(g.turnIDs, turnID)
	call := len(g.turnIDs)
	fn := g.onEnsure
	g.mu.Unlock()
	if fn != nil {
		if err := fn(call, progress); err != nil {
			return nil, err
		}
	}
	l := &fakeLease{}
	g.mu.Lock()
	g.leases = append(g.leases, l)
	g.mu.Unlock()
	return l, nil
}
func (g *fakeGate) IsAsleep(context.Context, string) bool { return false }

func (g *fakeGate) calls() ([]string, []*fakeLease) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string{}, g.turnIDs...), append([]*fakeLease{}, g.leases...)
}

// scriptedRunner runs runs[i] for the i-th StartTurn and records every request.
type scriptedRunner struct {
	mu   sync.Mutex
	reqs []harness.TurnRequest
	runs []func(req harness.TurnRequest, cb harness.Callbacks) *harness.TurnOutcome
}

func (r *scriptedRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (r *scriptedRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	i := len(r.reqs) - 1
	r.mu.Unlock()
	if i >= len(r.runs) {
		return nil, fmt.Errorf("unexpected run %d", i+1)
	}
	act := &fakeActiveTurn{done: make(chan struct{})}
	go func() {
		defer close(act.done)
		act.out = r.runs[i](req, cb)
	}()
	return act, nil
}

func (r *scriptedRunner) requests() []harness.TurnRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]harness.TurnRequest{}, r.reqs...)
}

type machineTurnFixture struct {
	store  *memStore
	nodes  *switchableNodes
	gate   *fakeGate
	runner *scriptedRunner
	coord  *turn.Coordinator
}

func newNodes(connected bool) *switchableNodes {
	return &switchableNodes{rt: &stubNodeRuntime{tgt: &stubTarget{}}, connected: connected}
}

// newMachineTurnFixture builds a coordinator on a thread whose target is a cloud machine (or a
// persistent local target when !cloud), with nodes as its node resolver.
func newMachineTurnFixture(t *testing.T, cloud bool, nodes *switchableNodes, runs ...func(harness.TurnRequest, harness.Callbacks) *harness.TurnOutcome) *machineTurnFixture {
	t.Helper()
	f := &machineTurnFixture{store: newMemStore(), nodes: nodes, gate: &fakeGate{}}
	tgt := protocol.ExecutionTarget{ID: "mt", NodeID: "machine-m1", Name: "sandbox", Kind: protocol.TargetKindLocal,
		Status: protocol.TargetStatusOnline, DefaultCwd: "/workspace", MachineID: "m1"}
	if !cloud {
		tgt = protocol.ExecutionTarget{ID: "mt", NodeID: "local-node", Name: "local", Kind: protocol.TargetKindLocal,
			Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	}
	f.store.targets["mt"] = tgt
	f.store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "mt", Title: "x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle, HarnessSessionID: "sess-0"}
	f.gate.onEnsure = func(call int, progress machines.ProgressFunc) error {
		if call > 1 {
			progress("waking", "Waking machine…")
		}
		f.nodes.set(true)
		progress("ready", "Machine ready")
		return nil
	}
	f.runner = &scriptedRunner{runs: runs}
	reg := harness.NewRegistry(nil)
	reg.Register(f.runner)
	f.coord = turn.NewCoordinator(f.store, f.nodes, reg, nil, nil)
	f.coord.SetMachineGate(f.gate)
	return f
}

func (f *machineTurnFixture) run(t *testing.T) protocol.TurnRecord {
	t.Helper()
	rec, err := f.coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "build the thing"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := f.coord.WaitThreadIdle(context.Background(), "th"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	saved, err := f.store.GetTurn(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func (f *machineTurnFixture) machineStatuses(t *testing.T) []protocol.StreamEvent {
	t.Helper()
	events, _ := f.store.ListEventsAfterSeq(context.Background(), "th", 0, 0)
	var out []protocol.StreamEvent
	for _, e := range events {
		if e.Event.Type == "machine_status" {
			out = append(out, e.Event)
		}
	}
	return out
}

// sandboxDies is a harness run whose sandbox dies under it: the daemon WebSocket drops, so the
// stream ends with the remote node's error.
func sandboxDies(nodes *switchableNodes, withOutput bool) func(harness.TurnRequest, harness.Callbacks) *harness.TurnOutcome {
	return func(req harness.TurnRequest, cb harness.Callbacks) *harness.TurnOutcome {
		cb.OnSessionID("sess-1")
		if withOutput {
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Editing main.go"})
			cb.OnEvent(protocol.StreamEvent{Type: "tool_call_started", TurnID: req.TurnID, CallID: "call-1", ToolName: "Bash",
				Input: map[string]any{"command": "go test ./..."}})
		}
		nodes.set(false)
		return &harness.TurnOutcome{SessionID: "sess-1", ErrorCode: "stream_read_error", ErrorMessage: "remote daemon disconnected"}
	}
}

func succeeds(text string) func(harness.TurnRequest, harness.Callbacks) *harness.TurnOutcome {
	return func(req harness.TurnRequest, cb harness.Callbacks) *harness.TurnOutcome {
		cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: text})
		return &harness.TurnOutcome{SessionID: "sess-1", FinalText: text}
	}
}

func TestMachineTurnContinuesAfterSandboxRestart(t *testing.T) {
	nodes := newNodes(true)
	f := newMachineTurnFixture(t, true, nodes, sandboxDies(nodes, true), succeeds("Done."))

	saved := f.run(t)
	if saved.Status != protocol.TurnStatusCompleted || saved.ErrorCode != "" {
		t.Fatalf("turn: %s %s %s", saved.Status, saved.ErrorCode, saved.ErrorMessage)
	}
	reqs := f.runner.requests()
	if len(reqs) != 2 {
		t.Fatalf("runs: %d", len(reqs))
	}
	first, cont := reqs[0], reqs[1]
	if cont.TurnID != first.TurnID || cont.Prompt != turn.MachineContinuePrompt {
		t.Fatalf("continuation prompt %q (turn %s vs %s)", cont.Prompt, cont.TurnID, first.TurnID)
	}
	if !strings.HasPrefix(cont.SystemInstructions, first.SystemInstructions) ||
		!strings.Contains(cont.SystemInstructions, "## Sandbox restarted") || !strings.Contains(cont.SystemInstructions, "git status") {
		t.Fatalf("continuation instructions: %q", cont.SystemInstructions)
	}
	if cont.ProviderSessionID != "sess-1" || cont.ForkSession || cont.ResumeSessionAt != "" {
		t.Fatalf("continuation must resume the session the failed run left: %+v", cont)
	}

	// One turn in the transcript, one recovering status, cleared by ready.
	statuses := f.machineStatuses(t)
	recovering := 0
	for _, s := range statuses {
		if s.Status == "recovering" && s.Message == turn.MachineRecoveringMessage {
			recovering++
		}
		if s.Status == "waking" {
			t.Fatalf("recovery stages must read as recovering, got %+v", s)
		}
	}
	if recovering != 1 || statuses[len(statuses)-1].Status != "ready" {
		t.Fatalf("machine statuses: %+v", statuses)
	}
	blocks, _ := f.store.ListBlocks(context.Background(), "th")
	var interrupted, text int
	for _, b := range blocks {
		if b.TurnID != saved.ID {
			t.Fatalf("block of another turn: %+v", b)
		}
		if b.Kind == protocol.BlockKindToolCall && b.Status == string(protocol.ToolCallError) && strings.Contains(b.Error, "sandbox restarted") {
			interrupted++
		}
		if b.Kind == protocol.BlockKindText {
			text++
		}
	}
	if interrupted != 1 || text != 2 {
		t.Fatalf("blocks: interrupted tool calls %d, text blocks %d", interrupted, text)
	}

	// The same turn asked the gate twice and swapped its lease; both are released at the end.
	ids, leases := f.gate.calls()
	if len(ids) != 2 || ids[0] != saved.ID || ids[1] != saved.ID {
		t.Fatalf("gate calls: %v", ids)
	}
	for i, l := range leases {
		if l.count() != 1 {
			t.Fatalf("lease %d released %d times", i+1, l.count())
		}
	}
}

func TestMachineTurnRerunsSameRequestWithoutOutput(t *testing.T) {
	nodes := newNodes(true)
	f := newMachineTurnFixture(t, true, nodes, sandboxDies(nodes, false), succeeds("Done."))

	saved := f.run(t)
	if saved.Status != protocol.TurnStatusCompleted {
		t.Fatalf("turn: %s %s", saved.Status, saved.ErrorMessage)
	}
	reqs := f.runner.requests()
	if len(reqs) != 2 {
		t.Fatalf("runs: %d", len(reqs))
	}
	a, b := reqs[0], reqs[1]
	if a.Prompt != "build the thing" || b.Prompt != a.Prompt || b.SystemInstructions != a.SystemInstructions ||
		b.ProviderSessionID != a.ProviderSessionID || b.TurnID != a.TurnID {
		t.Fatalf("a silent failure re-runs the same request:\n%+v\n%+v", a, b)
	}
}

func TestMachineTurnFailsAfterSecondSandboxFailure(t *testing.T) {
	nodes := newNodes(true)
	f := newMachineTurnFixture(t, true, nodes, sandboxDies(nodes, true),
		func(req harness.TurnRequest, cb harness.Callbacks) *harness.TurnOutcome {
			nodes.set(false)
			return &harness.TurnOutcome{ErrorCode: "process_exited_unexpectedly", ErrorMessage: "claude exited before emitting a turn result"}
		})

	saved := f.run(t)
	if saved.Status != protocol.TurnStatusFailed || saved.ErrorCode != "machine_disconnected" {
		t.Fatalf("turn: %s %q %q", saved.Status, saved.ErrorCode, saved.ErrorMessage)
	}
	if n := len(f.runner.requests()); n != 2 {
		t.Fatalf("at most one retry, got %d runs", n)
	}
	if ev := lastTurnFailedEvent(t, f.store, "th"); ev.Code != "machine_disconnected" {
		t.Fatalf("turn_failed: %+v", ev)
	}
}

func TestMachineTurnFailsWithCrashLoopWhenRecoveryRefused(t *testing.T) {
	nodes := newNodes(true)
	f := newMachineTurnFixture(t, true, nodes, sandboxDies(nodes, true))
	f.gate.onEnsure = func(call int, _ machines.ProgressFunc) error {
		if call > 1 {
			return fmt.Errorf("%w: The sandbox crashed 4 times in 10m 0s; send a message to try again", machines.ErrCrashLoop)
		}
		nodes.set(true)
		return nil
	}

	saved := f.run(t)
	if saved.Status != protocol.TurnStatusFailed || saved.ErrorCode != turn.ErrorCodeMachineCrashLoop ||
		!strings.Contains(saved.ErrorMessage, "crashed 4 times") {
		t.Fatalf("turn: %s %q %q", saved.Status, saved.ErrorCode, saved.ErrorMessage)
	}
	if n := len(f.runner.requests()); n != 1 {
		t.Fatalf("runs: %d", n)
	}
}

func TestLaunchRetriesGateWhenNodeDropsRightAfterReady(t *testing.T) {
	nodes := newNodes(false)
	f := newMachineTurnFixture(t, true, nodes, succeeds("ok"))
	f.gate.onEnsure = func(call int, _ machines.ProgressFunc) error {
		nodes.set(call > 1) // ready, but the daemon dropped again before the turn could use it
		return nil
	}

	saved := f.run(t)
	if saved.Status != protocol.TurnStatusCompleted {
		t.Fatalf("turn: %s %q %q", saved.Status, saved.ErrorCode, saved.ErrorMessage)
	}
	ids, leases := f.gate.calls()
	if len(ids) != 2 || leases[0].count() != 1 || leases[1].count() != 1 {
		t.Fatalf("gate calls %v, leases released %d/%d", ids, leases[0].count(), leases[1].count())
	}

	// Still not connected after the second EnsureReady: the launch fails as machine_unavailable.
	f2 := newMachineTurnFixture(t, true, newNodes(false), succeeds("ok"))
	f2.gate.onEnsure = func(int, machines.ProgressFunc) error { return nil }
	saved2 := f2.run(t)
	if saved2.Status != protocol.TurnStatusFailed || saved2.ErrorCode != "machine_unavailable" {
		t.Fatalf("turn: %s %q", saved2.Status, saved2.ErrorCode)
	}
	if ids, _ := f2.gate.calls(); len(ids) != 2 {
		t.Fatalf("gate calls: %v", ids)
	}
}

func TestLaunchMapsCrashLoopGateError(t *testing.T) {
	f := newMachineTurnFixture(t, true, newNodes(true), succeeds("ok"))
	f.gate.onEnsure = func(int, machines.ProgressFunc) error { return machines.ErrCrashLoop }
	saved := f.run(t)
	if saved.Status != protocol.TurnStatusFailed || saved.ErrorCode != turn.ErrorCodeMachineCrashLoop {
		t.Fatalf("turn: %s %q", saved.Status, saved.ErrorCode)
	}
}

func TestNonMachineTurnIsNotRetried(t *testing.T) {
	f := newMachineTurnFixture(t, false, newNodes(true), func(harness.TurnRequest, harness.Callbacks) *harness.TurnOutcome {
		return &harness.TurnOutcome{ErrorCode: "stream_read_error", ErrorMessage: "remote daemon disconnected"}
	})
	saved := f.run(t)
	if saved.Status != protocol.TurnStatusFailed || saved.ErrorCode != "stream_read_error" {
		t.Fatalf("turn: %s %q", saved.Status, saved.ErrorCode)
	}
	if n := len(f.runner.requests()); n != 1 {
		t.Fatalf("a persistent target must not be retried: %d runs", n)
	}
	if ids, _ := f.gate.calls(); len(ids) != 0 {
		t.Fatalf("gate called for a persistent target: %v", ids)
	}
	if s := f.machineStatuses(t); len(s) != 0 {
		t.Fatalf("machine statuses on a persistent target: %+v", s)
	}
}

func TestMachineTurnNotRetriedForNonMachineFailures(t *testing.T) {
	for _, tc := range []struct{ code, msg string }{
		{"llm_error", "API Error: 401 unauthorized"},
		{"context_length_exceeded", "prompt is too long"},
		{"out_of_credits", "Workspace credit balance exhausted"},
		{"error_max_turns", "Reached maximum turn limit"},
	} {
		f := newMachineTurnFixture(t, true, newNodes(true), func(harness.TurnRequest, harness.Callbacks) *harness.TurnOutcome {
			return &harness.TurnOutcome{ErrorCode: tc.code, ErrorMessage: tc.msg}
		})
		saved := f.run(t)
		if saved.Status != protocol.TurnStatusFailed {
			t.Fatalf("%s: %s", tc.code, saved.Status)
		}
		if n := len(f.runner.requests()); n != 1 {
			t.Fatalf("%s: retried (%d runs)", tc.code, n)
		}
		if ids, _ := f.gate.calls(); len(ids) != 1 {
			t.Fatalf("%s: gate calls %v", tc.code, ids)
		}
	}
}
