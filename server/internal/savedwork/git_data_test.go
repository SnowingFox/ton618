package savedwork

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const password = "TOKEN=never-in-a-save"

// secretWork is a repository with a remote that knows only its first commit. Everything after it is only here: commits on two
// branches, a stash and a staged file, with a secret file in the middle of it.
func secretWork(t *testing.T) (r repo, remote string) {
	t.Helper()
	r = newRepo(t)
	put(t, r.dir, "r/.env", "TOKEN=old")
	put(t, r.dir, "r/.aws/deep/keys", "key=old")
	r.commit("the remote has this")
	remote = filepath.Join(t.TempDir(), "remote.git")
	r.git(".", "clone", "-q", "--bare", "r", remote)
	r.git("r", "checkout", "-q", "-b", "side")
	put(t, r.dir, "r/side.txt", "side work\n")
	r.commit("side")
	r.git("r", "checkout", "-q", "main")
	put(t, r.dir, "r/a.txt", "one\ntwo\n")
	put(t, r.dir, "r/.env", password)
	put(t, r.dir, "r/.env.example", password) // somebody copied it, so it is the same object
	r.commit("work with a secret in it")
	put(t, r.dir, "r/new/b.txt", "b\n")
	r.commit("later work")
	put(t, r.dir, "r/a.txt", "one\ntwo\nstashed\n")
	put(t, r.dir, "r/.env", password+" in a stash")
	r.git("r", "stash", "-q")
	put(t, r.dir, "r/k/server.pem", password+" staged")
	put(t, r.dir, "r/staged.txt", "staged\n")
	r.git("r", "add", "-f", "k", "staged.txt")
	return r, remote
}

// restored brings a save back, and fails when the password is in a part of it or in an object of a repository.
func restored(t *testing.T, raw []byte) repo {
	t.Helper()
	for _, p := range parts(t, raw) {
		if p.name != "manifest.json" && bytes.Contains(p.data, []byte(password)) {
			t.Errorf("%s has it", p.name)
		}
	}
	back := repo{t, t.TempDir()}
	_, err := ReadSave(context.Background(), bytes.NewReader(raw), back.dir, roomy)
	must(t, err)
	must(t, filepath.WalkDir(back.dir, func(at string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == ".git" && d.IsDir() {
			objects, err := exec.Command("git", "-C", filepath.Dir(at), "cat-file", "--batch-all-objects", "--batch").CombinedOutput()
			if err != nil || bytes.Contains(objects, []byte(password)) {
				t.Errorf("the objects in %s have it, or can't be read: %v", at, err)
			}
		}
		return err
	}))
	return back
}

// The commits that no remote has are in a save, with every file but the secret ones.
func TestACommitWithASecretFileIsSavedWithoutIt(t *testing.T) {
	r, _ := secretWork(t)
	raw := save(t, r.dir, roomy)
	p, err := check(t, raw)
	want := []string{"r/.aws/", "r/.env", "r/.env.example", "r/k/server.pem"}
	if err != nil || p.Complete || !slices.Equal(p.Emptied, want) || len(p.Doubts) != 0 {
		t.Fatalf("%+v, %v, want %q", p, err, want)
	}
	must(t, os.Remove(filepath.Join(r.dir, "r/.env.example"))) // the file itself has a harmless name, so it is in the copy
	raw = save(t, r.dir, roomy)
	back := restored(t, raw)
	for _, args := range [][]string{{"log", "--all", "--format=%H %T %an %s"}, {"for-each-ref"}, {"stash", "list", "--format=%H %gs"}, {"ls-files", "--stage"},
		{"show", "stash@{0}:a.txt"}, {"show", "side:side.txt"}, {"diff", "main~2", "main", "--", "a.txt", "new"}, {"show", ":staged.txt"}} {
		if was, is := r.git("r", args...), back.git("r", args...); was != is {
			t.Errorf("git %v says\n%s\nwant\n%s", args, is, was)
		}
	}
	for _, spec := range []string{"main:.env", "main:.env.example", "main~2:.env", "main:.aws/deep/keys", "stash@{0}:.env", ":k/server.pem"} {
		if err := exec.Command("git", "-C", filepath.Join(back.dir, "r"), "cat-file", "-e", r.git("r", "rev-parse", spec)).Run(); err == nil {
			t.Errorf("%s came along", spec)
		}
	}
	first, err := check(t, raw)
	must(t, err)
	if again, err := check(t, save(t, back.dir, roomy)); err != nil || !slices.Equal(again.Emptied, first.Emptied) { // what came out can be saved again
		t.Errorf("the save of a restored one: %+v, %v", again, err)
	}
}

