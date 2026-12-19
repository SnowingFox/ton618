package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func TestProbeProviderEndpoint(t *testing.T) {
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-probe-ok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid token"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5.4"},{"id":"gpt-5.4-mini"}]}`))
	}))
	defer mockUpstream.Close()

	srv := NewServer(Dependencies{Config: config.Load()})
	router := srv.Router()

	// 1. Malformed JSON -> 400
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/probe", bytes.NewBufferString("{bad")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Invalid URL -> 200 with ok=false
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/probe", bytes.NewBufferString(`{"baseUrl":"ftp://bad"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for structured probe error, got %d body=%s", rec.Code, rec.Body.String())
	}
	var badRes provider.ProbeProviderResult
	if err := json.Unmarshal(rec.Body.Bytes(), &badRes); err != nil {
		t.Fatalf("unmarshal bad probe result: %v", err)
	}
	if badRes.OK || badRes.Error == "" {
		t.Fatalf("expected ok=false with error, got %+v", badRes)
	}

	// 3. Valid probe -> 200 with ok=true and models
	payload, _ := json.Marshal(provider.ProbeProviderRequest{
		Kind:    "openai",
		BaseURL: mockUpstream.URL + "/v1",
		WireAPI: "responses",
		APIKey:  "sk-probe-ok",
	})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/probe", bytes.NewReader(payload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid probe, got %d body=%s", rec.Code, rec.Body.String())
	}
	var okRes provider.ProbeProviderResult
	if err := json.Unmarshal(rec.Body.Bytes(), &okRes); err != nil {
		t.Fatalf("unmarshal ok probe result: %v", err)
	}
	if !okRes.OK || len(okRes.Models) != 2 || okRes.Models[0] != "gpt-5.4" {
		t.Fatalf("unexpected probe success payload: %+v", okRes)
	}
}

func TestUpdateAndProbeStoredProviderAPI(t *testing.T) {
	store := openAPITestDB(t)

	var seenAuth string
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a"}]}`))
	}))
	defer mockUpstream.Close()

	srv := NewServer(Dependencies{
		Config: config.Load(),
		DB:     store,
	})
	router := srv.Router()

	createBody, _ := json.Marshal(map[string]any{
		"name":    "Test Endpoint",
		"kind":    "openai_compatible",
		"baseUrl": mockUpstream.URL + "/v1",
		"wireApi": "chat_completions",
		"apiKey":  "sk-stored-secret-1234",
		"models":  []string{"model-a"},
		"enabled": true,
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers", bytes.NewReader(createBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/providers failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var created protocol.ProviderConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	t.Cleanup(func() { _ = store.DeleteProviderConfig(context.Background(), created.ID) })

	// Probe using only providerId -> should reuse stored apiKey and baseUrl
	probeBody, _ := json.Marshal(map[string]any{"providerId": created.ID})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/probe", bytes.NewReader(probeBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/providers/probe failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var probeRes provider.ProbeProviderResult
	_ = json.Unmarshal(rec.Body.Bytes(), &probeRes)
	if !probeRes.OK || seenAuth != "Bearer sk-stored-secret-1234" {
		t.Fatalf("expected stored key reused on probe, res=%+v seenAuth=%q", probeRes, seenAuth)
	}

	// PATCH toggle enabled=false and rename without touching stored API key
	patchBody := `{"name":"Renamed Endpoint","enabled":false,"models":["model-a","model-b"]}`
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/providers/"+created.ID, bytes.NewBufferString(patchBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/providers/{id} failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var updated protocol.ProviderConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.Name != "Renamed Endpoint" || updated.Enabled || !updated.HasAPIKey || len(updated.Models) != 2 {
		t.Fatalf("unexpected patched provider: %+v", updated)
	}
}

type stubSubscriptionSource struct {
	id     string
	name   string
	kind   string
	models []protocol.ModelCatalogEntry
	quotas []protocol.QuotaStatus
	calls  atomic.Int32
}

func (s *stubSubscriptionSource) ID() string { return s.id }

