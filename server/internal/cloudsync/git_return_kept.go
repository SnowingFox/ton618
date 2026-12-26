package cloudsync

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What a GitReturn leaves in .git/ton618-return-…: the files it took out of the folder. A program that had one open goes on
// writing to it, and nobody can see when it stops. Between any last look and a delete it can write once more, so ton618 never
// deletes them. The thread says where they are, and the person deletes the folder.

const (
	stagePrefix = "ton618-return-"
	// Which file is which, for the person: the ones from before, or after an undo the new ones.
	beforeList = "files-from-before.txt"
	newList    = "new-files.txt"
)

// keep leaves only one kind of files in the stage, "old" after a return and "new" after one that was undone, when all the others
// are in the folder. It returns the stage, or "" when there was nothing to keep.
func (w *gitReturn) keep(kind string) string {
	if w.stage == "" {
		return ""
	}
	var list strings.Builder
	for i, c := range w.changes {
		if kind == "old" && c.moved || kind == "new" && c.placed {
			fmt.Fprintf(&list, "%s/%d\t%s\n", kind, i, c.path)
		}
	}
	if list.Len() == 0 {
		_ = os.RemoveAll(w.stage)
		return ""
	}
	drop := []string{"new", "undone", "index", "index-before"}
	if kind == "new" {
		drop = []string{"old", "undone", "index", "index-before", beforeList}
		_ = os.WriteFile(filepath.Join(w.stage, newList), []byte(list.String()), 0o600)
	}
	for _, name := range drop {
		_ = os.RemoveAll(filepath.Join(w.stage, name))
	}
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
