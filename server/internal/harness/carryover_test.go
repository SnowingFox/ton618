package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// The session-move scripts run for real against two config dirs on the local machine.
func TestSessionFileMovesBetweenConfigDirs(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	local := target.NewLocalTarget(t.TempDir(), t.TempDir(), nil)
	ctx := context.Background()
	payload := []byte(`{"type":"user","message":{"content":"第一条消息：修复会话注入"}}` + "\n" + strings.Repeat(`{"type":"assistant","message":"已完成 ✅"}`+"\n", 2000))

	// Claude Code: <config>/projects/<escaped cwd>/<id>.jsonl, re-homed under the new cwd.
	claudeID := "6f1c2a9e-1111-4222-8333-944455556666"
	srcFile := filepath.Join(src, "projects", "-Users-me-old-repo", claudeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(srcFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcFile, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := ReadSessionFile(ctx, local, protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: claudeID, ConfigDir: src}, MaxSessionFileBytes)
	if err != nil {
		t.Fatalf("ReadSessionFile: %v", err)
	}
	if string(f.Data) != string(payload) {
		t.Fatal("read session bytes differ")
	}
	if err := WriteSessionFile(ctx, local, f, "/home/u/work/repo (2)", dst); err != nil {
		t.Fatalf("WriteSessionFile: %v", err)
	}
	moved, err := os.ReadFile(filepath.Join(dst, "projects", "-home-u-work-repo--2-", claudeID+".jsonl"))
	if err != nil {
		t.Fatalf("moved claude session not found: %v", err)
	}
	if string(moved) != string(payload) {
		t.Fatal("moved claude session differs")
	}
	// Another session with that name stays, and the caller knows that the new one isn't there.
	f.Data = []byte("other")
	if err := WriteSessionFile(ctx, local, f, "/home/u/work/repo (2)", dst); !errors.Is(err, ErrOtherSessionFile) {
		t.Fatalf("second write: %v", err)
	}
	if again, _ := os.ReadFile(filepath.Join(dst, "projects", "-home-u-work-repo--2-", claudeID+".jsonl")); string(again) != string(payload) {
		t.Fatal("an existing session file must not be overwritten")
	}

	// Codex: <home>/sessions/YYYY/MM/DD/rollout-…-<id>.jsonl keeps its relative path.
	codexID := "01a278a1-3885-7d62-aefe-da6702188bd1"
	rel := filepath.Join("sessions", "2026", "12", "15", "rollout-2026-12-15T15-36-02-"+codexID+".jsonl")
	if err := os.MkdirAll(filepath.Join(src, filepath.Dir(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, rel), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	cf, err := ReadSessionFile(ctx, local, protocol.SessionOrigin{Harness: protocol.HarnessCodex, SessionID: codexID, ConfigDir: src}, MaxSessionFileBytes)
	if err != nil {
		t.Fatalf("ReadSessionFile codex: %v", err)
	}
	if cf.Rel != rel {
		t.Fatalf("codex rel = %q, want %q", cf.Rel, rel)
	}
	if err := WriteSessionFile(ctx, local, cf, "/anywhere", dst); err != nil {
		t.Fatalf("WriteSessionFile codex: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, rel)); err != nil || string(got) != string(payload) {
		t.Fatalf("moved codex session: %v", err)
	}

	// Missing session and unsafe ids.
	if _, err := ReadSessionFile(ctx, local, protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: "00000000-0000-0000-0000-000000000000", ConfigDir: src}, MaxSessionFileBytes); err != ErrSessionFileNotFound {
		t.Fatalf("missing session err = %v", err)
	}
	for _, bad := range []string{"../../etc/passwd", "x; rm -rf /", "short", "a b c d e f g h"} {
		if _, err := ReadSessionFile(ctx, local, protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: bad, ConfigDir: src}, MaxSessionFileBytes); err == nil {
			t.Fatalf("unsafe session id %q accepted", bad)
		}
	}
	if SessionMoveSupported(protocol.HarnessOpenCode) {
		t.Fatal("OpenCode sessions live in a database and are not moved")
	}
}

func TestClaudeProjectDirName(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/dev/ton618":                   "-Users-dev-ton618",
		"/private/tmp/t141-a":                 "-private-tmp-t141-a",
		"/Users/me/.ton618/worktrees/a_b/c.d": "-Users-me--ton618-worktrees-a-b-c-d",
		"/home/u/项目":                          "-home-u---",
	} {
		if got := claudeProjectDirName(in); got != want {
			t.Errorf("claudeProjectDirName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLongPromptsAvoidTheArgumentLimit(t *testing.T) {
	long := strings.Repeat("长", maxPromptArgBytes) // 3 bytes each: over the limit
	r := openCodeRunRequest([]string{"run", "--format", "json"}, long)
	if r.Shell || r.Command != "opencode" || string(r.Stdin) != long || strings.Contains(strings.Join(r.Args, " "), "长") {
		t.Fatal("a long opencode message goes in on stdin, never in the argument list")
	}
	short := openCodeRunRequest([]string{"run"}, "hi")
	if short.Shell || short.Command != "opencode" || short.Args[len(short.Args)-1] != "hi" {
		t.Fatalf("short message stays an argument: %+v", short)
	}
}
