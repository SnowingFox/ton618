package cloudsync

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// The part of a GitReturn that writes, and how it is undone.

// stageFiles writes the new files beside the index, so a full disk shows before anything changes.
func (w *gitReturn) stageFiles() error {
	list, shas, at := strings.Builder{}, []string{}, []int{}
	for i, c := range w.changes {
		if c.before.sha != "" {
			fmt.Fprintf(&list, "old/%d\t%s\n", i, c.path)
		}
		if c.after.sha != "" {
			shas, at = append(shas, c.after.sha), append(at, i)
		}
	}
	if err := os.WriteFile(filepath.Join(w.stage, beforeList), []byte(list.String()), 0o600); err != nil {
		return err
	}
	err := w.g.blobs(shas, func(n int, content io.Reader) error {
		c, file := w.changes[at[n]], w.kept("new", at[n])
		mode := fs.FileMode(0o666)
		if c.after.exec {
			mode = 0o777
		}
		f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		if _, err = io.Copy(f, content); err != nil {
			return errors.Join(err, f.Close())
		}
		if st, serr := os.Lstat(w.at(c.path)); serr == nil && c.before.sha != "" { // it keeps who may read and write it
			mode = st.Mode().Perm() &^ 0o111
			if c.after.exec {
				mode |= mode & 0o444 >> 2
			}
			err = f.Chmod(mode)
		}
		if err = errors.Join(err, f.Close()); err == nil && !w.is(file, c.after) {
			err = errors.New("a new file isn't complete")
		}
		return err
	})
	if err != nil {
		return err
	}
	probe := filepath.Join(w.stage, beforeList)
	if err := os.Link(probe, probe+".link"); err != nil {
		return stays("its disk has no links")
	}
	return os.Remove(probe + ".link")
}

// write changes the folder, then the index and the branch.
func (w *gitReturn) write() error {
	for i, c := range w.changes {
		if c.before.sha == "" {
			continue
		}
		if err := w.step("move", c.path); err != nil {
			return err
		}
		if err := os.Rename(w.at(c.path), w.kept("old", i)); err != nil {
			return err
		}
		c.moved = true
		if !w.is(w.kept("old", i), c.before) { // written to since it was looked at
			return stays("a file changed meanwhile")
		}
	}
	for i, c := range w.changes {
		if c.after.sha == "" {
			continue
		}
		if err := w.step("place", c.path); err != nil {
			return err
		}
		if err := w.makeRoom(c.path); err != nil {
			return err
		}
		if err := os.Link(w.kept("new", i), w.at(c.path)); err != nil {
			return err
		}
		c.placed = true
	}
	for _, c := range w.changes {
		if c.after.sha == "" {
			for d := filepath.Dir(w.at(c.path)); d != w.dir && w.dropEmpty(d); d = filepath.Dir(d) {
			}
		}
	}
	if err := w.still("check"); err != nil {
		return err
	}
	next := filepath.Join(w.stage, "index")
	g := w.with(next)
	if _, err := g.cmd("read-tree", w.work+"^"); err != nil {
		return err
	}
	_, _ = g.cmd("update-index", "-q", "--refresh") // it says no when files aren't staged
	if err := copyTo(next, w.index+".lock"); err != nil {
		return err
	}
	if err := w.still("branch"); err != nil {
		return err
	}
	if _, err := w.g.cmd("update-ref", "-m", "ton618: work came back from the cloud", "HEAD", w.next, w.head); err != nil {
		return err
	}
	w.refd = true
	if err := w.still("index"); err != nil {
		return err
	}
	if err := os.Rename(w.index+".lock", w.index); err != nil {
		return err
	}
	w.locked = false
	return nil
}

// still: nobody has written to any of the files since. A program can have one open, and writes to it wherever it was moved.
func (w *gitReturn) still(step string) error {
	if err := w.step(step, ""); err != nil {
		return err
	}
	if w.written() != "" {
		return stays("a file changed meanwhile")
	}
	return nil
}

// written names a file that somebody has written to since it was moved or placed, and where that version is ("" = none).
func (w *gitReturn) written() string {
	for i, c := range w.changes {
		if old := w.kept("old", i); c.moved && !w.is(old, c.before) {
			return fmt.Sprintf("%s was changed there meanwhile, and that version is %s", c.path, old)
		}
		if c.after.sha != "" && !w.is(w.at(c.path), c.after) || c.after.sha == "" && !noFile(w.at(c.path)) {
			return c.path + " was changed there meanwhile"
		}
	}
	return ""
}

