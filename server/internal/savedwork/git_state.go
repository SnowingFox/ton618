package savedwork

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// Clone is Git's own state of one repository with all its worktrees. The objects themselves are in the pack of a save.
type Clone struct {
	Path     string  `json:"path"`               // of the folder that has the .git folder
	Format   string  `json:"format"`             // of the names of its objects: sha1 or sha256
	Doubtful bool    `json:"doubtful,omitempty"` // one of the doubts is about it
	Refs     []Ref   `json:"refs,omitempty"`
	Stashes  []Stash `json:"stashes,omitempty"` // the newest first
	// Logged are commits that only a log still names, as after a reset. A save brings them back in the log of HEAD, without
	// the words of the old logs: those can hold an address with a password.
	Logged    []string   `json:"logged,omitempty"`
	Worktrees []Worktree `json:"worktrees"`
	// LeftOut are the contents of secret files, anywhere in the history or staged, and what the repository has of the secret
	// files of another one. A save has every commit and never these, so it is not complete. Secret are the names that they have
	// here: on the deny list, or of a file with the same content.
	Secret  []string `json:"secret,omitempty"`
	LeftOut []string `json:"leftOut,omitempty"`
}

// Ref is a branch, a tag or any other name for an object. Target: it only points to another name.
type Ref struct {
	Name   string `json:"name"`
	Object string `json:"object"`
	Target string `json:"target,omitempty"`
}

// saved reports whether a save has the Git state of c. Not with a doubt: nothing could check what comes back. The files of its
// checkouts are saved all the same.
func (c Clone) saved() bool { return !c.Doubtful }

// onlyNamed is what a save says about a repository that it leaves out: where it was, and why. Not its branches, its staged
// files or the messages of its stashes, which would be all that is there of them.
func (c Clone) onlyNamed() Clone {
	out := Clone{Path: c.Path, Format: c.Format, Doubtful: c.Doubtful, Secret: c.Secret, LeftOut: c.LeftOut}
	for _, w := range c.Worktrees {
		out.Worktrees = append(out.Worktrees, Worktree{Path: w.Path})
	}
	return out
}

type Stash struct {
	Object  string `json:"object"`
	Message string `json:"message"`
}

// Worktree is one checkout. Branch is empty for a HEAD without a branch, Head for a branch without a commit.
type Worktree struct {
	Path   string       `json:"path"`
	Head   string       `json:"head,omitempty"`
	Branch string       `json:"branch,omitempty"`
	Index  []IndexEntry `json:"index,omitempty"`
}

// IndexEntry is a file as it is staged. Flag is H, or what ls-files -v says about a file that git doesn't look at, or N for
// one that is only announced (git add -N): its object is that of an empty file.
type IndexEntry struct {
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	Object string `json:"object"`
	Flag   string `json:"flag"`
}

// GitState is what Git keeps in a workspace.
type GitState struct {
	Clones []Clone  `json:"clones,omitempty"`
	Doubts []string `json:"doubts,omitempty"` // with one of them it proves nothing
}

// Same reports whether two looks found the same state. One with a doubt is like no other.
func (g GitState) Same(other GitState) bool {
	return len(g.Doubts) == 0 && len(other.Doubts) == 0 && reflect.DeepEqual(g.Clones, other.Clones)
}

func (g *GitState) doubt(p, why string) { g.Doubts = append(g.Doubts, fmt.Sprintf("%q %s", p, why)) }

// readRepository is one repository while all of them are read. Only then it is known what is secret.
type readRepository struct {
	Clone
	at      string // the folder where Git reads it
	history history
}

// readGit looks at the repositories that a scan found in the workspace at dir. known are contents that are secret, but nothing
// in these repositories says so. secret are all of them. err: the look itself did not work.
func readGit(ctx context.Context, dir string, repositories, known []string) (g GitState, secret map[string]bool, err error) {
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return g, nil, fmt.Errorf("open the workspace: %w", err)
	}
	var all []*readRepository
	// leftOut is one that a save doesn't have, but its files are saved.
	leftOut := func(p, why string, trees []string) {
		g.doubt(p, why)
		r := &readRepository{Clone: Clone{Path: p, Doubtful: true}, at: filepath.Join(dir, p)}
		for _, t := range slices.Sorted(slices.Values(trees)) {
			r.Worktrees = append(r.Worktrees, Worktree{Path: t})
		}
		r.history = readDamaged(ctx, r.at)
		all = append(all, r)
	}
	clones := map[string][]string{} // the folder with the .git folder -> its worktrees
	for _, p := range repositories {
		common, ok, err := git(ctx, filepath.Join(dir, p), "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil && !errors.Is(err, errUnclear) {
			return g, nil, err
		}
		if err != nil || !ok {
			leftOut(p, "is a repository that Git can't read", []string{p})
			continue
		}
		// Its history has to be in a .git folder that the scan found too, or nothing here says what is in it.
		main, err := filepath.Rel(dir, filepath.Dir(strings.TrimSuffix(common, "\n")))
		st, serr := os.Lstat(filepath.Join(dir, main, ".git"))
		if err != nil || serr != nil || !st.IsDir() || filepath.Base(strings.TrimSuffix(common, "\n")) != ".git" || !slices.Contains(repositories, main) {
			leftOut(p, "has its history in another place", []string{p})
			continue
		}
		clones[main] = append(clones[main], p)
	}
	for main, trees := range clones {
		r, before := &readRepository{Clone: Clone{Path: main}, at: filepath.Join(dir, main)}, len(g.Doubts)
		if err := g.readClone(ctx, dir, r, trees); errors.Is(err, errUnclear) {
			leftOut(main, unclear, trees) // half of its state would only mislead
			continue
		} else if err != nil {
			return g, nil, err
		}
		r.Doubtful = len(g.Doubts) > before
		all = append(all, r)
	}
	secret = map[string]bool{}
	for _, object := range known {
		secret[object] = true
	}
	for _, r := range all {
		maps.Copy(secret, r.history.secrets.files)
	}
	for _, r := range all {
		if err := g.leaveOut(ctx, r, secret); err != nil {
			return g, nil, err
		}
		if !r.saved() {
			r.Clone = r.onlyNamed()
		}
		g.Clones = append(g.Clones, r.Clone)
	}
	slices.SortFunc(g.Clones, func(a, b Clone) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(g.Doubts)
	return g, secret, nil
}

