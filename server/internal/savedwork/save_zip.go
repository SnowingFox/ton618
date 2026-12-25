package savedwork

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// zipFolder is where the workspace is in a ZIP. The note about what is missing lies beside it, so it can't hide a file.
const zipFolder = "workspace"

// ZipSave writes a save as a ZIP file for a person, while it reads it: only Git's own state needs room, in a new folder in tmp.
// An error in the middle leaves a file that no program opens, because a ZIP has its list at the end.
func ZipSave(ctx context.Context, in io.Reader, tmp string, limit Limits, out io.Writer) error {
	z, err := gzip.NewReader(in)
	if err != nil {
		return errBadSave
	}
	r := &saveReader{t: tar.NewReader(z), left: maxListBytes}
	if _, err := r.take("manifest.json"); err != nil {
		return err
	}
	var m Manifest
	if err := json.NewDecoder(r.t).Decode(&m); err != nil || m.Inventory.Version != inventoryVersion || !m.Inventory.wellFormed() {
		return errBadSave
	}
	r.left = limit.Bytes
	w := zip.NewWriter(out)
	add := func(name string, mode fs.FileMode, from io.Reader) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if h.SetMode(mode); mode.IsDir() {
			h.Name, h.Method = name+"/", zip.Store
		}
		f, err := w.CreateHeader(h)
		if err == nil && from != nil {
			_, err = io.Copy(f, from)
		}
		return err
	}
	if note := m.note(); note != "" {
		if err := add("NOT IN THIS COPY.txt", 0o644, strings.NewReader(note)); err != nil {
			return err
		}
	}
	if err := add(zipFolder, fs.ModeDir|0o755, nil); err != nil {
		return err
	}
	for _, e := range m.Inventory.Files.Entries {
		switch e.Kind {
		case KindFolder:
			err = add(path.Join(zipFolder, e.Path), fs.ModeDir|fs.FileMode(e.Mode), nil)
		case KindLink:
			err = add(path.Join(zipFolder, e.Path), fs.ModeSymlink|0o777, strings.NewReader(e.Target))
		}
		if err != nil {
			return err
		}
	}
	for _, e := range m.files() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n, err := r.take("files/" + e.Path); err != nil {
			return err
		} else if n != e.Size {
			return errBadSave
		}
		if err := add(path.Join(zipFolder, e.Path), fs.FileMode(e.Mode), r.t); err != nil {
			return err
		}
	}
	for i, c := range m.clones() {
		if err := r.zipClone(ctx, tmp, i, c, add); err != nil {
			return err
		}
	}
	if _, err := r.next(); err != io.EOF {
		return errBadSave
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(z, 1<<20)); err != nil || n == 1<<20 { // the end of gzip has a checksum
		return errBadSave
	}
	if _, err := io.Copy(io.Discard, in); err != nil { // the reader compares the checksum of the whole file at its end
		return err
	}
	return w.Close()
}

