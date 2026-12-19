package target

import (
	"errors"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrSSHFromServerOnly: a node was asked to build an SSH target. SSH hosts run on the server's
// own SSH client (node.NodeHub serves them), with the key stored for them.
var ErrSSHFromServerOnly = errors.New("ssh hosts connect from the server")

// Factory constructs ExecutionTarget instances from persisted ExecutionTarget rows.
type Factory struct {
	SSHControlDir string
	WorktreeRoot  string
}

// NewFactory creates a Factory with normalized defaults for SSH control sockets and worktrees.
func NewFactory(sshControlDir, worktreeRoot string) *Factory {
	if sshControlDir == "" {
		sshControlDir = config.DefaultSSHControlDir()
	}
	if worktreeRoot == "" {
		worktreeRoot = config.ExpandHome("~/.galaxia/worktrees")
	}
	return &Factory{
		SSHControlDir: sshControlDir,
		WorktreeRoot:  worktreeRoot,
	}
}

// Build instantiates the appropriate ExecutionTarget implementation for cfg.Kind.
func (f *Factory) Build(cfg protocol.ExecutionTarget) (ExecutionTarget, error) {
	switch cfg.Kind {
	case protocol.TargetKindLocal, "":
		return NewLocalTarget(cfg.DefaultCwd, f.WorktreeRoot, cfg.Env), nil

	case protocol.TargetKindSSH:
		// SSH hosts connect from the server with their stored key (TON-160), never from a
		// device's own ssh, config or agent.
		return nil, ErrSSHFromServerOnly

	case protocol.TargetKindDocker:
		return NewDockerTarget(cfg.Docker, cfg.DefaultCwd, cfg.Env, f.WorktreeRoot)

	default:
		return nil, fmt.Errorf("unsupported execution target kind: %q", cfg.Kind)
	}
}
