package cloudsync_test

import (
	"context"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A push is complete only when nothing exists in the sandbox alone.
func TestCompletePush(t *testing.T) {
	for name, tc := range map[string]struct {
		change   func(r *pushRig, root string)
		complete bool
		left     []string // all that is missing
		fails    bool     // the check itself
	}{
		"everything is pushed": {func(*pushRig, string) {}, true, nil, false},
		"ignored files that can be rebuilt": {func(r *pushRig, _ string) {
			r.write("node_modules/dep/index.js", "x")
			r.write("node_modules/dep/test/server.key", "x")
		}, true, nil, false},
		"ton618's own folders": {func(_ *pushRig, root string) {
			_ = os.MkdirAll(filepath.Join(root, ".drive"), 0o755)
			_ = os.WriteFile(filepath.Join(root, ".drive", "a.png"), []byte("x"), 0o600)
		}, true, nil, false},
		"an ignored secret file":            {func(r *pushRig, _ string) { r.write(".env", "x") }, false, []string{".env"}, false},
		"a secret file that nobody ignores": {func(r *pushRig, _ string) { r.write("deploy/id_rsa", "x"); r.write(".env", "x") }, false, []string{".env", "deploy/id_rsa"}, false},
		"a secret file and another one":     {func(r *pushRig, _ string) { r.write("deploy/id_rsa", "x"); r.write("new.txt", "x") }, false, nil, false},
		"a changed file":                    {func(r *pushRig, _ string) { r.write("app.txt", "v3\n") }, false, nil, false},
		"an untracked file":                 {func(r *pushRig, _ string) { r.write("new/file.txt", "x") }, false, nil, false},
		"a commit":                          {func(r *pushRig, _ string) { r.write("app.txt", "v3\n"); r.commit("more") }, false, nil, false},
		"a stash": {func(r *pushRig, _ string) {
			r.write("app.txt", "v3\n")
			r.git(r.work, "stash", "-q")
		}, false, nil, false},
		"another branch with a commit": {func(r *pushRig, _ string) {
			r.git(r.work, "checkout", "-q", "-b", "side")
			r.write("side.txt", "x")
			r.commit("side")
			r.git(r.work, "checkout", "-q", "ton/fix")
		}, false, nil, false},
		"a tag on a commit that is not pushed": {func(r *pushRig, _ string) {
			r.write("app.txt", "v3\n")
			r.commit("tagged")
			r.git(r.work, "tag", "keep")
			r.git(r.work, "reset", "-q", "--hard", "HEAD~1")
		}, false, nil, false},
		"a change in another worktree": {func(r *pushRig, root string) {
			r.git(r.work, "worktree", "add", "-q", "--detach", filepath.Join(root, "second"))
			_ = os.WriteFile(filepath.Join(root, "second", "x.txt"), []byte("x"), 0o600)
		}, false, nil, false},
		"the remote branch moved back": {func(r *pushRig, _ string) {
			r.git(r.remote, "update-ref", "refs/heads/ton/fix", "refs/heads/main")
		}, false, nil, false},
		"the remote branch is gone": {func(r *pushRig, _ string) { r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix") }, false, nil, false},
		"the remote does not answer": {func(r *pushRig, _ string) {
			if err := os.Rename(r.remote, r.remote+".away"); err != nil {
				r.t.Fatal(err)
			}
		}, false, nil, true},
		"a file outside the repository": {func(_ *pushRig, root string) {
			_ = os.WriteFile(filepath.Join(root, "notes.md"), []byte("x"), 0o600)
		}, false, nil, false},
		"an unfinished merge": {func(r *pushRig, _ string) {
			_ = os.WriteFile(filepath.Join(r.work, ".git", "MERGE_HEAD"), []byte(r.git(r.work, "rev-parse", "HEAD")+"\n"), 0o600)
		}, false, nil, false},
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
			left, doubt, err := r.push().Complete(context.Background(), root)
			if (err != nil) != tc.fails || (err == nil && doubt == "" && len(left) == 0) != tc.complete || !slices.Equal(left, tc.left) {
				t.Fatalf("left %q, doubt %q, %v, want complete %v, left %q", left, doubt, err, tc.complete, tc.left)
			}
		})
	}
	if _, _, err := newPushRig(t).push().Complete(context.Background(), ""); err == nil {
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
	if left, doubt, err := r.push().Complete(context.Background(), root); err != nil || doubt != "" || left != nil {
		t.Fatalf("setup: %q %q %v", left, doubt, err)
	}
	if !cloudsync.IsSecretPath("generated/.env") {
		t.Fatal("fixture mismatch")
	}
	r.write("generated/.env", "synthetic fixture\n")
	if left, doubt, err := r.push().Complete(context.Background(), root); err != nil || doubt != "" || !slices.Equal(left, []string{"generated/.env"}) {
		t.Errorf("left %q, doubt %q, %v, want it to name generated/.env", left, doubt, err)
	}
}

// A check that ends well and says nothing, or only half of its answer, is no proof (TH-2784).
func TestCompletePushNeedsAFullAnswer(t *testing.T) {
	for _, out := range []string{"", "\n", "complete\n", "complete\n\n", "complete\nH4sIAAAA"} {
		push := cloudsync.BranchPush{Branch: "ton/fix", Default: "main", Run: func(context.Context, string, []byte) (cloudsync.ShellOutput, error) {
			return cloudsync.ShellOutput{Stdout: out}, nil
		}}
		if left, doubt, err := push.Complete(context.Background(), "/workspace"); err == nil {
			t.Errorf("the answer %q: left %q, doubt %q, no error", out, left, doubt)
		}
	}
}

// A sandbox can end without a warning only when nobody made anything in it since the checkout. Nothing was ever pushed
// here, as for a person without a Git account (TON-419).
func TestUntouched(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r *pushRig, root string)
		want   bool
	}{
		"as cloned":             {func(*pushRig, string) {}, true},
		"on the default branch": {func(r *pushRig, _ string) { r.git(r.work, "checkout", "-q", "main") }, true},
		"not on a branch":       {func(r *pushRig, _ string) { r.git(r.work, "checkout", "-q", "--detach") }, true},
		"installed packages":    {func(r *pushRig, _ string) { r.write("node_modules/dep/index.js", "x") }, true},
		"files for Drive":       {func(_ *pushRig, root string) { writeAt(root, ".drive/a.md") }, true}, // they have a check of their own
		"an ignored file":       {func(r *pushRig, _ string) { r.write("build/out.bin", "x") }, false},
		"a secret file":         {func(r *pushRig, _ string) { r.write(".env", "x") }, false},
		"a changed file":        {func(r *pushRig, _ string) { r.write("app.txt", "changed\n") }, false},
		"a new file":            {func(r *pushRig, _ string) { r.write("new.txt", "x") }, false},
		"a commit":              {func(r *pushRig, _ string) { r.write("new.txt", "x"); r.commit("new") }, false},
		"a commit on another branch": {func(r *pushRig, _ string) {
			r.git(r.work, "checkout", "-q", "-b", "side")
			r.write("side.txt", "x")
			r.commit("side")
			r.git(r.work, "checkout", "-q", "ton/fix")
		}, false},
		"a stash":                      {func(r *pushRig, _ string) { r.write("app.txt", "changed\n"); r.git(r.work, "stash", "-q") }, false},
		"a file beside the repository": {func(_ *pushRig, root string) { writeAt(root, "notes.md") }, false},
		"the remote doesn't answer": {func(r *pushRig, _ string) {
			if err := os.Rename(r.remote, r.remote+".away"); err != nil {
				r.t.Fatal(err)
			}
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
			r.git(r.work, "checkout", "-q", "main")
			r.write(".gitignore", "node_modules/\nbuild/\n.env\n")
			r.write("app.txt", "v1\n")
			r.commit("base")
			r.git(r.work, "push", "-q", "origin", "main")
			r.git(r.work, "checkout", "-q", "-B", "ton/fix")
			tc.change(r, root)
			if got, err := r.push().Untouched(context.Background(), root); got != tc.want {
				t.Errorf("untouched %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func writeAt(root, name string) {
	p := filepath.Join(root, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte("x"), 0o600)
}
