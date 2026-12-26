package cloudsync

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// roundTrip is a person's folder and the sandbox its work went to, with both bundles.
type roundTrip struct {
	t             *testing.T
	repo, sandbox string
	left          string
	base          string
	step          func(step, path string) error
}

// again is a copy of the trip for one case. Making one starts a hundred programs, copying it one.
func (w *roundTrip) again(t *testing.T) *roundTrip {
	t.Helper()
	root := realTempDir(t)
	if out, err := exec.Command("cp", "-Rp", w.repo, w.sandbox, w.left, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	return &roundTrip{t: t, repo: filepath.Join(root, "web"), sandbox: filepath.Join(root, "sandbox"), left: filepath.Join(root, "left.bundle"), base: w.base}
}

func newRoundTrip(t *testing.T) *roundTrip {
	t.Helper()
	root := realTempDir(t)
	w := &roundTrip{t: t, repo: filepath.Join(root, "web"), sandbox: filepath.Join(root, "sandbox"), left: filepath.Join(root, "left.bundle")}
	remote := filepath.Join(root, "remote.git")
	run(t, root, "init", "-q", "--bare", "-b", "main", remote)
	run(t, root, "clone", "-q", remote, w.repo)
	for name, text := range map[string]string{"a.txt": "base\n", "gone.txt": "base\n", "dir/keep.txt": "base\n", "only/one.txt": "base\n", ".gitignore": "ignored/\n"} {
		put(t, w.repo, name, text)
	}
	run(t, w.repo, "add", ".")
	run(t, w.repo, "commit", "-qm", "base")
	run(t, w.repo, "push", "-q", "origin", "HEAD:main")
	run(t, w.repo, "fetch", "-q")
	run(t, w.repo, "switch", "-qc", "feature")
	put(t, w.repo, "b.txt", "commit\n")
	run(t, w.repo, "add", ".")
	run(t, w.repo, "commit", "-qm", "unpushed")
	put(t, w.repo, "staged.txt", "staged\n")
	run(t, w.repo, "add", "staged.txt")
	put(t, w.repo, "a.txt", "unstaged\n")
	put(t, w.repo, "draft.txt", "never committed\n")
	put(t, w.repo, "tool.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(w.repo, "tool.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, w.repo, "ignored/mine.txt", "mine\n")
	var s Summary
	if err := bundle(t.Context(), w.repo, w.left, Request{Kind: Git, Default: "main", Limits: Policy()}, &s); err != nil {
		t.Fatal(err)
	}
	w.base = s.Base
	run(t, root, "clone", "-q", remote, w.sandbox)
	run(t, w.sandbox, "switch", "-qc", "ton618/x")
	if err := overlay(t.Context(), w.sandbox, w.left, Request{Kind: Git, Branch: "ton618/x", Limits: Policy()}); err != nil {
		t.Fatal(err)
	}
	put(t, w.sandbox, "b.txt", "cloud commit\n")
	run(t, w.sandbox, "commit", "-qm", "in the cloud", "b.txt")
	put(t, w.sandbox, "staged.txt", "cloud staged\n")
	run(t, w.sandbox, "add", "staged.txt")
	put(t, w.sandbox, "a.txt", "cloud edit\n")
	put(t, w.sandbox, "draft.txt", "finished in the cloud\n")
	put(t, w.sandbox, "cloud/deep/made.txt", "made there\n")
	put(t, w.sandbox, "ünï cödé.txt", "made there\n")
	run(t, w.sandbox, "rm", "-q", "gone.txt", "only/one.txt")
	return w
}

// realTempDir has the name that Git gives it. On a Mac the usual one goes through a link.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// back is what the device does with the bundle of the sandbox.
func (w *roundTrip) back() Returned {
	w.t.Helper()
	file, s := filepath.Join(w.t.TempDir(), "work.bundle"), Summary{}
	if err := bundle(w.t.Context(), w.sandbox, file, Request{Kind: Git, Base: w.base, Branch: "ton618/x", Limits: Policy()}, &s); err != nil {
		w.t.Fatal(err)
	}
	if w.step == nil {
		return returnInto(w.t.Context(), w.repo, file, w.left, Request{Branch: "feature", Deleted: s.Deleted})
	}
	return returnSteps(w.t.Context(), w.repo, file, w.left, Request{Branch: "feature", Deleted: s.Deleted}, w.step)
}

// all is the folder as a person has it: branch, commit, what is staged, and each file with its rights and its place on the disk.
func (w *roundTrip) all() string {
	w.t.Helper()
	var b strings.Builder
	for _, args := range [][]string{{"rev-parse", "--abbrev-ref", "HEAD"}, {"rev-parse", "HEAD"}, {"ls-files", "--stage"}, {"ls-files", "-v"}, {"status", "--porcelain"}, {"for-each-ref"}} {
		b.WriteString(run(w.t, w.repo, args...) + "\n")
	}
	if err := filepath.WalkDir(w.repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			return fs.SkipDir
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		text := ""
		if st.Mode().IsRegular() {
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			text = string(raw)
		}
		fmt.Fprintf(&b, "%s %v %q\n", strings.TrimPrefix(p, w.repo), st.Mode(), text)
		return nil
	}); err != nil {
		w.t.Fatal(err)
	}
	return b.String()
}

