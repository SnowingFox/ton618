package savedwork

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// gitNames is what may lie in a .git folder, or in the part of it that belongs to a worktree. Whatever else is there can be
// work that a save doesn't have: Git LFS keeps whole files there, a split index a part of what is staged.
//
// Known isn't saved. The settings can hold access data and the hooks are programs, so both stay out of a save on purpose.
var gitNames = []string{
	"HEAD", "refs", "packed-refs", "logs", "index", "objects", "worktrees", // what a save has of them is built anew (git_data.go)
	"config", "config.worktree", "hooks", "info", "description", "branches", // settings
	"gitdir", "commondir", "locked", // where a worktree is
	"ORIG_HEAD", "FETCH_HEAD", "REBASE_HEAD", "AUTO_MERGE", "COMMIT_EDITMSG", "gc.log", // left by a command that has ended
	"fsmonitor--daemon", "fsmonitor--daemon.ipc", "lfs", // tools; what LFS keeps is looked at one by one
	"CLAUDE_BASE",          // Claude Code's note of the commit that a worktree began with
	"cloud-base.json",      // ton618's own: what it copied into the sandbox
	"shallow",              // a doubt of its own (readClone)
	"rr-cache", "MERGE_RR", // how conflicts were resolved. A save doesn't have that, and says so
}

// readGitFolder looks at everything in the .git folder of the clone at p but the objects, which readHistory reads. It opens
// every file: Git says nothing about a branch in a folder that it can't read.
func (g *GitState) readGitFolder(ctx context.Context, p, gitDir string) error {
	unknown, lfs := "", false
	err := filepath.WalkDir(gitDir, func(at string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return errUnclear
		}
		rel, err := filepath.Rel(gitDir, at)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) == 3 && parts[0] == "worktrees" { // worktrees/<name>/HEAD and so on
			parts = parts[2:]
		}
		if len(parts) == 1 && rel != "." && rel != "worktrees" && !slices.Contains(gitNames, parts[0]) && !slices.Contains(unfinished, parts[0]) && unknown == "" {
			unknown = rel
		}
		lfs = lfs || len(parts) > 2 && parts[0] == "lfs" && parts[1] == "objects" && !d.IsDir()
		switch {
		case d.IsDir() && rel == "objects":
			return fs.SkipDir
		case !d.Type().IsRegular():
			return nil
		}
		f, err := os.Open(at)
		if err != nil {
			return errUnclear
		}
		return f.Close()
	})
	if unknown != "" {
		g.doubt(filepath.ToSlash(filepath.Join(p, ".git", unknown)), "is something that a save doesn't know")
	}
	if lfs {
		g.doubt(p, "keeps files in Git LFS")
	}
	return err
}
