package gateway_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-20: outside local mode, a member's BYOK base URL can't reach the server's loopback,
// private network or metadata endpoint through /gateway/r/{routeId}.
func TestBYOKRouteRefusesPrivateUpstreamInRemoteMode(t *testing.T) {
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[]}`))
	}))
	defer internal.Close()

	tokens := fakeAuth{"ton_tt_member": {Kind: auth.PrincipalTurn, WorkspaceID: "ws1", UserID: "u1", ThreadID: "th", TurnID: "tu", RouteID: "byok-internal"}}
	gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		Auth:      tokens,
		LocalMode: false,
		Routes: func(context.Context, string, string, string) (gateway.RouteTarget, error) {
			return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: internal.URL, APIKey: "sk-x"}, nil
		},
	})
	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/gateway/r/byok-internal/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[]}`))
	req.Header.Set("Authorization", "Bearer ton_tt_member")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for a loopback BYOK upstream, got %d", resp.StatusCode)
	}
	if hits.Load() != 0 {
		t.Fatal("the gateway reached a loopback upstream in remote mode")
	}
}
