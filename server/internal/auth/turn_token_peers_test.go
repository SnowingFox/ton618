package auth

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// peerGeneration plays a draining older server generation: it answers for the tokens the
// other Service minted, the way the drain socket does.
type peerGeneration struct{ minted *Service }

func (p peerGeneration) LookupTurnToken(_ context.Context, hash string) (Principal, time.Time, bool) {
	return p.minted.LookupTurnTokenHash(hash)
}

// TestTurnTokenFromDrainingGeneration (TON-145): without a shared kv a turn token lives only in
// the process that minted it. After a hot reload the new generation resolves the tokens of turns
// still draining in the old one, and stops as soon as the old one revokes them (turn ended).
func TestTurnTokenFromDrainingGeneration(t *testing.T) {
	cfg := config.Config{AuthMode: "jwt"}
	oldGen := NewService(nil, kv.NewMemory(), cfg, Options{})
	newGen := NewService(nil, kv.NewMemory(), cfg, Options{})
	ctx := context.Background()

	tok, err := oldGen.IssueTurnTokenForUser(ctx, "ws-1", "usr-1", "thr-1", "turn-1", "route-1", "official", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newGen.ResolveToken(ctx, tok); err == nil {
		t.Fatal("new generation resolved a token it never saw, without peers")
	}
	newGen.SetTurnTokenPeers(peerGeneration{oldGen})
	p, err := newGen.ResolveToken(ctx, tok)
	if err != nil || p.Kind != PrincipalTurn || p.TurnID != "turn-1" || p.UserID != "usr-1" || p.RouteID != "route-1" {
		t.Fatalf("resolve via draining generation = %+v, %v", p, err)
	}
	oldGen.RevokeTurnToken(ctx, tok)
	if _, err := newGen.ResolveToken(ctx, tok); err == nil {
		t.Fatal("token still resolves after the draining generation revoked it")
	}
}
