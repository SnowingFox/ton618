package savedwork

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Limits of one save. Bytes counts what is in it, before the compression.
type Limits struct{ Bytes, FileBytes int64 }

// Packed is how large the file of a save may be: the work compressed badly, its list, and the heads of its parts.
func (l Limits) Packed() int64 { return l.Bytes + l.Bytes/64 + maxListWire }

// ErrSaveTooLarge: a save that doesn't fit is no save.
var ErrSaveTooLarge = errors.New("the work is larger than a save may be")

// Manifest is the first thing in a save: what was there, and which of the files are not in it.
type Manifest struct {
	Inventory Inventory `json:"inventory"`
	TooLarge  []string  `json:"tooLarge,omitempty"` // files over the limit
}

// files are the entries whose content is in the save, in its order.
func (m Manifest) files() (out []Entry) {
	for _, e := range m.Inventory.Files.Entries {
		if e.Kind == KindFile && !slices.Contains(m.TooLarge, e.Path) {
			out = append(out, e)
		}
	}
	return out
}

// clones are the repositories whose Git state is in the save, in its order.
func (m Manifest) clones() (out []Clone) {
	for _, c := range m.Inventory.Git.Clones {
		if c.saved() {
			out = append(out, c)
		}
	}
	return out
}

// packPart is how much of a pack is in one part of a save. Its size isn't known before its end.
const packPart = 4 << 20

// WriteSave writes the work in dir that inv lists: a gzipped tar with the manifest, the files, and a pack and the index files
// of each repository. A file that isn't as inv says ends it with an error.
func WriteSave(ctx context.Context, dir string, inv Inventory, limit Limits, w io.Writer) error {
	m, left := Manifest{Inventory: inv}, limit.Bytes
	for _, e := range inv.Files.Entries {
		if e.Size > limit.FileBytes {
			m.TooLarge = append(m.TooLarge, e.Path)
		} else if left -= e.Size; left < 0 {
			return ErrSaveTooLarge
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	head, err := json.Marshal(m)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(w)
	t := tar.NewWriter(z)
	if err := putPart(t, "manifest.json", head); err != nil {
		return err
	}
	secret := inv.secrets()
	for _, e := range m.files() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := putFile(t, root, e, secret); err != nil {
			return err
		}
	}
	for i, c := range m.clones() {
		if err := putClone(ctx, t, dir, i, c, secret, &left); err != nil {
			return err
		}
	}
	return errors.Join(t.Close(), z.Close())
}

func putPart(t *tar.Writer, name string, data []byte) error {
	if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Format: tar.FormatPAX}); err != nil {
		return err
	}
	_, err := t.Write(data)
	return err
}

func putFile(t *tar.Writer, root *os.Root, e Entry, secret map[string]bool) error {
	f, err := root.OpenFile(filepath.FromSlash(e.Path), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errChanged
	}
	defer f.Close()
	if err := t.WriteHeader(&tar.Header{Name: "files/" + e.Path, Mode: 0o600, Size: e.Size, Format: tar.FormatPAX}); err != nil {
		return err
	}
	h, content := sha256.New(), newBlobHash(e.Size)
	n, err := io.Copy(io.MultiWriter(t, h, content), io.LimitReader(f, e.Size))
	if err != nil {
		return err
	}
	more, _ := f.Read(make([]byte, 1)) // a log that somebody has written to since
	if n != e.Size || more > 0 || hex.EncodeToString(h.Sum(nil)) != e.SHA256 || content.name().among(secret) != "" {
		return errChanged
	}
	return nil
}

func putClone(ctx context.Context, t *tar.Writer, dir string, i int, c Clone, secret map[string]bool, left *int64) error {
	var stderr bytes.Buffer
	p := &packWriter{t: t, name: fmt.Sprintf("git/%d/pack", i), left: left}
	list, err := passed(ctx, filepath.Join(dir, c.Path), secret)
	if err != nil {
		return err
	}
	cmd := gitCommand(ctx, filepath.Join(dir, c.Path), "pack-objects", "-q", "--stdout", "--delta-base-offset")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(list), p, &stderr
	err = cmd.Run()
	p.flush()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case p.err != nil:
		return p.err
	case err != nil || stderr.Len() > 0:
		return errUnclear
	}
	for j, w := range c.Worktrees {
		index, err := indexFile(ctx, filepath.Join(dir, w.Path))
		if err != nil {
			return err
		}
		if textName(string(index)).among(secret) != "" {
			return errChanged
		}
		if *left -= int64(len(index)); *left < 0 {
			return ErrSaveTooLarge
		}
		if err := putPart(t, fmt.Sprintf("git/%d/index/%d", i, j), index); err != nil {
			return err
		}
	}
	return nil
}

// indexFile reads the index of a checkout. A new repository has none.
func indexFile(ctx context.Context, at string) ([]byte, error) {
	file, _, err := git(ctx, at, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return nil, err
	}
	index, err := os.ReadFile(strings.TrimSuffix(file, "\n"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return index, err
}

// passed lists for pack-objects what a save has of a repository after secretPass.
func passed(ctx context.Context, dir string, secret map[string]bool) (string, error) {
	objects, missing, err := everyObject(ctx, dir, "--object-names") // with a name, Git finds the versions of one file
	if err != nil {
		return "", err
	}
	var list strings.Builder
	for _, line := range objects {
		if object, _, _ := strings.Cut(line, " "); !secret[object] {
			list.WriteString(line + "\n")
		}
	}
	if slices.ContainsFunc(missing, func(object string) bool { return !secret[object] }) {
		return "", errChanged
	}
	return list.String(), nil
}

// packWriter cuts a pack into parts.
type packWriter struct {
	t    *tar.Writer
	name string
	n    int
	part []byte
	left *int64
	err  error
}

func (p *packWriter) Write(b []byte) (int, error) {
	all := len(b)
	for len(b) > 0 && p.err == nil {
		k := min(len(b), packPart-len(p.part))
		p.part = append(p.part, b[:k]...)
		if b = b[k:]; len(p.part) == packPart {
			p.flush()
		}
	}
	return all, p.err
}

func (p *packWriter) flush() {
	if p.err != nil || len(p.part) == 0 {
		return
	}
	if *p.left -= int64(len(p.part)); *p.left < 0 {
		p.err = ErrSaveTooLarge
		return
	}
	p.err = putPart(p.t, fmt.Sprintf("%s/%d", p.name, p.n), p.part)
	p.n, p.part = p.n+1, p.part[:0]
}