// makeRoom makes the folders above p, and takes away an empty one that is in its place.
func (w *gitReturn) makeRoom(p string) error {
	if st, err := os.Lstat(w.at(p)); err == nil && st.IsDir() {
		var dirs []string
		if err := filepath.WalkDir(w.at(p), func(d string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				err = stays("a file is in the way")
			}
			dirs = append(dirs, d)
			return err
		}); err != nil {
			return err
		}
		for _, d := range slices.Backward(dirs) {
			if !w.dropEmpty(d) {
				return stays("a file is in the way")
			}
		}
	}
	var above []string
	for d := filepath.Dir(w.at(p)); d != w.dir; d = filepath.Dir(d) {
		above = append(above, d)
	}
	for _, d := range slices.Backward(above) {
		if err := os.Mkdir(d, 0o777); err == nil {
			w.made = append(w.made, d)
		} else if st, serr := os.Lstat(d); serr != nil || !st.IsDir() {
			return errors.Join(err, serr)
		}
	}
	return nil
}

func (w *gitReturn) dropEmpty(d string) bool {
	st, err := os.Lstat(d)
	if err != nil || !st.IsDir() || syscall.Rmdir(d) != nil { // os.Remove would also delete a file that has come there
		return false
	}
	if i := slices.Index(w.made, d); i >= 0 {
		w.made = slices.Delete(w.made, i, i+1)
	} else {
		w.emptied = append(w.emptied, madeDir{d, st.Mode().Perm()})
	}
	return true
}

// undo puts everything back as it was, and returns how many files it couldn't. It deletes no file: somebody can have written to it
// or put their own in its place.
func (w *gitReturn) undo() (lost int) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.g.ctx), undoTime)
	defer cancel()
	w.g.ctx = ctx
	if w.refd {
		if _, err := w.g.cmd("update-ref", "-m", "ton618: undone", "HEAD", w.head, w.next); err != nil {
			lost++
		}
	}
	for i, c := range w.changes {
		if c.placed {
			c.lost = !w.takeBack(i, c)
		}
	}
	for _, d := range slices.Backward(w.made) {
		_ = syscall.Rmdir(d)
	}
	for _, d := range slices.Backward(w.emptied) {
		if os.Mkdir(d.path, d.mode) == nil {
			_ = os.Chmod(d.path, d.mode)
		}
	}
	for i, c := range w.changes {
		if c.moved && (os.Link(w.kept("old", i), w.at(c.path)) != nil || !sameFile(w.at(c.path), w.kept("old", i))) {
			c.lost = true
		}
		if c.placed && !w.is(w.kept("new", i), c.after) {
			c.lost = true
		}
		if c.lost {
			lost++
		}
	}
	return lost
}

// takeBack moves a new file out of the folder. What isn't ours any more stays there.
func (w *gitReturn) takeBack(i int, c *gitChange) bool {
	at, ours := w.at(c.path), w.kept("new", i)
	if !sameFile(at, ours) || !w.is(at, c.after) {
		return false
	}
	out := w.kept("undone", i)
	if err := os.Rename(at, out); err != nil {
		return false
	}
	if !sameFile(out, ours) { // somebody saved their own just now
		_ = os.Link(out, at)
		return false
	}
	return true
}

// is reports that file has exactly this content, and may be run or not.
func (w *gitReturn) is(file string, want gitFile) bool {
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || (st.Mode()&0o100 != 0) != want.exec {
		return false
	}
	return hasContent(file, st.Size(), want.sha)
}

// hasContent: sha is Git's own name of the content.
func hasContent(file string, size int64, sha string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	var h hash.Hash = sha1.New()
	if len(sha) == 64 {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", size)
	n, err := io.Copy(h, f)
	return err == nil && n == size && hex.EncodeToString(h.Sum(nil)) == sha
}

func sameFile(a, b string) bool {
	x, err := os.Lstat(a)
	y, yerr := os.Lstat(b)
	return err == nil && yerr == nil && os.SameFile(x, y)
}

// noFile: nothing is there, or a folder that has taken the place of the file.
func noFile(file string) bool {
	st, err := os.Lstat(file)
	return missing(err) || err == nil && st.IsDir()
}

// missing: there is no such file. Its folder can be a file now.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func nearestDir(d string) string {
	for {
		if st, err := os.Lstat(d); err == nil && st.IsDir() || filepath.Dir(d) == d {
			return d
		}
		d = filepath.Dir(d)
	}
}

func copyTo(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o600)
}

// blobs reads the contents of these files from Git, one after the other.
func (g git) blobs(shas []string, each func(i int, content io.Reader) error) error {
	if len(shas) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(g.ctx)
	defer cancel()
	g.ctx = ctx
	cmd := g.command("cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(shas, "\n") + "\n")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	read := func() error {
		r := bufio.NewReader(out)
		for i, sha := range shas {
			line, err := r.ReadString('\n')
			f := strings.Fields(line)
			if err != nil || len(f) != 3 || f[0] != sha || f[1] != "blob" {
				return fmt.Errorf("read a file from Git: %w", errors.Join(err, errors.New("no such file")))
			}
			size, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil {
				return err
			}
			content := io.LimitReader(r, size)
			if err := each(i, content); err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, content); err != nil {
				return err
			}
			if _, err := r.Discard(1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := read(); err != nil {
		cancel()
		_ = cmd.Wait()
		return err
	}
	return cmd.Wait()
}
