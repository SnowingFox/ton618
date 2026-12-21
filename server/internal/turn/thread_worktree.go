package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// ensureThreadWorktree checks the thread's pinned branch out for its turn and returns the linked
// worktree to run in: "" when the branch is checked out in the repository's main checkout (that
// checkout is the thread's plain cwd, never stored as a worktree).
//
// The Create worktree step is reported only when `git worktree add` is about to run (TON-346). A
// branch that is already checked out, in the main checkout or in a linked worktree, is no setup
// work: before, a thread on the main checkout's branch never stored a worktree, so every turn
// showed "Set up environment > Created worktree main" although nothing was created. One
// `git worktree list` answers it, cheaper than the EnsureWorktree it replaces on those turns.
func ensureThreadWorktree(ctx context.Context, execTarget target.ExecutionTarget, repoPath, branch string, rep *checkoutReporter) (string, error) {
	if list, err := target.Git(execTarget).ListWorktrees(ctx, repoPath); err == nil {
		if !list.IsRepo {
			return "", target.ErrNotGitRepo
		}
		if wt := branchCheckout(list.Worktrees, branch); wt != nil {
			if wt.IsMain {
				return "", nil
			}
			return wt.Path, nil
		}
	}
	// Not checked out anywhere (or the listing failed: EnsureWorktree reports what is wrong).
	rep.progress(protocol.CheckoutPhasePreparing, "Creating worktree", nil)
	return execTarget.EnsureWorktree(ctx, repoPath, branch)
}

// branchCheckout is the usable checkout (main or linked) that has branch checked out, nil when
// none has. Bare and prunable entries never count, the same rule EnsureWorktree reuses by.
func branchCheckout(wts []protocol.WorktreeInfo, branch string) *protocol.WorktreeInfo {
	branch = strings.TrimSpace(branch)
	for i := range wts {
		if wts[i].Branch == branch && !wts[i].Bare && !wts[i].Prunable {
			return &wts[i]
		}
	}
	return nil
}

// previewsWorktree reports whether a thread's setup should list a pending Create worktree step
// while its repository is cloned or fetched. A clone checks out the project's default branch, so
// a thread on that branch runs in the main checkout and gets no worktree: listing one would
// promise work that never happens (TON-346).
func previewsWorktree(thread protocol.Thread, project protocol.Project) bool {
	branch := strings.TrimSpace(thread.Branch)
	if branch == "" || strings.TrimSpace(thread.WorktreePath) != "" {
		return false
	}
	return branch != strings.TrimSpace(project.DefaultBranch)
}
