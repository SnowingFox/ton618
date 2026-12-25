// Package savedwork is the checked save of a cloud sandbox's work (TON-362): what is there, what a save has of it, and
// what stands against the proof that this is all.
package savedwork

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// Kinds of an Entry. A save has no others.
const (
	KindFile   = "file"
	KindFolder = "folder"
	KindLink   = "link"
)

// Entry is one file, folder or link of a workspace. Path is relative to it, with slashes.
type Entry struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Mode   uint32 `json:"mode,omitempty"` // permission bits; a link has none of its own
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Target string `json:"target,omitempty"` // of a link, as it is written there
}

// FileList is what a scan found in a workspace, in the order of the paths.
type FileList struct {
	Entries []Entry `json:"entries"`
	// Repositories are the folders with a .git. What is in it is not listed: Git's own state is saved in another way.
	Repositories []string `json:"repositories,omitempty"`
	Secret       []string `json:"secret,omitempty"`    // on the deny list: named, never saved
	Installed    []string `json:"installed,omitempty"` // packages and caches: named once, never saved
	// Copies are files and links with exactly the content of a secret file, and Unread are checkouts whose Git data can't be
	// read (secretPass): named, never saved.
	Copies []Copied `json:"copies,omitempty"`
	Unread []string `json:"unread,omitempty"`
	// Doubts say why this may not be all. With one of them the list proves nothing.
	Doubts []string `json:"doubts,omitempty"`

	// For secretPass:
	contents map[string]blobName // by path: what Git would call the content
	secret   map[string]bool     // the contents of secret-looking files, in the same way
	locked   []string            // folders and secret-looking files that can't be read
	hidden   []hiddenGit         // repositories in what the list leaves out, and those without a checkout
	root     *os.Root
}

// hiddenGit is a repository that no save has. bare: at is the .git folder itself. all: it lies in a secret folder.
type hiddenGit struct {
	at        string
	bare, all bool
}

// Copied is a file whose content is secret. Object is what Git calls that content.
type Copied struct {
	Path   string `json:"path"`
	Object string `json:"object"`
}

// Same reports whether two scans found the same work. A scan with a doubt is like no other.
func (l FileList) Same(other FileList) bool {
	return len(l.Doubts) == 0 && len(other.Doubts) == 0 && slices.Equal(l.Entries, other.Entries) && slices.Equal(l.Repositories, other.Repositories) &&
		slices.Equal(l.Secret, other.Secret) && slices.Equal(l.Installed, other.Installed) && slices.Equal(l.Copies, other.Copies) && slices.Equal(l.Unread, other.Unread)
}

// ListFiles scans the workspace at dir and reads every file in it. It follows no link. err: the scan itself did not work.
// Whatever it can't read or doesn't know becomes a doubt.
func ListFiles(ctx context.Context, dir string) (FileList, error) {
	l := FileList{contents: map[string]blobName{}, secret: map[string]bool{}}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return l, fmt.Errorf("open the workspace: %w", err)
	}
	defer root.Close()
	l.root = root
	defer func() { l.root = nil }()
	if err = l.folder(ctx, root, ""); err != nil {
		return l, err
	}
	for _, names := range [][]string{l.Repositories, l.Secret, l.Installed, l.Doubts} {
		slices.Sort(names)
	}
	slices.SortFunc(l.Entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return l, nil
}

// folder lists what is in dir, which is at p ("" = the workspace). It stays open meanwhile, so nothing is looked up twice
// and nobody can put another folder in its place.
func (l *FileList) folder(ctx context.Context, dir *os.Root, p string) error {
	f, err := dir.Open(".")
	if err != nil {
		return l.unreadable(p, err)
	}
	found, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		if err = l.unreadable(p, err); err != nil {
			return err
		}
	}
	if bareRepository(found) {
		l.doubt(path.Clean(p), "is a repository without a checkout") // its files can hold secrets that no name shows
		l.hidden = append(l.hidden, hiddenGit{at: path.Clean(p), bare: true})
		return nil
	}
	for _, d := range found {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := l.add(ctx, dir, d.Name(), path.Join(p, d.Name())); err != nil {
			return err
		}
	}
	return nil
}

// bareRepository reports whether a folder has what Git needs to take it for a repository.
func bareRepository(found []fs.DirEntry) bool {
	n := 0
	for _, d := range found {
		if d.Name() == "HEAD" || (d.Name() == "objects" || d.Name() == "refs") && d.IsDir() {
			n++
		}
	}
	return n == 3
}

