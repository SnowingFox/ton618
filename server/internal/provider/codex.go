package provider

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// CodexSource probes the local/edge Codex CLI login status and publishes the built-in Codex model catalog.
type CodexSource struct{}

func NewCodexSource() *CodexSource {
	return &CodexSource{}
}

func (c *CodexSource) ID() string {
	return "codex"
}

func (c *CodexSource) Discover(ctx context.Context, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	meta := map[string]any{}
	nodeID := ""
	if rt != nil {
		nodeID = rt.Info().ID
	}

	authState := protocol.AuthStateMissing
	planTier := ""

	tgt, err := rt.Target(protocol.ExecutionTarget{
		ID:   targetID,
		Kind: protocol.TargetKindLocal,
	})
	if err == nil {
		whichRes, whichErr := tgt.ExecOnce(ctx, target.ExecRequest{
			Command: "command -v codex",
			Shell:   true,
			Timeout: 4 * time.Second,
		})
		if whichErr == nil && whichRes != nil && whichRes.ExitCode == 0 && strings.TrimSpace(whichRes.Stdout) != "" {
			meta["binaryPath"] = strings.TrimSpace(strings.Split(whichRes.Stdout, "\n")[0])

			if verRes, verErr := tgt.ExecOnce(ctx, target.ExecRequest{
				Command: "codex",
				Args:    []string{"--version"},
				Timeout: 5 * time.Second,
			}); verErr == nil && verRes != nil {
				meta["version"] = strings.TrimSpace(verRes.Stdout)
			}

			authRes, authErr := tgt.ExecOnce(ctx, target.ExecRequest{
				Command: "codex",
				Args:    []string{"login", "status"},
				Timeout: 6 * time.Second,
			})
			if authErr == nil && authRes != nil {
				authState, planTier = target.ParseCodexLoginStatus(authRes.Stdout, authRes.Stderr)
			} else {
				authState = protocol.AuthStateUnknown
			}
		}
	}

	available := authState == protocol.AuthStateSubscription || authState == protocol.AuthStateAPIKey
	routeKind := protocol.RouteKindSubscription
	routeLabel := "Codex Subscription"
	if authState == protocol.AuthStateAPIKey {
		routeKind = protocol.RouteKindBYOK
		routeLabel = "OpenAI API Key"
	}

	models := BuiltinCodexModels(routeKind, routeLabel)
	if authState == protocol.AuthStateSignedOut {
		// The CLI is installed but signed out: its subscription can't run here. The API server
		// drops these entries unless the user signed in on the web (SignedOutSubscriptionReason).
		for i := range models {
			models[i].Unavailable = true
			models[i].UnavailableReason = SignedOutSubscriptionReason("Codex")
			models[i].Connect = "codex"
			models[i].SignedOut = true
		}
	}
	modelKeys := make([]string, 0, len(models))
	for _, m := range models {
		modelKeys = append(modelKeys, m.Key)
	}

	quotas := []protocol.QuotaStatus{
		{
			ID:           "cli:codex:" + targetID,
			TargetID:     targetID,
			NodeID:       nodeID,
			Provider:     "codex",
			Source:       protocol.QuotaSourceCLI,
			AuthState:    authState,
			PlanTier:     planTier,
			AccountLabel: "codex-cli",
			Windows:      []protocol.QuotaWindow{},
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		},
	}

	return &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         "codex",
			Name:       "OpenAI Codex",
			Kind:       "openai",
			RouteKind:  routeKind,
			Source:     "cli",
			Available:  available,
			Configured: available,
			PlanTier:   planTier,
			Models:     modelKeys,
			Details:    meta,
		},
		Models: models,
		Quotas: quotas,
		Meta:   meta,
	}, nil
}

// BuiltinCodexModels returns the canonical OpenAI Codex model catalog.
func BuiltinCodexModels(routeKind protocol.ModelRouteKind, routeLabel string) []protocol.ModelCatalogEntry {
	if routeKind == "" {
		routeKind = protocol.RouteKindSubscription
	}
	if routeLabel == "" {
		routeLabel = "Codex Subscription"
	}
	allLevels := []protocol.EffortLevel{
		protocol.EffortLow,
		protocol.EffortMedium,
		protocol.EffortHigh,
		protocol.EffortXHigh,
		protocol.EffortMax,
	}
	standardLevels := []protocol.EffortLevel{
		protocol.EffortLow,
		protocol.EffortMedium,
		protocol.EffortHigh,
		protocol.EffortXHigh,
	}
	harnesses := []protocol.HarnessID{protocol.HarnessCodex, protocol.HarnessOpenCode}
	max128k := 128000
	max64k := 64000

	return []protocol.ModelCatalogEntry{
		{
			ID:              "codex:gpt-6.3-astra",
			Key:             "gpt-6.3-astra",
			Name:            "GPT-6.3 Astra",
			Provider:        "openai",
			Maker:           "openai",
			RouteID:         "subscription:codex",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         allLevels,
			SupportsFast:    true,
			Featured:        true,
			ProviderModelID: "gpt-6.3-astra",
		},
		{
			ID:              "codex:gpt-6.2-astra",
			Key:             "gpt-6.2-astra",
			Name:            "GPT-6.2 Astra",
			Provider:        "openai",
			Maker:           "openai",
			RouteID:         "subscription:codex",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         allLevels,
			SupportsFast:    true,
			Featured:        true,
			ProviderModelID: "gpt-6.2-astra",
		},
		{
			ID:              "codex:gpt-6-astra",
			Key:             "gpt-6-astra",
			Name:            "GPT-6 Astra",
			Provider:        "openai",
			Maker:           "openai",
			RouteID:         "subscription:codex",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         allLevels,
			SupportsFast:    true,
			ProviderModelID: "gpt-6-astra",
		},
		{
			ID:              "codex:gpt-6.2-sol",
			Key:             "gpt-6.2-sol",
			Name:            "GPT-6.2 Sol",
			Provider:        "openai",
			Maker:           "openai",
			RouteID:         "subscription:codex",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         allLevels,
			SupportsFast:    true,
			Featured:        true,
			ProviderModelID: "gpt-6.2-sol",
		},
		{
			ID:              "codex:gpt-6.1-sol",
			Key:             "gpt-6.1-sol",
			Name:            "GPT-6.1 Sol",
			Provider:        "openai",
			Maker:           "openai",
			RouteID:         "subscription:codex",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         standardLevels,
			ProviderModelID: "gpt-6.1-sol",
		},
		{
			ID:              "codex:gpt-6-luna",
			Key:             "gpt-6-luna",
			Name:            "GPT-6 Luna",
			Provider:        "openai",
			Maker:           "openai",
			RouteID:         "subscription:codex",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   400000,
			MaxOutputTokens: &max64k,
			Efforts:         standardLevels,
			ProviderModelID: "gpt-6-luna",
		},
	}
}