func (s *stubSubscriptionSource) Discover(_ context.Context, _ node.NodeRuntime, targetID string) (*provider.DiscoveryResult, error) {
	s.calls.Add(1)
	quotas := make([]protocol.QuotaStatus, len(s.quotas))
	for i, q := range s.quotas {
		if q.TargetID == "" {
			q.TargetID = targetID
		}
		quotas[i] = q
	}
	modelKeys := make([]string, 0, len(s.models))
	for _, m := range s.models {
		modelKeys = append(modelKeys, m.Key)
	}
	return &provider.DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         s.id,
			Name:       s.name,
			Kind:       s.kind,
			RouteKind:  protocol.RouteKindSubscription,
			Source:     "cli",
			Available:  true,
			Configured: true,
			Models:     modelKeys,
		},
		Models: s.models,
		Quotas: quotas,
	}, nil
}

func TestProviderRefreshMagpieClearsCacheAndReturnsUpdatedModels(t *testing.T) {
	var stage atomic.Int32
	stage.Store(1)

	mockMagpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if stage.Load() == 1 {
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/claude-opus-5-5","display_name":"Claude Opus 5.5","owned_by":"anthropic"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"auto/claude-opus-5-5","display_name":"Claude Opus 5.5","owned_by":"anthropic"},
			{"id":"auto/gpt-6.2-sol","display_name":"GPT-6.2 Sol","owned_by":"codex"},
			{"id":"auto/gemini-3-pro","display_name":"Gemini 3 Pro","owned_by":"google"}
		]}`))
	}))
	defer mockMagpie.Close()

	home := t.TempDir()
	rt := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "/tmp/galaxia-ssh-test", filepath.Join(home, "wt"))
	rt.SetHomeDirOverride(home)
	hub := node.NewNodeHub("", nil)
	hub.RegisterEmbedded(rt)

	agg := provider.NewAggregator(db.DefaultWorkspaceID, nil, provider.NewMagpieSource(mockMagpie.URL))
	srv := NewServer(Dependencies{
		Config:     config.Load(),
		NodeHub:    hub,
		Aggregator: agg,
	})
	router := srv.Router()

	// 1. Initial GET /api/models populates the 30s discovery cache with 1 model.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/models failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var initialModels []protocol.ModelCatalogEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &initialModels)
	if len(initialModels) != 1 || initialModels[0].Key != "auto/claude-opus-5-5" {
		t.Fatalf("expected 1 cached model initially, got %+v", initialModels)
	}

	// 2. Magpie adds 2 more models; plain GET /api/models still serves cached list.
	stage.Store(2)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	var cachedModels []protocol.ModelCatalogEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &cachedModels)
	if len(cachedModels) != 1 {
		t.Fatalf("expected warm discovery cache to still have 1 model before refresh, got %d", len(cachedModels))
	}

	// 3. POST /api/providers/magpie/refresh clears cache, probes live /v1/models, and returns 3 models.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/magpie/refresh", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/providers/magpie/refresh failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var refreshRes struct {
		OK         bool                         `json:"ok"`
		ProviderID string                       `json:"providerId"`
		ModelCount int                          `json:"modelCount"`
		Models     []protocol.ModelCatalogEntry `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refreshRes); err != nil {
		t.Fatalf("unmarshal refresh response: %v", err)
	}
	if !refreshRes.OK || refreshRes.ProviderID != "magpie" || refreshRes.ModelCount != 3 || len(refreshRes.Models) != 3 {
		t.Fatalf("unexpected refresh response: %+v", refreshRes)
	}

	// 4. Subsequent GET /api/models immediately reflects the 3 fresh models.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	var updatedModels []protocol.ModelCatalogEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &updatedModels)
	if len(updatedModels) != 3 {
		t.Fatalf("expected 3 models in GET /api/models after refresh, got %d", len(updatedModels))
	}
}

