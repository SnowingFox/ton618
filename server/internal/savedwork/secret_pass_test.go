package savedwork

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// noSecretIn fails when the password is anywhere in a save: in a file, in a link, or in an object of a repository.
func noSecretIn(t *testing.T, raw []byte) (dir string) {
	t.Helper()
	for _, p := range parts(t, raw) {
		if bytes.Contains(p.data, []byte(password)) {
			t.Errorf("%s has it", p.name)
		}
	}
	dir = t.TempDir()
	if _, err := ReadSave(context.Background(), bytes.NewReader(raw), dir, roomy); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveRestored(dir) })
	must(t, filepath.WalkDir(dir, func(at string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == ".git" && d.IsDir() {
			objects, err := exec.Command("git", "-C", filepath.Dir(at), "cat-file", "--batch-all-objects", "--batch").CombinedOutput()
			if err != nil || bytes.Contains(objects, []byte(password)) {
				t.Errorf("the objects in %s have it, or can't be read: %v", at, err)
			}
		}
		return err
	}))
	return dir
}

// The rule has no list of hiding places. Wherever a secret-looking name leads to a content, that content is gone from every
// place at once: from a file beside it, from a link, and from another repository with its history.
func TestOnePassForEverything(t *testing.T) {
	for name, secret := range map[string]func(r repo){
		"on the disk only":   func(r repo) { put(r.t, r.dir, "x/.env", password) },
		"in a secret folder": func(r repo) { put(r.t, r.dir, "x/.aws/deep/keys", password) },
		"in a package":       func(r repo) { put(r.t, r.dir, "x/node_modules/y/test.pem", password) },
		"for Drive":          func(r repo) { put(r.t, r.dir, ".drive/notes/.env", password) },
		"behind a link with a whole path": func(r repo) {
			put(r.t, r.dir, "x/settings", password)
			must(r.t, os.Symlink(filepath.Join(r.dir, "x/settings"), filepath.Join(r.dir, "x/.env")))
		},
		"behind a link to a folder": func(r repo) {
			put(r.t, r.dir, "x/config/keys", password)
			must(r.t, os.Symlink("config", filepath.Join(r.dir, "x/.aws")))
		},
		"in an old version of a secret folder": func(r repo) {
			r.git(".", "init", "-q", "-b", "main", ".aws")
			put(r.t, r.dir, ".aws/config", password)
			r.git(".aws", "add", ".")
			r.git(".aws", "commit", "-q", "-m", "x")
			put(r.t, r.dir, ".aws/config", "another\n")
		},
		"in ton618's own folder": func(r repo) { put(r.t, r.dir, ".ton618/token", password) },
		"behind a secret link": func(r repo) {
			put(r.t, r.dir, "x/settings", password)
			must(r.t, os.Symlink("settings", filepath.Join(r.dir, "x/.env")))
		},
		"staged": func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.git("r", "add", "-f", ".env")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.env")))
		},
		"in a stash that was dropped": func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.git("r", "add", "-f", ".env")
			r.git("r", "stash", "-q")
			r.git("r", "stash", "drop", "-q")
		},
		"staged in a submodule": func(r repo) {
			src := r.t.TempDir()
			r.git(".", "init", "-q", "-b", "main", src)
			r.git(".", "-C", src, "commit", "-q", "--allow-empty", "-m", "s")
			r.git("r", "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", src, "team/sub")
			put(r.t, r.dir, "r/team/sub/.env", password)
			r.git("r/team/sub", "add", "-f", ".env")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/team/sub/.env")))
		},
		"staged in a submodule whose checkout is gone": func(r repo) {
			src := r.t.TempDir()
			r.git(".", "init", "-q", "-b", "main", src)
			r.git(".", "-C", src, "commit", "-q", "--allow-empty", "-m", "s")
			r.git("r", "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", src, "team/sub")
			put(r.t, r.dir, "r/team/sub/.env", password)
			r.git("r/team/sub", "add", "-f", ".env")
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/team")))
		},
		"staged in a checkout from elsewhere": func(r repo) {
			src := r.t.TempDir()
			r.git(".", "init", "-q", "-b", "main", src)
			r.git(".", "-C", src, "commit", "-q", "--allow-empty", "-m", "s")
			r.git(".", "-C", src, "worktree", "add", "-q", "--detach", filepath.Join(r.dir, "linked"))
			put(r.t, r.dir, "linked/.env", password)
			r.git("linked", "add", "-f", ".env")
			must(r.t, os.Remove(filepath.Join(r.dir, "linked/.env")))
		},
		"in a repository without a checkout": func(r repo) {
			r.git(".", "init", "-q", "-b", "main", "tmp")
			put(r.t, r.dir, "tmp/.env", password)
			r.git("tmp", "add", "-f", ".")
			r.git("tmp", "commit", "-q", "-m", "x")
			r.git(".", "clone", "-q", "--bare", "tmp", "store.git")
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "tmp")))
		},
		"in a checkout of an agent": func(r repo) {
			r.git("r", "worktree", "add", "-q", "--detach", ".claude/worktrees/one")
			put(r.t, r.dir, "r/.claude/worktrees/one/.env", password)
			r.git("r/.claude/worktrees/one", "add", "-f", ".env")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			secret(r)
			r.git(".", "init", "-q", "-b", "main", "other")
			put(t, r.dir, "other/plain.txt", password)
			put(t, r.dir, "other/changed.txt", password[:8]+"-"+password[8:])
			put(t, r.dir, "other/ok.txt", "ok\n")
			r.git("other", "add", ".")
			r.git("other", "commit", "-q", "-m", "x")
			put(t, r.dir, "beside.txt", password)
			must(t, os.Symlink(password, filepath.Join(r.dir, "link")))
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || p.Complete || !slices.Contains(p.Emptied, "plain.txt in other") {
				t.Fatalf("%+v, %v", p, err)
			}
			for _, want := range []string{"beside.txt", "link", "other/plain.txt"} {
				if !slices.Contains(p.NotSaved, want) {
					t.Errorf("nothing names %s: %q", want, p.NotSaved)
				}
			}
			dir := noSecretIn(t, raw)
			for _, keeps := range []string{"r/a.txt", "other/ok.txt", "other/changed.txt"} { // a changed content is another one
				if _, err := os.Stat(filepath.Join(dir, keeps)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

// What the pass can't read is left out and named. It never saves something because nothing spoke against it.
func TestThePassFailsClosed(t *testing.T) {
	object := func(r repo, spec string) string {
		o := r.git("r", "rev-parse", spec)
		return filepath.Join(r.dir, "r/.git/objects", o[:2], o[2:])
	}
	spoil := func(r repo, p string) {
		must(r.t, os.Remove(p))
		must(r.t, os.WriteFile(p, []byte("garbage"), 0o444))
	}
	for name, tc := range map[string]struct {
		spoil func(r repo)
		named string
	}{
		"a folder of the history is damaged":    {func(r repo) { spoil(r, object(r, "HEAD^{tree}")) }, "r/"},
		"a folder of the history is gone":       {func(r repo) { must(r.t, os.Remove(object(r, "HEAD^{tree}"))) }, "r/.git"},
		"the only folder that names it is gone": {func(r repo) { must(r.t, os.Remove(object(r, "HEAD~1^{tree}"))) }, "r/settings.txt"},
		"the .git file leads to nothing": {func(r repo) {
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/.git")))
			put(r.t, r.dir, "r/.git", "gitdir: /not/there\n")
		}, "r/"},
		"a secret file can't be read": {func(r repo) {
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/.git")))
			r.git(".", "init", "-q", "-b", "main", "r")
			put(r.t, r.dir, "r/k/.env", password)
			must(r.t, os.Chmod(filepath.Join(r.dir, "r/k/.env"), 0))
		}, "r/"},
		"a secret folder can't be read": {func(r repo) {
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/.git")))
			put(r.t, r.dir, "r/.aws/x", password)
			must(r.t, os.Chmod(filepath.Join(r.dir, "r/.aws"), 0))
			r.t.Cleanup(func() { _ = os.Chmod(filepath.Join(r.dir, "r/.aws"), 0o755) })
		}, "r/"},
		"an index is damaged, and only it had the name": {func(r repo) {
			put(r.t, r.dir, "r/.envrc", password+" staged")
			r.git("r", "add", "-f", ".envrc")
			must(r.t, os.Rename(filepath.Join(r.dir, "r/.envrc"), filepath.Join(r.dir, "r/plain.txt")))
			put(r.t, r.dir, "r/.git/index", "DIRC garbage")
		}, "r/plain.txt"},
		"a folder of a commit that nothing leads to is gone": {func(r repo) {
			r.git("r", "checkout", "-q", "--detach")
			put(r.t, r.dir, "r/new.txt", "new\n")
			r.commit("dropped")
			tree := object(r, "HEAD^{tree}")
			r.git("r", "checkout", "-q", "main")
			r.git("r", "reflog", "expire", "--expire=now", "--all")
			must(r.t, os.Remove(tree))
		}, "r/.git"},
		"the index is damaged":  {func(r repo) { put(r.t, r.dir, "r/.git/index", "DIRC garbage") }, "r/settings.txt"},
		"the index is no index": {func(r repo) { put(r.t, r.dir, "r/.git/index", "garbage") }, "r/settings.txt"},
		"HEAD is empty":         {func(r repo) { put(r.t, r.dir, "r/.git/HEAD", "") }, "r/"},
		"the .git file says nothing": {func(r repo) {
			must(r.t, os.Rename(filepath.Join(r.dir, "r/.git"), filepath.Join(r.t.TempDir(), "g")))
			put(r.t, r.dir, "r/.git", "garbage\n")
		}, "r/"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(name, "can't be read") && os.Geteuid() == 0 {
				t.Skip("root can read everything")
			}
			r := newRepo(t)
			put(t, r.dir, "r/.env", password)
			r.commit("one")
			r.git("r", "mv", ".env", "settings.txt")
			r.commit("two")
			put(t, r.dir, "outside.txt", "of nobody\n")
			tc.spoil(r)
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || p.Complete || len(p.Doubts) == 0 || !slices.Contains(p.NotSaved, tc.named) {
				t.Fatalf("%+v, %v, want %s named", p, err, tc.named)
			}
			if b, err := os.ReadFile(filepath.Join(noSecretIn(t, raw), "outside.txt")); err != nil || string(b) != "of nobody\n" {
				t.Errorf("the file outside: %q, %v", b, err)
			}
		})
	}
}

// The server looks for itself: an object that nothing leads to is not in a list that anybody has seen.
func TestASaveHasNoHiddenObject(t *testing.T) {
	r := newRepo(t)
	good := save(t, r.dir, roomy)
	put(t, r.dir, "hidden", password)
	hidden := r.git("r", "hash-object", "-w", "../hidden")
	all, err := exec.Command("/bin/sh", "-c", "cd '"+filepath.Join(r.dir, "r")+"' && (git rev-list --objects --no-object-names --all; echo "+hidden+") | git pack-objects -q --stdout").Output()
	must(t, err)
	bad := parts(t, good)
	for i := range bad {
		if bad[i].name == "git/0/pack/0" {
			bad[i].data = all
		}
	}
	if p, err := check(t, together(t, bad)); err == nil {
		t.Errorf("%+v", p)
	}
}

// An agent's own checkouts lie in a folder that is secret for its settings. The project itself stays in the save.
func TestACheckoutOfAnAgentHidesNoWork(t *testing.T) {
	r := newRepo(t)
	r.git("r", "worktree", "add", "-q", "--detach", ".claude/worktrees/one")
	p, err := check(t, save(t, r.dir, roomy))
	if err != nil || !slices.Equal(p.NotSaved, []string{"r/.claude", "r/.git"}) {
		t.Errorf("%+v, %v", p, err)
	}
}

// Nothing of a folder that is left out is in the save: no file, and no repository that has a checkout there, wherever its own
// folder is. What lies outside stays.
func TestALeftOutFolderTakesItsRepositoriesAlong(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	lock := func(r repo, p string) {
		must(r.t, os.Chmod(filepath.Join(r.dir, p), 0))
		r.t.Cleanup(func() { _ = os.Chmod(filepath.Join(r.dir, p), 0o755) })
	}
	for name, tc := range map[string]struct {
		make  func(r repo)
		named []string
	}{
		"a secret file above it": {func(r repo) {
			put(r.t, r.dir, "group/.env", password)
			lock(r, "group/.env")
		}, []string{"group/", "group/app/.git"}},
		"a folder above it": {func(r repo) {
			put(r.t, r.dir, "group/closed/.env", password)
			lock(r, "group/closed")
		}, []string{"group/", "group/app/.git"}},
		"a folder in another checkout of it": {func(r repo) {
			r.git("group/app", "worktree", "add", "-q", "--detach", "../../second")
			put(r.t, r.dir, "second/closed/.env", password)
			lock(r, "second/closed")
		}, []string{"second/", "group/app/.git"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.git(".", "init", "-q", "-b", "main", "group/app")
			put(t, r.dir, "group/app/settings.txt", password)
			r.git("group/app", "add", ".")
			r.git("group/app", "commit", "-q", "-m", "x")
			must(t, os.Remove(filepath.Join(r.dir, "group/app/settings.txt")))
			tc.make(r)
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || p.Complete {
				t.Fatalf("%+v, %v", p, err)
			}
			for _, want := range tc.named {
				if !slices.Contains(p.NotSaved, want) {
					t.Errorf("nothing names %s: %q", want, p.NotSaved)
				}
			}
			dir := noSecretIn(t, raw)
			if got := (repo{t, dir}).git("r", "show", "HEAD:a.txt"); got != "one" {
				t.Errorf("the repository outside: %q", got)
			}
		})
	}
}

// Git's own files are contents like any other.
func TestGitDataWithTheContentOfASecretFile(t *testing.T) {
	for name, payload := range map[string]func(r repo) string{
		"an index file": func(r repo) string {
			b, err := os.ReadFile(filepath.Join(r.dir, "r/.git/index"))
			must(r.t, err)
			return string(b)
		},
		"a commit": func(r repo) string {
			b, err := exec.Command("git", "-C", filepath.Join(r.dir, "r"), "cat-file", "commit", "HEAD").Output()
			must(r.t, err)
			return string(b)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			put(t, r.dir, ".env", payload(r))
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || p.Complete || !slices.Contains(p.NotSaved, "r/.git") || len(p.Doubts) != 1 {
				t.Errorf("%+v, %v", p, err)
			}
			if slices.ContainsFunc(parts(t, raw), func(p part) bool { return strings.HasPrefix(p.name, "git/") }) {
				t.Error("its Git data is in the save")
			}
		})
	}
}

// forged is a save as a changed agent could send it: with the list inv, the files that it names, and the Git data of a good save.
func forged(t *testing.T, dir string, inv Inventory, good []part) []byte {
	t.Helper()
	head, err := json.Marshal(Manifest{Inventory: inv})
	must(t, err)
	all := []part{{"manifest.json", head}}
	for _, e := range inv.Files.Entries {
		if e.Kind == KindFile {
			b, err := os.ReadFile(filepath.Join(dir, e.Path))
			must(t, err)
			all = append(all, part{"files/" + e.Path, b})
		}
	}
	for _, p := range good {
		if strings.HasPrefix(p.name, "git/") {
			all = append(all, p)
		}
	}
	return together(t, all)
}

// Somebody in the sandbox can write a list as they like, and the server doesn't take it for true.
func TestTheServerRepeatsThePass(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "r/report.csv", "a,b\n")
	put(t, r.dir, "notes/plain.txt", "text\n")
	inv, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	index, err := os.ReadFile(filepath.Join(r.dir, "r/.git/index"))
	must(t, err)
	good := parts(t, save(t, r.dir, roomy))
	pack := good[slices.IndexFunc(good, func(p part) bool { return p.name == "git/0/pack/0" })].data
	commit, err := exec.Command("git", "-C", filepath.Join(r.dir, "r"), "cat-file", "commit", "HEAD").Output()
	must(t, err)
	secret := func(content []byte) func(i *Inventory) {
		return func(i *Inventory) { i.Git.Elsewhere = textName(string(content)).both()[:1] }
	}
	for name, spoil := range map[string]func(i *Inventory){
		"nothing":                             func(*Inventory) {},
		"a file of a folder that is left out": func(i *Inventory) { i.Files.Unread = []string{"notes"} },
		"a repository in a folder that is left out": func(i *Inventory) {
			i.Files.Unread = []string{"r"}
			i.Files.Entries = slices.DeleteFunc(slices.Clone(i.Files.Entries), func(e Entry) bool { return e.Kind != KindFolder })
		},
		"a repository in a workspace that is left out": func(i *Inventory) {
			i.Files.Unread = []string{"."}
			i.Files.Entries = slices.DeleteFunc(slices.Clone(i.Files.Entries), func(e Entry) bool { return e.Kind != KindFolder })
		},
		"an index file with a secret content": secret(index),
		"a commit with a secret content":      secret(commit),
		"a pack with a secret content":        secret(pack),
		"a file with a secret content":        secret([]byte("a,b\n")),
	} {
		bad := inv
		spoil(&bad)
		if p, err := check(t, forged(t, r.dir, bad, good)); (err == nil) != (name == "nothing") {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
	for name, content := range map[string][]byte{"a file": []byte("a,b\n"), "an index file": index} { // and an honest one looks again while it writes
		bad := inv
		secret(content)(&bad)
		if err := WriteSave(context.Background(), r.dir, bad, roomy, io.Discard); !errors.Is(err, errChanged) {
			t.Errorf("%s was written: %v", name, err)
		}
	}
}
