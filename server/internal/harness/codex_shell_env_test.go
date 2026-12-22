package harness

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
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

// Without our own start script the person's login shell stays, but project variables still don't
// reach Codex's snapshot file.
func TestCodexKeepsProjectVariablesOffTheDisk(t *testing.T) {
	if got := strings.Join(codexConfigArgs(TurnRequest{EnvOffDisk: true}), " "); got != "-c features.shell_snapshot=false" {
		t.Fatalf("args = %s", got)
	}
}

func TestCodexEnvNamesWhatTheTurnSets(t *testing.T) {
	req := TurnRequest{RouteKind: protocol.RouteKindBYOK, RouteMeta: RouteMeta{BaseURL: "http://route", APIKey: "k"},
		ExtraEnv: map[string]string{"TON618_TOKEN": "t", "PATH": "/bin"}}
	if _, ok := codexEnv(req)["TON618_OWN_VARS"]; ok || codexCommand(req) != "codex" {
		t.Fatal("Cloud turns start codex itself, as before")
	}
	req.CodexCommand = "/copy/start-codex"
	if got := codexEnv(req)["TON618_OWN_VARS"]; got != "OPENAI_API_KEY OPENAI_BASE_URL TON618_TOKEN" || codexCommand(req) != "/copy/start-codex" {
		t.Fatalf("own variables = %q, command = %q", got, codexCommand(req))
	}
}
