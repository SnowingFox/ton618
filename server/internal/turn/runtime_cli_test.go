package turn

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

var laptopCfg = protocol.ExecutionTarget{ID: "laptop", NodeID: "dev-node", Name: "MacBook", Kind: protocol.TargetKindLocal}

// newLaptop is a person's computer: its own `ton` is a dev build, linked from ~/.local/bin.
func newLaptop(t *testing.T) (m *fakeMachineTarget, ownTon string) {
	t.Helper()
	requireNode(t)
	m = newFakeMachineTarget(t)
	dev := filepath.Join(m.home, "dev", "ton")
	ownTon = filepath.Join(m.home, ".local", "bin", "ton")
	writeBundle(t, dev, "#!/bin/sh\necho own dev build\n")
	if err := os.MkdirAll(filepath.Dir(ownTon), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dev, ownTon); err != nil {
		t.Fatal(err)
	}
	m.path = filepath.Dir(ownTon) + ":" + m.path
	return m, ownTon
}

func serverWithCLI(t *testing.T, body string) *Coordinator {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "cli.js")
	writeBundle(t, bundle, body)
	c := NewCoordinator(nil, testNodes{rt: testNodeRuntime{}}, nil, nil, nil)
	c.SetCLIBundlePath(bundle)
	return c
}

func ensureCLI(t *testing.T, c *Coordinator, m target.ExecutionTarget) (runtimeCLIEnv, bool, *runtimeCLIError) {
	t.Helper()
	b, ok := c.cliBundle.current()
	if !ok {
		t.Fatal("no bundle")
	}
	return c.ensureRuntimeCLI(context.Background(), m, laptopCfg, b)
}

