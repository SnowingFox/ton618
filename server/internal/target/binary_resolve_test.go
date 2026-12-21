package target

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"claude", "claude"},
		{"/usr/bin/git", "/usr/bin/git"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := SanitizeRemoteCommand(tc.in); got != tc.want {
			t.Errorf("SanitizeRemoteCommand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBinaryResolveMissingHarnessReturnsActionableError(t *testing.T) {
	emptyDir := t.TempDir()
	t.Setenv("HOME", emptyDir)
	t.Setenv("PATH", emptyDir)
	// Pin PATH via BaseEnv so /opt/homebrew/bin on the test host isn't searched.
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
}
