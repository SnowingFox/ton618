package savedwork

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var roomy = Limits{Bytes: 64 << 20, FileBytes: 8 << 20}

// everything is a workspace with all that a save has to bring back.
func everything(t *testing.T) repo {
	t.Helper()
	r := newRepo(t)
	put(t, r.dir, "r/.gitignore", "*.csv\n")
	put(t, r.dir, "r/run.sh", "#!/bin/sh\n")
	must(t, os.Chmod(filepath.Join(r.dir, "r/run.sh"), 0o755))
	r.commit("two")
	r.git("r", "tag", "-a", "-m", "first", "v1")
	r.git("r", "update-ref", "refs/remotes/origin/main", "HEAD~1")
	r.git("r", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	for _, text := range []string{"stash one\n", "stash two\n"} {
		put(t, r.dir, "r/a.txt", text)
		r.git("r", "stash", "-q")
	}
	r.git("r", "worktree", "add", "-q", "--detach", "../w")
	r.git("w", "commit", "-q", "--allow-empty", "-m", "nobody's")
	r.git("r", "worktree", "add", "-q", "-b", "team/x", "../deep/x")
	put(t, r.dir, "deep/x/only-staged.txt", "gone from the disk\n")
	r.git("deep/x", "add", ".")
	must(t, os.Remove(filepath.Join(r.dir, "deep/x/only-staged.txt")))
	put(t, r.dir, "r/a.txt", "staged\n")
	r.git("r", "add", "a.txt")
	put(t, r.dir, "r/a.txt", "edited again\n")
	put(t, r.dir, "r/new.txt", "announced\n")
	r.git("r", "add", "-N", "new.txt")
	r.git("r", "update-index", "--skip-worktree", "run.sh")
	put(t, r.dir, "r/results.csv", "ignored, and work all the same\n")
	r.git(".", "init", "-q", "empty")
	r.git(".", "init", "-q", "--object-format=sha256", "long")
	put(t, r.dir, "long/b.txt", "b\n")
	r.git("long", "add", ".")
	r.git("long", "commit", "-q", "-m", "long")
	put(t, r.dir, "notes 10:30\n.md", "an odd name\n")
	put(t, r.dir, "node_modules/x/index.js", "x")
	put(t, r.dir, "locked/a.txt", "x")
	must(t, os.Mkdir(filepath.Join(r.dir, "nothing"), 0o750))
	must(t, os.Symlink("/not/there", filepath.Join(r.dir, "l")))
	must(t, os.Symlink("../r", filepath.Join(r.dir, "locked/up")))
	must(t, os.Chmod(filepath.Join(r.dir, "locked"), 0o555))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(r.dir, "locked"), 0o755) })
	return r
}

func save(t *testing.T, dir string, limit Limits) []byte {
	t.Helper()
	inv, err := TakeInventory(context.Background(), dir)
	must(t, err)
	var b bytes.Buffer
	must(t, WriteSave(context.Background(), dir, inv, limit, &b))
	return b.Bytes()
}

func check(t *testing.T, raw []byte) (Proof, error) {
	t.Helper()
	tmp := t.TempDir()
	p, err := CheckSave(context.Background(), bytes.NewReader(raw), tmp, roomy)
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("left over: %v", left)
	}
	return p, err
}

func TestASaveBringsEverythingBack(t *testing.T) {
	r := everything(t)
	raw := save(t, r.dir, roomy)
	if p, err := check(t, raw); err != nil || !p.Complete || !slices.Equal(p.Installed, []string{"node_modules"}) {
		t.Fatalf("%+v, %v", p, err)
	}
	back := repo{t, t.TempDir()}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(back.dir, "locked"), 0o755) })
	_, err := ReadSave(context.Background(), bytes.NewReader(raw), back.dir, roomy)
	must(t, err)
	// Git itself says the same in both places.
	for _, at := range []string{"r", "w", "deep/x", "empty", "long"} {
		for _, args := range [][]string{{"status", "--porcelain=v2", "--branch", "--untracked-files=all"}, {"diff", "--cached"}, {"diff"}, {"stash", "list", "--format=%H %gs"}, {"for-each-ref"}} {
			if was, is := r.git(at, args...), back.git(at, args...); was != is {
				t.Errorf("%s: git %v says\n%s\nwant\n%s", at, args, is, was)
			}
		}
		back.git(at, "fsck", "--full")
	}
	for spec, want := range map[string]string{"stash@{1}:a.txt": "stash one", "stash@{0}:a.txt": "stash two", ":a.txt": "staged"} {
		if got := back.git("r", "show", spec); got != want {
			t.Errorf("%s is %q, want %q", spec, got, want)
		}
	}
	if got := back.git("deep/x", "show", ":only-staged.txt"); got != "gone from the disk" {
		t.Errorf("the version that is only staged: %q", got)
	}
	back.git("r", "reset", "-q", "--hard") // it can be used, not only read
	back.git("r", "stash", "pop", "-q", "stash@{1}")
	if got, err := os.ReadFile(filepath.Join(back.dir, "r/a.txt")); err != nil || string(got) != "stash one\n" {
		t.Errorf("the older stash: %q, %v", got, err)
	}
}

