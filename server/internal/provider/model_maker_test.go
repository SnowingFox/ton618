package provider

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestInferModelMaker(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		// Prefixed proxy / gateway / relay / openrouter ids
		{"proxy/gemini-4-neon", "google"},
		{"proxy/gemini-4-hydrogen", "google"},
		{"gateway/deepseek-v4.1-flash", "deepseek"},
		{"relay/glm-5.3", "zai"},
		{"relay/glm-5.3-flash", "zai"},
		{"relay/kimi-k3", "kimi"},
		{"relay/kimi-k2.5", "kimi"},
		{"openrouter/anthropic/claude-opus-5-6", "anthropic"},
		{"openrouter/x-ai/grok-4.7", "xai"},
		{"openrouter/z-ai/glm-5.4", "zai"},
		{"openrouter/moonshotai/kimi-k3.1-pro", "kimi"},
		{"proxy/qwen3.8-max", "qwen"},
		{"proxy/minimax-m4", "minimax"},
		{"proxy/mistral-large-latest", "mistral"},
		{"proxy/codestral-latest", "mistral"},
		{"proxy/o3-mini", "openai"},
		{"proxy/o4-mini@200k", "openai"},
		{"proxy/gpt-6.3-astra", "openai"},
		{"proxy/claude-fable-5-2", "anthropic"},
		{"proxy/gemma-3-27b", "google"},
		// Model family wins over route prefix
		{"cursor/gpt-5.2", "openai"},
		{"cursor/composer-2", "cursor"},
		{"cursor/custom-model", "cursor"},
		{"openai-compatible/gemini-4-neon", "google"},
		{"openai-compatible/my-local-llama", ""},
		{"openai_compatible/house-model", ""},
		// Plain display names
		{"Claude Opus 5.6", "anthropic"},
		{"Sonnet 5.5", "anthropic"},
		{"GPT-6.1 Sol", "openai"},
		{"Gemini 4 Neon", "google"},
		{"DeepSeek V4.1 Flash", "deepseek"},
		{"GLM-5.3", "zai"},
		{"Kimi K3", "kimi"},
		{"Grok 4.7", "xai"},
		{"Qwen3.8 Max", "qwen"},
		{"MiniMax M4", "minimax"},
		{"Mistral Large", "mistral"},
		// Unknown / empty
		{"", ""},
		{"   ", ""},
		{"proxy/house-model", ""},
		{"my-local/llama-3.3-70b", ""},
		{"custom/unknown-v1", ""},
	}
	for _, tc := range cases {
		if got := InferModelMaker(tc.input); got != tc.want {
			t.Errorf("InferModelMaker(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestBYOKModelEntryPopulatesMaker(t *testing.T) {
	cfg := protocol.ProviderConfig{
		ID:      "p-gateway",
		Name:    "Gateway",
		Kind:    "custom",
		Enabled: true,
	}
	cases := []struct {
		mid  string
		want string
	}{
		{"proxy/gemini-4-neon", "google"},
		{"proxy/gemini-4-hydrogen", "google"},
		{"proxy/deepseek-v4.1-flash", "deepseek"},
		{"proxy/glm-5.3", "zai"},
		{"proxy/glm-5.3-flash", "zai"},
		{"proxy/kimi-k3", "moonshotai"}, // Official catalog family match keeps its explicit maker
		{"proxy/kimi-k2.5", "kimi"},     // Not in Official catalog -> inferred by InferModelMaker
		{"openrouter/anthropic/claude-opus-5-6", "anthropic"},
		{"proxy/qwen3-coder", "qwen"},
		{"proxy/minimax-m3", "minimax"},
		{"proxy/mistral-large", "mistral"},
		{"proxy/house-model", ""},
	}
	for _, tc := range cases {
		got := BYOKModelEntry(cfg, tc.mid)
		if got.Maker != tc.want {
			t.Errorf("BYOKModelEntry(custom, %q).Maker = %q, want %q", tc.mid, got.Maker, tc.want)
		}
	}

	// OpenAI-compatible kind must not tag an unknown model as openai.
	compatCfg := protocol.ProviderConfig{ID: "p-compat", Name: "Compat", Kind: "openai-compatible", Enabled: true}
	if got := BYOKModelEntry(compatCfg, "proxy/house-model"); got.Maker != "" {
		t.Errorf("BYOKModelEntry(openai-compatible, proxy/house-model).Maker = %q, want empty", got.Maker)
	}
	if got := BYOKModelEntry(compatCfg, "proxy/glm-5.3"); got.Maker != "zai" {
		t.Errorf("BYOKModelEntry(openai-compatible, proxy/glm-5.3).Maker = %q, want zai", got.Maker)
	}

	// Explicit maker kind (e.g. openai) fills Maker even for fine-tuned model ids.
	openaiCfg := protocol.ProviderConfig{ID: "p-openai", Name: "OpenAI", Kind: "openai", Enabled: true}
	if got := BYOKModelEntry(openaiCfg, "ft:org-model-1"); got.Maker != "openai" {
		t.Errorf("BYOKModelEntry(openai, ft:org-model-1).Maker = %q, want openai", got.Maker)
	}

	// Route id containing a maker word must not leak into an unknown model's Maker via e.ID.
	namedCfg := protocol.ProviderConfig{ID: "openai-relay", Name: "Relay", Kind: "custom", Enabled: true}
	if got := BYOKModelEntry(namedCfg, "house-model"); got.Maker != "" {
		t.Errorf("BYOKModelEntry(id=openai-relay, house-model).Maker = %q, want empty", got.Maker)
	}
}

func TestParseMagpieModelsJSONPopulatesMaker(t *testing.T) {
	raw := `{
		"data": [
			{"id": "gateway/gemini-4-neon", "display_name": "gemini-4-neon", "owned_by": "gateway"},
			{"id": "gateway/deepseek-v4.1-flash", "display_name": "deepseek-v4.1-flash", "owned_by": "gateway"},
			{"id": "gateway/glm-5.3", "display_name": "glm-5.3", "owned_by": "gateway"},
			{"id": "gateway/kimi-k3", "display_name": "kimi-k3", "owned_by": "gateway"},
			{"id": "gateway/kimi-k2.5", "display_name": "kimi-k2.5", "owned_by": "gateway"},
			{"id": "gateway/house-model", "display_name": "house-model", "owned_by": "gateway"}
		]
	}`
	models, err := ParseMagpieModelsJSON([]byte(raw), "http://127.0.0.1:3425")
	if err != nil {
		t.Fatalf("ParseMagpieModelsJSON: %v", err)
	}
	want := map[string]string{
		"gateway/gemini-4-neon":       "google",
		"gateway/deepseek-v4.1-flash": "deepseek",
		"gateway/glm-5.3":             "zai",
		"gateway/kimi-k3":             "kimi",
		"gateway/kimi-k2.5":           "kimi",
		"gateway/house-model":         "",
	}
	if len(models) != len(want) {
		t.Fatalf("got %d models, want %d", len(models), len(want))
	}
	for _, m := range models {
		if m.Maker != want[m.Key] {
			t.Errorf("%s: Maker = %q, want %q", m.Key, m.Maker, want[m.Key])
		}
	}
}

type stubMakerSource struct {
	id     string
	models []protocol.ModelCatalogEntry
}

func (s stubMakerSource) ID() string { return s.id }
func (s stubMakerSource) Discover(context.Context, node.NodeRuntime, string) (*DiscoveryResult, error) {
	return &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{ID: s.id, Name: s.id, Kind: "custom", RouteKind: protocol.RouteKindBYOK, Available: true},
		Models:   s.models,
	}, nil
}

func TestAggregatorPreservesExplicitMakerAndFillsMissing(t *testing.T) {
	agg := NewAggregator("ws", nil, stubMakerSource{
		id: "gateway",
		models: []protocol.ModelCatalogEntry{
			{ID: "g:1", Key: "proxy/gemini-4-neon", Name: "gemini-4-neon", Provider: "gateway", RouteID: "g", RouteKind: protocol.RouteKindBYOK, RouteLabel: "Gateway", ProviderModelID: "proxy/gemini-4-neon"},
			{ID: "g:2", Key: "proxy/glm-5.3", Name: "glm-5.3", Provider: "gateway", Maker: "gateway", RouteID: "g", RouteKind: protocol.RouteKindBYOK, RouteLabel: "Gateway", ProviderModelID: "proxy/glm-5.3"},
			{ID: "g:3", Key: "official/moonshotai/kimi-k3", Name: "Kimi K3", Provider: "moonshotai", Maker: "moonshotai", RouteID: "official", RouteKind: protocol.RouteKindOfficial, RouteLabel: "Official", ProviderModelID: "moonshotai/kimi-k3"},
		},
	})
	disc := agg.DiscoverAll(context.Background(), nil, "")
	got := map[string]string{}
	for _, m := range disc.Models {
		got[m.Key] = m.Maker
	}
	if got["proxy/gemini-4-neon"] != "google" {
		t.Errorf("empty maker: got %q, want google", got["proxy/gemini-4-neon"])
	}
	if got["proxy/glm-5.3"] != "zai" {
		t.Errorf("non-maker gateway value: got %q, want zai", got["proxy/glm-5.3"])
	}
	if got["official/moonshotai/kimi-k3"] != "moonshotai" {
		t.Errorf("explicit known maker changed: got %q, want moonshotai", got["official/moonshotai/kimi-k3"])
	}
}
