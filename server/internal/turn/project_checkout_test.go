package turn

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// TestMain keeps checkouts out of a real /workspace when the tests run on a cloud machine, and
// turns the pre-turn compaction probe off: it would spawn an extra `claude` on the scripted
// stub machines. precompact_test.go turns it on per test.
func TestMain(m *testing.M) {
	checkoutRoot = filepath.Join(os.TempDir(), "ton618-turn-test-no-workspace")
	preTurnCompactor = PreTurnCompactor{}
	os.Exit(m.Run())
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRemoteRepo creates a bare repository with one commit on main and returns its path.
func newRemoteRepo(t *testing.T) string {
	t.Helper()
	requireGit(t)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	runGit(t, root, "init", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	runGit(t, root, "clone", remote, seed)
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", ".")
	runGit(t, seed, "commit", "-m", "init")
	runGit(t, seed, "push", "origin", "HEAD:main")
	return remote
}

func pushCommit(t *testing.T, remote, msg string) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "w")
	runGit(t, filepath.Dir(work), "clone", remote, work)
	runGit(t, work, "commit", "--allow-empty", "-m", msg)
	runGit(t, work, "push", "origin", "HEAD:main")
	return runGit(t, work, "rev-parse", "HEAD")
}

func TestProjectOnTarget(t *testing.T) {
	for name, c := range map[string]struct {
		proj protocol.Project
		want bool
	}{
		"its own computer":                   {protocol.Project{TargetID: "a", Cwd: "/x"}, true},
		"another computer":                   {protocol.Project{TargetID: "b", Cwd: "/x"}, false},
		"in the cloud":                       {protocol.Project{RepoURL: "https://github.com/acme/web.git"}, false},
		"in the cloud, with an older path":   {protocol.Project{RepoURL: "https://github.com/acme/web.git", Cwd: "/x"}, false},
		"an older folder without a computer": {protocol.Project{Cwd: "/x"}, true},
	} {
		if got := projectOnTarget(c.proj, "a"); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestProjectCheckoutPath(t *testing.T) {
	p := protocol.Project{ID: "p1", Name: "skills", Cwd: "/Users/me/dev/skills", RepoURL: "https://github.com/acme/skills.git"}
	if got := ProjectCheckoutPath(p, true); got != "/workspace/skills" {
		t.Fatalf("machine path = %q", got)
	}
	if got := ProjectCheckoutPath(p, false); got != "/Users/me/dev/skills" {
		t.Fatalf("own-target path = %q", got)
	}
	p.Name = "My Project / v2"
	if got := ProjectCheckoutPath(p, true); got != "/workspace/my-project---v2" {
		t.Fatalf("sanitized path = %q", got)
	}
	p.Name = "../.."
	if got := ProjectCheckoutPath(p, true); got != "/workspace/skills" {
		t.Fatalf("unsafe name must fall back to the repo name, got %q", got)
	}
}

func TestSameRepoURL(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"https://github.com/SnowingFox/skills.git", "https://github.com/SnowingFox/skills", true},
		{"git@github.com:SnowingFox/skills.git", "https://github.com/SnowingFox/skills.git", true},
		{"https://x-access-token:abc@GitHub.com/SnowingFox/skills/", "https://github.com/SnowingFox/skills.git", true},
		{"https://github.com/SnowingFox/ton618.git", "https://github.com/SnowingFox/skills.git", false},
		{"/tmp/r/remote.git", "/tmp/r/remote", true},
		{"", "", false},
	} {
		if got := sameRepoURL(tc.a, tc.b); got != tc.want {
			t.Errorf("sameRepoURL(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func machineOpts() checkoutOptions { return checkoutOptions{} }

func TestEnsureProjectCheckoutClonesWhenMissingAndFetchesWhenPresent(t *testing.T) {
	ctx := context.Background()
	remote := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}

	// No writable preferred root (TestMain): the checkout goes under $HOME.
	res, err := ensureProjectCheckout(ctx, m, proj, machineOpts())
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(m.home, "skills"))
	if res.path != want || !res.cloned {
		t.Fatalf("checkout = %+v, want a fresh clone at %q", res, want)
	}
	if b := runGit(t, res.path, "branch", "--show-current"); b != "main" {
		t.Fatalf("checked out %q, want main", b)
	}

	// Present: fetched, so origin/main sees a commit pushed after the clone.
	tip := pushCommit(t, remote, "later")
	res2, err := ensureProjectCheckout(ctx, m, proj, machineOpts())
	if err != nil || res2.path != res.path || res2.cloned {
		t.Fatalf("second ensure = %+v, %v; want %q reused", res2, err, res.path)
	}
	if got := runGit(t, res.path, "rev-parse", "origin/main"); got != tip {
		t.Fatalf("origin/main = %s after ensure, want fetched tip %s", got, tip)
	}
}

func TestEnsureProjectCheckoutAvoidsForeignOrPlainDirectories(t *testing.T) {
	ctx := context.Background()
	remote := newRemoteRepo(t)
	other := newRemoteRepo(t)
	m := newFakeMachineTarget(t)

	// A checkout of another repository under the same name is never used: this project gets
	// its own <name>-<id prefix> directory instead.
	runGit(t, m.home, "clone", other, filepath.Join(m.home, "skills"))
	proj := protocol.Project{ID: "abcdef12-3456", Name: "skills", RepoURL: remote}
	res, err := ensureProjectCheckout(ctx, m, proj, machineOpts())
	if err != nil {
		t.Fatalf("collision not resolved: %v", err)
	}
	if filepath.Base(res.path) != "skills-abcdef12" {
		t.Fatalf("collision path = %q, want .../skills-abcdef12", res.path)
	}
	if got := strings.TrimSpace(runGit(t, res.path, "config", "--get", "remote.origin.url")); got != remote {
		t.Fatalf("alt checkout origin = %q, want %q", got, remote)
	}
	if got := strings.TrimSpace(runGit(t, filepath.Join(m.home, "skills"), "config", "--get", "remote.origin.url")); got != other {
		t.Fatalf("the other project's checkout was touched: %q", got)
	}

	// A plain (non-git) directory under the name is left alone the same way.
	if err := os.MkdirAll(filepath.Join(m.home, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	docs, err := ensureProjectCheckout(ctx, m, protocol.Project{ID: "p2", Name: "docs", RepoURL: remote}, machineOpts())
	if err != nil || filepath.Base(docs.path) != "docs-p2" {
		t.Fatalf("plain directory collision: path=%q err=%v", docs.path, err)
	}
}

func TestEnsureProjectCheckoutOnTargetCachesPerTarget(t *testing.T) {
	ctx := context.Background()
	remote := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	c := NewCoordinator(nil, nil, nil, nil, nil)
	cfg := protocol.ExecutionTarget{ID: "mt", NodeID: "machine-m1", MachineID: "m1"}
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}

	path, err := c.ensureProjectCheckoutOnTarget(ctx, m, cfg, proj)
	if err != nil {
		t.Fatal(err)
	}
	calls := m.callCount()
	again, err := c.ensureProjectCheckoutOnTarget(ctx, m, cfg, proj)
	if err != nil || again != path {
		t.Fatalf("cached ensure = %q, %v", again, err)
	}
	if m.callCount() != calls {
		t.Fatalf("cached ensure ran %d remote execs, want 0", m.callCount()-calls)
	}
	if got := c.cachedProjectCheckout(cfg, proj); got != path {
		t.Fatalf("cachedProjectCheckout = %q, want %q", got, path)
	}
	if got := c.cachedProjectCheckout(protocol.ExecutionTarget{ID: "other", MachineID: "m2"}, proj); got != "/workspace/skills" {
		t.Fatalf("uncached machine fallback = %q", got)
	}
	if _, err := c.ensureProjectCheckoutOnTarget(ctx, m, cfg, protocol.Project{ID: "p2", Name: "x"}); err == nil {
		t.Fatal("project without RepoURL must not be checked out")
	}
}

func TestEnsureProjectCheckoutPrefersWritableWorkspaceRoot(t *testing.T) {
	remote := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	ws := t.TempDir()
	prev := checkoutRoot
	checkoutRoot = ws
	defer func() { checkoutRoot = prev }()

	res, err := ensureProjectCheckout(context.Background(), m, protocol.Project{ID: "p1", Name: "skills", RepoURL: remote}, machineOpts())
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(ws, "skills"))
	if res.path != want {
		t.Fatalf("checkout path = %q, want %q under the workspace root", res.path, want)
	}
}
