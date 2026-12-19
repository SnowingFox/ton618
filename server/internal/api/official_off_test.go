package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func officialServer(t *testing.T, off bool) *Server {
	t.Helper()
	cfg := config.Load()
	cfg.OfficialRoutesOff = off
	s := NewServer(Dependencies{Config: cfg})
	s.modelGateway = gateway.NewModelGateway(gateway.ModelGatewayConfig{UpstreamURL: "http://127.0.0.1:1", OfficialOff: off})
	return s
}

// TON-200, flag off (the default, public prod): Official stays a route. Picks pass the
// Official-specific check, defaults are kept, and the status advertises it.
func TestOfficialRoutesOn(t *testing.T) {
	s := officialServer(t, false)
	if st, _, _ := s.officialOffError("official", "official/anthropic/claude-sonnet-5-5"); st != 0 {
		t.Fatalf("Official refused with the flag unset: %d", st)
	}
	if mk, rid := s.dropOfficialDefault("official/anthropic/claude-sonnet-5-5", "official"); rid != "official" || mk == "" {
		t.Fatalf("Official default dropped with the flag unset: %q %q", mk, rid)
	}
	prefs := protocol.UserPreferences{DefaultModelKey: "official/openai/gpt-6", DefaultRouteID: "official",
		Favorites: []protocol.FavoriteModelSlot{{ModelKey: "official/openai/gpt-6", RouteID: "official"}}}
	if got := s.preferencesWithoutOfficial(prefs); got.DefaultRouteID != "official" || len(got.Favorites) != 1 {
		t.Fatalf("preferences changed with the flag unset: %+v", got)
	}
	var st protocol.GatewayRelayStatus
	s.fillOfficialStatus(&st)
	if st.OfficialOff || !st.OfficialConfigured {
		t.Fatalf("status = %+v, want Official configured and not off", st)
	}
}

// TON-200, GALAXIA_OFFICIAL_ROUTES=off (a server with no Official gateway): no Official anywhere. Explicit
// picks are refused with a clear error, inherited defaults and favorites are dropped, a turn
// still on Official fails before launch, and the status tells clients to hide it.
func TestOfficialRoutesOff(t *testing.T) {
	s := officialServer(t, true)
	for _, c := range []struct{ route, model string }{
		{"official", "official/anthropic/claude-sonnet-5-5"},
		{"official", ""},
		{"", "official/openai/gpt-6"},
	} {
		st, code, msg := s.officialOffError(c.route, c.model)
		if st != http.StatusBadRequest || code != turn.ErrorCodeOfficialUnavailable || msg != officialOffMessage {
			t.Fatalf("officialOffError(%q, %q) = %d %q %q", c.route, c.model, st, code, msg)
		}
	}
	for _, c := range []struct{ route, model string }{
		{"magpie", "claude-sonnet-5-5"}, {"subscription:claude", "claude-opus-5-5"}, {"", ""},
	} {
		if st, _, _ := s.officialOffError(c.route, c.model); st != 0 {
			t.Fatalf("non-Official route %q/%q refused", c.route, c.model)
		}
	}
	if mk, rid := s.dropOfficialDefault("official/anthropic/claude-sonnet-5-5", "official"); mk != "" || rid != "" {
		t.Fatalf("Official default kept: %q %q", mk, rid)
	}
	if mk, rid := s.dropOfficialDefault("claude-opus-5-5", "subscription:claude"); mk != "claude-opus-5-5" || rid != "subscription:claude" {
		t.Fatalf("own default dropped: %q %q", mk, rid)
	}
	prefs := protocol.UserPreferences{DefaultModelKey: "official/openai/gpt-6", DefaultRouteID: "official",
		Favorites: []protocol.FavoriteModelSlot{
			{ModelKey: "official/openai/gpt-6", RouteID: "official"},
			{ModelKey: "claude-opus-5-5", RouteID: "subscription:claude"},
		}}
	got := s.preferencesWithoutOfficial(prefs)
	if got.DefaultModelKey != "" || got.DefaultRouteID != "" || len(got.Favorites) != 1 || got.Favorites[0].RouteID != "subscription:claude" {
		t.Fatalf("preferences still name Official: %+v", got)
	}

	rerr := s.routeAvailabilityForTurn(context.Background(), turn.RoutePreflightInput{
		WorkspaceID: "ws-1", UserID: "u-1", Harness: protocol.HarnessClaudeCode,
		ModelKey: "official/anthropic/claude-sonnet-5-5", RouteID: "official",
		Route: turn.RouteInfo{RouteKind: protocol.RouteKindOfficial},
	})
	if rerr == nil || rerr.Code != turn.ErrorCodeOfficialUnavailable || rerr.Message != officialOffMessage {
		t.Fatalf("Official turn preflight = %+v", rerr)
	}

	var st protocol.GatewayRelayStatus
	s.fillOfficialStatus(&st)
	if !st.OfficialOff || st.OfficialConfigured || st.OfficialAvailable {
		t.Fatalf("status = %+v, want officialOff", st)
	}
}

// TON-200 over HTTP with a database: on a server with Official off, creating a thread or a
// captain on Official is refused, a project default can't be set to Official, and creating a
// thread with no model still works.
func TestOfficialRoutesOffHTTP(t *testing.T) {
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.OfficialRoutesOff = true
	srv := NewServer(Dependencies{Config: cfg, DB: store, NodeHub: node.NewNodeHub(db.DefaultWorkspaceID, nil),
		ModelGateway: gateway.NewModelGateway(gateway.ModelGatewayConfig{UpstreamURL: "http://127.0.0.1:1", OfficialOff: true})})
	router := srv.Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewBufferString(body)))
		return rec
	}
	errCode := func(rec *httptest.ResponseRecorder) string {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Code != "" {
			return e.Code
		}
		return e.Error
	}

	rec := do(http.MethodPost, "/api/threads", `{"title":"t","harness":"claude-code","modelKey":"official/anthropic/claude-sonnet-5-5","routeId":"official"}`)
	if rec.Code != http.StatusBadRequest || errCode(rec) != turn.ErrorCodeOfficialUnavailable {
		t.Fatalf("POST /api/threads on Official: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/captains", `{"title":"c","harness":"claude-code","modelKey":"official/anthropic/claude-sonnet-5-5","routeId":"official"}`)
	if rec.Code != http.StatusBadRequest || errCode(rec) != turn.ErrorCodeOfficialUnavailable {
		t.Fatalf("POST /api/captains on Official: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPatch, "/api/preferences", `{"defaultModelKey":"official/openai/gpt-6","defaultRouteId":"official"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH /api/preferences to Official: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(http.MethodPost, "/api/threads", `{"title":"default route","harness":"claude-code"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/threads with the default route: %d %s", rec.Code, rec.Body.String())
	}
	var th protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &th)
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	if th.RouteID == provider.OfficialRouteID {
		t.Fatalf("new thread defaulted to Official: %+v", th)
	}

	rec = do(http.MethodGet, "/gateway/official/v1/models", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/gateway/official with Official off: %d", rec.Code)
	}
}
