package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func newMockMagpieServer(t *testing.T, label string, hits *atomic.Int32) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/claude-sonnet-5-5","owned_by":"` + label + `"}]}`))
		case "/v1/messages":
			if hits != nil {
				hits.Add(1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"content":[{"text":"` + label + `","type":"text"}],"id":"msg_` + label + `","model":"auto/claude-sonnet-5-5","role":"assistant","type":"message","usage":{"input_tokens":10,"output_tokens":5}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	gwAddr := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(magpieDir, "gateway.json"), []byte(`{"addr":"`+gwAddr+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return srv, home
}

func startDaemon(t *testing.T, wsURL, nodeID, wsID, name, home string, connected <-chan protocol.NodeInfo) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:     wsURL,
		NodeID:          nodeID,
		WorkspaceID:     wsID,
		Name:            name,
		HomeDirOverride: home,
		Logger:          log.New(io.Discard, "", 0),
	})
	go func() { _ = client.RunOnce(ctx) }()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case info := <-connected:
			if info.ID == nodeID {
				return cancel
			}
		case <-deadline:
			cancel()
			t.Fatalf("timed out waiting for daemon %s to connect", nodeID)
		}
	}
}

func TestMagpieRelayStrictOwnerIsolation(t *testing.T) {
	var hitsA, hitsB, hitsHost, hitsEmbedded atomic.Int32
	_, homeA := newMockMagpieServer(t, "user-a-magpie", &hitsA)
	_, homeB := newMockMagpieServer(t, "user-b-magpie", &hitsB)
	hostMagpie, _ := newMockMagpieServer(t, "platform-host-magpie", &hitsHost)
	_, homeEmbedded := newMockMagpieServer(t, "embedded-magpie", &hitsEmbedded)

	connectedCh := make(chan protocol.NodeInfo, 8)
	disconnectedCh := make(chan protocol.NodeInfo, 8)
	hub := node.NewNodeHub("ws1", func(info protocol.NodeInfo) {
		if info.Status == protocol.NodeStatusOnline {
			connectedCh <- info
		} else {
			disconnectedCh <- info
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	wsSrv := httptest.NewServer(mux)
	t.Cleanup(wsSrv.Close)
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/ws/nodes"

	// Register an embedded node on the server host too: in remote mode (LocalMode=false),
	// a remote user must NEVER relay through the platform's embedded node.
	embedded := node.NewEmbeddedLocalNode("local-embedded", "ws1", "/tmp/ton618-ssh-iso", filepath.Join(homeEmbedded, "wt"))
	embedded.SetHomeDirOverride(homeEmbedded)
	hub.RegisterEmbedded(embedded)

	cancelA := startDaemon(t, wsURL, "node-user-a", "ws1", "Alice MacBook", homeA, connectedCh)
	cancelB := startDaemon(t, wsURL, "node-user-b", "ws1", "Bob MacBook", homeB, connectedCh)
	t.Cleanup(cancelA)
	t.Cleanup(cancelB)

	var ownerMu sync.RWMutex
	owners := map[string]gateway.NodeOwnerInfo{
		"node-user-a": {WorkspaceID: "ws1", OwnerUserID: "user-a", Access: "personal"},
		"node-user-b": {WorkspaceID: "ws1", OwnerUserID: "user-b", Access: "personal"},
	}

	tokens := fakeAuth{
		"ton_tt_a_magpie": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-a", ThreadID: "th-a", TurnID: "tu-a", RouteID: "magpie"},
		"ton_tt_b_magpie": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-b", ThreadID: "th-b", TurnID: "tu-b", RouteID: "magpie"},
		"ton_tt_ws2_a":    {Kind: auth.PrincipalTurn, WorkspaceID: "ws2", UserID: "user-a", ThreadID: "th-a2", TurnID: "tu-a2", RouteID: "magpie"},
	}

	relay := gateway.NewRelay(gateway.Config{
		NodeHub:      hub,
		RelayBaseURL: "http://127.0.0.1:8618/gateway",
		Auth:         tokens,
		LocalMode:    false,
		NodeOwnerLookup: func(nodeID string) (gateway.NodeOwnerInfo, bool) {
			ownerMu.RLock()
			defer ownerMu.RUnlock()
			info, ok := owners[nodeID]
			return info, ok
		},
	})

	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		Auth:      tokens,
		Limiter:   auth.NewRateLimiter(kv.NewMemory()),
		Relay:     relay,
		LocalMode: false,
		RouteResolverForUser: func(_ context.Context, workspaceID, userID, routeID, _ string) (gateway.RouteTarget, error) {
			if routeID == "magpie" {
				// Deliberately provide the platform host's live Magpie URL as BaseURL:
				// remote mode (LocalMode=false) must forceRelayOnly and NEVER dial hostMagpie!
				return gateway.RouteTarget{
					Kind:    protocol.RouteKindMagpie,
					BaseURL: hostMagpie.URL,
				}, nil
			}
			return gateway.RouteTarget{}, errors.New("unknown route")
		},
	})

	r := chi.NewRouter()
	gw.Mount(r)
	r.Mount("/gateway", relay)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	// 1. StatusFor is strictly isolated by (workspaceID, userID).
	stA := relay.StatusFor(context.Background(), "ws1", "user-a")
	if !stA.DaemonOnline || !stA.MagpieReachable || stA.ActiveNodeID != "node-user-a" {
		t.Fatalf("expected user-a status on node-user-a, got %+v", stA)
	}
	stB := relay.StatusFor(context.Background(), "ws1", "user-b")
	if !stB.DaemonOnline || !stB.MagpieReachable || stB.ActiveNodeID != "node-user-b" {
		t.Fatalf("expected user-b status on node-user-b, got %+v", stB)
	}
	if stOtherWS := relay.StatusFor(context.Background(), "ws2", "user-a"); stOtherWS.DaemonOnline || stOtherWS.MagpieReachable {
		t.Fatalf("user-a in ws2 must not see ws1 node: %+v", stOtherWS)
	}
	if stUnscoped := relay.Status(context.Background()); stUnscoped.DaemonOnline || stUnscoped.MagpieReachable {
		t.Fatalf("unscoped Status in remote mode must not expose any user node: %+v", stUnscoped)
	}

	// 2. Unauthenticated direct call to /gateway/v1/models in remote mode returns 401 unauthorized.
	rec := httptest.NewRecorder()
	relay.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gateway/v1/models", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated remote relay call, got %d body=%s", rec.Code, rec.Body.String())
	}

	postMagpie := func(token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/r/magpie/v1/messages", strings.NewReader(`{"model":"auto/claude-sonnet-5-5","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, readAll(t, resp)
	}

	// 3. User A's turn token routes to User A's desktop node; User B's routes to User B's.
	code, body := postMagpie("ton_tt_a_magpie")
	if code != http.StatusOK || !strings.Contains(body, "user-a-magpie") {
		t.Fatalf("user-a turn call failed: status=%d body=%s", code, body)
	}
	code, body = postMagpie("ton_tt_b_magpie")
	if code != http.StatusOK || !strings.Contains(body, "user-b-magpie") {
		t.Fatalf("user-b turn call failed: status=%d body=%s", code, body)
	}
	if hitsA.Load() != 1 || hitsB.Load() != 1 {
		t.Fatalf("expected 1 hit each on A and B, got A=%d B=%d", hitsA.Load(), hitsB.Load())
	}
	if hitsHost.Load() != 0 || hitsEmbedded.Load() != 0 {
		t.Fatalf("remote Magpie calls must NEVER hit host or embedded Magpie: host=%d embedded=%d", hitsHost.Load(), hitsEmbedded.Load())
	}

	// 4. User A in another workspace ("ws2") must NOT reach their ws1 node.
	code, body = postMagpie("ton_tt_ws2_a")
	if code != http.StatusServiceUnavailable || !strings.Contains(body, "daemon_offline") {
		t.Fatalf("expected 503 daemon_offline for ws2 user-a, got %d body=%s", code, body)
	}

	// 5. Disconnect User A's node while User B's node stays online with reachable Magpie.
	cancelA()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case info := <-disconnectedCh:
			if info.ID == "node-user-a" {
				goto disconnected
			}
		case <-deadline:
			t.Fatal("timed out waiting for node-user-a disconnect")
		}
	}