// nothingLeft: no lock and no name of ours is in .git, and only files that were taken out of the folder, with their list.
func (w *roundTrip) nothingLeft() {
	w.t.Helper()
	for _, stage := range w.stages() {
		var names []string
		files, _ := os.ReadDir(stage)
		for _, f := range files {
			names = append(names, f.Name())
		}
		if !slices.Equal(names, []string{beforeList, "old"}) && !slices.Equal(names, []string{"new", newList}) {
			w.t.Errorf("left in %s: %q", stage, names)
		}
	}
	if refs := run(w.t, w.repo, "for-each-ref", "refs/ton618"); refs != "" {
		w.t.Errorf("left in .git: %s", refs)
	}
	if _, err := os.Lstat(filepath.Join(w.repo, ".git", "index.lock")); err == nil {
		w.t.Error("the lock is still there")
	}
}

func (w *roundTrip) stages() []string {
	dirs, _ := filepath.Glob(filepath.Join(w.repo, ".git", stagePrefix+"*"))
	return dirs
}

func (w *roundTrip) wantBack(got Returned) {
	w.t.Helper()
	if got.Stayed != "" || got.Unsure != "" || !slices.Equal(w.stages(), []string{got.Kept}) {
		w.t.Fatalf("%+v", got)
	}
	if run(w.t, w.repo, "symbolic-ref", "--short", "HEAD") != "feature" || run(w.t, w.repo, "rev-parse", "HEAD") != run(w.t, w.sandbox, "rev-parse", "HEAD") {
		w.t.Error("the commit of the cloud isn't on the branch")
	}
	for _, args := range [][]string{{"status", "--porcelain"}, {"ls-files", "--stage"}} {
		if a, b := run(w.t, w.repo, args...), run(w.t, w.sandbox, args...); a != b {
			w.t.Errorf("git %v on the device:\n%s\nin the sandbox:\n%s", args, a, b)
		}
	}
	for _, f := range []string{"a.txt", "b.txt", "staged.txt", "draft.txt", "cloud/deep/made.txt", "ünï cödé.txt", "dir/keep.txt"} {
		if a, b := read(w.t, w.repo, f), read(w.t, w.sandbox, f); a != b {
			w.t.Errorf("%s has %q, want %q", f, a, b)
		}
	}
	for _, f := range []string{"gone.txt", "only"} {
		if _, err := os.Lstat(filepath.Join(w.repo, f)); !errors.Is(err, fs.ErrNotExist) {
			w.t.Errorf("%s: %v", f, err)
		}
	}
	if read(w.t, w.repo, "ignored/mine.txt") != "mine\n" {
		w.t.Error("an ignored file of the person's changed")
	}
	w.nothingLeft()
}

