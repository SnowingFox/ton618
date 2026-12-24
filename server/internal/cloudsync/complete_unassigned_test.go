package cloudsync_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// By TH-2784, from the review of #434. Only mine is a member checkout here. An unnamed worktree is not proof
// that some other member accepted responsibility for its work.
func TestOwnWorkIncludesAnUnassignedWorktree(t *testing.T) {
	for _, extra := range []string{"detached draft", "detached commit", "unassigned branch", "main checkout", "clean"} {
		t.Run(extra, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.MkdirAll(root, 0755); err != nil {
				t.Fatal(err)
			}
			main := filepath.Join(root, "work")
			if err := os.Rename(r.work, main); err != nil {
				t.Fatal(err)
			}
			r.git(main, "checkout", "-q", "--detach")
			r.work = filepath.Join(root, "mine")
			r.git(main, "worktree", "add", "-q", r.work, "ton/fix")
			r.write("app.txt", "v2\n")
			if res := r.save(); res.Commit == "" {
				t.Fatal("setup: nothing pushed")
			}
			scratch := filepath.Join(root, "scratch")
			switch extra {
			case "detached draft", "detached commit":
				r.git(main, "worktree", "add", "-q", "--detach", scratch, "main")
				if extra == "detached commit" {
					commitIn(r, scratch, "draft.md", "only here")
				} else {
					writeFile(t, scratch, "draft.md", "only here")
				}
			case "unassigned branch":
				r.git(main, "worktree", "add", "-q", "-b", "scratch", scratch, "main")
				commitIn(r, scratch, "draft.md", "only here")
			case "main checkout":
				writeFile(t, main, "draft.md", "only here")
			}
			for _, scope := range []string{"own", "whole"} {
				check := r.push().Complete
				if scope == "own" {
					check = func(ctx context.Context, root string) (cloudsync.Proof, error) {
						return r.push().CompleteOwn(ctx, root, nil)
					}
				}
				proof, err := check(t.Context(), root)
				t.Logf("%s: %+v err=%v", scope, proof, err)
				if err != nil || proof.Complete() != (extra == "clean") {
					t.Errorf("%s: unexpected proof for %s", scope, extra)
				}
			}
		})
	}
}
