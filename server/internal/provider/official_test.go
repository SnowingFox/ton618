package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestOfficialCatalogShape(t *testing.T) {
	seen := map[string]bool{}
	makers := map[string]bool{}
	defaults := 0
	for _, m := range OfficialCatalog() {
		if seen[m.ID] {
			t.Fatalf("duplicate model %s", m.ID)
		}
		seen[m.ID] = true
		makers[m.Maker] = true
		if !strings.HasPrefix(m.ID, m.Maker+"/") {
			t.Fatalf("%s is not named maker/model", m.ID)
		}
		if m.Input <= 0 || m.Output <= 0 || m.CachedInput <= 0 || m.ContextWindow <= 0 || m.Name == "" {
			t.Fatalf("%s is missing price or context: %+v", m.ID, m)
		}
		if m.Default {
			defaults++
		}
	}
	if defaults != 1 {
		t.Fatalf("want exactly one default model, got %d", defaults)
	}
	for _, maker := range OfficialMakers {
		if !makers[maker] {
			t.Fatalf("maker %s has no models", maker)
		}
	}
	// Capy reference list from TON-63 (free-with-ads variants excluded).
	for _, id := range []string{"zai/glm-5.4", "deepseek/deepseek-v4.1-flash-1214", "deepseek/deepseek-v4-pro-0813", "openai/gpt-6.1-terra", "xai/grok-4.5", "moonshotai/kimi-k3.1-pro",
		"zai/glm-5.3-flash", "deepseek/deepseek-v4-flash-0731", "google/gemini-3.8-flash", "qwen/qwen3.8-max", "minimax/minimax-m4"} {
		if !seen[id] {
			t.Fatalf("missing %s", id)
		}
	}
	if seen["zai/glm-5.3-flash-ads"] || seen["deepseek/deepseek-v4.1-flash-ads"] {
		t.Fatal("free-with-ads variants must not be listed")
	}
	if len(seen) != 24 || makers["anthropic"] {
		t.Fatalf("catalog has %d models, want 24 and none of Anthropic", len(seen))
	}
}

// Official offers no Claude, but a person's own key, Magpie and old turns still know its name, price and family.
func TestRetiredModelsStayKnown(t *testing.T) {
	for _, id := range []string{"anthropic/claude-opus-5-5", "official/anthropic/claude-haiku-5-5", "claude-fable-5-2", "zai/glm-5.3"} {
		if m, ok := LookupOfficialModel(id); ok {
			t.Errorf("Official offers %s", m.ID)
		}
		if m, ok := LookupKnownModel(id); !ok || !m.Retired || ModelDisplayName(id) != m.Name || PricingForModelKey(id) == nil {
			t.Errorf("%s is not known any more: %+v", id, m)
		}
	}
	if m, ok := LookupModelFamily("team-relay/claude-opus-5-5"); !ok || len(m.Efforts) != 5 {
		t.Errorf("family of a person's own Claude: %+v %v", m, ok)
	}
}

// What a new thread starts with is cheap: with a free allowance an expensive one is gone after two calls.
func TestFeaturedOfficialModelsAreCheap(t *testing.T) {
	codex := 0
	for _, m := range OfficialCatalog() {
		if (m.Featured || m.Default) && (m.Input > 0.2 || m.Output > 1) {
			t.Errorf("%s costs %v / %v", m.ID, m.Input, m.Output)
		}
		if m.Featured && m.Maker == "openai" {
			codex++
		}
	}
	if codex != 1 {
		t.Errorf("Codex has %d models to start with, want 1", codex)
	}
}

func TestOfficialHarnessCompatibility(t *testing.T) {
	has := func(hs []protocol.HarnessID, h protocol.HarnessID) bool {
		for _, x := range hs {
			if x == h {
				return true
			}
		}
		return false
	}
	for _, m := range OfficialCatalog() {
		hs := m.Entry().Harnesses
		if !has(hs, protocol.HarnessClaudeCode) || !has(hs, protocol.HarnessOpenCode) {
			t.Fatalf("%s must run in Claude Code and OpenCode: %v", m.ID, hs)
		}
		if has(hs, protocol.HarnessCodex) != (m.Maker == "openai") {
			t.Fatalf("%s: Codex runs only OpenAI models: %v", m.ID, hs)
		}
	}
}