func TestProviderDisconnectAndReconnectMagpieAndSubscriptions(t *testing.T) {
	mockMagpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"auto/claude-opus-5-5","display_name":"Claude Opus 5.5","owned_by":"anthropic"},
			{"id":"auto/gpt-6.2-sol","display_name":"GPT-6.2 Sol","owned_by":"codex"}
		]}`))
	}))
	defer mockMagpie.Close()

	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	quotasPayload := `{
		"codex/alice@example.com": {"at":"2026-12-09T14:00:00Z","quota":{"provider":"codex","plan":"plus","readAt":"2026-12-09T14:00:00Z","windows":[]}},
		"cursor/bob@example.com": {"at":"2026-12-09T14:00:00Z","quota":{"provider":"cursor","plan":"pro","readAt":"2026-12-09T14:00:00Z","windows":[]}}
	}`
	if err := os.WriteFile(filepath.Join(magpieDir, "quotas.json"), []byte(quotasPayload), 0o600); err != nil {
		t.Fatal(err)
	}

	rt := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "/tmp/galaxia-ssh-test", filepath.Join(home, "wt"))
	rt.SetHomeDirOverride(home)
	hub := node.NewNodeHub("", nil)
	hub.RegisterEmbedded(rt)

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	codexSrc := &stubSubscriptionSource{
		id:     "codex",
		name:   "OpenAI Codex",
		kind:   "openai",
		models: provider.BuiltinCodexModels(protocol.RouteKindSubscription, "Codex Subscription"),
		quotas: []protocol.QuotaStatus{{
			ID:           "cli:codex:local-target",
			Provider:     "codex",
			Source:       protocol.QuotaSourceCLI,
			AuthState:    protocol.AuthStateSubscription,
			AccountLabel: "codex-cli",
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		}},
	}

	agg := provider.NewAggregator(db.DefaultWorkspaceID, nil, provider.NewMagpieSource(mockMagpie.URL), codexSrc)
	srv := NewServer(Dependencies{
		Config:     config.Load(),
		NodeHub:    hub,
		Aggregator: agg,
	})
	router := srv.Router()
	// Count from the built-in list so adding a Codex model doesn't break this test.
	codexCount := len(codexSrc.models)
	const magpieCount = 2

	getModels := func() []protocol.ModelCatalogEntry {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/models failed: %d body=%s", rec.Code, rec.Body.String())
		}
		var out []protocol.ModelCatalogEntry
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	getQuotas := func() []protocol.QuotaStatus {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/quotas", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/quotas failed: %d body=%s", rec.Code, rec.Body.String())
		}
		var out []protocol.QuotaStatus
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// TON-144: a CLI subscription found on the computer is used only after Connect.
	rec0 := httptest.NewRecorder()
	router.ServeHTTP(rec0, httptest.NewRequest(http.MethodPost, "/api/providers/codex/reconnect", bytes.NewBufferString(`{}`)))
	if rec0.Code != http.StatusOK {
		t.Fatalf("connect codex: %d %s", rec0.Code, rec0.Body.String())
	}

	// Baseline: both Magpie (2) and Codex (5) models present, route resolves Magpie.
	if models := getModels(); len(models) != magpieCount+codexCount {
		t.Fatalf("expected %d initial models (%d magpie + %d codex), got %d", magpieCount+codexCount, magpieCount, codexCount, len(models))
	}
	route := srv.ResolveModelRouteForUser(context.Background(), db.DefaultWorkspaceID, db.DefaultUserID, "magpie", "auto/claude-opus-5-5")
	if route.RouteKind != protocol.RouteKindMagpie || route.Meta.BaseURL == "" {
		t.Fatalf("expected active magpie route before disconnect, got %+v", route)
	}

	// 1. Disconnect Magpie -> Magpie models/quotas/route vanish, Codex stays intact.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/magpie/disconnect", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disconnect magpie failed: %d body=%s", rec.Code, rec.Body.String())
	}
	modelsAfterMagpieDisc := getModels()
	if len(modelsAfterMagpieDisc) != codexCount {
		t.Fatalf("expected only %d codex models after disconnecting magpie, got %d", codexCount, len(modelsAfterMagpieDisc))
	}
	for _, m := range modelsAfterMagpieDisc {
		if m.RouteKind == protocol.RouteKindMagpie {
			t.Fatalf("magpie model leaked after disconnect: %+v", m)
		}
	}
	for _, q := range getQuotas() {
		if q.Source == protocol.QuotaSourceMagpie {
			t.Fatalf("magpie quota leaked after disconnect: %+v", q)
		}
	}
	route = srv.ResolveModelRouteForUser(context.Background(), db.DefaultWorkspaceID, db.DefaultUserID, "magpie", "auto/claude-opus-5-5")
	if route.RouteKind != protocol.RouteKindMagpie || route.Meta.BaseURL != "" {
		// TON-144: an unreachable Magpie route (preflight fails it as magpie_unavailable),
		// never a fallback that runs the Magpie id on the harness's own login.
		t.Fatalf("expected an unreachable magpie route for disconnected magpie, got %+v", route)
	}
	// Refresh while disconnected reports disconnected=true.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/magpie/refresh", bytes.NewBufferString(`{}`)))
	var discRefresh struct {
		OK           bool `json:"ok"`
		Disconnected bool `json:"disconnected"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &discRefresh)
	if discRefresh.OK || !discRefresh.Disconnected {
		t.Fatalf("expected refresh on disconnected magpie to return ok=false disconnected=true, got %+v", discRefresh)
	}

	// 2. Disconnect Codex subscription -> back to found (TON-144): listed but not usable, its
	// quota says connected:false.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/codex/disconnect", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disconnect codex failed: %d body=%s", rec.Code, rec.Body.String())
	}
	for _, m := range getModels() {
		if !m.Unavailable || m.UnavailableCode != provider.UnavailableNotConnected {
			t.Fatalf("codex model after disconnect = %+v, want found (not_connected)", m)
		}
	}
	for _, q := range getQuotas() {
		if q.Provider == "codex" && (q.Connected == nil || *q.Connected) {
			t.Fatalf("codex quota after disconnect = %+v, want connected:false", q)
		}
	}

	// 3. Reconnect Magpie -> Magpie models return; codex stays found (not usable).
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/magpie/reconnect", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("reconnect magpie failed: %d body=%s", rec.Code, rec.Body.String())
	}
	usable := 0
	for _, m := range getModels() {
		if !m.Unavailable {
			usable++
		}
	}
	if usable != magpieCount {
		t.Fatalf("expected %d usable magpie models after reconnecting magpie, got %d", magpieCount, usable)
	}

	// 4. Reconnect Codex -> all 7 models & codex quotas restored.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/codex/reconnect", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("reconnect codex failed: %d body=%s", rec.Code, rec.Body.String())
	}
	if models := getModels(); len(models) != magpieCount+codexCount {
		t.Fatalf("expected all %d models after reconnecting codex, got %d", magpieCount+codexCount, len(models))
	}
}

