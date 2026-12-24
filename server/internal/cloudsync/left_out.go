package cloudsync

import (
	"context"
	"io/fs"
	"path/filepath"
)

// A copy out of a sandbox names what it left out (TON-449). Without that, nobody heard about it.

const maxLeftOutNames = 200

// leaveOut notes a file or folder that the copy doesn't have.
func (s *Summary) leaveOut(name string) {
	if !s.names {
		return
	}
	s.LeftOutCount++
	if len(s.LeftOut) < maxLeftOutNames {
		s.LeftOut = append(s.LeftOut, name)
	}
}

// nameUnlisted walks the folder for what git's list of its files doesn't have: ignored files, and folders that can't be
// read. Installed packages and caches are not named.
func (s *Summary) nameUnlisted(ctx context.Context, dir string, listed []string) error {
	if !s.names {
		return nil
	}
	known := make(map[string]bool, len(listed))
	for _, p := range listed {
		known[p] = true
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil || rel == "." {
			return err
		}
		name := filepath.ToSlash(rel)
		if err != nil {
			if d != nil && d.IsDir() {
				name += "/"
			}
			s.leaveOut(name)
			return nil
		}
		switch {
		case d.IsDir():
			if d.Name() == ".git" || rebuildable(d.Name()) || known[name+"/"] { // known: a repository inside, named already
				return fs.SkipDir
			}
		case !known[name] && !rebuildable(d.Name()):
			s.leaveOut(name)
		}
		return nil
	})
}

// rebuildable reports whether an ignored name is an installed package, a cache or an editor's leftover. Build output is
// not: a report can lie there.
func rebuildable(name string) bool {
	return name != "dist" && name != "build" && name != "target" && ignored(name)
}
