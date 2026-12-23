package turn_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// machineShellTarget runs every ExecOnce (shell or not) under a temp $HOME, with real git
// worktrees, and records the commands: a stand-in for a cloud machine or a second host.
type machineShellTarget struct {
	stubTarget
	home string
	// python lets ton618's own scripts for the Drive folder run.
	python bool

	mu    sync.Mutex
	execs []target.ExecRequest
	// fail, when set, can answer an exec with a failure instead of running it (TON-212: a
	// flaky upstream).
	fail func(target.ExecRequest) *target.ExecResult
}

func (m *machineShellTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	m.mu.Lock()
	m.execs = append(m.execs, req)
	fail := m.fail
	m.mu.Unlock()
	if fail != nil {
		if res := fail(req); res != nil {
			return res, nil
		}
	}
	var cmd *exec.Cmd
	switch {
	case req.Shell:
		cmd = exec.CommandContext(ctx, "sh", "-c", req.Command)
	case req.Command == "git" || m.python && req.Command == "python3":
		cmd = exec.CommandContext(ctx, req.Command, req.Args...)
	default:
		// Never run host tools (claude, ton618-daemon) from a test.
		return &target.ExecResult{ExitCode: 127, Stderr: req.Command + ": not available in tests"}, nil
	}
	cmd.Dir = m.home
	if req.Cwd != "" {
		cmd.Dir = req.Cwd
	}
	cmd.Env = []string{"HOME=" + m.home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}
	for k, v := range req.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return nil, err
	}
	return &target.ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

func (m *machineShellTarget) EnsureWorktree(ctx context.Context, repoPath, branch string) (string, error) {
	return target.NewGitOps(m.ExecOnce, filepath.Join(m.home, "worktrees")).EnsureWorktree(ctx, repoPath, branch)
}

func (m *machineShellTarget) count(match func(target.ExecRequest) bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.execs {
		if match(r) {
			n++
		}
	}
	return n
}

func isClone(r target.ExecRequest) bool  { return r.Shell && strings.Contains(r.Command, "git clone") }
func isUpload(r target.ExecRequest) bool { return len(r.Stdin) > 0 }

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func bareRemote(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	remote := filepath.Join(root, "skills.git")
	gitT(t, root, "init", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	gitT(t, root, "clone", remote, seed)
	gitT(t, seed, "commit", "--allow-empty", "-m", "init")
	gitT(t, seed, "push", "origin", "HEAD:main")
	return remote
}

// machineTurnFixture: project "skills" lives on local-target; thread th runs on machine target mt.
type machineTurnFixture struct {
	store *memStore
	mach  *machineShellTarget
	coord *turn.Coordinator
	reqs  []harness.TurnRequest
}

func newMachineTurnFixture(t *testing.T, repoURL string, thread protocol.Thread) *machineTurnFixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var -> /private/var
	if err != nil {
		t.Fatal(err)
	}
	f := &machineTurnFixture{store: newMemStore(), mach: &machineShellTarget{home: home}}
	f.store.targets["mt"] = protocol.ExecutionTarget{
		ID: "mt", NodeID: "machine-m1", Name: "m1", Kind: protocol.TargetKindLocal,
		Status: protocol.TargetStatusOnline, DefaultCwd: f.mach.home, MachineID: "m1",
	}
	f.store.projects["p-skills"] = protocol.Project{
		ID: "p-skills", WorkspaceID: "default", Name: "skills", TargetID: "local-target",
		Cwd: "/Users/me/dev/skills", RepoURL: repoURL, DefaultBranch: "main",
	}
	thread.WorkspaceID, thread.Harness, thread.Status = "default", protocol.HarnessClaudeCode, protocol.ThreadStatusIdle
	if thread.TargetID == "" {
		thread.TargetID = "mt"
	}
	f.store.threads[thread.ID] = thread
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			f.reqs = append(f.reqs, req)
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		},
	})
	f.coord = turn.NewCoordinator(f.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: f.mach}}, reg, nil, nil)
	// Auto-titling would otherwise run a harness on the target in the background.
	f.coord.SetTitleGenerator(func(context.Context, protocol.Thread, target.ExecutionTarget, harness.TurnRequest, string) (string, error) {
		return "Test title", nil
	})
	return f
}

func (f *machineTurnFixture) run(t *testing.T, threadID string) harness.TurnRequest {
	t.Helper()

	if _, err := f.coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := f.coord.WaitThreadIdle(context.Background(), threadID); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	if len(f.reqs) == 0 {
		t.Fatal("harness never ran")
	}
	return f.reqs[len(f.reqs)-1]
}

func TestMachineTurnRunsInAProjectCheckoutClonedFromRepoURL(t *testing.T) {
	remote := bareRemote(t)
	f := newMachineTurnFixture(t, remote, protocol.Thread{ID: "th", ProjectID: "p-skills", Title: "Skills"})

	first := f.run(t, "th")
	want, _ := filepath.EvalSymlinks(filepath.Join(f.mach.home, "skills"))
	if first.Cwd != want {
		t.Fatalf("turn cwd = %q, want the checkout %q", first.Cwd, want)
	}
	if got := gitT(t, want, "config", "--get", "remote.origin.url"); got != remote {
		t.Fatalf("checkout origin = %q, want %q", got, remote)
	}
	if n := f.mach.count(isClone); n != 1 {
		t.Fatalf("clones = %d, want 1", n)
	}

	// Later turns reuse the checkout without probing the target again.
	before := f.mach.count(func(r target.ExecRequest) bool { return strings.Contains(r.Command, "state=present") })
	if second := f.run(t, "th"); second.Cwd != want {
		t.Fatalf("second turn cwd = %q", second.Cwd)
	}
	if f.mach.count(isClone) != 1 || f.mach.count(func(r target.ExecRequest) bool { return strings.Contains(r.Command, "state=present") }) != before {
		t.Fatal("second turn re-probed or re-cloned the cached checkout")
	}
}

