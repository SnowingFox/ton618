package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// memAuthStore is an in-memory auth.Store for the listener tests (no database needed).
type memAuthStore struct {
	mu    sync.Mutex
	keys  map[string]db.APIKeyRow
	nodes map[string]db.NodeTokenRow
}

func newMemAuthStore() *memAuthStore {
	return &memAuthStore{keys: map[string]db.APIKeyRow{}, nodes: map[string]db.NodeTokenRow{}}
}

func (m *memAuthStore) CreateAPIKey(_ context.Context, k db.APIKeyRow) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[k.ID] = k
	return k, nil
}
func (m *memAuthStore) GetAPIKeyBySecretHash(_ context.Context, h string) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.keys {
		if k.SecretHash == h {
			k.MemberRole = "owner"
			return k, nil
		}
	}
	return db.APIKeyRow{}, db.ErrNotFound
}
func (m *memAuthStore) GetAPIKey(_ context.Context, ws, id string) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.keys[id]; ok && k.WorkspaceID == ws {
		return k, nil
	}
	return db.APIKeyRow{}, db.ErrNotFound
}
func (m *memAuthStore) ListAPIKeys(_ context.Context, ws string) ([]db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []db.APIKeyRow{}
	for _, k := range m.keys {
		if k.WorkspaceID == ws {
			out = append(out, k)
		}
	}
	return out, nil
}
func (m *memAuthStore) RevokeAPIKey(context.Context, string, string, time.Time) (db.APIKeyRow, error) {
	return db.APIKeyRow{}, db.ErrNotFound
}
func (m *memAuthStore) TouchAPIKey(context.Context, string, time.Time) error { return nil }
func (m *memAuthStore) CreateNodeToken(_ context.Context, t db.NodeTokenRow) (db.NodeTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes[t.ID] = t
	return t, nil
}
func (m *memAuthStore) GetNodeTokenBySecretHash(_ context.Context, h string) (db.NodeTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.nodes {
		if t.SecretHash == h {
			return t, nil
		}
	}
	return db.NodeTokenRow{}, db.ErrNotFound
}
func (*memAuthStore) CountLiveNodeTokens(context.Context, string, time.Time) (int, error) {
	return 0, nil
}

func (m *memAuthStore) RevokeNodeTokens(context.Context, string, time.Time) (int64, error) {
	return 0, nil
}
func (m *memAuthStore) BindNodeToken(_ context.Context, id, process string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.nodes[id]
	if t.BoundTo == "" {
		t.BoundTo = process
		m.nodes[id] = t
	}
	return t.BoundTo == process, nil
}
func (m *memAuthStore) TouchNodeToken(context.Context, string, time.Time) error { return nil }

// fakeHubStore backs the realtime hub in the WebSocket tests.
type fakeHubStore struct{}

func (fakeHubStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	return protocol.Thread{ID: id}, nil
}
func (fakeHubStore) ListEventsAfterSeq(context.Context, string, int64, int) ([]protocol.ThreadEventRecord, error) {
	return nil, nil
}

type listenerFixture struct {
	svc           *auth.Service
	main, machine http.Handler
	readKey       string // ton_sk_, read scope
	threadsKey    string // ton_sk_, threads scope
	gatewayKey    string // ton_sk_, gateway scope only
	turnTok       string // ton_tt_, route "official"
	magpieTurn    string // ton_tt_, route "magpie"
	byokTurn      string // ton_tt_, a BYOK route
	routelessTurn string // ton_tt_, no route (ton CLI credential)
	nodeTok       string // ton_nt_, machine-m1 generation 1
	localSecret   string // ton_ls_
}

func newListenerFixture(t *testing.T) *listenerFixture {
	t.Helper()
	return newListenerFixtureWith(t, config.LocalTrustLoopback)
}