// zipClone makes the .git folders of the repository c again and adds them.
func (r *saveReader) zipClone(ctx context.Context, tmp string, i int, c Clone, add func(string, fs.FileMode, io.Reader) error) error {
	dir, err := os.MkdirTemp(tmp, "check-*")
	if err != nil {
		return err
	}
	defer RemoveRestored(dir)
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	for _, w := range c.Worktrees {
		if err := os.MkdirAll(filepath.Join(dir, w.Path), 0o755); err != nil {
			return err
		}
	}
	if err := r.clone(ctx, dir, i, c); err != nil {
		return err
	}
	if err := relativeWorktrees(dir, c); err != nil {
		return err
	}
	for _, w := range c.Worktrees {
		git := filepath.Join(dir, w.Path, ".git")
		err := filepath.WalkDir(git, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			st, err := d.Info()
			if err != nil {
				return err
			}
			name := path.Join(zipFolder, filepath.ToSlash(rel))
			if d.IsDir() {
				return add(name, fs.ModeDir|0o755, nil)
			}
			if !st.Mode().IsRegular() {
				return fmt.Errorf("%s: not a file", rel)
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			return add(name, st.Mode().Perm()|0o200, f)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// relativeWorktrees lets the checkouts of a repository find each other wherever the folder with all of them is put.
func relativeWorktrees(dir string, c Clone) error {
	for j, w := range c.Worktrees {
		if w.Path == c.Path {
			continue
		}
		own := filepath.Join(dir, c.Path, ".git", "worktrees", fmt.Sprintf("w%d", j))
		link := filepath.Join(dir, w.Path, ".git")
		to, err := filepath.Rel(filepath.Dir(link), own)
		if err != nil {
			return err
		}
		back, err := filepath.Rel(own, link)
		if err != nil {
			return err
		}
		for file, text := range map[string]string{link: "gitdir: " + filepath.ToSlash(to), filepath.Join(own, "gitdir"): filepath.ToSlash(back)} {
			if err := os.WriteFile(file, []byte(text+"\n"), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// note names for a person what a save doesn't have, "" when it has everything.
func (m Manifest) note() string {
	p := m.proof()
	var b strings.Builder
	if !p.Complete {
		b.WriteString("This copy is not complete.\n\n")
	}
	list := func(title string, names []string) {
		if len(names) > 0 {
			b.WriteString(title + "\n\n")
			for _, n := range names {
				b.WriteString("  " + oneLine(n) + "\n")
			}
			b.WriteString("\n")
		}
	}
	list("These are not in this copy:", p.NotSaved)
	if len(p.Emptied) > 0 {
		list("Every commit is in this copy, but not what these files had in it, because it can be a password. Another file in Git\nwith exactly the same content has none either:", p.Emptied)
		b.WriteString(takeOver)
		for _, c := range m.clones() {
			if len(c.Secret) > 0 {
				b.WriteString(c.takeOver())
			}
		}
	}
	if len(p.NotSaved)+len(p.Emptied) > 0 {
		b.WriteString("Secret files are found by their names. A secret in a file with another name is in this copy.\n\n")
	}
	list("ton618 can't tell whether these are complete:", p.Doubts)
	list("Installed packages and caches are never copied:", p.Installed)
	if len(m.clones()) > 0 {
		b.WriteString("Git's logs, resolved conflicts, settings, hooks and marks on staged files are never copied, and no commit that only a\nlog still names.\n")
	}
	return b.String()
}

// oneLine keeps a name that somebody in the sandbox has chosen from adding lines to the note.
func oneLine(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, name)
}

const takeOver = `Git stops with an error where it needs one of them. This is how you take the commits over:

1. Run the commands below. The first two get what your Git host has. The last one makes patches of the commits that it
   doesn't have, without the files that are named above. A merge gives no patch.
2. In your own clone: git am <the patches>

After the first two, you can also push a branch from here, if its new commits don't change such a file.

`

// takeOver are the commands for the repository c. Git's settings are not in a save, so the copy knows no address.
func (c Clone) takeOver() string {
	var b strings.Builder
	fmt.Fprintf(&b, "In %s:\n\n  git remote add origin <address of your repository>\n  git fetch --refetch origin\n", oneLine(path.Join(zipFolder, c.Path)))
	b.WriteString("  git format-patch -o patches <your branch> --not --remotes=origin -- .")
	done := map[string]bool{}
	for _, p := range c.Secret {
		folder, all := strings.CutSuffix(p, "/")
		pattern := asPattern(folder)
		if all || cloudsync.IsSecretPath(p) { // no copy has a content under this name, wherever it is
			pattern = "**/" + asPattern(path.Base(folder))
		}
		if all {
			pattern += "/**"
		}
		if !done[pattern] {
			done[pattern] = true
			b.WriteString(" ':(exclude,glob)" + strings.ReplaceAll(pattern, "'", `'\''`) + "'")
		}
	}
	return b.String() + "\n\n"
}

// asPattern is a pattern of Git for exactly this name. What can't be in a line, or got lost on the way here, matches anything.
func asPattern(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsControl(r), r == utf8.RuneError:
			b.WriteByte('*')
		case strings.ContainsRune(`*?[]\`, r):
			b.WriteString(`\` + string(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
