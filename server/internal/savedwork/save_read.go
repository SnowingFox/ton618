package savedwork

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var errBadSave = errors.New("the save can't be read")

// saveReader reads the parts of a save, which have one fixed order.
type saveReader struct {
	t    *tar.Reader
	head *tar.Header // of the next part, when somebody has looked at it
	left int64
}

func (r *saveReader) next() (*tar.Header, error) {
	if r.head == nil {
		h, err := r.t.Next()
		if err != nil {
			return nil, err
		}
		r.head = h
	}
	return r.head, nil
}

// take goes to the part with this name, which has to be the next one, and returns its size. Its content is read from r.t.
func (r *saveReader) take(name string) (int64, error) {
	h, err := r.next()
	if err != nil || h.Name != name || h.Typeflag != tar.TypeReg || h.Size < 0 {
		return 0, errBadSave
	}
	if r.left -= h.Size; r.left < 0 {
		return 0, ErrSaveTooLarge
	}
	r.head = nil
	return h.Size, nil
}

// ReadSave brings a save back into dir, an empty folder. It needs no network. Whoever controls a sandbox controls its save,
// so only the manifest says what is written where, and only after a check.
func ReadSave(ctx context.Context, in io.Reader, dir string, limit Limits) (Manifest, error) {
	var m Manifest
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return m, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return m, err
	}
	defer root.Close()
	z, err := gzip.NewReader(in)
	if err != nil {
		return m, errBadSave
	}
	r := &saveReader{t: tar.NewReader(z), left: maxListBytes}
	if _, err := r.take("manifest.json"); err != nil {
		return m, err
	}
	if err := json.NewDecoder(r.t).Decode(&m); err != nil || m.Inventory.Version != inventoryVersion || !m.Inventory.wellFormed() {
		return Manifest{}, errBadSave
	}
	r.left = limit.Bytes
	for _, e := range m.Inventory.Files.Entries {
		if e.Kind == KindFolder {
			if err := root.Mkdir(filepath.FromSlash(e.Path), 0o700); err != nil {
				return m, err
			}
		}
	}
	for _, e := range m.files() {
		if ctx.Err() != nil {
			return m, ctx.Err()
		}
		if err := r.file(root, e, limit); err != nil {
			return m, err
		}
	}
	for i, c := range m.clones() {
		if err := r.clone(ctx, dir, i, c); err != nil {
			return m, err
		}
	}
	if _, err := r.next(); err != io.EOF {
		return m, errBadSave
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(z, 1<<20)); err != nil || n == 1<<20 { // the end of gzip has a checksum
		return m, errBadSave
	}
	// Links and the rights of folders come last: before that they could get in the way.
	for _, e := range slices.Backward(m.Inventory.Files.Entries) {
		switch e.Kind {
		case KindLink:
			err = root.Symlink(e.Target, filepath.FromSlash(e.Path))
		case KindFolder:
			err = root.Chmod(filepath.FromSlash(e.Path), os.FileMode(e.Mode))
		}
		if err != nil {
			return m, err
		}
	}
	return m, nil
}

func (r *saveReader) file(root *os.Root, e Entry, limit Limits) error {
	if n, err := r.take("files/" + e.Path); err != nil {
		return err
	} else if n != e.Size || n > limit.FileBytes {
		return errBadSave
	}
	f, err := root.OpenFile(filepath.FromSlash(e.Path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), r.t)
	if err = errors.Join(err, f.Chmod(os.FileMode(e.Mode)), f.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
		return errBadSave
	}
	return nil
}

// packReader puts the parts of a pack together.
type packReader struct {
	r       *saveReader
	name    string
	n       int
	inPart  bool
	problem error
}

func (p *packReader) Read(b []byte) (int, error) {
	for {
		if p.inPart {
			n, err := p.r.t.Read(b)
			if err == io.EOF {
				p.inPart, err = false, nil
			}
			if n > 0 || err != nil {
				return n, err
			}
			continue
		}
		name := fmt.Sprintf("%s/%d", p.name, p.n)
		if h, err := p.r.next(); err != nil || h.Name != name {
			return 0, io.EOF
		}
		if _, p.problem = p.r.take(name); p.problem != nil {
			return 0, p.problem
		}
		p.inPart, p.n = true, p.n+1
	}
}

// packEnd looks whether a pack ends where it says: its last bytes are the hash of all others. Git doesn't mind what comes
// after a pack, so without this a save could hold bytes that nobody has looked at.
type packEnd struct {
	h    hash.Hash
	last []byte
}

func newPackEnd(format string) *packEnd {
	if format == "sha256" {
		return &packEnd{h: sha256.New()}
	}
	return &packEnd{h: sha1.New()}
}

func (p *packEnd) Write(b []byte) (int, error) {
	p.last = append(p.last, b...)
	if n := len(p.last) - p.h.Size(); n > 0 {
		p.h.Write(p.last[:n])
		p.last = append(p.last[:0], p.last[n:]...)
	}
	return len(b), nil
}

func (p *packEnd) whole() bool { return bytes.Equal(p.last, p.h.Sum(nil)) }