func TestMachineCrewTurnBranchesAWorktreeOffTheProjectCheckout(t *testing.T) {
	remote := bareRemote(t)
	f := newMachineTurnFixture(t, remote, protocol.Thread{ID: "crew", ProjectID: "p-skills", Title: "Review", Branch: "skills/review"})

	req := f.run(t, "crew")
	checkout, _ := filepath.EvalSymlinks(filepath.Join(f.mach.home, "skills"))
	if req.Cwd == checkout || !strings.HasPrefix(req.Cwd, filepath.Join(f.mach.home, "worktrees")) {
		t.Fatalf("crew cwd = %q, want a worktree under %s", req.Cwd, filepath.Join(f.mach.home, "worktrees"))
	}
	if b := gitT(t, req.Cwd, "branch", "--show-current"); b != "skills/review" {
		t.Fatalf("worktree branch = %q", b)
	}
	if common := gitT(t, req.Cwd, "rev-parse", "--path-format=absolute", "--git-common-dir"); common != filepath.Join(checkout, ".git") {
		t.Fatalf("worktree belongs to %q, want the checkout %q", common, checkout)
	}
	if th, _ := f.store.GetThread(context.Background(), "crew"); th.WorktreePath != req.Cwd {
		t.Fatalf("thread worktree_path = %q, want %q", th.WorktreePath, req.Cwd)
	}
}

// TON-367: this used to run in the machine's default folder.
func TestMachineTurnWithoutRepoURLDoesNotStart(t *testing.T) {
	f := newMachineTurnFixture(t, "", protocol.Thread{ID: "th", ProjectID: "p-skills", Title: "x"})
	ctx := context.Background()
	if _, err := f.coord.StartTurn(ctx, "th", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := f.coord.WaitThreadIdle(ctx, "th"); err != nil {
		t.Fatal(err)
	}
	turns, _ := f.store.ListTurns(ctx, "th")
	if len(f.reqs) != 0 || len(turns) != 1 || turns[0].ErrorCode != turn.ErrorCodeCheckoutFailed || !strings.Contains(turns[0].ErrorMessage, "no Git address") {
		t.Fatalf("started %d times, turns = %+v; want one refused turn", len(f.reqs), turns)
	}
	if f.mach.count(isClone) != 0 {
		t.Fatal("cloned without a RepoURL")
	}
}

func TestProjectsOwnTargetNeverChecksOut(t *testing.T) {
	remote := bareRemote(t)
	own := t.TempDir()
	gitT(t, own, "init")
	f := newMachineTurnFixture(t, remote, protocol.Thread{ID: "th", ProjectID: "p-skills", Title: "x", TargetID: "local-target"})
	p := f.store.projects["p-skills"]
	p.Cwd = own
	f.store.projects["p-skills"] = p

	req := f.run(t, "th")
	if req.Cwd != own {
		t.Fatalf("cwd = %q, want the project's own cwd %q", req.Cwd, own)
	}
	if f.mach.count(isClone) != 0 {
		t.Fatal("cloned on the project's own target")
	}
	if _, ok := req.ExtraEnv["PATH"]; ok {
		t.Fatalf("non-machine target got a PATH override: %q", req.ExtraEnv["PATH"])
	}
}

func TestMachineTurnSyncsTheCLIAndPutsItFirstOnPATH(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	bundle := filepath.Join(t.TempDir(), "cli.js")
	if err := os.WriteFile(bundle, []byte("#!/usr/bin/env node\nconsole.log('ton test');\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := newMachineTurnFixture(t, "", protocol.Thread{ID: "th", Title: "x"})
	f.store.threads["local"] = protocol.Thread{ID: "local", WorkspaceID: "default", TargetID: "local-target", Title: "l",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	f.coord.SetCLIBundlePath(bundle)

	req := f.run(t, "th")
	wrapperDir := filepath.Join(f.mach.home, ".ton618", "bin")
	if !strings.HasPrefix(req.ExtraEnv["PATH"], wrapperDir+":") {
		t.Fatalf("machine turn PATH = %q, want %s first", req.ExtraEnv["PATH"], wrapperDir)
	}
	out, err := exec.Command("sh", "-c", "PATH="+req.ExtraEnv["PATH"]+" HOME="+f.mach.home+" ton").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ton test" {
		t.Fatalf("`ton` on the agent PATH = %q, %v", out, err)
	}
	if n := f.mach.count(isUpload); n != 1 {
		t.Fatalf("uploads = %d, want 1", n)
	}

	f.run(t, "th")
	if n := f.mach.count(isUpload); n != 1 {
		t.Fatalf("unchanged bundle re-uploaded (%d uploads)", n)
	}

	// The local runtime never gets the machine wrapper: its agent has its own copy (TON-370).
	local := f.run(t, "local")
	copies := filepath.Join(f.mach.home, ".ton618", "agent-cli") + "/"
	if p := local.ExtraEnv["PATH"]; !strings.HasPrefix(p, copies) || strings.Contains(p, wrapperDir) {
		t.Fatalf("local turn PATH = %q, want a copy under %s first and no machine wrapper", p, copies)
	}
}