func TestProviderDisconnectPersistsInDBAndPreservesBYOK(t *testing.T) {
	store := openAPITestDB(t)

	mockMagpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/claude-opus-5-5","display_name":"Claude Opus 5.5","owned_by":"anthropic"}]}`))
	}))
	defer mockMagpie.Close()

	home := t.TempDir()
	rt := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "/tmp/galaxia-ssh-test", filepath.Join(home, "wt"))
	rt.SetHomeDirOverride(home)
	hub := node.NewNodeHub("", nil)
	hub.RegisterEmbedded(rt)

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	codexSrc := &stubSubscriptionSource{
		id:     "codex",
		name:   "OpenAI Codex",
		kind:   "openai",
		models: provider.BuiltinCodexModels(protocol.RouteKindSubscription, "Codex Subscription"),
		quotas: []protocol.QuotaStatus{{
			ID:           "cli:codex:local-target",
			Provider:     "codex",
			Source:       protocol.QuotaSourceCLI,
			AuthState:    protocol.AuthStateSubscription,
			AccountLabel: "codex-cli",
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		}},
	}

	newSrv := func() (*Server, http.Handler) {
		agg := provider.NewAggregator(
			db.DefaultWorkspaceID,
			store,
			provider.NewMagpieSource(mockMagpie.URL),
			codexSrc,
			provider.NewBYOKSource(store, db.DefaultWorkspaceID),
		)
		s := NewServer(Dependencies{
			Config:     config.Load(),
			DB:         store,
			NodeHub:    hub,
			Aggregator: agg,
		})
		return s, s.Router()
	}

	// Create a personal BYOK OpenAI provider to ensure disconnecting Codex subscription never breaks BYOK OpenAI.
	byok, err := store.CreateProviderConfig(context.Background(), protocol.ProviderConfig{
		WorkspaceID: db.DefaultWorkspaceID,
		OwnerUserID: db.DefaultUserID,
		Scope:       "personal",
		Name:        "Personal OpenAI Key",
		Kind:        "openai",
		RouteKind:   protocol.RouteKindBYOK,
		BaseURL:     "https://api.openai.com/v1",
		WireAPI:     "responses",
		APIKey:      "sk-test-byok-key",
		Models:      []string{"gpt-5.4"},
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("create BYOK config: %v", err)
	}
	t.Cleanup(func() {
		_ = store.DeleteProviderConfig(context.Background(), byok.ID)
		_ = store.DeleteProviderConfig(context.Background(), discoveredStateConfigID(db.DefaultWorkspaceID, db.DefaultUserID, "magpie"))
		_ = store.DeleteProviderConfig(context.Background(), discoveredStateConfigID(db.DefaultWorkspaceID, db.DefaultUserID, "codex"))
	})

	_, router1 := newSrv()

	// Seed persisted quotas via initial discovery.
	rec := httptest.NewRecorder()
	router1.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/discover", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("initial discover failed: %d body=%s", rec.Code, rec.Body.String())
	}

	// Disconnect Magpie and Codex on Server #1.
	for _, pid := range []string{"magpie", "codex"} {
		rec = httptest.NewRecorder()
		router1.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/"+pid+"/disconnect", bytes.NewBufferString(`{}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("disconnect %s failed: %d body=%s", pid, rec.Code, rec.Body.String())
		}
	}

	// Spin up brand-new Server #2 (simulating process restart) against the same DB.
	srv2, router2 := newSrv()

	// GET /api/models on Server #2: only the BYOK model is usable (Magpie off survives the restart;
	// Codex is found, not connected: listed muted, TON-144).
	rec = httptest.NewRecorder()
	router2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	var models []protocol.ModelCatalogEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &models)
	var usable []protocol.ModelCatalogEntry
	for _, m := range models {
		if m.RouteKind == protocol.RouteKindMagpie {
			t.Fatalf("magpie model after restart with magpie off: %+v", m)
		}
		if !m.Unavailable {
			usable = append(usable, m)
		}
	}
	if len(usable) != 1 || usable[0].RouteKind != protocol.RouteKindBYOK || usable[0].Key != "gpt-5.4" {
		t.Fatalf("expected only the BYOK model usable after restart, got %+v", usable)
	}

	// GET /api/quotas on Server #2: Magpie quotas stay hidden; a codex quota says connected:false.
	rec = httptest.NewRecorder()
	router2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/quotas", nil))
	var quotas []protocol.QuotaStatus
	_ = json.Unmarshal(rec.Body.Bytes(), &quotas)
	for _, q := range quotas {
		if q.Source == protocol.QuotaSourceMagpie {
			t.Fatalf("magpie quota leaked while magpie is off: %+v", q)
		}
		if q.Provider == "codex" && (q.Connected == nil || *q.Connected) {
			t.Fatalf("codex quota after disconnect = %+v, want connected:false", q)
		}
	}

	// BYOK route still resolves cleanly while Codex subscription is disconnected.
	byokRoute := srv2.ResolveModelRouteForUser(context.Background(), db.DefaultWorkspaceID, db.DefaultUserID, byok.ID, "gpt-5.4")
	if byokRoute.RouteKind != protocol.RouteKindBYOK || byokRoute.Meta.APIKey != "sk-test-byok-key" {
		t.Fatalf("expected BYOK OpenAI route unaffected by codex disconnect, got %+v", byokRoute)
	}

	// Reconnect both on Server #2 -> models restored and tombstones removed.
	for _, pid := range []string{"magpie", "codex"} {
		rec = httptest.NewRecorder()
		router2.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/"+pid+"/reconnect", bytes.NewBufferString(`{}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("reconnect %s failed: %d body=%s", pid, rec.Code, rec.Body.String())
		}
	}

	rec = httptest.NewRecorder()
	router2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &models)
	if want := 1 + len(codexSrc.models) + 1; len(models) != want {
		t.Fatalf("expected %d models (1 magpie + %d codex + 1 byok) after reconnect, got %d", want, len(codexSrc.models), len(models))
	}
}
