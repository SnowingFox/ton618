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

	return BYOKDiscovery(configs), nil
}

// BYOKDiscovery builds the rows and rollup from the same authorized set.
func BYOKDiscovery(configs []protocol.ProviderConfig) *DiscoveryResult {
	models := make([]protocol.ModelCatalogEntry, 0)
	modelKeys := make([]string, 0)
	enabledCount := 0

	for _, cfg := range configs {
		if !cfg.Enabled || cfg.Discovered {
			continue
		}
		enabledCount++

		seen := make(map[string]bool)

		for _, mid := range cfg.Models {
			mid = strings.TrimSpace(mid)
			if mid == "" || seen[mid] {
				continue
			}
			seen[mid] = true
			modelKeys = append(modelKeys, mid)

			models = append(models, BYOKModelEntry(cfg, mid))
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
	}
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

// BYOKModelEntry is the one catalog row for model mid on a saved provider (BYOK, custom
// OpenAI-compatible relays such as a team gateway) (TON-148). Both the aggregator's
// BYOK source and the per-caller catalog use it, so a relay model always carries its reasoning
// efforts and context window: from the Official catalog by model family ("gpt-6.3-astra",
// "openai/gpt-6.3-astra", "team-relay/gemini-4-neon" all match), else low/medium/high and 200K.
// Harnesses follow the provider kind.
func BYOKModelEntry(cfg protocol.ProviderConfig, mid string) protocol.ModelCatalogEntry {
	routeKind := cfg.RouteKind
	if routeKind == "" {
		routeKind = protocol.RouteKindBYOK
	}
	e := protocol.ModelCatalogEntry{
		ID:              "byok:" + cfg.ID + ":" + mid,
		Key:             mid,
		Name:            mid,
		Provider:        cfg.Kind,
		RouteID:         cfg.ID,
		RouteKind:       routeKind,
		RouteLabel:      cfg.Name,
		RouteScope:      cfg.Scope,
		Harnesses:       harnessesForBYOKKind(cfg.Kind),
		ContextWindow:   200000,
		Efforts:         []protocol.EffortLevel{protocol.EffortLow, protocol.EffortMedium, protocol.EffortHigh},
		Badge:           "BYOK",
		ProviderModelID: mid,
	}
	if fam, ok := LookupModelFamily(mid); ok {
		if fam.ContextWindow > 0 {
			e.ContextWindow = fam.ContextWindow
		}
		if fam.MaxOutput > 0 {
			v := fam.MaxOutput
			e.MaxOutputTokens = &v
		}
		if len(fam.Efforts) > 0 {
			e.Efforts = append([]protocol.EffortLevel(nil), fam.Efforts...)
		}
		e.SupportsFast = fam.SupportsFast
		if fam.Maker != "" {
			e.Maker = fam.Maker
		}
		// A known model reads by its name ("Claude Opus 5.5"), like the same model on any other
		// route; the provider's own id stays in Key / ProviderModelID. An exact id with a context
		// suffix ("@272k") keeps the raw id so two sizes stay distinguishable.
		if n := strings.TrimSpace(fam.Name); n != "" && !strings.Contains(mid, "@") {
			e.Name = n
		}
	}
	fillModelMaker(&e)
	return e
}

// LookupModelFamily finds the Official catalog model a provider's model id names, ignoring any
// provider prefix and an "@<context>" suffix: "gpt-6.3-astra", "openai/gpt-6.3-astra" and
// "team-relay/gpt-6.3-astra@272k" all resolve to openai/gpt-6.3-astra.
func LookupModelFamily(mid string) (OfficialCatalogModel, bool) {
	id := strings.ToLower(strings.TrimSpace(mid))
	id = strings.SplitN(id, "@", 2)[0]
	id = strings.TrimSuffix(strings.TrimSuffix(id, "[1m]"), "-latest")
	if m, ok := LookupKnownModel(id); ok {
		return m, true
	}
	base := id
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if base == "" {
		return OfficialCatalogModel{}, false
	}
	for _, m := range knownModels {
		if strings.HasSuffix(m.ID, "/"+base) {
			return m, true
		}
	}
	return OfficialCatalogModel{}, false
}