// newListenerFixtureWith builds the fixture with a local trust mode (config.LocalTrust*) and a
// local secret.
func newListenerFixtureWith(t *testing.T, trust string) *listenerFixture {
	t.Helper()
	cfg := config.Config{AuthMode: "local", Addr: "127.0.0.1:8661", MachineAddr: "127.0.0.1:8671", LocalTrust: trust}
	secret, _, err := auth.LoadOrCreateLocalSecret(filepath.Join(t.TempDir(), "local-secret"))
	if err != nil {
		t.Fatal(err)
	}
	svc := auth.NewService(newMemAuthStore(), kv.NewMemory(), cfg, auth.Options{LocalSecret: secret})
	hub := realtime.NewHub(fakeHubStore{})
	t.Cleanup(hub.Close)
	nodeHub := node.NewNodeHub(db.DefaultWorkspaceID, func(protocol.NodeInfo) {})
	nodeHub.SetAuthenticator(svc.NodeAuthenticator())
	srv := NewServer(Dependencies{Config: cfg, Auth: svc, KV: kv.NewMemory(), RealtimeHub: hub, NodeHub: nodeHub,
		ModelGateway: gateway.NewModelGateway(gateway.ModelGatewayConfig{Auth: svc})})
	f := &listenerFixture{svc: svc, localSecret: secret}
	// No /gateway/v1 relay configured: calls that pass the machine listener's token check get
	// the router's 503 daemon_offline stand-in.
	main := srv.Router()
	f.main = main
	f.machine = srv.MachineHandler(main)

	ctx := context.Background()
	owner := svc.LocalOwner()
	f.main = svc.LocalLoginHandler(main)
	mk := func(scopes ...auth.Scope) string {
		k, err := svc.CreateAPIKey(ctx, owner, auth.CreateAPIKeyInput{Name: "w11", Scopes: scopes})
		if err != nil {
			t.Fatal(err)
		}
		return k.Secret
	}
	f.readKey, f.threadsKey, f.gatewayKey = mk(auth.ScopeRead), mk(auth.ScopeThreads), mk(auth.ScopeGateway)
	if f.turnTok, err = svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, "th-1", "tu-1", "official", "official", time.Hour); err != nil {
		t.Fatal(err)
	}
	if f.magpieTurn, err = svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, "th-1", "tu-3", "magpie", "magpie", time.Hour); err != nil {
		t.Fatal(err)
	}
	if f.byokTurn, err = svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, "th-1", "tu-4", "byok-1", "byok", time.Hour); err != nil {
		t.Fatal(err)
	}
	if f.routelessTurn, err = svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, "th-1", "tu-2", "", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	if f.nodeTok, err = svc.IssueNodeToken(ctx, db.DefaultWorkspaceID, "machine-m1", "machine", "m1", 1, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

func serve(h http.Handler, method, path, host, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:40000" // Colima / Docker Desktop: container traffic arrives from loopback
	req.Host = host
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMachineListenerRequiresTokens(t *testing.T) {
	f := newListenerFixture(t)
	const mhost = "host.docker.internal:8671"
	for _, tc := range []struct {
		name, method, path, host, token string
		want                            int
	}{
		// No local owner on the machine listener, whatever Host says.
		{"tokenless whoami", "GET", "/api/auth/whoami", mhost, "", 401},
		{"tokenless whoami, local host header", "GET", "/api/auth/whoami", "127.0.0.1:8671", "", 401},
		{"tokenless api keys", "GET", "/api/api-keys", mhost, "", 401},
		{"tokenless key mint", "POST", "/api/api-keys", "localhost:8671", "", 401},
		{"tokenless top-up", "POST", "/api/admin/billing/topup", mhost, "", 401},
		{"tokenless checkout", "POST", "/api/billing/checkout/credits", mhost, "", 401},
		{"tokenless threads", "GET", "/api/threads", "127.0.0.1:8671", "", 401},
		// Tokens work with their usual scopes.
		{"api key whoami", "GET", "/api/auth/whoami", mhost, "READ", 200},
		{"turn token whoami", "GET", "/api/auth/whoami", mhost, "TURN", 200},
		{"turn token cannot mint keys", "POST", "/api/api-keys", mhost, "TURN", 403},
		{"node token on api", "GET", "/api/auth/whoami", mhost, "NODE", 403},
		{"bad token", "GET", "/api/auth/whoami", mhost, "ton_sk_bogus", 401},
		// Health stays public (container health checks).
		{"health", "GET", "/api/health", mhost, "", 200},
		// Path allowlist: no SPA, no client sockets, no pairing.
		{"spa root", "GET", "/", mhost, "", 404},
		{"spa page", "GET", "/machines", mhost, "", 404},
		{"thread socket", "GET", "/ws/threads/th-1", mhost, "READ", 404},
		{"events socket", "GET", "/ws/events", mhost, "", 404},
		{"pairing start", "POST", "/api/devices/pair/start", mhost, "", 404},
		{"dot-dot", "GET", "/api/../ws/events", mhost, "", 404},
		{"double slash", "GET", "//ws/events", mhost, "", 404},
		// Gateways: the official and route gateways check tokens themselves; the /gateway/v1
		// relay needs a routed turn token or a gateway key here.
		{"official gateway tokenless", "POST", "/gateway/official/v1/messages", mhost, "", 401},
		{"relay tokenless", "POST", "/gateway/v1/messages", mhost, "", 401},
		{"relay routeless turn token", "POST", "/gateway/v1/messages", mhost, "TURN0", 403},
		{"relay read key", "POST", "/gateway/v1/messages", mhost, "READ", 403},
		{"relay node token", "POST", "/gateway/v1/messages", mhost, "NODE", 403},
		// The relay is unmetered: only magpie turn tokens; official/BYOK use their gateways.
		{"relay official turn token", "POST", "/gateway/v1/messages", mhost, "TURN", 403},
		{"relay byok turn token", "POST", "/gateway/v1/messages", mhost, "BYOK", 403},
		{"relay magpie turn token passes", "POST", "/gateway/v1/messages", mhost, "MAGPIE", 503}, // relay offline in tests
		{"relay gateway key passes", "POST", "/gateway/v1/messages", mhost, "GATEWAY", 503},
	} {
		tok := map[string]string{"READ": f.readKey, "TURN": f.turnTok, "TURN0": f.routelessTurn, "NODE": f.nodeTok, "GATEWAY": f.gatewayKey, "MAGPIE": f.magpieTurn, "BYOK": f.byokTurn}[tc.token]
		if tok == "" {
			tok = tc.token
		}
		if rec := serve(f.machine, tc.method, tc.path, tc.host, tok); rec.Code != tc.want {
			t.Fatalf("%s: %d want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestMainListenerRejectsContainerHosts(t *testing.T) {
	f := newListenerFixture(t)
	for _, tc := range []struct {
		host, token string
		want        int
	}{
		{"127.0.0.1:8661", "", 200},                // desktop app, CLI, Vite with changeOrigin
		{"localhost:5178", "", 200},                // Vite without changeOrigin
		{"[::1]:8661", "", 200},                    // IPv6 loopback
		{"host.docker.internal:8661", "", 401},     // container using the documented name
		{"192.168.5.2:8661", "", 401},              // container using the Colima gateway IP
		{"ton618.example.com", "", 401},            // tunnel / reverse proxy on this computer
		{"host.docker.internal:8661", "READ", 200}, // tokens work everywhere
	} {
		tok := map[string]string{"READ": f.readKey}[tc.token]
		if rec := serve(f.main, "GET", "/api/auth/whoami", tc.host, tok); rec.Code != tc.want {
			t.Fatalf("main listener Host %s token=%v: %d want %d (%s)", tc.host, tok != "", rec.Code, tc.want, rec.Body.String())
		}
	}
	if rec := serve(f.main, "GET", "/api/api-keys", "host.docker.internal:8661", ""); rec.Code != 401 {
		t.Fatalf("api keys via host.docker.internal: %d", rec.Code)
	}
}

// TON618_LOCAL_TRUST=secret (default with machines): a container that guesses the main port and
// forges `Host: 127.0.0.1` gets 401; the local secret (CLI/desktop bearer, browser cookie) is
// the owner; the secret is refused on the machine listener.
func TestMainListenerSecretTrust(t *testing.T) {
	f := newListenerFixtureWith(t, config.LocalTrustSecret)
	for _, tc := range []struct {
		name, host, bearer string
		cookie             bool
		want               int
	}{
		{"forged local host", "127.0.0.1:8661", "", false, 401},
		{"forged localhost", "localhost:8661", "", false, 401},
		{"bearer secret", "127.0.0.1:8661", f.localSecret, false, 200},
		{"cookie secret", "127.0.0.1:5178", "", true, 200},
		{"wrong secret", "127.0.0.1:8661", "ton_ls_wrong", false, 401},
	} {
		req := httptest.NewRequest("GET", "/api/auth/whoami", nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Host = tc.host
		if tc.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		if tc.cookie {
			req.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: f.localSecret})
		}
		rec := httptest.NewRecorder()
		f.main.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: %d want %d (%s)", tc.name, rec.Code, tc.want, rec.Body)
		}
	}
	if rec := serve(f.machine, "GET", "/api/auth/whoami", "127.0.0.1:8671", f.localSecret); rec.Code != 401 {
		t.Fatalf("local secret on the machine listener: %d", rec.Code)
	}
}

func TestClientWebSocketsRequireAuth(t *testing.T) {
	f := newListenerFixture(t)
	ts := httptest.NewServer(f.main) // httptest listens on 127.0.0.1: a loopback peer
	t.Cleanup(ts.Close)
	base := "ws" + strings.TrimPrefix(ts.URL, "http")
	port := ts.URL[strings.LastIndex(ts.URL, ":")+1:]

	dial := func(path, host, header, query string) (*websocket.Conn, int) {
		h := http.Header{}
		if header != "" {
			h.Set("Authorization", "Bearer "+header)
		}
		if host != "" {
			h.Set("Host", host)
		}
		u := base + path
		if query != "" {
			u += "?token=" + query
		}
		d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
		conn, resp, err := d.Dial(u, h)
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if err != nil {
			return nil, status
		}
		return conn, status
	}

	for _, tc := range []struct {
		name, path, host, header, query string
		want                            int
	}{
		{"events local owner", "/ws/events", "", "", "", 101},
		{"thread local owner", "/ws/threads/th-1", "", "", "", 101},
		{"events via host.docker.internal", "/ws/events", "host.docker.internal:" + port, "", "", 401},
		{"thread via gateway ip", "/ws/threads/th-1", "192.168.5.2:" + port, "", "", 401},
		{"events read key header", "/ws/events", "host.docker.internal:" + port, f.readKey, "", 101},
		{"events read key query", "/ws/events", "host.docker.internal:" + port, "", f.readKey, 101},
		{"thread turn token query", "/ws/threads/th-1", "host.docker.internal:" + port, "", f.turnTok, 101},
		{"other thread turn token", "/ws/threads/th-2", "host.docker.internal:" + port, "", f.turnTok, 403},
		{"events turn token", "/ws/events", "host.docker.internal:" + port, "", f.turnTok, 101},
		{"events gateway-only key", "/ws/events", "host.docker.internal:" + port, "", f.gatewayKey, 403},
		{"events node token", "/ws/events", "host.docker.internal:" + port, "", f.nodeTok, 403},
		{"events bad token", "/ws/events", "", "", "ton_sk_bogus", 401},
	} {
		conn, status := dial(tc.path, tc.host, tc.header, tc.query)
		if conn != nil {
			status = 101
			_ = conn.Close()
		}
		if status != tc.want {
			t.Fatalf("%s: status %d want %d", tc.name, status, tc.want)
		}
	}

	// A read-only key, and a turn token on its own thread, watch a thread but cannot drive it
	// (agents never approve, steer or cancel over the socket).
	for name, tok := range map[string]string{"read key": f.readKey, "turn token": f.turnTok} {
		conn, _ := dial("/ws/threads/th-1", "", "", tok)
		if conn == nil {
			t.Fatalf("%s could not open the thread socket", name)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var hello protocol.WSServerMessage
		if err := conn.ReadJSON(&hello); err != nil || hello.Type != "hello" {
			t.Fatalf("%s hello: %+v %v", name, hello, err)
		}
		if err := conn.WriteJSON(protocol.WSClientMessage{Type: "turn.cancel", ThreadID: "th-1"}); err != nil {
			t.Fatal(err)
		}
		var refusal protocol.WSServerMessage
		if err := conn.ReadJSON(&refusal); err != nil || refusal.Type != "error" || refusal.Code != "forbidden" {
			t.Fatalf("%s view-only cancel: %+v %v", name, refusal, err)
		}
		_ = conn.Close()
	}
}

// Daemons: the machine listener refuses tokenless registration (even from loopback with a
// local Host); a machine with its node token registers.
func TestMachineListenerNodeRegistration(t *testing.T) {
	f := newListenerFixture(t)
	ts := httptest.NewServer(f.machine)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes"

	register := func(token string, reg node.RegisterPayload) node.Frame {
		t.Helper()
		h := http.Header{}
		if token != "" {
			h.Set("Authorization", "Bearer "+token)
		}
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, h)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		reg.Token = token
		payload, err := json.Marshal(reg)
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.WriteJSON(node.Frame{ID: "reg-1", Type: node.FrameNodeRegister, Payload: payload}); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var ack node.Frame
		if err := conn.ReadJSON(&ack); err != nil {
			t.Fatalf("read ack: %v", err)
		}
		return ack
	}
	if ack := register("", node.RegisterPayload{NodeID: "laptop"}); ack.Type != node.FrameError || !strings.Contains(ack.Error, "unauthorized") {
		t.Fatalf("tokenless daemon on machine listener: %+v", ack)
	}
	if ack := register(f.nodeTok, node.RegisterPayload{NodeID: "machine-m1", Kind: "machine", MachineID: "m1", Generation: 1}); ack.Type != node.FrameNodeRegistered {
		t.Fatalf("machine daemon with token: %+v", ack)
	}
}
