package cloudsync_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// Two crew threads work in one clone, each in its own worktree on its own branch (TON-430). Own asks about one of them.
func TestOwnWorkIsProvenBesideTheWorkOfOthers(t *testing.T) {
	for name, tc := range map[string]struct {
		change     func(r *pushRig, other string)
		own, whole bool
	}{
		"both are pushed":            {func(*pushRig, string) {}, true, true},
		"the other has a change":     {func(r *pushRig, other string) { writeFile(r.t, other, "app.txt", "v9\n") }, true, false},
		"the other has a new file":   {func(r *pushRig, other string) { writeFile(r.t, other, "new.txt", "x") }, true, false},
		"the other has a commit":     {func(r *pushRig, other string) { commitIn(r, other, "app.txt", "v9\n") }, true, false},
		"the other has a stash":      {func(r *pushRig, other string) { writeFile(r.t, other, "app.txt", "v9\n"); r.git(other, "stash", "-q") }, true, false},
		"the other's folder is gone": {func(r *pushRig, other string) { removeAll(r.t, other) }, true, false},
		"the other's branch moved on elsewhere": {func(r *pushRig, _ string) {
			clone := filepath.Join(r.t.TempDir(), "elsewhere")
			r.git(filepath.Dir(clone), "clone", "-q", "-b", "ton/other", r.remote, clone)
			commitIn(r, clone, "later.txt", "x")
			r.git(clone, "push", "-q", "origin", "ton/other")
		}, true, false}, // the clone doesn't know the remote's newer commit, so the whole can't be told
		"its own change":        {func(r *pushRig, _ string) { r.write("app.txt", "v3\n") }, false, false},
		"its own commit":        {func(r *pushRig, _ string) { r.write("app.txt", "v3\n"); r.commit("more") }, false, false},
		"its own stash":         {func(r *pushRig, _ string) { r.write("app.txt", "v3\n"); r.git(r.work, "stash", "-q") }, false, false},
		"its own secret file":   {func(r *pushRig, _ string) { r.write(".env", "x") }, false, false},
		"its own merge is open": {func(r *pushRig, _ string) { gitFile(r, "MERGE_HEAD", r.git(r.work, "rev-parse", "HEAD")+"\n") }, false, false},
		"a branch of nobody":    {func(r *pushRig, _ string) { looseBranch(r) }, false, false},
		// Found by TH-2784 in the review of #434: nobody but this thread can have made these.
		"a draft in a detached worktree of nobody": {func(r *pushRig, other string) {
			scratch := filepath.Join(filepath.Dir(other), "scratch")
			r.git(r.work, "worktree", "add", "-q", "--detach", scratch)
			writeFile(r.t, scratch, "draft.md", "x")
		}, false, false},
		"a commit in a detached worktree of nobody": {func(r *pushRig, other string) {
			scratch := filepath.Join(filepath.Dir(other), "scratch")
			r.git(r.work, "worktree", "add", "-q", "--detach", scratch)
			commitIn(r, scratch, "more.txt", "x")
		}, false, false},
		"a new branch in a worktree of nobody": {func(r *pushRig, other string) {
			scratch := filepath.Join(filepath.Dir(other), "scratch")
			r.git(r.work, "worktree", "add", "-q", "-b", "try", scratch)
			commitIn(r, scratch, "more.txt", "x")
		}, false, false},
		"a clean detached worktree of nobody": {func(r *pushRig, other string) {
			r.git(r.work, "worktree", "add", "-q", "--detach", filepath.Join(filepath.Dir(other), "scratch"))
		}, true, true},
		"the other thread's folder is on another branch": {func(r *pushRig, other string) {
			r.git(other, "checkout", "-q", "-b", "elsewhere")
			commitIn(r, other, "more.txt", "x")
		}, false, false},
		"a file outside, whose is it": {func(r *pushRig, _ string) {
			writeFile(r.t, filepath.Dir(r.work), "notes.md", "x")
		}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			main := filepath.Join(root, "work")
			if err := os.Rename(r.work, main); err != nil {
				t.Fatal(err)
			}
			r.git(main, "checkout", "-q", "--detach")
			r.work = filepath.Join(root, "mine")
			other := filepath.Join(root, "other")
			r.git(main, "worktree", "add", "-q", r.work, "ton/fix")
			r.git(main, "worktree", "add", "-q", "-b", "ton/other", other)
			r.write(".gitignore", ".env\n")
			r.write("app.txt", "v2\n")
			if res := r.save(); res.Commit == "" {
				t.Fatal("nothing was pushed")
			}
			commitIn(r, other, "other.txt", "x")
			r.git(other, "push", "-q", "origin", "ton/other")
			tc.change(r, other)
			for scope, want := range map[string]bool{"own": tc.own, "whole": tc.whole} {
				check := r.push().Complete
				if scope == "own" {
					check = func(ctx context.Context, root string) (cloudsync.Proof, error) {
						return r.push().CompleteOwn(ctx, root, []cloudsync.Checkout{{Dir: other, Branch: "ton/other"}})
					}
				}
				proof, err := check(context.Background(), root)
				if err != nil || proof.Complete() != want {
					t.Errorf("%s: %+v, %v, want proven %v", scope, proof, err, want)
				}
			}
		})
	}
}

