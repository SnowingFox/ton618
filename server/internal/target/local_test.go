package target_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestLocalTargetExecOnceAndStream(t *testing.T) {
	lt := target.NewLocalTarget(t.TempDir(), filepath.Join(t.TempDir(), "wt"), nil)

	ctx := context.Background()
	health := lt.CheckHealth(ctx)
	if !health.Healthy {
		t.Fatalf("expected healthy local target: %+v", health)
	}

	res, err := lt.ExecOnce(ctx, target.ExecRequest{
		Command: "printf 'hello-%s' \"$TEST_VAR\"",
		Shell:   true,
		Env:     map[string]string{"TEST_VAR": "ton618"},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ExecOnce: %v", err)
	}
	if res.ExitCode != 0 || res.Stdout != "hello-ton618" {
		t.Fatalf("unexpected ExecOnce result: %+v", res)
	}

	proc, err := lt.ExecStream(ctx, target.ExecRequest{Command: "cat"})
	if err != nil {
		t.Fatalf("ExecStream: %v", err)
	}
	if _, err := io.WriteString(proc.Stdin, "stream-payload\n"); err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	_ = proc.Stdin.Close()

	outBytes, err := io.ReadAll(proc.Stdout)
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("proc.Wait: %v", err)
	}
	if string(outBytes) != "stream-payload\n" {
		t.Fatalf("unexpected stream output: %q", string(outBytes))
	}

	sleepProc, err := lt.ExecStream(ctx, target.ExecRequest{Command: "sleep", Args: []string{"30"}})
	if err != nil {
		t.Fatalf("ExecStream sleep: %v", err)
	}
	start := time.Now()
	if err := sleepProc.Cancel(); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	_ = sleepProc.Wait()
	if time.Since(start) > 3*time.Second {
		t.Fatalf("Cancel took too long: %v", time.Since(start))
	}
}

func TestLocalTargetStripsServerPrivateEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://secret-live-db/ton618")
	t.Setenv("TON618_INHERITED_LISTENER_FD", "3")
	t.Setenv("TON618_LOCAL_SECRET_FILE", "/tmp/secret")
	t.Setenv("TON618_INHERITED_MACHINE_LISTENER_FD", "5")
	t.Setenv("TON618_INHERITED_MACHINE_ADDR", "127.0.0.1:1")

	lt := target.NewLocalTarget(t.TempDir(), filepath.Join(t.TempDir(), "wt"), nil)
	ctx := context.Background()

	res, err := lt.ExecOnce(ctx, target.ExecRequest{
		Command: "printf '%s|%s|%s%s%s' \"$DATABASE_URL\" \"$TON618_INHERITED_LISTENER_FD\" \"$TON618_LOCAL_SECRET_FILE\" \"$TON618_INHERITED_MACHINE_LISTENER_FD\" \"$TON618_INHERITED_MACHINE_ADDR\"",
		Shell:   true,
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ExecOnce: %v", err)
	}
	if res.Stdout != "||" {
		t.Fatalf("expected server-private env vars stripped, got %q", res.Stdout)
	}

	// Explicit per-request overrides must still pass through.
	res2, err := lt.ExecOnce(ctx, target.ExecRequest{
		Command: "printf '%s' \"$DATABASE_URL\"",
		Shell:   true,
		Env:     map[string]string{"DATABASE_URL": "postgres://explicit-test/db"},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ExecOnce override: %v", err)
	}
	if res2.Stdout != "postgres://explicit-test/db" {
		t.Fatalf("expected explicit override to win, got %q", res2.Stdout)
	}
}

func TestLocalTargetGitAndWorktreeAndListFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}

	repoDir := t.TempDir()
	wtRoot := filepath.Join(t.TempDir(), "worktrees")
	// Isolate from global/system git templates & hooks (e.g. corporate commit hooks creating untracked dirs)
	isolatedGitEnv := map[string]string{
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_TEMPLATE_DIR":    "",
	}
	lt := target.NewLocalTarget(repoDir, wtRoot, isolatedGitEnv)
	ctx := context.Background()

	runGit := func(args ...string) {
		t.Helper()
		res, err := lt.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: args, Cwd: repoDir})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("git %v failed: err=%v exit=%v stderr=%s", args, err, res.ExitCode, res.Stderr)
		}
	}

	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# ton618\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial commit")

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# ton618\nupdated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := lt.ListFiles(ctx, repoDir, "note", 50)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 1 || files[0] != "notes.txt" {
		t.Fatalf("expected [notes.txt], got %v", files)
	}

	gs, err := lt.GitStatusAndDiff(ctx, repoDir)
	if err != nil {
		t.Fatalf("GitStatusAndDiff: %v", err)
	}
	if !gs.IsRepo || gs.Branch != "main" || !gs.Dirty || len(gs.Files) != 2 || gs.TotalAdditions != 1 {
		t.Fatalf("unexpected GitStatusAndDiff: %+v", gs)
	}
	if len(gs.Diffs) != 1 || gs.Diffs[0].Path != "README.md" || !strings.Contains(gs.Diffs[0].Patch, "+updated") {
		t.Fatalf("expected per-file unified diff for README.md, got: %+v", gs.Diffs)
	}

	wtPath1, err := lt.EnsureWorktree(ctx, repoDir, "feat/cool-branch")
	if err != nil {
		t.Fatalf("EnsureWorktree create: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath1, "README.md")); err != nil {
		t.Fatalf("expected README.md in worktree %s: %v", wtPath1, err)
	}
	wtPath2, err := lt.EnsureWorktree(ctx, repoDir, "feat/cool-branch")
	if err != nil {
		t.Fatalf("EnsureWorktree reuse: %v", err)
	}
	if filepath.Clean(wtPath1) != filepath.Clean(wtPath2) {
		t.Fatalf("expected EnsureWorktree to reuse %s, got %s", wtPath1, wtPath2)
	}
}

