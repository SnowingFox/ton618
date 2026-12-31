package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// Only a long session with a compaction near its end goes on in a new file, and that one reaches the old subagents.
func TestALongSessionGoesOnInANewFile(t *testing.T) {
	const sid = "3b1f6c52-0d7a-4e19-9c84-5a2e7d10b6f3"
	mark := `{"type":"system","subtype":"compact_boundary"}` + "\n"
	line := `{"type":"user","message":"` + strings.Repeat("x", 1000) + `"}` + "\n"
	for name, tc := range map[string]struct {
		text   string
		change func(*TurnRequest)
		want   bool
	}{
		"long, compacted lately":    {text: strings.Repeat(line, 90) + mark + line, want: true},
		"short":                     {text: line + mark + line},
		"never compacted":           {text: strings.Repeat(line, 90)},
		"compacted long ago":        {text: mark + strings.Repeat(line, 90)},
		"it forks already (rewind)": {text: strings.Repeat(line, 90) + mark, change: func(r *TurnRequest) { r.ForkSession, r.ResumeSessionAt = true, "m-1" }},
		"another session":           {text: strings.Repeat(line, 90) + mark, change: func(r *TurnRequest) { r.ProviderSessionID = "00000000-0000-4000-8000-000000000000" }},
		"of another folder":         {text: strings.Repeat(line, 90) + mark, change: func(r *TurnRequest) { r.Cwd = "/other" }},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			folder := filepath.Join(dir, "projects", "-w")
			for _, d := range []string{"subagents", "tool-results"} {
				if err := os.MkdirAll(filepath.Join(folder, sid, d), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(folder, sid, d, "one"), []byte(d), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(folder, sid+".jsonl")
			if err := os.WriteFile(file, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			req := TurnRequest{ProviderSessionID: sid, Cwd: "/w", ExtraEnv: map[string]string{"CLAUDE_CONFIG_DIR": dir}}
			if tc.change != nil {
				tc.change(&req)
			}
			next, err := goOnInNewFile(context.Background(), target.NewLocalTarget(dir, "", nil), req, 40<<10, 20<<10)
			if err != nil || (next != "") != tc.want {
				t.Fatalf("next = %q, %v, want one: %v", next, err, tc.want)
			}
			if raw, err := os.ReadFile(file); err != nil || string(raw) != tc.text {
				t.Fatal("the old file has changed")
			}
			if !tc.want {
				return
			}
			// Stopped before the new session came to be, the thread tries again with another one.
			last, err := goOnInNewFile(context.Background(), target.NewLocalTarget(dir, "", nil), req, 40<<10, 20<<10)
			if err != nil || last == "" || last == next {
				t.Fatalf("the second try = %q, %v", last, err)
			}
			for _, d := range []string{"subagents", "tool-results"} {
				for _, id := range []string{last, sid} {
					if raw, err := os.ReadFile(filepath.Join(folder, id, d, "one")); err != nil || string(raw) != d {
						t.Fatalf("%s doesn't reach its %s: %q, %v", id, d, raw, err)
					}
				}
				// Claude Code deletes the old session one day.
				if info, err := os.Lstat(filepath.Join(folder, last, d)); err != nil || !info.IsDir() {
					t.Fatalf("the newest session has no %s of its own: %v", d, err)
				}
			}
			if err := os.RemoveAll(file); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(filepath.Join(dir, ".ton618", "agent-sessions", sid+".jsonl")); err != nil || string(raw) != tc.text {
				t.Fatalf("the old file is gone with its first name: %v", err)
			}
			if args := strings.Join(buildClaudeArgs(TurnRequest{ProviderSessionID: sid, ForkSession: true, ForkInto: next}), " "); !strings.Contains(args, "--resume "+sid+" --fork-session --session-id "+next) {
				t.Fatalf("args = %s", args)
			}
		})
	}
}
