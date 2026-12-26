package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// The worktrees of the checkout are no earlier files, whatever their names are. A draft beside one, or in the place of one that was
// moved away, is.
func TestEarlierFilesLeaveOutOnlyTheWorktrees(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	local := target.NewLocalTarget(root, "", nil)
	repo := filepath.Join(root, "project")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
	}
	put := func(rel string) {
		t.Helper()
		name := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("existing draft"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", repo)
	put("project/file.txt")
	git("-C", repo, "add", "file.txt")
	git("-C", repo, "-c", "user.name=Review", "-c", "user.email=review@example.invalid", "commit", "-qm", "one")
	put("early.md")
	check := func(name string, want ...string) {
		t.Run(name, func(t *testing.T) {
			got, err := earlierFiles(t.Context(), local, root, repo)
			slices.Sort(got)
			slices.Sort(want)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("want %q, got %q, err=%v", want, got, err)
			}
		})
	}
	add := func(rel string) {
		git("-C", repo, "worktree", "add", "-q", "--detach", filepath.Join(root, rel), "HEAD")
	}
	add("topic tree")
	add("nested/branch")
	check("only real draft", "early.md")
	put("nested/notes.md")
	check("draft next to nested worktree", "early.md", "nested")
	add("新分支")
	check("non-English worktree", "early.md", "nested")
	git("-C", repo, "worktree", "remove", filepath.Join(root, "新分支"))
	add("review [2]")
	check("brackets in worktree name", "early.md", "nested")
	git("-C", repo, "worktree", "remove", filepath.Join(root, "review [2]"))
	// A linked checkout was moved on disk, and a new folder with an earlier draft has taken its old name.
	if err := os.Rename(filepath.Join(root, "topic tree"), filepath.Join(root, "nested", "moved tree")); err != nil {
		t.Fatal(err)
	}
	put("topic tree/earlier.md")
	check("old name now holds an ordinary draft", "early.md", "nested", "topic tree")
	for _, name := range []string{"early.md", "nested/notes.md", "topic tree/earlier.md"} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != "existing draft" {
			t.Fatalf("draft %q changed", name)
		}
	}
}