// From every starting point the path decides, in every version and at every place.
func TestThePathDecidesInGit(t *testing.T) {
	for name, tc := range map[string]struct {
		make    func(r repo)
		emptied []string
	}{
		"nothing secret": {func(r repo) { put(r.t, r.dir, "r/.env.example", "A="); r.commit("x") }, nil},
		"with nothing in it": {func(r repo) {
			put(r.t, r.dir, "r/.env", "")
			put(r.t, r.dir, "r/.claude/settings.json", "{}\n")
			put(r.t, r.dir, "r/tsconfig.json", "{}\n")
			r.commit("x")
		}, nil},
		"deleted later": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("oops")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.env")))
			r.commit("gone")
		}, []string{"r/.env"}},
		"only on another branch": {func(r repo) {
			r.git("r", "checkout", "-q", "-b", "side")
			put(r.t, r.dir, "r/deep/er/.env", password)
			r.commit("side")
			r.git("r", "checkout", "-q", "main")
		}, []string{"r/deep/er/.env"}},
		"only under a tag with a text": {func(r repo) {
			r.git("r", "checkout", "-q", "--detach")
			put(r.t, r.dir, "r/.env", password)
			r.commit("x")
			r.git("r", "tag", "-a", "-m", "x", "inner")
			r.git("r", "tag", "-a", "-m", "x", "outer", "inner")
			r.git("r", "tag", "-d", "inner")
			r.git("r", "checkout", "-q", "main")
		}, []string{"r/.env"}},
		"only in an older stash": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.git("r", "add", "-f", ".env")
			r.git("r", "stash", "-q")
			put(r.t, r.dir, "r/a.txt", "two\n")
			r.git("r", "stash", "-q")
		}, []string{"r/.env"}},
		"only in the new files of a stash": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.git("r", "stash", "-q", "-u")
		}, []string{"r/.env"}},
		"only staged": {func(r repo) {
			put(r.t, r.dir, "r/k/server.pem", password)
			r.git("r", "add", "-f", ".")
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/k")))
		}, []string{"r/k/server.pem"}},
		"staged in another checkout": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "../w", "-b", "two")
			put(r.t, r.dir, "w/.env", password)
			r.git("w", "add", "-f", ".env")
		}, []string{"r/.env"}},
		"in the commit of a checkout without a branch": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "--detach", "../w")
			put(r.t, r.dir, "w/.env", password)
			r.git("w", "add", "-f", ".env")
			r.git("w", "commit", "-q", "-m", "x")
		}, []string{"r/.env"}},
		"with the content of a harmless file": {func(r repo) {
			put(r.t, r.dir, "r/aaa", password)
			put(r.t, r.dir, "r/.env", password)
			r.commit("x")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/aaa")))
		}, []string{"r/.env", "r/aaa"}},
		"in a folder like a harmless one": {func(r repo) {
			put(r.t, r.dir, "r/a/id", password)
			put(r.t, r.dir, "r/b/.ssh/id", password)
			r.commit("x")
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "r/a")))
		}, []string{"r/a/id", "r/b/.ssh/"}},
		"a link": {func(r repo) {
			must(r.t, os.Symlink("//user:"+password+"@example.com", filepath.Join(r.dir, "r/.npmrc")))
			r.commit("x")
		}, []string{"r/.npmrc"}},
		"with a name that is no text": {func(r repo) {
			put(r.t, r.dir, "x", password)
			object := r.git("r", "hash-object", "-w", "../x")
			must(r.t, os.Remove(filepath.Join(r.dir, "x")))
			r.git("r", "update-index", "--add", "--cacheinfo", "100644", object, "k/\xff\xfe.pem")
		}, []string{"r/k/\ufffd.pem"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			tc.make(r)
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || !slices.Equal(p.Emptied, tc.emptied) || len(p.Doubts) != 0 || p.Complete != (len(p.NotSaved)+len(tc.emptied) == 0) {
				t.Fatalf("%+v, %v, want %q", p, err, tc.emptied)
			}
			back := restored(t, raw)
			if got := back.git("r", "show", "main:a.txt"); got != "one" {
				t.Errorf("a harmless file: %q", got)
			}
			back.git("r", "log", "--all", "--format=%H")
		})
	}
}

