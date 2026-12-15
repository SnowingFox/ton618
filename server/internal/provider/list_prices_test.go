package provider

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func f64(v float64) *float64 { return &v }

func TestListPricesPrefersOfficialListPrice(t *testing.T) {
	magpieOpus := protocol.ModelCatalogEntry{
		Key: "claude-2/claude-opus-5-5", Name: "Opus via Magpie",
		Pricing: &protocol.ModelPricing{InputPer1M: f64(99), OutputPer1M: f64(99)},
	}
	lp := NewListPrices([]protocol.ModelCatalogEntry{magpieOpus})
	for _, key := range []string{
		"claude-opus-5-5",
		"claude-2/claude-opus-5-5",
		"auto/claude-opus-5-5",
		"official/anthropic/claude-opus-5-5",
		"anthropic/claude-opus-5-5",
		"claude-opus-5-5[1m]",
		"Claude-Opus-5-5",
	} {
		p, ok := lp.Lookup(key)
		if !ok {
			t.Fatalf("%s: unpriced", key)
		}
		if *p.InputPer1M != 4 || *p.OutputPer1M != 20 || *p.CacheReadPer1M != 0.20 {
			t.Fatalf("%s: got %+v, want the Official list price 4/20/0.20", key, *p)
		}
		if got := lp.Name(key); got != "Claude Opus 5.5" {
			t.Fatalf("%s: name %q", key, got)
		}
	}
}

func TestListPricesFallsBackToDiscoveredEntries(t *testing.T) {
	team-relay := protocol.ModelCatalogEntry{
		Key: "team-relay/deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash",
		Pricing: &protocol.ModelPricing{InputPer1M: f64(0.3), OutputPer1M: f64(1.2)},
	}
	unpriced := protocol.ModelCatalogEntry{Key: "byok/thing", Name: "Thing"}
	halfPriced := protocol.ModelCatalogEntry{Key: "x/half", Pricing: &protocol.ModelPricing{InputPer1M: f64(1)}}
	lp := NewListPrices([]protocol.ModelCatalogEntry{team-relay, unpriced, halfPriced})

	if p, ok := lp.Lookup("team-relay/deepseek-v4.1-flash"); !ok || *p.InputPer1M != 0.3 {
		t.Fatalf("exact discovered key: %v %v", p, ok)
	}
	if p, ok := lp.Lookup("other-route/deepseek-v4.1-flash"); !ok || *p.OutputPer1M != 1.2 {
		t.Fatalf("bare discovered name: %v %v", p, ok)
	}
	if _, ok := lp.Lookup("byok/thing"); ok {
		t.Fatal("an entry without pricing must stay unpriced")
	}
	if _, ok := lp.Lookup("x/half"); ok {
		t.Fatal("an entry without an output price must stay unpriced")
	}
	if _, ok := lp.Lookup(""); ok {
		t.Fatal("empty key priced")
	}
	if got := lp.Name("mystery/model"); got != "mystery/model" {
		t.Fatalf("unknown name %q", got)
	}
	if p, ok := lp.Lookup("cursor/gemini-4-neon@1m"); !ok || *p.InputPer1M != 3 {
		t.Fatalf("context suffix should resolve to Gemini 4 Neon's list price: %v %v", p, ok)
	}
}

func TestListPricesNilReceiverStillUsesOfficialCatalog(t *testing.T) {
	var lp *ListPrices
	if _, ok := lp.Lookup("claude-sonnet-5-5"); !ok {
		t.Fatal("nil ListPrices should still price Official catalog models")
	}
	if _, ok := lp.Lookup("team-relay/unknown"); ok {
		t.Fatal("unknown model priced")
	}
}

func TestPricingForModelKeyUsesOfficialCatalog(t *testing.T) {
	// Subscription keys may carry route prefixes ("codex/gpt-6.3-astra") or context suffixes.
	p := PricingForModelKey("codex/gpt-6.3-astra")
	if p == nil || p.InputPer1M == nil || *p.InputPer1M != 8 || p.OutputPer1M == nil || *p.OutputPer1M != 40 {
		t.Fatalf("codex/gpt-6.3-astra pricing = %+v, want official $8/$40", p)
	}
	if p := PricingForModelKey("unknown-model-xyz"); p != nil {
		t.Fatalf("unknown model should have no pricing, got %+v", p)
	}
}