func TestGitWorkGoesBackIntoItsFolder(t *testing.T) {
	w := newRoundTrip(t)
	if err := os.Chmod(filepath.Join(w.repo, "draft.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	put(t, w.repo, "mine.txt", "new since then\n") // in nobody's way
	put(t, w.sandbox, "mine.txt", "x")
	if err := os.Remove(filepath.Join(w.sandbox, "mine.txt")); err != nil {
		t.Fatal(err)
	}
	got := w.back()
	if err := os.Rename(filepath.Join(w.repo, "mine.txt"), filepath.Join(t.TempDir(), "mine.txt")); err != nil {
		t.Error("a file of the person's is gone")
	}
	w.wantBack(got)
	if st, err := os.Stat(filepath.Join(w.repo, "draft.txt")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("others can read a private file now: %v, %v", st.Mode(), err)
	}
	if st, err := os.Stat(filepath.Join(w.repo, "tool.sh")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("a program can't be run any more: %v", err)
	}
}

// Every reason to leave the folder alone. It is exactly as before then, down to the rights of its files.
func TestAFolderThatStays(t *testing.T) {
	trip := newRoundTrip(t)
	git := func(args ...string) func(w *roundTrip) { return func(w *roundTrip) { run(w.t, w.repo, args...) } }
	for name, c := range map[string]struct {
		change func(w *roundTrip)
		why    string
	}{
		"a file was edited":          {func(w *roundTrip) { put(w.t, w.repo, "a.txt", "mine\n") }, "a file changed"},
		"a draft was edited":         {func(w *roundTrip) { put(w.t, w.repo, "draft.txt", "mine\n") }, "a file changed"},
		"a file was removed":         {func(w *roundTrip) { _ = os.Remove(filepath.Join(w.repo, "a.txt")) }, "a file changed"},
		"a file became a link":       {func(w *roundTrip) { p := filepath.Join(w.repo, "a.txt"); _ = os.Remove(p); _ = os.Symlink("b.txt", p) }, "a file changed"},
		"a file can be run now":      {func(w *roundTrip) { _ = os.Chmod(filepath.Join(w.repo, "a.txt"), 0o755) }, "a file changed"},
		"something else is staged":   {git("add", "a.txt"), "staged"},
		"nothing is staged any more": {git("reset", "-q"), "staged"},
		"another commit":             {git("commit", "-qm", "mine"), "another commit"},
		"another branch":             {git("switch", "-qc", "other"), "another branch"},
		"no branch":                  {git("checkout", "-q", "--detach"), "another branch"},
		"a merge isn't finished":     {func(w *roundTrip) { put(w.t, w.repo, ".git/MERGE_HEAD", run(w.t, w.repo, "rev-parse", "HEAD")+"\n") }, "isn't finished"},
		"Git is busy":                {func(w *roundTrip) { put(w.t, w.repo, ".git/index.lock", "") }, "another Git command"},
		"a hidden local edit": {func(w *roundTrip) {
			git("update-index", "--skip-worktree", "dir/keep.txt")(w)
			put(w.t, w.repo, "dir/keep.txt", "mine\n")
		}, "not to look"},
		"a file is assumed unchanged": {git("update-index", "--assume-unchanged", "b.txt"), "not to look"},
		"Git ignores rights":          {git("config", "core.fileMode", "false"), "rights"},
		"Git changes line ends":       {func(w *roundTrip) { put(w.t, w.repo, ".git/info/attributes", "*.txt eol=crlf\n") }, "changes some of its files"},
		"Git filters a file":          {func(w *roundTrip) { put(w.t, w.repo, ".git/info/attributes", "a.txt filter=lfs\n") }, "changes some of its files"},
		"a file is where one comes":   {func(w *roundTrip) { put(w.t, w.repo, "cloud/deep/made.txt", "mine\n") }, "in the way"},
		"a folder is where one comes": {func(w *roundTrip) { put(w.t, w.repo, "cloud/deep/made.txt/mine", "mine\n") }, "in the way"},
		"a file is where a folder is": {func(w *roundTrip) { put(w.t, w.repo, "cloud", "mine\n") }, "in the way"},
		"a link is where a folder is": {func(w *roundTrip) { _ = os.Symlink("dir", filepath.Join(w.repo, "cloud")) }, "in the way"},
		"what left can't be read":     {func(w *roundTrip) { put(w.t, filepath.Dir(w.left), filepath.Base(w.left), "no bundle") }, "can't be read"},
		"the rules for files changed": {func(w *roundTrip) { put(w.t, w.sandbox, "dir/.gitattributes", "* text\n") }, "rules for its files"},
		"the commits were rewritten": {func(w *roundTrip) {
			run(w.t, w.sandbox, "commit", "-q", "--amend", "-m", "x")
			run(w.t, w.sandbox, "reset", "-q", "--soft", "HEAD~2")
			run(w.t, w.sandbox, "commit", "-qm", "squashed")
		}, "rewritten"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := trip.again(t)
			c.change(w)
			before := w.all()
			got := w.back()
			if got.Unsure != "" || !strings.Contains(got.Stayed, c.why) {
				t.Errorf("%+v, want %q", got, c.why)
			}
			if now := w.all(); now != before {
				t.Errorf("the folder changed.\nbefore:\n%s\nafter:\n%s", before, now)
			}
			if name == "Git is busy" {
				if err := os.Remove(filepath.Join(w.repo, ".git/index.lock")); err != nil {
					t.Error("somebody else's lock is gone")
				}
			}
			w.nothingLeft()
		})
	}
}

// A folder in it can be read and not written (TH-2784): whatever the cloud did there, nothing is touched, also not elsewhere.
func TestAFolderWithAPartThatCannotBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("everything can be written")
	}
	trip := newRoundTrip(t)
	for name, change := range map[string]func(w *roundTrip){
		"a new file":     func(w *roundTrip) { put(w.t, w.sandbox, "dir/new.txt", "x") },
		"an edited file": func(w *roundTrip) { put(w.t, w.sandbox, "dir/keep.txt", "x") },
		"a deleted file": func(w *roundTrip) { run(w.t, w.sandbox, "rm", "-q", "dir/keep.txt") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := trip.again(t)
			change(w)
			if err := os.Chmod(filepath.Join(w.repo, "dir"), 0o555); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(filepath.Join(w.repo, "dir"), 0o755)
			before := w.all()
			if got := w.back(); !strings.Contains(got.Stayed, "can't be written") {
				t.Errorf("%+v", got)
			}
			if now := w.all(); now != before {
				t.Errorf("the folder changed.\nbefore:\n%s\nafter:\n%s", before, now)
			}
			w.nothingLeft()
		})
	}
}

