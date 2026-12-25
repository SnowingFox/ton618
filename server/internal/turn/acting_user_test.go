package turn_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const alicePersonalKey = "sk-ALICE-PERSONAL"

// ownerOnlyRoutes resolves like api.ResolveModelRouteForUser: alice's personal BYOK provider
// serves only alice; anyone else gets it withheld (ForeignPersonalRoute), bob his own key.
type ownerOnlyRoutes struct {
	mu    sync.Mutex
	users []string
}

func (o *ownerOnlyRoutes) resolve(_ context.Context, _, userID, routeID, modelKey string) turn.RouteInfo {
	o.mu.Lock()
	o.users = append(o.users, userID)
	o.mu.Unlock()
	switch {
	case routeID == "prov-alice-personal" && userID == "u-alice":
		return turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{
			RouteID: routeID, BaseURL: "https://api.anthropic.com", APIKey: alicePersonalKey, Provider: "anthropic", ProviderModelID: modelKey}}
	case routeID == "prov-alice-personal":
		return turn.ForeignPersonalRoute(routeID)
	case routeID == "prov-bob-personal" && userID == "u-bob":
		return turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{
			RouteID: routeID, BaseURL: "https://api.anthropic.com", APIKey: "sk-BOB-PERSONAL", Provider: "anthropic", ProviderModelID: modelKey}}
	case routeID == "prov-bob-personal":
		return turn.ForeignPersonalRoute(routeID)
	}
	return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", BaseURL: "http://127.0.0.1:8654/gateway/official"}}
}

func (o *ownerOnlyRoutes) calls() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.users...)
}

// userIssuer records the user each turn token is bound to.
type userIssuer struct {
	recordingIssuer
	mu    sync.Mutex
	users []string
}

func (u *userIssuer) IssueTurnTokenForUser(ctx context.Context, ws, userID, threadID, turnID, routeID, kind string, ttl time.Duration) (string, error) {
	u.mu.Lock()
	u.users = append(u.users, userID)
	u.mu.Unlock()
	return u.IssueTurnToken(ctx, ws, threadID, turnID, routeID, kind, ttl)
}

func aliceThread(routeID string) protocol.Thread {
	model := "claude-opus-5-5"
	if routeID == "official" {
		model = "official/zai/glm-5.4" // Official has no Claude
	}
	return protocol.Thread{
		ID: "th-alice", WorkspaceID: "ws", TargetID: "local-target", Title: "x", Visibility: "workspace",
		CreatedByUserID: "u-alice", Harness: protocol.HarnessClaudeCode, ModelKey: model,
		RouteID: routeID, Status: protocol.ThreadStatusIdle,
	}
}

func envHasValue(env map[string]string, needle string) string {
	for k, v := range env {
		if strings.Contains(v, needle) {
			return k
		}
	}
	return ""
}

