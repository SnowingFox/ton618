package target

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ExecFunc runs one buffered command on an ExecutionTarget (its ExecOnce).
type ExecFunc func(context.Context, ExecRequest) (*ExecResult, error)

// GitTarget is the git/worktree capability of an execution target. Every built-in target
// (local, ssh, docker, remote daemon) gets it by embedding GitOps; use Git(t) to obtain it.
type GitTarget interface {
	GitHead(ctx context.Context, cwd string) (*protocol.GitHeadInfo, error)
	GitStatusSummary(ctx context.Context, cwd string) (*protocol.GitStatusSummary, error)
	ListWorktrees(ctx context.Context, cwd string) (*protocol.WorktreeList, error)
	BranchExists(ctx context.Context, cwd, name string) (bool, error)
	CreateBranch(ctx context.Context, cwd, name, base string) error
	SwitchBranch(ctx context.Context, cwd, branch, base string, create bool) error
	CreateWorktree(ctx context.Context, cwd, branch, base string, newBranch bool) (*protocol.WorktreeInfo, bool, error)
	RemoveWorktree(ctx context.Context, cwd, wtPath string, force bool) error
	DeleteBranch(ctx context.Context, cwd, name string, force bool) error
	WorktreePathFor(repoRoot, branch string) string
}

var _ GitTarget = GitOps{}

// Git returns the git capability of t. Built-in targets implement GitTarget through their
// embedded GitOps; anything else (e.g. a test double) gets a GitOps over its ExecOnce with
// the default target-side worktree root.
func Git(t ExecutionTarget) GitTarget {
	if gt, ok := t.(GitTarget); ok {
		return gt
	}
	return NewGitOps(t.ExecOnce, WorktreeRootForKind(protocol.TargetKind(t.Kind()), ""))
}

// Target-side default worktree roots. They are evaluated by the target's shell, never on
// the server, so `~` means the home directory of whoever runs commands on that target.
const (
	DefaultWorktreeRoot       = "~/.ton618/worktrees"
	DefaultDockerWorktreeRoot = "/tmp/ton618-worktrees"
)

// WorktreeRootForKind picks the worktree root for a target kind. configured (TON618_WORKTREE_ROOT)
// only applies to the server's own local target; remote kinds always use a target-side default.
func WorktreeRootForKind(kind protocol.TargetKind, configured string) string {
	switch kind {
	case protocol.TargetKindDocker:
		return DefaultDockerWorktreeRoot
	case protocol.TargetKindSSH:
		return DefaultWorktreeRoot
	default:
		if c := strings.TrimSpace(configured); c != "" {
			return c
		}
		return DefaultWorktreeRoot
	}
}

// GitOps implements the git/worktree half of ExecutionTarget on top of ExecOnce only.
// Every target kind (local, ssh, docker, remote daemon) embeds one, so building git
// commands, running them, and parsing their output lives in exactly one place and
// never touches the server's own filesystem.
type GitOps struct {
	exec ExecFunc
	// worktreeRoot is a path expression on the target where new worktrees go:
	// an absolute path, or one starting with `~/` / `$HOME/` (expanded by the target's shell).
	worktreeRoot string
}

// NewGitOps builds a GitOps for a target. worktreeRoot is evaluated on the target.
func NewGitOps(exec ExecFunc, worktreeRoot string) GitOps {
	return GitOps{exec: exec, worktreeRoot: strings.TrimSpace(worktreeRoot)}
}

// Errors callers map to HTTP status codes.
var (
	ErrNotGitRepo       = errors.New("not a git repository")
	ErrBranchExists     = errors.New("branch already exists")
	ErrInvalidBranch    = errors.New("invalid branch name")
	ErrWorktreeNotFound = errors.New("worktree not found")
	ErrMainWorktree     = errors.New("cannot remove the main worktree")
)

// GitError carries git's own stderr for a failed command.
type GitError struct {
	Op       string
	ExitCode int
	Stderr   string
}

func (e *GitError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = fmt.Sprintf("exit %d", e.ExitCode)
	}
	return fmt.Sprintf("git %s: %s", e.Op, msg)
}

