package savedwork

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// ErrNotTheSame: a save was read back, and it doesn't bring back what was there.
var ErrNotTheSame = errors.New("the save doesn't bring back what was there")

// Proof is what a save has shown after it was brought back once.
type Proof struct {
	// Digest is of the inventory that the save says it has. Whoever sent it wrote that: compare it with a look of your own.
	Digest string

	Complete  bool     // everything that the save promises came back
	NotSaved  []string // by name: secret files and files with the same content, files over the limit, and the Git state of a repository
	Emptied   []string // by name: files without their content in the commits of a repository, which are all there (Clone.LeftOut)
	Doubts    []string // why the list itself may not be all
	Installed []string // packages and caches. No save has them, and that is no fault of it
}

// restored is what has to be there after the save was brought back.
func (m Manifest) restored() Inventory {
	out := Inventory{Version: m.Inventory.Version, Git: GitState{Clones: m.clones(), Elsewhere: m.Inventory.Git.Elsewhere}}
	for _, e := range m.Inventory.Files.Entries {
		if !slices.Contains(m.TooLarge, e.Path) {
			out.Files.Entries = append(out.Files.Entries, e)
		}
	}
	for _, c := range out.Git.Clones {
		for _, w := range c.Worktrees {
			out.Files.Repositories = append(out.Files.Repositories, w.Path)
		}
	}
	slices.Sort(out.Files.Repositories)
	return out
}

func (m Manifest) proof() Proof {
	p := Proof{NotSaved: slices.Concat(m.Inventory.Files.Secret, m.TooLarge), Doubts: m.Inventory.Doubts(), Installed: m.Inventory.Files.Installed}
	for _, c := range m.Inventory.Files.Copies {
		p.NotSaved = append(p.NotSaved, c.Path)
	}
	for _, folder := range m.Inventory.Files.Unread {
		if folder == "." {
			folder = "every file in the workspace"
		} else {
			folder += "/"
		}
		p.NotSaved = append(p.NotSaved, folder)
	}
	for _, c := range m.Inventory.Git.Clones {
		if !c.saved() {
			p.NotSaved = append(p.NotSaved, path.Join(c.Path, ".git"))
			continue
		}
		for _, name := range c.Secret {
			p.Emptied = append(p.Emptied, strings.TrimSuffix(name+" in "+c.Path, " in ."))
		}
	}
	slices.Sort(p.NotSaved)
	slices.Sort(p.Emptied)
	p.Complete = len(p.NotSaved)+len(p.Emptied)+len(p.Doubts) == 0
	return p
}

// CheckSave brings a save back into a new folder in tmp, looks at everything there as if it were the sandbox, and compares
// that with what the save says. Only this is a proof: a right checksum says no more than that nobody has changed the bytes.
func CheckSave(ctx context.Context, in io.Reader, tmp string, limit Limits) (Proof, error) {
	dir, err := os.MkdirTemp(tmp, "check-*")
	if err != nil {
		return Proof{}, err
	}
	defer RemoveRestored(dir)
	m, err := ReadSave(ctx, in, dir, limit)
	if err != nil {
		return Proof{}, err
	}
	got, err := takeInventory(ctx, dir, m.Inventory.Git.Elsewhere)
	if err != nil {
		return Proof{}, err
	}
	if !m.restored().Same(got) {
		return Proof{}, ErrNotTheSame
	}
	for _, c := range m.clones() {
		if err := nothingElse(ctx, filepath.Join(dir, c.Path), m.Inventory.secrets()); err != nil {
			return Proof{}, err
		}
	}
	p := m.proof()
	p.Digest, err = m.Inventory.Digest()
	return p, err
}

// RemoveRestored deletes a folder that can have folders in it that nobody may write to.
func RemoveRestored(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}
