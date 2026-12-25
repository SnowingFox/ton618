package savedwork

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// secrets are the secret files in the objects of one repository. Everything else that is in the history can be saved without
// them: the commits keep their names, and Git only can't show or push these files.
//
// A content is what is secret, not a name. Wherever it is in the workspace, it is left out: in the versions of another
// repository, and in every file (FileList.leaveOut).
type secrets struct {
	names map[string]bool // of the files, and of folders with a "/" behind them
	files map[string]bool // their contents
	trees map[string]bool // folders that lie in a secret one
}

func newSecrets() secrets { return secrets{map[string]bool{}, map[string]bool{}, map[string]bool{}} }

// noContent are the Git names of files that hide nothing, whatever they are called. Many projects have some, and every file with
// the content of a secret one is left out.
var noContent = func() map[string]bool {
	names := map[string]bool{}
	for _, text := range []string{"", "\n", "{}", "{}\n", "[]", "[]\n"} {
		h := newBlobHash(int64(len(text)))
		_, _ = io.WriteString(h, text)
		n := h.name()
		names[hex.EncodeToString(n.sha1[:])], names[hex.EncodeToString(n.sha256[:])] = true, true
	}
	return names
}()

func (s secrets) add(name, object string) {
	if !noContent[object] {
		s.files[object] = true
		s.name(name)
	}
}

// name notes a name as it is after its way through JSON.
func (s secrets) name(name string) { s.names[strings.ToValidUTF8(name, "\ufffd")] = true }

// secretPart is the part of a path that the deny list is about, "" when it has none.
func secretPart(p string) string {
	parts := strings.Split(p, "/")
	for _, folder := range parts[:len(parts)-1] {
		if cloudsync.IsSecretPath(folder + "/x") { // the deny list asks some questions only about the last name of a path
			return folder + "/"
		}
	}
	if last := parts[len(parts)-1]; cloudsync.IsSecretPath(last) {
		return last
	}
	return ""
}

// find looks at these folders of the history and at what is staged.
func (s secrets) find(ctx context.Context, dir string, trees []string, worktrees []Worktree) error {
	var inside []string // folders in a secret one that nobody has read yet
	enter := func(tree string) {
		if !s.trees[tree] {
			s.trees[tree] = true
			inside = append(inside, tree)
		}
	}
	all := strings.Join(trees, "\n")
	err := eachEntry(ctx, dir, all, func(_ string, e treeEntry) {
		switch {
		case e.folder && cloudsync.IsSecretPath(e.name+"/x"):
			s.name(e.name + "/")
			enter(e.object)
		case !e.folder && cloudsync.IsSecretPath(e.name):
			s.add(e.name, e.object)
		}
	})
	for err == nil && len(inside) > 0 {
		next := strings.Join(inside, "\n")
		inside = nil
		err = eachEntry(ctx, dir, next, func(_ string, e treeEntry) {
			if e.folder {
				enter(e.object)
			} else if !noContent[e.object] {
				s.files[e.object] = true
			}
		})
	}
	if err != nil {
		return err
	}
	for _, w := range worktrees {
		for _, e := range w.Index {
			if part := secretPart(e.Path); part != "" && e.Mode != submodule {
				s.add(part, e.Object)
			}
		}
	}
	return nil
}

// share finds what the repository has of contents that are secret anywhere in the workspace, also under harmless names: whoever
// reads what is missing has to know about those too.
func (s secrets) share(ctx context.Context, dir string, h history, worktrees []Worktree, everywhere map[string]bool) error {
	if len(everywhere) == 0 {
		return nil
	}
	for _, w := range worktrees {
		for _, e := range w.Index {
			if everywhere[e.Object] && secretPart(e.Path) == "" {
				s.add(path.Base(e.Path), e.Object)
			}
		}
	}
	return eachEntry(ctx, dir, strings.Join(h.trees, "\n"), func(tree string, e treeEntry) {
		switch {
		case s.trees[tree] && !h.roots[tree]: // the name of its folder says it
		case e.folder && s.trees[e.object] && !cloudsync.IsSecretPath(e.name+"/x"):
			s.name(e.name + "/")
		case !e.folder && everywhere[e.object]:
			s.add(e.name, e.object)
		}
	})
}

// leaveOut takes the files and links with one of these contents out of the list and names them.
func (l *FileList) leaveOut(everywhere map[string]bool) {
	l.Entries = slices.DeleteFunc(l.Entries, func(e Entry) bool {
		object := ""
		if e.Kind != KindFolder {
			object = l.contents[e.Path].among(everywhere)
		}
		if object != "" {
			l.Copies = append(l.Copies, Copied{Path: e.Path, Object: object}) // in the order of the paths, like the entries
		}
		return object != ""
	})
}

// submodule is the mode of a name for a commit of another repository.
const submodule = "160000"

type treeEntry struct {
	name, object string
	folder       bool
}

// eachEntry says what is in these folders of the history, but submodules.
func eachEntry(ctx context.Context, dir, trees string, say func(tree string, e treeEntry)) error {
	return eachObject(ctx, dir, trees, func(tree string, hash int, body []byte) error {
		for len(body) > 0 { // "<mode> <name>\0<object>", one after the other
			entry, rest, ok := bytes.Cut(body, []byte{0})
			mode, name, named := strings.Cut(string(entry), " ")
			if !ok || !named || len(rest) < hash {
				return errUnclear
			}
			if mode != submodule {
				say(tree, treeEntry{name: name, object: hex.EncodeToString(rest[:hash]), folder: mode == "40000"})
			}
			body = rest[hash:]
		}
		return nil
	})
}
