package main

import (
	"strings"
	"testing"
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
