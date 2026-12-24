package turn_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A turn on a route that can't run fails fast with the classified code, and the harness
// never starts (no hang, no raw stack trace).
func TestRoutePreflightFailsTurnBeforeHarnessStarts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		route    turn.RouteInfo
		check    turn.RouteAvailability
		wantCode string
	}{
		{
			name:  "subscription not connected",
			route: turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:claude"}},
			check: func(_ context.Context, in turn.RoutePreflightInput) *turn.RouteError {
				if in.UserID != "editor" {
					t.Errorf("subscription availability checked for %q, want the sender", in.UserID)
				}
				return turn.SubscriptionNotConnected(turn.SubscriptionLabel(in.Harness, in.RouteID))
			},
			wantCode: turn.ErrorCodeSubscriptionNotConnected,
		},
		{
			name:  "official unconfigured",
			route: turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official"}},
			check: func(context.Context, turn.RoutePreflightInput) *turn.RouteError {
				return turn.OfficialUnavailable("Official gateway not configured")
			},
			wantCode: turn.ErrorCodeOfficialUnavailable,
		},
		{
			name:     "byok without key or base url",
			route:    turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: "p1", RouteLabel: "DeepSeek"}},
			wantCode: turn.ErrorCodeMissingAPIKey,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{
				ID: "th", WorkspaceID: "default", CreatedByUserID: "creator", TargetID: "local-target", Title: "x",
				Harness: protocol.HarnessClaudeCode, ModelKey: modelFor(tc.route.Meta.RouteID), RouteID: tc.route.Meta.RouteID,
				Status: protocol.ThreadStatusIdle,
			}
			var started atomic.Bool
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
				started.Store(true)
				return &harness.TurnOutcome{FinalText: "ok"}, nil
			}})
			resolver := func(context.Context, string, string, string) turn.RouteInfo { return tc.route }
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
			if tc.check != nil {
				coord.SetRouteAvailability(tc.check)
			}
			begin := time.Now()
			if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi", UserID: "editor"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
				t.Fatalf("WaitThreadIdle: %v", err)
			}
			if time.Since(begin) > 3*time.Second {
				t.Fatalf("preflight failure took %s", time.Since(begin))
			}
			if started.Load() {
				t.Fatal("harness started on an unavailable route")
			}
			ev := lastTurnFailedEvent(t, store, "th")
			if ev.Code != tc.wantCode || ev.Message == "" {
				t.Fatalf("turn_failed = (%q, %q), want code %q", ev.Code, ev.Message, tc.wantCode)
			}
		})
	}
}

// modelFor picks a model key the route actually serves, so these cases exercise availability
// and not the (harness, route, model) coherence guard.
func modelFor(routeID string) string {
	if routeID == "official" {
		return "official/anthropic/claude-opus-5-5"
	}
	return "claude-opus-5-5"
}
