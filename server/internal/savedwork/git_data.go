package savedwork

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// A save never has anything of a .git folder as it lies there. Its Git data is built anew, in an empty repository of ours that
// only borrows the objects, and from named starting points: every branch, tag and other name, each HEAD, the stashes, and what
// is staged, written as a folder (Clone). So each content that goes in is reached through a path, and the path decides (walk).
// Logs, resolved conflicts, rerere, settings, hooks and marks on staged files are not in it.

// borrow makes that empty repository. It sees the objects of the one at at, and nothing else of it: no names, no settings, no
// shallow history. remove deletes it.
func borrow(ctx context.Context, at, format string) (own string, remove func(), err error) {
	objects, _, err := git(ctx, at, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err == nil && strings.Count(objects, "\n") != 1 { // a path in alternates is one line
		err = errUnclear
	}
	if err != nil {
		return "", nil, err
	}
	own, err = os.MkdirTemp("", "ton618-git-*")
	if err != nil {
		return "", nil, err
	}
	remove = func() { _ = os.RemoveAll(own) }
	_, _, err = git(ctx, own, "init", "-q", "--bare", "--template=", "--object-format="+format, "-b", "main", ".")
	if err == nil {
		err = os.WriteFile(filepath.Join(own, "objects", "info", "alternates"), []byte(objects), 0o600)
	}
	if err != nil {
		remove()
		return "", nil, err
	}
	return own, remove, nil
}

// stagedFolder writes what is staged in the checkout at at as a folder into our own repository and returns its name. problem
// says why there is none. A file that is only announced (git add -N) is not staged.
func stagedFolder(ctx context.Context, own, at string) (tree, problem string, err error) {
	empty, _, err := git(ctx, at, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return "", "", err
	}
	staged, _, err := git(ctx, at, "diff-index", "--cached", "--raw", "-z", "--no-abbrev", "--no-renames", "--ita-invisible-in-index",
		"--ignore-submodules=none", strings.TrimSpace(empty)) // a project can tell Git to be silent about its submodules
	if err != nil {
		return "", "", err
	}
	var list strings.Builder
	all := fields(staged)
	for i := 0; i < len(all); i += 2 { // ":000000 100644 <none> <object> A", and the path
		f := strings.Split(all[i], " ")
		switch {
		case len(f) != 5 || i+1 == len(all):
			return "", "", errUnclear
		case f[4] != "A":
			return "", "has a merge conflict", nil
		case f[1] == "160000":
			return "", "has submodules", nil
		}
		fmt.Fprintf(&list, "%s %s 0\t%s\x00", f[1], f[3], all[i+1])
	}
	if err := os.Remove(filepath.Join(own, "index")); err != nil && !os.IsNotExist(err) {
		return "", "", err
	}
	if _, err := gitInput(ctx, own, list.String(), "update-index", "-z", "--index-info"); err != nil {
		return "", "", err
	}
	tree, _, err = git(ctx, own, "write-tree", "--missing-ok")
	return strings.TrimSpace(tree), "", err
}

// walked is everything that the starting points of a repository lead to.
type walked struct {
	objects []string        // "<object> <name>", as pack-objects takes them
	secret  map[string]bool // every path of leftOut: "<folder>/" for all in a secret folder, others by their own name
	leftOut map[string]bool // their contents, which are not in objects
	lfs     bool            // a file is only a pointer, and its content is somewhere else
}

// walk goes from the starting points of c to every content. own is a repository that has their objects. A content is left out
// when a secret-looking path leads to it, in any version. errUnclear: something can't be read, so nobody knows what is there.
func walk(ctx context.Context, own string, c Clone) (walked, error) {
	w := walked{secret: map[string]bool{}, leftOut: map[string]bool{}}
	var names []string
	for _, r := range c.Refs {
		names = append(names, r.Object)
	}
	for _, s := range c.Stashes {
		names = append(names, s.Object)
	}
	folders := map[string]bool{}
	for _, t := range c.Worktrees {
		folders[t.Staged] = true
		if t.Head != "" {
			names = append(names, t.Head)
		}
	}
	commits, tags, err := peel(ctx, own, names)
	if err != nil {
		return w, err
	}
	starts := map[string]bool{}
	for _, name := range names {
		if commits[name] == "" {
			return w, errUnclear // readRefs leaves these out
		}
		starts[commits[name]] = true
	}
	w.objects = append(w.objects, tags...)
	if len(starts) > 0 {
		out, err := gitInput(ctx, own, strings.Join(slices.Sorted(maps.Keys(starts)), "\n"), "rev-list", "--stdin", "--format=tformat:%T")
		if err != nil {
			return w, err
		}
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n") // "commit <object>", and its folder
		for i := 0; i < len(lines); i += 2 {
			commit, ok := strings.CutPrefix(lines[i], "commit ")
			if !ok || i+1 == len(lines) || !objectName(commit) || !objectName(lines[i+1]) {
				return w, errUnclear
			}
			w.objects = append(w.objects, commit)
			folders[lines[i+1]] = true
		}
	}

	first := slices.Sorted(maps.Keys(folders))
	contents := map[string]string{} // and a name of each
	var trees []string
	err = eachPath(ctx, own, first, func(name, object string, secret bool) {
		if _, known := contents[object]; !known {
			contents[object] = name
		}
		if secret && !hidesNothing[object] {
			w.leftOut[object] = true
		}
	}, func(name, tree string) { trees = append(trees, tree); w.objects = append(w.objects, line(tree, name)) })
	if err != nil {
		return w, err
	}
	if len(w.leftOut) > 0 { // under every path, also a harmless one: whoever reads what is missing has to know
		if err := everyPlace(ctx, own, first, trees, w); err != nil {
			return w, err
		}
	}
	var ask []string
	for _, object := range slices.Sorted(maps.Keys(contents)) {
		if !w.leftOut[object] {
			ask = append(ask, object)
			w.objects = append(w.objects, line(object, contents[object]))
		}
	}
	w.lfs, err = readContents(ctx, own, ask)
	return w, err
}

// paths are the secret paths of w as they are after their way through JSON.
func (w walked) paths() []string {
	valid := map[string]bool{}
	for p := range w.secret {
		valid[strings.ToValidUTF8(p, "\ufffd")] = true
	}
	return slices.Sorted(maps.Keys(valid))
}

// line is one of walked.objects. The name only helps Git to find versions of one file.
func line(object, name string) string { return object + " " + strings.ReplaceAll(name, "\n", " ") }

// hidesNothing are the names of contents with nothing in them, whatever the path is. Many projects have some.
var hidesNothing = func() map[string]bool {
	names := map[string]bool{}
	for _, text := range []string{"", "\n", "{}", "{}\n", "[]", "[]\n"} {
		blob := []byte(fmt.Sprintf("blob %d\x00%s", len(text), text))
		names[fmt.Sprintf("%x", sha1.Sum(blob))], names[fmt.Sprintf("%x", sha256.Sum256(blob))] = true, true
	}
	return names
}()

// peel follows tags to what they are on. leads has the commit for each of these objects, or "" when it leads to something else.
// tags are all tags on the way to a commit.
func peel(ctx context.Context, own string, objects []string) (leads map[string]string, tags []string, err error) {
	kind, on := map[string]string{}, map[string]string{}
	for ask := objects; len(ask) > 0; {
		said, err := gitBatch(ctx, own, strings.Join(ask, "\n"), "--batch-check=%(objecttype) %(objectname)")
		if err != nil {
			return nil, nil, err
		}
		var read []string
		for _, l := range strings.Split(strings.TrimSuffix(string(said), "\n"), "\n") {
			k, object, _ := strings.Cut(l, " ")
			if object == "missing" {
				return nil, nil, errUnclear
			}
			if kind[object] == "" && k == "tag" {
				read = append(read, object)
			}
			kind[object] = k
		}
		ask = nil
		err = eachObject(ctx, own, strings.Join(read, "\n"), func(tag, _ string, _ int, body []byte) error {
			first, _, _ := strings.Cut(string(body), "\n")
			object, ok := strings.CutPrefix(first, "object ")
			if !ok || !objectName(object) {
				return errUnclear
			}
			on[tag] = object
			ask = append(ask, object)
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	leads = map[string]string{}
	way := map[string]bool{}
	for _, start := range objects {
		at := start
		for kind[at] == "tag" {
			at = on[at]
		}
		if leads[start] = ""; kind[at] == "commit" {
			leads[start] = at
			for at = start; kind[at] == "tag"; at = on[at] {
				way[at] = true
			}
		}
	}
	return leads, slices.Sorted(maps.Keys(way)), nil
}

// Whoever controls a sandbox can make folders that no disk takes. The server reads them too, so there is an end.
const (
	maxDepth     = 2048     // folders in each other. A path on Linux has at most 4096 bytes
	maxPathBytes = 64 << 20 // of all paths that everyPlace holds
)

// eachPath goes through these folders and all in them. The deny list looks at each name in a path by itself. So a folder that
// is at several places is gone through once in a secret place and once in another one, and each content is seen from both
// sides. file gets a content with its name, and folder each folder once.
func eachPath(ctx context.Context, own string, folders []string, file func(name, object string, secret bool), folder func(name, tree string)) error {
	type step struct {
		tree   string
		secret bool
	}
	var level []step
	seen, told := map[step]bool{}, map[string]bool{}
	enter := func(s step, name string) {
		if !seen[s] {
			seen[s] = true
			level = append(level, s)
		}
		if !told[s.tree] {
			told[s.tree] = true
			folder(name, s.tree)
		}
	}
	for _, tree := range folders {
		enter(step{tree: tree}, "")
	}
	for depth := 0; len(level) > 0; depth++ {
		if depth > maxDepth {
			return errUnclear
		}
		now := level
		level = nil
		var list strings.Builder
		for _, s := range now {
			list.WriteString(s.tree + "\n")
		}
		i := 0
		err := eachObject(ctx, own, list.String(), func(_, kind string, hash int, body []byte) error {
			s := now[i]
			if i++; kind != "tree" {
				return errUnclear
			}
			return eachEntry(body, hash, func(mode uint64, name, object string) error {
				secret := s.secret || cloudsync.IsSecretPath(name) // of a folder or a file, as on the disk (FileList.add)
				switch mode & 0o170000 {
				case 0o040000:
					enter(step{object, secret}, name)
				case 0o100000, 0o120000: // a file, or a link: its content is where it leads
					file(name, object, secret)
				case 0o160000: // a commit of another repository, by its name only
				default:
					return errUnclear
				}
				return nil
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// everyPlace finds all paths that lead to a content of w.leftOut, in every version. It goes only into folders that have one.
func everyPlace(ctx context.Context, own string, folders, trees []string, w walked) error {
	in := map[string][]string{} // a folder -> the folders that it is in
	has := map[string]bool{}
	err := eachObject(ctx, own, strings.Join(trees, "\n"), func(tree, _ string, hash int, body []byte) error {
		return eachEntry(body, hash, func(mode uint64, _, object string) error {
			if mode&0o170000 == 0o040000 {
				in[object] = append(in[object], tree)
			} else if w.leftOut[object] {
				has[tree] = true
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	for up := slices.Collect(maps.Keys(has)); len(up) > 0; {
		tree := up[len(up)-1]
		up = up[:len(up)-1]
		for _, above := range in[tree] {
			if !has[above] {
				has[above] = true
				up = append(up, above)
			}
		}
	}
	type place struct{ tree, path string }
	var level []place
	seen, bytes := map[place]bool{}, 0
	enter := func(p place) {
		if has[p.tree] && !seen[p] {
			seen[p] = true
			bytes += len(p.tree) + len(p.path)
			level = append(level, p)
		}
	}
	for _, tree := range folders {
		enter(place{tree: tree})
	}
	for depth := 0; len(level) > 0; depth++ {
		if depth > maxDepth {
			return errUnclear
		}
		now := level
		level = nil
		var list strings.Builder
		for _, p := range now {
			list.WriteString(p.tree + "\n")
		}
		i := 0
		err := eachObject(ctx, own, list.String(), func(_, _ string, hash int, body []byte) error {
			at := now[i]
			i++
			return eachEntry(body, hash, func(mode uint64, name, object string) error {
				if bytes > maxPathBytes {
					return errUnclear
				}
				p := strings.TrimPrefix(at.path+"/"+name, "/")
				switch folder := mode&0o170000 == 0o040000; {
				case folder && has[object] && cloudsync.IsSecretPath(p):
					w.secret[p+"/"] = true
				case folder:
					enter(place{object, p})
				case w.leftOut[object]:
					w.secret[p] = true
				}
				return nil
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// eachEntry reads a folder as Git keeps it: "<mode> <name>\0<object>", one after the other.
func eachEntry(body []byte, hash int, say func(mode uint64, name, object string) error) error {
	for len(body) > 0 {
		end := bytes.IndexByte(body, 0)
		if end < 0 || len(body)-end-1 < hash {
			return errUnclear
		}
		octal, name, named := strings.Cut(string(body[:end]), " ")
		mode, err := strconv.ParseUint(octal, 8, 32)
		if !named || err != nil || name == "" || name == "." || name == ".." || strings.EqualFold(name, ".git") || strings.Contains(name, "/") {
			return errUnclear
		}
		body = body[end+1:]
		if err := say(mode, name, hex.EncodeToString(body[:hash])); err != nil {
			return err
		}
		body = body[hash:]
	}
	return nil
}

// readContents looks that every one of these contents is there. lfs: one of them is only a pointer of Git LFS.
func readContents(ctx context.Context, own string, objects []string) (lfs bool, err error) {
	if len(objects) == 0 {
		return false, nil
	}
	said, err := gitBatch(ctx, own, strings.Join(objects, "\n"), "--batch-check=%(objecttype) %(objectsize) %(objectname)")
	if err != nil {
		return false, err
	}
	var small []string
	for _, l := range strings.Split(strings.TrimSuffix(string(said), "\n"), "\n") {
		f := strings.Split(l, " ")
		if len(f) != 3 || f[0] != "blob" {
			return false, errUnclear
		}
		if n, err := strconv.Atoi(f[1]); err != nil {
			return false, errUnclear
		} else if n <= maxPointer {
			small = append(small, f[2])
		}
	}
	err = eachObject(ctx, own, strings.Join(small, "\n"), func(_, _ string, _ int, body []byte) error {
		lfs = lfs || isPointer(body)
		return nil
	})
	return lfs, err
}

// nothingElse looks at a repository that a save has brought back: it has exactly the objects that a walk finds.
func nothingElse(ctx context.Context, dir string, c Clone) error {
	at := filepath.Join(dir, c.Path)
	w, err := walk(ctx, at, c)
	if err != nil {
		return err
	}
	found := map[string]bool{}
	for _, l := range w.objects {
		object, _, _ := strings.Cut(l, " ")
		found[object] = true
	}
	there, _, err := git(ctx, at, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")
	if err != nil {
		return err
	}
	for _, object := range strings.Fields(there) {
		if !found[object] {
			return fmt.Errorf("%w: no path leads to a part of its Git data", ErrNotTheSame)
		}
	}
	return nil
}
