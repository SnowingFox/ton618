package provider

import (
	"slices"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// OfficialCatalogModel is one model of the built-in Official catalog: the models the hosted
// "TON 618 Official Gateway" sells on workspace credits, at the maker's list price.
//
// The catalog is modeled on Capy's (docs.capy.ai/models-and-pricing): every model appears once,
// named by its maker as maker/model, with context and list prices per 1M tokens. Prices above
// a context threshold (GPT, Grok, Haiku) are kept in AboveThreshold so the gateway can bill the
// long-context rate.
type OfficialCatalogModel struct {
	ID            string // maker/model, e.g. "zai/glm-5.4"
	Name          string
	Maker         string // anthropic | openai | xai | moonshotai | zai | deepseek | google | qwen | minimax
	ContextWindow int
	MaxOutput     int
	Input         float64 // USD per 1M input tokens
	CachedInput   float64 // USD per 1M cache-read tokens
	Output        float64 // USD per 1M output tokens
	// AboveThreshold, when set, is the price once the prompt is longer than ThresholdTokens.
	ThresholdTokens int
	AboveThreshold  *OfficialPrice
	BYOK            bool // the model also runs on the user's own key from the maker
	Default         bool
	// Featured: a new thread starts with one of these, so on Official they are cheap (Codex runs only OpenAI's).
	Featured bool
	Efforts         []protocol.EffortLevel
	SupportsFast    bool
	// Retired: Official doesn't offer it. Its name, price and family stay known for people's own keys and for old turns.
	Retired bool
}

// OfficialPrice is a list price in USD per 1M tokens.
type OfficialPrice struct {
	Input, CachedInput, Output float64
}

var (
	effortsFull  = []protocol.EffortLevel{protocol.EffortLow, protocol.EffortMedium, protocol.EffortHigh, protocol.EffortXHigh, protocol.EffortMax}
	effortsGPT   = []protocol.EffortLevel{protocol.EffortLow, protocol.EffortMedium, protocol.EffortHigh, protocol.EffortXHigh}
	effortsBasic = []protocol.EffortLevel{protocol.EffortLow, protocol.EffortMedium, protocol.EffortHigh}
)

const (
	ctx1M    = 1_000_000
	ctx105M  = 1_050_000
	ctx500K  = 500_000
	gptLong  = 272_000
	grokLong = 200_000
)

// knownModels are the models whose name, price and family the server knows (Capy reference list, 2026-12-13; the
// free-with-ads variants are left out). DeepSeek, Z.ai and MiniMax: OpenRouter, 2026-12-25, at the maker's price there.
var knownModels = []OfficialCatalogModel{
	// Anthropic: only over a person's own key, Magpie or Claude Code (TON-490).
	{ID: "anthropic/claude-fable-5-2", Name: "Claude Fable 5.2", Maker: "anthropic", ContextWindow: ctx1M, MaxOutput: 128_000, Input: 8, CachedInput: 0.20, Output: 40, BYOK: true, Efforts: effortsFull, SupportsFast: true, Retired: true},
	{ID: "anthropic/claude-opus-5-5", Name: "Claude Opus 5.5", Maker: "anthropic", ContextWindow: ctx1M, MaxOutput: 128_000, Input: 4, CachedInput: 0.20, Output: 20, BYOK: true, Efforts: effortsFull, SupportsFast: true, Retired: true},
	{ID: "anthropic/claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Maker: "anthropic", ContextWindow: ctx1M, MaxOutput: 64_000, Input: 2, CachedInput: 0.10, Output: 10, BYOK: true, Efforts: effortsFull, Retired: true},
	{ID: "anthropic/claude-haiku-5-5", Name: "Claude Haiku 5.5", Maker: "anthropic", ContextWindow: ctx1M, MaxOutput: 64_000, Input: 0.10, CachedInput: 0.01, Output: 0.50, ThresholdTokens: 100_000, AboveThreshold: &OfficialPrice{0.50, 0.05, 2.50}, BYOK: true, Efforts: effortsBasic, Retired: true},
	// OpenAI
	{ID: "openai/gpt-6.3-astra", Name: "GPT-6.3 Astra", Maker: "openai", ContextWindow: ctx105M, MaxOutput: 128_000, Input: 8, CachedInput: 0.40, Output: 40, ThresholdTokens: gptLong, AboveThreshold: &OfficialPrice{16, 0.80, 60}, BYOK: true, Efforts: effortsGPT, SupportsFast: true},
	{ID: "openai/gpt-6.2-astra", Name: "GPT-6.2 Astra", Maker: "openai", ContextWindow: ctx105M, MaxOutput: 128_000, Input: 8, CachedInput: 0.40, Output: 40, ThresholdTokens: gptLong, AboveThreshold: &OfficialPrice{16, 0.80, 60}, BYOK: true, Efforts: effortsGPT, SupportsFast: true},
	{ID: "openai/gpt-6.2-sol", Name: "GPT-6.2 Sol", Maker: "openai", ContextWindow: ctx105M, MaxOutput: 128_000, Input: 2, CachedInput: 0.10, Output: 10, ThresholdTokens: gptLong, AboveThreshold: &OfficialPrice{4, 0.20, 15}, BYOK: true, Efforts: effortsGPT, SupportsFast: true},
	{ID: "openai/gpt-6.1-sol", Name: "GPT-6.1 Sol", Maker: "openai", ContextWindow: ctx105M, MaxOutput: 128_000, Input: 2, CachedInput: 0.10, Output: 10, ThresholdTokens: gptLong, AboveThreshold: &OfficialPrice{4, 0.20, 15}, BYOK: true, Efforts: effortsGPT, SupportsFast: true},
	{ID: "openai/gpt-6-luna", Name: "GPT-6 Luna", Maker: "openai", ContextWindow: ctx105M, MaxOutput: 128_000, Input: 0.10, CachedInput: 0.01, Output: 0.50, ThresholdTokens: gptLong, AboveThreshold: &OfficialPrice{0.20, 0.02, 0.75}, BYOK: true, Featured: true, Efforts: effortsGPT, SupportsFast: true},
	{ID: "openai/gpt-6.1-terra", Name: "GPT-6.1 Terra", Maker: "openai", ContextWindow: ctx105M, MaxOutput: 128_000, Input: 1, CachedInput: 0.05, Output: 5, ThresholdTokens: gptLong, AboveThreshold: &OfficialPrice{2, 0.10, 7.50}, BYOK: true, Efforts: effortsGPT, SupportsFast: true},
	// xAI
	{ID: "xai/grok-4.7", Name: "Grok 4.7", Maker: "xai", ContextWindow: ctx500K, Input: 2, CachedInput: 0.50, Output: 6, ThresholdTokens: grokLong, AboveThreshold: &OfficialPrice{4, 1, 12}, BYOK: true, Efforts: effortsBasic, SupportsFast: true},
	{ID: "xai/grok-4.6", Name: "Grok 4.6", Maker: "xai", ContextWindow: ctx500K, Input: 2, CachedInput: 0.50, Output: 6, ThresholdTokens: grokLong, AboveThreshold: &OfficialPrice{4, 1, 12}, BYOK: true, Efforts: effortsBasic, SupportsFast: true},
	{ID: "xai/grok-4.5", Name: "Grok 4.5", Maker: "xai", ContextWindow: ctx500K, Input: 2, CachedInput: 0.30, Output: 6, ThresholdTokens: grokLong, AboveThreshold: &OfficialPrice{4, 0.60, 12}, BYOK: true, Efforts: effortsBasic, SupportsFast: true},
	// Moonshot AI
	{ID: "moonshotai/kimi-k3.1-pro", Name: "Kimi K3.1 Pro", Maker: "moonshotai", ContextWindow: ctx105M, Input: 2, CachedInput: 0.20, Output: 10, Efforts: effortsBasic},
	{ID: "moonshotai/kimi-k3", Name: "Kimi K3", Maker: "moonshotai", ContextWindow: ctx105M, Input: 3, CachedInput: 0.30, Output: 15, Efforts: effortsBasic},
	// Z.ai
	{ID: "zai/glm-5.4", Name: "GLM-5.4", Maker: "zai", ContextWindow: ctx105M, Input: 1.40, CachedInput: 0.26, Output: 4.40, Efforts: effortsBasic},
	{ID: "zai/glm-5.3", Name: "GLM-5.3", Maker: "zai", ContextWindow: ctx105M, Input: 1.40, CachedInput: 0.26, Output: 4.40, Efforts: effortsBasic, Retired: true},
	{ID: "zai/glm-5.3-flash", Name: "GLM-5.3-Flash", Maker: "zai", ContextWindow: ctx105M, Input: 0.15, CachedInput: 0.03, Output: 0.50, Efforts: effortsBasic},
	// DeepSeek
	{ID: "deepseek/deepseek-v4.1-flash-1214", Name: "DeepSeek V4.1 Flash 1214", Maker: "deepseek", ContextWindow: ctx105M, Input: 0.15, CachedInput: 0.003, Output: 0.60, Default: true, Featured: true, Efforts: effortsBasic},
	{ID: "deepseek/deepseek-v4-pro-0813", Name: "DeepSeek V4 Pro 0813", Maker: "deepseek", ContextWindow: ctx105M, Input: 1.32, CachedInput: 0.044, Output: 3.96, Efforts: effortsBasic},
	{ID: "deepseek/deepseek-v4.1-flash-1017", Name: "DeepSeek V4.1 Flash 1017", Maker: "deepseek", ContextWindow: ctx105M, Input: 0.30, CachedInput: 0.006, Output: 1.20, Efforts: effortsBasic, Retired: true},
	{ID: "deepseek/deepseek-v4-pro", Name: "DeepSeek V4 Pro", Maker: "deepseek", ContextWindow: ctx105M, Input: 1.74, CachedInput: 0.145, Output: 3.48, Efforts: effortsBasic, Retired: true},
	{ID: "deepseek/deepseek-v4-flash-0731", Name: "DeepSeek V4 Flash 0731", Maker: "deepseek", ContextWindow: ctx105M, Input: 0.14, CachedInput: 0.028, Output: 0.28, Efforts: effortsBasic},
	// Google
	{ID: "google/gemini-4-carbon", Name: "Gemini 4 Carbon", Maker: "google", ContextWindow: ctx105M, Input: 2, CachedInput: 0.10, Output: 10, BYOK: true, Efforts: effortsBasic},
	{ID: "google/gemini-4-argon", Name: "Gemini 4 Argon", Maker: "google", ContextWindow: ctx105M, Input: 2, CachedInput: 0.10, Output: 10, BYOK: true, Efforts: effortsBasic},
	{ID: "google/gemini-4-neon", Name: "Gemini 4 Neon", Maker: "google", ContextWindow: ctx105M, Input: 3, CachedInput: 0.15, Output: 15, BYOK: true, Efforts: effortsBasic},
	{ID: "google/gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", Maker: "google", ContextWindow: ctx105M, Input: 1.50, CachedInput: 0.075, Output: 7.50, BYOK: true, Efforts: effortsBasic},
	{ID: "google/gemini-3.8-flash", Name: "Gemini 3.8 Flash", Maker: "google", ContextWindow: ctx105M, Input: 0.75, CachedInput: 0.075, Output: 3.75, BYOK: true, Efforts: effortsBasic},
	// Qwen
	{ID: "qwen/qwen3.8-max", Name: "Qwen3.8 Max", Maker: "qwen", ContextWindow: ctx1M, Input: 2, CachedInput: 0.25, Output: 6, Efforts: effortsBasic},
	{ID: "qwen/qwen3.8-flash", Name: "Qwen3.8 Flash", Maker: "qwen", ContextWindow: ctx1M, Input: 0.15, CachedInput: 0.016, Output: 0.47, Efforts: effortsBasic},
	// MiniMax
	{ID: "minimax/minimax-m4", Name: "MiniMax M4", Maker: "minimax", ContextWindow: ctx1M, Input: 0.80, CachedInput: 0.05, Output: 3.10, Efforts: effortsBasic},
}

// officialCatalog is what Official offers.
var officialCatalog = slices.DeleteFunc(slices.Clone(knownModels), func(m OfficialCatalogModel) bool { return m.Retired })

// OfficialMakers lists the makers of the Official catalog in display order.
var OfficialMakers = []string{"openai", "xai", "moonshotai", "zai", "deepseek", "google", "qwen", "minimax"}

// OfficialCatalog returns a copy of the built-in Official catalog.
func OfficialCatalog() []OfficialCatalogModel {
	out := make([]OfficialCatalogModel, len(officialCatalog))
	copy(out, officialCatalog)
	return out
}

// LookupOfficialModel finds a model that Official offers by its id ("zai/glm-5.4"), its catalog key
// ("official/zai/glm-5.4") or its bare model name ("glm-5.4").
func LookupOfficialModel(id string) (OfficialCatalogModel, bool) {
	return lookupModel(officialCatalog, id)
}

// LookupKnownModel is the same over every model the server knows, also those Official doesn't offer.
func LookupKnownModel(id string) (OfficialCatalogModel, bool) { return lookupModel(knownModels, id) }

func lookupModel(list []OfficialCatalogModel, id string) (OfficialCatalogModel, bool) {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, OfficialRouteID+"/")
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	if !strings.Contains(id, "/") {
		for _, m := range list {
			if strings.TrimPrefix(m.ID, m.Maker+"/") == id {
				return m, true
			}
		}
	}
	return OfficialCatalogModel{}, false
}

// OfficialHarnesses is the harness compatibility of a maker's models on the Official gateway.
// The gateway speaks the Anthropic Messages API and the OpenAI Chat/Responses APIs for every
// model, so Claude Code (any Anthropic-compatible endpoint) and OpenCode (both) run them all.
// Codex is limited to OpenAI's models: it relies on the Responses API features (reasoning items,
// tool schemas) only OpenAI's models implement faithfully.
func OfficialHarnesses(maker string) []protocol.HarnessID {
	if maker == "openai" {
		return []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex, protocol.HarnessOpenCode}
	}
	return []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode}
}

