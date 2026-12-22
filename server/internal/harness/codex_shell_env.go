package harness

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// codexConfigArgs are the -c settings every Codex process of a turn gets: its model route and
// what its shells must keep.
func codexConfigArgs(req TurnRequest) []string {
	return append(codexRouteProviderArgs(req), codexShellEnvArgs(req)...)
}

// codexCommand is the program that starts Codex for req.
func codexCommand(req TurnRequest) string {
	if c := strings.TrimSpace(req.CodexCommand); c != "" {
		return c
	}
	return "codex"
}

// shellFilesLimit is how long start-codex may spend on the person's shell files before Codex starts
// (LIMIT_MS in turn/agentcli/shell-env.js).
func shellFilesLimit(req TurnRequest) time.Duration {
	if strings.TrimSpace(req.CodexCommand) == "" {
		return 0
	}
	return 5 * time.Second
}

// codexEnv is the environment of a Codex process for req. TON618_OWN_VARS names everything this
// turn sets itself (its route, token and Git identity among them), so that nothing the person's
// shell files export replaces it.
func codexEnv(req TurnRequest) map[string]string {
	env := BuildRouteEnv(protocol.HarnessCodex, req)
	if strings.TrimSpace(req.CodexCommand) == "" {
		return env
	}
	own := make([]string, 0, len(env))
	for k := range env {
		if k != "PATH" && k != "ZDOTDIR" && k != "BASH_ENV" && !strings.ContainsAny(k, " \t\n") {
			own = append(own, k)
		}
	}
	sort.Strings(own)
	env["TON618_OWN_VARS"] = strings.Join(own, " ")
	return env
}

// codexShellEnvArgs make req.ShellEnv hold in the shells Codex starts. By default Codex restores
// a snapshot of the person's shell before each command, which puts their own PATH back and
// writes the whole environment to ~/.codex/shell_snapshots. That and the login shell go off, and
// the values are set through Codex's own policy (TON-370).
func codexShellEnvArgs(req TurnRequest) []string {
	if len(req.ShellEnv) == 0 {
		if req.EnvOffDisk {
			return []string{"-c", "features.shell_snapshot=false"}
		}
		return nil
	}
	args := []string{"-c", "features.shell_snapshot=false", "-c", "allow_login_shell=false"}
	keys := make([]string, 0, len(req.ShellEnv))
	for k := range req.ShellEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-c", "shell_environment_policy.set."+k+"="+tomlString(req.ShellEnv[k]))
	}
	return args
}

// tomlString quotes s as a TOML basic string; JSON's escapes are a subset of TOML's.
func tomlString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}
