package turn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// fakeMachineTarget runs ExecOnce with sh under a temp $HOME (a stand-in for a cloud machine)
// and records every command.
type fakeMachineTarget struct {
	home string
	path string // PATH the machine's commands run with

	mu    sync.Mutex
	calls []target.ExecRequest
}

func newFakeMachineTarget(t *testing.T) *fakeMachineTarget {
	t.Helper()
	return &fakeMachineTarget{home: t.TempDir(), path: os.Getenv("PATH")}
}

func (f *fakeMachineTarget) Kind() string { return string(protocol.TargetKindLocal) }
func (f *fakeMachineTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (f *fakeMachineTarget) ExecStream(context.Context, target.ExecRequest) (*target.StreamProcess, error) {
	return nil, errors.New("unused")
}
func (f *fakeMachineTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (f *fakeMachineTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (f *fakeMachineTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (f *fakeMachineTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{}, nil
}
func (f *fakeMachineTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (f *fakeMachineTarget) EnsureWorktree(ctx context.Context, repoPath, branch string) (string, error) {
	return target.NewGitOps(f.ExecOnce, filepath.Join(f.home, "worktrees")).EnsureWorktree(ctx, repoPath, branch)
}

func (f *fakeMachineTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	var cmd *exec.Cmd
	switch {
	case req.Shell:
		cmd = exec.CommandContext(ctx, "sh", "-c", req.Command)
	case req.Command == "git":
		cmd = exec.CommandContext(ctx, req.Command, req.Args...)
	default:
		// Never run host tools (claude, ton618-daemon) from a test.
		return &target.ExecResult{ExitCode: 127, Stderr: req.Command + ": not available in tests"}, nil
	}
	cmd.Dir = f.home
	if req.Cwd != "" {
		cmd.Dir = req.Cwd
	}
	cmd.Env = []string{"HOME=" + f.home, "PATH=" + f.path, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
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

func (f *fakeMachineTarget) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// uploads counts install execs (the ones that carried the bundle on stdin).
func (f *fakeMachineTarget) uploads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if len(c.Stdin) > 0 {
			n++
		}
	}
	return n
}

func writeBundle(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	// Distinct mtimes so the source notices a rewrite even on coarse-mtime filesystems.
	future := time.Now().Add(time.Duration(len(body)) * time.Second)
	_ = os.Chtimes(path, future, future)
}

const testBundleV1 = "#!/usr/bin/env node\nconsole.log('ton v1');\n"
const testBundleV2 = "#!/usr/bin/env node\nconsole.log('ton v2');\n"

func requireNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
}

func TestSyncCLIToMachineUploadsOnceSkipsWhenHashMatchesAndReuploadsOnChange(t *testing.T) {
	requireNode(t)
	ctx := context.Background()
	bundle := filepath.Join(t.TempDir(), "apps", "cli", "dist", "cli.js")
	writeBundle(t, bundle, testBundleV1)

	c := NewCoordinator(nil, nil, nil, nil, nil)
	c.SetCLIBundlePath(bundle)
	m := newFakeMachineTarget(t)
	cfg := protocol.ExecutionTarget{ID: "mt", NodeID: "machine-m1", MachineID: "m1"}

	// The ton probe cached "no ton" before the sync; an upload must drop that.
	c.tonProbe.cache = map[string]tonProbeEntry{"mt": {ok: false, at: time.Now()}}

	p1, err := c.syncCLIToMachine(ctx, m, cfg, "epoch-1")
	if err != nil {
		t.Fatalf("first sync: %v", err)
	}
	if m.uploads() != 1 {
		t.Fatalf("uploads after first sync = %d, want 1", m.uploads())
	}
	if _, ok := c.tonProbe.cache["mt"]; ok {
		t.Fatal("ton probe cache not invalidated after upload")
	}
	if p1.home != m.home {
		t.Fatalf("cli path home = %q, want %q", p1.home, m.home)
	}
	out, err := exec.Command(filepath.Join(m.home, ".ton618", "bin", "ton")).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ton v1" {
		t.Fatalf("wrapper run = %q, %v; want ton v1", out, err)
	}
	sha, _ := os.ReadFile(filepath.Join(m.home, ".ton618", "cli", ".sha256"))
	b1, _ := c.cliBundle.current()
	if strings.TrimSpace(string(sha)) != b1.sha {
		t.Fatalf("marker = %q, want %q", sha, b1.sha)
	}
	if link, err := os.Readlink(filepath.Join(m.home, ".local", "bin", "ton")); err != nil || link != filepath.Join(m.home, ".ton618", "bin", "ton") {
		t.Fatalf("~/.local/bin/ton -> %q (%v), want the wrapper", link, err)
	}

	// Same bundle: no remote exec at all.
	before := m.callCount()
	p2, err := c.syncCLIToMachine(ctx, m, cfg, "epoch-1")
	if err != nil || p2 != p1 {
		t.Fatalf("second sync = %+v, %v; want %+v", p2, err, p1)
	}
	if m.callCount() != before {
		t.Fatalf("cached sync ran %d remote execs, want 0", m.callCount()-before)
	}

	// A reconnected machine whose marker still matches: probed once, not re-uploaded.
	if _, err := c.syncCLIToMachine(ctx, m, cfg, "epoch-2"); err != nil {
		t.Fatal(err)
	}
	if m.uploads() != 1 || m.callCount() != before+1 {
		t.Fatalf("reconnect: uploads=%d calls=%d, want 1 upload and one probe", m.uploads(), m.callCount()-before)
	}

	// The bundle changes on disk (make build-cli): re-uploaded on the next turn.
	writeBundle(t, bundle, testBundleV2)
	if _, err := c.syncCLIToMachine(ctx, m, cfg, "epoch-2"); err != nil {
		t.Fatalf("sync after rebuild: %v", err)
	}
	if m.uploads() != 2 {
		t.Fatalf("uploads after rebuild = %d, want 2", m.uploads())
	}
	out, err = exec.Command(filepath.Join(m.home, ".ton618", "bin", "ton")).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ton v2" {
		t.Fatalf("wrapper after rebuild = %q, %v; want ton v2", out, err)
	}

	// The bundle is deleted mid-rebuild: the last good one stays current (no churn).
	_ = os.Remove(bundle)
	before = m.callCount()
	if _, err := c.syncCLIToMachine(ctx, m, cfg, "epoch-2"); err != nil {
		t.Fatal(err)
	}
	if m.callCount() != before {
		t.Fatal("missing bundle file must not trigger remote execs")
	}
}

func TestSyncCLIToMachineRefusesABundleThatDoesNotStart(t *testing.T) {
	requireNode(t)
	ctx := context.Background()
	bundle := filepath.Join(t.TempDir(), "cli.js")
	writeBundle(t, bundle, testBundleV1)
	c := NewCoordinator(nil, nil, nil, nil, nil)
	c.SetCLIBundlePath(bundle)
	m := newFakeMachineTarget(t)
	cfg := protocol.ExecutionTarget{ID: "mt", MachineID: "m1"}
	if _, err := c.syncCLIToMachine(ctx, m, cfg, "e"); err != nil {
		t.Fatal(err)
	}

	writeBundle(t, bundle, "#!/usr/bin/env node\nimport 'definitely-not-installed-pkg';\n")
	p, err := c.syncCLIToMachine(ctx, m, cfg, "e")
	if err == nil {
		t.Fatal("broken bundle installed without error")
	}
	if p.home != m.home {
		t.Fatal("a failed upgrade must keep the working wrapper on PATH")
	}
	out, runErr := exec.Command(filepath.Join(m.home, ".ton618", "bin", "ton")).CombinedOutput()
	if runErr != nil || strings.TrimSpace(string(out)) != "ton v1" {
		t.Fatalf("wrapper after refused upgrade = %q, %v; want the old ton v1", out, runErr)
	}
	// Not retried on every turn.
	before := m.callCount()
	if _, err := c.syncCLIToMachine(ctx, m, cfg, "e"); err != nil {
		t.Fatalf("retry within the backoff should be silent, got %v", err)
	}
	if m.callCount() != before {
		t.Fatal("failed bundle retried immediately")
	}
}

func TestSyncCLIToMachineWithoutBundleIsNoop(t *testing.T) {
	c := NewCoordinator(nil, nil, nil, nil, nil)
	m := newFakeMachineTarget(t)
	p, err := c.syncCLIToMachine(context.Background(), m, protocol.ExecutionTarget{ID: "mt", MachineID: "m1"}, "e")
	if err != nil || p != (machineCLIPath{}) || m.callCount() != 0 {
		t.Fatalf("no bundle: path=%+v err=%v calls=%d; want a no-op", p, err, m.callCount())
	}
	c.SetCLIBundlePath(filepath.Join(t.TempDir(), "missing.js"))
	if _, err := c.syncCLIToMachine(context.Background(), m, protocol.ExecutionTarget{ID: "mt", MachineID: "m1"}, "e"); err != nil || m.callCount() != 0 {
		t.Fatalf("unbuilt bundle: err=%v calls=%d; want a no-op", err, m.callCount())
	}
}

func TestMachineCLIWrapperContent(t *testing.T) {
	w := machineCLIWrapper("/home/user/")
	for _, want := range []string{
		"#!/bin/sh\n",
		"cli='/home/user/.ton618/cli/cli.js'\n",
		`[ -f "$cli" ] || cli=/opt/ton618/cli/cli.js` + "\n",
		`exec node "$cli" "$@"` + "\n",
	} {
		if !strings.Contains(w, want) {
			t.Fatalf("wrapper missing %q:\n%s", want, w)
		}
	}
	script := cliInstallScript("abc", w)
	for _, want := range []string{
		`printf '%s\n' 'abc' > "$d/.sha256"`,
		`mv -f "$next" "$d/cli.js"`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("install script missing %q", want)
		}
	}
	// TON-347: the bundle is self-contained; no image ships /opt/ton618/cli/node_modules.
	if strings.Contains(script, "node_modules") {
		t.Fatalf("install script still links node_modules:\n%s", script)
	}
}

func TestMachineAgentPathPrependsWrapperDirOnce(t *testing.T) {
	got := machineAgentPath("/home/user", "/opt/ton618/bin:/home/user/.ton618/bin:/usr/bin")
	if got != "/home/user/.ton618/bin:/opt/ton618/bin:/usr/bin" {
		t.Fatalf("agent PATH = %q", got)
	}
	if machineAgentPath("", "/usr/bin") != "" || machineAgentPath("/h", "") != "" {
		t.Fatal("unknown HOME or PATH must leave PATH alone")
	}

	env := map[string]string{}
	machineCLIPath{home: "/home/user", path: "/opt/ton618/bin:/usr/bin"}.apply(env)
	if env["PATH"] != "/home/user/.ton618/bin:/opt/ton618/bin:/usr/bin" {
		t.Fatalf("apply without PATH = %q", env["PATH"])
	}
	env = map[string]string{"PATH": "/custom/bin:/usr/bin"}
	machineCLIPath{home: "/home/user", path: "/opt/ton618/bin"}.apply(env)
	if env["PATH"] != "/home/user/.ton618/bin:/custom/bin:/usr/bin" {
		t.Fatalf("apply over an explicit PATH = %q", env["PATH"])
	}
	env = map[string]string{}
	machineCLIPath{}.apply(env)
	if _, ok := env["PATH"]; ok {
		t.Fatal("zero machineCLIPath must not set PATH")
	}
}

func TestLocateCLIBundle(t *testing.T) {
	t.Setenv(CLIBundleEnv, "")
	repo := t.TempDir()
	exe := filepath.Join(repo, "server", "bin", "ton618-server")
	if got := LocateCLIBundle(exe); got != "" {
		t.Fatalf("no apps/cli: got %q, want empty", got)
	}
	if err := os.MkdirAll(filepath.Join(repo, "apps", "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "apps", "cli", "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := LocateCLIBundle(exe), filepath.Join(repo, "apps", "cli", "dist", "cli.js"); got != want {
		t.Fatalf("LocateCLIBundle = %q, want %q", got, want)
	}
	t.Setenv(CLIBundleEnv, "/srv/ton/cli.js")
	if got := LocateCLIBundle(exe); got != "/srv/ton/cli.js" {
		t.Fatalf("env override = %q", got)
	}
}

// TON-347: packaged servers (container image, Lighthouse, make release-server) ship the bundle at
// <binary dir>/../share/ton618/cli.js; there is no source checkout beside them.
func TestLocateCLIBundlePackagedLayout(t *testing.T) {
	t.Setenv(CLIBundleEnv, "")
	root, err := filepath.EvalSymlinks(t.TempDir()) // stands in for /usr/local or /opt/ton618 (macOS: /var -> /private/var)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "bin", "ton618-server")
	if got := LocateCLIBundle(exe); got != "" {
		t.Fatalf("no bundle shipped: got %q, want empty", got)
	}
	shipped := filepath.Join(root, "share", "ton618", "cli.js")
	// An empty file (a half-written install) is not a bundle.
	writeBundle(t, shipped, "")
	if got := LocateCLIBundle(exe); got != "" {
		t.Fatalf("empty bundle: got %q, want empty", got)
	}
	writeBundle(t, shipped, testBundleV1)
	if got := LocateCLIBundle(exe); got != shipped {
		t.Fatalf("packaged layout = %q, want %q", got, shipped)
	}

	// The packaged bundle wins over a source checkout's (possibly unbuilt) dist path.
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoExe := filepath.Join(repo, "server", "bin", "ton618-server")
	writeBundle(t, filepath.Join(repo, "apps", "cli", "package.json"), "{}")
	writeBundle(t, filepath.Join(repo, "server", "share", "ton618", "cli.js"), testBundleV2)
	if got, want := LocateCLIBundle(repoExe), filepath.Join(repo, "server", "share", "ton618", "cli.js"); got != want {
		t.Fatalf("packaged beside a checkout = %q, want %q", got, want)
	}
	// And $TON618_CLI_BUNDLE wins over both.
	t.Setenv(CLIBundleEnv, "/srv/ton/cli.js")
	if got := LocateCLIBundle(exe); got != "/srv/ton/cli.js" {
		t.Fatalf("env override = %q", got)
	}
}

// TON-347 review M1: Lighthouse points share/ton618/cli.js at the release's own bundle. The
// server resolves that link at boot, so a running (or draining) server keeps syncing its own
// release's CLI while a newer release is rolled out or rolled back.
func TestLocateCLIBundleResolvesThePackagedLinkAtBoot(t *testing.T) {
	t.Setenv(CLIBundleEnv, "")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "bin", "ton618-server")
	relA := filepath.Join(root, "releases", "a", "apps", "cli", "dist", "cli.js")
	relB := filepath.Join(root, "releases", "b", "apps", "cli", "dist", "cli.js")
	writeBundle(t, relA, testBundleV1)
	writeBundle(t, relB, testBundleV2)
	link := filepath.Join(root, "share", "ton618", "cli.js")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relA, link); err != nil {
		t.Fatal(err)
	}
	got := LocateCLIBundle(exe)
	if got != relA {
		t.Fatalf("LocateCLIBundle = %q, want the release bundle %q", got, relA)
	}
	c := NewCoordinator(nil, nil, nil, nil, nil)
	c.SetCLIBundlePath(got)
	before, _ := c.cliBundle.current()

	// A new release switches the link; the running server keeps its own bundle.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relB, link); err != nil {
		t.Fatal(err)
	}
	after, _ := c.cliBundle.current()
	if after.sha != before.sha || string(after.data) != testBundleV1 {
		t.Fatal("the running server picked up the next release's CLI through the link")
	}
	// The server booted from the new release resolves the new bundle.
	if got := LocateCLIBundle(exe); got != relB {
		t.Fatalf("after the switch LocateCLIBundle = %q, want %q", got, relB)
	}
	// Release a is pruned later: the server that booted from it still has its CLI (read at boot).
	if err := os.RemoveAll(filepath.Join(root, "releases", "a")); err != nil {
		t.Fatal(err)
	}
	if kept, ok := c.cliBundle.current(); !ok || kept.sha != before.sha {
		t.Fatal("a pruned release dir took the running server's CLI with it")
	}
}

