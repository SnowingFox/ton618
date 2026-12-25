package savedwork

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func list(t *testing.T, dir string) FileList {
	t.Helper()
	l, err := ListFiles(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Everything in a workspace is either listed, named, or a doubt.
func TestAScanAccountsForEverything(t *testing.T) {
	for name, tc := range map[string]struct {
		make                         func(t *testing.T, dir string)
		paths                        []string
		repos, secret, packs, doubts []string
	}{
		"a file in a folder":    {make: func(t *testing.T, d string) { put(t, d, "a/b.txt", "x") }, paths: []string{"a", "a/b.txt"}},
		"an empty folder":       {make: func(t *testing.T, d string) { must(t, os.Mkdir(filepath.Join(d, "empty"), 0o755)) }, paths: []string{"empty"}},
		"build output":          {make: func(t *testing.T, d string) { put(t, d, "dist/report.pdf", "x") }, paths: []string{"dist", "dist/report.pdf"}},
		"an odd name":           {make: func(t *testing.T, d string) { put(t, d, "notes 10:30\n.md", "x") }, paths: []string{"notes 10:30\n.md"}},
		"a link to nowhere":     {make: func(t *testing.T, d string) { must(t, os.Symlink("/not/there", filepath.Join(d, "l"))) }, paths: []string{"l"}},
		"a link to a folder":    {make: func(t *testing.T, d string) { put(t, d, "a/b", "x"); must(t, os.Symlink("a", filepath.Join(d, "l"))) }, paths: []string{"a", "a/b", "l"}},
		"a secret file":         {make: func(t *testing.T, d string) { put(t, d, "app/.env", "A=1") }, paths: []string{"app"}, secret: []string{"app/.env"}},
		"packages":              {make: func(t *testing.T, d string) { put(t, d, "app/node_modules/x/.env", "x") }, paths: []string{"app"}, packs: []string{"app/node_modules"}},
		"a file named venv":     {make: func(t *testing.T, d string) { put(t, d, "venv", "x") }, paths: []string{"venv"}},
		"ton618's own folder":   {make: func(t *testing.T, d string) { put(t, d, ".drive/a", "x"); put(t, d, ".ton618/b", "x") }},
		"a .drive further down": {make: func(t *testing.T, d string) { put(t, d, "a/.drive/x", "x") }, paths: []string{"a", "a/.drive", "a/.drive/x"}},
		"repositories": {make: func(t *testing.T, d string) {
			put(t, d, "r/.git/config", "x")
			put(t, d, "w/.git", "gitdir: ../r/.git/worktrees/w")
			put(t, d, "r/in/.git/config", "x")
		}, paths: []string{"r", "r/in", "w"}, repos: []string{"r", "r/in", "w"}},
		"a file nobody can read":           {make: func(t *testing.T, d string) { put(t, d, "a", "x"); must(t, os.Chmod(filepath.Join(d, "a"), 0)) }, doubts: []string{`"a" can't be read`}},
		"a folder nobody can read":         {make: func(t *testing.T, d string) { put(t, d, "a/b", "x"); must(t, os.Chmod(filepath.Join(d, "a"), 0)) }, paths: []string{"a"}, doubts: []string{`"a" can't be read`}},
		"a link to a name that is no text": {make: func(t *testing.T, d string) { must(t, os.Symlink("caf\xe9.txt", filepath.Join(d, "l"))) }, doubts: []string{`"l" links to a name that can't be saved`}},
		"a repository without a checkout": {make: func(t *testing.T, d string) {
			put(t, d, "copy.git/HEAD", "ref: refs/heads/main")
			put(t, d, "copy.git/objects/ab/cd", "x")
			put(t, d, "copy.git/refs/heads/main", "x")
		}, paths: []string{"copy.git"}, doubts: []string{`"copy.git" is a repository without a checkout`}},
		"a folder with a file HEAD": {make: func(t *testing.T, d string) { put(t, d, "a/HEAD", "x"); put(t, d, "a/objects", "x") }, paths: []string{"a", "a/HEAD", "a/objects"}},
		"a pipe":                    {make: func(t *testing.T, d string) { must(t, syscall.Mkfifo(filepath.Join(d, "p"), 0o644)) }, doubts: []string{`"p" is not a file, a folder or a link`}},
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "nobody can read") && os.Geteuid() == 0 {
				t.Skip("root can read everything")
			}
			dir := t.TempDir()
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "a"), 0o755) })
			tc.make(t, dir)
			l := list(t, dir)
			var paths []string
			for _, e := range l.Entries {
				paths = append(paths, e.Path)
			}
			for what, pair := range map[string][2][]string{"paths": {paths, tc.paths}, "repositories": {l.Repositories, tc.repos}, "secret": {l.Secret, tc.secret},
				"packages": {l.Installed, tc.packs}, "doubts": {l.Doubts, tc.doubts}} {
				if !slices.Equal(pair[0], pair[1]) {
					t.Errorf("%s: %q, want %q", what, pair[0], pair[1])
				}
			}
		})
	}
}

