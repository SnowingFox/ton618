package provider

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DiscoveryResult contains models, live quota snapshots, and diagnostic metadata
// discovered from a single provider source (Magpie, Claude CLI, Codex CLI, OpenCode, BYOK).
type DiscoveryResult struct {
	Provider protocol.DiscoveredProvider
	Models   []protocol.ModelCatalogEntry
	Quotas   []protocol.QuotaStatus
	Meta     map[string]any
}

// Source is a pluggable model & subscription quota discovery plugin.
type Source interface {
	ID() string
	Discover(ctx context.Context, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error)
}

// CacheInvalidator is an optional interface implemented by Sources that cache
// upstream responses in memory (e.g. OfficialSource, MagpieSource).
type CacheInvalidator interface {
	InvalidateCache()
}

// NormalizeProviderKey canonicalizes discovered provider identifiers and aliases
// (e.g. "subscription:codex", "codex-cli", "openai", "chatgpt" -> "codex").
func NormalizeProviderKey(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	key = strings.TrimPrefix(key, "subscription:")
	key = strings.TrimPrefix(key, "discovered:")
	switch key {
	case "claude", "claude-code", "anthropic":
		return "claude"
	case "codex", "codex-cli", "openai", "chatgpt":
		return "codex"
	case "magpie", "magpie-gateway":
		return "magpie"
	case "opencode", "open-code":
		return "opencode"
	case "official":
		return OfficialRouteID
	default:
		return key
	}
}

// DiscoveredProviderMeta returns display metadata for a canonical discovered provider key.
func DiscoveredProviderMeta(raw string) (name, kind string, routeKind protocol.ModelRouteKind, source string) {
	key := NormalizeProviderKey(raw)
	switch key {
	case "magpie":
		return "Magpie Gateway", "magpie", protocol.RouteKindMagpie, "magpie"
	case "claude":
		return "Claude Code", "anthropic", protocol.RouteKindSubscription, "cli"
	case "codex":
		return "OpenAI Codex", "openai", protocol.RouteKindSubscription, "cli"
	case "opencode":
		return "OpenCode", "opencode", protocol.RouteKindBuiltin, "cli"
	case OfficialRouteID:
		return "galaxia Official", "official", protocol.RouteKindOfficial, "official"
	default:
		if key == "" {
			return "Provider", "custom", protocol.RouteKindSubscription, "cli"
		}
		title := strings.ToUpper(key[:1]) + key[1:]
		return title, key, protocol.RouteKindSubscription, "cli"
	}
}

// SignedOutSubscriptionReason is the UnavailableReason of a subscription whose CLI is installed
// but signed out on the probed computer (CodexSource / ClaudeSource also set SignedOut).
func SignedOutSubscriptionReason(label string) string {
	return label + " is signed out on this computer"
}
