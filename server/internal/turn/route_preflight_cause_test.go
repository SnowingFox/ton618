package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The check before a turn hears which thread it is for, and who is confirmed to have caused it, not only whom it acts for.
// So a route can refuse for that reason before the harness starts.
func TestRouteCheckHearsTheThreadAndTheCause(t *testing.T) {
	for _, tc := range []struct{ name, actsFor, causedBy string }{
		{"their own message", "alice", "alice"},
		{"something that bob set off", "alice", "bob"},
		{"nobody is confirmed", "alice", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", CreatedByUserID: "alice", TargetID: "local-target", Title: "x",
				Harness: protocol.HarnessClaudeCode, ModelKey: modelFor("official"), RouteID: "official", Status: protocol.ThreadStatusIdle}
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
				t.Error("the harness started")
				return &harness.TurnOutcome{}, nil
			}})
			route := func(context.Context, string, string, string) turn.RouteInfo {
				return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official"}}
			}
			c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, route)
			heard := make(chan turn.RoutePreflightInput, 1)
			c.SetRouteAvailability(func(_ context.Context, in turn.RoutePreflightInput) *turn.RouteError {
				heard <- in
				return &turn.RouteError{Code: "refused", Message: "no"}
			})
			if _, err := c.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi", UserID: tc.actsFor, CausedBy: tc.causedBy}); err != nil {
				t.Fatal(err)
			}
			if err := c.WaitThreadIdle(context.Background(), "th"); err != nil {
				t.Fatal(err)
			}
			if in := <-heard; in.ThreadID != "th" || in.UserID != tc.actsFor || in.CausedBy != tc.causedBy {
				t.Fatalf("thread %q, acts for %q, caused by %q; want th, %q, %q", in.ThreadID, in.UserID, in.CausedBy, tc.actsFor, tc.causedBy)
			}
		})
	}
}
