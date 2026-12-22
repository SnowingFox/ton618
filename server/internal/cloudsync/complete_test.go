package cloudsync_test

import (
	"context"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"os"
	"path/filepath"
	"testing"
)

// A push is complete only when nothing exists in the sandbox alone.
func TestCompletePush(t *testing.T) {
	for name, tc := range map[string]struct {
		change   func(r *pushRig, root string)
		complete bool
	}{
		"everything is pushed": {func(*pushRig, string) {}, true},
		"ignored files that can be rebuilt": {func(r *pushRig, _ string) {
			r.write("node_modules/dep/index.js", "x")
			r.write("node_modules/dep/test/server.key", "x")
		}, true},
		"ton618's own folders": {func(_ *pushRig, root string) {
			_ = os.MkdirAll(filepath.Join(root, ".drive"), 0o755)
			_ = os.WriteFile(filepath.Join(root, ".drive", "a.png"), []byte("x"), 0o600)
		}, true},
		"an ignored secret file": {func(r *pushRig, _ string) { r.write(".env", "x") }, false},
		"a changed file":         {func(r *pushRig, _ string) { r.write("app.txt", "v3\n") }, false},
		"an untracked file":      {func(r *pushRig, _ string) { r.write("new/file.txt", "x") }, false},
		"a commit":               {func(r *pushRig, _ string) { r.write("app.txt", "v3\n"); r.commit("more") }, false},
		"a stash": {func(r *pushRig, _ string) {
			r.write("app.txt", "v3\n")
			r.git(r.work, "stash", "-q")
		}, false},
		"another branch with a commit": {func(r *pushRig, _ string) {
			r.git(r.work, "checkout", "-q", "-b", "side")
			r.write("side.txt", "x")
			r.commit("side")
			r.git(r.work, "checkout", "-q", "ton/fix")
		}, false},
		"a tag on a commit that is not pushed": {func(r *pushRig, _ string) {
			r.write("app.txt", "v3\n")
			r.commit("tagged")
			r.git(r.work, "tag", "keep")
			r.git(r.work, "reset", "-q", "--hard", "HEAD~1")
		}, false},
		"a change in another worktree": {func(r *pushRig, root string) {
			r.git(r.work, "worktree", "add", "-q", "--detach", filepath.Join(root, "second"))
			_ = os.WriteFile(filepath.Join(root, "second", "x.txt"), []byte("x"), 0o600)
		}, false},
		"the remote branch moved back": {func(r *pushRig, _ string) {
			r.git(r.remote, "update-ref", "refs/heads/ton/fix", "refs/heads/main")
		}, false},
		"the remote branch is gone": {func(r *pushRig, _ string) { r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix") }, false},
		"the remote does not answer": {func(r *pushRig, _ string) {
			if err := os.Rename(r.remote, r.remote+".away"); err != nil {
				r.t.Fatal(err)
			}
		}, false},
		"a file outside the repository": {func(_ *pushRig, root string) {
			_ = os.WriteFile(filepath.Join(root, "notes.md"), []byte("x"), 0o600)
		}, false},
		"an unfinished merge": {func(r *pushRig, _ string) {
			_ = os.WriteFile(filepath.Join(r.work, ".git", "MERGE_HEAD"), []byte(r.git(r.work, "rev-parse", "HEAD")+"\n"), 0o600)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPushRig(t)
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(r.work, filepath.Join(root, "work")); err != nil {
				t.Fatal(err)
			}
			r.work = filepath.Join(root, "work")
			r.write(".gitignore", "node_modules/\n.env\n")
			r.write("app.txt", "v2\n")
			if res := r.save(); res.Commit == "" {
				t.Fatal("nothing was pushed")
			}
			tc.change(r, root)
			ok, why := r.push().Complete(context.Background(), root)
			if ok != tc.complete || (why == "") != ok {
				t.Fatalf("complete = %v (%s), want %v", ok, why, tc.complete)
			}
		})
	}
	if ok, _ := newPushRig(t).push().Complete(context.Background(), ""); ok {
		t.Fatal("complete without a known workspace")
	}
}

// Git names an ignored folder as a whole. A secret file inside it is still only in the sandbox.
func TestCompletePushLooksIntoIgnoredFolders(t *testing.T) {
	r := newPushRig(t)
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(r.work, filepath.Join(root, "work")); err != nil {
		t.Fatal(err)
	}
	r.work = filepath.Join(root, "work")
	r.write(".gitignore", "generated/\n")
	r.write("app.txt", "v2\n")
	if res := r.save(); res.Commit == "" {
		t.Fatal("nothing pushed")
	}
	if ok, why := r.push().Complete(context.Background(), root); !ok {
		t.Fatalf("setup: %s", why)
	}
	if !cloudsync.IsSecretPath("generated/.env") {
		t.Fatal("fixture mismatch")
	}
	r.write("generated/.env", "synthetic fixture\n")
	if ok, why := r.push().Complete(context.Background(), root); ok {
		t.Errorf("reported complete with only local generated/.env (%s)", why)
	}
}
