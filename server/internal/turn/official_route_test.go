package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type recordingIssuer struct {
	mu      sync.Mutex
	issued  []string // turn ids
	routes  []string
	revoked []string
}

func (r *recordingIssuer) IssueTurnToken(_ context.Context, _, _, turnID, routeID, _ string, _ time.Duration) (string, error) {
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
// points the harness at the server's official gateway, exports GALAXIA_TOKEN for the `galaxia`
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
		if req.ExtraEnv["GALAXIA_TOKEN"] != tok {
			t.Fatalf("%s: GALAXIA_TOKEN = %q", tc.kind, req.ExtraEnv["GALAXIA_TOKEN"])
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
	if captured.RouteMeta.BaseURL != "http://127.0.0.1:3425" || captured.ExtraEnv["GALAXIA_TOKEN"] != "" || len(issuer.issued) != 0 {
		t.Fatalf("magpie local: %+v env=%v issued=%v", captured.RouteMeta, captured.ExtraEnv, issuer.issued)
	}
}

// Machine turns reach the server through the machine listener (SetMachineServerURL), never
// the main listener: the gateway base and GALAXIA_API_URL both use it.
func TestMachineTurnUsesMachineListener(t *testing.T) {
	for _, tc := range []struct {
		route, wantGateway string
	}{
		{"official", "http://host.docker.internal:8664/gateway/official"},
		{"magpie", "http://host.docker.internal:8664/gateway/r/magpie"},
	} {
		store := newMemStore()
		store.targets["mt"] = protocol.ExecutionTarget{ID: "mt", NodeID: "machine-m1", Name: "m1", Kind: protocol.TargetKindLocal,
			Status: protocol.TargetStatusOnline, DefaultCwd: "/workspace", MachineID: "m1"}
		store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "mt", Title: "x",
			Harness: protocol.HarnessClaudeCode, ModelKey: "auto/claude-sonnet-5-5", RouteID: tc.route, Status: protocol.ThreadStatusIdle}
		var mu sync.Mutex
		var captured harness.TurnRequest
		reg := harness.NewRegistry(nil)
		reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			captured = req
			mu.Unlock()
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		}})
		kind := protocol.RouteKindOfficial
		if tc.route == "magpie" {
			kind = protocol.RouteKindMagpie
		}
		resolver := func(context.Context, string, string, string) turn.RouteInfo {
			return turn.RouteInfo{RouteKind: kind, Meta: harness.RouteMeta{RouteID: tc.route, BaseURL: "http://127.0.0.1:3425"}}
		}
		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
		coord.SetCaptainConfig("http://127.0.0.1:8654", nil)
		coord.SetMachineServerURL("http://host.docker.internal:8664/")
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
		if req.RouteMeta.BaseURL != tc.wantGateway || req.RouteMeta.APIKey != tok {
			t.Fatalf("%s: route meta %+v", tc.route, req.RouteMeta)
		}
		if req.ExtraEnv["GALAXIA_API_URL"] != "http://host.docker.internal:8664" || req.ExtraEnv["GALAXIA_TOKEN"] != tok {
			t.Fatalf("%s: env %v", tc.route, req.ExtraEnv)
		}
		if strings.Contains(req.SystemInstructions, ":8654") {
			t.Fatalf("%s: the main listener leaked into the brief", tc.route)
		}
		issuer.mu.Lock()
		if len(issuer.issued) != 1 || issuer.routes[0] != tc.route {
			t.Fatalf("%s: issued %v routes %v", tc.route, issuer.issued, issuer.routes)
		}
		issuer.mu.Unlock()
	}
}

// Containers are not the local owner, so the `galaxia` CLI on a docker target gets a turn token
// even when the model route needs none; that token has no model route (no gateway access).
func TestDockerTargetGetsRoutelessCLIToken(t *testing.T) {
	store := newMemStore()
	store.targets["dk"] = protocol.ExecutionTarget{ID: "dk", NodeID: "local-node", Name: "box", Kind: protocol.TargetKindDocker, Status: protocol.TargetStatusOnline, DefaultCwd: "/w"}
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "dk", Title: "x", Harness: protocol.HarnessClaudeCode,
		ModelKey: "auto/claude-sonnet-5-5", RouteID: "sub", Status: protocol.ThreadStatusIdle}
	var mu sync.Mutex
	var captured harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		captured = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription}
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
	defer mu.Unlock()
	tok := "ton_tt_" + res.ID
	if captured.ExtraEnv["GALAXIA_TOKEN"] != tok || captured.ExtraEnv["GALAXIA_API_URL"] != "http://host.docker.internal:8654" {
		t.Fatalf("docker env %v", captured.ExtraEnv)
	}
	if captured.RouteMeta.APIKey == tok {
		t.Fatal("subscription route got the CLI token as its model key")
	}
	issuer.mu.Lock()
	defer issuer.mu.Unlock()
	if len(issuer.routes) != 1 || issuer.routes[0] != "" || len(issuer.revoked) != 1 || issuer.revoked[0] != tok {
		t.Fatalf("issued routes %v revoked %v", issuer.routes, issuer.revoked)
	}
}

