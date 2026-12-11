package target

import (
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
		worktreeRoot = config.ExpandHome("~/.ton618/worktrees")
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
		return NewSSHTarget(cfg.SSH, cfg.DefaultCwd, cfg.Env, f.SSHControlDir, f.WorktreeRoot)

	case protocol.TargetKindDocker:
		return NewDockerTarget(cfg.Docker, cfg.DefaultCwd, cfg.Env, f.WorktreeRoot)

	default:
		return nil, fmt.Errorf("unsupported execution target kind: %q", cfg.Kind)
	}
}
