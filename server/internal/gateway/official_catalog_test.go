package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"net/http/httptest"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func catalogGateway(t *testing.T, cfg gateway.ModelGatewayConfig) (*httptest.Server, *fakeBilling) {
	t.Helper()
	b := &fakeBilling{}
	cfg.Auth = fakeAuth{"ton_sk_good": keyPrincipal, "ton_tt_official": officialTurn}
	cfg.Limiter = auth.NewRateLimiter(kv.NewMemory())
	cfg.Billing = b
	gw := gateway.NewModelGateway(cfg)
	r := chi.NewRouter()
	gw.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, b
}

func post(t *testing.T, srv *httptest.Server, path, token, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// Catalog models route to the default upstream under their maker/model id (OpenRouter naming),
// with the server's key, and bill at the catalog list price.
func TestOfficialCatalogRoutesToDefaultUpstream(t *testing.T) {
	up := newUpstream(t)
	srv, b := catalogGateway(t, gateway.ModelGatewayConfig{Official: gateway.OfficialRouting{
		Default: gateway.OfficialUpstream{URL: up.srv.URL + "/api/v1", Key: "sk-or-secret"},
	}})
	resp := post(t, srv, "/gateway/official/v1/messages", "ton_tt_official", `{"model":"official/moonshotai/kimi-k3","max_tokens":5}`)
	if body := readAll(t, resp); resp.StatusCode != 200 {
		t.Fatalf("status %d %s", resp.StatusCode, body)
	}
	req, body := up.last()
	if req.URL.Path != "/api/v1/messages" || req.Header.Get("Authorization") != "Bearer sk-or-secret" {
		t.Fatalf("upstream got %s auth=%q", req.URL.Path, req.Header.Get("Authorization"))
	}
	var sent map[string]any
	_ = json.Unmarshal([]byte(body), &sent)
	if sent["model"] != "moonshotai/kimi-k3" || sent["max_tokens"] != float64(5) {
		t.Fatalf("upstream body %s", body)
	}
	waitFor(t, func() bool { return len(b.usages()) == 1 })
	u := b.usages()[0]
	// anthropicJSON reports 10 input / 5 output tokens (see official_test.go); Kimi K3 is $3 / $15 per 1M.
	want := gateway.CostMicros(gateway.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens},
		gateway.CatalogPrice(mustModel(t, "moonshotai/kimi-k3"), 0))
	if u.ModelKey != "moonshotai/kimi-k3" || u.CostMicros != want || u.BYOK {
		t.Fatalf("usage %+v (want cost %d)", u, want)
	}
}

// A per-maker upstream (the maker's own API) wins, gets the bare model name and both auth headers;
// an alias renames the model for the default upstream.
func TestOfficialCatalogPerMakerAndAliases(t *testing.T) {
	def, ds := newUpstream(t), newUpstream(t)
	srv, _ := catalogGateway(t, gateway.ModelGatewayConfig{Official: gateway.OfficialRouting{
		Default: gateway.OfficialUpstream{URL: def.srv.URL, Key: "default-key"},
		Makers:  map[string]gateway.OfficialUpstream{"deepseek": {URL: ds.srv.URL + "/anthropic", Key: "sk-ds"}},
		Aliases: map[string]string{"zai/glm-5.4": "z-ai/glm-5.4"},
	}})
	if resp := post(t, srv, "/gateway/official/v1/messages", "ton_sk_good", `{"model":"deepseek/deepseek-v4-pro-0813"}`); resp.StatusCode != 200 {
		t.Fatalf("deepseek: %d %s", resp.StatusCode, readAll(t, resp))
	}
	req, body := ds.last()
	if req.URL.Path != "/anthropic/v1/messages" || req.Header.Get("X-Api-Key") != "sk-ds" || !strings.Contains(body, `"model":"deepseek-v4-pro-0813"`) {
		t.Fatalf("deepseek upstream %s %q %s", req.URL.Path, req.Header.Get("X-Api-Key"), body)
	}
	if resp := post(t, srv, "/gateway/official/v1/chat/completions", "ton_sk_good", `{"model":"zai/glm-5.4"}`); resp.StatusCode != 200 {
		t.Fatalf("glm: %d %s", resp.StatusCode, readAll(t, resp))
	}
	_, body = def.last()
	if !strings.Contains(body, `"model":"z-ai/glm-5.4"`) {
		t.Fatalf("alias not applied: %s", body)
	}
	// Claude is not offered, so the operator's upstream is never asked for it.
	for _, model := range []string{"anthropic/claude-opus-5-5", "official/anthropic/claude-opus-5-5", "claude-opus-5-5"} {
		resp := post(t, srv, "/gateway/official/v1/messages", "ton_sk_good", `{"model":"`+model+`"}`)
		if got := readAll(t, resp); resp.StatusCode != http.StatusBadRequest || !strings.Contains(got, "model_not_found") {
			t.Errorf("%s: %d %s", model, resp.StatusCode, got)
		}
	}
	if _, last := def.last(); last != body {
		t.Fatalf("the upstream was asked for Claude: %s", last)
	}
}