func TestAuthStatusParsers(t *testing.T) {
	status, _ := target.ParseClaudeAuthStatus(`{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}`, "")
	if status != protocol.AuthStateSubscription {
		t.Fatalf("expected subscription, got %s", status)
	}
	status, _ = target.ParseClaudeAuthStatus(`{"loggedIn":true,"authMethod":"api_key"}`, "")
	if status != protocol.AuthStateAPIKey {
		t.Fatalf("expected api_key, got %s", status)
	}
	status, _ = target.ParseClaudeAuthStatus(`{"loggedIn":false}`, "")
	if status != protocol.AuthStateSignedOut {
		t.Fatalf("expected signed_out, got %s", status)
	}

	status, _ = target.ParseCodexLoginStatus("Logged in using ChatGPT\n", "")
	if status != protocol.AuthStateSubscription {
		t.Fatalf("expected subscription, got %s", status)
	}
	status, _ = target.ParseCodexLoginStatus("Logged in using API key", "")
	if status != protocol.AuthStateAPIKey {
		t.Fatalf("expected api_key, got %s", status)
	}
}

func TestLocalTargetListDirsListBranchesAndCloneRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}

	fakeHome := t.TempDir()
	devDir := filepath.Join(fakeHome, "dev")
	projDir := filepath.Join(fakeHome, "projects")
	plainDir := filepath.Join(devDir, "aaa-notes")
	repoAlpha := filepath.Join(devDir, "ton618-alpha")
	nestedGroup := filepath.Join(devDir, "org")
	nestedRepo := filepath.Join(nestedGroup, "ton-nested")
	originBare := filepath.Join(t.TempDir(), "origin.git")

	for _, d := range []string{plainDir, repoAlpha, nestedRepo, projDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	isolatedEnv := map[string]string{
		"HOME":                fakeHome,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_TEMPLATE_DIR":    "",
	}
	lt := target.NewLocalTarget(fakeHome, filepath.Join(t.TempDir(), "wt"), isolatedEnv)
	ctx := context.Background()

	runGit := func(cwd string, args ...string) {
		t.Helper()
		res, err := lt.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: args, Cwd: cwd})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("git %v in %s failed: err=%v exit=%v stderr=%s", args, cwd, err, res.ExitCode, res.Stderr)
		}
	}

	// Initialize bare remote and local git repos.
	runGit(filepath.Dir(originBare), "init", "--bare", originBare)

	runGit(repoAlpha, "init", "-b", "main")
	runGit(repoAlpha, "config", "user.email", "test@example.com")
	runGit(repoAlpha, "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repoAlpha, "README.md"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoAlpha, "add", "README.md")
	runGit(repoAlpha, "commit", "-m", "init")
	runGit(repoAlpha, "remote", "add", "origin", originBare)
	runGit(repoAlpha, "push", "-u", "origin", "main")
	runGit(repoAlpha, "checkout", "-b", "feat/ui-picker")
	if err := os.WriteFile(filepath.Join(repoAlpha, "picker.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoAlpha, "add", "picker.txt")
	runGit(repoAlpha, "commit", "-m", "feat picker")
	runGit(repoAlpha, "push", "-u", "origin", "feat/ui-picker")

	runGit(nestedRepo, "init", "-b", "develop")
	runGit(nestedRepo, "config", "user.email", "test@example.com")
	runGit(nestedRepo, "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(nestedRepo, "README.md"), []byte("nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(nestedRepo, "add", "README.md")
	runGit(nestedRepo, "commit", "-m", "init nested")

	// 1. Empty query: scans $HOME/dev etc up to depth 2, git repos sorted first!
	defaultDirs, err := lt.ListDirs(ctx, "", 25)
	if err != nil {
		t.Fatalf("ListDirs empty query: %v", err)
	}
	if len(defaultDirs) < 3 {
		t.Fatalf("expected >= 3 dirs from empty query, got %+v", defaultDirs)
	}
	if !defaultDirs[0].IsGitRepo {
		t.Fatalf("expected git repos sorted first, got %+v", defaultDirs)
	}
	foundAlpha, foundNested := false, false
	for _, d := range defaultDirs {
		if d.Name == "ton618-alpha" && d.IsGitRepo && d.CurrentBranch == "feat/ui-picker" {
			foundAlpha = true
		}
		if d.Name == "ton-nested" && d.IsGitRepo && d.CurrentBranch == "develop" {
			foundNested = true
		}
	}
	if !foundAlpha || !foundNested {
		t.Fatalf("expected ton618-alpha (feat/ui-picker) and ton-nested (develop) in %+v", defaultDirs)
	}

	// 2. Path prefix query with `~/`: lists siblings matching basename case-insensitively.
	tildeDirs, err := lt.ListDirs(ctx, "~/dev/TON", 10)
	if err != nil {
		t.Fatalf("ListDirs ~/dev/TON: %v", err)
	}
	if len(tildeDirs) != 1 || tildeDirs[0].Name != "ton618-alpha" || !tildeDirs[0].IsGitRepo {
		t.Fatalf("expected [ton618-alpha] for ~/dev/TON, got %+v", tildeDirs)
	}

	// 3. Trailing slash path query: lists direct children of directory.
	childDirs, err := lt.ListDirs(ctx, devDir+"/", 10)
	if err != nil {
		t.Fatalf("ListDirs trailing slash: %v", err)
	}
	if len(childDirs) != 3 {
		t.Fatalf("expected 3 direct children of devDir, got %+v", childDirs)
	}
	if !childDirs[0].IsGitRepo || childDirs[0].Name != "ton618-alpha" {
		t.Fatalf("expected git repo first among children, got %+v", childDirs)
	}

	// 4. Bare keyword query: searches $HOME/dev and $HOME up to depth 2.
	kwDirs, err := lt.ListDirs(ctx, "ton", 10)
	if err != nil {
		t.Fatalf("ListDirs keyword: %v", err)
	}
	if len(kwDirs) != 2 {
		t.Fatalf("expected 2 matches for keyword 'ton', got %+v", kwDirs)
	}

	// 5. ListBranches: returns current branch and deduplicated local + origin branches without HEAD.
	branchList, err := lt.ListBranches(ctx, repoAlpha)
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	if branchList.Current != "feat/ui-picker" {
		t.Fatalf("expected current branch feat/ui-picker, got %+v", branchList)
	}
	seen := make(map[string]int)
	for _, b := range branchList.Branches {
		seen[b]++
		if b == "HEAD" || strings.HasPrefix(b, "origin/") {
			t.Fatalf("unexpected branch entry %q in %+v", b, branchList.Branches)
		}
	}
	if seen["main"] != 1 || seen["feat/ui-picker"] != 1 {
		t.Fatalf("expected deduplicated main and feat/ui-picker, got %+v", branchList.Branches)
	}

	// 6. CloneRepo: clones new destination, and reuses cleanly when dest/.git already exists.
	cloneDest := filepath.Join(fakeHome, "dev", "cloned-repo")
	clonedPath1, err := target.CloneRepo(ctx, lt, originBare, cloneDest, "main")
	if err != nil {
		t.Fatalf("CloneRepo fresh: %v", err)
	}
	if _, err := os.Stat(filepath.Join(clonedPath1, "README.md")); err != nil {
		t.Fatalf("expected README.md in cloned repo %s: %v", clonedPath1, err)
	}
	clonedPath2, err := target.CloneRepo(ctx, lt, originBare, cloneDest, "main")
	if err != nil {
		t.Fatalf("CloneRepo reuse: %v", err)
	}
	if filepath.Clean(clonedPath1) != filepath.Clean(clonedPath2) {
		t.Fatalf("expected CloneRepo reuse to return %s, got %s", clonedPath1, clonedPath2)
	}
}

// TON-127: every TON618_* secret of the server/daemon process stays out of target commands, not
// only the fixed list; a turn's own TON618_TOKEN still arrives through the request's Env.
func TestLocalTargetStripsTon618Secrets(t *testing.T) {
	for _, k := range []string{"TON618_SECRET_KEY", "TON618_GITHUB_APP_PRIVATE_KEY", "TON618_SMTP_PASS", "TON618_SETUP_KEY", "TON618_R2_SECRET_ACCESS_KEY", "TON618_STORAGE_S3_SECRET_ACCESS_KEY", "TON618_STORAGE_S3_SESSION_TOKEN", "STRIPE_SECRET_KEY", "TON618_TOKEN"} {
		t.Setenv(k, "leak-"+k)
	}
	t.Setenv("TON618_API_URL", "http://keep")
	lt := target.NewLocalTarget(t.TempDir(), filepath.Join(t.TempDir(), "wt"), nil)
	res, err := lt.ExecOnce(context.Background(), target.ExecRequest{
		Command: `env | grep -E '^(TON618_|STRIPE_)' | sort | tr '\n' ' '`,
		Shell:   true,
		Env:     map[string]string{"TON618_TOKEN": "turn-token"},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Stdout, "leak-") {
		t.Fatalf("server secrets reached the target command: %s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "TON618_API_URL=http://keep") || !strings.Contains(res.Stdout, "TON618_TOKEN=turn-token") {
		t.Fatalf("non-secret / explicit env lost: %s", res.Stdout)
	}
}

// TON-127: a new worktree can never land outside the worktree root through a symlinked
// <root>/<repo> directory (e.g. pointing at another member's checkout).
func TestCreateWorktreeRefusesSymlinkedRepoDirOutsideRoot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}
	base := t.TempDir()
	repo := filepath.Join(base, "app")
	run := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(repo, "init", "-q", "-b", "main")
	run(repo, "commit", "-q", "--allow-empty", "-m", "init")

	root := filepath.Join(base, "wt")
	elsewhere := filepath.Join(base, "someone-else")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(root, "app")); err != nil {
		t.Fatal(err)
	}
	lt := target.NewLocalTarget(repo, root, nil)
	_, _, err := lt.CreateWorktree(context.Background(), repo, "feat/x", "", true)
	if err == nil || !strings.Contains(err.Error(), "outside the worktree root") {
		t.Fatalf("CreateWorktree through a symlinked repo dir: err = %v", err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("worktree was created outside the root: %v", entries)
	}

	// Without the symlink the same call works and stays under the root.
	if err := os.Remove(filepath.Join(root, "app")); err != nil {
		t.Fatal(err)
	}
	wt, created, err := lt.CreateWorktree(context.Background(), repo, "feat/x", "", true)
	if err != nil || !created {
		t.Fatalf("CreateWorktree: %v", err)
	}
	realRoot, _ := filepath.EvalSymlinks(root)
	if !strings.HasPrefix(wt.Path, realRoot+string(os.PathSeparator)) {
		t.Fatalf("worktree %q is not under %q", wt.Path, realRoot)
	}
}

// TON-127: branch names that are options or not refs never reach git.
func TestGitOpsRefusesHostileBranchesAndRefs(t *testing.T) {
	ran := 0
	g := target.NewGitOps(func(context.Context, target.ExecRequest) (*target.ExecResult, error) {
		ran++
		return &target.ExecResult{}, nil
	}, "/tmp/wt")
	ctx := context.Background()
	for _, b := range []string{"--orphan", "-D", "a..b", "a b", "x\nid", "@", "a‮b"} {
		if err := g.CreateBranch(ctx, "/repo", b, ""); err == nil {
			t.Errorf("CreateBranch(%q) accepted", b)
		}
		if err := g.SwitchBranch(ctx, "/repo", b, "", false); err == nil {
			t.Errorf("SwitchBranch(%q) accepted", b)
		}
		if _, _, err := g.CreateWorktree(ctx, "/repo", b, "", true); err == nil {
			t.Errorf("CreateWorktree(%q) accepted", b)
		}
		if err := g.DeleteBranch(ctx, "/repo", b, true); err == nil {
			t.Errorf("DeleteBranch(%q) accepted", b)
		}
		if ok, _ := g.BranchExists(ctx, "/repo", b); ok {
			t.Errorf("BranchExists(%q) = true", b)
		}
	}
	for _, base := range []string{"--orphan", "-x", "main\nid", "a b"} {
		if err := g.SwitchBranch(ctx, "/repo", "ok", base, true); err == nil {
			t.Errorf("SwitchBranch base %q accepted", base)
		}
	}
	if ran != 0 {
		t.Fatalf("%d git commands ran for hostile input", ran)
	}
}

// TON-194: folders picked in the browser keep their "~/…" form; the local target runs there.
func TestLocalTargetExpandsHomeInCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "dev", "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := &target.LocalTarget{}
	res, err := l.ExecOnce(context.Background(), target.ExecRequest{Command: "pwd", Shell: true, Cwd: "~/dev/web"})
	if err != nil {
		t.Fatalf("exec in ~/dev/web: %v", err)
	}
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(res.Stdout))
	want, _ := filepath.EvalSymlinks(filepath.Join(home, "dev", "web"))
	if got != want {
		t.Fatalf("pwd = %q, want %q", got, want)
	}
	res, err = l.ExecOnce(context.Background(), target.ExecRequest{Command: "pwd", Shell: true, Cwd: "~"})
	if err != nil {
		t.Fatalf("exec in ~: %v", err)
	}
	got, _ = filepath.EvalSymlinks(strings.TrimSpace(res.Stdout))
	if want, _ := filepath.EvalSymlinks(home); got != want {
		t.Fatalf("pwd in ~ = %q, want %q", got, want)
	}
}
