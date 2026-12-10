package provider

import (
	"context"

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
