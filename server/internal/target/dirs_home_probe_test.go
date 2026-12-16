package target

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestListDirsHomeQueries: "~/" and "~/sub/" list the children of $HOME / $HOME/sub (absolute,
// dirs only, no hidden ones), sorted git repos first then by name; limit up to 100.
func TestListDirsHomeQueries(t *testing.T) {
	home := t.TempDir()
	for _, d := range []string{"dev/b", "dev/a/.git", "dev/a/inner", "Zed", ".cache"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lt := &LocalTarget{BaseEnv: map[string]string{"HOME": home}}
	exec := func(ctx context.Context, req ExecRequest) (*ExecResult, error) {
		req.Command = "HOME=" + ShellQuote(home) + "\n" + req.Command
		return lt.ExecOnce(ctx, req)
	}
	names := func(q string) []string {
		t.Helper()
		got, err := ListDirsViaExec(context.Background(), exec, q, 100)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, e := range got {
			if !strings.HasPrefix(e.Path, "/") {
				t.Fatalf("relative path %q", e.Path)
			}
			out = append(out, e.Name)
		}
		return out
	}
	if got := strings.Join(names("~/"), ","); got != "dev,Zed" {
		t.Fatalf("~/ = %s", got)
	}
	if got := strings.Join(names("~/dev/"), ","); got != "a,b" {
		t.Fatalf("~/dev/ = %s (git repo first, children only)", got)
	}
	if got := strings.Join(names("~/dev/b"), ","); got != "b" {
		t.Fatalf("~/dev/b = %s (prefix match among siblings)", got)
	}
}
