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

// Work that went from a device's checkout into the cloud comes back to it (TON-372): into the folder it left, when nothing
// changed there since, else into a new worktree. Nothing on the device is overwritten. It needs only git and a shell there, so
// a device with an older daemon can do it too.

// overlayBundleRef is the branch in a bundle of package cloudsync: the files, on the index, on the commit that is checked out.
const overlayBundleRef = "refs/heads/cloud-overlay"

// GitWorkReturn is what comes back, and where to.
type GitWorkReturn struct {
	Repo   string    // the project's checkout on the device
	Before io.Reader // the bundle that left it. Nil: always a new worktree
	After  io.Reader // the bundle that comes back
	Branch string    // for a new worktree. When the device has it already, a free name after it
}

// GitWorkReturned says where the work is now.
type GitWorkReturned struct {
	InPlace  bool
	Branch   string
	Worktree string // "" when InPlace
}

const returnGit = `g() { git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c core.autocrlf=false "$@"; }
`

// notInPlace is the exit code of the script below when the folder has to stay as it is.
const notInPlace = 10

// inPlaceScript moves the folder from the work that left ($b) to the work that came back ($a). git looks at every file it would
// change before it changes one, and refuses when one isn't what $b has. It would write over an ignored file, and over a file
// where a folder comes, so new paths and the folders above them are looked at first.
const inPlaceScript = returnGit + `
stay() { echo "$1" >&2; exit 10; }
branch=$(g symbolic-ref -q HEAD) || stay "no branch is checked out"
head=$(g rev-parse HEAD) && [ "$head" = "$(g rev-parse "$b^^")" ] || stay "another commit is checked out"
g merge-base --is-ancestor "$head" "$a^^" || stay "the commits were rewritten"
[ "$(g write-tree 2>/dev/null)" = "$(g rev-parse "$b^^{tree}")" ] || stay "something else is staged"
g diff-tree -r -z --no-renames --diff-filter=A --name-only "$b" "$a" | tr '\n\0' '\1\n' | while IFS= read -r f; do
  f=$(printf '%s' "$f" | tr '\1' '\n'); if [ -e "$f" ] || [ -L "$f" ]; then exit 1; fi
  while case "$f" in */*) ;; *) false ;; esac; do
    f=${f%/*}; if [ -L "$f" ] || { [ -e "$f" ] && [ ! -d "$f" ]; }; then exit 1; fi
  done
done || stay "a file is in the way"
index=$(g rev-parse --path-format=absolute --git-path ton618-return-index) && rm -f "$index" || exit 1
trap 'rm -f "$index" "$index.lock"' EXIT
tmp() { GIT_INDEX_FILE="$index" g "$@"; }
tmp read-tree "$b" && { tmp update-index -q --refresh >/dev/null 2>&1 || :; }
tmp read-tree -m -u "$b" "$a" >&2 || stay "a file changed meanwhile"
back() { tmp read-tree -m -u "$a" "$b" >&2; exit 1; }
g read-tree "$a^" >&2 || back
g update-ref -m "ton618: work came back from the cloud" HEAD "$a^^" "$head" >&2 || { g read-tree "$b^" >&2; back; }
g update-index -q --refresh >/dev/null 2>&1 || :
printf '%s\n' "${branch#refs/heads/}"`

// ReturnGitWork brings the work back. unchanged says that the folder still has exactly what left it; the caller asked the
// device with the rules it was packed by. On an error the device's folder is as before.
func ReturnGitWork(ctx context.Context, t ExecutionTarget, w GitWorkReturn, unchanged bool) (GitWorkReturned, error) {
	id := stageNonce()
	run := func(cwd, script string) (*ExecResult, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Once begun it goes on to its end: stopped in the middle, the folder would have half of the work.
		return t.ExecOnce(context.WithoutCancel(ctx), ExecRequest{Command: script, Shell: true, Cwd: cwd, Env: gitNoPromptEnv, Timeout: 2 * time.Minute})
	}
	refs := map[string]string{"before": "refs/ton618/return/" + id + "/before", "after": "refs/ton618/return/" + id + "/after"}
	subs := []string{"ton618-return-" + id}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_, _ = t.ExecOnce(ctx, ExecRequest{Shell: true, Cwd: w.Repo, Env: gitNoPromptEnv, Timeout: 20 * time.Second,
			Command: "git update-ref -d " + refs["before"] + "; git update-ref -d " + refs["after"]})
		_ = RemoveDirUnder(ctx, t, "/tmp", subs, false)
	}()
	take := func(name string, r io.Reader) error {
		file, err := WriteFileStreamUnder(ctx, t, "/tmp", subs, name, r)
		if err != nil {
			return fmt.Errorf("send the work to the device: %w", err)
		}
		res, err := run(w.Repo, returnGit+"g fetch -q --no-tags --no-recurse-submodules "+ShellQuote(file)+" +"+overlayBundleRef+":"+refs[name])
		if err != nil {
			return err
		}
		if res.ExitCode != 0 {
			return &GitError{Op: "fetch the work", ExitCode: res.ExitCode, Stderr: res.Stderr}
		}
		return nil
	}
	if err := take("after", w.After); err != nil {
		return GitWorkReturned{}, err
	}
	if unchanged && w.Before != nil {
		if err := take("before", w.Before); err != nil {
			return GitWorkReturned{}, err
		}
		res, err := run(w.Repo, "a="+refs["after"]+"; b="+refs["before"]+"\n"+inPlaceScript)
		if err != nil {
			return GitWorkReturned{}, err
		}
		switch res.ExitCode {
		case 0:
			return GitWorkReturned{InPlace: true, Branch: strings.TrimSpace(lastLine(res.Stdout))}, nil
		case notInPlace:
		default:
			return GitWorkReturned{}, &GitError{Op: "bring the work back", ExitCode: res.ExitCode, Stderr: res.Stderr}
		}
	}
	wt, err := returnWorktree(ctx, Git(t), w, refs["after"]+"^^")
	if err != nil {
		return GitWorkReturned{}, err
	}
	res, err := run(wt.Path, returnGit+"a="+refs["after"]+`; g read-tree -m -u HEAD "$a" && g read-tree "$a^" && { g update-index -q --refresh >/dev/null 2>&1 || :; }`)
	if err == nil && res.ExitCode != 0 {
		err = &GitError{Op: "write the work", ExitCode: res.ExitCode, Stderr: res.Stderr}
	}
	if err != nil { // it was made a moment ago, and has nothing of the person's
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
