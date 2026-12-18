package harness

import (
	"reflect"
	"strings"
	"testing"
)

// TON-194: a project's other folders reach the agent as extra roots: Claude Code --add-dir per
// folder, Codex writable roots in workspace-write (none in read-only or full access).
func TestExtraDirsReachTheHarness(t *testing.T) {
	args := strings.Join(buildClaudeArgs(TurnRequest{Cwd: "/w/web", ExtraDirs: []string{"/w/api", " ", "/w/docs"}}), " ")
	if !strings.Contains(args, "--add-dir /w/api --add-dir /w/docs") || strings.Count(args, "--add-dir") != 2 {
		t.Fatalf("claude args = %s", args)
	}
	if strings.Contains(strings.Join(buildClaudeArgs(TurnRequest{Cwd: "/w/web"}), " "), "--add-dir") {
		t.Fatal("a single-folder project must not pass --add-dir")
	}

	ww := codexSandboxPolicy("workspaceWrite", []string{"/w/api", "~/rel", "/w/docs"})
	if !reflect.DeepEqual(ww["writableRoots"], []string{"/w/api", "/w/docs"}) {
		t.Fatalf("writable roots = %v", ww)
	}
	if _, ok := codexSandboxPolicy("workspaceWrite", nil)["writableRoots"]; ok {
		t.Fatal("no roots for a single-folder project")
	}
	if _, ok := codexSandboxPolicy("readOnly", []string{"/w/api"})["writableRoots"]; ok {
		t.Fatal("read-only must stay read-only")
	}
}