// runTon runs `ton` the way an agent's shell does, with the PATH env gives it.
func runTon(t *testing.T, m *fakeMachineTarget, e runtimeCLIEnv) string {
	t.Helper()
	env := map[string]string{}
	e.apply(protocol.HarnessClaudeCode, env)
	res, err := m.ExecOnce(context.Background(), target.ExecRequest{Command: "ton 2>&1", Shell: true, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(res.Stdout)
}

func TestRuntimeCLIIsForTheAgentOnlyAndLeavesTheOwnTonAlone(t *testing.T) {
	m, ownTon := newLaptop(t)
	before, _ := os.Readlink(ownTon)
	c := serverWithCLI(t, testBundleV1)

	env, installed, err := ensureCLI(t, c, m)
	if err != nil || !installed {
		t.Fatalf("installed=%v err=%v", installed, err)
	}
	if got := runTon(t, m, env); got != "ton v1" {
		t.Fatalf("the agent's ton = %q, want the server's", got)
	}
	if got := runTon(t, m, runtimeCLIEnv{}); got != "own dev build" {
		t.Fatalf("the person's ton = %q, want their dev build", got)
	}
	if after, _ := os.Readlink(ownTon); after != before {
		t.Fatalf("~/.local/bin/ton now points at %q", after)
	}
	// Nothing outside the owned folder was written.
	_ = filepath.WalkDir(m.home, func(p string, d os.DirEntry, _ error) error {
		rel, _ := filepath.Rel(m.home, p)
		if !d.IsDir() && rel != "dev/ton" && rel != ".local/bin/ton" && !strings.HasPrefix(rel, ".ton618/agent-cli/") {
			t.Errorf("wrote %s", rel)
		}
		return nil
	})
}

func TestRuntimeCLIReusesAnIntactCopyAndRepairsADamagedOne(t *testing.T) {
	m, _ := newLaptop(t)
	c := serverWithCLI(t, testBundleV1)
	env, _, err := ensureCLI(t, c, m)
	if err != nil {
		t.Fatal(err)
	}
	// A restarted server knows nothing about the computer, and still uploads nothing.
	if _, installed, err := ensureCLI(t, serverWithCLI(t, testBundleV1), m); err != nil || installed || m.uploads() != 1 {
		t.Fatalf("installed=%v err=%v uploads=%d, want the copy reused", installed, err, m.uploads())
	}
	for _, file := range []string{"cli.js", "bin/ton", "zsh/.zshenv", "package.json", "bash-env", "start-codex", "shell-env.js"} {
		if err := os.WriteFile(filepath.Join(env.path.bin, "..", file), []byte("changed"), 0o700); err != nil {
			t.Fatal(err)
		}
		env, installed, err := ensureCLI(t, c, m)
		if err != nil || !installed {
			t.Fatalf("changed %s: installed=%v err=%v, want it replaced", file, installed, err)
		}
		if got := runTon(t, m, env); got != "ton v1" {
			t.Fatalf("after changing %s ton = %q", file, got)
		}
	}
}

func TestRuntimeCLITwoServersKeepTheirOwnCopies(t *testing.T) {
	m, _ := newLaptop(t)
	envA, _, errA := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
	envB, _, errB := ensureCLI(t, serverWithCLI(t, testBundleV2), m)
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	if a, b := runTon(t, m, envA), runTon(t, m, envB); a != "ton v1" || b != "ton v2" {
		t.Fatalf("server A's agent runs %q, server B's %q", a, b)
	}
}

func TestRuntimeCLIRemovesOnlyCopiesNothingUsed(t *testing.T) {
	m, _ := newLaptop(t)
	old, _, _ := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
	used, _, _ := ensureCLI(t, serverWithCLI(t, testBundleV2), m)
	ago := time.Now().Add(-20 * 24 * time.Hour)
	for _, e := range []runtimeCLIEnv{old, used} {
		if err := os.Chtimes(filepath.Join(e.path.bin, "..", ".used"), ago, ago); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(m.home, ".ton618", "agent-cli", "notes")
	writeBundle(t, keep, "not a copy")
	runTon(t, m, used) // an agent still runs this one

	if _, installed, err := ensureCLI(t, serverWithCLI(t, testBundleV1+"// v3\n"), m); err != nil || !installed {
		t.Fatalf("installed=%v err=%v", installed, err)
	}
	if _, err := os.Stat(old.path.bin); !os.IsNotExist(err) {
		t.Fatalf("the unused copy is still there (%v)", err)
	}
	if got := runTon(t, m, used); got != "ton v2" {
		t.Fatalf("the copy in use runs %q", got)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("removed something that isn't a copy")
	}
}

// toolsWithout is a PATH with the usual tools and the given extra programs, and no Node.js.
func toolsWithout(t *testing.T, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"sh", "cat", "cut", "head", "touch", "chmod", "mkdir", "mv", "rm", "find", "id", "sha256sum", "shasum", "openssl"} {
		if p, err := exec.LookPath(name); err == nil {
			_ = os.Symlink(p, filepath.Join(dir, name))
		}
	}
	for name, body := range extra {
		writeBundle(t, filepath.Join(dir, name), body)
	}
	old := systemNodes
	systemNodes = ""
	t.Cleanup(func() { systemNodes = old })
	return dir
}

func TestRuntimeCLISaysWhyItCannotRun(t *testing.T) {
	t.Run("no Node.js", func(t *testing.T) {
		m, ownTon := newLaptop(t)
		m.path = filepath.Dir(ownTon) + ":" + toolsWithout(t, nil)
		env, _, err := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
		if err == nil || err.reason != "Node.js 20.19 or later isn't installed on MacBook" {
			t.Fatalf("err = %v", err)
		}
		// Never silently the person's older one.
		if got := runTon(t, m, env); !strings.Contains(got, "Node.js 20.19 or later is not installed") {
			t.Fatalf("ton = %q, want the reason", got)
		}
	})
	t.Run("old Node.js", func(t *testing.T) {
		m, _ := newLaptop(t)
		m.path = toolsWithout(t, map[string]string{"node": "#!/bin/sh\n[ \"$1\" = --version ] && echo v18.2.0 && exit 0\nexit 1\n"})
		_, _, err := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
		if err == nil || err.reason != "it needs Node.js 20.19 or later, MacBook has 18.2.0" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("folder not writable", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root writes anywhere")
		}
		m, _ := newLaptop(t)
		dir := filepath.Join(m.home, ".ton618")
		if err := os.Mkdir(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		env, _, err := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
		if err == nil || err.reason != "~/.ton618 on MacBook can't be written to" || env.path.bin != "" {
			t.Fatalf("err = %v env = %+v", err, env)
		}
	})
	for detail, want := range map[string]string{
		"cat: write error: No space left on device": "no space left on MacBook",
		"node dev-node is not connected":            "MacBook went offline",
		"context deadline exceeded":                 "copying it to MacBook timed out",
	} {
		if got := copyReason("MacBook", detail).reason; got != want {
			t.Errorf("copyReason(%q) = %q, want %q", detail, got, want)
		}
	}
}

// slowUpload times out on every upload, like a computer behind a very slow link.
type slowUpload struct{ *fakeMachineTarget }

func (s slowUpload) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if len(req.Stdin) > 0 {
		s.mu.Lock()
		s.calls = append(s.calls, req)
		s.mu.Unlock()
		return nil, errors.New("context deadline exceeded")
	}
	return s.fakeMachineTarget.ExecOnce(ctx, req)
}

func TestRuntimeCLIUploadThatTimedOutIsNotRepeatedEveryTurn(t *testing.T) {
	m, _ := newLaptop(t)
	c := serverWithCLI(t, testBundleV1)
	for i := 0; i < 3; i++ {
		if _, _, err := ensureCLI(t, c, slowUpload{m}); err == nil || err.reason != "copying it to MacBook timed out" {
			t.Fatalf("try %d: err = %v", i, err)
		}
	}
	if m.uploads() != 1 {
		t.Fatalf("uploads = %d, want 1", m.uploads())
	}
}

// OpenCode starts zsh, which reads the person's .zshenv after our PATH is set.
func TestRuntimeCLIStaysFirstWhenZshenvSetsPath(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not installed")
	}
	m, ownTon := newLaptop(t)
	writeBundle(t, filepath.Join(m.home, ".zshenv"), "export PATH="+filepath.Dir(ownTon)+":$PATH OWN_ZSHENV=read\n")
	env, _, err := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{}
	env.apply(protocol.HarnessOpenCode, vars)
	res, rerr := m.ExecOnce(context.Background(), target.ExecRequest{
		Command: `zsh -c 'ton; echo $OWN_ZSHENV; zsh -c ton'`, Shell: true, Env: vars})
	if rerr != nil || res.Stdout != "ton v1\nread\nton v1\n" {
		t.Fatalf("%+v %v", res, rerr)
	}
}

func TestRuntimeCLIEnvPerHarness(t *testing.T) {
	e := runtimeCLIEnv{path: machineCLIPath{home: "/h", path: "/usr/bin:/bin", bin: "/copy/bin"}, dir: "/copy", ready: true}
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode} {
		env := map[string]string{}
		if codex, shell := e.apply(h, env); codex != "" || shell != nil || len(env) != 1 || env["PATH"] != "/copy/bin:/usr/bin:/bin" {
			t.Fatalf("%s: env=%v codex=%q shell=%v", h, env, codex, shell)
		}
	}
	env := map[string]string{"TON618_TOKEN": "secret"}
	e.path.apply(env) // the launch puts the copy first before the harness is known
	codex, shell := e.apply(protocol.HarnessCodex, env)
	if codex != "/copy/start-codex" || env["PATH"] != "/copy/bin:/usr/bin:/bin" || env["TON618_KEEP_PATH"] != "" {
		t.Fatalf("codex = %q env = %v", codex, env)
	}
	for k, v := range shell {
		if strings.Contains(v, "secret") || !strings.HasPrefix(v, "/copy/") {
			t.Fatalf("the process list shows %s=%s", k, v)
		}
	}
	// A PATH set for the target or the captain keeps its order behind the copy.
	set := map[string]string{"PATH": "/venv/bin:/bin"}
	e.apply(protocol.HarnessCodex, set)
	if set["PATH"] != "/copy/bin:/venv/bin:/bin" || set["TON618_KEEP_PATH"] != "1" {
		t.Fatalf("explicit PATH: %v", set)
	}
	// Without a copy that runs, Codex starts as before.
	e.ready = false
	if codex, shell := e.apply(protocol.HarnessCodex, map[string]string{}); codex != "" || shell != nil {
		t.Fatalf("not ready: %q %v", codex, shell)
	}
	untouched := map[string]string{"PATH": "/bin"}
	if codex, _ := (runtimeCLIEnv{}).apply(protocol.HarnessCodex, untouched); codex != "" || untouched["PATH"] != "/bin" {
		t.Fatal("without a copy the environment stays as it is")
	}
}

