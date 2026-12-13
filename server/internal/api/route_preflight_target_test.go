package api

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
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
