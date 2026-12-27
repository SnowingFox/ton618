package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-531: a model the agent program doesn't know ends the turn with a sentence and the way to pick another one.
func TestUnknownModelAsksForAnotherOne(t *testing.T) {
	store := newMemStore()
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Harness: protocol.HarnessOpenCode,
		ModelKey: "claude-opus-5-5", RouteID: "subscription:claude", Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(&failingStartRunner{id: protocol.HarnessOpenCode, err: &harness.UnknownModelError{Program: "OpenCode", Model: "claude-opus-5-5"}})
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:claude", ProviderModelID: "claude-opus-5-5"}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
	if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "th")
	ev := lastTurnFailedEvent(t, store, "th")
	if ev.Code != turn.ErrorCodeRouteMismatch || ev.Message != "OpenCode doesn't know the model claude-opus-5-5. Pick a model to continue." {
		t.Fatalf("code %q, message %q", ev.Code, ev.Message)
	}
}
