package savedwork

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// secretPass is the last look before a save is written, and the only place that decides which contents it has. Everything that
// goes into a save goes through it: files, links, the index files of every checkout, and every object of every repository.
//
//  1. A content is secret when a secret-looking name leads to it anywhere in the workspace: on the disk, also in what is never
//     saved, in any version or index that Git has, in a submodule, in a checkout whose repository is elsewhere. Nothing with
//     exactly that content is saved, whatever it is called and wherever it lies.
//  2. What can't be read or isn't understood is left out and named, and a save without it is never complete. Of a repository
//     with a part that can't be read, every content counts as secret. When not even its contents are known, or when a folder or
//     a secret-looking file can't be read, nothing of that checkout or folder is saved: no file, and no repository with a
//     checkout in it (FileList.Unread).
//  3. A content that was changed, by one byte or by packing it into an archive, is another one. Nobody looks for that, nor for a
//     secret in a name or in the message of a commit.
//
// WriteSave looks at each content once more while it writes it. CheckSave does the same as here with what a save brings back.
// known are secret contents that nothing there calls so.
func secretPass(ctx context.Context, dir string, files FileList, g GitState, all []*repository, known []string) (Inventory, error) {
	kept := keptSecrets{secrets: newSecrets(), state: map[string]reading{}, blobs: map[string][]string{}}
	inGit, own := map[string]bool{}, map[*repository]map[string]bool{}
	for _, r := range all {
		own[r] = maps.Clone(r.history.secrets.files)
		maps.Copy(inGit, own[r])
	}
	unread := map[string]bool{}
	for _, p := range files.Repositories {
		is, err := kept.checkout(ctx, filepath.Join(dir, p), false)
		if err != nil {
			return Inventory{}, err
		}
		if is == notListed {
			unread[p] = true
		}
	}
	for _, h := range files.hidden { // nothing of them is saved, but they can know what is secret
		read := kept.checkout
		if h.bare {
			read = kept.folder
		}
		if is, err := read(ctx, filepath.Join(dir, h.at), h.all); err != nil {
			return Inventory{}, err
		} else if is != readAll && !h.bare {
			g.doubt(h.at, "has Git data that can't be read")
		}
	}
	for _, p := range files.locked {
		unread[around(p, files.Repositories)] = true
	}
	files.Unread = slices.Sorted(maps.Keys(unread))
	maps.Copy(inGit, kept.files)
	secret := maps.Clone(inGit)
	maps.Copy(secret, files.secret)
	for _, object := range known {
		secret[object] = true
	}

	files.leaveOut(secret)
	elsewhere := maps.Clone(secret)
	for _, r := range all {
		if !r.Doubtful && files.leavesOut(r.Clone) {
			g.doubt(r.Path, "has a checkout where something can't be read")
			r.Doubtful = true
		}
		why, err := r.leaveOut(ctx, dir, secret, inGit, kept.state[filepath.Join(r.at, ".git")])
		if err != nil {
			return Inventory{}, err
		} else if why != "" {
			g.doubt(r.Path, why)
			r.Doubtful = true
		}
		if !r.saved() {
			r.Clone = r.onlyNamed()
		} else {
			maps.DeleteFunc(elsewhere, func(object string, _ bool) bool { return own[r][object] }) // whoever reads the save finds these
		}
		g.Clones = append(g.Clones, r.Clone)
	}
	g.Elsewhere = slices.Sorted(maps.Keys(elsewhere))
	slices.SortFunc(g.Clones, func(a, b Clone) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(g.Doubts)
	return Inventory{Version: inventoryVersion, Files: files, Git: g}, nil
}

// around is the checkout that the file p lies in, or its folder when it is in none.
func around(p string, repositories []string) string {
	out := ""
	for _, r := range repositories {
		if (r == "." || strings.HasPrefix(p, r+"/")) && len(r) > len(out) {
			out = r
		}
	}
	if out == "" {
		out = path.Dir(p)
	}
	return out
}

// unread reports whether p lies in a folder of which nothing is saved.
func (l FileList) unread(p string) bool {
	return slices.ContainsFunc(l.Unread, func(folder string) bool {
		return folder == "." || p == folder || strings.HasPrefix(p, folder+"/")
	})
}

// leavesOut reports whether a repository has a checkout in such a folder. Its objects are the contents of that checkout.
func (l FileList) leavesOut(c Clone) bool {
	return l.unread(c.Path) || slices.ContainsFunc(c.Worktrees, func(w Worktree) bool { return l.unread(w.Path) })
}

// secrets are all contents that a save with this list may not have.
func (i Inventory) secrets() map[string]bool {
	out := map[string]bool{}
	for _, object := range i.Git.Elsewhere {
		out[object] = true
	}
	for _, c := range i.Git.Clones {
		for _, object := range c.LeftOut {
			out[object] = true
		}
	}
	return out
}

// leaveOut takes every file and link that may not be saved out of the list, and names them.
func (l *FileList) leaveOut(secret map[string]bool) {
	l.Entries = slices.DeleteFunc(l.Entries, func(e Entry) bool {
		if e.Kind == KindFolder {
			return false
		}
		content, looked := l.contents[e.Path]
		if !looked { // nobody has seen it, so it isn't saved
			l.doubt(e.Path, "can't be read")
			return true
		}
		object := content.among(secret)
		if object != "" {
			l.Copies = append(l.Copies, Copied{Path: e.Path, Object: object}) // in the order of the paths, like the entries
		}
		return object != "" || l.unread(e.Path)
	})
	l.contents, l.secret, l.locked, l.hidden = nil, nil, nil, nil
}

// leaveOut decides what a save has of the repository r. why is a reason to leave it out.
func (r *repository) leaveOut(ctx context.Context, dir string, secret, inGit map[string]bool, is reading) (why string, err error) {
	if r.Doubtful {
		return "", nil
	}
	if is != readAll {
		return unclear, nil
	}
	h := r.history
	if err := h.secrets.share(ctx, gitAt{dir: r.at}, h, r.Worktrees, secret); errors.Is(err, errUnclear) {
		return unclear, nil
	} else if err != nil {
		return "", err
	}
	if len(h.secrets.files) > 0 {
		r.Secret, r.LeftOut = slices.Sorted(maps.Keys(h.secrets.names)), slices.Sorted(maps.Keys(h.secrets.files))
	}
	if slices.ContainsFunc(h.missing, func(object string) bool { return !secret[object] }) {
		return unclear, nil
	}
	if slices.ContainsFunc(h.tagged, func(object string) bool { return secret[object] }) || slices.ContainsFunc(r.Refs, func(ref Ref) bool { return secret[ref.Object] }) {
		return "has a tag on a secret file", nil // Git makes no name for what isn't there
	}
	for object := range inGit {
		if (len(object) == 64) != (r.Format == "sha256") { // the same content has another name here
			return "has another format than a repository with secret files", nil
		}
	}
	return r.otherContents(ctx, dir, secret)
}

// otherContents looks at what a save has of the repository beside the versions of files, whose names say their content: the
// index files, and the versions, folders and tags themselves. None of them can be left out alone.
func (r *repository) otherContents(ctx context.Context, dir string, secret map[string]bool) (why string, err error) {
	if len(secret) == 0 {
		return "", nil
	}
	const has = "has Git data with the content of a secret file"
	for _, w := range r.Worktrees {
		index, err := indexFile(ctx, filepath.Join(dir, w.Path))
		if errors.Is(err, errUnclear) {
			return unclear, nil
		} else if err != nil {
			return "", err
		}
		if textName(string(index)).among(secret) != "" {
			return has, nil
		}
	}
	err = eachObject(ctx, gitAt{dir: r.at}, strings.Join(r.history.others, "\n"), func(_ string, _ int, body []byte) error {
		if textName(string(body)).among(secret) != "" {
			why = has
		}
		return nil
	})
	if errors.Is(err, errUnclear) {
		return unclear, nil
	}
	return why, err
}

// nothingElse looks at a repository that a save has brought back, for what secretPass can't see there: an object that nothing
// leads to, and the pack itself as a file.
func nothingElse(ctx context.Context, dir string, secret map[string]bool) error {
	listed, _, err := git(ctx, dir, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")
	if err != nil {
		return err
	}
	seen, _, err := everyObject(ctx, dir, "--no-object-names")
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, object := range seen {
		known[object] = true
	}
	for _, object := range strings.Fields(listed) {
		if !known[object] {
			return fmt.Errorf("%w: it has an object that nothing leads to", ErrNotTheSame)
		}
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".git"))
	if err != nil {
		return err
	}
	defer root.Close()
	packs, err := fs.Glob(root.FS(), "objects/pack/*.pack")
	for _, p := range packs {
		st, serr := root.Lstat(p)
		if serr != nil {
			return serr
		}
		_, _, content, serr := hashFile(root, p, st)
		if serr != nil {
			return serr
		}
		if content.among(secret) != "" {
			return fmt.Errorf("%w: its pack has the content of a secret file", ErrNotTheSame)
		}
	}
	return err
}
