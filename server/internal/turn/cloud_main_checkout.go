package turn

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Where a cloud thread works in its sandbox (TON-614). The project's setup installs into the folder it runs in, and a git worktree
// has none of that. So the thread that a sandbox was made for works in the main checkout, on its own branch. Only when that one
// is taken, in a sandbox that threads share, a thread gets a worktree, and the setup runs there as well.

// setupPending is a file in the git folder of a checkout whose setup hasn't run yet for the thread that works there. A snapshot
// has it too: its thread may be on other lockfiles. A checkout from before TON-614 has none.
const setupPending = "ton618-setup-pending"

// branchPlace is where the thread's branch is. Dir is "" for the main checkout.
type branchPlace struct {
	Dir string
	How string // "new" from the default branch, "remote" from the branch on the remote, "here" already
}

// branchScript makes the branch when it is nowhere: from the remote's, else from the newest default branch, never from what is
// checked out. Then it says where the branch is checked out, or checks it out in the main checkout when mine allows that.
const branchScript = `set -u
has() { git show-ref --verify --quiet "$1"; }
how=here
if ! has "refs/heads/$b"; then
  if has "refs/remotes/origin/$b"; then from="refs/remotes/origin/$b"; how=remote
  elif has "refs/remotes/origin/$d"; then from="refs/remotes/origin/$d"; how=new
  else from=HEAD; how=new; fi
  git branch --no-track -- "$b" "$from" >&2 || exit 1
fi
echo "how=$how"
at=$(git worktree list --porcelain | awk -v want="branch refs/heads/$b" '/^worktree /{ dir = substr($0, 10) } $0 == want { print dir; exit }')
top=$(git rev-parse --show-toplevel) || exit 1
pending=$(git rev-parse --absolute-git-dir)/` + setupPending + `
on=$(git symbolic-ref -q --short HEAD || echo)
if [ "$mine" = yes ] && [ -e "$pending" ] && { [ "$on" = "$d" ] || [ "$on" = "$b" ]; } && { [ -z "$at" ] || [ "$at" = "$top" ]; }; then
  force=
  if [ "$new" = yes ]; then
    force=-f # nobody has worked here: what differs was left by the setup of the snapshot
    if [ "$b" = "$d" ] && has "refs/remotes/origin/$d"; then
      git checkout -q -f --no-track -B "$b" "refs/remotes/origin/$d" >&2 || exit 1
    fi
  fi
  if [ "$on" != "$b" ] || [ -n "$force" ]; then git checkout -q $force "$b" -- >&2 || exit 1; fi
  echo place=main
elif [ "$at" = "$top" ]; then echo place=main
elif [ -n "$at" ]; then echo place=there
else echo place=none; fi`

// placeBranch puts the owner's branch into the sandbox. branch may be the default one.
func (c *Coordinator) placeBranch(ctx context.Context, in *cloudInjector, branch string) (branchPlace, error) {
	cl, owner := in.cl, in.ownerThread()
	if err := target.ValidateBranchName(branch); err != nil {
		return branchPlace{}, err
	}
	yes := map[bool]string{true: "yes", false: "no"}
	head := "b=" + target.ShellQuote(branch) + "; d=" + target.ShellQuote(firstNonEmptyStr(cl.repo.DefaultBranch, "main")) +
		"; mine=" + yes[cl.started.Row.ThreadID == owner.ID] +
		"; new=" + yes[cl.started.Snapshot != nil && !cl.started.Reused && !cl.started.Resumed] + "\n"
	run := func() (map[string]string, error) {
		res, err := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: head + branchScript, Shell: true, Cwd: in.repoPath, Env: map[string]string{"GIT_TERMINAL_PROMPT": "0"}, Timeout: 2 * time.Minute})
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, errors.New(execFailure(res))
		}
		return parseKeyValues(res.Stdout), nil
	}
	got, err := run()
	if err != nil && c.fetchBranchFiles(ctx, cl.exec, cl.tgtCfg, *cl.project, owner.WorkspaceID, in.repoPath, branch) {
		got, err = run()
	}
	if err != nil {
		return branchPlace{}, err
	}
	place := branchPlace{How: got["how"]}
	if got["place"] == "main" {
		return place, nil
	}
	wt, err := cl.exec.EnsureWorktree(ctx, in.repoPath, branch)
	if err != nil && c.fetchBranchFiles(ctx, cl.exec, cl.tgtCfg, *cl.project, owner.WorkspaceID, in.repoPath, branch) {
		wt, err = cl.exec.EnsureWorktree(ctx, in.repoPath, branch)
	}
	if err != nil {
		return branchPlace{}, err
	}
	if place.Dir = wt; wt != "" && got["place"] == "none" {
		if err := noteSetupPending(ctx, cl.exec, wt); err != nil {
			return branchPlace{}, err
		}
	}
	return place, nil
}

