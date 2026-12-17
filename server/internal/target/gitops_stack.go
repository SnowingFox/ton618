package target

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Stacked-diff layers are plain git metadata, so they work with or without pull requests and
// are shared by every worktree of a repository:
//
//	branch.<name>.galaxia-parent  the branch this layer is stacked on (a layer, a batch branch or trunk)
//	branch.<name>.galaxia-landed  set by `galaxia prs land` once the layer was merged into that branch
//
// The `galaxia` CLI reads and writes the same keys (apps/cli/src/commands/prs-layers.ts).
//
//	branch.<name>.galaxia-parent-sha  the parent commit the layer was last based on, so a restack
//	                                  can `rebase --onto` past a parent that was rewritten
//
// Repositories stacked before the TON-187 rename carry the old `galaxia-*` keys: every read falls
// back to them, writes only ever use the new names.
const (
	BranchParentKey    = "galaxia-parent"
	BranchLandedKey    = "galaxia-landed"
	BranchParentShaKey = "galaxia-parent-sha"

	legacyBranchParentKey    = "ton-parent"
	legacyBranchLandedKey    = "ton-landed"
	legacyBranchParentShaKey = "ton-parent-sha"
)

// NormalizeParentBranch strips a leading "origin/" (or "refs/heads/") so a layer always
// records a branch name, never a remote-tracking ref.
func NormalizeParentBranch(parent string) string {
	p := strings.TrimSpace(parent)
	p = strings.TrimPrefix(p, "refs/heads/")
	p = strings.TrimPrefix(p, "refs/remotes/")
	p = strings.TrimPrefix(p, "origin/")
	return p
}

// IsTrunkBranchName reports whether name is a conventional trunk branch. A branch made from trunk
// is not a stacked layer: recording trunk as its parent would make every ordinary branch a
// "layer on main" that a restack from trunk then rebases.
func IsTrunkBranchName(name string) bool {
	switch NormalizeParentBranch(name) {
	case "main", "master", "trunk", "develop":
		return true
	}
	return false
}

// SetBranchParent records parent as the stacked-diff parent of branch in the repository
// containing cwd (git config branch.<branch>.galaxia-parent; legacy branch.<branch>.ton-parent is
// still read).
func (g GitOps) SetBranchParent(ctx context.Context, cwd, branch, parent string) error {
	parent = NormalizeParentBranch(parent)
	if err := ValidateBranchName(branch); err != nil {
		return err
	}
	if err := ValidateBranchName(parent); err != nil {
		return err
	}
	if branch == parent {
		return ErrInvalidBranch
	}
	if _, err := g.gitOK(ctx, cwd, "config", 5*time.Second, "config", "branch."+branch+"."+BranchParentKey, parent); err != nil {
		return err
	}
	// Best effort: the fork point, so a later restack replays only this layer's commits.
	for _, ref := range []string{"refs/heads/" + parent, "refs/remotes/origin/" + parent} {
		if out, err := g.gitOK(ctx, cwd, "merge-base", 5*time.Second, "merge-base", ref, "refs/heads/"+branch); err == nil {
			if sha := strings.TrimSpace(out); sha != "" {
				_, _ = g.gitOK(ctx, cwd, "config", 5*time.Second, "config", "branch."+branch+"."+BranchParentShaKey, sha)
			}
			break
		}
	}
	return nil
}

// stackLayersScript prints one tab-separated line per branch: branch, parent, head, parent
// head, ahead, behind, landed-into. Branches come from the arguments, or (no arguments) from
// every branch that has a recorded parent. Refs resolve to the local branch, else origin/<b>.
const stackLayersScript = `ref() { git rev-parse -q --verify "refs/heads/$1^{commit}" 2>/dev/null || git rev-parse -q --verify "refs/remotes/origin/$1^{commit}" 2>/dev/null; }
list() {
  if [ $# -gt 0 ]; then printf '%s\n' "$@"; return; fi
  { git config --get-regexp '^branch\..*\.` + BranchParentKey + `$' 2>/dev/null; git config --get-regexp '^branch\..*\.` + legacyBranchParentKey + `$' 2>/dev/null; } | while read -r k v; do c=${k#branch.}; c=${c%.` + BranchParentKey + `}; c=${c%.` + legacyBranchParentKey + `}; printf '%s\n' "$c"; done | sort -u
}
list "$@" | while IFS= read -r b; do
  [ -n "$b" ] || continue
  p=$(git config --get "branch.$b.` + BranchParentKey + `" 2>/dev/null); [ -n "$p" ] || p=$(git config --get "branch.$b.` + legacyBranchParentKey + `" 2>/dev/null)
  l=$(git config --get "branch.$b.` + BranchLandedKey + `" 2>/dev/null); [ -n "$l" ] || l=$(git config --get "branch.$b.` + legacyBranchLandedKey + `" 2>/dev/null)
  bs=$(ref "$b"); ps=""; a=""; bh=""
  if [ -n "$p" ] && [ -n "$bs" ]; then ps=$(ref "$p"); fi
  if [ -n "$ps" ]; then
    c=$(git rev-list --left-right --count "$ps...$bs" 2>/dev/null)
    bh=${c%%[[:space:]]*}; a=${c##*[[:space:]]}
  fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$b" "$p" "$bs" "$ps" "$a" "$bh" "$l"
done`

// StackLayers reports where each branch sits in a stack: its recorded parent and how far it
// is ahead of / behind that parent. With no branches it lists every branch that has a
// recorded parent. Branches with invalid names are skipped.
func (g GitOps) StackLayers(ctx context.Context, cwd string, branches []string) ([]protocol.BranchLayer, error) {
	cwd = strings.TrimSpace(cwd)
	args := make([]string, 0, len(branches))
	seen := make(map[string]bool, len(branches))
	for _, b := range branches {
		if ValidateBranchName(b) != nil || seen[b] {
			continue
		}
		seen[b] = true
		args = append(args, ShellQuote(b))
	}
	if len(branches) > 0 && len(args) == 0 {
		return nil, nil
	}
	script := "set -- " + strings.Join(args, " ") + "\n" + stackLayersScript
	if len(args) == 0 {
		script = "set --\n" + stackLayersScript
	}
	res, err := g.exec(ctx, ExecRequest{
		Command: "cd " + shellPathExpr(cwd) + " || exit 3\n" + script,
		Env:     gitNoPromptEnv,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, &GitError{Op: "stack layers", ExitCode: res.ExitCode, Stderr: res.Stderr}
	}
	return ParseStackLayers(res.Stdout), nil
}

// ParseStackLayers parses stackLayersScript output.
func ParseStackLayers(out string) []protocol.BranchLayer {
	var layers []protocol.BranchLayer
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		for len(f) < 7 {
			f = append(f, "")
		}
		l := protocol.BranchLayer{
			Branch:     strings.TrimSpace(f[0]),
			Parent:     strings.TrimSpace(f[1]),
			Head:       strings.TrimSpace(f[2]),
			ParentHead: strings.TrimSpace(f[3]),
			LandedInto: strings.TrimSpace(f[6]),
		}
		if l.Branch == "" {
			continue
		}
		l.Ahead, _ = strconv.Atoi(strings.TrimSpace(f[4]))
		l.Behind, _ = strconv.Atoi(strings.TrimSpace(f[5]))
		layers = append(layers, l)
	}
	return layers
}

// RemoteBranchExists reports whether refs/remotes/origin/<name> exists in the repository
// containing cwd.
func (g GitOps) RemoteBranchExists(ctx context.Context, cwd, name string) (bool, error) {
	res, err := g.git(ctx, cwd, 5*time.Second, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+name)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}
