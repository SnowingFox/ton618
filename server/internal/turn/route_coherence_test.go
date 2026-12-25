package turn_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The prod failure (TON-144, TH-2 turn 7): a captain on Claude Code with the Magpie model id
// "codex/gpt-6.3-astra" on route magpie, and no reachable Magpie (its device dropped). The turn
// must fail before launch with a calm, classified error instead of running Claude Code's own
// login with `--model codex/gpt-6.3-astra` ([claude-code:unrecognized_model]).
func TestRouteCoherenceStopsTheProdCombinationBeforeLaunch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		harness  protocol.HarnessID
		routeID  string
		model    string
		route    turn.RouteInfo
		wantCode string
		wantText string
	}{
		{
			name:     "magpie model, no magpie gateway (prod TH-2)",
			harness:  protocol.HarnessClaudeCode,
			routeID:  "magpie",
			model:    "codex/gpt-6.3-astra",
			route:    turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie"}},
			wantCode: turn.ErrorCodeMagpieUnavailable,
			wantText: "GPT-6.3 Astra runs on Magpie",
		},
		{
			name:     "magpie route that fell back to a subscription",
			harness:  protocol.HarnessClaudeCode,
			routeID:  "magpie",
			model:    "codex/gpt-6.3-astra",
			route:    turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "magpie"}},
			wantCode: turn.ErrorCodeMagpieUnavailable,
		},
		{
			name:     "codex subscription on claude code",
			harness:  protocol.HarnessClaudeCode,
			routeID:  "subscription:codex",
			model:    "gpt-6.3-astra",
			route:    turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:codex"}},
			wantCode: turn.ErrorCodeRouteMismatch,
			wantText: "GPT-6.3 Astra isn't available on Claude Code here",
		},
		{
			name:     "official model the harness can't speak",
			harness:  protocol.HarnessCodex,
			routeID:  "official",
			model:    "official/zai/glm-5.4",
			route:    turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", BaseURL: "http://x/gateway/official"}},
			wantCode: turn.ErrorCodeRouteMismatch,
		},
		{
			name:     "a claude model that official had",
			harness:  protocol.HarnessClaudeCode,
			routeID:  "official",
			model:    "official/anthropic/claude-opus-5-5",
			route:    turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", BaseURL: "http://x/gateway/official"}},
			wantCode: turn.ErrorCodeRouteMismatch,
			wantText: "Claude Opus 5.5 isn't offered on Official any more. Pick a model to continue.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{
				ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "x",
				Harness: tc.harness, ModelKey: tc.model, RouteID: tc.routeID,
				Status: protocol.ThreadStatusIdle,
			}
			var started atomic.Bool
			reg := harness.NewRegistry(nil)
			for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex} {
				reg.Register(&fakeRunner{id: h, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
					started.Store(true)
					return &harness.TurnOutcome{FinalText: "ok"}, nil
				}})
			}
			resolver := func(context.Context, string, string, string) turn.RouteInfo { return tc.route }
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
			if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "为什么 cancelled 了？"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
				t.Fatalf("WaitThreadIdle: %v", err)
			}
			if started.Load() {
				t.Fatal("harness started on a combination its route can't serve")
			}
			ev := lastTurnFailedEvent(t, store, "th")
			if ev.Code != tc.wantCode {
				t.Fatalf("turn_failed code = %q (%q), want %q", ev.Code, ev.Message, tc.wantCode)
			}
			if tc.wantText != "" && !strings.Contains(ev.Message, tc.wantText) {
				t.Fatalf("turn_failed message = %q, want it to contain %q", ev.Message, tc.wantText)
			}
			if strings.Contains(ev.Message, "unrecognized_model") {
				t.Fatalf("raw CLI warning leaked: %q", ev.Message)
			}
		})
	}
}

// A per-turn override is applied onto the thread before the guard runs: switching the model in
// the send itself can't sneak a Magpie id past it.
func TestRouteCoherenceCoversPerTurnOverrides(t *testing.T) {
	store := newMemStore()
	store.threads["th"] = protocol.Thread{
		ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "official/openai/gpt-6.3-astra", RouteID: "official",
		Status: protocol.ThreadStatusIdle,
	}
	var started atomic.Bool
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		started.Store(true)
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	resolver := func(_ context.Context, _, routeID, _ string) turn.RouteInfo {
		if routeID == "magpie" {
			return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie"}}
		}
		return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", BaseURL: "http://x"}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
	if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{
		Message: "hi", ModelKey: "codex/gpt-6.3-astra", RouteID: "magpie",
	}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	if started.Load() {
		t.Fatal("harness started on an overridden Magpie model with no gateway")
	}
	if ev := lastTurnFailedEvent(t, store, "th"); ev.Code != turn.ErrorCodeMagpieUnavailable {
		t.Fatalf("turn_failed code = %q, want %q", ev.Code, turn.ErrorCodeMagpieUnavailable)
	}
}

// The aux path (/btw side questions) runs the thread's model too and passes the same guard.
func TestRouteCoherenceGuardsSideQuestions(t *testing.T) {
	store := newMemStore()
	store.threads["th"] = protocol.Thread{
		ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "codex/gpt-6.3-astra", RouteID: "magpie",
		Status: protocol.ThreadStatusIdle,
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie"}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
	_, err := coord.AskBtw(context.Background(), "th", "what model?", nil)
	if err == nil || !strings.Contains(err.Error(), "runs on Magpie") {
		t.Fatalf("AskBtw err = %v, want the magpie_unavailable guard", err)
	}
}
