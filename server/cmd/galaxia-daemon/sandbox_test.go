package main

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestLoadSandboxEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	got, err := loadSandboxEnv(env(map[string]string{
		"GALAXIA_SERVER_WS": "wss://example.test/ws/nodes", "GALAXIA_NODE_TOKEN": "ton_nt_x", "GALAXIA_SANDBOX_ID": "sbx_abc",
		"GALAXIA_REQUEST_ID": "req_1", "GALAXIA_WORKSPACE_ID": "ws1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeID != "sandbox-sbx_abc" || got.Root != "/workspace" || got.WorkspaceID != "ws1" {
		t.Fatalf("env: %+v", got)
	}
	for name, m := range map[string]map[string]string{
		"no server":          {"GALAXIA_NODE_TOKEN": "t", "GALAXIA_SANDBOX_ID": "s"},
		"no token":           {"GALAXIA_SERVER_WS": "ws://x", "GALAXIA_SANDBOX_ID": "s"},
		"no id":              {"GALAXIA_SERVER_WS": "ws://x", "GALAXIA_NODE_TOKEN": "t"},
		"not a sandbox node": {"GALAXIA_SERVER_WS": "ws://x", "GALAXIA_NODE_TOKEN": "t", "GALAXIA_NODE_ID": "machine-1"},
	} {
		if _, err := loadSandboxEnv(env(m)); err == nil {
			t.Fatalf("%s: want an error", name)
		}
	}
}

func TestSandboxNeverSelfUpdates(t *testing.T) {
	if sandboxSelfUpdates() {
		t.Fatal("a sandbox daemon must never self-update")
	}
	cmd, ok := commands["sandbox"]
	if !ok || !strings.Contains(cmd.summary, "never self-updates") {
		t.Fatalf("sandbox command: %+v", cmd)
	}
}

// TON-187: until the E2B template is rebuilt the server hands the agent the pre-rename
// TON618_* names; galaxia-daemon maps them in main (config.NormalizeLegacyEnv) before
// loadSandboxEnv reads GALAXIA_*.
func TestLoadSandboxEnvFromPreRenameNames(t *testing.T) {
	legacy := []string{"TON618_SERVER_WS=wss://example.test/ws/nodes", "TON618_NODE_TOKEN=galaxia_nt_x",
		"TON618_NODE_ID=sandbox-sbx_abc", "TON618_SANDBOX_ID=sbx_abc", "TON618_REQUEST_ID=req_1", "TON618_WORKSPACE_ID=ws1"}
	aliases, mapped := config.LegacyEnvAliases(legacy)
	if len(mapped) != len(legacy) {
		t.Fatalf("mapped %v", mapped)
	}
	got, err := loadSandboxEnv(func(k string) string { return aliases[k] })
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeID != "sandbox-sbx_abc" || got.Token != "galaxia_nt_x" || got.WorkspaceID != "ws1" || got.RequestID != "req_1" {
		t.Fatalf("env: %+v", got)
	}
}
