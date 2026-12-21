package target_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestParseWorktreePorcelainNULAndNewline(t *testing.T) {
	z := "worktree /repo\x00HEAD aaa\x00branch refs/heads/main\x00\x00" +
		"worktree /wt/feat\x00HEAD bbb\x00branch refs/heads/feat/x\x00locked agent busy\x00\x00" +
		"worktree /wt/det\x00HEAD ccc\x00detached\x00prunable gitdir file points to non-existent location\x00\x00"
	nl := strings.ReplaceAll(z, "\x00", "\n")

	for name, out := range map[string]string{"nul": z, "newline": nl} {
		wts := target.ParseWorktreePorcelain(out)
		if len(wts) != 3 {
			t.Fatalf("%s: expected 3 worktrees, got %+v", name, wts)
		}
		if !wts[0].IsMain || wts[0].Path != "/repo" || wts[0].Branch != "main" || wts[0].Head != "aaa" {
			t.Fatalf("%s: bad main worktree %+v", name, wts[0])
		}
		if wts[1].IsMain || wts[1].Branch != "feat/x" || !wts[1].Locked || wts[1].LockedReason != "agent busy" {
			t.Fatalf("%s: bad linked worktree %+v", name, wts[1])
		}
		if !wts[2].Detached || wts[2].Branch != "" || !wts[2].Prunable {
			t.Fatalf("%s: bad detached worktree %+v", name, wts[2])
		}
	}

	bare := target.ParseWorktreePorcelain("worktree /srv/repo.git\nbare\n\n")
	if len(bare) != 1 || !bare[0].Bare || !bare[0].IsMain {
		t.Fatalf("expected bare main worktree, got %+v", bare)
	}
	if got := target.ParseWorktreePorcelain(""); len(got) != 0 {
		t.Fatalf("expected no worktrees for empty output, got %+v", got)
	}
}

func TestParseGitHeadProbe(t *testing.T) {
	linked := "__TON_REV__\n/wt/repo/feat-x\n/src/repo/.git\n/src/repo/.git/worktrees/feat-x\n" +
		"__TON_PREFIX__\npkg/\n__TON_REF__\nrefs/heads/feat/x\n__TON_SHA__\nabc123\n__TON_END__\n"
	h := target.ParseGitHeadProbe("/wt/repo/feat-x/pkg", linked)
	if !h.IsRepo || !h.IsWorktree || h.RepoRoot != "/src/repo" || h.WorktreeRoot != "/wt/repo/feat-x" ||
		h.Branch != "feat/x" || h.Head != "abc123" || h.Detached || h.Prefix != "pkg" {
		t.Fatalf("unexpected linked worktree head: %+v", h)
	}

	// Old git without --path-format prints relative dirs; resolve them against cwd.
	primary := "__TON_REV__\n/src/repo\n../.git\n../.git\n__TON_PREFIX__\nsub/\n__TON_REF__\n__TON_SHA__\ndef456\n__TON_END__\n"
	h = target.ParseGitHeadProbe("/src/repo/sub", primary)
	if !h.IsRepo || h.IsWorktree || h.RepoRoot != "/src/repo" || h.CommonDir != "/src/repo/.git" ||
		h.Branch != "" || !h.Detached || h.Head != "def456" {
		t.Fatalf("unexpected detached primary head: %+v", h)
	}

	unborn := "__TON_REV__\n/new\n/new/.git\n/new/.git\n__TON_PREFIX__\n\n__TON_REF__\nrefs/heads/main\n__TON_SHA__\n__TON_END__\n"
	h = target.ParseGitHeadProbe("/new", unborn)
	if !h.IsRepo || h.Branch != "main" || h.Head != "" || h.Detached {
		t.Fatalf("unexpected unborn head: %+v", h)
	}

	if h := target.ParseGitHeadProbe("/plain", "__TON_NOREPO__\n"); h.IsRepo {
		t.Fatalf("plain folder must not be a repo: %+v", h)
	}
}