// A missing workspace is an error and never an empty list: that would say that everything was deleted.
func TestAMissingWorkspaceIsNotEmpty(t *testing.T) {
	if l, err := ListFiles(context.Background(), filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Fatalf("no error, %+v", l)
	}
	if l := list(t, t.TempDir()); len(l.Entries) != 0 || !l.Same(FileList{}) {
		t.Fatalf("an empty workspace: %+v", l)
	}
}

// Two scans with full content see what size and time don't show.
func TestTwoScansSeeEveryChange(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	for name, change := range map[string]func(t *testing.T, dir string){
		"nothing": nil,
		"other bytes with the same size, time and mode": func(t *testing.T, d string) {
			put(t, d, "a.txt", "67890")
			must(t, os.Chtimes(filepath.Join(d, "a.txt"), at, at))
		},
		"the mode":        func(t *testing.T, d string) { must(t, os.Chmod(filepath.Join(d, "a.txt"), 0o755)) },
		"a deleted file":  func(t *testing.T, d string) { must(t, os.Remove(filepath.Join(d, "a.txt"))) },
		"an empty folder": func(t *testing.T, d string) { must(t, os.Mkdir(filepath.Join(d, "new"), 0o755)) },
		"where a link goes": func(t *testing.T, d string) {
			must(t, os.Remove(filepath.Join(d, "l")))
			must(t, os.Symlink("b.txt", filepath.Join(d, "l")))
		},
		"a new secret file": func(t *testing.T, d string) { put(t, d, ".env", "A=1") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "a.txt", "12345")
			must(t, os.Symlink("a.txt", filepath.Join(dir, "l")))
			must(t, os.Chtimes(filepath.Join(dir, "a.txt"), at, at))
			first := list(t, dir)
			if change != nil {
				change(t, dir)
			}
			if same := first.Same(list(t, dir)); same != (change == nil) {
				t.Errorf("the scans are the same: %v", same)
			}
		})
	}
	if doubtful := (FileList{Doubts: []string{"x"}}); doubtful.Same(doubtful) {
		t.Error("a scan with a doubt proves something")
	}
}

// A file that is replaced or written to while the scan reads it has no hash that anybody can trust.
func TestAFileThatChangesWhileItIsRead(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, p string){
		"another file in its place": func(t *testing.T, p string) {
			must(t, os.WriteFile(p+".new", []byte("12345"), 0o644))
			must(t, os.Rename(p+".new", p))
		},
		"another mode": func(t *testing.T, p string) { must(t, os.Chmod(p, 0o700)) }, // no umask gives a new file this one
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "a.txt", strings.Repeat("x", 1<<20))
			root, err := os.OpenRoot(dir)
			must(t, err)
			defer root.Close()
			st, err := root.Lstat("a.txt")
			must(t, err)
			change(t, filepath.Join(dir, "a.txt"))
			if _, sum, _, err := hashFile(root, "a.txt", st); !errors.Is(err, errChanged) {
				t.Errorf("%q, %v", sum, err)
			}
		})
	}
}

// endless is a file that somebody writes to all the time.
type endless struct{ read int64 }

func (e *endless) Read(p []byte) (int, error) { e.read += int64(len(p)); return len(p), nil }

// The scan has to end, also when a log grows faster than it is read.
func TestAFileThatGrowsWhileItIsRead(t *testing.T) {
	log := &endless{}
	if _, _, err := hashExactly(log, 1000); !errors.Is(err, errChanged) || log.read > 1<<20 {
		t.Errorf("%v after %d bytes", err, log.read)
	}
	if n, sum, err := hashExactly(strings.NewReader("12345"), 5); err != nil || n != 5 || len(sum) != 64 {
		t.Errorf("%d, %q, %v", n, sum, err)
	}
	if _, _, err := hashExactly(strings.NewReader("123"), 5); !errors.Is(err, errChanged) {
		t.Errorf("a file that got shorter: %v", err)
	}
}
