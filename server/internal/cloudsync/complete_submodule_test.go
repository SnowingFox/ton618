package cloudsync_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// cloneWithSubmodule is a new clone of a project that has a submodule at vendor/lib. Nobody has checked it out.
func cloneWithSubmodule(t *testing.T) (r *pushRig, root string) {
	t.Helper()
	r = newPushRig(t)
	lib := filepath.Join(t.TempDir(), "lib")
	r.git(filepath.Dir(lib), "init", "-q", "-b", "main", lib)
	r.git(lib, "commit", "-q", "--allow-empty", "-m", "lib")
	r.sub("add", lib, "vendor/lib")
	r.commit("a submodule")
	r.git(r.work, "push", "-q", "origin", "HEAD:refs/heads/ton/fix")
	root = filepath.Join(t.TempDir(), "workspace")
	r.git(filepath.Dir(root), "clone", "-q", "-b", "ton/fix", r.remote, filepath.Join(root, "work"))
	r.work = filepath.Join(root, "work")
	return r, root
}

func (r *pushRig) sub(args ...string) {
	r.t.Helper()
	r.git(r.work, append([]string{"-c", "protocol.file.allow=always", "submodule", "--quiet"}, args...)...)
}

// commitInSubmodule checks it out and makes a commit there, which is nowhere else.
func commitInSubmodule(r *pushRig) {
	r.t.Helper()
	r.sub("update", "--init")
	r.write("vendor/lib/own.txt", "x")
	r.git(filepath.Join(r.work, "vendor/lib"), "add", "own.txt")
	r.git(filepath.Join(r.work, "vendor/lib"), "commit", "-q", "-m", "own")
}

// A submodule that nobody checked out holds no work, so it is no reason to warn (TON-548). Everything else about one is.
func TestCompletePushWithASubmodule(t *testing.T) {
	const checkedOut, files, changed = "a submodule was checked out", "there are files in the folder of the submodule vendor/lib", "files are not committed"
	empty := func(r *pushRig) {
		removeAll(r.t, filepath.Join(r.work, "vendor/lib"))
		if err := os.Mkdir(filepath.Join(r.work, "vendor/lib"), 0o755); err != nil {
			r.t.Fatal(err)
		}
	}
	move := func(r *pushRig) {
		r.git(r.work, "update-index", "--cacheinfo", "160000,"+r.git(r.work, "rev-parse", "HEAD")+",vendor/lib")
	}
	push := func(r *pushRig, msg string) {
		r.git(r.work, "commit", "-q", "-m", msg)
		r.git(r.work, "push", "-q", "origin", "HEAD:refs/heads/ton/fix")
	}
	for name, tc := range map[string]struct {
		change func(r *pushRig)
		doubt  string // "" = everything is saved
	}{
		"an unchanged clone": {func(*pushRig) {}, ""},
		"work beside it, saved": {func(r *pushRig) {
			r.write("app.txt", "v2\n")
			if r.save().Commit == "" {
				r.t.Fatal("nothing was pushed")
			}
		}, ""},
		"only announced":                  {func(r *pushRig) { r.sub("init") }, ""},
		"checked out and nothing changed": {func(r *pushRig) { r.sub("update", "--init") }, checkedOut},
		"a commit of its own":             {commitInSubmodule, checkedOut},
		"a commit, and the folder emptied": {func(r *pushRig) {
			commitInSubmodule(r)
			empty(r)
			r.git(r.work, "submodule", "--quiet", "deinit", "-f", "vendor/lib")
		}, checkedOut},
		"a commit, and the submodule removed and pushed": {func(r *pushRig) {
			commitInSubmodule(r)
			r.git(r.work, "rm", "-q", "-f", "vendor/lib")
			push(r, "without it")
		}, checkedOut},
		"a file in the empty folder": {func(r *pushRig) { r.write("vendor/lib/notes.md", "x") }, files},
		"a file there, and git is told to be silent": {func(r *pushRig) {
			r.git(r.work, "config", "submodule.vendor/lib.ignore", "all")
			r.write("vendor/lib/notes.md", "x")
		}, files},
		"a folder that nobody can read": {func(r *pushRig) { r.write("vendor/lib/notes.md", "x"); r.lock("vendor/lib") }, "not everything can be read"},
		"a link in its place": {func(r *pushRig) {
			removeAll(r.t, filepath.Join(r.work, "vendor/lib"))
			if err := os.Symlink(r.remote, filepath.Join(r.work, "vendor/lib")); err != nil {
				r.t.Fatal(err)
			}
		}, "there is a link in the place of the submodule vendor/lib"},
		"the folder is gone": {func(r *pushRig) { removeAll(r.t, filepath.Join(r.work, "vendor/lib")) }, changed},
		"the entry moved":    {move, changed},
		"the entry moved, and git is told to be silent": {func(r *pushRig) {
			r.git(r.work, "config", "submodule.vendor/lib.ignore", "all")
			move(r)
		}, changed},
		"the entry moved and committed":         {func(r *pushRig) { move(r); r.git(r.work, "commit", "-q", "-m", "moved") }, "the remote does not have this commit"},
		"the entry moved, committed and pushed": {func(r *pushRig) { move(r); push(r, "moved") }, ""},
		"a second one with a name that git quotes": {func(r *pushRig) {
			r.git(r.work, "update-index", "--add", "--cacheinfo", "160000,"+r.git(r.work, "rev-parse", "HEAD")+",a\"b")
			r.write("a\"b/notes.md", "x")
			push(r, "quoted")
		}, "a name that can't be read"},
		"checked out in another worktree": {func(r *pushRig) {
			second := filepath.Join(filepath.Dir(r.work), "second")
			r.git(r.work, "worktree", "add", "-q", "--detach", second)
			r.git(second, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
		}, checkedOut},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, root := cloneWithSubmodule(t)
			tc.change(r)
			for how, look := range map[string]func(context.Context, string) (cloudsync.Proof, error){"asked": r.push().Complete, "known": r.push().KnownPushed} {
				proof, err := look(context.Background(), root)
				if err != nil {
					t.Fatalf("%s: %v", how, err)
				}
				if proof.Complete() != (tc.doubt == "") || !strings.Contains(proof.Doubt, tc.doubt) {
					t.Errorf("%s: %+v, want %q", how, proof, tc.doubt)
				}
			}
		})
	}
}

