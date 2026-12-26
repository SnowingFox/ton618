package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Work that went from a device's checkout into the cloud comes back to it in a new worktree (TON-372). The folder it left stays
// exactly as it is. It needs only git and a shell on the device, so a device with an older daemon can do it too.

// overlayBundleRef is the branch in a bundle of package cloudsync: the files, on the index, on the commit that is checked out.
const overlayBundleRef = "refs/heads/cloud-overlay"

// GitWorkReturn is what comes back, and where to.
type GitWorkReturn struct {
	Repo   string    // a checkout of the project on the device
	Work   io.Reader // the bundle that comes back
	Branch string    // for the worktree. When the device has it already, a free name after it
}

// GitWorkReturned says where the work is now.
type GitWorkReturned struct{ Branch, Worktree string }

const returnGit = `g() { git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c core.autocrlf=false "$@"; }
`

// ReturnGitWork makes a worktree with the commits, the staged state and the files of the work. On an error nothing is left.
func ReturnGitWork(ctx context.Context, t ExecutionTarget, w GitWorkReturn) (GitWorkReturned, error) {
	id := stageNonce()
	run := func(cwd, op, script string) error {
		res, err := t.ExecOnce(ctx, ExecRequest{Command: returnGit + script, Shell: true, Cwd: cwd, Env: gitNoPromptEnv, Timeout: 2 * time.Minute})
		if err == nil && res.ExitCode != 0 {
			err = &GitError{Op: op, ExitCode: res.ExitCode, Stderr: res.Stderr}
		}
		return err
	}
	ref, subs := "refs/ton618/return/"+id, []string{"ton618-return-" + id}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_, _ = t.ExecOnce(ctx, ExecRequest{Command: "git", Args: []string{"update-ref", "-d", ref}, Cwd: w.Repo, Env: gitNoPromptEnv, Timeout: 20 * time.Second})
		_ = RemoveDirUnder(ctx, t, "/tmp", subs, false)
	}()
	file, err := WriteFileStreamUnder(ctx, t, "/tmp", subs, "work", w.Work)
	if err != nil {
		return GitWorkReturned{}, fmt.Errorf("send the work to the device: %w", err)
	}
	if err := run(w.Repo, "fetch the work", "g fetch -q --no-tags --no-recurse-submodules "+ShellQuote(file)+" +"+overlayBundleRef+":"+ref); err != nil {
		return GitWorkReturned{}, err
	}
	wt, err := returnWorktree(ctx, Git(t), w, ref+"^^")
	if err != nil {
		return GitWorkReturned{}, err
	}
	if err := run(wt.Path, "write the work", "a="+ref+`; g read-tree -m -u HEAD "$a" && g read-tree "$a^" && { g update-index -q --refresh >/dev/null 2>&1 || :; }`); err != nil {
		// It was made a moment ago, and has nothing of the person's.
		_ = Git(t).RemoveWorktree(context.WithoutCancel(ctx), w.Repo, wt.Path, true)
		_ = Git(t).DeleteBranch(context.WithoutCancel(ctx), w.Repo, wt.Branch, true)
		return GitWorkReturned{}, err
	}
	return GitWorkReturned{Branch: wt.Branch, Worktree: wt.Path}, nil
}

// returnWorktree makes a worktree on a branch the device doesn't have yet.
func returnWorktree(ctx context.Context, g GitTarget, w GitWorkReturn, commit string) (*protocol.WorktreeInfo, error) {
	branch := strings.TrimSpace(w.Branch)
	if branch == "" {
		branch = path.Join("ton618", "from-the-cloud")
	}
	for i := 1; i <= 20; i++ {
		name := branch
		if i > 1 {
			name = fmt.Sprintf("%s-%d", branch, i)
		}
		wt, _, err := g.CreateWorktree(ctx, w.Repo, name, commit, true)
		if errors.Is(err, ErrBranchExists) {
			continue
		}
		return wt, err
	}
	return nil, fmt.Errorf("%w: %s", ErrBranchExists, branch)
}
