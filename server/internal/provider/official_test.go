package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestOfficialSourceListsPricedUpstreamModels(t *testing.T) {
	var auth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":"auto/claude-opus-5-5","display_name":"Claude Opus 5.5","owned_by":"claude-2","context_length":1000000,"reasoning_levels":["low","high"],
			 "pricing":{"prompt":"0.000004","completion":"0.00002","input_cache_read":"0.0000002","input_cache_write":"0.000005"}},
			{"id":"cursor/auto-smart"}]}`))
	}))
	defer up.Close()

	src := NewOfficialSource(up.URL, "magpie")
	res, err := src.Discover(context.Background(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer magpie" {
		t.Fatalf("upstream auth %q", auth)
	}
	if !res.Provider.Available || res.Provider.RouteKind != protocol.RouteKindOfficial || len(res.Models) != 1 {
		t.Fatalf("result %+v", res)
	}
	m := res.Models[0]
	if m.Key != "official/auto/claude-opus-5-5" || m.ID != "official:auto/claude-opus-5-5" || m.RouteID != "official" ||
		m.RouteKind != protocol.RouteKindOfficial || m.ProviderModelID != "auto/claude-opus-5-5" || m.Name != "Claude Opus 5.5" {
		t.Fatalf("model %+v", m)
	}
	if m.Pricing == nil || *m.Pricing.InputPer1M != 4 || *m.Pricing.OutputPer1M != 20 || *m.Pricing.CacheReadPer1M != 0.2 || *m.Pricing.CacheWritePer1M != 5 {
		t.Fatalf("pricing %+v", m.Pricing)
	}

	down := NewOfficialSource("http://127.0.0.1:1", "")
	res, err = down.Discover(context.Background(), nil, "")
	if err != nil || res.Provider.Available || len(res.Models) != 0 || res.Meta["upstreamError"] == nil {
		t.Fatalf("unreachable upstream: %+v %v", res, err)
	}
}

// The upstream lists one model as a routing group and per account; the official route shows it once,
// preferring the routing group, and keeps differently named variants (`@ 1m`).
func TestOfficialSourceDedupesUpstreamAliases(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		price := `"pricing":{"prompt":"0.000004","completion":"0.00002"}`
		_, _ = w.Write([]byte(`{"data":[
			{"id":"claude-2/claude-opus-5-5","display_name":"Claude Opus 5.5",` + price + `},
			{"id":"auto/claude-opus-5-5","display_name":"Claude Opus 5.5",` + price + `},
			{"id":"codex/gpt-6.2-sol","display_name":"GPT-6.2-Sol",` + price + `},
			{"id":"auto/gpt-6.2-sol","display_name":"GPT-6.2 Sol",` + price + `},
			{"id":"cursor/gpt-6.2-sol@1m","display_name":"GPT-6.2 Sol @ 1m",` + price + `}]}`))
	}))
	defer up.Close()

	res, err := NewOfficialSource(up.URL, "").Discover(context.Background(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range res.Models {
		keys = append(keys, m.Key)
	}
	want := []string{"official/auto/claude-opus-5-5", "official/auto/gpt-6.2-sol", "official/cursor/gpt-6.2-sol@1m"}
	if len(keys) != len(want) {
		t.Fatalf("keys %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys %v, want %v", keys, want)
		}
	}
}
