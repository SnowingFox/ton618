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

// The content of a secret file that Git has is in no part of a save, wherever it lies in the workspace. Everything else stays.
func TestASecretContentIsNowhereInASave(t *testing.T) {
	for name, tc := range map[string]struct {
		make     func(r repo)
		notSaved []string
		emptied  []string
		doubts   int
		stays    []string // "<path>=<content>"
	}{
		"renamed in a later commit": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("one")
			r.git("r", "mv", ".env", "settings.txt")
			r.commit("two")
		}, []string{"r/settings.txt"}, []string{".env in r", "settings.txt in r"}, 0, nil},
		"a copy that Git doesn't know": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("one")
			r.git("r", "rm", "-q", ".env")
			put(r.t, r.dir, "r/notes/old settings.txt", password)
			put(r.t, r.dir, "beside.txt", password)
		}, []string{"beside.txt", "r/notes/old settings.txt"}, []string{".env in r"}, 0, nil},
		"a template with another content": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			put(r.t, r.dir, "r/.env.example", "TOKEN=\n")
			r.commit("one")
		}, []string{"r/.env"}, []string{".env in r"}, 0, []string{"r/.env.example=TOKEN=\n"}},
		"in another repository": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("one")
			r.git(".", "init", "-q", "-b", "main", "other")
			put(r.t, r.dir, "other/config.txt", password)
			put(r.t, r.dir, "other/ok.txt", "ok\n")
			r.git("other", "add", ".")
			r.git("other", "commit", "-q", "-m", "x")
		}, []string{"other/config.txt", "r/.env"}, []string{".env in r", "config.txt in other"}, 0, []string{"other/ok.txt=ok\n"}},
		"in one that isn't saved": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("one")
			r.git("r", "mv", ".env", "settings.txt")
			r.commit("two")
			put(r.t, r.dir, "r/.git/NOTES", "x")
			r.git(".", "init", "-q", "-b", "main", "other")
			put(r.t, r.dir, "other/config.txt", password)
			r.git("other", "add", ".")
			r.git("other", "commit", "-q", "-m", "x")
		}, []string{"other/config.txt", "r/.git", "r/settings.txt"}, []string{"config.txt in other"}, 1, nil},
		"in one that is damaged": {func(r repo) {
			put(r.t, r.dir, "r/.env", password)
			r.commit("one")
			r.git("r", "mv", ".env", "settings.txt")
			r.commit("two")
			put(r.t, r.dir, "r/.git/refs/heads/odd", "garbage\n")
		}, []string{"r/.git", "r/settings.txt"}, nil, 1, nil},
		"in one with longer names": {func(r repo) {
			r.git(".", "init", "-q", "-b", "main", "--object-format=sha256", "long")
			put(r.t, r.dir, "long/.env", password)
			r.git("long", "add", "-f", ".")
			r.git("long", "commit", "-q", "-m", "x")
			put(r.t, r.dir, "long/copy.txt", password)
			put(r.t, r.dir, "r/copy.txt", password)
		}, []string{"long/.env", "long/copy.txt", "r/.git", "r/copy.txt"}, []string{".env in long"}, 1, nil},
		"where a link points": {func(r repo) {
			must(r.t, os.Symlink("//user:never-in-a-save@example.com", filepath.Join(r.dir, "r/.npmrc")))
			r.commit("one")
			must(r.t, os.Symlink("//user:never-in-a-save@example.com", filepath.Join(r.dir, "again")))
			must(r.t, os.Symlink("a.txt", filepath.Join(r.dir, "r/ok")))
		}, []string{"again", "r/.npmrc"}, []string{".npmrc in r"}, 0, nil},
		"nothing to hide": {func(r repo) {
			put(r.t, r.dir, "r/.claude/settings.json", "{}\n")
			put(r.t, r.dir, "r/tsconfig.json", "{}\n")
			put(r.t, r.dir, "r/empty.txt", "")
			r.commit("one")
		}, []string{"r/.claude"}, nil, 0, []string{"r/tsconfig.json={}\n", "r/empty.txt="}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			tc.make(r)
			raw := save(t, r.dir, roomy)
			p, err := check(t, raw)
			if err != nil || p.Complete || !slices.Equal(p.NotSaved, tc.notSaved) || !slices.Equal(p.Emptied, tc.emptied) || len(p.Doubts) != tc.doubts {
				t.Fatalf("%+v, %v, want %q, %q and %d doubts", p, err, tc.notSaved, tc.emptied, tc.doubts)
			}
			for _, p := range parts(t, raw) { // what is in a pack is compressed: the repositories are read below
				if bytes.Contains(p.data, []byte("never-in-a-save")) {
					t.Errorf("%s has it", p.name)
				}
			}
			var out bytes.Buffer
			must(t, ZipSave(context.Background(), bytes.NewReader(raw), t.TempDir(), roomy, &out))
			dir, _ := unpack(t, out.Bytes())
			must(t, filepath.WalkDir(dir, func(at string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.Name() == ".git" && d.IsDir() {
					objects, err := exec.Command("git", "-C", at, "cat-file", "--batch-all-objects", "--batch").CombinedOutput()
					if err != nil || bytes.Contains(objects, []byte("never-in-a-save")) {
						t.Errorf("the objects of %s have it, or can't be read: %v", at, err)
					}
				}
				if d.Type().IsRegular() {
					if b, err := os.ReadFile(at); err != nil || bytes.Contains(b, []byte("never-in-a-save")) {
						t.Errorf("%s has it: %v", at, err)
					}
				}
				return nil
			}))
			for _, want := range tc.stays {
				at, text, _ := strings.Cut(want, "=")
				if b, err := os.ReadFile(filepath.Join(dir, zipFolder, at)); err != nil || string(b) != text {
					t.Errorf("%s: %q, %v", at, b, err)
				}
			}
		})
	}
}

