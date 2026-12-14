package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A subscription model the caller's own computer can't serve (offline, or no CLI login) only
// fails turns that run on that computer. A turn on a cloud machine or remote target may be
// logged in there, so the preflight lets the harness decide.
func TestSubscriptionPreflightOnlyGatesTurnsOnTheCallersComputer(t *testing.T) {
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	s := NewServer(Dependencies{Config: cfg})
	s.aggregator = provider.NewAggregator("ws-1", nil)
	route := "subscription:claude"
	s.discoveryCache["ws-1|user-1||"] = cachedDiscoveryEntry{at: time.Now(), disc: &provider.AggregatedDiscovery{
		Models: []protocol.ModelCatalogEntry{{Key: "claude-x", RouteID: route, Unavailable: true}},
	}}
	in := turn.RoutePreflightInput{
		WorkspaceID: "ws-1", UserID: "user-1", Harness: protocol.HarnessClaudeCode,
		ModelKey: "claude-x", RouteID: route,
		Route: turn.RouteInfo{RouteKind: protocol.RouteKindSubscription},
	}
	in.TargetIsLocal = true
	if rerr := s.routeAvailabilityForTurn(context.Background(), in); rerr == nil {
		t.Fatal("a local turn on an unavailable subscription should fail preflight")
	}
	in.TargetIsLocal = false
	if rerr := s.routeAvailabilityForTurn(context.Background(), in); rerr != nil {
		t.Fatalf("a remote-target turn was refused: %+v", rerr)
	}
}

type fakeConnStore struct{ rows []db.ModelConnectionRow }

func (f fakeConnStore) ListModelConnections(_ context.Context, userID, provider string) ([]db.ModelConnectionRow, error) {
	var out []db.ModelConnectionRow
	for _, r := range f.rows {
		if r.UserID == userID && r.Provider == provider {
			out = append(out, r)
		}
	}
	return out, nil
}
func (fakeConnStore) GetModelConnection(context.Context, string) (db.ModelConnectionRow, error) {
	return db.ModelConnectionRow{}, db.ErrNotFound
}
func (fakeConnStore) UpsertModelConnection(context.Context, db.ModelConnectionRow) error { return nil }
func (fakeConnStore) SetModelConnectionStatus(context.Context, string, string, string) error {
	return nil
}
func (fakeConnStore) DeleteModelConnection(context.Context, string, string) error { return nil }

// TON-130: a Codex CLI that is installed but signed out on the turn's computer fails the turn
// before launch with "Codex is signed out on <device>", not a raw OpenAI 401. A web sign-in
// makes the same models runnable again.
func TestSignedOutCLISubscriptionPreflight(t *testing.T) {
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	s := NewServer(Dependencies{Config: cfg})
	s.aggregator = provider.NewAggregator("ws-1", nil)
	route := "subscription:codex"
	signedOut := protocol.ModelCatalogEntry{
		Key: "gpt-x", RouteID: route, RouteKind: protocol.RouteKindSubscription,
		Unavailable: true, SignedOut: true, Connect: "codex",
		UnavailableReason: provider.SignedOutSubscriptionReason("Codex"),
	}
	s.discoveryCache["ws-1|user-1|node-1|"] = cachedDiscoveryEntry{at: time.Now(), disc: &provider.AggregatedDiscovery{
		Models: []protocol.ModelCatalogEntry{signedOut},
	}}
	in := turn.RoutePreflightInput{
		WorkspaceID: "ws-1", UserID: "user-1", Harness: protocol.HarnessCodex,
		ModelKey: "gpt-x", RouteID: route, TargetIsLocal: true, NodeID: "node-1", TargetName: "owner-mac",
		Route: turn.RouteInfo{RouteKind: protocol.RouteKindSubscription},
	}
	rerr := s.routeAvailabilityForTurn(context.Background(), in)
	if rerr == nil || rerr.Code != turn.ErrorCodeSubscriptionNotConnected || !strings.HasPrefix(rerr.Message, "Codex is signed out on owner-mac.") {
		t.Fatalf("got %+v", rerr)
	}

	// A web sign-in: the turn carries it, so the preflight passes and the catalog clears the mark.
	s.subscriptions = subscriptions.NewService(subscriptions.Options{Store: fakeConnStore{rows: []db.ModelConnectionRow{
		{ID: "c1", UserID: "user-1", Provider: "codex", Status: subscriptions.StatusConnected},
	}}})
	if rerr := s.routeAvailabilityForTurn(context.Background(), in); rerr != nil {
		t.Fatalf("web-signed-in turn refused: %+v", rerr)
	}
	disc := s.webSignInForCaller(context.Background(), &provider.AggregatedDiscovery{Models: []protocol.ModelCatalogEntry{signedOut}}, "user-1")
	if m := disc.Models[0]; m.SignedOut || m.Unavailable || m.Connect != "" {
		t.Fatalf("web sign-in did not clear the signed-out mark: %+v", m)
	}
	other := s.webSignInForCaller(context.Background(), &provider.AggregatedDiscovery{Models: []protocol.ModelCatalogEntry{signedOut}}, "user-2")
	if !other.Models[0].SignedOut {
		t.Fatal("another user's web sign-in cleared the mark")
	}
}