// unreadable is a doubt about the folder p. It can have secret files in it, so what lies around it isn't saved. A workspace that can't be read is an error, and never an empty one.
func (l *FileList) unreadable(p string, err error) error {
	if p == "" {
		return fmt.Errorf("read the workspace: %w", err)
	}
	l.doubt(p, "can't be read")
	l.locked = append(l.locked, p)
	return nil
}

func (l *FileList) add(ctx context.Context, dir *os.Root, name, p string) error {
	st, err := dir.Lstat(name)
	switch {
	case !utf8.ValidString(p):
		l.doubt(p, "has a name that can't be saved")
		return l.addSecret(ctx, dir, name, p, p)
	case p == ".drive": // the files for Drive are saved there, and checked there
		return l.addSecret(ctx, dir, name, p, p)
	case p == ".ton618": // ton618's own
		return l.addSecret(ctx, dir, name, p, secretFolder)
	case name != ".git" && strings.EqualFold(name, ".git"): // some disks take it for the real one
		l.doubt(p, "has a name that can't be saved")
		return l.addSecret(ctx, dir, name, p, p)
	case name == ".git":
		l.Repositories = append(l.Repositories, path.Dir(p))
		return nil
	case err != nil:
		return l.unreadable(p, err)
	case installed(name, st.IsDir()):
		l.Installed = append(l.Installed, p)
		return l.addSecret(ctx, dir, name, p, p)
	case cloudsync.IsSecretPath(p):
		l.Secret = append(l.Secret, p)
		return l.addSecret(ctx, dir, name, p, secretFolder)
	}
	e := Entry{Path: p, Mode: uint32(st.Mode().Perm())}
	switch {
	case st.IsDir():
		e.Kind = KindFolder
		sub, err := dir.OpenRoot(name)
		if err != nil {
			return l.unreadable(p, err)
		}
		defer sub.Close()
		if now, err := sub.Stat("."); err != nil || !os.SameFile(st, now) {
			l.doubt(p, "changed while it was read")
			l.locked = append(l.locked, p)
			return nil
		}
		l.Entries = append(l.Entries, e)
		return l.folder(ctx, sub, p)
	case st.Mode()&fs.ModeSymlink != 0:
		e.Kind, e.Mode = KindLink, 0
		if e.Target, err = dir.Readlink(name); err == nil && !utf8.ValidString(e.Target) {
			l.doubt(p, "links to a name that can't be saved")
			return nil
		}
		l.contents[p] = textName(e.Target)
	case st.Mode().IsRegular():
		e.Kind = KindFile
		e.Size, e.SHA256, l.contents[p], err = hashFile(dir, name, st)
	default:
		l.doubt(p, "is not a file, a folder or a link")
		return nil
	}
	switch {
	case errors.Is(err, errChanged):
		l.doubt(p, "changed while it was read")
	case err != nil:
		l.doubt(p, "can't be read")
	default:
		l.Entries = append(l.Entries, e)
	}
	return nil
}

// secretFolder: everything there is secret. Otherwise only a file with a secret-looking path is.
const secretFolder = "/"

// addSecret looks at what the list leaves out: secret-looking files and folders, installed packages, ton618's own. A save has
// nothing of it, but secretPass has to know every content that has a secret-looking name there. in is the path that counts for
// the names, or secretFolder.
func (l *FileList) addSecret(ctx context.Context, dir *os.Root, name, p, in string) error {
	st, err := dir.Lstat(name)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err == nil && st.IsDir():
		return l.addSecretFolder(ctx, dir, name, p, in)
	case in != secretFolder:
	case err == nil && st.Mode()&fs.ModeSymlink != 0:
		target, err := dir.Readlink(name)
		if err == nil {
			l.addSecretContent(textName(target))
		}
		real, err := filepath.EvalSymlinks(filepath.Join(l.root.Name(), p))
		if err != nil {
			return nil // to nothing
		}
		if real, err = filepath.Rel(l.root.Name(), real); err != nil || !filepath.IsLocal(real) {
			return nil // out of the workspace
		}
		if st, err = l.root.Stat(real); err == nil && st.IsDir() {
			if cloudsync.IsSecretPath(path.Dir(p) + "/x") {
				return nil // a link in a secret folder: the files where it leads have names of their own
			}
			return l.addSecretFolder(ctx, l.root, real, p, in)
		}
		l.addSecretFile(l.root, real, p, st, err)
	default:
		l.addSecretFile(dir, name, p, st, err)
	}
	return nil
}

