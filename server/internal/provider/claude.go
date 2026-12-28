package provider

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// ClaudeSource probes the local/edge Claude Code CLI auth status and publishes the built-in Claude model catalog.
type ClaudeSource struct{}

func NewClaudeSource() *ClaudeSource {
	return &ClaudeSource{}
}

func (c *ClaudeSource) ID() string {
	return "claude"
}

func (c *ClaudeSource) Discover(ctx context.Context, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error) {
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
			Command: "command -v claude",
			Shell:   true,
			Timeout: 4 * time.Second,
		})
		if whichErr == nil && whichRes != nil && whichRes.ExitCode == 0 && strings.TrimSpace(whichRes.Stdout) != "" {
			meta["binaryPath"] = strings.TrimSpace(strings.Split(whichRes.Stdout, "\n")[0])

			if verRes, verErr := tgt.ExecOnce(ctx, target.ExecRequest{
				Command: "claude",
				Args:    []string{"--version"},
				Timeout: 5 * time.Second,
			}); verErr == nil && verRes != nil {
				meta["version"] = strings.TrimSpace(verRes.Stdout)
			}

			authRes, authErr := tgt.ExecOnce(ctx, target.ExecRequest{
				Command: "claude",
				Args:    []string{"auth", "status", "--json"},
				Timeout: 6 * time.Second,
			})
			if authErr == nil && authRes != nil {
				authState, planTier = target.ParseClaudeAuthStatus(authRes.Stdout, authRes.Stderr)
			} else {
				authState = protocol.AuthStateUnknown
			}
		}
	}

	available := authState == protocol.AuthStateSubscription || authState == protocol.AuthStateAPIKey
	routeKind := protocol.RouteKindSubscription
	routeLabel := "Claude Subscription"
	if authState == protocol.AuthStateAPIKey {
		routeKind = protocol.RouteKindBYOK
		routeLabel = "Anthropic API Key"
	}

	models := BuiltinClaudeModels(routeKind, routeLabel)
	if authState == protocol.AuthStateSignedOut {
		// The CLI is installed but signed out: its subscription can't run here. The API server
		// drops these entries unless the user signed in on the web (SignedOutSubscriptionReason).
		for i := range models {
			models[i].Unavailable = true
			models[i].UnavailableReason = SignedOutSubscriptionReason("Claude")
			models[i].Connect = "claude"
			models[i].SignedOut = true
		}
	}
	modelKeys := make([]string, 0, len(models))
	for _, m := range models {
		modelKeys = append(modelKeys, m.Key)
	}

	quotas := []protocol.QuotaStatus{
		{
			ID:           "cli:claude:" + targetID,
			TargetID:     targetID,
			NodeID:       nodeID,
			Provider:     "claude",
			Source:       protocol.QuotaSourceCLI,
			AuthState:    authState,
			PlanTier:     planTier,
			AccountLabel: "claude-code",
			Windows:      []protocol.QuotaWindow{},
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		},
	}

	return &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         "claude",
			Name:       "Claude Code",
			Kind:       "anthropic",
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

// BuiltinClaudeModels returns the canonical Claude model catalog supported by Claude Code.
func BuiltinClaudeModels(routeKind protocol.ModelRouteKind, routeLabel string) []protocol.ModelCatalogEntry {
	if routeKind == "" {
		routeKind = protocol.RouteKindSubscription
	}
	if routeLabel == "" {
		routeLabel = "Claude Subscription"
	}
	levels := []protocol.EffortLevel{
		protocol.EffortLow,
		protocol.EffortMedium,
		protocol.EffortHigh,
		protocol.EffortXHigh,
		protocol.EffortMax,
	}
	harnesses := []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode}
	max128k := 128000
	max64k := 64000

	return []protocol.ModelCatalogEntry{
		{
			ID:              "claude:claude-opus-5-5",
			Key:             "claude-opus-5-5",
			Name:            "Claude Opus 5.5",
			Provider:        "anthropic",
			Maker:           "anthropic",
			RouteID:         "subscription:claude",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         levels,
			Featured:        true,
			ProviderModelID: "claude-opus-5-5",
		},
		{
			ID:              "claude:claude-sonnet-5-5",
			Key:             "claude-sonnet-5-5",
			Name:            "Claude Sonnet 5.5",
			Provider:        "anthropic",
			Maker:           "anthropic",
			RouteID:         "subscription:claude",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         levels,
			Featured:        true,
			ProviderModelID: "claude-sonnet-5-5",
		},
		{
			ID:              "claude:claude-haiku-5-5",
			Key:             "claude-haiku-5-5",
			Name:            "Claude Haiku 5.5",
			Provider:        "anthropic",
			Maker:           "anthropic",
			RouteID:         "subscription:claude",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max64k,
			Efforts:         []protocol.EffortLevel{protocol.EffortLow, protocol.EffortMedium, protocol.EffortHigh},
			ProviderModelID: "claude-haiku-5-5",
		},
		{
			ID:              "claude:claude-fable-5-2",
			Key:             "claude-fable-5-2",
			Name:            "Claude Fable 5.2",
			Provider:        "anthropic",
			Maker:           "anthropic",
			RouteID:         "subscription:claude",
			RouteKind:       routeKind,
			RouteLabel:      routeLabel,
			Harnesses:       harnesses,
			ContextWindow:   1000000,
			MaxOutputTokens: &max128k,
			Efforts:         levels,
			ProviderModelID: "claude-fable-5-2",
		},
	}
}
