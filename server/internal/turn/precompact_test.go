package turn_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// precompactCalls records what the pre-turn compactor was asked, in order.
type precompactCalls struct {
	mu     sync.Mutex
	events []string
}

func (p *precompactCalls) add(ev string) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}

func (p *precompactCalls) list() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.events...)
}

func precompactThread(store *memStore, id string, h protocol.HarnessID, session string) {
	store.threads[id] = protocol.Thread{
		ID: id, WorkspaceID: "default", TargetID: "local-target",
		Harness: h, ModelKey: "claude-opus-5-5", RouteID: "default", HarnessSessionID: session,
	}
}

func precompactBlock(s *memStore, th, turnID string) (protocol.ChatBlock, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.blocks[th] {
		if b.TurnID == turnID && b.Kind == protocol.BlockKindToolCall && b.ToolName == "compact" {
			return b, true
		}
	}
	return protocol.ChatBlock{}, false
}

func runPrecompactTurn(t *testing.T, store *memStore, threadID, message string, used int64, compactErr error) ([]string, protocol.TurnRecord) {
	t.Helper()
	calls := &precompactCalls{}
	restore := turn.SetPreTurnCompactorForTest(turn.PreTurnCompactor{
		Usage: func(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest) (*protocol.ThreadContextUsage, error) {
			calls.add("usage:" + req.ProviderSessionID)
			return &protocol.ThreadContextUsage{UsedTokens: used, MaxTokens: 1_000_000}, nil
		},
		Compact: func(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest) (*harness.ClaudeCompactResult, error) {
			calls.add("compact:" + req.ProviderSessionID)
			if compactErr != nil {
				return nil, compactErr
			}
			return &harness.ClaudeCompactResult{PreTokens: used, PostTokens: 40_000}, nil
		},
	})
	t.Cleanup(restore)

	th := store.threads[threadID]
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: th.Harness, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		calls.add("turn:" + req.ProviderSessionID)
		return &harness.TurnOutcome{SessionID: req.ProviderSessionID}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: message})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), threadID)
	return calls.list(), rec
}

// A Claude Code session at or above the threshold compacts before the turn resumes it, and the
// turn shows one quiet "compact" line.
func TestFullClaudeSessionCompactsBeforeTheTurn(t *testing.T) {
	store := newMemStore()
	precompactThread(store, "th-full", protocol.HarnessClaudeCode, "sess-full")

	calls, rec := runPrecompactTurn(t, store, "th-full", "继续", 930_000, nil)
	want := []string{"usage:sess-full", "compact:sess-full", "turn:sess-full"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	}
	blk, ok := precompactBlock(store, "th-full", rec.ID)
	if !ok {
		t.Fatal("the turn shows a compaction line")
	}
	if blk.Status != string(protocol.ToolCallCompleted) || blk.Input["trigger"] != "before_turn" {
		t.Fatalf("compaction block = status %q input %v", blk.Status, blk.Input)
	}
}

// Below the threshold, nothing is compacted.
func TestClaudeSessionBelowThresholdIsLeftAlone(t *testing.T) {
	store := newMemStore()
	precompactThread(store, "th-ok", protocol.HarnessClaudeCode, "sess-ok")

	calls, rec := runPrecompactTurn(t, store, "th-ok", "继续", 600_000, nil)
	if len(calls) != 2 || calls[0] != "usage:sess-ok" || calls[1] != "turn:sess-ok" {
		t.Fatalf("calls = %v, want a probe then the turn", calls)
	}
	if _, ok := precompactBlock(store, "th-ok", rec.ID); ok {
		t.Fatal("no compaction line below the threshold")
	}
}

// A failed compaction never blocks the turn; the line shows the failure.
func TestFailedCompactionStillRunsTheTurn(t *testing.T) {
	store := newMemStore()
	precompactThread(store, "th-fail", protocol.HarnessClaudeCode, "sess-fail")

	calls, rec := runPrecompactTurn(t, store, "th-fail", "继续", 990_000, errors.New("compaction failed upstream"))
	if len(calls) != 3 || calls[2] != "turn:sess-fail" {
		t.Fatalf("calls = %v, the turn must still run", calls)
	}
	blk, ok := precompactBlock(store, "th-fail", rec.ID)
	if !ok || blk.Status != string(protocol.ToolCallError) {
		t.Fatalf("the compaction line shows the failure, got %+v", blk)
	}
}

// No session to resume, another harness, or a slash command as the message: no probe at all.
func TestPreTurnCompactionSkips(t *testing.T) {
	cases := []struct {
		name, msg, session string
		h                  protocol.HarnessID
	}{
		{"fresh session", "继续", "", protocol.HarnessClaudeCode},
		{"codex", "继续", "codex-sess", protocol.HarnessCodex},
		{"slash command", "/compact", "sess-slash", protocol.HarnessClaudeCode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			precompactThread(store, "th-skip", tc.h, tc.session)
			calls, _ := runPrecompactTurn(t, store, "th-skip", tc.msg, 999_000, nil)
			for _, c := range calls {
				if c != "turn:"+tc.session {
					t.Fatalf("calls = %v, want only the turn", calls)
				}
			}
		})
	}
}