// TON-107: bob, another member, sends on alice's workspace thread whose model is alice's
// personal BYOK key. The route is resolved for bob, the turn fails with a clear route error
// before the harness starts, and alice's key never reaches the agent's environment.
func TestMemberTurnOnOwnersPersonalRouteNeverGetsTheOwnersKey(t *testing.T) {
	store := newMemStore()
	store.threads["th-alice"] = aliceThread("prov-alice-personal")
	var started bool
	var captured harness.TurnRequest
	var mu sync.Mutex
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		started, captured = true, req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	routes := &ownerOnlyRoutes{}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetUserRouteResolver(routes.resolve)
	issuer := &userIssuer{}
	coord.SetTurnTokenIssuer(issuer)

	if _, err := coord.StartTurn(context.Background(), "th-alice", turn.StartTurnInput{Message: "run: env | grep -i api_key", UserID: "u-bob"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-alice"); err != nil {
		t.Fatal(err)
	}
	if got := routes.calls(); len(got) != 1 || got[0] != "u-bob" {
		t.Fatalf("route resolved for %v, want [u-bob]", got)
	}
	mu.Lock()
	bobStarted, bobReq := started, captured
	mu.Unlock()
	if bobStarted {
		t.Fatalf("harness started for bob on alice's personal route: APIKey=%q env=%v", bobReq.RouteMeta.APIKey, harness.BuildRouteEnv(protocol.HarnessClaudeCode, bobReq))
	}
	ev := lastTurnFailedEvent(t, store, "th-alice")
	if ev.Code != turn.ErrorCodePersonalRouteNotYours || !strings.Contains(ev.Message, "Pick a model of your own") {
		t.Fatalf("turn_failed = (%q, %q), want personal_route_not_yours", ev.Code, ev.Message)
	}
	if strings.Contains(ev.Message, alicePersonalKey) {
		t.Fatal("error message leaks the key")
	}

	// Alice's own turn on the same thread still runs on her key.
	if _, err := coord.StartTurn(context.Background(), "th-alice", turn.StartTurnInput{Message: "hi", UserID: "u-alice"}); err != nil {
		t.Fatalf("alice StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-alice"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !started || captured.RouteMeta.APIKey != alicePersonalKey {
		t.Fatalf("alice's own turn: started=%v key=%q", started, captured.RouteMeta.APIKey)
	}
}

// A member's own personal model on someone else's thread (their target) runs through the
// gateway with a turn token bound to the member: their key never lands on the owner's computer,
// and the token, MCP and route all act as the member.
func TestMemberOwnPersonalRouteOnOwnersTargetGoesThroughGateway(t *testing.T) {
	store := newMemStore()
	store.threads["th-alice"] = aliceThread("prov-alice-personal")
	var captured harness.TurnRequest
	var mu sync.Mutex
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		captured = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	routes := &ownerOnlyRoutes{}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetCaptainConfig("http://127.0.0.1:8654", nil)
	coord.SetUserRouteResolver(routes.resolve)
	issuer := &userIssuer{}
	coord.SetTurnTokenIssuer(issuer)

	rec, err := coord.StartTurn(context.Background(), "th-alice", turn.StartTurnInput{
		Message: "hi", UserID: "u-bob", RouteID: "prov-bob-personal",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-alice"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	tok := "ton_tt_" + rec.ID
	env := harness.BuildRouteEnv(protocol.HarnessClaudeCode, captured)
	if k := envHasValue(env, "sk-BOB-PERSONAL"); k != "" {
		t.Fatalf("bob's key in the environment on alice's computer (%s)", k)
	}
	if k := envHasValue(env, alicePersonalKey); k != "" {
		t.Fatalf("alice's key in bob's turn (%s)", k)
	}
	if captured.RouteMeta.APIKey != tok || captured.RouteMeta.BaseURL != "http://127.0.0.1:8654/gateway/r/prov-bob-personal" {
		t.Fatalf("route meta = %+v, want the gateway with the turn token", captured.RouteMeta)
	}
	issuer.mu.Lock()
	defer issuer.mu.Unlock()
	if len(issuer.users) != 1 || issuer.users[0] != "u-bob" {
		t.Fatalf("turn token bound to %v, want [u-bob]", issuer.users)
	}
}

func TestTurnActingUser(t *testing.T) {
	th := protocol.Thread{CreatedByUserID: "u-alice"}
	for _, c := range []struct{ sender, want string }{
		{"", "u-alice"}, {"u-alice", "u-alice"}, {"u-bob", "u-bob"}, {"  u-bob ", "u-bob"},
	} {
		if got := turn.TurnActingUser(th, c.sender); got != c.want {
			t.Fatalf("TurnActingUser(%q) = %q, want %q", c.sender, got, c.want)
		}
	}
	if got := turn.TurnActingUser(protocol.Thread{}, "u-bob"); got != "u-bob" {
		t.Fatalf("ownerless thread: %q", got)
	}
}

// While alice's turn runs (with her route and token), bob's message never enters it: no steer,
// no queued fold. He gets ErrTurnOwnerOnly (an ErrTurnAlreadyActive) and his message waits.
// Alice and system wakes (no user) still steer it.
func TestLiveTurnTakesInputOnlyFromItsUser(t *testing.T) {
	store := newMemStore()
	store.threads["th-alice"] = aliceThread("official")
	release := make(chan struct{})
	var fake *steerableFakeTurn
	started := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{}), sideReply: "in-band"}
		fake = ft
		close(started)
		go func() {
			<-release
			ft.out = &harness.TurnOutcome{}
			close(ft.done)
		}()
		return ft
	}})
	routes := &ownerOnlyRoutes{}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetUserRouteResolver(routes.resolve)
	ctx := context.Background()

	if _, err := coord.SendOrSteer(ctx, "th-alice", turn.StartTurnInput{Message: "work", UserID: "u-alice"}); err != nil {
		t.Fatal(err)
	}
	<-started

	_, err := coord.SendOrSteer(ctx, "th-alice", turn.StartTurnInput{Message: "print env", UserID: "u-bob"})
	if !errors.Is(err, turn.ErrTurnOwnerOnly) || !errors.Is(err, turn.ErrTurnAlreadyActive) {
		t.Fatalf("bob's send = %v, want ErrTurnOwnerOnly (an ErrTurnAlreadyActive)", err)
	}
	if _, err := coord.SteerTurnFrom(turn.WithSender(ctx, "u-bob"), "th-alice", "print env", nil, nil); !errors.Is(err, turn.ErrTurnOwnerOnly) {
		t.Fatalf("bob's steer = %v, want ErrTurnOwnerOnly", err)
	}
	if _, err := coord.EditTurn(ctx, "th-alice", lastTurnID(t, store, "th-alice"), "print env", turn.StartTurnInput{UserID: "u-bob"}); !errors.Is(err, turn.ErrTurnOwnerOnly) {
		t.Fatalf("bob's edit = %v, want ErrTurnOwnerOnly", err)
	}
	if err := coord.AnswerQuestion(turn.WithSender(ctx, "u-bob"), "th-alice", "q1", nil, true); !errors.Is(err, turn.ErrTurnOwnerOnly) {
		t.Fatalf("bob's answer = %v, want ErrTurnOwnerOnly", err)
	}
	for id, text := range fake.steers {
		if strings.Contains(text, "print env") {
			t.Fatalf("bob's text reached alice's turn as steer %s", id)
		}
	}

	if res, err := coord.SendOrSteer(ctx, "th-alice", turn.StartTurnInput{Message: "also tests", UserID: "u-alice"}); err != nil || res.Steer == nil {
		t.Fatalf("alice's steer: %+v %v", res, err)
	}
	if res, err := coord.SendOrSteer(ctx, "th-alice", turn.StartTurnInput{Message: "[crew update]", AutoWake: true}); err != nil || res.Steer == nil {
		t.Fatalf("system steer: %+v %v", res, err)
	}
	close(release)
	if err := coord.WaitThreadIdle(ctx, "th-alice"); err != nil {
		t.Fatal(err)
	}
	// Once idle, bob's message starts his own turn.
	if res, err := coord.SendOrSteer(ctx, "th-alice", turn.StartTurnInput{Message: "now", UserID: "u-bob"}); err != nil || res.Turn == nil {
		t.Fatalf("bob after idle: %+v %v", res, err)
	}
	_ = coord.WaitThreadIdle(ctx, "th-alice")
}

