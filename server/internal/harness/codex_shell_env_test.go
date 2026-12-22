package harness

import (
	"strings"
	"testing"
)

// TON-370: Codex restores the person's own shell before each command and writes the environment
// to disk while doing so. With ShellEnv both are off and the values are set by Codex itself.
func TestCodexShellEnvArgs(t *testing.T) {
	if args := codexConfigArgs(TurnRequest{}); len(args) != 0 {
		t.Fatalf("cloud turns keep Codex's defaults, got %v", args)
	}
	got := strings.Join(codexConfigArgs(TurnRequest{ShellEnv: map[string]string{"ZDOTDIR": "/z", "PATH": `/a "b"&c:/bin`}}), "\n")
	want := strings.Join([]string{
		"-c", "features.shell_snapshot=false",
		"-c", "allow_login_shell=false",
		"-c", `shell_environment_policy.set.PATH="/a \"b\"&c:/bin"`,
		"-c", `shell_environment_policy.set.ZDOTDIR="/z"`,
	}, "\n")
	if got != want {
		t.Fatalf("args:\n%s\nwant:\n%s", got, want)
	}
}