// What Git keeps beside the starting points is not looked for, because nothing of it is taken along.
func TestNothingElseOfAGitFolderIsSaved(t *testing.T) {
	conflict := func(r repo) { // about .env, and resolved without it
		r.git("r", "checkout", "-q", "-b", "side")
		put(r.t, r.dir, "r/c.txt", password)
		r.commit("side")
		r.git("r", "checkout", "-q", "main")
		put(r.t, r.dir, "r/c.txt", "mine\n")
		r.commit("mine")
		if err := exec.Command("git", "-C", filepath.Join(r.dir, "r"), "-c", "user.name=t", "-c", "user.email=t@example.com", "merge", "-q", "side").Run(); err == nil {
			r.t.Fatal("no conflict")
		}
		put(r.t, r.dir, "r/c.txt", "both\n")
		r.git("r", "add", "c.txt")
		r.git("r", "commit", "-q", "-m", "both")
		r.git("r", "branch", "-q", "-D", "side")
		r.git("r", "reset", "-q", "--soft", "HEAD~1")
		if r.git("r", "ls-files", "--resolve-undo") == "" {
			r.t.Fatal("no resolved conflict")
		}
	}
	for name, make := range map[string]func(r repo){
		"a dropped stash": func(r repo) {
			put(r.t, r.dir, "r/a.txt", password)
			r.git("r", "stash", "-q")
			r.git("r", "stash", "drop", "-q")
		},
		"a commit that only a log names": func(r repo) {
			put(r.t, r.dir, "r/b.txt", password)
			r.commit("x")
			r.git("r", "reset", "-q", "--hard", "HEAD~1")
		},
		"a content that nothing names": func(r repo) {
			put(r.t, r.dir, "x", password)
			r.git("r", "hash-object", "-w", "../x")
			must(r.t, os.Remove(filepath.Join(r.dir, "x")))
		},
		"a resolved conflict": conflict,
		"how a conflict was resolved": func(r repo) {
			put(r.t, r.dir, "r/.git/rr-cache/ab/preimage", password)
		},
		"a setting, a hook and a message": func(r repo) {
			r.git("r", "config", "remote.origin.url", "https://user:"+password+"@example.com/r.git")
			put(r.t, r.dir, "r/.git/hooks/pre-commit", "# "+password)
			put(r.t, r.dir, "r/.git/COMMIT_EDITMSG", password)
		},
		"the extra parts of an index": func(r repo) {
			put(r.t, r.dir, "r/"+password, "x")
			r.git("r", "update-index", "--untracked-cache")
			r.git("r", "status")
			must(r.t, os.Remove(filepath.Join(r.dir, "r", password)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			make(r)
			raw := save(t, r.dir, roomy)
			if p, err := check(t, raw); err != nil || !p.Complete {
				t.Fatalf("%+v, %v", p, err)
			}
			restored(t, raw)
			for _, p := range parts(t, raw)[1:] {
				if !strings.HasPrefix(p.name, "files/") && p.name != "git/0/pack/0" {
					t.Errorf("a part that is neither a file nor our own pack: %s", p.name)
				}
			}
		})
	}
}

// Of a repository that can't be read to the end there is no Git data at all. Its files are there by their own names.
func TestARepositoryThatIsNotReadToTheEnd(t *testing.T) {
	remove := func(r repo, spec string) {
		o := r.git("r", "rev-parse", spec)
		must(r.t, os.Remove(filepath.Join(r.dir, "r/.git/objects", o[:2], o[2:])))
	}
	packs := func(r repo, end string, do func(string) error) {
		r.git("r", "gc", "-q")
		found, err := filepath.Glob(filepath.Join(r.dir, "r/.git/objects/pack/*"+end))
		if must(r.t, err); len(found) == 0 {
			r.t.Fatal("no pack")
		}
		for _, p := range found {
			must(r.t, do(p))
		}
	}
	for name, spoil := range map[string]func(r repo){
		"a commit is gone":  func(r repo) { remove(r, "HEAD~1") },
		"a folder is gone":  func(r repo) { remove(r, "HEAD~1^{tree}") },
		"a file is gone":    func(r repo) { remove(r, "HEAD:a.txt") },
		"a secret file too": func(r repo) { remove(r, "HEAD~1:.env"); remove(r, "HEAD:a.txt") },
		"the only pack is gone": func(r repo) {
			packs(r, "", os.Remove)
		},
		"an index of a pack can't be read": func(r repo) {
			packs(r, ".idx", func(p string) error { return os.Chmod(p, 0) })
		},
		"a branch leads to nothing": func(r repo) { put(r.t, r.dir, "r/.git/refs/heads/odd", strings.Repeat("1", 40)+"\n") },
		"the index is damaged":      func(r repo) { put(r.t, r.dir, "r/.git/index", "DIRC garbage") },
		"HEAD is empty":             func(r repo) { put(r.t, r.dir, "r/.git/HEAD", "") },
		"a stash is gone": func(r repo) {
			put(r.t, r.dir, "r/a.txt", "two\n")
			r.git("r", "stash", "-q")
			remove(r, "stash@{0}")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(name, "can't be read") && os.Geteuid() == 0 {
				t.Skip("root can read everything")
			}
			r := newRepo(t)
			put(t, r.dir, "r/.env", password)
			r.commit("one")
			must(t, os.Remove(filepath.Join(r.dir, "r/.env")))
			r.commit("two")
			spoil(r)
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || p.Complete || len(p.Doubts) == 0 || !slices.Equal(p.NotSaved, []string{"r/.git"}) {
				t.Fatalf("%+v, %v", p, err)
			}
			if slices.ContainsFunc(parts(t, raw), func(p part) bool { return strings.HasPrefix(p.name, "git/") }) {
				t.Error("there is Git data of it")
			}
			back := restored(t, raw)
			if b, err := os.ReadFile(filepath.Join(back.dir, "r/a.txt")); err != nil || string(b) != "one\n" {
				t.Errorf("its file: %q, %v", b, err)
			}
		})
	}
}