// TON-347: the boot line says which bundle machines get, or loudly that there is none.
func TestDescribeCLIBundle(t *testing.T) {
	if got := DescribeCLIBundle(""); !strings.Contains(got, "none") || !strings.Contains(got, CLIBundleEnv) || !strings.Contains(got, "no `ton`") {
		t.Fatalf("no bundle: %q", got)
	}
	missing := filepath.Join(t.TempDir(), "cli.js")
	if got := DescribeCLIBundle(missing); !strings.Contains(got, "not built yet") || !strings.Contains(got, missing) {
		t.Fatalf("unbuilt bundle: %q", got)
	}
	writeBundle(t, missing, testBundleV1)
	var src cliBundleSource
	src.setPath(missing)
	b, _ := src.current()
	got := DescribeCLIBundle(missing)
	if !strings.Contains(got, missing) || !strings.Contains(got, shortSHA(b.sha)) || !strings.Contains(got, fmt.Sprintf("%d bytes", len(testBundleV1))) {
		t.Fatalf("bundle: %q, want path, size and sha %s", got, shortSHA(b.sha))
	}
}

// TON-347: the `ton` CLI step in a cloud turn's Setup block is there only when there is news.
func TestReportCLISyncStep(t *testing.T) {
	step := func(r cliSyncReport, reused bool) *protocol.CheckoutStep {
		c := NewCoordinator(nil, nil, nil, nil, nil)
		rep := c.newCheckoutReporter(protocol.Thread{ID: "th"}, protocol.Project{}, protocol.ExecutionTarget{ID: "cloud"})
		rep.cloudStep(protocol.CheckoutStepSandboxStart, "Start sandbox", protocol.CheckoutStepCompleted, "", "", "")
		reportCLISyncStep(rep, r, reused)
		rep.mu.Lock()
		defer rep.mu.Unlock()
		for _, s := range rep.cur.Steps {
			if s.ID == protocol.CheckoutStepTonCLI {
				cp := s
				return &cp
			}
		}
		return nil
	}
	if s := step(cliSyncReport{noBundle: true}, false); s == nil || s.Status != protocol.CheckoutStepSkipped ||
		s.Label != "Install ton CLI" || s.Detail != "skipped: this server has no ton CLI bundle" {
		t.Fatalf("no bundle on a new sandbox = %+v, want a quiet skipped note", s)
	}
	if s := step(cliSyncReport{noBundle: true}, true); s != nil {
		t.Fatalf("no bundle on a reused sandbox = %+v, want nothing (said once, on the turn that started it)", s)
	}
	if s := step(cliSyncReport{uploaded: true, sha: "0123456789abcdef0123"}, true); s == nil || s.Status != protocol.CheckoutStepCompleted || s.Detail != "0123456789ab" {
		t.Fatalf("installed = %+v", s)
	}
	if s := step(cliSyncReport{sha: "0123456789abcdef0123"}, true); s != nil {
		t.Fatalf("up to date = %+v, want nothing", s)
	}
	failed := step(cliSyncReport{sha: "x", err: errors.New("install ton CLI: exit 3: Authorization: Bearer ton_tt_secret123 " + strings.Repeat("é", 300))}, false)
	if failed == nil || failed.Status != protocol.CheckoutStepError || strings.Contains(failed.Detail, "ton_tt_secret123") || !utf8.ValidString(failed.Detail) || len([]rune(failed.Detail)) > 161 {
		t.Fatalf("failed = %+v, want a short, redacted, valid error line", failed)
	}
}
