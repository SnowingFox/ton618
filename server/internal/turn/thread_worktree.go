package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// errWorktreeListFailed: the repository's worktrees couldn't be listed (after one retry), so it
// is unknown whether the thread's branch is checked out anywhere.
var errWorktreeListFailed = errors.New("couldn't list the repository's worktrees")

// worktreeListRetryBackoff is the pause before the one retry of a failed `git worktree list`.
var worktreeListRetryBackoff = 300 * time.Millisecond

// worktreeCreator is the worktree half of target.GitTarget (the built-in targets' embedded
// GitOps): unlike EnsureWorktree it says whether the worktree was created or reused.
type worktreeCreator interface {
	CreateWorktree(ctx context.Context, cwd, branch, base string, newBranch bool) (*protocol.WorktreeInfo, bool, error)
}

// pinThreadWorktree checks the thread's pinned branch out under the thread's worktree lock (a
// turn and PrepareThreadCheckout may race) and records a new worktree on the thread. It returns
// the worktree path, "" when the branch runs in the main checkout, and the error to report.
// repoPath passes the same check as the folder the thread runs in before anything is made from it:
// a worktree of the home folder is a fine folder, its source isn't (*ProjectFolderError, TON-367).
func (c *Coordinator) pinThreadWorktree(ctx context.Context, thread *protocol.Thread, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, proj protocol.Project, repoPath string, rep *checkoutReporter) (string, error) {
	unlock := c.checkouts.locks.lock("wt\x00" + thread.ID)
	defer unlock()
	if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && strings.TrimSpace(latest.WorktreePath) != "" {
		thread.WorktreePath = latest.WorktreePath
		return latest.WorktreePath, nil
	}
	if err := checkProjectFolder(ctx, execTarget, tgtCfg, proj, repoPath); err != nil {
		return "", err
	}
	wt, err := ensureThreadWorktree(ctx, execTarget, repoPath, thread.Branch, rep)
	if err != nil || wt == "" {
		return "", err
	}
	thread.WorktreePath = wt
	if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && latest.WorktreePath == "" {
		latest.WorktreePath = wt
		if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
			*thread = updated
		}
		c.broadcastThreadSnapshot(ctx, thread.ID)
	}
	return wt, nil
}

// ensureThreadWorktree finds or creates the checkout of branch and returns the linked worktree to
// run in: "" when the branch is checked out in the repository's main checkout (that checkout is
// the thread's plain cwd, never stored as a worktree).
//
// The Create worktree step is shown only for a worktree that is really created (TON-346): a
// branch already checked out is no setup work, a listing that fails is retried once and then
// reported (never guessed), and a cancelled turn adds nothing.
func ensureThreadWorktree(ctx context.Context, execTarget target.ExecutionTarget, repoPath, branch string, rep *checkoutReporter) (string, error) {
	threadID := ""
	if rep != nil {
		threadID = rep.thread.ID
	}
	list, err := listThreadWorktrees(ctx, execTarget, threadID, repoPath)
	if err != nil {
		return "", err
	}
	if !list.IsRepo {
		// A folder without git has no branch to check out: the turn runs in it, as before.
		log.Printf("thread %s: no worktree, its folder is not a git repository", threadID)
		return "", nil
	}
	if wt := branchCheckout(list.Worktrees, branch); wt != nil {
		if wt.IsMain {
			return "", nil
		}
		return wt.Path, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	rep.progress(protocol.CheckoutPhasePreparing, "Creating worktree", nil)
	path, created, err := addThreadWorktree(ctx, execTarget, repoPath, branch)
	if err == nil && !created {
		// Checked out elsewhere meanwhile: nothing was created after all.
		rep.withdrawStep("worktree")
	}
	return path, err
}

func listThreadWorktrees(ctx context.Context, execTarget target.ExecutionTarget, threadID, repoPath string) (*protocol.WorktreeList, error) {
	gt := target.Git(execTarget)
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 && !sleepCtx(ctx, worktreeListRetryBackoff) {
			return nil, ctx.Err()
		}
		list, err := gt.ListWorktrees(ctx, repoPath)
		if err == nil {
			return list, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		lastErr = err
		log.Printf("thread %s: git worktree list failed (attempt %d): %s", threadID, attempt+1, errkind.Of(err))
	}
	return nil, fmt.Errorf("%w: %v", errWorktreeListFailed, lastErr)
}

// addThreadWorktree adds the worktree; created is false when git reused an existing checkout.
func addThreadWorktree(ctx context.Context, execTarget target.ExecutionTarget, repoPath, branch string) (string, bool, error) {
	if wc, ok := execTarget.(worktreeCreator); ok {
		wt, created, err := wc.CreateWorktree(ctx, repoPath, branch, "", false)
		if err != nil {
			return "", false, err
		}
		if wt.IsMain {
			return "", false, nil
		}
		return wt.Path, created, nil
	}
	path, err := execTarget.EnsureWorktree(ctx, repoPath, branch)
	return path, err == nil && path != "", err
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

// previewsWorktree reports whether a fresh clone should list a pending Create worktree step. A
// clone checks out the project's default branch and has no linked worktrees, so any other branch
// gets one. An existing checkout (a fetch) may already have the branch: no preview there.
func previewsWorktree(thread protocol.Thread, project protocol.Project) bool {
	branch, def := strings.TrimSpace(thread.Branch), strings.TrimSpace(project.DefaultBranch)
	if branch == "" || def == "" || strings.TrimSpace(thread.WorktreePath) != "" {
		return false
	}
	return branch != def
}

// failThreadWorktree shows a failed checkout of the thread's branch as the worktree step's error
// with Retry and returns the one-line reason.
func failThreadWorktree(rep *checkoutReporter, branch string, err error) string {
	line := describeWorktreeError(branch, err)
	label := "Create worktree"
	if errors.Is(err, errWorktreeListFailed) {
		label = "Check out"
	}
	rep.failStep("worktree", label, branch, line, protocol.CheckoutFixRetry)
	return line
}

var (
	reRefParentExists = regexp.MustCompile(`'refs/heads/([^']+)' exists; cannot create`)
	reBranchInUse     = regexp.MustCompile(`(?:already used by worktree at|already checked out at) '([^']+)'`)
)

// describeWorktreeError is the one line a failed checkout of the thread's branch shows:
// "Couldn't check out topic/probe: a branch named topic already exists".
func describeWorktreeError(branch string, err error) string {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	var reason string
	switch {
	case errors.Is(err, errWorktreeListFailed) && reOffline.MatchString(msg):
		reason = "the device is offline"
	case errors.Is(err, errWorktreeListFailed):
		reason = errWorktreeListFailed.Error()
	case reRefParentExists.MatchString(msg):
		reason = "a branch named " + reRefParentExists.FindStringSubmatch(msg)[1] + " already exists"
	case reBranchInUse.MatchString(msg):
		reason = "it is already checked out at " + reBranchInUse.FindStringSubmatch(msg)[1]
	default:
		reason = shortCheckoutReason(msg)
	}
	return "Couldn't check out " + branch + ": " + sanitizeSetupDetail(reason)
}
