package gateway_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/gateway"
)

// TON-200: with OfficialOff the gateway has no Official at all: /gateway/official is 404 even
// for a valid gateway key, and the status says off. Without it, the same key reaches the
// official handler (here 503: no upstream configured), as before.
func TestOfficialOffGateway(t *testing.T) {
	tokens := fakeAuth{"ton_sk_gw": {Kind: auth.PrincipalUser, WorkspaceID: "ws-1", UserID: "u-1", Scopes: []auth.Scope{auth.ScopeGateway}}}
	call := func(off bool) (*gateway.ModelGateway, int) {
		gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{UpstreamURL: "http://127.0.0.1:1", Auth: tokens, OfficialOff: off})
		r := chi.NewRouter()
		gw.Mount(r)
		req := httptest.NewRequest(http.MethodPost, "/gateway/official/v1/messages", strings.NewReader(`{"model":"anthropic/claude-sonnet-5-5"}`))
		req.Header.Set("Authorization", "Bearer ton_sk_gw")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return gw, rec.Code
	}

	gw, code := call(true)
	if code != http.StatusNotFound {
		t.Fatalf("off: /gateway/official = %d, want 404", code)
	}
	if ok, reason := gw.OfficialStatus(""); ok || reason != gateway.OfficialReasonOff {
		t.Fatalf("off: status = %v %q", ok, reason)
	}
	if gw.OfficialConfigured() || !gw.OfficialOff() {
		t.Fatal("off: must not report Official configured")
	}

	gw, code = call(false)
	if code == http.StatusNotFound {
		t.Fatal("on: /gateway/official must stay mounted")
	}
	if gw.OfficialOff() || !gw.OfficialConfigured() {
		t.Fatal("on: Official must stay configured")
	}
}
