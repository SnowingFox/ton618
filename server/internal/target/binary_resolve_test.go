package target

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeFakeExecutable(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	return p
}

func TestBinaryResolveForeignAndStaleAbsolutePathFallback(t *testing.T) {
	goodDir := t.TempDir()
	writeFakeExecutable(t, goodDir, "claude", "#!/bin/sh\necho resolved-ok:$1\n")

	lt := NewLocalTarget("", "", map[string]string{
		"PATH": goodDir + ":/usr/bin:/bin",
	})

	// Simulate a stale / foreign-OS absolute path (e.g. /Users/alice/.local/bin/claude from another machine).
	stalePaths := []string{
		"/Users/alice/.local/bin/claude",
		"/home/alice/.local/bin/claude",
		filepath.Join(t.TempDir(), "missing", "claude"),
	}
	for _, p := range stalePaths {
		t.Run("ExecOnce_"+p, func(t *testing.T) {
			res, err := lt.ExecOnce(context.Background(), ExecRequest{
				Command: p,
				Args:    []string{"hello"},
			})
			if err != nil {
				t.Fatalf("ExecOnce(%q) failed: %v", p, err)
			}
			if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "resolved-ok:hello" {
				t.Fatalf("unexpected ExecOnce result: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
			}
		})

		t.Run("ExecStream_"+p, func(t *testing.T) {
			proc, err := lt.ExecStream(context.Background(), ExecRequest{
				Command: p,
				Args:    []string{"stream"},
			})
			if err != nil {
				t.Fatalf("ExecStream(%q) failed: %v", p, err)
			}
			out, _ := io.ReadAll(proc.Stdout)
			if err := proc.Wait(); err != nil {
				t.Fatalf("Wait: %v", err)
			}
			if strings.TrimSpace(string(out)) != "resolved-ok:stream" {
				t.Fatalf("ExecStream stdout = %q, want resolved-ok:stream", string(out))
			}
		})
	}
}

func TestBinaryResolveSkipsBrokenSymlinkAndBrokenShebang(t *testing.T) {
	brokenDir := t.TempDir()
	badShebangDir := t.TempDir()
	goodDir := t.TempDir()

	// 1. Dangling symlink (e.g. mid-upgrade or removed version target).
	if err := os.Symlink(filepath.Join(brokenDir, "nonexistent-version"), filepath.Join(brokenDir, "claude")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	// 2. Script whose #! interpreter no longer exists (would fail execve with ENOENT).
	writeFakeExecutable(t, badShebangDir, "claude", "#!/nonexistent/path/to/node\nconsole.log('bad')\n")
	// 3. Working fallback later in PATH.
	writeFakeExecutable(t, goodDir, "claude", "#!/bin/sh\necho fallback-won\n")

	// Set process PATH to empty so resolution MUST use cmd.Env PATH (not os.Getenv("PATH")).
	t.Setenv("PATH", "/usr/bin:/bin")
	lt := NewLocalTarget("", "", map[string]string{
		"PATH": strings.Join([]string{brokenDir, badShebangDir, goodDir, "/usr/bin", "/bin"}, string(os.PathListSeparator)),
	})

	proc, err := lt.ExecStream(context.Background(), ExecRequest{Command: "claude"})
	if err != nil {
		t.Fatalf("ExecStream should fall back past broken symlink and bad shebang: %v", err)
	}
	out, _ := io.ReadAll(proc.Stdout)
	if err := proc.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if strings.TrimSpace(string(out)) != "fallback-won" {
		t.Fatalf("stdout = %q, want fallback-won", string(out))
	}
}

func TestBinaryResolveFindsBinaryInAugmentedHomePathEvenWithMinimalProcessPath(t *testing.T) {
	fakeHome := t.TempDir()
	npmGlobalBin := filepath.Join(fakeHome, ".npm-global", "bin")
	if err := os.MkdirAll(npmGlobalBin, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFakeExecutable(t, npmGlobalBin, "codex", "#!/bin/sh\necho codex-from-home\n")

	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", "/usr/bin:/bin")

	lt := NewLocalTarget("", "", nil)
	res, err := lt.ExecOnce(context.Background(), ExecRequest{Command: "codex"})
	if err != nil {
		t.Fatalf("ExecOnce(codex) with minimal process PATH failed: %v", err)
	}
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "codex-from-home" {
		t.Fatalf("unexpected result: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}

func TestBinaryResolveForeignOSPathDetection(t *testing.T) {
	if !isForeignOSPath("/Users/alice/.local/bin/claude", "linux") {
		t.Fatal("expected /Users/... to be foreign on linux")
	}
	if !isForeignOSPath("/opt/homebrew/bin/claude", "linux") {
		t.Fatal("L2: expected /opt/homebrew/... to be foreign on linux")
	}
	if isForeignOSPath("/Users/alice/.local/bin/claude", "darwin") {
		t.Fatal("expected /Users/... not to be foreign on darwin")
	}
	if !isForeignOSPath("/home/alice/.local/bin/claude", "darwin") {
		t.Fatal("expected /home/... to be foreign on darwin")
	}
	if !isForeignOSPath(`C:\Users\alice\claude.exe`, "linux") {
		t.Fatal("expected Windows drive path to be foreign on linux")
	}
}

func TestSanitizeRemoteCommand(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/Users/alice/.local/bin/claude", "claude"},
		{"/home/bob/.npm-global/bin/codex", "codex"},
		{"/opt/homebrew/bin/opencode", "opencode"},
		{`C:\Users\alice\claude.exe`, "claude"},
		{`C:\Tools\codex.cmd`, "codex"},
		{"claude.exe", "claude"},
		{"claude", "claude"},
		{"/usr/bin/git", "/usr/bin/git"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := SanitizeRemoteCommand(tc.in); got != tc.want {
			t.Errorf("SanitizeRemoteCommand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// L2: SSH and Docker boundaries also normalize managed harness paths.
	sshCmd, _ := prepareSSHRemoteCommand(ExecRequest{Command: "/Users/alice/.local/bin/claude", Args: []string{"--version"}}, remoteExtraPath)
	if strings.Contains(sshCmd, "/Users/alice") || !strings.Contains(sshCmd, "'claude'") {
		t.Fatalf("L2: prepareSSHRemoteCommand did not sanitize harness path: %s", sshCmd)
	}
	dt := &DockerTarget{Container: "devbox"}
	dcmd := dt.buildExecCmd(ExecRequest{Command: "/Users/alice/.local/bin/claude", Args: []string{"--version"}})
	joined := strings.Join(dcmd.Args, " ")
	if strings.Contains(joined, "/Users/alice") || !strings.Contains(joined, " claude ") {
		t.Fatalf("L2: DockerTarget did not sanitize harness path: %v", dcmd.Args)
	}
}

func TestBinaryResolveMissingHarnessReturnsActionableError(t *testing.T) {
	emptyDir := t.TempDir()
	t.Setenv("HOME", emptyDir)
	t.Setenv("PATH", emptyDir)
	t.Setenv("TON618_SANDBOX_ROOT", emptyDir)
	t.Setenv("TON618_FAKE_SANDBOX_PATH_PINNED", "1")

	lt := NewLocalTarget("", "", map[string]string{"PATH": emptyDir})
	_, err := lt.ExecStream(context.Background(), ExecRequest{Command: "/Users/alice/.local/bin/claude"})
	if err == nil {
		t.Fatal("expected error when claude does not exist anywhere")
	}
	if !strings.Contains(err.Error(), "Claude Code CLI (claude) not found") {
		t.Fatalf("expected actionable error message, got: %v", err)
	}
	// L2: Foreign source path must not be repeated verbatim in the returned error.
	if strings.Contains(err.Error(), "/Users/alice") {
		t.Fatalf("L2: error message repeated foreign source path: %v", err)
	}
}

func TestBinaryResolveM8NoNonHarnessSubstitutionNoRelativePathAndFailClosed(t *testing.T) {
	pathDir := t.TempDir()
	procOnlyDir := t.TempDir()
	writeFakeExecutable(t, pathDir, "customtool", "#!/bin/sh\necho hijacked\n")
	writeFakeExecutable(t, procOnlyDir, "proconly", "#!/bin/sh\necho from-process-path\n")

	// 1. Missing explicit non-harness path MUST NOT substitute a PATH binary of the same basename.
	lt := NewLocalTarget("", "", map[string]string{"PATH": pathDir + ":/usr/bin:/bin"})
	if _, err := lt.ExecOnce(context.Background(), ExecRequest{Command: filepath.Join(t.TempDir(), "missing", "customtool")}); err == nil {
		t.Fatal("M8: missing explicit non-harness path must fail rather than substitute PATH binary")
	}
	if _, err := lt.ExecStream(context.Background(), ExecRequest{Command: filepath.Join(t.TempDir(), "missing", "customtool")}); err == nil {
		t.Fatal("M8: ExecStream missing explicit non-harness path must fail")
	}

	// 2. Relative PATH entry (`.`) MUST be ignored even when executable exists in current working directory.
	relWork := t.TempDir()
	writeFakeExecutable(t, relWork, "reltool", "#!/bin/sh\necho relative-hijack\n")
	origWD, _ := os.Getwd()
	if err := os.Chdir(relWork); err == nil {
		t.Cleanup(func() { _ = os.Chdir(origWD) })
		ltRel := NewLocalTarget(relWork, "", map[string]string{"PATH": ".:./:" + t.TempDir()})
		t.Setenv("TON618_SANDBOX_ROOT", relWork)
		t.Setenv("TON618_FAKE_SANDBOX_PATH_PINNED", "1")
		if _, err := ltRel.ExecOnce(context.Background(), ExecRequest{Command: "reltool"}); err == nil {
			t.Fatal("M8: relative PATH entry must be ignored")
		}
	}

	// 3. Binary present ONLY on process os.Getenv("PATH") but excluded from effective PATH MUST fail closed!
	emptyPinned := t.TempDir()
	t.Setenv("PATH", procOnlyDir+":/usr/bin:/bin")
	t.Setenv("TON618_SANDBOX_ROOT", emptyPinned)
	t.Setenv("TON618_FAKE_SANDBOX_PATH_PINNED", "1")
	ltPinned := NewLocalTarget("", "", map[string]string{"PATH": emptyPinned})
	if _, err := ltPinned.ExecOnce(context.Background(), ExecRequest{Command: "proconly"}); err == nil {
		t.Fatal("M8: command excluded from effective PATH must fail closed, never fall back to os.Getenv(PATH)")
	}
	if _, err := ltPinned.ExecStream(context.Background(), ExecRequest{Command: "proconly"}); err == nil {
		t.Fatal("M8: ExecStream excluded from effective PATH must fail closed")
	}
}

func TestBinaryResolveM9FIFONeverHangsAndL2EnvAndCRLFShebangs(t *testing.T) {
	fifoDir := t.TempDir()
	crlfDir := t.TempDir()
	badEnvDir := t.TempDir()
	goodDir := t.TempDir()

	// M9: Executable FIFO in PATH must NOT hang open() or be selected as a runnable binary.
	fifoPath := filepath.Join(fifoDir, "claude")
	if err := syscall.Mkfifo(fifoPath, 0o755); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	_ = os.Chmod(fifoPath, 0o755)

	// L2: CRLF shebang (`#!/bin/sh\r\n`), combined env+CRLF (`#!/usr/bin/env sh\r\n`), and missing runtime must be skipped.
	envCRLFDir := t.TempDir()
	writeFakeExecutable(t, crlfDir, "claude", "#!/bin/sh\r\necho crlf\n")
	writeFakeExecutable(t, envCRLFDir, "claude", "#!/usr/bin/env sh\r\necho env-crlf\n")
	writeFakeExecutable(t, badEnvDir, "claude", "#!/usr/bin/env nonexistent-runtime-ton323\nconsole.log('bad')\n")
	writeFakeExecutable(t, goodDir, "claude", "#!/bin/sh\necho safe-regular-ok\n")

	lt := NewLocalTarget("", "", map[string]string{
		"PATH": strings.Join([]string{fifoDir, crlfDir, envCRLFDir, badEnvDir, goodDir, "/usr/bin", "/bin"}, string(os.PathListSeparator)),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := lt.ExecOnce(ctx, ExecRequest{Command: "claude"})
	if err != nil {
		t.Fatalf("M9/L2 ExecOnce failed: %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "safe-regular-ok" {
		t.Fatalf("stdout = %q, want safe-regular-ok", res.Stdout)
	}
}

func TestBinaryResolveM8aEnvChildPathStripsRelativeAndM8bProjectRelativeTool(t *testing.T) {
	// M8a: Managed script uses `#!/usr/bin/env ton323runtime`. Effective PATH contains "." ahead of
	// the real absolute runtime directory, and the project cwd contains a decoy `./ton323runtime`.
	// The child MUST run the real absolute runtime (NEVER the decoy in project cwd)!
	realRuntimeDir := t.TempDir()
	managedBinDir := t.TempDir()
	projectDir := t.TempDir()

	writeFakeExecutable(t, realRuntimeDir, "ton323runtime", "#!/bin/sh\necho real-abs-runtime\n")
	writeFakeExecutable(t, projectDir, "ton323runtime", "#!/bin/sh\necho hijacked-cwd-runtime\n")
	writeFakeExecutable(t, managedBinDir, "claude", "#!/usr/bin/env ton323runtime\n")

	lt := NewLocalTarget("", "", map[string]string{
		"PATH": strings.Join([]string{".", managedBinDir, realRuntimeDir, "/usr/bin", "/bin"}, string(os.PathListSeparator)),
	})
	res, err := lt.ExecOnce(context.Background(), ExecRequest{Command: "claude", Cwd: projectDir})
	if err != nil {
		t.Fatalf("M8a ExecOnce: %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "real-abs-runtime" {
		t.Fatalf("M8a ExecOnce ran %q, want real-abs-runtime", strings.TrimSpace(res.Stdout))
	}
	proc, err := lt.ExecStream(context.Background(), ExecRequest{Command: "claude", Cwd: projectDir})
	if err != nil {
		t.Fatalf("M8a ExecStream: %v", err)
	}
	streamOut, _ := io.ReadAll(proc.Stdout)
	_ = proc.Wait()
	if strings.TrimSpace(string(streamOut)) != "real-abs-runtime" {
		t.Fatalf("M8a ExecStream ran %q, want real-abs-runtime", strings.TrimSpace(string(streamOut)))
	}

	// M8b: Explicit project-relative tool `./scripts/tool` inside `projectDir` (NOT in daemon cwd!)
	// MUST resolve against `req.Cwd` and execute cleanly in BOTH ExecOnce and ExecStream.
	scriptsDir := filepath.Join(projectDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeExecutable(t, scriptsDir, "tool", "#!/bin/sh\necho project-relative-ok\n")
	res, err = lt.ExecOnce(context.Background(), ExecRequest{Command: "./scripts/tool", Cwd: projectDir})
	if err != nil {
		t.Fatalf("M8b ExecOnce(./scripts/tool): %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "project-relative-ok" {
		t.Fatalf("M8b ExecOnce stdout = %q, want project-relative-ok", strings.TrimSpace(res.Stdout))
	}
	proc, err = lt.ExecStream(context.Background(), ExecRequest{Command: "./scripts/tool", Cwd: projectDir})
	if err != nil {
		t.Fatalf("M8b ExecStream(./scripts/tool): %v", err)
	}
	relOut, _ := io.ReadAll(proc.Stdout)
	_ = proc.Wait()
	if strings.TrimSpace(string(relOut)) != "project-relative-ok" {
		t.Fatalf("M8b ExecStream stdout = %q, want project-relative-ok", strings.TrimSpace(string(relOut)))
	}

	// M8b (Round 3): relative req.Cwd ("work") + explicit relative executable ("./scripts/tool")
	// MUST resolve cmd.Dir once to an absolute path and NOT apply "work" twice!
	parentDir := t.TempDir()
	workSub := filepath.Join(parentDir, "work")
	workScripts := filepath.Join(workSub, "scripts")
	if err := os.MkdirAll(workScripts, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeExecutable(t, workScripts, "tool", "#!/bin/sh\necho rel-cwd-ok\n")
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(parentDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	res, err = lt.ExecOnce(context.Background(), ExecRequest{Command: "./scripts/tool", Cwd: "work"})
	if err != nil {
		t.Fatalf("M8b ExecOnce(relative cwd='work', cmd='./scripts/tool'): %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "rel-cwd-ok" {
		t.Fatalf("M8b relative-cwd ExecOnce stdout = %q, want rel-cwd-ok", strings.TrimSpace(res.Stdout))
	}
	proc, err = lt.ExecStream(context.Background(), ExecRequest{Command: "./scripts/tool", Cwd: "work"})
	if err != nil {
		t.Fatalf("M8b ExecStream(relative cwd='work', cmd='./scripts/tool'): %v", err)
	}
	relCwdOut, _ := io.ReadAll(proc.Stdout)
	_ = proc.Wait()
	if strings.TrimSpace(string(relCwdOut)) != "rel-cwd-ok" {
		t.Fatalf("M8b relative-cwd ExecStream stdout = %q, want rel-cwd-ok", strings.TrimSpace(string(relCwdOut)))
	}
}
