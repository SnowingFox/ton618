package savedwork

import (
	"bytes"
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

// Clone are the starting points of one repository with all its worktrees. A save has everything that they lead to (git_data.go).
type Clone struct {
	Path      string     `json:"path"`               // of the folder that has the .git folder
	Format    string     `json:"format"`             // of the names of its objects: sha1 or sha256
	Doubtful  bool       `json:"doubtful,omitempty"` // one of the doubts is about it: a save has nothing of its Git data
	Refs      []Ref      `json:"refs,omitempty"`
	Stashes   []Stash    `json:"stashes,omitempty"` // the newest first
	Worktrees []Worktree `json:"worktrees"`
	// Pathless are names that lead to no commit but to a file or a folder. No path says what that is, so a save hasn't got it.
	Pathless []string `json:"pathless,omitempty"`
	// Secret are secret-looking paths in any version, in a stash or staged, and others with the same content. LeftOut are the
	// contents. A save has the commits and folders with these paths, and never the contents.
	Secret  []string `json:"secret,omitempty"`
	LeftOut []string `json:"leftOut,omitempty"`
}

// Ref is a branch, a tag or any other name for an object. Target: it only points to another name.
type Ref struct {
	Name   string `json:"name"`
	Object string `json:"object"`
	Target string `json:"target,omitempty"`
}

// saved reports whether a save has Git data of c. Not with a doubt: then nobody can say what is there. The files of its checkouts
// are saved all the same, by their own names.
func (c Clone) saved() bool { return !c.Doubtful }

// onlyNamed is what a save says about a repository that it leaves out: where it was.
func (c Clone) onlyNamed() Clone {
	out := Clone{Path: c.Path, Format: c.Format, Doubtful: true}
	for _, w := range c.Worktrees {
		out.Worktrees = append(out.Worktrees, Worktree{Path: w.Path})
	}
	return out
}

type Stash struct {
	Object  string `json:"object"`
	Message string `json:"message"`
}

// Worktree is one checkout. Branch is empty for a HEAD without a branch, Head for a branch without a commit. Staged is what is
// staged, as a folder.
type Worktree struct {
	Path   string `json:"path"`
	Head   string `json:"head,omitempty"`
	Branch string `json:"branch,omitempty"`
	Staged string `json:"staged,omitempty"`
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

// ReadGit looks at the repositories that a scan found in the workspace at dir. err: the look itself did not work.
func ReadGit(ctx context.Context, dir string, repositories []string) (GitState, error) {
	var g GitState
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return g, fmt.Errorf("open the workspace: %w", err)
	}
	leftOut := func(p, why string, trees []string) { // its files are saved, and nothing of its Git data
		g.doubt(p, why)
		c := Clone{Path: p, Doubtful: true}
		for _, t := range slices.Sorted(slices.Values(trees)) {
			c.Worktrees = append(c.Worktrees, Worktree{Path: t})
		}
		g.Clones = append(g.Clones, c)
	}
	clones := map[string][]string{} // the folder with the .git folder -> its worktrees
	for _, p := range repositories {
		common, ok, err := git(ctx, filepath.Join(dir, p), "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil && !errors.Is(err, errUnclear) {
			return g, err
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
		c, before := Clone{Path: main}, len(g.Doubts)
		if err := g.readClone(ctx, dir, &c, trees); errors.Is(err, errUnclear) {
			leftOut(main, "is a repository that Git can't read completely", trees)
			continue
		} else if err != nil {
			return g, err
		}
		if c.Doubtful = len(g.Doubts) > before; !c.saved() {
			c = c.onlyNamed()
		}
		g.Clones = append(g.Clones, c)
	}
	slices.SortFunc(g.Clones, func(a, b Clone) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(g.Doubts)
	return g, nil
}

func (g *GitState) readClone(ctx context.Context, dir string, c *Clone, trees []string) error {
	at, before := filepath.Join(dir, c.Path), len(g.Doubts)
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
		list, err := os.ReadFile(filepath.Join(at, ".git", "logs", "refs", "stash")) // Git skips one that is gone and says nothing
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errUnclear
		}
		if len(c.Stashes) == 0 || c.Stashes[0].Object != c.Refs[i].Object || len(c.Stashes) != bytes.Count(list, []byte("\n")) {
			g.doubt(c.Path, "has stashes whose list is lost")
		}
	}
	if odd {
		g.doubt(c.Path, "has a name that can't be saved")
	}
	own, remove, err := borrow(ctx, at, c.Format)
	if err != nil {
		return err
	}
	defer remove()
	if err := g.readWorktrees(ctx, dir, own, c, trees); err != nil || len(g.Doubts) > before {
		return err
	}
	if err := c.leavePathless(ctx, own); err != nil {
		return err
	}
	w, err := walk(ctx, own, *c)
	if err != nil {
		return err
	}
	if c.Secret, c.LeftOut = w.paths(), slices.Sorted(maps.Keys(w.leftOut)); w.lfs {
		g.doubt(c.Path, "keeps the content of files outside Git (LFS)")
	}
	return nil
}

// leavePathless takes the names out that lead to no commit.
func (c *Clone) leavePathless(ctx context.Context, own string) error {
	var objects []string
	for _, r := range c.Refs {
		objects = append(objects, r.Object)
	}
	leads, _, err := peel(ctx, own, objects)
	if err != nil {
		return err
	}
	c.Refs = slices.DeleteFunc(c.Refs, func(r Ref) bool {
		if leads[r.Object] != "" {
			return false
		}
		c.Pathless = append(c.Pathless, r.Name)
		return true
	})
	return nil
}

// readWorktrees reads every checkout of c. Git and the scan have to know the same ones.
func (g *GitState) readWorktrees(ctx context.Context, dir, own string, c *Clone, trees []string) error {
	out, _, err := git(ctx, filepath.Join(dir, c.Path), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	blocks := strings.Split(strings.TrimSuffix(out, "\x00\x00"), "\x00\x00")
	linked, err := os.ReadDir(filepath.Join(dir, c.Path, ".git", "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) || len(blocks) != 1+len(linked) {
		return errUnclear // Git leaves a damaged one out of its list
	}
	for _, block := range blocks {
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
		if err := g.readWorktree(ctx, dir, own, &w); err != nil {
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

func (g *GitState) readWorktree(ctx context.Context, dir, own string, w *Worktree) error {
	at := filepath.Join(dir, w.Path)
	part, _, err := git(ctx, at, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	for _, name := range unfinished {
		if _, err := os.Lstat(filepath.Join(strings.TrimSuffix(part, "\n"), name)); !errors.Is(err, fs.ErrNotExist) {
			g.doubt(w.Path, "has a Git operation that is not finished")
			break
		}
	}
	if names, _, err := git(ctx, at, "for-each-ref", "--count=1", "refs/worktree", "refs/bisect", "refs/rewritten"); err != nil {
		return err
	} else if names != "" {
		g.doubt(w.Path, "has names that only this worktree knows")
	}
	staged, problem, err := stagedFolder(ctx, own, at)
	if w.Staged = staged; problem != "" {
		g.doubt(w.Path, problem)
	}
	return err
}
