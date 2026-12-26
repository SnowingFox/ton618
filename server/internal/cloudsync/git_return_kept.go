package cloudsync

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What a GitReturn leaves in .git/ton618-return-…: the files it took out of the folder. A program that had one open goes on
// writing to it, and nobody can see when it stops. So they stay for a while, and one that was written to stays for good.

const (
	keepReturned = 7 * 24 * time.Hour
	stagePrefix  = "ton618-return-"
	// keptList is in a stage that may go after its time, and names each file in it with its content. Without the list it stays:
	// the return had no certain end, and the only copy of a file can be there.
	keptList = "kept.txt"
	// beforeList is for the person: which file is which.
	beforeList = "files-from-before.txt"
)

// keep leaves only one kind of files in the stage, "old" after a return and "new" after one that was undone, when all the others
// are in the folder. It returns the stage, or "" when there was nothing to keep.
func (w *gitReturn) keep(kind string) string {
	if w.stage == "" {
		return ""
	}
	var list strings.Builder
	for i, c := range w.changes {
		if kind == "old" && c.moved {
			fmt.Fprintf(&list, "old/%d\t%s\t%q\n", i, c.before.sha, c.path)
		}
		if kind == "new" && c.placed {
			fmt.Fprintf(&list, "new/%d\t%s\t%q\n", i, c.after.sha, c.path)
		}
	}
	if list.Len() == 0 {
		_ = os.RemoveAll(w.stage)
		return ""
	}
	for _, name := range []string{"old", "new", "undone", "index", "index-before", beforeList} {
		if name != kind && (name != beforeList || kind == "new") {
			_ = os.RemoveAll(filepath.Join(w.stage, name))
		}
	}
	_ = os.WriteFile(filepath.Join(w.stage, keptList), []byte(list.String()), 0o600)
	return w.stage
}

// unlock takes away the lock, or nobody could use Git there, and the names of the two bundles.
func (w *gitReturn) unlock() {
	if w.locked {
		_ = os.Remove(w.index + ".lock")
	}
	if w.stage == "" {
		return
	}
	g, cancel := w.g, context.CancelFunc(nil) // its time can be over
	g.ctx, cancel = context.WithTimeout(context.WithoutCancel(w.g.ctx), 10*time.Second)
	defer cancel()
	for _, name := range []string{"left", "work"} {
		_, _ = g.cmd("update-ref", "-d", w.ref+"/"+name)
	}
}

// sweepKept deletes what returns kept in gitDir, after its time and when nobody has written to any of it.
func sweepKept(gitDir string) {
	entries, _ := os.ReadDir(gitDir)
	for _, e := range entries {
		if stage := filepath.Join(gitDir, e.Name()); e.IsDir() && strings.HasPrefix(e.Name(), stagePrefix) && mayGo(stage) {
			_ = os.RemoveAll(stage)
		}
	}
}

func mayGo(stage string) bool {
	st, err := os.Lstat(filepath.Join(stage, keptList))
	if err != nil || time.Since(st.ModTime()) < keepReturned {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(stage, keptList))
	if err != nil {
		return false
	}
	has := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.SplitN(line, "\t", 3); len(f) == 3 {
			has[f[0]] = f[1]
		}
	}
	return filepath.WalkDir(stage, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(stage, p)
		if err != nil {
			return err
		}
		if name = filepath.ToSlash(name); name == keptList || name == beforeList {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || !hasContent(p, st.Size(), has[name]) {
			return fmt.Errorf("%s isn't as it was", name)
		}
		return nil
	}) == nil
}