disconnected:

	// Even if Bob's node is marked Access="workspace", personal Magpie MUST NEVER fall back to Bob's node!
	ownerMu.Lock()
	owners["node-user-b"] = gateway.NodeOwnerInfo{WorkspaceID: "ws1", OwnerUserID: "user-b", Access: "workspace"}
	ownerMu.Unlock()

	if stA = relay.StatusFor(context.Background(), "ws1", "user-a"); stA.DaemonOnline || stA.MagpieReachable {
		t.Fatalf("expected user-a offline after disconnect, got %+v", stA)
	}

	// User A's Magpie turn token MUST get 503 daemon_offline and NEVER hit Bob's node, host, or embedded!
	code, body = postMagpie("ton_tt_a_magpie")
	if code != http.StatusServiceUnavailable || !strings.Contains(body, `"error":"daemon_offline"`) || !strings.Contains(body, "Your Desktop Magpie relay is offline") {
		t.Fatalf("expected 503 Your Desktop Magpie relay is offline for user-a, got %d body=%s", code, body)
	}
	if hitsB.Load() != 1 || hitsHost.Load() != 0 || hitsEmbedded.Load() != 0 {
		t.Fatalf("user-a leaked into another target: B=%d host=%d embedded=%d", hitsB.Load(), hitsHost.Load(), hitsEmbedded.Load())
	}

	// Direct /gateway/v1/messages with User A's token also returns 503 daemon_offline.
	directReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/v1/messages", bytes.NewBufferString(`{"model":"auto/claude-sonnet-5-5"}`))
	directReq.Header.Set("Authorization", "Bearer ton_tt_a_magpie")
	directReq.Header.Set("Content-Type", "application/json")
	directResp, err := http.DefaultClient.Do(directReq)
	if err != nil {
		t.Fatal(err)
	}
	directBody := readAll(t, directResp)
	if directResp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(directBody, `"error":"daemon_offline"`) {
		t.Fatalf("expected 503 on direct relay for offline user-a, got %d body=%s", directResp.StatusCode, directBody)
	}

	// User B's turn token STILL succeeds through Bob's online node.
	code, body = postMagpie("ton_tt_b_magpie")
	if code != http.StatusOK || !strings.Contains(body, "user-b-magpie") {
		t.Fatalf("expected user-b to still succeed, got %d body=%s", code, body)
	}
	if hitsB.Load() != 2 {
		t.Fatalf("expected 2 total hits on B, got %d", hitsB.Load())
	}

	// 6. Local mode permits the embedded local node for the local workspace owner.
	localRelay := gateway.NewRelay(gateway.Config{
		NodeHub:      hub,
		RelayBaseURL: "http://127.0.0.1:8618/gateway",
		LocalMode:    true,
	})
	stLocal := localRelay.StatusFor(context.Background(), "ws1", "local-owner")
	if !stLocal.DaemonOnline || !stLocal.MagpieReachable || stLocal.ActiveNodeID != "local-embedded" {
		t.Fatalf("expected local mode embedded node eligible, got %+v", stLocal)
	}
}