// The thread that a sandbox was made for works in the main checkout, and one that joined in a worktree (TON-614). Each is proven
// beside the other, and never without its own commit.
func TestWorkInTheMainCheckoutIsProvenBesideAWorktree(t *testing.T) {
	r := newPushRig(t)
	root := t.TempDir()
	main := filepath.Join(root, "work")
	if err := os.Rename(r.work, main); err != nil {
		t.Fatal(err)
	}
	r.work = main
	mine := cloudsync.Checkout{Dir: main, Branch: "ton/fix"}
	other := cloudsync.Checkout{Dir: filepath.Join(root, "other"), Branch: "ton/other"}
	r.git(main, "worktree", "add", "-q", "-b", "ton/other", other.Dir)
	r.write("app.txt", "v2\n")
	r.save()
	commitIn(r, other.Dir, "other.txt", "x")
	r.git(other.Dir, "push", "-q", "origin", "ton/other")
	proven := func(what string, of, beside cloudsync.Checkout, want bool) {
		t.Helper()
		r.work = of.Dir
		push := r.push()
		push.Branch = of.Branch
		if proof, err := push.CompleteOwn(context.Background(), root, []cloudsync.Checkout{beside}); err != nil || proof.Complete() != want {
			t.Errorf("%s: %+v, %v, want proven %v", what, proof, err, want)
		}
	}
	proven("the main checkout", mine, other, true)
	proven("the worktree", other, mine, true)
	commitIn(r, main, "app.txt", "v3\n")
	proven("the worktree beside new work in the main checkout", other, mine, true)
	proven("the main checkout with a new commit", mine, other, false)
	commitIn(r, other.Dir, "other.txt", "y")
	proven("the worktree with a new commit", other, mine, false)
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}

func commitIn(r *pushRig, dir, name, text string) {
	r.t.Helper()
	writeFile(r.t, dir, name, text)
	r.git(dir, "add", "-A")
	r.git(dir, "commit", "-q", "-m", "more")
}

func gitFile(r *pushRig, name, text string) {
	r.t.Helper()
	path := r.git(r.work, "rev-parse", "--path-format=absolute", "--git-path", name)
	writeFile(r.t, filepath.Dir(path), filepath.Base(path), text)
}

func looseBranch(r *pushRig) {
	r.t.Helper()
	sha := r.git(r.work, "commit-tree", "-m", "loose", "HEAD^{tree}", "-p", "HEAD")
	r.git(r.work, "branch", "loose", strings.TrimSpace(sha))
}
