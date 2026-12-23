package cloudsync

import (
	"context"
	"io/fs"
	"path/filepath"
)

// A copy out of a sandbox names what it left out (TON-449). Without that, "no files" looked like "nothing changed".

const maxLeftOutNames = 200

// leaveOut notes a file or folder that the copy doesn't have. work: a person or an agent may have made it on purpose,
// so it can be what became of a file in an earlier copy. Ignored and secret files are only named: build output and logs
// lie there after most turns, and an undone change must not come back because of them.
func (s *Summary) leaveOut(name string, work bool) {
	if !s.names {
		return
	}
	s.Partial = s.Partial || work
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
			s.leaveOut(name, true)
			return nil
		}
		switch {
		case d.IsDir():
			if d.Name() == ".git" || rebuildable(d.Name()) || known[name+"/"] { // known: a repository inside, named already
				return fs.SkipDir
			}
		case !known[name] && !rebuildable(d.Name()):
			s.leaveOut(name, false)
		}
		return nil
	})
}

// rebuildable reports whether an ignored name is an installed package, a cache or an editor's leftover. Build output is
// not: a report can lie there.
func rebuildable(name string) bool {
	return name != "dist" && name != "build" && name != "target" && ignored(name)
}
