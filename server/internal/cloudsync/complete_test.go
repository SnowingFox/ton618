package cloudsync_test

import (
	"context"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
		"merged, and the branch is deleted": {func(r *pushRig, _ string) {
			r.git(r.remote, "update-ref", "refs/heads/main", "refs/heads/ton/fix")
			r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix")
		}, true, nil, false},
		"merged, and main went on elsewhere": {func(r *pushRig, _ string) {
			moveOn(r, "ton/fix", "main")
			r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix")
		}, true, nil, false},
		"its branch went on elsewhere": {func(r *pushRig, _ string) { moveOn(r, "ton/fix", "ton/fix") }, true, nil, false},
		"squashed, and the branch is deleted": {func(r *pushRig, _ string) {
			tree := r.git(r.remote, "rev-parse", "refs/heads/ton/fix^{tree}")
			r.git(r.remote, "update-ref", "refs/heads/main", r.git(r.remote, "commit-tree", tree, "-p", "refs/heads/main", "-m", "squashed"))
			r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix")
		}, false, nil, false},
		"squashed, and the pull request has its commit": {func(r *pushRig, _ string) { squash(r) }, true, nil, false},
		"squashed, and one more commit here": {func(r *pushRig, _ string) {
			squash(r)
			r.write("app.txt", "v3\n")
			r.commit("later")
		}, false, nil, false},
		"squashed, and a changed file": {func(r *pushRig, _ string) { squash(r); r.write("app.txt", "v3\n") }, false, nil, false},
		"squashed, and a secret file":  {func(r *pushRig, _ string) { squash(r); r.write(".env", "x") }, false, []string{".env"}, false},
		"squashed, and a stash": {func(r *pushRig, _ string) {
			squash(r)
			r.write("app.txt", "v3\n")
			r.git(r.work, "stash", "-q")
		}, false, nil, false},
		"squashed, and another branch with a commit": {func(r *pushRig, _ string) {
			squash(r)
			r.git(r.work, "checkout", "-q", "-b", "side")
			r.write("side.txt", "x")
			r.commit("side")
			r.git(r.work, "checkout", "-q", "ton/fix")
		}, false, nil, false},
		"squashed on a host that is not GitHub":      {func(r *pushRig, _ string) { squash(r); r.at("git.example.com") }, false, nil, false},
		"squashed on a host with GitHub in its path": {func(r *pushRig, _ string) { squash(r); r.at("git.example.com/github.com") }, false, nil, false},
		"squashed in a folder here with the name of GitHub": {func(r *pushRig, _ string) {
			r.write(".gitignore", "node_modules/\nbuild/\n.env\ngithub.com\n")
			r.save()
			squash(r)
			if err := os.Symlink(filepath.Dir(r.remote), filepath.Join(r.work, "github.com")); err != nil {
				r.t.Fatal(err)
			}
			r.git(r.work, "remote", "set-url", "origin", "github.com/remote.git")
		}, false, nil, false},
		"squashed on GitLab": {func(r *pushRig, _ string) {
			squash(r)
			r.at("gitlab.com")
			r.git(r.remote, "update-ref", "refs/merge-requests/7/head", "refs/pull/7/head")
			r.git(r.remote, "update-ref", "-d", "refs/pull/7/head")
		}, false, nil, false},
		"its branch moved back, and the pull request has its commit": {func(r *pushRig, _ string) {
			r.at("github.com")
			r.git(r.remote, "update-ref", "refs/pull/7/head", "refs/heads/ton/fix")
			r.git(r.remote, "update-ref", "refs/heads/ton/fix", "refs/heads/main")
		}, false, nil, false},
		"the remote does not answer": {func(r *pushRig, _ string) {
			if err := os.Rename(r.remote, r.remote+".away"); err != nil {
				r.t.Fatal(err)
			}
		}, false, nil, true},
		// What only this checkout hides from git, or what git couldn't read (TON-419). git status says nothing about these.
		"a changed file marked skip-worktree": {func(r *pushRig, _ string) {
			r.git(r.work, "update-index", "--skip-worktree", "app.txt")
			r.write("app.txt", "local\n")
		}, false, []string{"app.txt"}, false},
		"a changed file marked assume-unchanged": {func(r *pushRig, _ string) {
			r.git(r.work, "update-index", "--assume-unchanged", "app.txt")
			r.write("app.txt", "local\n")
		}, false, []string{"app.txt"}, false},
		"a new file in .git/info/exclude": {func(r *pushRig, _ string) {
			r.write(".git/info/exclude", "notes*.md\nnode_modules/\n")
			r.write("notes für später.md", "x")
			r.write("node_modules/dep/index.js", "x")
		}, false, []string{"notes für später.md"}, false},
		"a new file in a personal ignore file": {func(r *pushRig, _ string) {
			r.write(".git/mine", "notes.md\n")
			r.git(r.work, "config", "core.excludesFile", filepath.Join(r.work, ".git", "mine"))
			r.write("notes.md", "x")
		}, false, []string{"notes.md"}, false},
		"a repository in a tracked folder": {func(r *pushRig, _ string) {
			r.write("sub/a.txt", "v2\n")
			r.save()
			r.git(filepath.Join(r.work, "sub"), "init", "-q")
		}, false, nil, false},
		"a repository in an ignored folder": {func(r *pushRig, _ string) {
			r.write("build/tool/a.txt", "x")
			r.git(filepath.Join(r.work, "build", "tool"), "init", "-q")
		}, false, nil, false},
		"a repository in an installed package": {func(r *pushRig, _ string) {
			r.write("node_modules/dep/a.txt", "x")
			r.git(filepath.Join(r.work, "node_modules", "dep"), "init", "-q")
		}, true, nil, false},
		"a folder that git can't read":          {func(r *pushRig, _ string) { r.write("generated/report.csv", "x"); r.lock("generated") }, false, nil, false},
		"a folder outside that nobody can read": {func(r *pushRig, _ string) { r.write("../other/deep/a.txt", "x"); r.lock("../other/deep") }, false, nil, false},
		"an ignored folder that git can't read": {func(r *pushRig, _ string) { r.write("build/out.txt", "x"); r.lock("build") }, false, nil, false},
		"a file outside the repository": {func(_ *pushRig, root string) {
			_ = os.WriteFile(filepath.Join(root, "notes.md"), []byte("x"), 0o600)
		}, false, nil, false},
		"an unfinished merge": {func(r *pushRig, _ string) {
			_ = os.WriteFile(filepath.Join(r.work, ".git", "MERGE_HEAD"), []byte(r.git(r.work, "rev-parse", "HEAD")+"\n"), 0o600)
		}, false, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(r.work, filepath.Join(root, "work")); err != nil {
				t.Fatal(err)
			}
			r.work = filepath.Join(root, "work")
			r.write(".gitignore", "node_modules/\nbuild/\n.env\n")
			r.write("app.txt", "v2\n")
			if res := r.save(); res.Commit == "" {
				t.Fatal("nothing was pushed")
			}
			tc.change(r, root)
			proof, err := r.push().Complete(context.Background(), root)
			if (err != nil) != tc.fails || (err == nil && proof.Complete()) != tc.complete || !slices.Equal(proof.Left, tc.left) {
				t.Fatalf("%+v, %v, want complete %v, left %q", proof, err, tc.complete, tc.left)
			}
			if want := map[bool]int{true: 7}[strings.HasPrefix(name, "squashed, and") && proof.Doubt == "" && name != "squashed, and the branch is deleted"]; proof.Pull != want {
				t.Fatalf("pull request %d, want %d", proof.Pull, want)
			}
		})
	}
	if _, err := newPushRig(t).push().Complete(context.Background(), ""); err == nil {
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
	if proof, err := r.push().Complete(context.Background(), root); err != nil || !proof.Complete() {
		t.Fatalf("setup: %+v %v", proof, err)
	}
	if !cloudsync.IsSecretPath("generated/.env") {
		t.Fatal("fixture mismatch")
	}
	r.write("generated/.env", "synthetic fixture\n")
	if proof, err := r.push().Complete(context.Background(), root); err != nil || proof.Doubt != "" || !slices.Equal(proof.Left, []string{"generated/.env"}) {
		t.Errorf("%+v, %v, want it to name generated/.env", proof, err)
	}
}