func TestOfficialEntryFields(t *testing.T) {
	m, ok := LookupOfficialModel("official/openai/gpt-6.3-astra")
	if !ok {
		t.Fatal("lookup by key failed")
	}
	if _, ok := LookupOfficialModel("glm-5.4"); !ok {
		t.Fatal("lookup by bare name failed")
	}
	e := m.Entry()
	if e.Key != "official/openai/gpt-6.3-astra" || e.ID != "official:openai/gpt-6.3-astra" || e.RouteID != OfficialRouteID ||
		e.RouteKind != protocol.RouteKindOfficial || e.Maker != "openai" || e.ProviderModelID != "openai/gpt-6.3-astra" || !e.BYOK {
		t.Fatalf("entry %+v", e)
	}
	if *e.Pricing.InputPer1M != 8 || *e.Pricing.OutputPer1M != 40 || *e.Pricing.CacheReadPer1M != 0.4 {
		t.Fatalf("pricing %+v", e.Pricing)
	}
	if e.PriceNote != "Above 272K context: $16.00 in / $60.00 out" {
		t.Fatalf("price note %q", e.PriceNote)
	}
	if k, _ := LookupOfficialModel("moonshotai/kimi-k3"); k.Entry().BYOK {
		t.Fatal("kimi has no BYOK on Capy's list")
	}
}

func TestOfficialSourceListsCatalogDisabledWithoutUpstream(t *testing.T) {
	res, err := NewOfficialSource("", "").Discover(context.Background(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider.Available || res.Provider.Configured || len(res.Models) != len(OfficialCatalog()) {
		t.Fatalf("provider %+v, %d models", res.Provider, len(res.Models))
	}
	for _, m := range res.Models {
		if !m.Unavailable || m.UnavailableReason != "Official gateway not configured" || m.Connect != "official" {
			t.Fatalf("model %s should be disabled: %+v", m.Key, m)
		}
	}
}

func TestOfficialSourceAvailability(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"auto/claude-opus-5-5","pricing":{"prompt":"0.000004","completion":"0.00002"}}]}`))
	}))
	defer up.Close()
	res, _ := NewOfficialSource(up.URL, "k").Discover(context.Background(), nil, "")
	if !res.Provider.Available {
		t.Fatalf("provider %+v", res.Provider)
	}
	for _, m := range res.Models {
		if m.Unavailable {
			t.Fatalf("model %s disabled with a live upstream", m.Key)
		}
	}

	down, _ := NewOfficialSource("http://127.0.0.1:1", "").Discover(context.Background(), nil, "")
	if down.Provider.Available || !down.Provider.Configured || !down.Models[0].Unavailable || down.Models[0].UnavailableReason != "Official gateway unreachable" {
		t.Fatalf("unreachable upstream: %+v %+v", down.Provider, down.Models[0])
	}

	// A gateway status wins: only Z.ai routed.
	src := NewOfficialSource("", "")
	src.SetStatus(func(maker string) (bool, string) {
		if maker == "zai" || maker == "" {
			return true, ""
		}
		return false, "Official gateway not configured"
	})
	res, _ = src.Discover(context.Background(), nil, "")
	for _, m := range res.Models {
		if (m.Maker == "zai") == m.Unavailable {
			t.Fatalf("model %s disabled=%v", m.Key, m.Unavailable)
		}
	}
}

// The dedupe of upstream routing-group aliases still keeps one entry per model name.
func TestDedupeOfficialModels(t *testing.T) {
	in := []protocol.ModelCatalogEntry{
		{Name: "Claude Opus 5.5", ProviderModelID: "claude-2/claude-opus-5-5"},
		{Name: "Claude Opus 5.5", ProviderModelID: "auto/claude-opus-5-5"},
		{Name: "GPT-6.2 Sol @ 1m", ProviderModelID: "cursor/gpt-6.2-sol@1m"},
	}
	out := dedupeOfficialModels(in)
	if len(out) != 2 || out[0].ProviderModelID != "auto/claude-opus-5-5" {
		t.Fatalf("dedupe %+v", out)
	}
}

// With no node online (a hosted server), only the server-side Official source runs.
func TestDiscoverServerSideListsOfficialWithoutNode(t *testing.T) {
	agg := NewAggregator("ws", nil, NewClaudeSource(), NewOfficialSource("", ""))
	res := agg.DiscoverServerSide(context.Background(), "local", nil)
	if len(res.Models) != len(OfficialCatalog()) || len(res.Providers) != 1 || res.Providers[0].ID != OfficialRouteID {
		t.Fatalf("got %d models, providers %+v", len(res.Models), res.Providers)
	}
}
