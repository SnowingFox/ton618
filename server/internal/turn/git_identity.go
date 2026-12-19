package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// GitIdentityTimeout bounds the turn-start git identity refresh on a machine.
const GitIdentityTimeout = 5 * time.Second

// machineDaemonBin is the daemon inside the machine image (deploy/machines/Dockerfile).
const machineDaemonBin = "/opt/ton618/bin/galaxia-daemon"

// refreshMachineGitIdentity runs `galaxia-daemon git-identity --thread <id>` on a machine at
// turn start, so commits are attributed to the thread creator's GitHub account (or the
// workspace account the broker pushes with). Best effort: it never fails the turn and only
// reports what happened.
func refreshMachineGitIdentity(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread) (string, error) {
	if tgt == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, GitIdentityTimeout)
	defer cancel()
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: machineDaemonBin,
		Args:    []string{"git-identity", "--thread", thread.ID},
		Timeout: GitIdentityTimeout,
	})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", fmt.Errorf("git-identity returned nothing")
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("git-identity exited %d: %s", res.ExitCode, firstLine(res.Stderr))
	}
	return strings.TrimSpace(res.Stdout), nil
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if l := strings.TrimSpace(line); l != "" {
			return l
		}
	}
	return ""
}