// identityResolver is stubNodeResolver plus the daemon identities node.NodeHub reports.
type identityResolver struct {
	stubNodeResolver
	kind string
}

func (r identityResolver) Identity(id string) (node.NodeIdentity, bool) {
	return node.NodeIdentity{NodeID: id, Kind: r.kind, WorkspaceID: "default"}, r.kind != ""
}

// TON-140 regression: a captain on a paired device of a jwt server (prod TH-2) ran its `galaxia` CLI
// with GALAXIA_API_URL = the server and no GALAXIA_TOKEN, so every call reached the server with no
// credentials and got 401. Every turn on a jwt server, and every turn on a paired device or
// pool host, now gets a routeless turn token for the CLI (revoked when the turn ends); a local
// server's turns on its own computer keep the local owner secret.
func TestDeviceAndJWTTurnsGetCLIToken(t *testing.T) {
	for _, tc := range []struct {
		name   string
		strict bool   // jwt server (SetStrictNodeTenancy)
		kind   string // daemon identity of the target's node
		want   bool
	}{
		{"jwt server, paired device", true, "device", true},
		{"jwt server, shared daemon", true, "daemon", true},
		{"local server, paired device", false, "device", true},
		{"local server, pool host", false, "pool", true},
		{"local server, desktop daemon", false, "daemon", false},
	} {
		mem := newMemStore()
		mem.targets["dev"] = protocol.ExecutionTarget{ID: "dev", NodeID: "device-1", Name: "Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/w"}
		mem.threads["cap"] = protocol.Thread{ID: "cap", WorkspaceID: "default", TargetID: "dev", Title: "galaxia", Harness: protocol.HarnessClaudeCode,
			ModelKey: "codex/gpt-6.3-astra", RouteID: "magpie", Status: protocol.ThreadStatusIdle, IsCaptain: true, Cwd: "/w", CreatedByUserID: "owner"}
		// The device's row: the owner's personal device (strict tenancy checks it).
		store := &nodeRowStore{memStore: mem, nodes: map[string]protocol.NodeInfo{
			"device-1": {ID: "device-1", WorkspaceID: "default", Kind: tc.kind, OwnerUserID: "owner"},
		}}
		var mu sync.Mutex
		var captured harness.TurnRequest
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
		nodes := identityResolver{stubNodeResolver: stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, kind: tc.kind}
		coord := turn.NewCoordinator(store, nodes, reg, nil, resolver)
		coord.SetCaptainConfig("https://galaxia.example", nil)
		coord.SetStrictNodeTenancy(tc.strict)
		issuer := &recordingIssuer{}
		coord.SetTurnTokenIssuer(issuer)
		res, err := coord.StartTurn(context.Background(), "cap", turn.StartTurnInput{Message: "galaxia fleet"})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "cap"); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		env := captured.ExtraEnv
		mu.Unlock()
		tok := "ton_tt_" + res.ID
		if tc.want {
			if env["GALAXIA_TOKEN"] != tok || env["GALAXIA_API_URL"] != "https://galaxia.example" {
				t.Errorf("%s: env GALAXIA_TOKEN=%q GALAXIA_API_URL=%q, want the turn token for the server", tc.name, env["GALAXIA_TOKEN"], env["GALAXIA_API_URL"])
			}
			if captured.RouteMeta.APIKey == tok || captured.RouteMeta.BaseURL != "http://127.0.0.1:3425" {
				t.Errorf("%s: a CLI token must not reroute the model: %+v", tc.name, captured.RouteMeta)
			}
			issuer.mu.Lock()
			if len(issuer.routes) != 1 || issuer.routes[0] != "" || len(issuer.revoked) != 1 || issuer.revoked[0] != tok {
				t.Errorf("%s: issued %v revoked %v, want one routeless token revoked at turn end", tc.name, issuer.routes, issuer.revoked)
			}
			issuer.mu.Unlock()
		} else if env["GALAXIA_TOKEN"] != "" || len(issuer.issued) != 0 {
			t.Errorf("%s: got a turn token %q; the local secret serves the server's own computer", tc.name, env["GALAXIA_TOKEN"])
		}
		coord.Shutdown(context.Background())
	}
}