// What a save doesn't have is named, and everything beside it comes back.
func TestASaveSaysWhatItDoesNotHave(t *testing.T) {
	for name, tc := range map[string]struct {
		make     func(r repo)
		limit    Limits
		notSaved []string
		doubts   int
		gitStays bool // out of the save
	}{
		"a secret file":         {func(r repo) { put(r.t, r.dir, "app/.env", "A=1") }, roomy, []string{"app/.env"}, 0, false},
		"a file over the limit": {func(r repo) { put(r.t, r.dir, "big.bin", strings.Repeat("x", 5000)) }, Limits{Bytes: 1 << 20, FileBytes: 1000}, []string{"big.bin"}, 0, false},
		"a secret in the history": {func(r repo) {
			put(r.t, r.dir, "r/.env", "A=1")
			r.commit("x")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.env")))
		}, roomy, nil, 0, false},
		"a plain tag on a secret file": {func(r repo) {
			put(r.t, r.dir, "r/.env", "A=1")
			r.commit("x")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.env")))
			r.git("r", "tag", "plain", "HEAD:.env")
		}, roomy, []string{"r/.git"}, 1, true},
		"a tag on a secret file": {func(r repo) {
			put(r.t, r.dir, "r/.env", "A=1")
			r.commit("x")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.env")))
			r.git("r", "tag", "-a", "-m", "x", "inner", "HEAD:.env")
			r.git("r", "tag", "-a", "-m", "x", "outer", "inner")
			r.git("r", "tag", "-d", "inner")
		}, roomy, []string{"r/.git"}, 1, true},
		"a repository with a doubt": {func(r repo) { put(r.t, r.dir, "r/.git/NOTES", "x") }, roomy, []string{"r/.git"}, 1, true},
		"a damaged repository":      {func(r repo) { put(r.t, r.dir, "r/.git/refs/heads/odd", "garbage\n") }, roomy, []string{"r/.git"}, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			put(t, r.dir, "r/report.csv", "the report beside it")
			tc.make(r)
			raw := save(t, r.dir, tc.limit)
			p, err := check(t, raw)
			if err != nil || p.Complete || !slices.Equal(p.NotSaved, tc.notSaved) || len(p.Doubts) != tc.doubts {
				t.Errorf("%+v, %v, want %q and %d doubts", p, err, tc.notSaved, tc.doubts)
			}
			back := t.TempDir()
			_, err = ReadSave(context.Background(), bytes.NewReader(raw), back, roomy)
			must(t, err)
			if got, err := os.ReadFile(filepath.Join(back, "r/report.csv")); err != nil || string(got) != "the report beside it" {
				t.Errorf("the report: %q, %v", got, err)
			}
			for _, p := range parts(t, raw) { // what is in a pack is compressed, so no search finds it there
				if bytes.Contains(p.data, []byte("A=1")) || tc.gitStays && strings.HasPrefix(p.name, "git/") {
					t.Errorf("%s is in the save", p.name)
				}
			}
		})
	}
}

type part struct {
	name string
	data []byte
}

func parts(t *testing.T, raw []byte) (out []part) {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(raw))
	must(t, err)
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if err == io.EOF {
			return out
		}
		must(t, err)
		data, err := io.ReadAll(r)
		must(t, err)
		out = append(out, part{h.Name, data})
	}
}

func together(t *testing.T, all []part) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, p := range all {
		must(t, putPart(w, p.name, p.data))
	}
	must(t, errors.Join(w.Close(), z.Close()))
	return b.Bytes()
}

// unpacked is what gzip gives back, nil when it refuses.
func unpacked(raw []byte) []byte {
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	out, err := io.ReadAll(z)
	if err != nil {
		return nil
	}
	return out
}