// A commit was made in the submodule of a second worktree, whose folder was then deleted. Git's record of that worktree still has
// the only copy, whatever lies at the old path now (TH-2784's review).
func TestCompletePushAfterAWorktreeIsGone(t *testing.T) {
	const other = "something else is in the folder of a worktree"
	clone := func(r *pushRig, second string) {
		r.git(filepath.Dir(second), "clone", "-q", "-b", "ton/fix", r.remote, second)
	}
	for name, tc := range map[string]struct {
		change func(r *pushRig, second string)
		doubt  string // "" = everything is saved
	}{
		"nothing is there":       {func(*pushRig, string) {}, "a worktree is missing"},
		"another clone is there": {clone, other},
		"an empty folder is there": {func(r *pushRig, second string) {
			if err := os.Mkdir(second, 0o755); err != nil {
				r.t.Fatal(err)
			}
		}, other},
		"git has lost its path": {func(r *pushRig, _ string) {
			removeAll(r.t, filepath.Join(r.work, ".git", "worktrees", "second", "gitdir"))
		}, "git doesn't know where a worktree is"},
		"git has deleted its record": {func(r *pushRig, _ string) { r.git(r.work, "worktree", "prune") }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, root := cloneWithSubmodule(t)
			second := filepath.Join(r.work, "second") // inside, so that git finds a repository around an empty folder
			r.git(r.work, "worktree", "add", "-q", "--detach", second)
			r.git(second, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
			commitIn(r, filepath.Join(second, "vendor/lib"), "own.txt", "x")
			removeAll(t, second)
			tc.change(r, second)
			alone := func(ctx context.Context, root string) (cloudsync.Proof, error) {
				return r.push().CompleteOwn(ctx, root, nil)
			}
			for how, look := range map[string]func(context.Context, string) (cloudsync.Proof, error){"asked": r.push().Complete, "known": r.push().KnownPushed, "own": alone} {
				proof, err := look(context.Background(), root)
				if err != nil {
					t.Fatalf("%s: %v", how, err)
				}
				if proof.Complete() != (tc.doubt == "") || !strings.Contains(proof.Doubt, tc.doubt) {
					t.Errorf("%s: %+v, want %q", how, proof, tc.doubt)
				}
			}
		})
	}
}

// Where threads share a clone, only the submodules of one's own worktree count.
func TestOwnWorkBesideTheSubmoduleOfAnother(t *testing.T) {
	r, root := cloneWithSubmodule(t)
	second := filepath.Join(root, "second")
	r.git(r.work, "worktree", "add", "-q", "-b", "ton/other", second)
	r.git(second, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
	others := []cloudsync.Checkout{{Dir: second, Branch: "ton/other"}}
	if proof, err := r.push().CompleteOwn(context.Background(), root, others); err != nil || !proof.Complete() {
		t.Errorf("beside the submodule of another thread: %+v, %v", proof, err)
	}
	if proof, err := r.push().CompleteOwn(context.Background(), root, nil); err != nil || proof.Complete() {
		t.Errorf("a worktree that belongs to nobody: %+v, %v", proof, err)
	}
	commitInSubmodule(r)
	if proof, err := r.push().CompleteOwn(context.Background(), root, others); err != nil || !strings.Contains(proof.Doubt, "a submodule was checked out") {
		t.Errorf("one's own: %+v, %v", proof, err)
	}
	removeAll(t, filepath.Join(r.work, ".git", "modules"))
	r.git(r.work, "submodule", "--quiet", "deinit", "--all", "-f")
	removeAll(t, second)
	if proof, err := r.push().CompleteOwn(context.Background(), root, others); err != nil || !strings.Contains(proof.Doubt, "a submodule was checked out") {
		t.Errorf("the other thread's folder is gone, and nobody can say whose work is left: %+v, %v", proof, err)
	}
}