// gitNoPromptEnv keeps git from ever blocking on a credential/editor prompt.
var gitNoPromptEnv = map[string]string{
	"GIT_TERMINAL_PROMPT": "0",
	"GIT_OPTIONAL_LOCKS":  "0",
}

func (g GitOps) git(ctx context.Context, cwd string, timeout time.Duration, args ...string) (*ExecResult, error) {
	if g.exec == nil {
		return nil, errors.New("git: target has no exec function")
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	res, err := g.exec(ctx, ExecRequest{
		Command: "git",
		Args:    args,
		Cwd:     cwd,
		Env:     gitNoPromptEnv,
		Timeout: timeout,
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("git: empty exec result")
	}
	return res, nil
}

func (g GitOps) gitOK(ctx context.Context, cwd, op string, timeout time.Duration, args ...string) (string, error) {
	res, err := g.git(ctx, cwd, timeout, args...)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", &GitError{Op: op, ExitCode: res.ExitCode, Stderr: res.Stderr}
	}
	return res.Stdout, nil
}

// --- Head -------------------------------------------------------------------

// headProbeScript resolves where a cwd sits in git in a single exec:
// rev-parse (absolute paths) + symbolic-ref + HEAD sha, framed by markers so parsing
// never depends on which command printed what. Exit 0 + "__TON_NOREPO__" for plain folders.
const headProbeScript = `if [ "$(git rev-parse --is-inside-work-tree 2>/dev/null)" != "true" ]; then echo __TON_NOREPO__; exit 0; fi
echo __TON_REV__
git rev-parse --path-format=absolute --show-toplevel --git-common-dir --git-dir 2>/dev/null || git rev-parse --show-toplevel --git-common-dir --git-dir
echo __TON_PREFIX__
git rev-parse --show-prefix
echo __TON_REF__
git symbolic-ref -q HEAD || true
echo __TON_SHA__
git rev-parse -q --verify HEAD || true
echo __TON_END__`

// GitHead reports whether cwd is a git checkout and which repository/worktree/branch it is.
// A missing directory or plain folder returns IsRepo=false with a nil error.
func (g GitOps) GitHead(ctx context.Context, cwd string) (*protocol.GitHeadInfo, error) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil, errors.New("cwd is required")
	}
	// cd inside the script (not ExecRequest.Cwd) so a missing directory behaves the same on
	// every target kind: a clean "not a repo" instead of a spawn error on local targets.
	res, err := g.exec(ctx, ExecRequest{
		Command: "cd " + shellPathExpr(cwd) + " 2>/dev/null || { echo __TON_NOREPO__; exit 0; }\n" + headProbeScript,
		Env:     gitNoPromptEnv,
		Shell:   true,
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("git head: %w", err)
	}
	if res == nil {
		return nil, errors.New("git head: empty exec result")
	}
	return ParseGitHeadProbe(cwd, res.Stdout), nil
}

// ParseGitHeadProbe parses headProbeScript output.
func ParseGitHeadProbe(cwd, out string) *protocol.GitHeadInfo {
	info := &protocol.GitHeadInfo{Cwd: cwd}
	sections := splitMarkers(out)
	if _, ok := sections["__TON_REV__"]; !ok {
		return info
	}
	info.IsRepo = true

	rev := nonEmptyLines(sections["__TON_REV__"])
	if len(rev) >= 1 {
		info.WorktreeRoot = rev[0]
	}
	if len(rev) >= 2 {
		info.CommonDir = resolveAgainst(info.WorktreeRoot, cwd, rev[1])
	}
	if len(rev) >= 3 {
		info.GitDir = resolveAgainst(info.WorktreeRoot, cwd, rev[2])
	}
	if p := nonEmptyLines(sections["__TON_PREFIX__"]); len(p) > 0 {
		info.Prefix = strings.TrimSuffix(p[0], "/")
	}
	if ref := nonEmptyLines(sections["__TON_REF__"]); len(ref) > 0 {
		info.Branch = strings.TrimPrefix(ref[0], "refs/heads/")
	}
	if sha := nonEmptyLines(sections["__TON_SHA__"]); len(sha) > 0 {
		info.Head = sha[0]
	}
	info.Detached = info.Branch == "" && info.Head != ""

	// The primary checkout's .git is the common dir; a linked worktree's git dir lives
	// under <common>/worktrees/<name>.
	if info.CommonDir != "" {
		if path.Base(info.CommonDir) == ".git" {
			info.RepoRoot = path.Dir(info.CommonDir)
		} else {
			info.RepoRoot = info.CommonDir // bare repository
		}
	}
	if info.GitDir != "" && info.CommonDir != "" && path.Clean(info.GitDir) != path.Clean(info.CommonDir) {
		info.IsWorktree = true
	}
	if info.RepoRoot == "" {
		info.RepoRoot = info.WorktreeRoot
	}
	return info
}

