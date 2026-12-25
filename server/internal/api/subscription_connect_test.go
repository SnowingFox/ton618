package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// TON-144 R1: a CLI subscription found on a device is reported (quota connected:false, models
// unavailable with code not_connected) and never used until the user clicks Connect. Connect is
// personal to the clicker; Disconnect returns it to found. Magpie stays automatic.
func TestCLISubscriptionNeedsExplicitConnect(t *testing.T) {
	home := t.TempDir()
	rt := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "/tmp/ton618-ssh-test", filepath.Join(home, "wt"))
	rt.SetHomeDirOverride(home)
	hub := node.NewNodeHub("", nil)
	hub.RegisterEmbedded(rt)

	now := time.Now().UTC().Format(time.RFC3339Nano)
	codexSrc := &stubSubscriptionSource{
		id: "codex", name: "OpenAI Codex", kind: "openai",
		models: provider.BuiltinCodexModels(protocol.RouteKindSubscription, "Codex Subscription"),
		quotas: []protocol.QuotaStatus{{
			ID: "cli:codex:local-target", Provider: "codex", Source: protocol.QuotaSourceCLI,
			AuthState: protocol.AuthStateSubscription, AccountLabel: "codex-cli", ProbedAt: now, UpdatedAt: now,
		}},
	}
	agg := provider.NewAggregator(db.DefaultWorkspaceID, nil, codexSrc)
	srv := NewServer(Dependencies{Config: config.Load(), NodeHub: hub, Aggregator: agg})
	router := srv.Router()

	models := func() []protocol.ModelCatalogEntry {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
		var out []protocol.ModelCatalogEntry
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	codexQuota := func() protocol.QuotaStatus {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/quotas/probe", bytes.NewBufferString(`{}`)))
		var out []protocol.QuotaStatus
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		for _, q := range out {
			if q.Provider == "codex" {
				return q
			}
		}
		t.Fatalf("no codex quota in %s", rec.Body.String())
		return protocol.QuotaStatus{}
	}
	post := func(path string) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	allFound := func(want bool) {
		t.Helper()
		ms := models()
		if len(ms) == 0 {
			t.Fatal("found subscriptions must stay listed (muted), not disappear")
		}
		for _, m := range ms {
			isFound := m.Unavailable && m.UnavailableCode == provider.UnavailableNotConnected && m.Connect == "codex"
			if isFound != want {
				t.Fatalf("model %s: unavailable=%v code=%q connect=%q, want found=%v", m.Key, m.Unavailable, m.UnavailableCode, m.Connect, want)
			}
		}
	}

	// Found: listed, not usable, quota says connected:false.
	allFound(true)
	if q := codexQuota(); q.Connected == nil || *q.Connected {
		t.Fatalf("found codex quota connected = %v, want false", q.Connected)
	}

	// Connect: usable for the clicker.
	post("/api/providers/codex/reconnect")
	allFound(false)
	if q := codexQuota(); q.Connected == nil || !*q.Connected {
		t.Fatalf("connected codex quota connected = %v, want true", q.Connected)
	}
	if !srv.connectedSubscriptionKeys(context.Background(), db.DefaultWorkspaceID, db.DefaultUserID)["codex"] {
		t.Fatal("Connect must be recorded for the clicking user")
	}
	if srv.connectedSubscriptionKeys(context.Background(), db.DefaultWorkspaceID, "someone-else")["codex"] {
		t.Fatal("Connect is personal: another member of the workspace must not inherit it")
	}

	// Disconnect: back to found (still listed, Connect again).
	post("/api/providers/codex/disconnect")
	allFound(true)
}

// The prod chain at the API boundary: a thread or captain PATCH to a combination the route can't
// serve is refused with route_mismatch when it is chosen, not when it runs.
func TestPatchRefusesIncompatibleModel(t *testing.T) {
	agg := provider.NewAggregator(db.DefaultWorkspaceID, nil)
	srv := NewServer(Dependencies{Config: config.Load(), Aggregator: agg})
	for _, tc := range []struct {
		h       protocol.HarnessID
		route   string
		model   string
		wantBad bool
	}{
		{protocol.HarnessClaudeCode, "subscription:codex", "gpt-6.3-astra", true},
		{protocol.HarnessCodex, "official", "official/zai/glm-5.4", true},
		{protocol.HarnessClaudeCode, "official", "official/anthropic/claude-opus-5-5", true},
		{protocol.HarnessClaudeCode, "official", "official/openai/gpt-6.3-astra", false},
		{protocol.HarnessCodex, "subscription:codex", "gpt-6.3-astra", false},
		// An offline device's Magpie isn't in the catalog right now: accepted, preflight decides.
		{protocol.HarnessClaudeCode, "magpie", "codex/gpt-6.3-astra", false},
	} {
		rec := httptest.NewRecorder()
		ok := srv.refuseIncompatibleModel(rec, httptest.NewRequest(http.MethodPatch, "/api/threads/x", nil), tc.h, tc.route, tc.model)
		if ok == tc.wantBad {
			t.Fatalf("%s/%s/%s: ok=%v body=%s, wantBad=%v", tc.h, tc.route, tc.model, ok, rec.Body.String(), tc.wantBad)
		}
		if tc.wantBad && (rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte("route_mismatch"))) {
			t.Fatalf("%s/%s/%s: got %d %s, want 400 route_mismatch", tc.h, tc.route, tc.model, rec.Code, rec.Body.String())
		}
	}
}

// A Magpie route with no reachable gateway never resolves to a subscription (the old fallback
// launched the Magpie id on the harness's own login).
func TestMagpieRouteNeverFallsBackToSubscription(t *testing.T) {
	agg := provider.NewAggregator(db.DefaultWorkspaceID, nil)
	srv := NewServer(Dependencies{Config: config.Load(), Aggregator: agg})
	route := srv.ResolveModelRouteForUser(context.Background(), db.DefaultWorkspaceID, db.DefaultUserID, "magpie", "codex/gpt-6.3-astra")
	if route.RouteKind != protocol.RouteKindMagpie || route.Meta.BaseURL != "" {
		t.Fatalf("route = %+v, want an unreachable Magpie route", route)
	}
}