const unclear = "is a repository that Git can't read completely"

// leaveOut decides what a save has of the repository r without the contents that are secret.
func (g *GitState) leaveOut(ctx context.Context, r *readRepository, secret map[string]bool) error {
	doubt := func(why string) {
		g.doubt(r.Path, why)
		r.Doubtful = true
	}
	h, is := r.history, func(object string) bool { return secret[object] }
	if err := h.secrets.share(ctx, r.at, h, r.Worktrees, secret); err != nil {
		if !errors.Is(err, errUnclear) {
			return err
		}
		if !r.Doubtful {
			doubt(unclear)
		}
	}
	if len(h.secrets.files) > 0 { // only empty files have no content that could be secret
		r.Secret, r.LeftOut = slices.Sorted(maps.Keys(h.secrets.names)), slices.Sorted(maps.Keys(h.secrets.files))
	}
	if r.Doubtful {
		return nil
	}
	if slices.ContainsFunc(h.missing, func(object string) bool { return !secret[object] }) {
		doubt(unclear)
	}
	if slices.ContainsFunc(h.tagged, is) || slices.ContainsFunc(r.Refs, func(ref Ref) bool { return is(ref.Object) }) { // Git makes no name for what isn't there
		doubt("has a tag on a secret file")
	}
	for object := range secret {
		if (len(object) == 64) != (r.Format == "sha256") { // the same content has another name here
			doubt("has another format than a repository with secret files")
			break
		}
	}
	return nil
}

