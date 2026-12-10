package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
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
