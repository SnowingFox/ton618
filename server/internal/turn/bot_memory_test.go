package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestCoordinatorBotTurnStructuredMemoryAndChangeTracking(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	store := newMemStore()
	store.threads["cap-mem"] = protocol.Thread{
		ID:               "cap-mem",
		WorkspaceID:      "default",
		TargetID:         "local-target",
		Cwd:              home,
		Title:            "Ops",
		Harness:          protocol.HarnessClaudeCode,
		Effort:           protocol.EffortHigh,
		Status:           protocol.ThreadStatusIdle,
		IsCaptain:        true,
		HarnessSessionID: "sess-mem",
	}

	var (
		mu       sync.Mutex
		memories = []protocol.CaptainMemory{
			{
				ID:        "mem-pin-1234",
				Kind:      protocol.MemoryKindDecision,
				Text:      "Never run docker builds on this Mac",
				Detail:    "Colima holds the live postgres container",
				Pinned:    true,
				CreatedAt: "2026-12-19T00:00:00Z",
				UpdatedAt: "2026-12-19T00:00:00Z",
			},
			{
				ID:        "mem-rec-5678",
				Kind:      protocol.MemoryKindPreference,
				Text:      "Keep UI restrained and reuse packages/ui",
				CreatedAt: "2026-12-20T00:00:00Z",
				UpdatedAt: "2026-12-20T00:00:00Z",
			},
		}
		onTurn func()
		got    []harness.TurnRequest
	)

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			got = append(got, req)
			if onTurn != nil {
				onTurn()
			}
			return &harness.TurnOutcome{FinalText: "ok", SessionID: "sess-mem"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &shellTarget{home: home}}}, reg, nil, nil)
	coord.SetCaptainConfig("http://127.0.0.1:8618", nil)
	coord.SetCaptainMemoryProvider(func(_ context.Context, _ protocol.Thread, _ *string) ([]protocol.CaptainMemory, int, bool, error) {
		mu.Lock()
		defer mu.Unlock()
		out := make([]protocol.CaptainMemory, len(memories))
		copy(out, memories)
		return out, len(out), true, nil
	})

	run := func(msg string) harness.TurnRequest {
		t.Helper()
		if _, err := coord.StartTurn(ctx, "cap-mem", turn.StartTurnInput{Message: msg}); err != nil {
			t.Fatalf("StartTurn(%q): %v", msg, err)
		}
		if err := coord.WaitThreadIdle(ctx, "cap-mem"); err != nil {
			t.Fatalf("WaitThreadIdle(%q): %v", msg, err)
		}
		return got[len(got)-1]
	}

	first := run("hello")
	if !strings.Contains(first.SystemInstructions, "## Memory\n\n[ton618: captain memory") {
		t.Fatalf("expected structured ## Memory section:\n%s", first.SystemInstructions)
	}
	if !strings.Contains(first.SystemInstructions, "[pinned] [decision] 2026-12-19 Never run docker builds on this Mac") {
		t.Fatalf("expected pinned decision in preamble:\n%s", first.SystemInstructions)
	}
	if !strings.Contains(first.SystemInstructions, "ton memory show mem-pin-") {
		t.Fatalf("expected detail hint in preamble:\n%s", first.SystemInstructions)
	}
	if !strings.Contains(first.SystemInstructions, "ton memory ls|add|edit|rm|show") {
		t.Fatalf("expected ton memory CLI guidance in preamble:\n%s", first.SystemInstructions)
	}

	// The captain adds its own memory during a turn: absorbed at turn end, not echoed back.
	onTurn = func() {
		mu.Lock()
		memories = append(memories, protocol.CaptainMemory{
			ID:        "mem-own-9999",
			Kind:      protocol.MemoryKindLearning,
			Text:      "Self-added learning during turn",
			CreatedAt: "2026-12-20T01:00:00Z",
			UpdatedAt: "2026-12-20T01:00:00Z",
		})
		mu.Unlock()
	}
	run("work")
	onTurn = nil
	if third := run("after self add"); third.Prompt != "after self add" {
		t.Fatalf("captain's own memory add must be absorbed, got prefix: %q", third.Prompt)
	}

	// An owner edits memory between turns: resumed session receives the updated Memory prefix.
	mu.Lock()
	memories = append(memories, protocol.CaptainMemory{
		ID:        "mem-owner-7777",
		Kind:      protocol.MemoryKindConvention,
		Text:      "Always ship dark mode screenshots",
		CreatedAt: "2026-12-20T02:00:00Z",
		UpdatedAt: "2026-12-20T02:00:00Z",
	})
	mu.Unlock()
	coord.NoteBotFilesEdited("cap-mem")

	fourth := run("status?")
	if !strings.HasPrefix(fourth.Prompt, turn.BotFilesChangedMarker+" Your Memory changed") ||
		!strings.Contains(fourth.Prompt, "Always ship dark mode screenshots") ||
		!strings.HasSuffix(fourth.Prompt, "status?") {
		t.Fatalf("expected Memory changed prefix, got: %q", fourth.Prompt)
	}
}