func TestPersonalBYOKRouteIsolation(t *testing.T) {
	upA := newUpstream(t)
	upB := newUpstream(t)
	upWS := newUpstream(t)

	tokens := fakeAuth{
		"ton_tt_no_owner":     {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-a", ThreadID: "th-a4", TurnID: "tu-a4", RouteID: "ownerless"},
		"ton_tt_a_personal_b": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-a", ThreadID: "th-a1", TurnID: "tu-a1", RouteID: "byok-personal-b"},
		"ton_tt_b_personal_b": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-b", ThreadID: "th-b1", TurnID: "tu-b1", RouteID: "byok-personal-b"},
		"ton_tt_a_workspace":  {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-a", ThreadID: "th-a2", TurnID: "tu-a2", RouteID: "byok-workspace"},
		"ton_tt_a_shared_id":  {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-a", ThreadID: "th-a3", TurnID: "tu-a3", RouteID: "byok-per-user"},
		"ton_tt_b_shared_id":  {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-b", ThreadID: "th-b3", TurnID: "tu-b3", RouteID: "byok-per-user"},
	}

	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		Auth:    tokens,
		Limiter: auth.NewRateLimiter(kv.NewMemory()),
		// The fake BYOK upstreams are on loopback, which remote mode refuses by default.
		BYOKClient: &http.Client{},
		RouteResolverForUser: func(_ context.Context, workspaceID, userID, routeID, _ string) (gateway.RouteTarget, error) {
			switch routeID {
			case "ownerless":
				return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, Scope: "personal", BaseURL: upB.srv.URL}, nil
			case "byok-personal-b":
				return gateway.RouteTarget{
					Kind:        protocol.RouteKindBYOK,
					BaseURL:     upB.srv.URL,
					APIKey:      "sk-user-b-secret",
					Provider:    "anthropic",
					OwnerUserID: "user-b",
					Scope:       "personal",
				}, nil
			case "byok-workspace":
				return gateway.RouteTarget{
					Kind:        protocol.RouteKindBYOK,
					BaseURL:     upWS.srv.URL,
					APIKey:      "sk-workspace-secret",
					Provider:    "anthropic",
					OwnerUserID: "user-b",
					Scope:       "workspace",
				}, nil
			case "byok-per-user":
				if userID == "user-a" {
					return gateway.RouteTarget{
						Kind:        protocol.RouteKindBYOK,
						BaseURL:     upA.srv.URL,
						APIKey:      "sk-only-a",
						Provider:    "anthropic",
						OwnerUserID: "user-a",
						Scope:       "personal",
					}, nil
				}
				return gateway.RouteTarget{
					Kind:        protocol.RouteKindBYOK,
					BaseURL:     upB.srv.URL,
					APIKey:      "sk-only-b",
					Provider:    "anthropic",
					OwnerUserID: "user-b",
					Scope:       "personal",
				}, nil
			default:
				return gateway.RouteTarget{}, errors.New("no such route")
			}
		},
	})

	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	callRoute := func(routeID, token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/r/"+routeID+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":8}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, readAll(t, resp)
	}

	if code, _ := callRoute("ownerless", "ton_tt_no_owner"); code != http.StatusForbidden {
		t.Fatalf("ownerless private route = %d, want forbidden", code)
	}

	// 1. User A attempting to use User B's personal BYOK route gets 403 forbidden.
	code, body := callRoute("byok-personal-b", "ton_tt_a_personal_b")
	if code != http.StatusForbidden || !strings.Contains(body, `"code":"forbidden"`) || !strings.Contains(body, "personal model route belongs to another user") {
		t.Fatalf("expected 403 forbidden for user-a on user-b personal route, got %d body=%s", code, body)
	}
	upB.mu.Lock()
	bReqsAfterDenied := len(upB.reqs)
	upB.mu.Unlock()
	if bReqsAfterDenied != 0 {
		t.Fatalf("user-b upstream should not have been contacted, got %d reqs", bReqsAfterDenied)
	}

	// 2. User B can use their own personal BYOK route.
	code, body = callRoute("byok-personal-b", "ton_tt_b_personal_b")
	if code != http.StatusOK || !strings.Contains(body, "msg_2") {
		t.Fatalf("expected user-b to succeed on own personal route, got %d body=%s", code, body)
	}
	lastB, _ := upB.last()
	if lastB.Header.Get("X-Api-Key") != "sk-user-b-secret" {
		t.Fatalf("unexpected api key sent to user-b upstream: %q", lastB.Header.Get("X-Api-Key"))
	}

	// 3. Workspace-scoped BYOK route is accessible to User A even when created by User B.
	code, body = callRoute("byok-workspace", "ton_tt_a_workspace")
	if code != http.StatusOK || !strings.Contains(body, "msg_2") {
		t.Fatalf("expected user-a to access workspace BYOK route, got %d body=%s", code, body)
	}

	// 4. Route cache is keyed per (workspaceID, userID, routeID) so User A and User B never share cached targets.
	code, _ = callRoute("byok-per-user", "ton_tt_a_shared_id")
	if code != http.StatusOK {
		t.Fatalf("user-a per-user route failed: %d", code)
	}
	code, _ = callRoute("byok-per-user", "ton_tt_b_shared_id")
	if code != http.StatusOK {
		t.Fatalf("user-b per-user route failed: %d", code)
	}
	lastA, _ := upA.last()
	lastB, _ = upB.last()
	if lastA.Header.Get("X-Api-Key") != "sk-only-a" || lastB.Header.Get("X-Api-Key") != "sk-only-b" {
		t.Fatalf("routeCache leaked across users: A=%q B=%q", lastA.Header.Get("X-Api-Key"), lastB.Header.Get("X-Api-Key"))
	}
}

