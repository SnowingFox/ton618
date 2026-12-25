package savedwork

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// keptSecrets are the secret files in everything that Git keeps for a workspace, whether a save has the repository or not:
// every folder among its objects, also one that no name leads to any more, and every index, also of a submodule, of a checkout
// that is elsewhere, and of a repository without a checkout.
type keptSecrets struct {
	secrets
	state map[string]reading  // of the .git folders
	blobs map[string][]string // all contents in them
}

// reading is how much of a .git folder could be read.
type reading int

const (
	notListed reading = iota // not even the contents are known: nothing of its checkouts is saved
	readPart                 // all contents are known, but not all of their names: each of them counts as secret
	readAll
)

// checkout reads what Git keeps for the checkout at dir. Its .git can be a file that says where that is. all: every content
// counts as secret.
func (k *keptSecrets) checkout(ctx context.Context, dir string, all bool) (reading, error) {
	own, err := filepath.EvalSymlinks(filepath.Join(dir, ".git"))
	if err == nil {
		var st fs.FileInfo
		if st, err = os.Stat(own); err == nil && !st.IsDir() {
			own, err = pointsTo(own, "gitdir: ")
		}
	}
	if err != nil {
		return notListed, nil
	}
	common, err := pointsTo(filepath.Join(own, "commondir"), "")
	if errors.Is(err, fs.ErrNotExist) {
		return k.folder(ctx, own, all)
	} else if err != nil {
		return notListed, nil
	}
	is, err := k.folder(ctx, common, all)
	if err == nil && filepath.Dir(own) != filepath.Join(common, "worktrees") { // or it was read with the others
		var whole bool
		if whole, err = k.indexes(ctx, own); !whole {
			is = notListed
		}
	}
	return is, err
}

// pointsTo reads a file of Git that only has the path of a folder in it.
func pointsTo(file, prefix string) (string, error) {
	if st, err := os.Stat(file); err != nil {
		return "", err
	} else if !st.Mode().IsRegular() { // a pipe would never answer
		return "", errUnclear
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	to, ok := strings.CutPrefix(strings.TrimRight(string(b), "\r\n"), prefix)
	if !ok || to == "" {
		return "", errUnclear
	}
	if !filepath.IsAbs(to) {
		to = filepath.Join(filepath.Dir(file), to)
	}
	return filepath.EvalSymlinks(to)
}

// folder reads a .git folder with the parts of its checkouts and of its submodules.
func (k *keptSecrets) folder(ctx context.Context, dir string, all bool) (is reading, err error) {
	is, done := k.state[dir]
	if !done {
		if is, err = k.read(ctx, dir, all); err != nil {
			return is, err
		}
		k.state[dir] = is
	}
	if is != readAll || all {
		for _, object := range k.blobs[dir] {
			if !noContent[object] {
				k.files[object] = true
			}
		}
	}
	return is, nil
}

func (k *keptSecrets) read(ctx context.Context, dir string, all bool) (reading, error) {
	is, err := k.objects(ctx, dir)
	if err != nil || is == notListed {
		return notListed, err
	}
	parts := []string{dir}
	trees, err := os.ReadDir(filepath.Join(dir, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		is = readPart
	}
	for _, w := range trees {
		parts = append(parts, filepath.Join(dir, "worktrees", w.Name()))
	}
	for _, p := range parts {
		if whole, err := k.indexes(ctx, p); err != nil {
			return notListed, err
		} else if !whole {
			is = readPart
		}
	}
	modules := filepath.Join(dir, "modules")
	err = filepath.WalkDir(modules, func(p string, d fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			if p != modules || !errors.Is(err, fs.ErrNotExist) {
				is = notListed
			}
			return nil
		case !d.IsDir():
			return nil
		}
		for _, name := range []string{"HEAD", "objects", "index"} { // the name of a submodule can have a "/"
			if _, err := os.Lstat(filepath.Join(p, name)); err == nil {
				if sub, err := k.folder(ctx, p, all); err != nil {
					return err
				} else if sub == notListed {
					is = notListed
				}
				return fs.SkipDir
			}
		}
		return nil
	})
	return is, err
}

// objects looks at every folder that is among the objects of dir, and notes all contents. A folder that isn't there although
// something leads to it has names that nobody can read any more.
func (k *keptSecrets) objects(ctx context.Context, dir string) (reading, error) {
	at := gitAt{dir: dir, folder: true}
	listed, _, err := runGit(ctx, at.command(ctx, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)"))
	if errors.Is(err, errUnclear) {
		return notListed, nil
	} else if err != nil {
		return notListed, err
	}
	var trees []string
	var heads strings.Builder // of versions, and tags
	there := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(listed, "\n"), "\n") {
		switch kind, object, _ := strings.Cut(line, " "); kind {
		case "blob":
			k.blobs[dir] = append(k.blobs[dir], object)
		case "tree":
			trees = append(trees, object)
			there[object] = true
		case "commit", "tag":
			heads.WriteString(object + "\n")
		case "":
		default:
			return notListed, nil
		}
	}
	found, missing := newSecrets(), false
	err = eachObject(ctx, at, heads.String(), func(_ string, _ int, body []byte) error {
		first, rest, _ := strings.Cut(string(body), "\n")
		what, object, _ := strings.Cut(first, " ")
		missing = missing || (what == "tree" || strings.HasPrefix(rest, "type tree\n")) && !there[object]
		return nil
	})
	if err == nil {
		err = found.find(ctx, at, trees, nil)
	}
	maps.Copy(k.files, found.files)
	for folder := range found.folders {
		missing = missing || !there[folder]
	}
	if errors.Is(err, errUnclear) || err == nil && missing {
		return readPart, nil
	}
	return readAll, err
}

// indexes looks at what is staged in a .git folder, or in the part of it that belongs to a checkout. An index can have another
// name for a moment, or because somebody has put it aside. all is false when one of them can't be read.
func (k *keptSecrets) indexes(ctx context.Context, dir string) (all bool, err error) {
	found, err := os.ReadDir(dir)
	if err != nil {
		return false, nil
	}
	all = true
	for _, d := range found {
		file := filepath.Join(dir, d.Name())
		if !d.Type().IsRegular() {
			all = all && d.Name() != "index"
			continue
		}
		if is, err := isIndex(file); err != nil {
			all = false
			continue
		} else if !is && d.Name() != "index" {
			continue
		}
		cmd := gitAt{dir: dir, folder: true}.command(ctx, "ls-files", "-z", "--stage")
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+file)
		staged, _, err := runGit(ctx, cmd)
		if errors.Is(err, errUnclear) {
			all = false
		} else if err != nil {
			return false, err
		}
		for _, line := range fields(staged) { // "100644 <object> 0\t<path>"
			head, p, _ := strings.Cut(line, "\t")
			if f := strings.Split(head, " "); len(f) == 3 {
				k.staged(p, f[0], f[1])
			} else {
				all = false
			}
		}
	}
	return all, nil
}

// isIndex reports whether a file begins like an index of Git.
func isIndex(file string) (bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head := make([]byte, 4)
	n, err := f.Read(head)
	if err == io.EOF {
		err = nil
	}
	return string(head[:n]) == "DIRC", err
}
