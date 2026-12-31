package harness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const copiedSession = "3b1f6c52-0d7a-4e19-9c84-5a2e7d10b6f3"

// sessionDisk is a config dir in which the folders -w and -a have the session's file in some way, or are links.
type sessionDisk struct {
	t   *testing.T
	dir string
}

const (
	olderText  = "one\n"
	newestText = "one\ntwo\n"
	byHandText = "one\nby hand\n"
)

// ways are all that a folder can have. other is the other folder. false: that makes no sense beside what the other one has.
var ways = map[string]func(d sessionDisk, folder, other string) bool{
	"nothing": func(sessionDisk, string, string) bool { return true },
	"older":   func(d sessionDisk, folder, _ string) bool { return d.put(folder, olderText) },
	"newest":  func(d sessionDisk, folder, _ string) bool { return d.put(folder, newestText) },
	"by hand": func(d sessionDisk, folder, _ string) bool { return d.put(folder, byHandText) },
	"second name": func(d sessionDisk, folder, other string) bool {
		return os.MkdirAll(d.path(folder), 0o755) == nil && os.Link(d.file(other), d.file(folder)) == nil
	},
	"link to the file": func(d sessionDisk, folder, other string) bool {
		return d.has(other) && os.MkdirAll(d.path(folder), 0o755) == nil && os.Symlink(d.file(other), d.file(folder)) == nil
	},
	"link to the folder": func(d sessionDisk, folder, other string) bool {
		return d.has(other) && os.Symlink(d.path(other), d.path(folder)) == nil
	},
	"link to an older one outside": func(d sessionDisk, folder, _ string) bool {
		return d.put("../outside"+folder, olderText) && os.Symlink(d.path("../outside"+folder), d.path(folder)) == nil
	},
	"link to one by hand outside": func(d sessionDisk, folder, _ string) bool {
		return d.put("../outside"+folder, byHandText) && os.Symlink(d.path("../outside"+folder), d.path(folder)) == nil
	},
}

func (d sessionDisk) path(folder string) string { return filepath.Join(d.dir, "projects", folder) }
func (d sessionDisk) file(folder string) string {
	return filepath.Join(d.path(folder), copiedSession+".jsonl")
}

func (d sessionDisk) has(folder string) bool {
	_, err := os.Stat(d.file(folder))
	return err == nil
}

func (d sessionDisk) put(folder, text string) bool {
	d.t.Helper()
	if err := os.MkdirAll(d.path(folder), 0o755); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(d.file(folder), []byte(text), 0o600); err != nil {
		d.t.Fatal(err)
	}
	return true
}

// files is all that lies on the disk, by its real place. inProjects is what an agent finds.
func (d sessionDisk) files() (all, inProjects map[string]string) {
	d.t.Helper()
	all, inProjects = map[string]string{}, map[string]string{}
	err := filepath.Walk(d.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		raw, _ := os.ReadFile(path)
		if info.Mode()&os.ModeSymlink != 0 {
			to, _ := os.Readlink(path)
			raw = []byte("-> " + to)
		}
		all[path] = string(raw)
		return nil
	})
	if err != nil {
		d.t.Fatal(err)
	}
	found, _ := filepath.Glob(d.file("*"))
	for _, path := range found {
		folder, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			d.t.Fatal(err)
		}
		raw, _ := os.ReadFile(path)
		inProjects[filepath.Join(folder, filepath.Base(path))] = string(raw)
	}
	return all, inProjects
}

// Whatever a computer has of a session, in whichever folders and behind whichever links: either one file is left and that is the
// newest, or nothing has changed. What somebody wrote by hand is never gone.
func TestNoSessionFileIsLost(t *testing.T) {
	origin := protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: copiedSession}
	acts := map[string]func(tgt target.ExecutionTarget, dir, cwd string) error{
		"comes back": func(tgt target.ExecutionTarget, dir, cwd string) error {
			f := &SessionFile{Harness: origin.Harness, ID: origin.SessionID, Data: []byte(newestText)}
			return WriteSessionFile(context.Background(), tgt, f, cwd, dir)
		},
		"goes on in another folder": func(tgt target.ExecutionTarget, dir, cwd string) error {
			o := origin
			o.ConfigDir, o.Cwd = dir, cwd
			return OneSessionFile(context.Background(), tgt, o)
		},
	}
	places := []struct {
		cwd    string
		linked bool // projects itself is a link
	}{
		{"/w", false}, {"/w", true}, {"/elsewhere", false},
		{"/W", false}, // a Mac takes it for /w. Claude Code names its folder after the disk, ton618 has what somebody typed.
	}
	for act, run := range acts {
		for _, at := range places {
			for w := range ways {
				t.Run(fmt.Sprintf("%s to %s, linked %v, has %s", act, at.cwd, at.linked, w), func(t *testing.T) {
					t.Parallel()
					for a := range ways {
						d := sessionDisk{t: t, dir: filepath.Join(t.TempDir(), "it's a dir")}
						if !d.have(w, a) {
							continue
						}
						if at.linked {
							if err := errors.Join(os.Rename(filepath.Join(d.dir, "projects"), filepath.Join(d.dir, "synced")),
								os.Symlink("synced", filepath.Join(d.dir, "projects"))); err != nil {
								t.Fatal(err)
							}
						}
						before, _ := d.files()
						err := run(target.NewLocalTarget(d.dir, "", nil), d.dir, at.cwd)
						after, left := d.files()
						for _, wrong := range lost(before, after, left, err, act == "comes back") {
							t.Errorf("%s: -w has %q, -a has %q, then %v and %q", wrong, w, a, err, left)
						}
					}
				})
			}
		}
	}
}

// have gives -w and -a what they have. false: the two don't go together.
func (d sessionDisk) have(w, a string) bool {
	if err := os.MkdirAll(filepath.Join(d.dir, "projects"), 0o755); err != nil {
		d.t.Fatal(err)
	}
	if strings.HasPrefix(w, "link to the") || w == "second name" { // these need the other one first
		return ways[a](d, "-a", "-w") && ways[w](d, "-w", "-a")
	}
	return ways[w](d, "-w", "-a") && ways[a](d, "-a", "-w")
}

// lost says what is wrong with the files that are left.
func lost(before, after, left map[string]string, err error, comesBack bool) (wrong []string) {
	if err != nil {
		if !errors.Is(err, ErrOtherSessionFile) && !errors.Is(err, ErrSessionFileNotFound) || !maps.Equal(before, after) {
			wrong = append(wrong, "not left as it was")
		}
		return wrong
	}
	kept := map[string]bool{}
	for _, text := range after {
		kept[text] = true
	}
	for path, text := range before {
		if !kept[text] && (text == newestText || !strings.HasPrefix(newestText, text)) {
			wrong = append(wrong, fmt.Sprintf("%s with %q is gone", path, text))
		}
	}
	if len(left) != 1 {
		wrong = append(wrong, "not one file")
	}
	for _, text := range left {
		if comesBack && text != newestText {
			wrong = append(wrong, "not the newest")
		}
	}
	return wrong
}
