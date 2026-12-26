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

// Work that went from a device's checkout into the cloud comes back to it (TON-372): into the folder it left when everything
// about it is certain, else into a new worktree, and then that folder stays exactly as it is. It needs only git and a shell on
// the device.

// overlayBundleRef is the branch in a bundle of package cloudsync: the files, on the index, on the commit that is checked out.
const overlayBundleRef = "refs/heads/cloud-overlay"

// GitWorkReturn is what comes back, and where to.
type GitWorkReturn struct {
	Repo     string          // a checkout of the project on the device
	Work     io.Reader       // the bundle that comes back
	Branch   string          // for a new worktree. When the device has it already, a free name after it
	Original *OriginalFolder // nil: always a new worktree
}

// OriginalFolder says that Repo is the folder the work left. The caller asked the device by the rules it was packed by, and it
// still has exactly that.
type OriginalFolder struct {
	Left    io.Reader // the bundle that left it
	Branch  string    // what was checked out then
	Deleted []string  // what the sandbox says it deleted. No other file is deleted here
}

// GitWorkReturned says where the work is now.
type GitWorkReturned struct {
	Branch   string
	Worktree string // "" when it is in the folder it left
	Stayed   string // why it isn't, when an OriginalFolder was given
}

const returnGit = `g() { git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c core.autocrlf=false -c core.quotePath=false "$@"; }
`

// notInPlace is the exit code of the script below when the folder has to stay as it is.
const notInPlace = 10

// inPlaceScript moves the folder on branch $branch from the work that left ($b) to the work that came back ($a). git looks at
// every file it would change before it changes one, and refuses when one isn't what $b has. A file that $a doesn't have has to
// be in the list $gone. git would write over an ignored file, and over a file where a folder comes, so new paths and the
// folders above them are looked at first. The index is written anew, which would lose the marks of a sparse checkout and of files
// that git was told not to look at (skip-worktree, assume-unchanged), so such a folder stays.
const inPlaceScript = returnGit + `
stay() { echo "$1" >&2; exit 10; }
[ "$(g symbolic-ref -q HEAD)" = "refs/heads/$branch" ] || stay "another branch is checked out"
head=$(g rev-parse HEAD) && [ "$head" = "$(g rev-parse "$b^^")" ] || stay "another commit is checked out"
g merge-base --is-ancestor "$head" "$a^^" || stay "its commits were rewritten in the cloud"
[ "$(g write-tree 2>/dev/null)" = "$(g rev-parse "$b^^{tree}")" ] || stay "something else is staged"
hidden=$(g ls-files -v | LC_ALL=C grep -c '^[a-zS] '); [ "$hidden" = 0 ] || stay "git is told there not to look at some files"
missing=$(g diff-tree -r --no-renames --diff-filter=D --name-only "$b" "$a") || exit 1
if [ -n "$missing" ]; then
  printf '%s\n' "$missing" | LC_ALL=C grep -qvxF -f "$gone"
  [ $? -eq 1 ] || stay "a file is missing, and the sandbox didn't say that it was deleted"
fi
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
back() { tmp read-tree -m -u "$a" "$b" >&2 && stay "it couldn't be changed"; exit 1; }
g read-tree "$a^" >&2 || back
g update-ref -m "ton618: work came back from the cloud" HEAD "$a^^" "$head" >&2 || { g read-tree "$b^" >&2 || exit 1; g update-index -q --refresh >/dev/null 2>&1; back; }
g update-index -q --refresh >/dev/null 2>&1 || :`

// ReturnGitWork brings the commits, the staged state and the files of the work back. On an error the device is as before, unless
// it went away in the middle of the script above: then the caller still has both bundles.
func ReturnGitWork(ctx context.Context, t ExecutionTarget, w GitWorkReturn) (GitWorkReturned, error) {
	id := stageNonce()
	run := func(cwd, script string) (*ExecResult, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Once begun it goes on to its end: stopped in the middle, the folder would have half of the work.
		return t.ExecOnce(context.WithoutCancel(ctx), ExecRequest{Command: script, Shell: true, Cwd: cwd, Env: gitNoPromptEnv, Timeout: 2 * time.Minute})
	}
	must := func(cwd, op, script string) error {
		res, err := run(cwd, returnGit+script)
		if err == nil && res.ExitCode != 0 {
			err = &GitError{Op: op, ExitCode: res.ExitCode, Stderr: res.Stderr}
		}
		return err
	}
	ref, subs := "refs/ton618/return/"+id, []string{"ton618-return-" + id}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_, _ = t.ExecOnce(ctx, ExecRequest{Command: "git update-ref -d " + ref + "/work; git update-ref -d " + ref + "/left", Shell: true, Cwd: w.Repo, Env: gitNoPromptEnv, Timeout: 20 * time.Second})
		_ = RemoveDirUnder(ctx, t, "/tmp", subs, false)
	}()
	send := func(name string, r io.Reader) (string, error) {
		file, err := WriteFileStreamUnder(ctx, t, "/tmp", subs, name, r)
		if err != nil {
			return "", fmt.Errorf("send the work to the device: %w", err)
		}
		return file, nil
	}
	fetch := func(name string, r io.Reader) error {
		file, err := send(name, r)
		if err != nil {
			return err
		}
		return must(w.Repo, "fetch the work", "g fetch -q --no-tags --no-recurse-submodules "+ShellQuote(file)+" +"+overlayBundleRef+":"+ref+"/"+name)
	}
	if err := fetch("work", w.Work); err != nil {
		return GitWorkReturned{}, err
	}
	stayed := ""
	if o := w.Original; o != nil {
		why, err := func() (string, error) {
			if err := fetch("left", o.Left); err != nil {
				return "it isn't known what left it", nil // nothing was changed yet
			}
			// "/" is no path in a repository: grep reads an empty list in different ways.
			gone, err := send("gone", strings.NewReader("/\n"+strings.Join(o.Deleted, "\n")+"\n"))
			if err != nil {
				return "it isn't known what was deleted", nil
			}
			res, err := run(w.Repo, "a="+ref+"/work; b="+ref+"/left; branch="+ShellQuote(o.Branch)+"; gone="+ShellQuote(gone)+"\n"+inPlaceScript)
			switch {
			case err != nil:
				return "", err
			case res.ExitCode == notInPlace:
				if why := strings.TrimSpace(lastLine(res.Stderr)); why != "" {
					return why, nil
				}
				return "it can't be changed", nil // never "", that means it is there
			case res.ExitCode != 0:
				return "", &GitError{Op: "bring the work back", ExitCode: res.ExitCode, Stderr: res.Stderr}
			}
			return "", nil
		}()
		if err != nil {
			return GitWorkReturned{}, err
		}
		if why == "" {
			return GitWorkReturned{Branch: o.Branch}, nil
		}
		stayed = why
	}
	wt, err := returnWorktree(ctx, Git(t), w, ref+"/work^^")
	if err != nil {
		return GitWorkReturned{}, err
	}
	if err := must(wt.Path, "write the work", "a="+ref+`/work; g read-tree -m -u HEAD "$a" && g read-tree "$a^" && { g update-index -q --refresh >/dev/null 2>&1 || :; }`); err != nil {
		// It was made a moment ago, and has nothing of the person's.
		_ = Git(t).RemoveWorktree(context.WithoutCancel(ctx), w.Repo, wt.Path, true)
		_ = Git(t).DeleteBranch(context.WithoutCancel(ctx), w.Repo, wt.Branch, true)
		return GitWorkReturned{}, err
	}
	return GitWorkReturned{Branch: wt.Branch, Worktree: wt.Path, Stayed: stayed}, nil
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