// Only what the sandbox says it deleted is deleted.
func TestAMissingFileIsNoDeletion(t *testing.T) {
	trip := newRoundTrip(t)
	for _, said := range [][]string{nil, {"gone.txt"}, {"gone.txt", "only"}, {"gone.txt", "only/one.txt.bak"}} {
		w := trip.again(t)
		file, before := filepath.Join(t.TempDir(), "work.bundle"), w.all()
		if err := bundle(t.Context(), w.sandbox, file, Request{Kind: Git, Base: w.base, Branch: "ton618/x", Limits: Policy()}, &Summary{}); err != nil {
			t.Fatal(err)
		}
		got := returnInto(t.Context(), w.repo, file, w.left, Request{Branch: "feature", Deleted: said})
		if !strings.Contains(got.Stayed, "didn't say") || w.all() != before {
			t.Errorf("said %v: %+v", said, got)
		}
	}
}

// It fails at each single step, after all the ones before it. Each time everything goes back: the same files, not copies.
func TestAReturnThatFailsIsUndone(t *testing.T) {
	var steps []string
	trip := newRoundTrip(t)
	w := trip.again(t)
	w.step = func(step, path string) error { steps = append(steps, step+" "+path); return nil }
	w.wantBack(w.back())
	if steps[len(steps)-1] != "end " { // then it is done, and nothing can fail any more
		t.Fatalf("the last step: %q", steps)
	}
	steps = steps[:len(steps)-1]
	if len(steps) < 14 || !slices.Contains(steps, "move draft.txt") || !slices.Contains(steps, "place cloud/deep/made.txt") || !slices.Contains(steps, "index ") {
		t.Fatalf("the steps: %q", steps)
	}
	for _, fails := range steps {
		t.Run(fails, func(t *testing.T) {
			t.Parallel()
			w := trip.again(t)
			draft, err := os.Lstat(filepath.Join(w.repo, "draft.txt"))
			if err != nil {
				t.Fatal(err)
			}
			before := w.all()
			w.step = func(step, path string) error {
				if step+" "+path == fails {
					return errors.New("the disk is full")
				}
				return nil
			}
			if got := w.back(); got.Stayed == "" || got.Unsure != "" {
				t.Errorf("%+v", got)
			}
			if now := w.all(); now != before {
				t.Errorf("the folder changed.\nbefore:\n%s\nafter:\n%s", before, now)
			}
			if now, err := os.Lstat(filepath.Join(w.repo, "draft.txt")); err != nil || !os.SameFile(draft, now) || !now.ModTime().Equal(draft.ModTime()) {
				t.Errorf("the draft is another file now: %v", err)
			}
			w.nothingLeft()
		})
	}
}

