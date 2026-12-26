package cloudsync

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const late = "one more line from the editor\n"

// opened is a file that a program has open. It goes on writing to it wherever the file was moved.
func opened(t *testing.T, file string) *os.File {
	t.Helper()
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func write(t *testing.T, f *os.File) {
	t.Helper()
	if _, err := f.WriteString(late); err != nil {
		t.Fatal(err)
	}
}

// with lists the files that have the late line, from the folder.
func (w *roundTrip) with() (files []string) {
	w.t.Helper()
	if err := filepath.WalkDir(w.repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		if raw, err := os.ReadFile(p); err != nil || !strings.HasSuffix(string(raw), late) {
			return err
		}
		p, err = filepath.Rel(w.repo, p)
		files = append(files, p)
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return files
}

// A program has a file open and writes to it while the work comes back. Until the index is in place everything is undone, and
// the line is in the folder. After that the thread names the file that has it.
func TestALateWriteIsNeverLost(t *testing.T) {
	trip := newRoundTrip(t)
	for _, file := range []string{"draft.txt", "gone.txt"} { // one is replaced, one is deleted
		for _, at := range []string{"check", "branch", "index", "end"} {
			for _, fails := range []bool{false, true} {
				if at == "end" && fails {
					continue // nothing can fail there
				}
				name := file + " " + at
				if fails {
					name += " fails"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					w := trip.again(t)
					f := opened(t, filepath.Join(w.repo, file))
					w.step = func(step, _ string) error {
						if step != at {
							return nil
						}
						write(t, f)
						if fails {
							return errors.New("the disk is full")
						}
						return nil
					}
					got, has := w.back(), w.with()
					if at != "end" {
						if got.Stayed == "" || got.Unsure != "" || !slices.Equal(has, []string{file}) {
							t.Errorf("%+v, the line is in %q", got, has)
						}
						w.nothingLeft()
						return
					}
					if got.Stayed != "" || len(has) != 1 || !strings.Contains(got.Unsure, file) || !strings.Contains(got.Unsure, has[0]) {
						t.Errorf("%+v, the line is in %q", got, has)
					}
				})
			}
		}
	}
}

// The return is over, and the program writes only now. Nobody can see that in time, so the file it has open is still there.
func TestAWriteAfterTheReturn(t *testing.T) {
	trip := newRoundTrip(t)
	t.Run("to a file that was replaced", func(t *testing.T) {
		w := trip.again(t)
		draft, gone := opened(t, filepath.Join(w.repo, "draft.txt")), opened(t, filepath.Join(w.repo, "gone.txt"))
		got := w.back()
		w.wantBack(got)
		write(t, draft)
		write(t, gone)
		has := w.with()
		if len(has) != 2 {
			t.Fatalf("the lines are in %q", has)
		}
		for _, f := range has {
			if !strings.HasPrefix(filepath.Join(w.repo, f), got.Kept+string(filepath.Separator)) || !strings.Contains(read(t, got.Kept, beforeList), "old/"+filepath.Base(f)+"\t") {
				t.Errorf("%s isn't where the thread says: %s", f, got.Kept)
			}
		}
	})
	t.Run("to a new file that was taken away again", func(t *testing.T) {
		w := trip.again(t)
		var f *os.File
		w.step = func(step, _ string) error {
			if step == "index" {
				f = opened(t, filepath.Join(w.repo, "cloud/deep/made.txt"))
				return errors.New("the disk is full")
			}
			return nil
		}
		got := w.back()
		if got.Stayed == "" || got.Unsure != "" || got.Kept == "" {
			t.Fatalf("%+v", got)
		}
		write(t, f)
		if has := w.with(); len(has) != 1 || !strings.HasPrefix(filepath.Join(w.repo, has[0]), got.Kept+string(filepath.Separator)) || !strings.Contains(read(t, got.Kept, newList), "cloud/deep/made.txt") {
			t.Errorf("the line is in %q, and the thread says %+v", has, got)
		}
		w.nothingLeft()
	})
}

// Somebody puts a file where the return had made a folder. An undo takes away folders only.
func TestAnUndoDeletesNoFileOfTheirs(t *testing.T) {
	w := newRoundTrip(t)
	dir := filepath.Join(w.repo, "cloud", "deep")
	w.step = func(step, _ string) error {
		if step == "check" {
			if err := os.Rename(dir, dir+"-aside"); err != nil {
				t.Fatal(err)
			}
			put(t, w.repo, "cloud/deep", "theirs\n")
		}
		return nil
	}
	if got := w.back(); got.Unsure == "" { // the new file is in the folder they moved
		t.Errorf("%+v", got)
	}
	if got := read(t, w.repo, "cloud/deep"); got != "theirs\n" {
		t.Errorf("their file has %q", got)
	}
	if got := read(t, w.repo, "draft.txt"); got != "never committed\n" {
		t.Errorf("the draft has %q", got)
	}
}

// Nothing deletes what was kept, however old it is: a program can write to it while somebody looks whether it did (TH-2784's
// review). A later return leaves it alone.
func TestKeptFilesStayForGood(t *testing.T) {
	w := newRoundTrip(t)
	draft := opened(t, filepath.Join(w.repo, "draft.txt"))
	first := w.back()
	w.wantBack(first)
	if err := filepath.WalkDir(first.Kept, func(p string, _ fs.DirEntry, err error) error {
		old := time.Now().AddDate(-1, 0, 0)
		return errors.Join(err, os.Chtimes(p, old, old))
	}); err != nil {
		t.Fatal(err)
	}
	if later := w.back(); later.Stayed == "" || later.Kept != "" { // the folder has the work of the first one now
		t.Fatalf("%+v", later)
	}
	write(t, draft)
	if got := w.with(); len(got) != 1 || !strings.HasPrefix(filepath.Join(w.repo, got[0]), first.Kept+string(filepath.Separator)) {
		t.Errorf("the line is in %q", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(read(t, first.Kept, beforeList)), "\n") {
		at, name, _ := strings.Cut(line, "\t")
		if _, err := os.Lstat(filepath.Join(first.Kept, at)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.nothingLeft()
}