func (g *GitState) readClone(ctx context.Context, dir string, r *readRepository, trees []string) error {
	c, at := &r.Clone, r.at
	if err := g.readGitFolder(ctx, c.Path, filepath.Join(at, ".git")); err != nil {
		return err
	}
	format, _, err := git(ctx, at, "rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	c.Format = strings.TrimSpace(format)
	shallow, _, err := git(ctx, at, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	if strings.TrimSpace(shallow) != "false" {
		g.doubt(c.Path, "has only a part of its history")
	}
	if _, partial, err := git(ctx, at, "config", "--get-regexp", `^(remote\..*\.(promisor|partialclonefilter)|extensions\.partialclone)$`); err != nil {
		return err
	} else if partial {
		g.doubt(c.Path, "has only a part of its files")
	}
	if _, err := os.Lstat(filepath.Join(at, ".git", "info", "grafts")); !errors.Is(err, fs.ErrNotExist) {
		g.doubt(c.Path, "has a changed history (grafts)")
	}
	refs, _, err := git(ctx, at, "for-each-ref", "--format=%(refname)%09%(objectname)%09%(symref)") // no name has a tab
	if err != nil {
		return err
	}
	odd := false // a name that would be another one after its way to the server
	for _, line := range strings.Split(strings.TrimSuffix(refs, "\n"), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 3 {
			c.Refs = append(c.Refs, Ref{Name: f[0], Object: f[1], Target: f[2]})
			odd = odd || !utf8.ValidString(line)
		} else if line != "" {
			return errUnclear
		}
	}
	if i := slices.IndexFunc(c.Refs, func(r Ref) bool { return r.Name == "refs/stash" }); i >= 0 {
		stashes, _, err := git(ctx, at, "log", "-z", "-g", "--format=%H%x09%gs", "refs/stash", "--")
		if err != nil {
			return err
		}
		for _, s := range fields(stashes) {
			object, message, _ := strings.Cut(s, "\t")
			c.Stashes = append(c.Stashes, Stash{Object: object, Message: message})
			odd = odd || !utf8.ValidString(message)
		}
		if len(c.Stashes) == 0 || c.Stashes[0].Object != c.Refs[i].Object {
			g.doubt(c.Path, "has stashes whose list is lost")
		}
	}
	if odd {
		g.doubt(c.Path, "has a name that can't be saved")
	}
	if c.Logged, err = onlyLogged(ctx, at, c.Stashes); err != nil {
		return err
	}
	if err := g.readWorktrees(ctx, dir, c, trees); err != nil {
		return err
	}
	r.history, err = readHistory(ctx, at, c.Worktrees)
	if r.history.elsewhere {
		g.doubt(c.Path, "keeps the content of files outside Git (LFS)")
	}
	return err
}

// onlyLogged are the commits that a log names, and that no name, no checkout and no stash leads to.
func onlyLogged(ctx context.Context, at string, stashes []Stash) ([]string, error) {
	args := []string{"rev-list", "--reflog", "--not", "--all"}
	for _, s := range stashes {
		args = append(args, s.Object)
	}
	alone, _, err := git(ctx, at, args...)
	if err != nil || alone == "" {
		return nil, err
	}
	named, _, err := git(ctx, at, "rev-list", "--no-walk=unsorted", "--reflog") // it fails when there is no log at all
	if err != nil {
		return nil, err
	}
	unreached := map[string]bool{}
	for _, c := range strings.Fields(alone) {
		unreached[c] = true
	}
	out := slices.DeleteFunc(strings.Fields(named), func(c string) bool { return !unreached[c] })
	slices.Sort(out)
	return slices.Compact(out), nil
}

// readWorktrees reads every checkout of c. Git and the scan have to know the same ones.
func (g *GitState) readWorktrees(ctx context.Context, dir string, c *Clone, trees []string) error {
	out, _, err := git(ctx, filepath.Join(dir, c.Path), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for _, block := range strings.Split(strings.TrimSuffix(out, "\x00\x00"), "\x00\x00") {
		w := Worktree{}
		for _, line := range strings.Split(block, "\x00") {
			switch key, value, _ := strings.Cut(line, " "); key {
			case "worktree":
				if w.Path, err = filepath.Rel(dir, value); err != nil {
					return errUnclear
				}
			case "HEAD":
				if strings.Trim(value, "0") != "" {
					w.Head = value
				}
			case "branch":
				w.Branch = value
			}
		}
		if !slices.Contains(trees, w.Path) {
			g.doubt(c.Path, fmt.Sprintf("has a worktree that is not in the workspace: %q", w.Path))
			continue
		}
		if err := g.readWorktree(ctx, dir, &w); err != nil {
			return err
		}
		c.Worktrees = append(c.Worktrees, w)
	}
	for _, p := range trees {
		if !slices.ContainsFunc(c.Worktrees, func(w Worktree) bool { return w.Path == p }) {
			g.doubt(p, "is a worktree that its repository doesn't know")
		}
	}
	slices.SortFunc(c.Worktrees, func(a, b Worktree) int { return strings.Compare(a.Path, b.Path) })
	return nil
}

// unfinished are the files of a git operation that somebody has begun. A save doesn't have them.
var unfinished = []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "rebase-merge", "rebase-apply", "sequencer"}

func (g *GitState) readWorktree(ctx context.Context, dir string, w *Worktree) error {
	at := filepath.Join(dir, w.Path)
	own, _, err := git(ctx, at, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	for _, name := range unfinished {
		if _, err := os.Lstat(filepath.Join(strings.TrimSuffix(own, "\n"), name)); !errors.Is(err, fs.ErrNotExist) {
			g.doubt(w.Path, "has a Git operation that is not finished")
			break
		}
	}
	if own, _, err := git(ctx, at, "for-each-ref", "--count=1", "refs/worktree", "refs/bisect", "refs/rewritten"); err != nil {
		return err
	} else if own != "" {
		g.doubt(w.Path, "has names that only this worktree knows")
	}
	index, _, err := git(ctx, at, "ls-files", "-z", "--stage", "-v")
	if err != nil {
		return err
	}
	// Compared with an empty folder, everything that is staged is new. An announced file is not there.
	empty, _, err := git(ctx, at, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return err
	}
	names, _, err := git(ctx, at, "diff-index", "--cached", "--ita-invisible-in-index", "--no-renames", "--name-only", "-z", strings.TrimSpace(empty))
	if err != nil {
		return err
	}
	staged := map[string]bool{}
	for _, p := range fields(names) {
		staged[p] = true
	}
	conflict, submodule, odd := false, false, false
	for _, line := range fields(index) { // "H 100644 <object> 0\t<path>"
		head, p, ok := strings.Cut(line, "\t")
		f := strings.Split(head, " ")
		if !ok || len(f) != 4 {
			return errUnclear
		}
		conflict, submodule, odd = conflict || f[3] != "0", submodule || f[1] == "160000", odd || !utf8.ValidString(p)
		if !staged[p] {
			f[0] = "N"
		}
		w.Index = append(w.Index, IndexEntry{Path: p, Mode: f[1], Object: f[2], Flag: f[0]})
	}
	if conflict {
		g.doubt(w.Path, "has a merge conflict")
	}
	if odd {
		g.doubt(w.Path, "has a staged name that can't be saved")
	}
	if submodule {
		g.doubt(w.Path, "has submodules")
	}
	return nil
}