// A check that ends well and says nothing, or only half of its answer, is no proof (TH-2784).
func TestCompletePushNeedsAFullAnswer(t *testing.T) {
	const empty = "H4sIAAAAAAAAAwMAAAAAAAAAAAA=\n"
	for _, out := range []string{"", "\n", "complete\n", "complete\n\n", "complete\nH4sIAAAA", "complete\n" + empty + empty, "complete 7\n" + empty + empty, "complete x\n" + empty + empty + empty} {
		push := cloudsync.BranchPush{Branch: "ton/fix", Default: "main", Run: func(context.Context, string, []byte) (cloudsync.ShellOutput, error) {
			return cloudsync.ShellOutput{Stdout: out}, nil
		}}
		if proof, err := push.Complete(context.Background(), "/workspace"); err == nil {
			t.Errorf("the answer %q: %+v, no error", out, proof)
		}
	}
}

// lock makes a folder that nobody but root can read, until the test ends.
func (r *pushRig) lock(name string) {
	r.t.Helper()
	dir := filepath.Join(r.work, name)
	if err := os.Chmod(dir, 0); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := os.ReadDir(dir); err == nil {
		r.t.Skip("this user can read every folder")
	}
}

// moveOn makes a commit on top of from in another clone and pushes it to the branch to.
func moveOn(r *pushRig, from, to string) {
	clone := filepath.Join(r.t.TempDir(), "elsewhere")
	r.git(filepath.Dir(clone), "clone", "-q", "-b", from, r.remote, clone)
	r.git(clone, "commit", "-q", "--allow-empty", "-m", "later")
	r.git(clone, "push", "-q", "origin", "HEAD:refs/heads/"+to)
}