func TestASpoiledSaveProvesNothing(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "b.txt", "12345")
	raw := save(t, r.dir, roomy)
	if p, err := check(t, together(t, parts(t, raw))); err != nil || !p.Complete {
		t.Fatalf("a good one, packed again: %+v, %v", p, err)
	}
	at := func(all []part, prefix string) int {
		return slices.IndexFunc(all, func(p part) bool { return strings.HasPrefix(p.name, prefix) })
	}
	for name, spoil := range map[string]func(all []part) []part{
		"other bytes in a file": func(a []part) []part { a[at(a, "files/b.txt")].data = []byte("67890"); return a },
		"a shorter file":        func(a []part) []part { a[at(a, "files/b.txt")].data = []byte("123"); return a },
		"no pack":               func(a []part) []part { i := at(a, "git/0/pack"); return slices.Delete(a, i, i+1) },
		"a cut pack":            func(a []part) []part { i := at(a, "git/0/pack"); a[i].data = a[i].data[:len(a[i].data)-9]; return a },
		"more after the pack": func(a []part) []part {
			i := at(a, "git/0/pack")
			return slices.Insert(a, i+1, part{"git/0/pack/1", []byte("more")})
		},
		"no index":                 func(a []part) []part { i := at(a, "git/0/index"); return slices.Delete(a, i, i+1) },
		"an empty index":           func(a []part) []part { a[at(a, "git/0/index")].data = nil; return a },
		"a file is missing":        func(a []part) []part { i := at(a, "files/b.txt"); return slices.Delete(a, i, i+1) },
		"a file that isn't listed": func(a []part) []part { return append(a, part{"files/../../x", []byte("x")}) },
		"another branch": func(a []part) []part {
			a[0].data = bytes.Replace(a[0].data, []byte(`"branch":"refs/heads/main"`), []byte(`"branch":"refs/heads/other"`), 1)
			return a
		},
		"a file under another name": func(a []part) []part { a[at(a, "files/b.txt")].name = "files/c.txt"; return a },
		"a path out of the folder": func(a []part) []part {
			a[0].data = bytes.ReplaceAll(a[0].data, []byte(`"path":"b.txt"`), []byte(`"path":"../b.txt"`))
			a[at(a, "files/b.txt")].name = "files/../b.txt"
			return a
		},
		"a list of an older agent": func(a []part) []part {
			a[0].data = bytes.Replace(a[0].data, []byte(`"version":3`), []byte(`"version":1`), 1)
			return a
		},
		"no manifest": func(a []part) []part { return a[1:] },
	} {
		if p, err := check(t, together(t, spoil(parts(t, raw)))); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
	for i := range 20 { // one changed byte, anywhere. A few bits of gzip mean nothing: with them it is still the same save
		bad := bytes.Clone(raw)
		bad[10+i*(len(bad)-20)/20] ^= 0x10
		if p, err := check(t, bad); err == nil && !bytes.Equal(unpacked(bad), unpacked(raw)) {
			t.Errorf("byte %d of %d: %+v", 10+i*(len(bad)-20)/20, len(bad), p)
		}
	}
	if _, err := check(t, raw[:len(raw)-4]); err == nil {
		t.Error("a save without its end")
	}
}

func TestASaveHasALimit(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "b.txt", strings.Repeat("x", 5000))
	inv, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	for _, n := range []int64{4000, 5010} { // too little for the file, or only for the pack
		var b bytes.Buffer
		if err := WriteSave(context.Background(), r.dir, inv, Limits{Bytes: n, FileBytes: 8000}, &b); !errors.Is(err, ErrSaveTooLarge) || n == 4000 && b.Len() > 0 {
			t.Errorf("%d bytes: %v after %d bytes", n, err, b.Len())
		}
	}
	raw := save(t, r.dir, roomy)
	for _, n := range []int64{4000, 5010} { // whoever wrote it doesn't decide how much the server unpacks
		if _, err := CheckSave(context.Background(), bytes.NewReader(raw), t.TempDir(), Limits{Bytes: n, FileBytes: 8000}); !errors.Is(err, ErrSaveTooLarge) {
			t.Errorf("reading with %d bytes: %v", n, err)
		}
	}
}

