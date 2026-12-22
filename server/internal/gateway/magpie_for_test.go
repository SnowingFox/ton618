package gateway_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// homeWithoutMagpie points gateway.json at a closed port, so a real Magpie on the default port of
// the computer running the tests is never found.
func homeWithoutMagpie(t *testing.T) string {
	t.Helper()
	closed := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gateway.json"), []byte(`{"addr":"`+addr+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

// TON-378: Alice has two devices, Magpie only on the Mac. Her turn on the box reaches it through
// the server; nobody else's turn or device does, and it ends when the Mac disconnects.
func TestMagpieForOnlyTheOwnersOwnDevices(t *testing.T) {
	var hitsAlice, hitsBob atomic.Int32
	aliceMagpie, aliceHome := newMockMagpieServer(t, "alice-magpie", &hitsAlice)
	// The address in gateway.json may carry the version.
	if err := os.WriteFile(filepath.Join(aliceHome, ".config", "magpie", "gateway.json"), []byte(`{"addr":"`+aliceMagpie.URL+`/v1/"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bobMagpie, bobHome := newMockMagpieServer(t, "bob-magpie", &hitsBob)

	connected := make(chan protocol.NodeInfo, 8)
	disconnected := make(chan protocol.NodeInfo, 8)
	hub := node.NewNodeHub("ws1", func(info protocol.NodeInfo) {
		if info.Status == protocol.NodeStatusOnline {
			connected <- info
		} else {
			disconnected <- info
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	wsSrv := httptest.NewServer(mux)
	t.Cleanup(wsSrv.Close)
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/ws/nodes"
	stopMac := startDaemon(t, wsURL, "alice-mac", "ws1", "Mac", aliceHome, connected)
	t.Cleanup(stopMac)
	t.Cleanup(startDaemon(t, wsURL, "alice-box", "ws1", "Box", homeWithoutMagpie(t), connected))
	t.Cleanup(startDaemon(t, wsURL, "bob-mac", "ws1", "Bob", bobHome, connected))
	t.Cleanup(startDaemon(t, wsURL, "carol-shared", "ws1", "Carol", homeWithoutMagpie(t), connected))

	owners := map[string]gateway.NodeOwnerInfo{
		"alice-mac":    {WorkspaceID: "ws1", OwnerUserID: "alice", Access: "personal"},
		"alice-box":    {WorkspaceID: "ws1", OwnerUserID: "alice", Access: "personal"},
		"bob-mac":      {WorkspaceID: "ws1", OwnerUserID: "bob", Access: "shared"},
		"carol-shared": {WorkspaceID: "ws1", OwnerUserID: "carol", Access: "shared"},
	}
	tokens := fakeAuth{
		"ton_tt_alice":  {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "alice", ThreadID: "th", TurnID: "tu", RouteID: "magpie", RouteKind: "magpie"},
		"ton_tt_carol":  {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "carol", ThreadID: "th", TurnID: "tu", RouteID: "magpie", RouteKind: "magpie"},
		"ton_tt_no_rte": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "alice", ThreadID: "th", TurnID: "tu"},
	}
	relay := gateway.NewRelay(gateway.Config{
		NodeHub: hub, RelayBaseURL: "http://127.0.0.1:8618/gateway", Auth: tokens,
		NodeOwnerLookup: func(id string) (gateway.NodeOwnerInfo, bool) { o, ok := owners[id]; return o, ok },
	})
	ctx := context.Background()
	for _, tc := range []struct {
		name, ws, user, node string
		wantURL              string
		wantServer           bool
	}{
		{"alice on her box", "ws1", "alice", "alice-box", "", true},
		{"alice on the Mac itself", "ws1", "alice", "alice-mac", aliceMagpie.URL, false},
		{"bob on his own Mac", "ws1", "bob", "bob-mac", bobMagpie.URL, false},
		{"alice on carol's shared device", "ws1", "alice", "carol-shared", "", false},
		{"alice on bob's shared Mac never gets bob's Magpie", "ws1", "alice", "bob-mac", "", false},
		{"bob on alice's box", "ws1", "bob", "alice-box", "", false},
		{"carol has no Magpie", "ws1", "carol", "carol-shared", "", false},
		{"alice in another workspace", "ws2", "alice", "alice-box", "", false},
		{"nobody", "ws1", "", "alice-box", "", false},
		{"unknown device", "ws1", "alice", "gone", "", false},
	} {
		if gotURL, gotServer := relay.MagpieFor(ctx, tc.ws, tc.user, tc.node); gotURL != tc.wantURL || gotServer != tc.wantServer {
			t.Errorf("%s: MagpieFor = (%q, %v), want (%q, %v)", tc.name, gotURL, gotServer, tc.wantURL, tc.wantServer)
		}
	}

	// An operator's TON618_MAGPIE_URL is one address for everyone: never replaced.
	fixed := gateway.NewRelay(gateway.Config{NodeHub: hub, MagpieURL: "http://magpie.example:3425/v1/"})
	if gotURL, gotServer := fixed.MagpieFor(ctx, "ws1", "carol", "carol-shared"); gotURL != "http://magpie.example:3425" || gotServer {
		t.Fatalf("TON618_MAGPIE_URL: (%q, %v)", gotURL, gotServer)
	}

	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		Auth: tokens, Limiter: auth.NewRateLimiter(kv.NewMemory()), Relay: relay,
		RouteResolverForUser: func(context.Context, string, string, string, string) (gateway.RouteTarget, error) {
			return gateway.RouteTarget{Kind: protocol.RouteKindMagpie, BaseURL: aliceMagpie.URL}, nil
		},
	})
	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	call := func(token, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/r/magpie"+path, strings.NewReader(`{"model":"auto/claude-sonnet-5-5","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := call("ton_tt_alice", "/v1/messages"); code != http.StatusOK || !strings.Contains(body, "alice-magpie") {
		t.Fatalf("alice's turn: %d %s", code, body)
	}
	if hitsAlice.Load() != 1 {
		t.Fatalf("alice's Magpie hits = %d, want 1", hitsAlice.Load())
	}
	// Only the model paths, only a turn token of this route, only its own user's Magpie.
	if code, _ := call("ton_tt_alice", "/api/accounts"); code != http.StatusNotFound {
		t.Fatalf("a path that is not a model path: %d, want 404", code)
	}
	if code, _ := call("ton_tt_no_rte", "/v1/messages"); code != http.StatusForbidden {
		t.Fatalf("a turn token without the route: %d, want 403", code)
	}
	if code, _ := call("ton_tt_ended", "/v1/messages"); code != http.StatusUnauthorized {
		t.Fatalf("an ended turn's token: %d, want 401", code)
	}
	if code, _ := call("ton_tt_carol", "/v1/messages"); code != http.StatusServiceUnavailable {
		t.Fatalf("carol's turn: %d, want 503", code)
	}
	if hitsAlice.Load() != 1 || hitsBob.Load() != 0 {
		t.Fatalf("Magpie hits after refused calls: alice %d, bob %d", hitsAlice.Load(), hitsBob.Load())
	}

	// The Mac goes offline: no way through the server any more, at once.
	stopMac()
	for info := range disconnected {
		if info.ID == "alice-mac" {
			break
		}
	}
	if gotURL, gotServer := relay.MagpieFor(ctx, "ws1", "alice", "alice-box"); gotURL != "" || gotServer {
		t.Fatalf("with the Mac offline: (%q, %v), want nothing", gotURL, gotServer)
	}
	if code, body := call("ton_tt_alice", "/v1/messages"); code != http.StatusServiceUnavailable || !strings.Contains(body, "daemon_offline") {
		t.Fatalf("with the Mac offline: %d %s", code, body)
	}
}
