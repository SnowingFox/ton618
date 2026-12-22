package harness

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// codexConfigArgs are the -c settings every Codex process of a turn gets: its model route and
// what its shells must keep.
func codexConfigArgs(req TurnRequest) []string {
	return append(codexRouteProviderArgs(req), codexShellEnvArgs(req)...)
}

// codexShellEnvArgs make req.ShellEnv hold in the shells Codex starts. By default Codex restores
// a snapshot of the person's shell before each command, which puts their own PATH back and
// writes the whole environment to ~/.codex/shell_snapshots. That and the login shell go off, and
// the values are set through Codex's own policy (TON-370). They show in the process list, so
// ShellEnv never holds a secret.
func codexShellEnvArgs(req TurnRequest) []string {
	if len(req.ShellEnv) == 0 {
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