// interleavedUpload lets another launch finish first, then uploads only half the bundle.
type interleavedUpload struct {
	*fakeMachineTarget
	first func()
	bytes func([]byte) []byte
}

func (s interleavedUpload) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if len(req.Stdin) > 0 {
		s.first()
		req.Stdin = s.bytes(req.Stdin)
	}
	return s.fakeMachineTarget.ExecOnce(ctx, req)
}

func TestRuntimeCLILateUploadNeverTouchesACopyThatWorks(t *testing.T) {
	for name, cut := range map[string]func([]byte) []byte{
		"half": func(b []byte) []byte { return b[:len(b)/2] },
		"full": func(b []byte) []byte { return b },
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := newLaptop(t)
			var active runtimeCLIEnv
			var before os.FileInfo
			_, _, _ = ensureCLI(t, serverWithCLI(t, testBundleV1), interleavedUpload{m, func() {
				var err *runtimeCLIError
				if active, _, err = ensureCLI(t, serverWithCLI(t, testBundleV1), m); err != nil {
					t.Fatal(err)
				}
				before, _ = os.Stat(filepath.Join(active.dir, "cli.js"))
			}, cut})
			after, err := os.Stat(filepath.Join(active.dir, "cli.js"))
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("the copy in use was replaced (%v)", err)
			}
			if got := runTon(t, m, active); got != "ton v1" {
				t.Fatalf("ton = %q", got)
			}
			left, _ := filepath.Glob(filepath.Join(m.home, ".ton618", "agent-cli", ".*"))
			if len(left) != 0 {
				t.Fatalf("left behind: %v", left)
			}
		})
	}
}