func noteSetupPending(ctx context.Context, tgt target.ExecutionTarget, dir string) error {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: `: > "$(git rev-parse --absolute-git-dir)/` + setupPending + `"`, Shell: true, Cwd: dir, Timeout: 20 * time.Second})
	if err == nil && res.ExitCode != 0 {
		err = errors.New(execFailure(res))
	}
	if err != nil {
		return fmt.Errorf("note that the setup is due: %w", err)
	}
	return nil
}

func isSetupPending(ctx context.Context, tgt target.ExecutionTarget, dir string) bool {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: `[ -e "$(git rev-parse --absolute-git-dir)/` + setupPending + `" ]`, Shell: true, Cwd: dir, Timeout: 20 * time.Second})
	return err == nil && res.ExitCode == 0
}

func setupIsDone(ctx context.Context, tgt target.ExecutionTarget, dir string) {
	_, _ = tgt.ExecOnce(ctx, target.ExecRequest{Command: `rm -f "$(git rev-parse --absolute-git-dir)/` + setupPending + `"`, Shell: true, Cwd: dir, Timeout: 20 * time.Second})
}

// lockfilesAt reads commit and lockfiles (path → blob) of a ref from the checkout itself, so it is the same for every Git host.
// ok is false when it can't be read.
func lockfilesAt(ctx context.Context, tgt target.ExecutionTarget, dir, ref string) (commit string, locks map[string]string, ok bool) {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "c=$(git rev-parse -q --verify " + target.ShellQuote(ref+"^{commit}") + `) && t=$(mktemp) || exit 1
trap 'rm -f "$t"' EXIT
git -c core.quotePath=false ls-tree -r "$c" > "$t" || exit 1
echo "$c"
grep -E ` + target.ShellQuote(lockfileLines()) + ` "$t"
[ $? -le 1 ]`, Shell: true, Cwd: dir, Timeout: 30 * time.Second})
	if err != nil || res.ExitCode != 0 {
		return "", nil, false
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	locks = map[string]string{}
	for _, l := range lines[1:] { // "<mode> blob <sha>\t<path>"
		meta, p, found := strings.Cut(l, "\t")
		if f := strings.Fields(meta); found && len(f) == 3 && f[1] == "blob" && isLockfile(p) {
			locks[p] = f[2]
		}
	}
	return lines[0], locks, lines[0] != ""
}

// isLockfile: lockfiles at any depth up to three levels (monorepo packages), and the setup file.
func isLockfile(p string) bool {
	return slices.Contains(sandbox.LockfileNames, p) || slices.Contains(sandbox.LockfileNames, path.Base(p)) && strings.Count(p, "/") <= 3
}

func lockfileLines() string {
	names := make([]string, len(sandbox.LockfileNames))
	for i, n := range sandbox.LockfileNames {
		names[i] = strings.ReplaceAll(n, ".", `\.`)
	}
	return `[[:space:]/](` + strings.Join(names, "|") + `)$`
}

// planSnapshot lets the project's snapshot be built (again) when the default branch that was just fetched asks for it.
func (c *Coordinator) planSnapshot(ctx context.Context, in *cloudInjector) {
	cl := in.cl
	svc, _ := c.cloudService()
	if svc == nil || cl.project == nil || cl.repo.Repo == "" || !cl.repo.Enabled {
		return
	}
	now := sandbox.DefaultBranchNow{}
	if commit, locks, ok := lockfilesAt(ctx, cl.exec, in.repoPath, "refs/remotes/origin/"+cl.repo.DefaultBranch); ok {
		now.Commit = commit
		if cl.repo.InputsHash != nil {
			now.InputsHash = cl.repo.InputsHash(locks)
		}
	}
	bg := context.WithoutCancel(ctx)
	project, workspace, turnID := cl.project.ID, in.ownerThread().WorkspaceID, in.l.turnRecord.ID
	go func() { // it can ask the provider for the balance, and no turn waits for that
		if t, err := c.store.GetTurn(bg, turnID); err == nil { // read now: it gets weaker when somebody else's words join the turn
			bg = auth.WithCauseOf(bg, t.Cause())
		} else {
			bg = auth.WithCauseOf(bg, protocol.Cause{})
		}
		planned := svc.PlanSnapshots(bg, project, workspace, cl.repo, now)
		if planned.ID != "" {
			cl.rep.noteSnapshotBuild(turnID, planned.ID, planned.Branch)
		}
	}()
}

// mayReadSnapshot asks for the access of ctx's person to the project's repository. The answer has to be a clear yes.
func (c *Coordinator) mayReadSnapshot(workspaceID string, tgt protocol.ExecutionTarget, proj protocol.Project) func(context.Context) error {
	return func(ctx context.Context) error {
		a, err := c.requireGitAccess(ctx, workspaceID, tgt, proj, GitAccess{})
		if err == nil && !a.Usable {
			err = errors.New("access to the repository isn't confirmed")
		}
		return err
	}
}
