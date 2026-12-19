package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestSubscriptionTurnNeverGatedOnCredits is TON-92 A on the turn path: a subscription or BYOK
// turn in a workspace with zero galaxia credits starts and completes (the coordinator never
// asks billing), and a provider's own "out of credits" error is shown as that provider's,
// never as galaxia's "Out of credits".
func TestSubscriptionTurnNeverGatedOnCredits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		route turn.RouteInfo
	}{
		{"claude subscription", turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "claude"}}},
		{"own key", turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: "prov-1", BaseURL: "https://api.anthropic.com", Provider: "anthropic"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. A normal turn runs: no credits check anywhere on the turn path.
			store := newMemStore()
			store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "sub",
				Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-5-5", RouteID: tc.route.Meta.RouteID, Status: protocol.ThreadStatusIdle}
			fail := false
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
				if fail {
					return &harness.TurnOutcome{ErrorCode: "insufficient_credits", ErrorMessage: "API Error: 402 insufficient credits on your account"}, nil
				}
				cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "hi"})
				return &harness.TurnOutcome{FinalText: "hi"}, nil
			}})
			resolver := func(context.Context, string, string, string) turn.RouteInfo { return tc.route }
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
			if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hello"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			_ = coord.WaitThreadIdle(context.Background(), "th")
			turns, _ := store.ListTurns(context.Background(), "th")
			if len(turns) != 1 || turns[0].Status != protocol.TurnStatusCompleted {
				t.Fatalf("subscription turn did not complete: %+v", turns)
			}

			// 2. The provider itself refuses for billing: its error, never galaxia's credits.
			fail = true
			if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "again"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			_ = coord.WaitThreadIdle(context.Background(), "th")
			ev := lastTurnFailedEvent(t, store, "th")
			switch ev.Code {
			case "out_of_credits", "model_out_of_credits", "insufficient_credits":
				t.Fatalf("own-route billing error shown as galaxia credits: %q %q", ev.Code, ev.Message)
			}
		})
	}
}