func TestOfficialStatusReasons(t *testing.T) {
	none := gateway.NewModelGateway(gateway.ModelGatewayConfig{Official: gateway.OfficialRouting{}})
	if ok, reason := none.OfficialStatus(""); ok || reason != gateway.OfficialReasonNotConfigured || none.OfficialConfigured() {
		t.Fatalf("unconfigured: %v %q", ok, reason)
	}
	srv, _ := catalogGateway(t, gateway.ModelGatewayConfig{})
	if resp := post(t, srv, "/gateway/official/v1/messages", "ton_sk_good", `{"model":"zai/glm-5.4"}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured call: %d", resp.StatusCode)
	}
	onlyDS := gateway.NewModelGateway(gateway.ModelGatewayConfig{Official: gateway.OfficialRouting{
		Makers: map[string]gateway.OfficialUpstream{"deepseek": {URL: "https://api.deepseek.com/anthropic", Key: "k"}},
	}})
	if ok, _ := onlyDS.OfficialStatus("deepseek"); !ok {
		t.Fatal("deepseek should be routed")
	}
	if ok, reason := onlyDS.OfficialStatus("zai"); ok || reason != gateway.OfficialReasonNotConfigured {
		t.Fatalf("zai: %v %q", ok, reason)
	}
	down := gateway.NewModelGateway(gateway.ModelGatewayConfig{UpstreamURL: "http://127.0.0.1:1"})
	down.Warm(context.Background())
	if ok, reason := down.OfficialStatus("openai"); ok || reason != gateway.OfficialReasonUnreachable {
		t.Fatalf("down: %v %q", ok, reason)
	}
}

func TestCatalogPriceLongContextTier(t *testing.T) {
	m := mustModel(t, "openai/gpt-6.3-astra")
	short := gateway.CostMicros(gateway.Usage{InputTokens: 1_000_000}, gateway.CatalogPrice(m, 100_000))
	long := gateway.CostMicros(gateway.Usage{InputTokens: 1_000_000}, gateway.CatalogPrice(m, 300_000))
	if short != 8_000_000 || long != 16_000_000 {
		t.Fatalf("short %d long %d", short, long)
	}
	if c := gateway.CostMicros(gateway.Usage{CacheReadTokens: 1_000_000}, gateway.CatalogPrice(mustModel(t, "deepseek/deepseek-v4.1-flash-1214"), 0)); c != 3_000 {
		t.Fatalf("cached price %d", c)
	}
}

func mustModel(t *testing.T, id string) provider.OfficialCatalogModel {
	t.Helper()
	m, ok := provider.LookupOfficialModel(id)
	if !ok {
		t.Fatalf("no model %s", id)
	}
	return m
}