func TestOnTurnAdmissionDeniedCallback(t *testing.T) {
	up := newUpstream(t)
	bill := &customDenyBilling{
		adm: billing.Admission{
			Allowed: false,
			Code:    "out_of_credits",
			Message: "Workspace credit balance exhausted",
		},
	}

	tokens := fakeAuth{
		"ton_tt_official_a": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "user-a", ThreadID: "th-42", TurnID: "tu-99", RouteID: "official"},
		"ton_sk_user_a":     {Kind: auth.PrincipalUser, WorkspaceID: "ws1", UserID: "user-a", APIKeyID: "key-a", Scopes: []auth.Scope{auth.ScopeGateway}},
	}

	type denialEvent struct {
		threadID, turnID, code, message string
	}
	var mu sync.Mutex
	var denials []denialEvent

	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		UpstreamURL: up.srv.URL,
		UpstreamKey: "official-upstream-key",
		Auth:        tokens,
		Limiter:     auth.NewRateLimiter(kv.NewMemory()),
		Billing:     bill,
		OnTurnAdmissionDenied: func(threadID, turnID, code, message string) {
			mu.Lock()
			denials = append(denials, denialEvent{threadID: threadID, turnID: turnID, code: code, message: message})
			mu.Unlock()
		},
	})

	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	postOfficial := func(token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/official/v1/messages", strings.NewReader(`{"model":"auto/claude-sonnet-5-5","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, readAll(t, resp)
	}

	// 1. Mid-turn official call refused by billing.AdmitModel fires OnTurnAdmissionDenied.
	code, body := postOfficial("ton_tt_official_a")
	if code != http.StatusPaymentRequired || !strings.Contains(body, `"code":"out_of_credits"`) {
		t.Fatalf("expected 402 out_of_credits for turn token, got %d body=%s", code, body)
	}
	mu.Lock()
	if len(denials) != 1 {
		mu.Unlock()
		t.Fatalf("expected exactly 1 OnTurnAdmissionDenied callback, got %+v", denials)
	}
	got := denials[0]
	mu.Unlock()
	if got.threadID != "th-42" || got.turnID != "tu-99" || got.code != "out_of_credits" || got.message != "Workspace credit balance exhausted" {
		t.Fatalf("unexpected callback payload: %+v", got)
	}

	// 2. API key (non-turn) admission denial returns 402 and does NOT invoke OnTurnAdmissionDenied.
	code, body = postOfficial("ton_sk_user_a")
	if code != http.StatusPaymentRequired || !strings.Contains(body, `"code":"out_of_credits"`) {
		t.Fatalf("expected 402 out_of_credits for API key, got %d body=%s", code, body)
	}
	mu.Lock()
	count := len(denials)
	mu.Unlock()
	if count != 1 {
		t.Fatalf("OnTurnAdmissionDenied must not fire for API key calls, got %d callbacks", count)
	}
}

type customDenyBilling struct {
	billing.NoopService
	adm billing.Admission
}

func (c *customDenyBilling) AdmitModel(context.Context, string, string, string) billing.Admission {
	return c.adm
}

// Sanity-check that JSON decoding of the 503 daemon_offline payload matches the exact error shape.
func TestDaemonOfflineJSONShape(t *testing.T) {
	hub := node.NewNodeHub("ws1", nil)
	relay := gateway.NewRelay(gateway.Config{
		NodeHub:   hub,
		LocalMode: false,
	})
	rec := httptest.NewRecorder()
	relay.ServeHTTPFor(rec, httptest.NewRequest(http.MethodGet, "/gateway/v1/models", nil), "ws1", "user-a")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal 503 body: %v", err)
	}
	if payload["error"] != "daemon_offline" || payload["message"] != "Your Desktop Magpie relay is offline" {
		t.Fatalf("unexpected 503 payload: %+v", payload)
	}
}
