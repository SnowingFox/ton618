package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TON-209: the prebuild scrub removes every credential a harness or galaxia could have left in a
// sandbox, and fails (no snapshot) when one is still there.
func TestCloudScrubScriptRemovesCredentials(t *testing.T) {
	home := t.TempDir()
	files := []string{
		".galaxia/env", ".git-credentials", ".claude/.credentials.json", ".codex/auth.json",
		".local/share/opencode/auth.json", ".config/opencode/auth.json", ".galaxia/codex-subscriptions/conn1/auth.json",
		".claude/projects/x/session.jsonl", ".codex/sessions/s.json",
	}
	for _, f := range files {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(home, ".claude", "settings.json")
	_ = os.WriteFile(keep, []byte("{}"), 0o600)
	cmd := exec.Command("sh", "-c", CloudScrubScript)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "scrubbed") {
		t.Fatalf("scrub: %v %s", err, out)
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			t.Fatalf("%s is still there after the scrub", f)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("the scrub must keep non-secret settings")
	}
}

func TestCloudScrubScriptFailsWhenACredentialStays(t *testing.T) {
	home := t.TempDir()
	// A credential the scrub can't remove (a directory where a file is expected).
	if err := os.MkdirAll(filepath.Join(home, ".codex", "auth.json", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", CloudScrubScript)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "still present") || !strings.Contains(string(out), ".codex/auth.json") {
		t.Fatalf("scrub must fail and name the file: %v %s", err, out)
	}
}

// TON-187: a sandbox or snapshot made before the rename keeps its secrets under ~/.ton618; the
// scrub removes those too.
func TestCloudScrubScriptRemovesPreRenameCredentials(t *testing.T) {
	home := t.TempDir()
	files := []string{".ton618/env", ".ton618/env.tmp", ".ton618/codex-subscriptions/conn1/auth.json", ".ton618/sessions/s.json"}
	for _, f := range files {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", CloudScrubScript)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "scrubbed") {
		t.Fatalf("scrub: %v %s", err, out)
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			t.Fatalf("%s is still there after the scrub", f)
		}
	}
}
