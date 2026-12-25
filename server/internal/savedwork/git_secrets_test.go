package savedwork

import (
	"bytes"
	"context"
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

// The commits that no remote has are in a save, with every file but the secret ones.
func TestACommitWithASecretFileIsSavedWithoutIt(t *testing.T) {
	r, _ := secretWork(t)
	raw := save(t, r.dir, roomy)
	p, err := check(t, raw)
	want := []string{".aws/ in r", ".env in r", ".env.example in r", "server.pem in r"}
	if err != nil || p.Complete || !slices.Equal(p.Emptied, want) || slices.ContainsFunc(p.NotSaved, func(n string) bool { return strings.Contains(n, ".git") }) || len(p.Doubts) != 0 {
		t.Fatalf("%+v, %v, want %q", p, err, want)
	}
	back := repo{t, t.TempDir()}
	_, err = ReadSave(context.Background(), bytes.NewReader(raw), back.dir, roomy)
	must(t, err)
	for _, args := range [][]string{{"log", "--all", "--format=%H %T %an %s"}, {"for-each-ref"}, {"stash", "list", "--format=%H %gs"}, {"ls-files", "--stage"},
		{"show", "stash@{0}:a.txt"}, {"show", "side:side.txt"}, {"diff", "main~2", "main", "--", "a.txt", "new"}, {"show", ":staged.txt"}} {
		if was, is := r.git("r", args...), back.git("r", args...); was != is {
			t.Errorf("git %v says\n%s\nwant\n%s", args, is, was)
		}
	}
	// Not by its name, not under a harmless one, and not in any object that came along.
	all := back.git("r", "cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype)")
	for _, line := range strings.Split(all, "\n") {
		if object, kind, _ := strings.Cut(line, " "); kind == "blob" {
			if text := back.git("r", "cat-file", "blob", object); strings.Contains(text, "TOKEN") || strings.Contains(text, "key=") {
				t.Errorf("%s came along: %q", object, text)
			}
		}
	}
	for _, spec := range []string{"main:.env", "main:.env.example", "main~2:.env", "main:.aws/deep/keys", "stash@{0}:.env", ":k/server.pem"} {
		if err := exec.Command("git", "-C", filepath.Join(back.dir, "r"), "cat-file", "-e", r.git("r", "rev-parse", spec)).Run(); err == nil {
			t.Errorf("%s came along", spec)
		}
	}
	if got, err := os.ReadFile(filepath.Join(back.dir, "r/a.txt")); err != nil || string(got) != "one\ntwo\n" {
		t.Errorf("a file of the checkout: %q, %v", got, err)
	}
	// What came out of a save can be saved again.
	if again, err := check(t, save(t, back.dir, roomy)); err != nil || !slices.Equal(again.Emptied, want) {
		t.Errorf("the save of a restored one: %+v, %v", again, err)
	}
}

// A save that leaves out more than it says, or brings back what it says it left out, is none.
func TestASaveSaysTheTruthAboutSecretFiles(t *testing.T) {
	r, _ := secretWork(t)
	at := filepath.Join(r.dir, "r")
	inv, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	other := r.git("r", "rev-parse", "main:new/b.txt")
	for name, spoil := range map[string]func(c *Clone){
		"a harmless file is left out too": func(c *Clone) { c.LeftOut = append(c.LeftOut, other); slices.Sort(c.LeftOut) },
		"a secret file isn't named":       func(c *Clone) { c.Secret = c.Secret[1:] },
		"one that it has is not left out": func(c *Clone) { c.LeftOut = c.LeftOut[1:] },
	} {
		bad := inv
		bad.Git.Clones = slices.Clone(inv.Git.Clones)
		c := &bad.Git.Clones[0]
		c.Secret, c.LeftOut = slices.Clone(c.Secret), slices.Clone(c.LeftOut)
		spoil(c)
		var b bytes.Buffer
		must(t, WriteSave(context.Background(), r.dir, bad, roomy, &b))
		if p, err := CheckSave(context.Background(), &b, t.TempDir(), roomy); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
	// It says that it left them out, and has them all the same.
	c := inv.Git.Clones[0]
	pack := exec.Command("git", append([]string{"-C", at, "pack-objects", "-q", "--stdout"}, EveryObject...)...)
	whole, err := pack.Output()
	must(t, err)
	all := parts(t, save(t, r.dir, roomy))
	for i := range all {
		if all[i].name == "git/0/pack/0" {
			all[i].data = whole
		}
	}
	if p, err := check(t, together(t, all)); err == nil {
		t.Errorf("with %d secret contents in its pack: %+v", len(c.LeftOut), p)
	}
	// A harmless file that is missing in the sandbox is damage, and no secret.
	must(t, os.Remove(filepath.Join(at, ".git/objects", other[:2], other[2:])))
	if g := r.read(); len(g.Doubts) == 0 {
		t.Errorf("a missing file: %+v", g)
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
	for _, want := range []string{"This copy is not complete.", "\n  .env in r\n", "\n  .aws/ in r\n"} {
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
			line = strings.NewReplacer("<address of your repository>", remote, "<your branch>", "main", ":(exclude,glob)**/.env'", ":(exclude,glob)**/.env' ':(exclude,glob)**/.env.example'").Replace(line)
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