// Whoever controls a sandbox writes the list of its save. One that has such a file all the same, or that leaves files out for
// no reason, is no save.
func TestTheListOfLeftOutCopiesIsChecked(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "r/.env", password)
	r.commit("one")
	r.git("r", "mv", ".env", "settings.txt")
	r.commit("two")
	put(t, r.dir, "r/report.csv", "a,b\n")
	inv, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	l := inv.Files
	if len(l.Copies) != 1 || l.Copies[0].Path != "r/settings.txt" {
		t.Fatalf("%+v", l.Copies)
	}
	if other := l; !l.Same(l) {
		t.Error("the same look differs")
	} else if other.Copies = nil; l.Same(other) {
		t.Error("a file that is left out makes no difference")
	}
	plain, err := ListFiles(context.Background(), r.dir)
	must(t, err)
	report := slices.IndexFunc(l.Entries, func(e Entry) bool { return e.Path == "r/report.csv" })
	for name, files := range map[string]FileList{
		"the file is there, and nothing says so":  {Entries: plain.Entries, Repositories: l.Repositories},
		"it is there, and is said to be left out": {Entries: plain.Entries, Repositories: l.Repositories, Copies: l.Copies},
		"a harmless file is left out for no reason": {Entries: slices.Delete(slices.Clone(l.Entries), report, report+1), Repositories: l.Repositories,
			Copies: []Copied{{Path: "r/report.csv", Object: strings.Repeat("ab", 20)}, l.Copies[0]}},
		"with a way out": {Entries: l.Entries, Repositories: l.Repositories, Copies: []Copied{{Path: "../x", Object: l.Copies[0].Object}}},
	} {
		bad := inv
		bad.Files = files
		var b bytes.Buffer
		must(t, WriteSave(context.Background(), r.dir, bad, roomy, &b))
		if p, err := CheckSave(context.Background(), &b, t.TempDir(), roomy); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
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
