package provider

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// OpenCodeSource probes the local/edge OpenCode CLI version and detects ACP vs `run` transport support.
type OpenCodeSource struct{}

func NewOpenCodeSource() *OpenCodeSource {
	return &OpenCodeSource{}
}

func (o *OpenCodeSource) ID() string {
	return "opencode"
}

func (o *OpenCodeSource) Discover(ctx context.Context, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error) {
	meta := map[string]any{
		"transport": "run",
	}
	installed := false

	tgt, err := rt.Target(protocol.ExecutionTarget{
		ID:   targetID,
		Kind: protocol.TargetKindLocal,
	})
	if err == nil {
		whichRes, whichErr := tgt.ExecOnce(ctx, target.ExecRequest{
			Command: "command -v opencode",
			Shell:   true,
			Timeout: 4 * time.Second,
		})
		if whichErr == nil && whichRes != nil && whichRes.ExitCode == 0 && strings.TrimSpace(whichRes.Stdout) != "" {
			installed = true
			meta["installed"] = true
			meta["binaryPath"] = strings.TrimSpace(strings.Split(whichRes.Stdout, "\n")[0])

			if verRes, verErr := tgt.ExecOnce(ctx, target.ExecRequest{
				Command: "opencode",
				Args:    []string{"--version"},
				Timeout: 5 * time.Second,
			}); verErr == nil && verRes != nil {
				ver := strings.TrimSpace(verRes.Stdout)
				if ver == "" {
					ver = strings.TrimSpace(verRes.Stderr)
				}
				meta["version"] = ver
			}

			if acpRes, acpErr := tgt.ExecOnce(ctx, target.ExecRequest{
				Command: "opencode",
				Args:    []string{"acp", "--help"},
				Timeout: 5 * time.Second,
			}); acpErr == nil && acpRes != nil && acpRes.ExitCode == 0 {
				meta["transport"] = "acp"
				meta["supportsACP"] = true
			} else {
				meta["supportsACP"] = false
			}
		} else {
			meta["installed"] = false
		}
	}

	quotas := []protocol.QuotaStatus{}
	if installed {
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		nodeID := ""
		if rt != nil {
			nodeID = rt.Info().ID
		}
		quotas = append(quotas, protocol.QuotaStatus{
			ID:           "cli:opencode:" + targetID,
			TargetID:     targetID,
			NodeID:       nodeID,
			Provider:     "opencode",
			Source:       protocol.QuotaSourceCLI,
			AuthState:    protocol.AuthStateSubscription,
			AccountLabel: "opencode",
			Windows:      []protocol.QuotaWindow{},
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		})
	}

	return &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         "opencode",
			Name:       "OpenCode",
			Kind:       "custom",
			RouteKind:  protocol.RouteKindBuiltin,
			Source:     "cli",
			Available:  installed,
			Configured: installed,
			Details:    meta,
		},
		Models: []protocol.ModelCatalogEntry{},
		Quotas: quotas,
		Meta:   meta,
	}, nil
}
