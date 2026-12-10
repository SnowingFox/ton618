package turn_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type recordingIssuer struct {
	mu      sync.Mutex
	issued  []string // turn ids
	routes  []string
	revoked []string
}

func (r *recordingIssuer) IssueTurnToken(_ context.Context, _, _, turnID, routeID string, _ time.Duration) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.issued = append(r.issued, turnID)
	r.routes = append(r.routes, routeID)
	return "ton_tt_" + turnID, nil
}

func (r *recordingIssuer) RevokeTurnToken(_ context.Context, tok string) {
	r.mu.Lock()
	r.revoked = append(r.revoked, tok)
	r.mu.Unlock()
}

// Official routes need a credential on every target: the coordinator issues a turn token,
// points the harness at the server's official gateway, exports TON618_TOKEN for the `ton`
// CLI and revokes the token when the turn ends.
func TestOfficialRouteIssuesTurnTokenOnLocalAndDockerTargets(t *testing.T) {
	for _, tc := range []struct {
		kind     protocol.TargetKind
		wantBase string
	}{
		{protocol.TargetKindLocal, "http://127.0.0.1:8654/gateway/official"},
		{protocol.TargetKindDocker, "http://host.docker.internal:8654/gateway/official"},
	} {
		store := newMemStore()
		store.targets["tgt"] = protocol.ExecutionTarget{ID: "tgt", NodeID: "local-node", Name: "t", Kind: tc.kind, Status: protocol.TargetStatusOnline, DefaultCwd: "/w"}
		store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "tgt", Cwd: "/w", Title: "x",
			Harness: protocol.HarnessClaudeCode, ModelKey: "official/auto/claude-sonnet-5-5", RouteID: "official", Status: protocol.ThreadStatusIdle}

		var mu sync.Mutex
		var captured harness.TurnRequest
		reg := harness.NewRegistry(nil)
		reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			captured = req
			mu.Unlock()
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		}})
		resolver := func(_ context.Context, _, _, modelKey string) turn.RouteInfo {
			return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{
				RouteID: "official", BaseURL: "http://127.0.0.1:8654/gateway/official", ProviderModelID: "auto/claude-sonnet-5-5"}}
		}
		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
		coord.SetCaptainConfig("http://127.0.0.1:8654", nil)
		issuer := &recordingIssuer{}
		coord.SetTurnTokenIssuer(issuer)

		res, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		req := captured
		mu.Unlock()
		tok := "ton_tt_" + res.ID
		if req.RouteMeta.BaseURL != tc.wantBase || req.RouteMeta.APIKey != tok || req.RouteMeta.Headers != nil {
			t.Fatalf("%s: route meta %+v", tc.kind, req.RouteMeta)
		}
		if req.ExtraEnv["TON618_TOKEN"] != tok {
			t.Fatalf("%s: TON618_TOKEN = %q", tc.kind, req.ExtraEnv["TON618_TOKEN"])
		}
		env := harness.BuildRouteEnv(protocol.HarnessClaudeCode, req)
		if env["ANTHROPIC_BASE_URL"] != tc.wantBase || env["ANTHROPIC_AUTH_TOKEN"] != tok {
			t.Fatalf("%s: harness env %v", tc.kind, env)
		}
		issuer.mu.Lock()
		if len(issuer.routes) != 1 || issuer.routes[0] != "official" || len(issuer.revoked) != 1 || issuer.revoked[0] != tok {
			t.Fatalf("%s: issued %v revoked %v", tc.kind, issuer.routes, issuer.revoked)
		}
		issuer.mu.Unlock()
	}
}

// Magpie routes on persistent targets keep their direct URL and get no token.
func TestMagpieRouteOnLocalTargetGetsNoTurnToken(t *testing.T) {
	store := newMemStore()
	store.targets["tgt"] = protocol.ExecutionTarget{ID: "tgt", NodeID: "local-node", Name: "t", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "tgt", Title: "x", Harness: protocol.HarnessClaudeCode,
		ModelKey: "auto/claude-sonnet-5-5", RouteID: "magpie", Status: protocol.ThreadStatusIdle}
	var captured harness.TurnRequest
	var mu sync.Mutex
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		captured = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: "http://127.0.0.1:3425"}}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
	issuer := &recordingIssuer{}
	coord.SetTurnTokenIssuer(issuer)
	if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if captured.RouteMeta.BaseURL != "http://127.0.0.1:3425" || captured.ExtraEnv["TON618_TOKEN"] != "" || len(issuer.issued) != 0 {
		t.Fatalf("magpie local: %+v env=%v issued=%v", captured.RouteMeta, captured.ExtraEnv, issuer.issued)
	}
}
