package target

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ListBranchesViaExec discovers the current branch and recently committed local/origin branches for cwd.
func ListBranchesViaExec(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	cwd string,
) (*protocol.BranchList, error) {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return nil, errors.New("cwd is required")
	}

	dirExpr := shellExprForPath(dir)
	script := fmt.Sprintf(`dir=%s
[ -d "$dir" ] || exit 0
cur=$(git -C "$dir" rev-parse --abbrev-ref HEAD 2>/dev/null || git -C "$dir" symbolic-ref --short HEAD 2>/dev/null) || exit 0
printf '__CUR__\t%%s\n' "$cur"
git -C "$dir" for-each-ref --sort=-committerdate --format='%%(refname)' refs/heads refs/remotes/origin 2>/dev/null || true
`, dirExpr)

	res, err := execFn(ctx, ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	if res == nil || strings.TrimSpace(res.Stdout) == "" {
		return &protocol.BranchList{
			Current:  "",
			Branches: []string{},
		}, nil
	}

	return ParseBranchRefs(res.Stdout), nil
}

// ParseBranchRefs parses ListBranchesViaExec output: a `__CUR__\t<branch>` line, then full
// refnames (refs/heads/*, refs/remotes/origin/*) newest first. Remote branches that also
// exist locally are folded into the local entry.
func ParseBranchRefs(out string) *protocol.BranchList {
	var current string
	local := make([]string, 0, 16)
	localSeen := make(map[string]bool)
	var remote []string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "__CUR__\t") {
			current = strings.TrimSpace(strings.TrimPrefix(line, "__CUR__\t"))
			continue
		}
		switch {
		case strings.HasPrefix(line, "refs/heads/"):
			b := strings.TrimPrefix(line, "refs/heads/")
			if b != "" && !localSeen[b] {
				localSeen[b] = true
				local = append(local, b)
			}
		case strings.HasPrefix(line, "refs/remotes/origin/"):
			b := strings.TrimPrefix(line, "refs/remotes/origin/")
			if b != "" && b != "HEAD" {
				remote = append(remote, b)
			}
		default:
			// Older output (short names): treat as local.
			b := strings.TrimPrefix(line, "origin/")
			if b != "" && b != "HEAD" && b != "origin" && !localSeen[b] {
				localSeen[b] = true
				local = append(local, b)
			}
		}
	}
	if current != "" && current != "HEAD" && !localSeen[current] {
		localSeen[current] = true
		local = append([]string{current}, local...)
	}
	remoteOnly := make([]string, 0, len(remote))
	remoteSeen := make(map[string]bool)
	for _, b := range remote {
		if localSeen[b] || remoteSeen[b] {
			continue
		}
		remoteSeen[b] = true
		remoteOnly = append(remoteOnly, b)
	}
	list := &protocol.BranchList{Current: current, Branches: local}
	if len(remoteOnly) > 0 {
		list.RemoteBranches = remoteOnly
	}
	return list
}