// Between the list and the save somebody writes.
func TestAChangeBeforeTheSave(t *testing.T) {
	r := newRepo(t)
	inv, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	put(t, r.dir, "r/a.txt", "two\n")
	if err := WriteSave(context.Background(), r.dir, inv, roomy, io.Discard); !errors.Is(err, errChanged) {
		t.Errorf("a file: %v", err)
	}
	put(t, r.dir, "r/a.txt", "one\nand one more line\n")
	if err := WriteSave(context.Background(), r.dir, inv, roomy, io.Discard); !errors.Is(err, errChanged) {
		t.Errorf("a longer file that begins the same: %v", err)
	}
	put(t, r.dir, "r/a.txt", "one\n")
	put(t, r.dir, "x", "staged")
	object := r.git("r", "hash-object", "-w", "../x")
	must(t, os.Remove(filepath.Join(r.dir, "x")))
	r.git("r", "update-index", "--cacheinfo", "100644", object, "a.txt")
	var b bytes.Buffer
	must(t, WriteSave(context.Background(), r.dir, inv, roomy, &b))
	if p, err := check(t, b.Bytes()); !errors.Is(err, ErrNotTheSame) {
		t.Errorf("another staged version: %+v, %v", p, err)
	}
}

// A restore has nothing to compare with, so the reader itself refuses what doesn't fit the manifest.
func TestTheReaderRefusesASpoiledSave(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "b.txt", "12345")
	raw := save(t, r.dir, roomy)
	file := func(a []part) *part {
		return &a[slices.IndexFunc(a, func(p part) bool { return p.name == "files/b.txt" })]
	}
	for name, spoil := range map[string]func(a []part){
		"other bytes": func(a []part) { file(a).data = []byte("67890") },
		"another size, with the right hash for it": func(a []part) {
			file(a).data = []byte("123")
			sum := func(s string) []byte { h := sha256.Sum256([]byte(s)); return []byte(hex.EncodeToString(h[:])) }
			a[0].data = bytes.ReplaceAll(a[0].data, sum("12345"), sum("123"))
		},
		"a path twice": func(a []part) {
			a[0].data = bytes.Replace(a[0].data, []byte(`{"path":"b.txt","kind":"file"`), []byte(`{"path":"b.txt","kind":"folder"},{"path":"b.txt","kind":"file"`), 1)
		},
	} {
		all := parts(t, raw)
		spoil(all)
		if _, err := ReadSave(context.Background(), bytes.NewReader(together(t, all)), t.TempDir(), roomy); !errors.Is(err, errBadSave) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ReadSave(context.Background(), bytes.NewReader(raw), t.TempDir(), Limits{Bytes: 1 << 20, FileBytes: 4}); !errors.Is(err, errBadSave) {
		t.Errorf("a file over the limit of the reader: %v", err)
	}
}

// After a reset only the log knows the commit. It has to be there after the second restore as well (TH-2784).
func TestACommitThatOnlyALogNamesStays(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "r/report.csv", "local only\n")
	lost := r.commit("report")
	r.git("r", "reset", "-q", "--hard", "HEAD~1")
	head := r.git("r", "rev-parse", "HEAD")
	for n := 1; n <= 3; n++ {
		raw := save(t, r.dir, roomy)
		if p, err := check(t, raw); err != nil || !p.Complete {
			t.Fatalf("save %d: %+v, %v", n, p, err)
		}
		r = repo{t, t.TempDir()}
		_, err := ReadSave(context.Background(), bytes.NewReader(raw), r.dir, roomy)
		must(t, err)
		if got := r.git("r", "show", lost+":report.csv"); got != "local only" {
			t.Errorf("restore %d: %q", n, got)
		}
		if log := r.git("r", "reflog", "--format=%H"); !strings.Contains(log, lost) || !strings.HasPrefix(log, head) {
			t.Errorf("restore %d, the log:\n%s", n, log)
		}
		r.git("r", "fsck", "--full")
	}
}

// What a save leaves out, it only names: no messages of stashes and no branches of a repository that nobody gets back.
func TestARepositoryThatIsLeftOutIsOnlyNamed(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "r/a.txt", "x")
	r.git("r", "stash", "push", "-q", "-m", "a private word")
	put(t, r.dir, "r/.git/NOTES", "x")
	raw := save(t, r.dir, roomy)
	if manifest := string(parts(t, raw)[0].data); strings.Contains(manifest, "a private word") || strings.Contains(manifest, "refs/heads") || !strings.Contains(manifest, "NOTES") {
		t.Errorf("the save says %s", manifest)
	}
}