func splitMarkers(out string) map[string]string {
	sections := map[string]string{}
	var cur string
	var buf strings.Builder
	flush := func() {
		if cur != "" {
			sections[cur] = buf.String()
		}
		buf.Reset()
	}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "__TON_") && strings.HasSuffix(t, "__") {
			flush()
			cur = t
			continue
		}
		if cur != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	flush()
	return sections
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// resolveAgainst makes a (possibly relative, from old git) path absolute.
func resolveAgainst(toplevel, cwd, p string) string {
	if p == "" || strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	base := cwd
	if base == "" || !strings.HasPrefix(base, "/") {
		base = toplevel
	}
	return path.Clean(path.Join(base, p))
}

// --- Worktrees --------------------------------------------------------------

// ListWorktrees lists the worktrees of the repository containing cwd.
// A plain folder (no .git entry) or a missing one returns IsRepo=false and no worktrees. Any
// other git failure is a GitError: a broken config (also exit 128), a damaged checkout (git says
// "not a git repository" though the folder has a .git entry), or a folder that can't be entered.
// A caller must never mistake an unreadable repository for a plain folder (TON-346).
func (g GitOps) ListWorktrees(ctx context.Context, cwd string) (*protocol.WorktreeList, error) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil, errors.New("cwd is required")
	}
	res, err := g.exec(ctx, ExecRequest{
		Command: "p=" + shellPathExpr(cwd) + `; if [ ! -e "$p" ] && [ ! -L "$p" ]; then echo 'not a git repository: no such folder' >&2; exit 128; fi
cd -- "$p" || exit 1
git worktree list --porcelain -z; rc=$?
if [ "$rc" -ne 0 ] && { [ -e .git ] || [ -L .git ]; }; then echo '` + gitEntryMarker + `' >&2; fi
exit "$rc"`,
		// English messages, so "not a git repository" is recognised on any device locale.
		Env:     withEnv(gitNoPromptEnv, "LC_ALL", "C"),
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("git worktree list: %w", err)
	}
	if res == nil {
		return nil, errors.New("git worktree list: empty exec result")
	}
	if res.ExitCode != 0 {
		if isNotRepoStderr(res.Stderr) && !strings.Contains(res.Stderr, gitEntryMarker) {
			return &protocol.WorktreeList{IsRepo: false, Worktrees: []protocol.WorktreeInfo{}}, nil
		}
		return nil, &GitError{Op: "worktree list", ExitCode: res.ExitCode, Stderr: res.Stderr}
	}
	wts := ParseWorktreePorcelain(res.Stdout)
	list := &protocol.WorktreeList{IsRepo: true, Worktrees: wts}
	if len(wts) > 0 {
		list.MainWorktree = wts[0].Path
	}
	return list, nil
}

