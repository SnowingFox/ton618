package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

const sampleMagpieModelsJSON = `{
  "object": "list",
  "data": [
    {
      "id": "auto/claude-opus-5-5",
      "display_name": "Claude Opus 5.5",
      "magpie_label": "Claude Opus 5.5 · routing group",
      "owned_by": "anthropic",
      "context_length": 1000000,
      "max_output_tokens": 128000,
      "reasoning": true,
      "reasoning_levels": ["low", "medium", "high", "xhigh", "max"],
      "tool_call": true,
      "pricing": {
        "prompt": "0.000004",
        "completion": "0.00002",
        "input_cache_read": "0.0000002",
        "input_cache_write": "0.000005"
      }
    },
    {
      "id": "auto/gpt-6.2-sol",
      "display_name": "GPT-6.2 Sol",
      "magpie_label": "GPT-6.2 Sol · routing group",
      "owned_by": "codex",
      "context_length": 1000000,
      "max_output_tokens": 128000,
      "reasoning": true,
      "reasoning_levels": ["low", "medium", "high", "xhigh", "max", "ultra"],
      "service_tiers": [{"id": "priority", "name": "Fast"}],
      "tool_call": true
    }
  ]
}`

const sampleMagpieQuotasJSON = `{
  "codex/alice@example.com": {
    "at": "2026-12-09T14:00:00Z",
    "quota": {
      "provider": "codex",
      "plan": "plus",
      "user": "alice@example.com",
      "accessToken": "sk-super-secret-do-not-expose",
      "balance": "73674.1 credits",
      "readAt": "2026-12-09T14:00:00Z",
      "windows": [
        {
          "name": "5 hours",
          "used": 40,
          "resetsAt": "2026-12-09T16:30:00Z",
          "resetSecs": 8349
        },
        {
          "name": "7 days",
          "used": 25,
          "resetsAt": "2026-12-14T14:00:00Z",
          "resetSecs": 403321
        }
      ]
    }
  },
  "cursor/bob@corp.example": {
    "at": "2026-12-09T14:05:00Z",
    "quota": {
      "provider": "cursor",
      "name": "Cursor",
      "plan": "Enterprise",
      "user": "bob@corp.example",
      "readAt": "2026-12-09T14:05:00Z",
      "windows": [
        {
          "name": "Enterprise",
          "used": 42.18,
          "resetsAt": "2027-01-01T00:00:00Z",
          "display": "$1,054.49 / $2,500.00",
          "amount": 1054.49,
          "limit": 2500,
          "unit": "USD",
          "aside": true
        }
      ]
    }
  },
  "openrouter/balance 19322c5b9f94f680": {
    "at": "2026-12-09T10:00:00Z",
    "quota": {
      "provider": "openrouter",
      "name": "openrouter",
      "balance": "$3.64",
      "windows": [],
      "readAt": "2026-12-09T10:00:00Z"
    }
  }
}`

