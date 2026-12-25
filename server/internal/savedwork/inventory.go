package savedwork

import (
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
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// Inventory is everything that one look at a workspace found.
type Inventory struct {
	Version int      `json:"version"`
	Files   FileList `json:"files"`
	Git     GitState `json:"git"`
}

// inventoryVersion changes when an older server would read a list wrongly, and when an older agent doesn't look at something
// that counts for a proof. 1 knew nothing of Git LFS, a split index or a repository without a checkout. 2 left the whole history
// out when there was a secret file in it.
const inventoryVersion = 3

// Limits of a list on its way. The unpacked one is held in memory, and the server has little of it.
const (
	maxListWire  = 64 << 20
	maxListBytes = 96 << 20
)

var (
	// ErrOldAgent: the sandbox runs an agent from before these lists.
	ErrOldAgent = errors.New("the sandbox's agent can't list its work yet")
	// ErrListTooLarge: so many files that this server doesn't take the list.
	ErrListTooLarge = errors.New("there are too many files to list")
	errBadList      = errors.New("the list of the work can't be read")
)

// Doubts are all reasons why the inventory may not be complete.
func (i Inventory) Doubts() []string {
	return append(append([]string(nil), i.Files.Doubts...), i.Git.Doubts...)
}

// Same reports whether two looks found the same work. One with a doubt is like no other.
func (i Inventory) Same(other Inventory) bool {
	return i.Version == other.Version && i.Files.Same(other.Files) && i.Git.Same(other.Git)
}

// Digest names everything that a look found, its doubts too. Two looks with the same digest found the same.
func (i Inventory) Digest() (string, error) {
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(i); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// TakeInventory looks at the workspace at dir.
func TakeInventory(ctx context.Context, dir string) (Inventory, error) {
	return takeInventory(ctx, dir, nil)
}

// takeInventory reads everything first. The one pass at its end decides what is left out (secretPass, also for known).
func takeInventory(ctx context.Context, dir string, known []string) (Inventory, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Inventory{}, fmt.Errorf("open the workspace: %w", err)
	}
	files, err := ListFiles(ctx, dir)
	if err != nil {
		return Inventory{}, err
	}
	git, all, err := readRepositories(ctx, dir, files.Repositories)
	if err != nil {
		return Inventory{}, err
	}
	return secretPass(ctx, dir, files, git, all, known)
}

// WriteInventory runs in the sandbox's agent (cloudsync.Endpoint.ListWork).
func WriteInventory(ctx context.Context, dir string, w io.Writer) error {
	inv, err := TakeInventory(ctx, dir)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(w)
	return errors.Join(json.NewEncoder(z).Encode(inv), z.Close())
}

// FetchInventory asks the agent of a sandbox for the inventory of the workspace at dir. The answer comes from a computer
// that somebody else controls, so nothing in it is taken as it is.
func FetchInventory(ctx context.Context, call cloudsync.Call, dir string) (Inventory, error) {
	resp, err := call(ctx, cloudsync.Request{Action: "pack", Kind: cloudsync.Work, Dir: dir})
	if err != nil {
		if strings.Contains(err.Error(), cloudsync.UnknownKind) {
			return Inventory{}, ErrOldAgent
		}
		return Inventory{}, fmt.Errorf("list the work: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = call(cctx, cloudsync.Request{Action: "close", ID: resp.ID})
	}()
	if resp.Size > maxListWire {
		return Inventory{}, ErrListTooLarge
	}
	f, err := os.CreateTemp("", "work-list-*")
	if err != nil {
		return Inventory{}, err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	h, got := sha256.New(), int64(0)
	for got < resp.Size {
		part, err := call(ctx, cloudsync.Request{Action: "read", ID: resp.ID, Offset: got})
		if err != nil {
			return Inventory{}, fmt.Errorf("list the work: %w", err)
		}
		if n := int64(len(part.Data)); n == 0 || got+n > resp.Size {
			return Inventory{}, errBadList
		}
		if _, err := io.MultiWriter(f, h).Write(part.Data); err != nil {
			return Inventory{}, err
		}
		got += int64(len(part.Data))
	}
	if hex.EncodeToString(h.Sum(nil)) != resp.ArchiveSHA256 {
		return Inventory{}, errBadList
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Inventory{}, err
	}
	return readInventory(f, maxListBytes)
}

// readInventory unpacks a list of at most limit bytes.
func readInventory(r io.Reader, limit int64) (Inventory, error) {
	var inv Inventory
	z, err := gzip.NewReader(r)
	if err != nil {
		return inv, errBadList
	}
	limited := &io.LimitedReader{R: z, N: limit + 1}
	dec := json.NewDecoder(limited)
	err = dec.Decode(&inv)
	if limited.N <= 0 {
		return Inventory{}, ErrListTooLarge
	}
	if err == nil && inv.Version > 0 && inv.Version < inventoryVersion {
		return Inventory{}, ErrOldAgent
	}
	if err != nil || inv.Version != inventoryVersion || !inv.wellFormed() {
		return Inventory{}, errBadList
	}
	if _, err := dec.Token(); err != io.EOF { // also reads the end of the gzip stream with its checksum
		return Inventory{}, errBadList
	}
	return inv, nil
}

// wellFormed reports whether every path stays in the workspace, is there once, and every entry has what its kind needs.
func (i Inventory) wellFormed() bool {
	last, folders := "", map[string]bool{".": true} // nothing lies below a link or a file
	for _, e := range i.Files.Entries {
		inGit := slices.ContainsFunc(strings.Split(e.Path, "/"), func(part string) bool { return strings.EqualFold(part, ".git") })
		if !fs.ValidPath(e.Path) || e.Path == "." || inGit || !folders[path.Dir(e.Path)] || e.Path <= last || e.Size < 0 || e.Mode&^uint32(fs.ModePerm) != 0 {
			return false
		}
		last = e.Path
		raw, err := hex.DecodeString(e.SHA256)
		switch e.Kind {
		case KindFile:
			if err != nil || len(raw) != sha256.Size || e.Target != "" {
				return false
			}
		case KindFolder:
			folders[e.Path] = true
			if e.SHA256 != "" || e.Size != 0 || e.Target != "" {
				return false
			}
		case KindLink:
			if e.SHA256 != "" || e.Size != 0 || e.Mode != 0 || e.Target == "" {
				return false
			}
		default:
			return false
		}
	}
	for _, names := range [][]string{i.Files.Repositories, i.Files.Secret, i.Files.Installed, i.Files.Unread} {
		for _, p := range names {
			if !fs.ValidPath(p) {
				return false
			}
		}
	}
	var trees []string
	leftOut := i.secrets()
	if !slices.IsSorted(i.Git.Elsewhere) || slices.ContainsFunc(i.Git.Elsewhere, func(s string) bool { return !objectName(s) }) {
		return false
	}
	// Nothing of a folder that is left out is there: no file, and no repository with a checkout in it.
	if slices.ContainsFunc(i.Files.Entries, func(e Entry) bool { return e.Kind != KindFolder && i.Files.unread(e.Path) }) {
		return false
	}
	for _, c := range i.Git.Clones {
		if c.saved() && i.Files.leavesOut(c) {
			return false
		}
		if !c.wellFormed() {
			return false
		}
		for _, w := range c.Worktrees {
			if !folders[w.Path] {
				return false
			}
			trees = append(trees, w.Path)
		}
	}
	entry := func(e Entry, p string) int { return strings.Compare(e.Path, p) }
	for _, c := range i.Files.Copies { // each has a secret content, or it would only be lost
		if _, listed := slices.BinarySearchFunc(i.Files.Entries, c.Path, entry); listed || !fs.ValidPath(c.Path) || !leftOut[c.Object] {
			return false
		}
	}
	// Every repository that the scan found has its Git state, or a doubt says why not.
	slices.Sort(trees)
	return len(i.Doubts()) > 0 || slices.Equal(trees, slices.Sorted(slices.Values(i.Files.Repositories)))
}

// wellFormed is the same for the Git state of one repository.
func (c Clone) wellFormed() bool {
	if !c.saved() { // only named: nothing else of it may be there
		for _, w := range c.Worktrees {
			if !fs.ValidPath(w.Path) || w.Head != "" || w.Branch != "" || len(w.Index) > 0 {
				return false
			}
		}
		return fs.ValidPath(c.Path) && len(c.Refs)+len(c.Stashes)+len(c.Logged)+len(c.Secret)+len(c.LeftOut) == 0 && len(c.Worktrees) > 0
	}
	for _, r := range c.Refs {
		if !refName(r.Name) || !objectName(r.Object) || (r.Target != "" && !refName(r.Target)) {
			return false
		}
	}
	for _, s := range c.Stashes {
		if !objectName(s.Object) {
			return false
		}
	}
	if !slices.IsSorted(c.Logged) || slices.ContainsFunc(c.Logged, func(s string) bool { return !objectName(s) }) {
		return false
	}
	if (len(c.LeftOut) == 0) != (len(c.Secret) == 0) || !slices.IsSorted(c.LeftOut) || slices.ContainsFunc(c.LeftOut, func(s string) bool { return !objectName(s) }) {
		return false
	}
	for _, w := range c.Worktrees {
		if !fs.ValidPath(w.Path) || (w.Head != "" && !objectName(w.Head)) || (w.Branch != "" && !refName(w.Branch)) || (w.Head == "" && w.Branch == "") {
			return false
		}
		last := ""
		for _, e := range w.Index {
			if !fs.ValidPath(e.Path) || e.Path == "." || e.Path < last || len(e.Mode) != 6 || !objectName(e.Object) || len(e.Flag) != 1 {
				return false
			}
			last = e.Path // twice in a merge conflict, which is a doubt
		}
	}
	return (c.Format == "sha1" || c.Format == "sha256") && slices.ContainsFunc(c.Worktrees, func(w Worktree) bool { return w.Path == c.Path })
}

func refName(s string) bool {
	return strings.HasPrefix(s, "refs/") && fs.ValidPath(s) && !strings.ContainsAny(s, " \n\t")
}

// objectName reports whether s is the full name of a Git object, in the old or the new length.
func objectName(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && (len(s) == 40 || len(s) == 64) && s == strings.ToLower(s)
}