func TestValidateBranchName(t *testing.T) {
	for _, ok := range []string{"main", "feat/x", "fix-1.2", "user/name_part"} {
		if err := target.ValidateBranchName(ok); err != nil {
			t.Fatalf("%q should be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{"", " main", "-rf", "/x", "x/", "a..b", "a b", "x.lock", "a@{1}", "HEAD", "a:b", "a~1", "a\\b"} {
		if err := target.ValidateBranchName(bad); err == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
}

func TestWorktreeRootForKindNeverLeaksServerPathToRemote(t *testing.T) {
	if got := target.WorktreeRootForKind(protocol.TargetKindLocal, "/srv/wt"); got != "/srv/wt" {
		t.Fatalf("local should honour configured root, got %q", got)
	}
	if got := target.WorktreeRootForKind(protocol.TargetKindSSH, "/srv/wt"); got != target.DefaultWorktreeRoot {
		t.Fatalf("ssh must use a target-side root, got %q", got)
	}
	if got := target.WorktreeRootForKind(protocol.TargetKindDocker, "/srv/wt"); got != target.DefaultDockerWorktreeRoot {
		t.Fatalf("docker must use a container-side root, got %q", got)
	}
}

// gitTestTarget returns a LocalTarget isolated from the user's git config and a helper to run git.
func gitTestTarget(t *testing.T) (*target.LocalTarget, string, func(dir string, args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "demo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_TEMPLATE_DIR":    "",
		"GIT_AUTHOR_NAME":     "T",
		"GIT_AUTHOR_EMAIL":    "t@example.com",
		"GIT_COMMITTER_NAME":  "T",
		"GIT_COMMITTER_EMAIL": "t@example.com",
	}
	lt := target.NewLocalTarget(repo, filepath.Join(base, "wt"), env)
	run := func(dir string, args ...string) string {
		t.Helper()
		res, err := lt.ExecOnce(context.Background(), target.ExecRequest{Command: "git", Args: args, Cwd: dir})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("git %v: err=%v stderr=%s", args, err, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout)
	}
	run(repo, "init", "-q", "-b", "main")
	run(repo, "commit", "-q", "--allow-empty", "-m", "init")
	return lt, repo, run
}

func TestGitOpsHeadWorktreesBranchesOnLocalTarget(t *testing.T) {
	lt, repo, run := gitTestTarget(t)
	ctx := context.Background()
	gt := target.Git(lt)

	plain := t.TempDir()
	if h, err := gt.GitHead(ctx, plain); err != nil || h.IsRepo {
		t.Fatalf("plain folder: head=%+v err=%v", h, err)
	}
	if h, err := gt.GitHead(ctx, filepath.Join(plain, "missing")); err != nil || h.IsRepo {
		t.Fatalf("missing dir: head=%+v err=%v", h, err)
	}
	if l, err := gt.ListWorktrees(ctx, plain); err != nil || l.IsRepo || len(l.Worktrees) != 0 {
		t.Fatalf("plain folder worktrees: %+v err=%v", l, err)
	}

	h, err := gt.GitHead(ctx, repo)
	if err != nil || !h.IsRepo || h.Branch != "main" || h.IsWorktree || h.RepoRoot != repo || h.Head == "" {
		t.Fatalf("repo head: %+v err=%v", h, err)
	}

	// CreateBranch does not switch; duplicate is ErrBranchExists; bad names are rejected.
	if err := gt.CreateBranch(ctx, repo, "feat/one", ""); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if err := gt.CreateBranch(ctx, repo, "feat/one", ""); !errors.Is(err, target.ErrBranchExists) {
		t.Fatalf("expected ErrBranchExists, got %v", err)
	}
	if err := gt.CreateBranch(ctx, repo, "-oops", ""); !errors.Is(err, target.ErrInvalidBranch) {
		t.Fatalf("expected ErrInvalidBranch, got %v", err)
	}
	if run(repo, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatal("CreateBranch must not switch the checkout")
	}

	// New worktree on an existing branch, then reuse.
	wt, created, err := gt.CreateWorktree(ctx, repo, "feat/one", "", false)
	if err != nil || !created || wt.Branch != "feat/one" {
		t.Fatalf("CreateWorktree existing branch: %+v created=%v err=%v", wt, created, err)
	}
	again, created2, err := gt.CreateWorktree(ctx, repo, "feat/one", "", false)
	if err != nil || created2 || again.Path != wt.Path {
		t.Fatalf("expected reuse of %s, got %+v created=%v err=%v", wt.Path, again, created2, err)
	}
	if _, _, err := gt.CreateWorktree(ctx, repo, "feat/one", "", true); !errors.Is(err, target.ErrBranchExists) {
		t.Fatalf("newBranch on existing branch must fail, got %v", err)
	}

	// New worktree + new branch from base; HEAD inside reports a linked worktree.
	wt2, _, err := gt.CreateWorktree(ctx, repo, "feat/two", "main", true)
	if err != nil {
		t.Fatalf("CreateWorktree new branch: %v", err)
	}
	h2, err := gt.GitHead(ctx, wt2.Path)
	if err != nil || !h2.IsWorktree || h2.Branch != "feat/two" || h2.RepoRoot != repo || h2.WorktreeRoot != wt2.Path {
		t.Fatalf("linked worktree head: %+v err=%v", h2, err)
	}

	// A different branch that sanitizes to the same slug gets its own directory.
	wt3, _, err := gt.CreateWorktree(ctx, repo, "feat-two", "", false)
	if err != nil || wt3.Path == wt2.Path {
		t.Fatalf("slug collision must get a fresh dir: %+v err=%v", wt3, err)
	}

	list, err := gt.ListWorktrees(ctx, wt2.Path)
	if err != nil || !list.IsRepo || len(list.Worktrees) != 4 || list.MainWorktree != repo {
		t.Fatalf("ListWorktrees: %+v err=%v", list, err)
	}

	// Switch in place in the primary checkout.
	if err := gt.SwitchBranch(ctx, repo, "feat/three", "", true); err != nil {
		t.Fatalf("SwitchBranch create: %v", err)
	}
	if h, _ := gt.GitHead(ctx, repo); h.Branch != "feat/three" {
		t.Fatalf("expected feat/three after switch, got %+v", h)
	}

	// Remove refuses the main worktree and unknown paths; removes a linked one.
	if err := gt.RemoveWorktree(ctx, repo, repo, false); !errors.Is(err, target.ErrMainWorktree) {
		t.Fatalf("expected ErrMainWorktree, got %v", err)
	}
	if err := gt.RemoveWorktree(ctx, repo, "/nope", false); !errors.Is(err, target.ErrWorktreeNotFound) {
		t.Fatalf("expected ErrWorktreeNotFound, got %v", err)
	}
	if err := gt.RemoveWorktree(ctx, repo, wt.Path, false); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree dir should be gone, stat err=%v", err)
	}

	sum, err := gt.GitStatusSummary(ctx, repo)
	if err != nil || sum.Dirty || sum.Branch != "feat/three" {
		t.Fatalf("GitStatusSummary: %+v err=%v", sum, err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if sum, _ := gt.GitStatusSummary(ctx, repo); !sum.Dirty || sum.Untracked != 1 {
		t.Fatalf("expected one untracked file, got %+v", sum)
	}

	// EnsureWorktree (used by thread creation) goes through the same path.
	p, err := lt.EnsureWorktree(ctx, repo, "feat/two")
	if err != nil || p != wt2.Path {
		t.Fatalf("EnsureWorktree reuse: %q err=%v", p, err)
	}

	// A branch checked out in the main checkout is not a worktree: EnsureWorktree must not
	// hand back the repo root (threads would then offer to "remove" the main checkout).
	p, err = lt.EnsureWorktree(ctx, repo, "feat/three") // the primary checkout's branch (switched above)
	if err != nil || p != "" {
		t.Fatalf("EnsureWorktree on the main checkout's branch: want \"\", got %q err=%v", p, err)
	}
}

func TestParseBranchRefsSplitsRemoteOnly(t *testing.T) {
	out := "__CUR__\tfeat/a\nrefs/heads/feat/a\nrefs/heads/main\nrefs/remotes/origin/HEAD\nrefs/remotes/origin/main\nrefs/remotes/origin/release/1\nrefs/remotes/origin/release/1\n"
	got := target.ParseBranchRefs(out)
	if got.Current != "feat/a" || strings.Join(got.Branches, ",") != "feat/a,main" {
		t.Fatalf("local branches: %+v", got)
	}
	if strings.Join(got.RemoteBranches, ",") != "release/1" {
		t.Fatalf("remote-only branches: %+v", got.RemoteBranches)
	}
	unborn := target.ParseBranchRefs("__CUR__\tmain\n")
	if strings.Join(unborn.Branches, ",") != "main" || len(unborn.RemoteBranches) != 0 {
		t.Fatalf("unborn: %+v", unborn)
	}
}

// TON-346 review v2: only "not a git repository" (or a missing folder) is a plain folder. Any
// other git failure, such as a broken config, is an error the caller must not mistake for one.
func TestListWorktreesPlainFolderVersusBrokenRepo(t *testing.T) {
	lt, repo, _ := gitTestTarget(t)
	ctx := context.Background()
	gt := target.Git(lt)

	plain := filepath.Join(filepath.Dir(repo), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if list, err := gt.ListWorktrees(ctx, plain); err != nil || list.IsRepo {
		t.Fatalf("plain folder: list=%+v err=%v, want IsRepo=false and no error", list, err)
	}
	if list, err := gt.ListWorktrees(ctx, filepath.Join(filepath.Dir(repo), "missing")); err != nil || list.IsRepo {
		t.Fatalf("missing folder: list=%+v err=%v, want IsRepo=false and no error", list, err)
	}

	f, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("[broken\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	list, err := gt.ListWorktrees(ctx, repo)
	var ge *target.GitError
	if !errors.As(err, &ge) || ge.ExitCode != 128 || !strings.Contains(ge.Stderr, "bad config") {
		t.Fatalf("broken repo: list=%+v err=%v, want a GitError carrying git's message", list, err)
	}
}

// TON-346 review v3: "not a git repository" from a folder that has a .git entry (a damaged
// checkout: HEAD missing, or a gitfile pointing at missing metadata) is an error, never a plain
// folder. Only a folder without any .git entry is plain.
func TestListWorktreesDamagedCheckoutIsAnError(t *testing.T) {
	lt, repo, run := gitTestTarget(t)
	ctx := context.Background()
	gt := target.Git(lt)
	base := filepath.Dir(repo)

	noHead := filepath.Join(base, "nohead")
	run(base, "clone", "-q", repo, noHead)
	if err := os.Remove(filepath.Join(noHead, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	badGitfile := filepath.Join(base, "badgitfile")
	if err := os.MkdirAll(badGitfile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badGitfile, ".git"), []byte("gitdir: "+filepath.Join(base, "gone", ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{noHead, badGitfile} {
		list, err := gt.ListWorktrees(ctx, dir)
		var ge *target.GitError
		if !errors.As(err, &ge) {
			t.Fatalf("%s: list=%+v err=%v, want a GitError (damaged checkout, not a plain folder)", filepath.Base(dir), list, err)
		}
	}
}
