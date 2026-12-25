package savedwork

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// secretPass is the last look before a save is written, and the only place that decides which contents it has. Everything that
// goes into a save goes through it: files, links, and the objects of every repository.
//
//  1. A content is secret when a secret-looking name leads to it anywhere in the workspace: on the disk, also in what is never
//     saved, in any version or index that Git has, in a submodule, in a checkout whose repository is elsewhere. No file and no
//     object with exactly that content is saved, whatever it is called and wherever it lies.
//  2. What can't be read or isn't understood is left out and named, and a save without it is never complete. Of a repository
//     with a part that can't be read, every content counts as secret. When not even its contents are known, or when a
//     secret-looking file can't be read, nothing of that checkout or folder is saved.
//  3. A content that was changed, by one byte or by packing it into an archive, is another one. Nobody looks for that.
//
// CheckSave does the same with what a save brings back. known are secret contents that nothing there calls so.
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
		if _, err := read(ctx, filepath.Join(dir, h.at), h.all); err != nil {
			return Inventory{}, err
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
		is := kept.state[filepath.Join(r.at, ".git")]
		if unread[r.Path] {
			is = notListed
		}
		why, err := r.leaveOut(ctx, secret, inGit, is)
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

// leaveOut takes every file and link that may not be saved out of the list, and names them.
func (l *FileList) leaveOut(secret map[string]bool) {
	unread := func(p string) bool {
		return slices.ContainsFunc(l.Unread, func(folder string) bool { return folder == "." || strings.HasPrefix(p, folder+"/") })
	}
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
		return object != "" || unread(e.Path)
	})
	l.contents, l.secret, l.locked, l.hidden = nil, nil, nil, nil
}

// leaveOut decides what a save has of the repository r. why is a reason to leave it out.
func (r *repository) leaveOut(ctx context.Context, secret, inGit map[string]bool, is reading) (why string, err error) {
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
	return "", nil
}

// nothingElse looks at a repository that a save has brought back: every object in it has to be one that the pass has seen.
func nothingElse(ctx context.Context, dir string) error {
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
	return nil
}
