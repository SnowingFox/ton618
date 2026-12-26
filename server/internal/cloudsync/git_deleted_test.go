package cloudsync

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A file that a bundle lacks is either deleted or left out, and only the sandbox can say which. What it says it deleted may be
// deleted on the person's device, so nothing else is ever named there (TON-372).
func TestASandboxNamesWhatItDeleted(t *testing.T) {
	remote, d, sb := filepath.Join(t.TempDir(), "remote.git"), filepath.Join(t.TempDir(), "web"), filepath.Join(t.TempDir(), "sandbox")
	run(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", remote)
	run(t, filepath.Dir(d), "clone", "-q", remote, d)
	for _, f := range []string{"committed.txt", "kept.txt", "tracked-ignored.txt"} {
		put(t, d, f, "base\n")
	}
	run(t, d, "add", ".")
	run(t, d, "commit", "-qm", "base")
	run(t, d, "push", "-q", "origin", "HEAD:main")
	run(t, d, "fetch", "-q")
	for _, f := range []string{"draft.txt", "large.txt", "link.txt", "ignored.txt", "dir/one.txt", "umlaut-ü.txt"} {
		put(t, d, f, "untracked\n")
	}
	pack := func(dir string) (string, Summary) {
		t.Helper()
		file, s := filepath.Join(t.TempDir(), "x.bundle"), Summary{}
		if err := bundle(context.Background(), dir, file, Request{Kind: Git, Default: "main", Limits: Policy()}, &s); err != nil {
			t.Fatal(err)
		}
		return file, s
	}
	file, left := pack(d)
	if left.Deleted != nil {
		t.Errorf("a device names deletions: %v", left.Deleted)
	}
	run(t, filepath.Dir(sb), "clone", "-q", remote, sb)
	run(t, sb, "switch", "-qc", "ton618/x")
	if err := overlay(t.Context(), sb, file, Request{Kind: Git, Branch: "ton618/x", Limits: Policy()}); err != nil {
		t.Fatal(err)
	}
	if _, s := pack(sb); s.Deleted != nil || s.Skipped != nil {
		t.Errorf("nothing changed: deleted %v, skipped %v", s.Deleted, s.Skipped)
	}

	run(t, sb, "rm", "-q", "committed.txt")
	run(t, sb, "commit", "-qm", "deleted in a commit")
	for _, f := range []string{"draft.txt", "dir/one.txt", "umlaut-ü.txt", "link.txt"} {
		if err := os.Remove(filepath.Join(sb, f)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("kept.txt", filepath.Join(sb, "link.txt")); err != nil {
		t.Fatal(err)
	}
	put(t, sb, "large.txt", strings.Repeat("x", DefaultGitUntrackedMaxBytes+1))
	put(t, sb, ".gitignore", "ignored.txt\n")
	_, s := pack(sb)
	slices.Sort(s.Deleted)
	if want := []string{"committed.txt", "dir/one.txt", "draft.txt", "umlaut-ü.txt"}; !slices.Equal(s.Deleted, want) {
		t.Errorf("deleted %v, want %v", s.Deleted, want)
	}
	if want := []string{"ignored.txt", "large.txt", "link.txt"}; !slices.Equal(s.Skipped, want) {
		t.Errorf("left out %v, want %v", s.Skipped, want)
	}
}