// ParseWorktreePorcelain parses `git worktree list --porcelain` output, NUL (-z) or newline separated.
// The first record is the main worktree.
func ParseWorktreePorcelain(out string) []protocol.WorktreeInfo {
	sep := "\n"
	if strings.Contains(out, "\x00") {
		sep = "\x00"
	}
	out = strings.ReplaceAll(out, "\r\n", "\n")
	wts := make([]protocol.WorktreeInfo, 0, 4)
	var cur *protocol.WorktreeInfo
	flush := func() {
		if cur != nil && cur.Path != "" {
			wts = append(wts, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(out, sep) {
		if line == "" {
			flush()
			continue
		}
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			flush()
			cur = &protocol.WorktreeInfo{Path: val}
		case "HEAD":
			if cur != nil {
				cur.Head = val
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(val, "refs/heads/")
			}
		case "detached":
			if cur != nil {
				cur.Detached = true
			}
		case "bare":
			if cur != nil {
				cur.Bare = true
			}
		case "locked":
			if cur != nil {
				cur.Locked = true
				cur.LockedReason = val
			}
		case "prunable":
			if cur != nil {
				cur.Prunable = true
			}
		}
	}
	flush()
	if len(wts) > 0 {
		wts[0].IsMain = true
	}
	return wts
}

// gitEntryMarker is what ListWorktrees adds to git's error when the folder has a .git entry: git
// failed on a checkout, not on a plain folder.
const gitEntryMarker = "the folder has a .git entry: the checkout is damaged or unreadable"

// withEnv is base plus one variable (base is never modified).
func withEnv(base map[string]string, key, value string) map[string]string {
	out := make(map[string]string, len(base)+1)
	for k, v := range base {
		out[k] = v
	}
	out[key] = value
	return out
}

func isNotRepoStderr(stderr string) bool {
	return strings.Contains(strings.ToLower(stderr), "not a git repository")
}

// --- Branches ---------------------------------------------------------------

// BranchExists reports whether refs/heads/<name> exists in the repository containing cwd.
func (g GitOps) BranchExists(ctx context.Context, cwd, name string) (bool, error) {
	if ValidateBranchName(name) != nil {
		return false, nil
	}
	res, err := g.git(ctx, cwd, 5*time.Second, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}

// CreateBranch creates a local branch at base (default HEAD) without switching to it.
func (g GitOps) CreateBranch(ctx context.Context, cwd, name, base string) error {
	if err := ValidateBranchName(name); err != nil {
		return err
	}
	if err := validateRef(base); err != nil {
		return err
	}
	head, err := g.GitHead(ctx, cwd)
	if err != nil {
		return err
	}
	if !head.IsRepo {
		return ErrNotGitRepo
	}
	if exists, err := g.BranchExists(ctx, cwd, name); err != nil {
		return err
	} else if exists {
		return fmt.Errorf("%w: %s", ErrBranchExists, name)
	}
	args := []string{"branch", "--no-track", "--", name}
	if strings.TrimSpace(base) != "" {
		args = append(args, strings.TrimSpace(base))
	}
	_, err = g.gitOK(ctx, cwd, "branch", 10*time.Second, args...)
	return err
}

// SwitchBranch checks out branch in the checkout containing cwd (creating it from base when create=true).
func (g GitOps) SwitchBranch(ctx context.Context, cwd, branch, base string, create bool) error {
	if err := ValidateBranchName(branch); err != nil {
		return err
	}
	if err := validateRef(base); err != nil {
		return err
	}
	// Both values are validated above (never a leading "-"). No "--" here: `git switch` takes no
	// pathspec, and how it treats "--" has changed between git versions.
	args := []string{"switch"}
	if create {
		args = append(args, "--no-track", "-c", branch)
		if strings.TrimSpace(base) != "" {
			args = append(args, strings.TrimSpace(base))
		}
	} else {
		args = append(args, branch)
	}
	_, err := g.gitOK(ctx, cwd, "switch", 20*time.Second, args...)
	return err
}

// --- Worktree create / remove ----------------------------------------------

// WorktreePathFor returns the target-side path expression for a new worktree of repoRoot/branch.
func (g GitOps) WorktreePathFor(repoRoot, branch string) string {
	repoBase := path.Base(strings.TrimRight(repoRoot, "/"))
	if repoBase == "" || repoBase == "." || repoBase == ".." || repoBase == "/" || hasUnsafeRune(repoBase) {
		repoBase = "repo"
	}
	return strings.TrimRight(g.rootOrDefault(), "/") + "/" + repoBase + "/" + SanitizeBranchName(branch)
}

func (g GitOps) rootOrDefault() string {
	if g.worktreeRoot == "" {
		return DefaultWorktreeRoot
	}
	return g.worktreeRoot
}

// shellPathExpr is ShellPathExpr (kept short for the git scripts in this file).
func shellPathExpr(p string) string { return ShellPathExpr(p) }

// CreateWorktree adds a worktree for branch in the repository containing cwd and returns it.
//
//   - An existing worktree already on branch is reused (created=false).
//   - newBranch=true creates branch from base (default HEAD) and fails if it exists.
//   - newBranch=false checks out an existing local branch, or creates it from base
//     (or from origin/<branch> when only the remote has it) if it doesn't exist yet.
func (g GitOps) CreateWorktree(ctx context.Context, cwd, branch, base string, newBranch bool) (*protocol.WorktreeInfo, bool, error) {
	if err := ValidateBranchName(branch); err != nil {
		return nil, false, err
	}
	if err := validateRef(base); err != nil {
		return nil, false, err
	}
	head, err := g.GitHead(ctx, cwd)
	if err != nil {
		return nil, false, err
	}
	if !head.IsRepo {
		return nil, false, ErrNotGitRepo
	}
	list, err := g.ListWorktrees(ctx, cwd)
	if err != nil {
		return nil, false, err
	}
	if !newBranch {
		if wt := findWorktree(list.Worktrees, branch); wt != nil {
			return wt, false, nil
		}
	}

	exists, err := g.BranchExists(ctx, cwd, branch)
	if err != nil {
		return nil, false, err
	}
	if newBranch && exists {
		return nil, false, fmt.Errorf("%w: %s", ErrBranchExists, branch)
	}

	startPoint := strings.TrimSpace(base)
	if !exists && startPoint == "" {
		// Only the remote has it: track nothing, but start from the remote tip.
		if res, err := g.git(ctx, cwd, 5*time.Second, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch); err == nil && res.ExitCode == 0 {
			startPoint = "origin/" + branch
		}
	}

	wtPath := g.WorktreePathFor(head.RepoRoot, branch)
	pathExpr := shellPathExpr(wtPath)
	var add string
	if exists {
		add = `git worktree add -- "$p" ` + ShellQuote(branch)
	} else {
		add = "git worktree add --no-track -b " + ShellQuote(branch) + ` -- "$p"`
		if startPoint != "" {
			add += " " + ShellQuote(startPoint)
		}
	}
	// Different branches can sanitize to the same slug (feat/x vs feat-x) and removed worktrees
	// can leave directories behind: pick the first free "<slug>", "<slug>-2", ... on the target.
	// The new worktree's parent must resolve inside the worktree root, so a symlinked
	// <root>/<repo> can never send it somewhere else (TON-127).
	script := "base=" + pathExpr + "; wroot=" + shellPathExpr(g.rootOrDefault()) +
		`; p="$base"; i=2; while [ -e "$p" ] || [ -L "$p" ]; do p="$base-$i"; i=$((i+1)); done; ` +
		`mkdir -p -- "$(dirname -- "$p")" && r=$(cd -- "$wroot" && pwd -P) && d=$(cd -- "$(dirname -- "$p")" && pwd -P) && ` +
		`case "$d/" in "$r"/*) ;; *) echo "worktree path $p resolves outside the worktree root $r" >&2; exit 3 ;; esac && ` +
		add + ` >&2 && cd -- "$p" && pwd -P`
	res, err := g.exec(ctx, ExecRequest{
		Command: script,
		Cwd:     head.WorktreeRoot,
		Env:     gitNoPromptEnv,
		Shell:   true,
		Timeout: 60 * time.Second,
	})
	if err != nil {
		return nil, false, fmt.Errorf("git worktree add: %w", err)
	}
	if res.ExitCode != 0 {
		return nil, false, &GitError{Op: "worktree add", ExitCode: res.ExitCode, Stderr: res.Stderr}
	}
	resolved := strings.TrimSpace(lastLine(res.Stdout))
	if resolved == "" {
		resolved = wtPath
	}
	if after, err := g.ListWorktrees(ctx, cwd); err == nil {
		for i := range after.Worktrees {
			if after.Worktrees[i].Path == resolved || after.Worktrees[i].Branch == branch {
				wt := after.Worktrees[i]
				return &wt, true, nil
			}
		}
	}
	return &protocol.WorktreeInfo{Path: resolved, Branch: branch}, true, nil
}

// RemoveWorktree removes the linked worktree at wtPath from the repository containing cwd.
func (g GitOps) RemoveWorktree(ctx context.Context, cwd, wtPath string, force bool) error {
	wtPath = strings.TrimSpace(wtPath)
	if wtPath == "" {
		return errors.New("worktree path is required")
	}
	list, err := g.ListWorktrees(ctx, cwd)
	if err != nil {
		return err
	}
	if !list.IsRepo {
		return ErrNotGitRepo
	}
	var match *protocol.WorktreeInfo
	for i := range list.Worktrees {
		if path.Clean(list.Worktrees[i].Path) == path.Clean(wtPath) {
			match = &list.Worktrees[i]
			break
		}
	}
	if match == nil {
		return fmt.Errorf("%w: %s", ErrWorktreeNotFound, wtPath)
	}
	if match.IsMain {
		return ErrMainWorktree
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--", match.Path)
	_, err = g.gitOK(ctx, list.MainWorktree, "worktree remove", 30*time.Second, args...)
	return err
}

// DeleteBranch deletes a local branch in the repository containing cwd (`-d`, or `-D` when force).
func (g GitOps) DeleteBranch(ctx context.Context, cwd, name string, force bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("branch name is required")
	}
	if err := ValidateBranchName(name); err != nil {
		return err
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err := g.gitOK(ctx, cwd, "branch delete", 15*time.Second, "branch", flag, "--", name)
	return err
}

// EnsureWorktree returns the linked worktree for branch, creating branch/worktree as needed.
// It returns "" (no error) when branch is checked out in the repository's main checkout:
// that checkout is the thread's plain cwd, not a worktree, and must never be stored as one.
func (g GitOps) EnsureWorktree(ctx context.Context, repoPath, branch string) (string, error) {
	if strings.TrimSpace(repoPath) == "" {
		return "", errors.New("repoPath is required")
	}
	if strings.TrimSpace(branch) == "" {
		return "", errors.New("branch is required")
	}
	wt, _, err := g.CreateWorktree(ctx, repoPath, branch, "", false)
	if err != nil {
		return "", err
	}
	if wt.IsMain {
		return "", nil
	}
	return wt.Path, nil
}

func findWorktree(wts []protocol.WorktreeInfo, branch string) *protocol.WorktreeInfo {
	for i := range wts {
		if wts[i].Branch == branch && !wts[i].Bare && !wts[i].Prunable {
			wt := wts[i]
			return &wt
		}
	}
	return nil
}

func lastLine(s string) string {
	lines := nonEmptyLines(s)
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// --- Status summary ---------------------------------------------------------

// GitStatusSummary returns a cheap working-tree summary (no diffs) for cwd.
func (g GitOps) GitStatusSummary(ctx context.Context, cwd string) (*protocol.GitStatusSummary, error) {
	res, err := g.git(ctx, cwd, 8*time.Second, "status", "--porcelain=v1", "-z", "-b")
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		if isNotRepoStderr(res.Stderr) {
			return nil, ErrNotGitRepo
		}
		return nil, &GitError{Op: "status", ExitCode: res.ExitCode, Stderr: res.Stderr}
	}
	full := ParseGitPorcelain("", res.Stdout)
	sum := &protocol.GitStatusSummary{
		Branch:   full.Branch,
		Upstream: full.Upstream,
		Ahead:    full.Ahead,
		Behind:   full.Behind,
		Dirty:    full.Dirty,
		Files:    len(full.Files),
	}
	for _, f := range full.Files {
		if f.Status == protocol.GitFileUntracked {
			sum.Untracked++
		} else if f.Staged {
			sum.Staged++
		}
	}
	return sum, nil
}

// FormatGitError renders err for API clients, keeping git's own message.
func FormatGitError(err error) string {
	var ge *GitError
	if errors.As(err, &ge) {
		return ge.Error()
	}
	return err.Error()
}
