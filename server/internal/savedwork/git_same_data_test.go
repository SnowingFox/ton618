package savedwork

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitWithInput(r repo, at, stdin string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Stdin = filepath.Join(r.dir, at), strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// stageSubmodule is a repository in the repository, staged as a submodule. It keeps its own .git folder, so it is saved by itself.
func stageSubmodule(r repo, commit bool) {
	r.git(".", "init", "-q", "-b", "main", "r/sub")
	put(r.t, r.dir, "r/sub/s.txt", "s\n")
	r.git("r/sub", "add", ".")
	r.git("r/sub", "commit", "-q", "-m", "s")
	put(r.t, r.dir, "r/.gitmodules", "[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n")
	r.git("r", "add", ".gitmodules")
	r.git("r", "-c", "advice.addEmbeddedRepo=false", "add", "sub")
	if commit {
		r.git("r", "commit", "-q", "-m", "sub")
	}
}

// cloneWithSubmodule is what git clone makes of a project with a submodule: the submodule is an empty folder, and .git/modules isn't there.
func cloneWithSubmodule(r repo, ignore string) {
	src := repo{r.t, r.t.TempDir()}
	src.git(".", "init", "-q", "-b", "main", "r")
	put(r.t, src.dir, "r/a.txt", "one\n")
	src.commit("one")
	stageSubmodule(src, true)
	if ignore != "" {
		src.git("r", "config", "-f", ".gitmodules", "submodule.sub.ignore", ignore)
		src.git("r", "commit", "-q", "-m", "ignore", ".gitmodules")
	}
	must(r.t, os.RemoveAll(filepath.Join(r.dir, "r")))
	r.git(".", "clone", "-q", filepath.Join(src.dir, "r"), "r")
}

func randomText() string {
	b := make([]byte, 4096)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func looseObject(r repo, spec string) string {
	o := r.git("r", "rev-parse", spec)
	return filepath.Join(r.dir, "r/.git/objects", o[:2], o[2:])
}

// The rule for every case: no content behind a secret-looking path is there, and a copy that says it is complete has the same
// names, staged files, stashes, HEADs and objects as the original.
func TestACompleteSaveHasTheSameGitData(t *testing.T) {
	for name, make := range map[string]func(r repo){
		"a clone without its submodules, ignore in the file": func(r repo) { cloneWithSubmodule(r, "all") },
		"control: a clone without its submodules":            func(r repo) { cloneWithSubmodule(r, "") },
		"control: a submodule":                               func(r repo) { stageSubmodule(r, true) },
		"submodule, ignore in the file": func(r repo) {
			stageSubmodule(r, true)
			r.git("r", "config", "-f", ".gitmodules", "submodule.sub.ignore", "all")
			r.git("r", "add", ".gitmodules")
		},
		"submodule, ignore, only staged": func(r repo) {
			stageSubmodule(r, false)
			r.git("r", "config", "-f", ".gitmodules", "submodule.sub.ignore", "all")
			r.git("r", "add", ".gitmodules")
		},
		"submodule, ignore in the settings": func(r repo) {
			stageSubmodule(r, true)
			r.git("r", "config", "submodule.sub.ignore", "all")
		},
		"submodule, diff.ignoreSubmodules": func(r repo) { stageSubmodule(r, true); r.git("r", "config", "diff.ignoreSubmodules", "all") },
		"settings that change a diff": func(r repo) {
			for _, kv := range []string{"diff.relative=true", "diff.renames=copies", "diff.noprefix=true", "diff.orderFile=/dev/null", "core.quotePath=true", "diff.external=false", "core.ignoreCase=true", "log.showSignature=true", "log.follow=true", "core.abbrev=5"} {
				k, v, _ := strings.Cut(kv, "=")
				r.git("r", "config", k, v)
			}
			put(r.t, r.dir, "r/b.txt", "one\n")
			r.git("r", "add", "b.txt")
		},
		"a sparse index": func(r repo) {
			put(r.t, r.dir, "r/in/a.txt", "a\n")
			put(r.t, r.dir, "r/out/b.txt", "b\n")
			put(r.t, r.dir, "r/out/deep/.env", password)
			r.commit("x")
			r.git("r", "sparse-checkout", "set", "--cone", "--sparse-index", "in")
		},
		"objects of another repository in the workspace": func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("x")
			r.git(".", "clone", "-q", "--shared", "r", "other")
			r.git("other", "commit", "-q", "--allow-empty", "-m", "only here")
		},
		"objects of a repository elsewhere": func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("x")
			src := filepath.Join(r.t.TempDir(), "src")
			must(r.t, os.Rename(filepath.Join(r.dir, "r"), src))
			r.git(".", "clone", "-q", "--shared", src, "r")
			r.git("r", "commit", "-q", "--allow-empty", "-m", "only here")
		},
		"a name that points to nothing": func(r repo) { r.git("r", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone") },
		"a replaced commit": func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			old := r.commit("x")
			r.git("r", "rm", "-q", ".env")
			r.git("r", "commit", "-q", "--allow-empty", "--amend", "-m", "y")
			r.git("r", "replace", old, "HEAD")
			r.git("r", "tag", "old", old)
		},
		"a folder with a padded mode": func(r repo) {
			put(r.t, r.dir, "x", password)
			o := r.git("r", "hash-object", "-w", "../x")
			must(r.t, os.Remove(filepath.Join(r.dir, "x")))
			raw, _ := hex.DecodeString(o)
			tree := gitWithInput(r, "r", "100644 config\x00"+string(raw), "hash-object", "-t", "tree", "-w", "--literally", "--stdin")
			raw, _ = hex.DecodeString(tree)
			top := gitWithInput(r, "r", "040000 .aws\x00"+string(raw), "hash-object", "-t", "tree", "-w", "--literally", "--stdin")
			r.git("r", "update-ref", "refs/heads/old", gitWithInput(r, "r", "", "commit-tree", top, "-m", "old tool"))
		},
		"only names without a commit": func(r repo) {
			r.git("r", "checkout", "-q", "--detach")
			r.git("r", "branch", "-q", "-D", "main")
			r.git("r", "tag", "folder", "HEAD^{tree}")
		},
		"a resolved conflict about .env": func(r repo) { refusePatch(r, ".env") },
		"a name of one linked checkout": func(r repo) {
			r.git("r", "worktree", "add", "-q", "--detach", "../w")
			r.git("w", "update-ref", "refs/worktree/mine", gitWithInput(r, "w", "", "commit-tree", "HEAD^{tree}", "-m", "mine"))
		},
		"a branch in a table": func(r repo) {
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/.git")))
			if err := exec.Command("git", "init", "-q", "--ref-format=reftable", r.t.TempDir()).Run(); err != nil {
				r.t.Skip("this Git has no such table")
			}
			r.git(".", "init", "-q", "-b", "main", "--ref-format=reftable", "r")
			put(r.t, r.dir, "r/.env", password)
			r.commit("x")
		},
		"a split index":   func(r repo) { r.git("r", "update-index", "--split-index") },
		"a removed index": func(r repo) { must(r.t, os.Remove(filepath.Join(r.dir, "r/.git/index"))) },
		"a secret file over several levels": func(r repo) {
			put(r.t, r.dir, "r/a/b/.kube/c/d", password)
			put(r.t, r.dir, "r/a/x/d", password)
			r.commit("x")
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/a")))
			r.commit("y")
		},
		"a large file is cut off": func(r repo) {
			put(r.t, r.dir, "r/big.txt", randomText())
			r.commit("x")
			p := looseObject(r, "HEAD:big.txt")
			must(r.t, os.Chmod(p, 0o644))
			must(r.t, os.Truncate(p, 600))
		},
		"a small file is cut off": func(r repo) {
			put(r.t, r.dir, "r/small.txt", randomText()[:900])
			r.commit("x")
			p := looseObject(r, "HEAD:small.txt")
			must(r.t, os.Chmod(p, 0o644))
			must(r.t, os.Truncate(p, 200))
		},
		"a large file has another content": func(r repo) {
			put(r.t, r.dir, "r/big.txt", randomText())
			put(r.t, r.dir, "r/big2.txt", randomText())
			r.commit("x")
			b, err := os.ReadFile(looseObject(r, "HEAD:big2.txt"))
			must(r.t, err)
			p := looseObject(r, "HEAD:big.txt")
			must(r.t, os.Chmod(p, 0o644))
			must(r.t, os.WriteFile(p, b, 0o644))
		},
		"a commit that only a log names": func(r repo) {
			put(r.t, r.dir, "r/work.txt", "work of an hour\n")
			r.commit("work")
			r.git("r", "reset", "-q", "--hard", "HEAD~1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			make(r)
			inv, err := TakeInventory(t.Context(), r.dir)
			must(t, err)
			var b bytes.Buffer
			if err := WriteSave(t.Context(), r.dir, inv, roomy, &b); err != nil {
				t.Logf("no copy at all: %v (the look had doubts %q)", err, inv.Doubts())
				return
			}
			p, err := check(t, b.Bytes())
			if err != nil {
				t.Logf("refused by the server: %v (the look had doubts %q)", err, inv.Doubts())
				return
			}
			t.Logf("complete=%v notSaved=%q emptied=%q doubts=%q", p.Complete, p.NotSaved, p.Emptied, p.Doubts)
			back := restored(t, b.Bytes())
			if !p.Complete {
				return
			}
			for _, c := range inv.Git.Clones {
				for _, w := range c.Worktrees {
					for _, args := range [][]string{{"ls-files", "--stage"}, {"for-each-ref"}, {"rev-parse", "HEAD"}, {"rev-list", "--objects", "--no-object-names", "--all", "HEAD"}} {
						if was, is := r.git(w.Path, args...), back.git(w.Path, args...); was != is {
							t.Errorf("COMPLETE, but git %v in %s says\n%s\nand was\n%s", args, w.Path, is, was)
						}
					}
				}
			}
		})
	}
}

// refusePatch: a patch brings another version of name than the staged one, and the person takes neither.
func refusePatch(r repo, name string) {
	other := r.t.TempDir()
	r.git(".", "clone", "-q", "r", other)
	must(r.t, os.WriteFile(filepath.Join(other, name), []byte(password), 0o644))
	r.git(".", "-C", other, "add", "-f", name)
	diff, err := exec.Command("git", "-C", other, "diff", "--cached", "--full-index", "--binary").Output()
	must(r.t, err)
	must(r.t, os.WriteFile(filepath.Join(other, "p.diff"), diff, 0o644))
	put(r.t, r.dir, "r/"+name, "TOKEN=mine\n")
	r.git("r", "add", "-f", name)
	cmd := exec.Command("git", "apply", "-3", filepath.Join(other, "p.diff"))
	cmd.Dir = filepath.Join(r.dir, "r")
	if out, err := cmd.CombinedOutput(); err == nil {
		r.t.Fatalf("no conflict: %s", out)
	}
	r.git("r", "rm", "-q", "-f", name)
	put(r.t, r.dir, "r/a.txt", "two\n")
	r.commit("without it")
	if r.git("r", "ls-files", "--resolve-undo") == "" {
		r.t.Fatal("no resolved conflict")
	}
}
