package provider

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ProviderConfigLister loads enabled BYOK provider configs for a workspace (satisfied by *db.DB).
type ProviderConfigLister interface {
	ListProviderConfigs(ctx context.Context, workspaceID string) ([]protocol.ProviderConfig, error)
}

// BYOKSource converts persisted DB provider_configs (OpenRouter, Anthropic, OpenAI,
// Custom OpenAI-compatible endpoints) into routable ModelCatalogEntry rows.
type BYOKSource struct {
	lister      ProviderConfigLister
	workspaceID string
}

func NewBYOKSource(lister ProviderConfigLister, workspaceID string) *BYOKSource {
	if workspaceID == "" {
		workspaceID = "default"
	}
	return &BYOKSource{
		lister:      lister,
		workspaceID: workspaceID,
	}
}

func (b *BYOKSource) ID() string {
	return "byok"
}

func (b *BYOKSource) Discover(ctx context.Context, _ node.NodeRuntime, _ string) (*DiscoveryResult, error) {
	if b.lister == nil {
		return &DiscoveryResult{
			Provider: protocol.DiscoveredProvider{
				ID:        "byok",
				Name:      "BYOK Providers",
				Kind:      "custom",
				RouteKind: protocol.RouteKindBYOK,
				Source:    "db",
				Available: false,
			},
		}, nil
	}

	configs, err := b.lister.ListProviderConfigs(ctx, b.workspaceID)
	if err != nil {
		return nil, err
	}

	models := make([]protocol.ModelCatalogEntry, 0)
	modelKeys := make([]string, 0)
	enabledCount := 0

	for _, cfg := range configs {
		if !cfg.Enabled || cfg.Discovered {
			continue
		}
		enabledCount++

		routeKind := cfg.RouteKind
		if routeKind == "" {
			routeKind = protocol.RouteKindBYOK
		}
		harnesses := harnessesForBYOKKind(cfg.Kind)
		seen := make(map[string]bool)

		for _, mid := range cfg.Models {
			mid = strings.TrimSpace(mid)
			if mid == "" || seen[mid] {
				continue
			}
			seen[mid] = true
			modelKeys = append(modelKeys, mid)

			models = append(models, protocol.ModelCatalogEntry{
				ID:              "byok:" + cfg.ID + ":" + mid,
				Key:             mid,
				Name:            mid,
				Provider:        cfg.Kind,
				RouteID:         cfg.ID,
				RouteKind:       routeKind,
				RouteLabel:      cfg.Name,
				Harnesses:       harnesses,
				ContextWindow:   200000,
				Efforts:         []protocol.EffortLevel{protocol.EffortLow, protocol.EffortMedium, protocol.EffortHigh},
				Badge:           "BYOK",
				ProviderModelID: mid,
			})
		}
	}

	return &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         "byok",
			Name:       "BYOK Providers",
			Kind:       "custom",
			RouteKind:  protocol.RouteKindBYOK,
			Source:     "db",
			Available:  enabledCount > 0,
			Configured: enabledCount > 0,
			Models:     modelKeys,
			Details:    map[string]any{"configuredProviders": enabledCount},
		},
		Models: models,
		Quotas: []protocol.QuotaStatus{},
		Meta:   map[string]any{"configuredProviders": enabledCount},
	}, nil
}

func harnessesForBYOKKind(kind string) []protocol.HarnessID {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "anthropic":
		return []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode}
	case "openai":
		return []protocol.HarnessID{protocol.HarnessCodex, protocol.HarnessOpenCode}
	default:
		return []protocol.HarnessID{protocol.HarnessOpenCode, protocol.HarnessCodex, protocol.HarnessClaudeCode}
	}
}
