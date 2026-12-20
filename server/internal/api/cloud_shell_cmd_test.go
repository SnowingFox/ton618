package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultCloudShellCmdPrefersZshWithBashFallback(t *testing.T) {
	cmd := defaultCloudShellCmd()
	if len(cmd) != 3 || cmd[0] != "/bin/sh" || cmd[1] != "-lc" {
		t.Fatalf("unexpected shell wrapper argv: %#v", cmd)
	}
	script := cmd[2]
	for _, want := range []string{
		"/bin/zsh",
		"export SHELL=",
		`exec "$z" -l`,
		"export SHELL=/bin/bash",
		"exec /bin/bash -l",
		"/etc/skel/.zshrc",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("shell bootstrap script missing %q: %s", want, script)
		}
	}

	// Returns a fresh slice every call so callers cannot mutate shared state.
	cmd[0] = "mutated"
	if got := defaultCloudShellCmd(); reflect.DeepEqual(got, cmd) || got[0] != "/bin/sh" {
		t.Fatalf("defaultCloudShellCmd must return an isolated slice, got %#v", got)
	}
}

func TestDefaultCloudShellCmdLaunchesZshAndSetsShellEnv(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh on this platform")
	}
	hasZsh := false
	for _, p := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			hasZsh = true
			break
		}
	}
	if !hasZsh {
		t.Skip("no zsh installed on host")
	}

	// Run the exact bootstrap command with a fresh empty HOME (simulating a base:4 sandbox
	// without ~/.zshrc) and confirm zsh starts cleanly with SHELL set to zsh and seeds ~/.zshrc.
	tmpHome := t.TempDir()
	cmd := exec.Command("/bin/sh", "-lc", cloudShellBootstrapScript)
	cmd.Env = []string{
		"HOME=" + tmpHome,
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"TERM=xterm-256color",
	}
	cmd.Stdin = strings.NewReader("printf 'SHELL=%s ZSH=%s\\n' \"$SHELL\" \"$ZSH_VERSION\"\nexit\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bootstrap shell failed: %v\noutput: %s", err, string(out))
	}
	text := string(out)
	if !strings.Contains(text, "SHELL=/bin/zsh") && !strings.Contains(text, "SHELL=/usr/bin/zsh") {
		t.Fatalf("expected SHELL to point to zsh, got output:\n%s", text)
	}
	if strings.Contains(text, "ZSH=\n") || !strings.Contains(text, "ZSH=") {
		t.Fatalf("expected non-empty ZSH_VERSION, got output:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(tmpHome, ".zshrc")); err != nil {
		t.Fatalf("expected ~/.zshrc to be seeded when missing: %v", err)
	}
}