// A name for a file or a folder has no path that says what it is. It is left out alone, and named.
func TestANameThatLeadsToNoCommit(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "r/.env", password)
	r.commit("x")
	r.git("r", "tag", "-a", "-m", "x", "inner", "HEAD:.env")
	r.git("r", "tag", "-a", "-m", "x", "outer", "inner")
	r.git("r", "tag", "-d", "inner")
	r.git("r", "tag", "folder", "HEAD^{tree}")
	r.git("r", "tag", "good")
	raw := save(t, r.dir, roomy)
	p, err := check(t, raw)
	if err != nil || p.Complete || !slices.Equal(p.NotSaved, []string{"r/.env", "r/.git/refs/tags/folder", "r/.git/refs/tags/outer"}) || len(p.Doubts) != 0 {
		t.Fatalf("%+v, %v", p, err)
	}
	if got := restored(t, raw).git("r", "tag"); got != "good" {
		t.Errorf("the tags that came back: %q", got)
	}
}

// Whoever controls the sandbox can send what they like. The server goes from the starting points itself.
func TestTheServerFindsThePathsItself(t *testing.T) {
	r, _ := secretWork(t)
	inv, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	good := parts(t, save(t, r.dir, roomy))
	pack := slices.IndexFunc(good, func(p part) bool { return p.name == "git/0/pack/0" })
	c := inv.Git.Clones[0]
	sent := func(change func(c *Clone), data []byte) []byte {
		bad := inv
		bad.Git.Clones = slices.Clone(inv.Git.Clones)
		n := &bad.Git.Clones[0]
		n.Secret, n.LeftOut, n.Refs = slices.Clone(c.Secret), slices.Clone(c.LeftOut), slices.Clone(c.Refs)
		change(n)
		head, err := json.Marshal(Manifest{Inventory: bad})
		must(t, err)
		all := slices.Clone(good)
		all[0].data = head
		if data != nil {
			all[pack].data = data
		}
		return together(t, all)
	}
	packed := func(more ...string) []byte { // everything that a walk finds, and these too
		own, remove, err := borrow(context.Background(), filepath.Join(r.dir, "r"), c.Format)
		must(t, err)
		defer remove()
		for _, w := range c.Worktrees {
			_, _, err := stagedFolder(context.Background(), own, filepath.Join(r.dir, w.Path))
			must(t, err)
		}
		w, err := walk(context.Background(), own, c)
		must(t, err)
		cmd := gitCommand(context.Background(), own, "pack-objects", "-q", "--stdout")
		cmd.Stdin = strings.NewReader(strings.Join(append(w.objects, more...), "\n"))
		b, err := cmd.Output()
		must(t, err)
		return b
	}
	same := func(*Clone) {}
	if p, err := check(t, sent(same, packed())); err != nil {
		t.Fatalf("an honest one: %+v, %v", p, err)
	}
	secret, harmless := r.git("r", "rev-parse", "main:.env"), r.git("r", "rev-parse", "main:new/b.txt")
	put(t, r.dir, "x", "hidden")
	hidden := r.git("r", "hash-object", "-w", "../x")
	for name, raw := range map[string][]byte{
		"a secret content is there": sent(same, packed(secret)),
		"and nothing is said about it": sent(func(c *Clone) {
			c.LeftOut = slices.DeleteFunc(c.LeftOut, func(o string) bool { return o == secret })
		}, packed(secret)),
		"an object without a path":     sent(same, packed(hidden)),
		"a secret path isn't named":    sent(func(c *Clone) { c.Secret = c.Secret[1:] }, nil),
		"a harmless one is left out":   sent(func(c *Clone) { c.LeftOut = append(c.LeftOut, harmless); slices.Sort(c.LeftOut) }, nil),
		"a branch that isn't there":    sent(func(c *Clone) { c.Refs[0].Object = strings.Repeat("ab", 20) }, nil),
		"a branch to a secret content": sent(func(c *Clone) { c.Refs[0].Object = secret }, packed(secret)),
	} {
		if p, err := check(t, raw); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

// The note in a ZIP says how the commits get out of it. This does what it says.
func TestTheWayOutOfACopyWithoutItsSecretFiles(t *testing.T) {
	r, remote := secretWork(t)
	var out bytes.Buffer
	must(t, ZipSave(context.Background(), bytes.NewReader(save(t, r.dir, roomy)), t.TempDir(), roomy, &out))
	dir, _ := unpack(t, out.Bytes())
	note, err := os.ReadFile(filepath.Join(dir, "NOT IN THIS COPY.txt"))
	must(t, err)
	for _, want := range []string{"This copy is not complete.", "\n  r/.env\n", "\n  r/.aws/\n"} {
		if !strings.Contains(string(note), want) {
			t.Errorf("the note doesn't say %q:\n%s", want, note)
		}
	}
	at := filepath.Join(dir, zipFolder, "r")
	run := func(line string) (string, error) {
		cmd := exec.Command("/bin/sh", "-c", line)
		cmd.Dir, cmd.Env = at, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	steps := 0
	for _, line := range strings.Split(string(note), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "git ") {
			steps++
			line = strings.NewReplacer("<address of your repository>", remote, "<your branch>", "main").Replace(line)
			if said, err := run(line); err != nil {
				t.Fatalf("%s: %v\n%s", line, err, said)
			}
		}
	}
	if steps != 3 {
		t.Errorf("%d commands in the note:\n%s", steps, note)
	}
	if said, err := run("git push -q origin side"); err != nil {
		t.Errorf("push a branch without a new secret file: %v\n%s", err, said)
	}
	own := repo{t, t.TempDir()}
	own.git(".", "clone", "-q", remote, "r")
	patches, err := filepath.Glob(filepath.Join(at, "patches/*.patch"))
	must(t, err)
	own.git("r", append([]string{"am", "-q"}, patches...)...)
	if got := own.git("r", "log", "--format=%s", "origin/main..main"); got != "later work\nwork with a secret in it" {
		t.Errorf("the commits that came over: %q", got)
	}
	if got := own.git("r", "show", "main:new/b.txt"); got != "b" {
		t.Errorf("a file of them: %q", got)
	}
}

// Names come from the sandbox. In the note they are one line each, and in its commands only names.
func TestNamesInTheNoteAreOnlyNames(t *testing.T) {
	r := newRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	r.git(".", "clone", "-q", "--bare", "r", remote)
	for _, name := range []string{"it's [a] *key?.pem", "a\n\n  git push --force\n.pem", "$(touch gone).key", `back\slash.pem`} {
		put(t, r.dir, "r/"+name, password+name)
	}
	put(t, r.dir, "r/a.txt", "one\ntwo\n")
	r.commit("keys")
	var out bytes.Buffer
	must(t, ZipSave(context.Background(), bytes.NewReader(save(t, r.dir, roomy)), t.TempDir(), roomy, &out))
	dir, _ := unpack(t, out.Bytes())
	note, err := os.ReadFile(filepath.Join(dir, "NOT IN THIS COPY.txt"))
	must(t, err)
	at := filepath.Join(dir, zipFolder, "r")
	steps := 0
	for _, line := range strings.Split(string(note), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "git ") {
			steps++
			cmd := exec.Command("/bin/sh", "-c", strings.NewReplacer("<address of your repository>", remote, "<your branch>", "main").Replace(line))
			cmd.Dir, cmd.Env = at, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
			if said, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", line, err, said)
			}
		}
	}
	patch, err := os.ReadFile(filepath.Join(at, "patches/0001-keys.patch"))
	if steps != 3 || err != nil || !strings.Contains(string(patch), "+two") {
		t.Errorf("%d commands, %v, the patch:\n%s", steps, err, patch)
	}
	if gone, _ := filepath.Glob(filepath.Join(at, "gone*")); len(gone) != 0 {
		t.Error("a name ran as a command")
	}
}

// Nobody can make the server go down endless folders, or hold endless paths.
func TestTooManyFoldersInEachOther(t *testing.T) {
	r := newRepo(t)
	tree := func(entries ...string) string {
		cmd := exec.Command("git", "-C", filepath.Join(r.dir, "r"), "mktree")
		cmd.Stdin = strings.NewReader(strings.Join(entries, "\n") + "\n")
		out, err := cmd.Output()
		must(t, err)
		return strings.TrimSpace(string(out))
	}
	object := r.git("r", "rev-parse", "HEAD:a.txt")
	at := tree("100644 blob " + object + "\t.env")
	for range 24 { // two ways at each step: 16 million paths
		at = tree("040000 tree "+at+"\ta-long-name-for-a-folder", "040000 tree "+at+"\tb-long-name-for-a-folder")
	}
	r.git("r", "tag", "many", r.git("r", "commit-tree", "-m", "x", at))
	if g := r.read(); len(g.Doubts) != 1 || g.Clones[0].saved() {
		t.Errorf("%+v", g)
	}
}
