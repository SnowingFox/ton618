package fake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TON-209: the fake runs harnesses on this host. Its processes get HOME and every harness config
// dir inside the sandbox, and only the pinned PATH, so no real CLI or host login is reachable.
func TestSandboxEnvIsolatesHomeConfigAndPath(t *testing.T) {
	t.Setenv("HOME", "/Users/owner")
	t.Setenv("CLAUDE_CONFIG_DIR", "/Users/owner/.claude")
	t.Setenv("CODEX_HOME", "/Users/owner/.codex")
	t.Setenv("PATH", "/opt/homebrew/bin:/usr/bin")
	dir := t.TempDir()
	env := map[string]string{}
	for _, kv := range sandboxEnv(dir, "/stubs:/usr/bin") {
		k, v, _ := strings.Cut(kv, "=")
		if _, dup := env[k]; dup {
			t.Fatalf("duplicate %s", k)
		}
		env[k] = v
	}
	home := filepath.Join(dir, "home")
	want := map[string]string{
		"HOME": home, "CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"), "CODEX_HOME": filepath.Join(home, ".codex"),
		"PATH": "/stubs:/usr/bin", "GALAXIA_FAKE_SANDBOX_PATH_PINNED": "1",
	}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("%s = %q, want %q", k, env[k], v)
		}
	}
	for k, v := range env {
		if strings.Contains(v, "/Users/owner") {
			t.Fatalf("%s leaks the host home: %q", k, v)
		}
	}
	// No pinned PATH: the server's PATH stays (tests and dev), HOME is still isolated.
	for _, kv := range sandboxEnv(dir, "") {
		if kv == "PATH="+os.Getenv("PATH") {
			return
		}
	}
	t.Fatal("unpinned PATH should be the server's")
}
