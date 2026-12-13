package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type baselineMemStore struct {
	*memStore
	bmu       sync.Mutex
	baselines map[string]struct {
		harness string
		snap    protocol.UsageSnapshot
	}
}

func (s *baselineMemStore) GetUsageBaseline(_ context.Context, threadID string) (string, *protocol.UsageSnapshot, error) {
	s.bmu.Lock()
	defer s.bmu.Unlock()
	b, ok := s.baselines[threadID]
	if !ok {
		return "", nil, nil
	}
	snap := b.snap
	return b.harness, &snap, nil
}

func (s *baselineMemStore) PutUsageBaseline(_ context.Context, threadID, harnessID, sessionID string, snap protocol.UsageSnapshot) error {
	s.bmu.Lock()
	defer s.bmu.Unlock()
	snap.SessionID = sessionID
	s.baselines[threadID] = struct {
		harness string
		snap    protocol.UsageSnapshot
	}{harnessID, snap}
	return nil
}

// The coordinator hands the stored baseline to the harness (same harness only), the normalizer
// stores the turn's cumulative snapshot as the next baseline, and the snapshot never reaches
// thread_events or the realtime stream.
func TestUsageBaselineRoundTripStaysServerSide(t *testing.T) {
	base := &baselineMemStore{memStore: newMemStore(), baselines: map[string]struct {
		harness string
		snap    protocol.UsageSnapshot
	}{}}
	base.threads["thr-u"] = protocol.Thread{
		ID: "thr-u", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp/repo", Title: "Usage",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-test", Status: protocol.ThreadStatusIdle,
		HarnessSessionID: "sess-1",
	}
	prev := protocol.UsageSnapshot{SessionID: "sess-1", Models: map[string]protocol.UsageCounters{"claude-opus-test": {Input: 10, Output: 2}}}
	_ = base.PutUsageBaseline(context.Background(), "thr-u", string(protocol.HarnessClaudeCode), "sess-1", prev)

	hub := realtime.NewHub(base)
	defer hub.Close()

	var gotBaseline *protocol.UsageSnapshot
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			gotBaseline = req.UsageBaseline
			u := &protocol.TurnUsage{InputTokens: 5, OutputTokens: 1, TotalTokens: 6, CostUSD: 0.01}
			cb.OnEvent(protocol.StreamEvent{Type: "turn_usage", TurnID: req.TurnID, Usage: u, UsageSnapshot: &protocol.UsageSnapshot{
				SessionID: "sess-1", Models: map[string]protocol.UsageCounters{"claude-opus-test": {Input: 15, Output: 3}},
			}})
			return &harness.TurnOutcome{SessionID: "sess-1", Usage: u}, nil
		},
	})
	coord := turn.NewCoordinator(base, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, hub, nil)
	hub.SetActions(coord)

	if _, err := coord.StartTurn(context.Background(), "thr-u", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "thr-u"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	if gotBaseline == nil || gotBaseline.Models["claude-opus-test"].Input != 10 {
		t.Fatalf("harness did not receive the stored baseline: %+v", gotBaseline)
	}
	h, snap, _ := base.GetUsageBaseline(context.Background(), "thr-u")
	if h != string(protocol.HarnessClaudeCode) || snap == nil || snap.Models["claude-opus-test"].Input != 15 {
		t.Fatalf("baseline not updated: %q %+v", h, snap)
	}
	base.mu.Lock()
	defer base.mu.Unlock()
	for _, rec := range base.events["thr-u"] {
		if rec.Event.UsageSnapshot != nil || strings.Contains(string(rec.Raw), "sess-1") || strings.Contains(strings.ToLower(string(rec.Raw)), "snapshot") {
			t.Fatalf("usage snapshot leaked into a persisted event: %s", rec.Raw)
		}
	}
	if len(base.usages) == 0 || base.usages[len(base.usages)-1].InputTokens != 5 {
		t.Fatalf("turn usage not persisted: %+v", base.usages)
	}
}

// A baseline recorded by another harness is not handed over.
func TestUsageBaselineIgnoredForOtherHarness(t *testing.T) {
	base := &baselineMemStore{memStore: newMemStore(), baselines: map[string]struct {
		harness string
		snap    protocol.UsageSnapshot
	}{}}
	base.threads["thr-x"] = protocol.Thread{
		ID: "thr-x", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp/repo", Title: "Usage",
		Harness: protocol.HarnessClaudeCode, ModelKey: "m", Status: protocol.ThreadStatusIdle,
	}
	_ = base.PutUsageBaseline(context.Background(), "thr-x", string(protocol.HarnessCodex), "codex-thr", protocol.UsageSnapshot{})
	hub := realtime.NewHub(base)
	defer hub.Close()
	called := false
	var got *protocol.UsageSnapshot
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		called, got = true, req.UsageBaseline
		return &harness.TurnOutcome{}, nil
	}})
	coord := turn.NewCoordinator(base, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, hub, nil)
	hub.SetActions(coord)
	if _, err := coord.StartTurn(context.Background(), "thr-x", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-x")
	if !called || got != nil {
		t.Fatalf("baseline from another harness must be ignored (called=%v got=%+v)", called, got)
	}
}