// clone makes the repository c again: its objects, its names, its stashes and all its checkouts.
func (r *saveReader) clone(ctx context.Context, dir string, i int, c Clone) error {
	at := filepath.Join(dir, c.Path)
	if err := gitWrite(ctx, at, nil, "init", "-q", "--template=", "--object-format="+c.Format, "-b", "main", "."); err != nil {
		return err
	}
	p := &packReader{r: r, name: fmt.Sprintf("git/%d/pack", i)}
	end := newPackEnd(c.Format)
	pack := bufio.NewReader(io.TeeReader(p, end))
	head, _ := pack.Peek(12) // "PACK", the version, the number of objects
	if p.problem != nil {
		return p.problem
	}
	if len(head) < 12 {
		return errBadSave
	}
	if binary.BigEndian.Uint32(head[8:]) > 0 {
		if err := gitWrite(ctx, at, pack, "index-pack", "--stdin"); err != nil || p.problem != nil {
			return errors.Join(p.problem, err)
		}
	}
	if _, err := io.Copy(io.Discard, pack); err != nil {
		return err
	}
	if !end.whole() {
		return errBadSave
	}
	if err := withoutThem(ctx, at, c.LeftOut); err != nil {
		return err
	}
	var names strings.Builder
	for _, ref := range c.Refs {
		if ref.Target == "" && ref.Name != "refs/stash" {
			names.WriteString("create " + ref.Name + "\x00" + ref.Object + "\x00")
		}
	}
	if err := gitWrite(ctx, at, strings.NewReader(names.String()), "update-ref", "--stdin", "-z"); err != nil {
		return err
	}
	for _, ref := range c.Refs {
		if ref.Target != "" {
			if err := gitWrite(ctx, at, nil, "symbolic-ref", ref.Name, ref.Target); err != nil {
				return err
			}
		}
	}
	for _, s := range slices.Backward(c.Stashes) { // the list of the stashes is the log of this name
		if err := gitWrite(ctx, at, nil, "update-ref", "--create-reflog", "-m", s.Message, "refs/stash", s.Object); err != nil {
			return err
		}
	}
	for j, w := range c.Worktrees {
		if err := r.worktree(ctx, dir, i, j, c, w); err != nil {
			return err
		}
	}
	return writeLogged(filepath.Join(at, ".git", "logs", "HEAD"), c.Logged)
}

// withoutThem looks that none of these objects came with a save. Whether they are all that is secret, CheckSave finds out.
func withoutThem(ctx context.Context, dir string, leftOut []string) error {
	if len(leftOut) == 0 {
		return nil
	}
	kinds, err := gitBatch(ctx, gitAt{dir: dir}, strings.Join(leftOut, "\n"), "--batch-check=%(objecttype)")
	if err != nil || strings.Count(string(kinds), " missing\n") != len(leftOut) {
		return errors.Join(errBadSave, err)
	}
	return nil
}

// writeLogged puts commits that only a log names before what is in the log of HEAD, so git reflog shows them, and the next
// save has them too. Git keeps such an entry for 30 days, counted from now.
func writeLogged(file string, commits []string) error {
	if len(commits) == 0 {
		return nil
	}
	had, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var b strings.Builder
	last := strings.Repeat("0", len(commits[0]))
	for _, c := range commits {
		fmt.Fprintf(&b, "%s %s ton618 <noreply@ton618.dev> %d +0000\trestored: only a log had this commit\n", last, c, time.Now().Unix())
		last = c
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append([]byte(b.String()), had...), 0o644)
}

func (r *saveReader) worktree(ctx context.Context, dir string, i, j int, c Clone, w Worktree) error {
	own := filepath.Join(dir, c.Path, ".git")
	if w.Path != c.Path {
		own = filepath.Join(own, "worktrees", fmt.Sprintf("w%d", j))
		if err := os.MkdirAll(own, 0o755); err != nil {
			return err
		}
		link := filepath.Join(dir, w.Path, ".git")
		head := w.Head
		if w.Branch != "" {
			head = "ref: " + w.Branch
		}
		for file, text := range map[string]string{filepath.Join(own, "commondir"): "../..", filepath.Join(own, "gitdir"): link, filepath.Join(own, "HEAD"): head, link: "gitdir: " + own} {
			if err := os.WriteFile(file, []byte(text+"\n"), 0o644); err != nil {
				return err
			}
		}
	} else if w.Branch != "" {
		if err := gitWrite(ctx, filepath.Dir(own), nil, "symbolic-ref", "HEAD", w.Branch); err != nil {
			return err
		}
	} else if err := gitWrite(ctx, filepath.Dir(own), nil, "update-ref", "--no-deref", "HEAD", w.Head); err != nil {
		return err
	}
	n, err := r.take(fmt.Sprintf("git/%d/index/%d", i, j))
	if err != nil || n == 0 { // a new repository has none
		return err
	}
	f, err := os.OpenFile(filepath.Join(own, "index"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r.t)
	return errors.Join(err, f.Close())
}
