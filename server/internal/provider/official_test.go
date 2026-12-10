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