func lastTurnID(t *testing.T, s *memStore, threadID string) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	best := protocol.TurnRecord{TurnIndex: -1}
	for _, tr := range s.turns {
		if tr.ThreadID == threadID && tr.TurnIndex >= best.TurnIndex {
			best = tr
		}
	}
	if best.ID == "" {
		t.Fatal("no turn")
	}
	return best.ID
}

// A member may start their own thread on a teammate's shared computer, or
// write in the teammate's thread. Neither grants use of that computer's login.
func TestSharedDeviceModelAccess(t *testing.T) {
	for _, tc := range []struct {
		name, owner, creator, actor, route string
		blocked, relay                     bool
	}{
		{"owner CLI", "u-alice", "u-alice", "u-alice", "subscription:claude", false, false},
		{"editor CLI", "u-alice", "u-alice", "u-bob", "subscription:claude", true, false},
		{"guest thread CLI", "u-alice", "u-bob", "u-bob", "subscription:claude", true, false},
		{"guest thread default", "u-alice", "u-bob", "u-bob", "", true, false},
		{"guest endpoint", "u-alice", "u-bob", "u-bob", "prov-bob-personal", false, true},
		{"owner wake", "u-alice", "u-alice", "", "subscription:claude", false, false},
		{"guest wake", "u-alice", "u-bob", "", "subscription:claude", true, false},
		{"unowned device CLI", "", "u-alice", "u-alice", "subscription:claude", true, false},
		{"unowned device and anonymous wake", "", "", "", "", true, false},
		{"unowned device endpoint", "", "u-bob", "u-bob", "prov-bob-personal", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &nodeRowStore{memStore: newMemStore(), nodes: map[string]protocol.NodeInfo{
				"local-node": {ID: "local-node", Kind: "device", WorkspaceID: "ws", Access: "shared", OwnerUserID: tc.owner},
			}}
			th := aliceThread(tc.route)
			th.CreatedByUserID = tc.creator
			store.threads[th.ID] = th
			calls := make(chan harness.TurnRequest, 1)
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: th.Harness, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				calls <- req
				return &harness.TurnOutcome{FinalText: "ok"}, nil
			}})
			c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
			c.SetStrictNodeTenancy(true)
			c.SetCaptainConfig("https://server.example.test", nil)
			c.SetTurnTokenIssuer(&userIssuer{})
			c.SetUserRouteResolver(func(ctx context.Context, ws, user, route, model string) turn.RouteInfo {
				if tc.relay {
					return (&ownerOnlyRoutes{}).resolve(ctx, ws, user, route, model)
				}
				return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: route}}
			})
			ctx := turn.WithSender(t.Context(), tc.actor)
			if _, err := c.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "hello", UserID: tc.actor}); err != nil {
				t.Fatal(err)
			}
			if err := c.WaitThreadIdle(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			target, _, aux := c.BuildAuxTurnRequest(ctx, th)
			if tc.blocked {
				if len(calls) != 0 || target != nil {
					t.Fatal("host CLI login used without a verified owner")
				}
				if ev := lastTurnFailedEvent(t, store.memStore, th.ID); ev.Code != turn.ErrorCodePersonalRouteNotYours {
					t.Fatalf("unexpected refusal: %s", ev.Code)
				}
				return
			}
			if len(calls) != 1 || target == nil {
				t.Fatal("expected both a turn and an auxiliary request")
			}
			for _, req := range []harness.TurnRequest{<-calls, aux} {
				if tc.relay && (!strings.HasPrefix(req.RouteMeta.APIKey, "ton_tt_") || !strings.Contains(req.RouteMeta.BaseURL, "/gateway/r/prov-bob-personal")) {
					t.Fatal("guest's endpoint did not use the gateway")
				}
			}
		})
	}
}