func TestParseMagpieModelsJSON(t *testing.T) {
	models, err := provider.ParseMagpieModelsJSON([]byte(sampleMagpieModelsJSON), "http://127.0.0.1:3425")
	if err != nil {
		t.Fatalf("ParseMagpieModelsJSON failed: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(models))
	}

	opus := models[0]
	if opus.Key != "auto/claude-opus-5-5" || opus.Name != "Claude Opus 5.5" || opus.RouteKind != protocol.RouteKindMagpie {
		t.Fatalf("unexpected opus entry: %+v", opus)
	}
	if opus.ContextWindow != 1000000 || opus.MaxOutputTokens == nil || *opus.MaxOutputTokens != 128000 || len(opus.Efforts) != 5 {
		t.Fatalf("unexpected opus specs: %+v", opus)
	}
	if opus.Pricing == nil || opus.Pricing.InputPer1M == nil || *opus.Pricing.InputPer1M != 4 || *opus.Pricing.OutputPer1M != 20 {
		t.Fatalf("unexpected opus per-1M pricing: %+v", opus.Pricing)
	}

	sol := models[1]
	if sol.Key != "auto/gpt-6.2-sol" || sol.Provider != "openai" || !sol.SupportsFast || len(sol.Efforts) != 5 {
		t.Fatalf("unexpected sol entry: %+v", sol)
	}
	hasClaude, hasCodex := false, false
	for _, h := range sol.Harnesses {
		if h == protocol.HarnessClaudeCode {
			hasClaude = true
		}
		if h == protocol.HarnessCodex {
			hasCodex = true
		}
	}
	if !hasClaude || !hasCodex {
		t.Fatalf("expected Magpie/Official GPT model to support claude-code and codex, got %+v", sol.Harnesses)
	}
}

func TestParseMagpieQuotasJSONRedactsSecrets(t *testing.T) {
	quotas, err := provider.ParseMagpieQuotasJSON([]byte(sampleMagpieQuotasJSON), "local-target", "local-node")
	if err != nil {
		t.Fatalf("ParseMagpieQuotasJSON failed: %v", err)
	}
	if len(quotas) != 3 {
		t.Fatalf("expected 3 quotas, got %d", len(quotas))
	}

	serialized, _ := json.Marshal(quotas)
	jsonStr := string(serialized)
	for _, secret := range []string{"sk-super-secret", "alice@example.com", "bob@corp.example", "19322c5b9f94f680"} {
		if strings.Contains(jsonStr, secret) {
			t.Fatalf("quota JSON leaked sensitive string %q: %s", secret, jsonStr)
		}
	}

	byProvider := make(map[string]protocol.QuotaStatus, len(quotas))
	for _, q := range quotas {
		byProvider[q.Provider] = q
	}

	codex := byProvider["codex"]
	if codex.PlanTier != "plus" || codex.Balance != "73674.1 credits" || len(codex.Windows) != 2 {
		t.Fatalf("unexpected codex quota: %+v", codex)
	}
	if codex.Windows[0].ID != "5h" || codex.Windows[0].UsedPercent != 40 || codex.Windows[0].LeftPercent != 60 || codex.Windows[0].ResetsAt == "" {
		t.Fatalf("unexpected codex 5h window: %+v", codex.Windows[0])
	}
	if codex.Windows[1].ID != "7d" || codex.Windows[1].UsedPercent != 25 || codex.Windows[1].LeftPercent != 75 {
		t.Fatalf("unexpected codex 7d window: %+v", codex.Windows[1])
	}
	if codex.AccountLabel != "a***@example.com" {
		t.Fatalf("expected redacted email label, got %q", codex.AccountLabel)
	}

	cursor := byProvider["cursor"]
	if cursor.PlanTier != "Enterprise" || len(cursor.Windows) != 1 || cursor.Windows[0].Status != "$1,054.49 / $2,500.00" {
		t.Fatalf("unexpected cursor quota: %+v", cursor)
	}

	openrouter := byProvider["openrouter"]
	if openrouter.Balance != "$3.64" || openrouter.AccountLabel != "balance" || openrouter.AuthState != protocol.AuthStateAPIKey {
		t.Fatalf("unexpected openrouter quota: %+v", openrouter)
	}
}

type stubBYOKLister struct {
	configs []protocol.ProviderConfig
}

func (s stubBYOKLister) ListProviderConfigs(context.Context, string) ([]protocol.ProviderConfig, error) {
	return s.configs, nil
}

type stubQuotaStore struct {
	saved []protocol.QuotaStatus
}

func (s *stubQuotaStore) UpsertQuota(_ context.Context, q protocol.QuotaStatus) (protocol.QuotaStatus, error) {
	s.saved = append(s.saved, q)
	return q, nil
}

func TestMagpieSourceAndAggregatorEndToEnd(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleMagpieModelsJSON))
	}))
	defer gw.Close()

	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	gwAddr := strings.TrimPrefix(gw.URL, "http://")
	if err := os.WriteFile(filepath.Join(magpieDir, "gateway.json"), []byte(`{"addr":"`+gwAddr+`","version":"0.1.5475","serves":"app"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(magpieDir, "quotas.json"), []byte(sampleMagpieQuotasJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	rt := node.NewEmbeddedLocalNode("local-node", "default", "/tmp/galaxia-ssh-test", filepath.Join(home, "wt"))
	rt.SetHomeDirOverride(home)

	byok := provider.NewBYOKSource(stubBYOKLister{
		configs: []protocol.ProviderConfig{
			{
				ID:          "prov-or-1",
				WorkspaceID: "default",
				Kind:        "openrouter",
				RouteKind:   protocol.RouteKindBYOK,
				Name:        "OpenRouter",
				BaseURL:     "https://openrouter.ai/api/v1",
				HasAPIKey:   true,
				Models:      []string{"anthropic/claude-sonnet-4", "openai/gpt-5"},
				Enabled:     true,
			},
		},
	}, "default")

	quotaStore := &stubQuotaStore{}
	agg := provider.NewAggregator(
		"default",
		quotaStore,
		provider.NewMagpieSource(""),
		byok,
	)

	res := agg.DiscoverAll(context.Background(), rt, "local-target")
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected aggregator errors: %v", res.Errors)
	}
	if len(res.Providers) != 2 {
		t.Fatalf("expected 2 discovered providers, got %d", len(res.Providers))
	}
	if len(res.Models) != 4 {
		t.Fatalf("expected 4 merged models, got %d: %+v", len(res.Models), res.Models)
	}
	if res.Models[0].RouteKind != protocol.RouteKindMagpie || res.Models[3].RouteKind != protocol.RouteKindBYOK {
		t.Fatalf("unexpected route ordering: %+v", res.Models)
	}
	if len(res.Quotas) != 3 || len(quotaStore.saved) != 3 {
		t.Fatalf("expected 3 persisted quotas, got res=%d saved=%d", len(res.Quotas), len(quotaStore.saved))
	}
}

func TestDiscoverAllFilteredAndMagpieRefresh(t *testing.T) {
	version := 1
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if version == 1 {
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/model-v1","display_name":"Model V1","owned_by":"anthropic"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/model-v1","display_name":"Model V1","owned_by":"anthropic"},{"id":"auto/model-v2","display_name":"Model V2","owned_by":"openai"}]}`))
	}))
	defer gw.Close()

	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(magpieDir, "quotas.json"), []byte(sampleMagpieQuotasJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	rt := node.NewEmbeddedLocalNode("local-node", "default", "/tmp/galaxia-ssh-test", filepath.Join(home, "wt"))
	rt.SetHomeDirOverride(home)

	magpieSrc := provider.NewMagpieSource(gw.URL + "/v1")
	agg := provider.NewAggregator("default", nil, magpieSrc)

	// 1. Live refresh picks up updated models from /v1/models (even when URLOverride has /v1 suffix).
	res1, err := agg.RefreshSource(context.Background(), "magpie", rt, "local-target")
	if err != nil || len(res1.Models) != 1 {
		t.Fatalf("expected 1 model initially, err=%v res=%+v", err, res1)
	}
	version = 2
	res2, err := magpieSrc.Refresh(context.Background(), rt, "local-target")
	if err != nil || len(res2.Models) != 2 {
		t.Fatalf("expected 2 models after refresh, err=%v res=%+v", err, res2)
	}

	// 2. Disabling codex keeps Magpie models & cursor/openrouter quotas while filtering out codex quota.
	filtered := agg.DiscoverAllFiltered(context.Background(), rt, "local-target", map[string]bool{"codex": true})
	if len(filtered.Models) != 2 {
		t.Fatalf("expected 2 magpie models when only codex disabled, got %d", len(filtered.Models))
	}
	for _, q := range filtered.Quotas {
		if q.Provider == "codex" {
			t.Fatalf("expected codex quota filtered when codex disabled, got %+v", q)
		}
	}

	// 3. Disabling magpie skips MagpieSource completely and marks provider disconnected.
	disabledMagpie := agg.DiscoverAllFiltered(context.Background(), rt, "local-target", map[string]bool{"magpie": true})
	if len(disabledMagpie.Models) != 0 || len(disabledMagpie.Quotas) != 0 {
		t.Fatalf("expected 0 models and 0 quotas when magpie disabled, got models=%d quotas=%d", len(disabledMagpie.Models), len(disabledMagpie.Quotas))
	}
	if len(disabledMagpie.Providers) != 1 || disabledMagpie.Providers[0].Available {
		t.Fatalf("expected unavailable disconnected magpie provider, got %+v", disabledMagpie.Providers)
	}
	if disc, _ := disabledMagpie.Providers[0].Details["disconnected"].(bool); !disc {
		t.Fatalf("expected details.disconnected=true, got %+v", disabledMagpie.Providers[0].Details)
	}
}