func TestRuntimeCLIDamagedUploadLeavesNothing(t *testing.T) {
	m, _ := newLaptop(t)
	_, _, err := ensureCLI(t, serverWithCLI(t, testBundleV1), interleavedUpload{m, func() {}, func(b []byte) []byte { return b[:len(b)/2] }})
	if err == nil || err.reason != "the copy arrived damaged" {
		t.Fatalf("err = %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(m.home, ".ton618", "agent-cli")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestRuntimeCLINoticesWhenTheSameNodeStopsWorking(t *testing.T) {
	m, _ := newLaptop(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	m.path = toolsWithout(t, map[string]string{"node": "#!/bin/sh\nexec " + target.ShellQuote(node) + " \"$@\"\n"})
	c := serverWithCLI(t, testBundleV1)
	if _, _, cerr := ensureCLI(t, c, m); cerr != nil {
		t.Fatal(cerr)
	}
	// A version manager keeps the same program file but now selects an old version.
	writeBundle(t, filepath.Join(m.path, "node"), "#!/bin/sh\n[ \"$1\" = --version ] && echo v18.2.0 && exit 0\nexit 1\n")
	if _, _, cerr := ensureCLI(t, c, m); cerr == nil || cerr.reason != "it needs Node.js 20.19 or later, MacBook has 18.2.0" {
		t.Fatalf("err = %v", cerr)
	}
	// Another one that works is picked up again.
	old := systemNodes
	systemNodes = node
	defer func() { systemNodes = old }()
	env, _, cerr := ensureCLI(t, c, m)
	if cerr != nil || runTon(t, m, env) != "ton v1" {
		t.Fatalf("err = %v", cerr)
	}
}

func TestRuntimeCLISaysWhenItCannotRecordAnotherNode(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	m, _ := newLaptop(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	m.path = toolsWithout(t, map[string]string{"node": "#!/bin/sh\nexec " + target.ShellQuote(node) + " \"$@\"\n"})
	c := serverWithCLI(t, testBundleV1)
	env, _, cerr := ensureCLI(t, c, m)
	if cerr != nil {
		t.Fatal(cerr)
	}
	// The recorded Node.js stops working, another one works, and the folder can't be written to.
	writeBundle(t, filepath.Join(m.path, "node"), "#!/bin/sh\nexit 1\n")
	old := systemNodes
	systemNodes = node
	defer func() { systemNodes = old }()
	if err := os.Chmod(env.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(env.dir, 0o700) }()
	broken, _, cerr := ensureCLI(t, c, m)
	if cerr == nil || cerr.reason != "~/.ton618 on MacBook can't be written to" || broken.path.bin != "" {
		t.Fatalf("err = %v env = %+v, want the reason and no broken ton on PATH", cerr, broken)
	}
	// The install script finds the same copy when another launch was faster.
	b, _ := c.cliBundle.current()
	res, err := m.ExecOnce(context.Background(), target.ExecRequest{Command: runtimeCLIInstallScript(runtimeCLIKey(b)), Shell: true, Stdin: b.data})
	if err != nil || res.ExitCode != 5 || strings.Contains(res.Stdout, "state=ready") {
		t.Fatalf("install: %+v %v", res, err)
	}
	_ = os.Chmod(env.dir, 0o700)
	fixed, _, cerr := ensureCLI(t, c, m)
	if cerr != nil || runTon(t, m, fixed) != "ton v1" {
		t.Fatalf("after the fix: %v", cerr)
	}
}

func TestRuntimeCLICleanupKeepsWhatItDidNotMake(t *testing.T) {
	m, _ := newLaptop(t)
	root := filepath.Join(m.home, ".ton618", "agent-cli")
	ago := time.Now().Add(-20 * 24 * time.Hour)
	key := strings.Repeat("a", 64)
	folder := func(name string, marked bool) string {
		dir := filepath.Join(root, name)
		writeBundle(t, filepath.Join(dir, "notes.txt"), "keep")
		if marked {
			writeBundle(t, filepath.Join(dir, ".ton618-cli"), "")
		}
		used := filepath.Join(dir, ".used")
		writeBundle(t, used, "")
		if err := os.Chtimes(used, ago, ago); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	keep := []string{folder(strings.Repeat("x", 64), true), folder(key, false), folder(".old-backup", true), folder(".old-"+key+"-", true), folder(".new-"+key, true), folder("notes", true)}
	gone := []string{folder(strings.Repeat("b", 64), true), folder(".new-"+key+"-123", true), folder(".old-"+key+"-123", true)}
	if _, _, err := ensureCLI(t, serverWithCLI(t, testBundleV1), m); err != nil {
		t.Fatal(err)
	}
	for _, dir := range keep {
		if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
			t.Errorf("removed %s", filepath.Base(dir))
		}
	}
	for _, dir := range gone {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("kept %s", filepath.Base(dir))
		}
	}
}
