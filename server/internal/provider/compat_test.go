package provider

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCheckCompatibility(t *testing.T) {
	cc, cx, oc := protocol.HarnessClaudeCode, protocol.HarnessCodex, protocol.HarnessOpenCode
	for _, tc := range []struct {
		name    string
		h       protocol.HarnessID
		route   string
		model   string
		wantBad bool
	}{
		{"claude sub on claude code", cc, "subscription:claude", "claude-opus-5-5", false},
		{"claude sub on opencode", oc, "subscription:claude", "claude-opus-5-5", false},
		{"claude sub on codex", cx, "subscription:claude", "claude-opus-5-5", true},
		{"codex sub on codex", cx, "subscription:codex", "gpt-6.3-astra", false},
		{"codex sub on claude code", cc, "subscription:codex", "gpt-6.3-astra", true},
		{"codex sub with a magpie id", cx, "subscription:codex", "codex/gpt-6.3-astra", true},
		{"claude sub with a gpt model", cc, "subscription:claude", "gpt-6.3-astra", true},
		{"official gpt on claude code", cc, "official", "official/openai/gpt-6.3-astra", false},
		{"official glm on codex", cx, "official", "official/zai/glm-5.4", true},
		{"claude is not on official any more", cc, "official", "official/anthropic/claude-opus-5-5", true},
		{"magpie route passes statically", cc, "magpie", "codex/gpt-6.3-astra", false},
		{"byok route passes statically", cx, "3f1c-provider", "gpt-5.4", false},
		{"empty model", cc, "subscription:codex", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mm := CheckCompatibility(tc.h, tc.route, tc.model)
			if mm.OK() == tc.wantBad {
				t.Fatalf("CheckCompatibility(%s, %s, %s) = %q, wantBad=%v", tc.h, tc.route, tc.model, mm.Reason, tc.wantBad)
			}
		})
	}
}

func TestMismatchCopyNamesModelAndHarness(t *testing.T) {
	mm := CheckCompatibility(protocol.HarnessClaudeCode, "subscription:codex", "gpt-6.3-astra")
	if want := "GPT-6.3 Astra isn't available on Claude Code here"; mm.Reason != want {
		t.Fatalf("reason = %q, want %q", mm.Reason, want)
	}
	for key, want := range map[string]string{
		"official/openai/gpt-6.3-astra": "GPT-6.3 Astra",
		"codex/gpt-6.3-astra":           "GPT-6.3 Astra",
		"claude-opus-5-5":               "Claude Opus 5.5",
	} {
		if got := ModelDisplayName(key); got != want {
			t.Errorf("ModelDisplayName(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestCheckCatalogHarnessList(t *testing.T) {
	models := []protocol.ModelCatalogEntry{{
		Key: "deepseek/v4", Name: "DeepSeek V4", RouteID: "magpie",
		Harnesses: []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode},
	}}
	if _, found, mm := CheckCatalog(models, protocol.HarnessCodex, "magpie", "deepseek/v4"); !found || mm.OK() {
		t.Fatalf("DeepSeek on Codex: found=%v reason=%q, want a mismatch", found, mm.Reason)
	}
	if _, found, mm := CheckCatalog(models, protocol.HarnessClaudeCode, "magpie", "deepseek/v4"); !found || !mm.OK() {
		t.Fatalf("DeepSeek on Claude Code: found=%v reason=%q, want ok", found, mm.Reason)
	}
	if _, found, _ := CheckCatalog(models, protocol.HarnessClaudeCode, "magpie", "codex/gpt-6.3-astra"); found {
		t.Fatal("a model the catalog doesn't list must report found=false")
	}
}

// TON-148: a custom relay's models (team-relay) carry efforts and context from their
// model family, whatever prefix the relay uses, so the picker shows the slider and the context.
func TestBYOKModelEntryUsesModelFamily(t *testing.T) {
	cfg := protocol.ProviderConfig{ID: "p-team-relay", Name: "team-relay", Kind: "custom", Enabled: true}
	for _, tc := range []struct {
		mid     string
		ctx     int
		efforts int
	}{
		{"gpt-6.3-astra", 1_050_000, 4},
		{"team-relay/gemini-4-neon", 1_050_000, 3},
		{"openai/gpt-6.2-sol@272k", 1_050_000, 4},
		{"claude-opus-5-5", 1_000_000, 5},
		{"some-house-model", 200_000, 3},
	} {
		e := BYOKModelEntry(cfg, tc.mid)
		if e.ContextWindow != tc.ctx || len(e.Efforts) != tc.efforts {
			t.Errorf("%s: context=%d efforts=%v, want %d / %d levels", tc.mid, e.ContextWindow, e.Efforts, tc.ctx, tc.efforts)
		}
		if len(e.Harnesses) == 0 || e.RouteID != cfg.ID || e.ProviderModelID != tc.mid {
			t.Errorf("%s: harnesses=%v route=%s pmid=%s", tc.mid, e.Harnesses, e.RouteID, e.ProviderModelID)
		}
	}
	// A known model reads by its family name; an unknown or sized one keeps its id.
	if n := BYOKModelEntry(cfg, "claude-opus-5-5").Name; n != "Claude Opus 5.5" {
		t.Errorf("claude-opus-5-5 name = %q, want Claude Opus 5.5", n)
	}
	if n := BYOKModelEntry(cfg, "some-house-model").Name; n != "some-house-model" {
		t.Errorf("unknown model name = %q", n)
	}
	if n := BYOKModelEntry(cfg, "openai/gpt-6.2-sol@272k").Name; n != "openai/gpt-6.2-sol@272k" {
		t.Errorf("sized model name = %q", n)
	}
	// Harnesses follow the kind: an OpenAI key never runs on Claude Code's Anthropic wire.
	if h := BYOKModelEntry(protocol.ProviderConfig{ID: "o", Kind: "openai"}, "gpt-6.3-astra").Harnesses; containsHarness(h, protocol.HarnessClaudeCode) {
		t.Fatalf("openai BYOK harnesses = %v, must not include claude-code", h)
	}
}