// at gives the clone's remote an address at host. Git's ssh command answers from the folder on this computer, so that
// nothing leaves it.
func (r *pushRig) at(host string) {
	r.t.Helper()
	ssh := filepath.Join(r.t.TempDir(), "ssh")
	script := "#!/bin/sh\nfor a in \"$@\"; do cmd=$a; done\nexec ${cmd%% *} " + r.remote + "\n"
	if err := os.WriteFile(ssh, []byte(script), 0o700); err != nil {
		r.t.Fatal(err)
	}
	r.git(r.work, "config", "core.sshCommand", ssh)
	r.git(r.work, "remote", "set-url", "origin", "ssh://git@"+host+"/acme/app.git")
}

// squash merges ton/fix as GitHub does it: one new commit on main, the branch deleted, its last commit kept for pull request 7.
func squash(r *pushRig) {
	r.at("github.com")
	r.git(r.remote, "update-ref", "refs/pull/7/head", "refs/heads/ton/fix")
	tree := r.git(r.remote, "rev-parse", "refs/heads/ton/fix^{tree}")
	r.git(r.remote, "update-ref", "refs/heads/main", r.git(r.remote, "commit-tree", tree, "-p", "refs/heads/main", "-m", "squashed"))
	r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix")
}

// What the checkout knows by itself. The remote isn't asked: it may only be reached by the person (TON-505).
func TestKnownPushedAsksNobody(t *testing.T) {
	r := newPushRig(t)
	root := filepath.Dir(r.work) + "/root"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("app.txt", "v2\n")
	r.commit("fix")
	r.git(r.work, "push", "-q", "-u", "origin", "HEAD")
	r.git(r.work, "remote", "set-url", "origin", "https://nobody.example.test/team/app.git")
	look := func() cloudsync.Proof {
		t.Helper()
		p, err := r.push().KnownPushed(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := look(); !p.Complete() {
		t.Errorf("all is pushed: %+v", p)
	}
	r.write(".env", "x")
	if p := look(); p.Doubt != "" || len(p.Left) != 1 {
		t.Errorf("beside a secret file: %+v", p)
	}
	if err := os.Remove(filepath.Join(r.work, ".env")); err != nil {
		t.Fatal(err)
	}
	r.write("app.txt", "v3\n")
	if p := look(); p.Doubt == "" {
		t.Errorf("a changed file: %+v", p)
	}
	r.commit("more")
	if p := look(); p.Doubt == "" {
		t.Errorf("a commit that isn't pushed: %+v", p)
	}
}