// Somebody works in the folder during the return. What they write is never lost, and never written over.
func TestSomebodyWritesDuringTheReturn(t *testing.T) {
	t.Run("into a file that was moved away", func(t *testing.T) {
		w := newRoundTrip(t)
		f, err := os.OpenFile(filepath.Join(w.repo, "draft.txt"), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		w.step = func(step, _ string) error {
			if step == "check" {
				_, err := f.WriteString("and one more line\n") // an editor that has it open
				return err
			}
			return nil
		}
		if got := w.back(); !strings.Contains(got.Stayed, "a file changed") {
			t.Errorf("%+v", got)
		}
		if got := read(t, w.repo, "draft.txt"); got != "never committed\nand one more line\n" {
			t.Errorf("the draft has %q", got)
		}
		w.nothingLeft()
	})
	t.Run("a file where one was moved away", func(t *testing.T) {
		w := newRoundTrip(t)
		w.step = func(step, path string) error {
			if step == "place" && path == "draft.txt" {
				put(t, w.repo, "draft.txt", "saved by an editor\n")
			}
			return nil
		}
		got := w.back()
		if got.Unsure == "" {
			t.Fatalf("%+v", got)
		}
		if now := read(t, w.repo, "draft.txt"); now != "saved by an editor\n" {
			t.Errorf("their file has %q", now)
		}
		// The one from before is where the message says, and the list there names it.
		dirs, _ := filepath.Glob(filepath.Join(w.repo, ".git", "ton618-return-*"))
		if len(dirs) != 1 || !strings.Contains(got.Unsure, dirs[0]) {
			t.Fatalf("%v in %q", dirs, got.Unsure)
		}
		run(t, w.repo, "add", "b.txt") // Git can be used again
		for _, line := range strings.Split(read(t, dirs[0], "files-from-before.txt"), "\n") {
			if at, name, _ := strings.Cut(line, "\t"); name == "draft.txt" {
				if old := read(t, dirs[0], at); old != "never committed\n" {
					t.Errorf("the draft from before has %q", old)
				}
				return
			}
		}
		t.Error("nothing says where the draft is")
	})
	t.Run("into a new file", func(t *testing.T) {
		w := newRoundTrip(t)
		w.step = func(step, _ string) error {
			if step == "check" {
				put(t, w.repo, "cloud/deep/made.txt", "edited at once\n")
			}
			return nil
		}
		if got := w.back(); got.Unsure == "" || read(t, w.repo, "cloud/deep/made.txt") != "edited at once\n" {
			t.Errorf("%+v", got)
		}
		if got := read(t, w.repo, "draft.txt"); got != "never committed\n" {
			t.Errorf("the draft has %q", got)
		}
	})
}

// A file takes the place of a folder, and a folder that of a file.
func TestFilesAndFoldersChangePlaces(t *testing.T) {
	w := newRoundTrip(t)
	run(t, w.sandbox, "rm", "-q", "dir/keep.txt", "a.txt", "-f")
	put(t, w.sandbox, "dir", "a file now\n")
	put(t, w.sandbox, "a.txt/inside.txt", "a folder now\n")
	if got := w.back(); got.Stayed+got.Unsure != "" || read(t, w.repo, "dir") != "a file now\n" || read(t, w.repo, "a.txt/inside.txt") != "a folder now\n" {
		t.Errorf("%+v", got)
	}
	w.nothingLeft()
	w = newRoundTrip(t)
	run(t, w.sandbox, "rm", "-q", "dir/keep.txt")
	put(t, w.sandbox, "dir", "a file now\n")
	put(t, w.repo, "dir/ignored/mine.txt", "mine\n") // git status doesn't show it
	before := w.all()
	if got := w.back(); got.Stayed == "" || w.all() != before {
		t.Errorf("a folder with an ignored file: %+v", got)
	}
}

// A sandbox can't be told to do it, and a device answers after its time, however long the caller waits.
func TestWhoMayAskForAReturn(t *testing.T) {
	ep := &Endpoint{}
	dir := t.TempDir()
	for _, c := range []struct {
		q       Request
		sandbox bool
	}{{Request{Action: "receive", Kind: GitReturn, Dir: dir}, true}, {Request{Action: "pack", Kind: GitReturn, Dir: dir}, true}, {Request{Action: "pack", Kind: GitReturn, Dir: dir}, false}} {
		if _, err := ep.Handle(t.Context(), c.q, c.sandbox); err == nil {
			t.Errorf("%+v was taken", c)
		}
	}
	if returnTime+undoTime+20*time.Second >= 2*time.Minute {
		t.Error("a device has two minutes for a request")
	}
}