// Entry converts a catalog model into a picker entry on the Official route.
func (m OfficialCatalogModel) Entry() protocol.ModelCatalogEntry {
	in, cached, out := m.Input, m.CachedInput, m.Output
	pricing := &protocol.ModelPricing{InputPer1M: &in, OutputPer1M: &out, CacheReadPer1M: &cached}
	var maxOut *int
	if m.MaxOutput > 0 {
		v := m.MaxOutput
		maxOut = &v
	}
	e := protocol.ModelCatalogEntry{
		ID:              "official:" + m.ID,
		Key:             OfficialModelKey(m.ID),
		Name:            m.Name,
		Provider:        m.Maker,
		Maker:           m.Maker,
		RouteID:         OfficialRouteID,
		RouteKind:       protocol.RouteKindOfficial,
		RouteLabel:      "Official",
		Harnesses:       OfficialHarnesses(m.Maker),
		ContextWindow:   m.ContextWindow,
		MaxOutputTokens: maxOut,
		Efforts:         append([]protocol.EffortLevel(nil), m.Efforts...),
		SupportsFast:    m.SupportsFast,
		Pricing:         pricing,
		Featured:        m.Featured,
		Badge:           "Official",
		ProviderModelID: m.ID,
		BYOK:            m.BYOK,
	}
	if m.AboveThreshold != nil && m.ThresholdTokens > 0 {
		e.PriceNote = "Above " + formatTokensCompact(m.ThresholdTokens) + " context: $" + formatUSD(m.AboveThreshold.Input) +
			" in / $" + formatUSD(m.AboveThreshold.Output) + " out"
	}
	return e
}

// OfficialCatalogEntries returns picker entries for the whole catalog. When reason is non-empty
// every entry is disabled with that reason (the gateway can't serve it on this server).
func OfficialCatalogEntries(reason string) []protocol.ModelCatalogEntry {
	out := make([]protocol.ModelCatalogEntry, 0, len(officialCatalog))
	for _, m := range officialCatalog {
		e := m.Entry()
		if reason != "" {
			e.Unavailable = true
			e.UnavailableReason = reason
			e.Connect = "official"
		}
		out = append(out, e)
	}
	return out
}

func formatTokensCompact(n int) string {
	if n >= 1_000_000 && n%1_000_000 == 0 {
		return strconv.Itoa(n/1_000_000) + "M"
	}
	return strconv.Itoa(n/1000) + "K"
}

// formatUSD prints a price with two decimals ("16.00", "0.75"); sub-cent prices keep their digits.
func formatUSD(v float64) string {
	if s := strconv.FormatFloat(v, 'f', 2, 64); v >= 0.01 {
		return s
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