func (l *FileList) addSecretFile(dir *os.Root, name, p string, st fs.FileInfo, err error) {
	var content blobName
	if err == nil && !st.Mode().IsRegular() {
		return // a pipe or a socket has no content
	}
	if err == nil {
		_, _, content, err = hashFile(dir, name, st)
	}
	if err != nil {
		l.doubt(p, "can't be read")
		l.locked = append(l.locked, p)
		return
	}
	l.addSecretContent(content)
}

func (l *FileList) addSecretFolder(ctx context.Context, dir *os.Root, name, p, in string) error {
	var found []fs.DirEntry
	sub, err := dir.OpenRoot(name)
	if err == nil {
		defer sub.Close()
		var f *os.File
		if f, err = sub.Open("."); err == nil {
			found, err = f.ReadDir(-1)
			_ = f.Close()
		}
	}
	if err != nil {
		l.doubt(p, "can't be read")
		l.locked = append(l.locked, p)
	}
	if bareRepository(found) {
		l.hidden = append(l.hidden, hiddenGit{at: p, bare: true, all: in == secretFolder})
		return nil
	}
	if slices.ContainsFunc(found, func(d fs.DirEntry) bool { return d.Name() == ".git" }) {
		// An agent's own checkout in a folder like .claude/worktrees has the files of a project. Their names say what is secret.
		if own, err := pointsTo(filepath.Join(l.root.Name(), p, ".git"), "gitdir: "); err == nil && filepath.Base(filepath.Dir(own)) == "worktrees" {
			in = ""
		}
		l.hidden = append(l.hidden, hiddenGit{at: p, all: in == secretFolder})
	}
	for _, d := range found {
		inner := in
		if in != secretFolder {
			if inner = path.Join(in, d.Name()); cloudsync.IsSecretPath(inner) || cloudsync.IsSecretPath(inner+"/x") && d.IsDir() {
				inner = secretFolder
			} else if !d.IsDir() {
				continue
			}
		}
		if d.Name() == ".git" {
			continue
		}
		if err := l.addSecret(ctx, sub, d.Name(), path.Join(p, d.Name()), inner); err != nil {
			return err
		}
	}
	return nil
}

func (l *FileList) addSecretContent(n blobName) {
	for _, object := range n.both() {
		if !noContent[object] {
			l.secret[object] = true
		}
	}
}

func (l *FileList) doubt(p, why string) { l.Doubts = append(l.Doubts, fmt.Sprintf("%q %s", p, why)) }

var errChanged = errors.New("the file changed while it was read")

// hashFile reads the file that st describes. Another one at the same place, or a change while it reads, is errChanged.
func hashFile(dir *os.Root, name string, st fs.FileInfo) (int64, string, blobName, error) {
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe that took its place must not hold the scan
	if err != nil {
		return 0, "", blobName{}, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return 0, "", blobName{}, err
	}
	if !os.SameFile(st, before) || !before.Mode().IsRegular() {
		return 0, "", blobName{}, errChanged
	}
	blob := newBlobHash(before.Size())
	n, sum, err := hashExactly(io.TeeReader(f, blob), before.Size())
	if err != nil {
		return 0, "", blobName{}, err
	}
	after, err := f.Stat()
	if err != nil {
		return 0, "", blobName{}, err
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || st.Mode() != after.Mode() {
		return 0, "", blobName{}, errChanged
	}
	return n, sum, blob.name(), nil
}

// hashExactly reads size bytes and looks whether there is one more. A log that somebody writes all the time has no end.
func hashExactly(r io.Reader, size int64) (int64, string, error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, size+1))
	if err == nil && n != size {
		err = errChanged
	}
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// installed reports whether a package manager or a tool put it there and makes it again. This list is part of the
// promise that the thread shows. Build output is not on it: a report can lie there.
func installed(name string, folder bool) bool {
	switch name {
	case "node_modules", "site-packages", ".venv", "venv", "__pycache__", ".cache", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".turbo":
		return folder
	case ".DS_Store", "Thumbs.db":
		return !folder
	}
	return !folder && strings.HasSuffix(name, ".pyc")
}
