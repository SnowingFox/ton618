package cloudsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

// GitReturn is for a device: Git work goes back into the folder it left (TON-372). No file of the person's is ever written over.
// The new files are complete beside the index before anything changes. Then each old one is moved away, not copied, and the new
// one is linked to its place, which fails when somebody has made a file there meanwhile. Everything is checked afterwards, also
// what has to be gone. When a step fails, the very same files go back to their places. A program that had one open can write to it
// at any time, so the moved ones are never deleted (git_return_kept.go).
const GitReturn = "git_return"

// Returned is how that ended. Neither Stayed nor Unsure: the work is in the folder.
type Returned struct {
	// Kept is where files are that it took out of the folder, "" when there are none: the ones it replaced or deleted, or with
	// Stayed the new ones that were there for a moment.
	Kept string `json:"kept,omitempty"`
	// Stayed is why the folder is exactly as it was.
	Stayed string `json:"stayed,omitempty"`
	// Unsure: it is neither as before nor complete, or nobody knows. It says where the files from before are.
	Unsure string `json:"unsure,omitempty"`
}

const (
	// On the device: how long it may work, and then undo. Together less than a device has for a request (node.OnDevice).
	returnTime       = 60 * time.Second
	undoTime         = 30 * time.Second
	maxReturnChanges = 20000
)

// stays is a reason to leave the folder as it is, in words for the person.
type stays string

func (s stays) Error() string { return string(s) }

// GiveBack sends the work and what left to the device, which puts the work into the folder. Whatever fails before the device
// begins has changed nothing. After that only its answer counts.
func GiveBack(ctx context.Context, call Call, blobs blobstore.Store, workKey, leftKey string, req Request) Returned {
	req.Kind = GitReturn
	begun := false
	watch := func(ctx context.Context, q Request) (Response, error) {
		if q.Action == "finish" {
			begun = true
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), returnTime+undoTime+20*time.Second) // it goes on there in any case
			defer cancel()
			return call(c, q)
		}
		return call(ctx, q)
	}
	resp, err := PushToNode(ctx, watch, blobs, workKey, leftKey, req)
	switch {
	case err != nil && !begun:
		return Returned{Stayed: "the work couldn't be sent to it"}
	case err != nil || resp.Returned == nil:
		return Returned{Unsure: "there was no answer. If it had begun, the files from before are in .git/ton618-return-… there"}
	}
	return *resp.Returned
}

type gitFile struct {
	sha  string // "" = there is no such file
	exec bool
}

type gitChange struct {
	path          string
	before, after gitFile
	moved, placed bool
	lost          bool // it couldn't be put back
}

type gitReturn struct {
	g            git
	dir, stage   string // stage is a folder beside the index, on the same disk
	index, ref   string
	left, work   string // commits: the files, on the index, on the commit that is checked out
	head, next   string
	changes      []*gitChange
	made         []string // folders
	emptied      []madeDir
	locked, refd bool
	step         func(step, path string) error // for tests: it is told what happens next
}

type madeDir struct {
	path string
	mode fs.FileMode
}

// returnInto does it for the checkout at dir. deleted is what the sandbox says it deleted: no other file is deleted here.
func returnInto(ctx context.Context, dir, workFile, leftFile string, q Request) Returned {
	return returnSteps(ctx, dir, workFile, leftFile, q, func(string, string) error { return nil })
}

func returnSteps(ctx context.Context, dir, workFile, leftFile string, q Request, step func(step, path string) error) Returned {
	// Once begun it goes on to its end, also without a connection.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), returnTime)
	defer cancel()
	w := &gitReturn{g: git{ctx: ctx, dir: dir}, dir: dir, step: step}
	defer w.unlock()
	err := w.prepare(workFile, leftFile, q)
	if err == nil {
		if err = w.write(); err == nil {
			_ = w.step("end", "")
			if late := w.written(); late != "" { // too late to undo it. All of it stays in the stage.
				return Returned{Unsure: late}
			}
			return Returned{Kept: w.keep("old")}
		}
		if lost := w.undo(); lost > 0 {
			return Returned{Unsure: fmt.Sprintf("%d of its files couldn't be put back. The ones from before are in %s", lost, w.stage)}
		}
	}
	out, why := Returned{Stayed: "it couldn't be changed", Kept: w.keep("new")}, stays("")
	if errors.As(err, &why) {
		out.Stayed = string(why)
	}
	return out
}

func (w *gitReturn) at(p string) string { return filepath.Join(w.dir, filepath.FromSlash(p)) }
func (w *gitReturn) kept(kind string, i int) string {
	return filepath.Join(w.stage, kind, strconv.Itoa(i))
}

// prepare looks at everything, and writes only into .git.
func (w *gitReturn) prepare(workFile, leftFile string, q Request) error {
	gitDir, err := w.g.cmd("rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	if w.index, err = w.g.cmd("rev-parse", "--path-format=absolute", "--git-path", "index"); err != nil {
		return err
	}
	if w.stage, err = os.MkdirTemp(gitDir, stagePrefix); err != nil {
		return stays("its .git folder can't be written")
	}
	w.ref = "refs/ton618/return/" + strings.TrimPrefix(filepath.Base(w.stage), stagePrefix)
	for _, d := range []string{"old", "new", "undone"} {
		if err := os.Mkdir(filepath.Join(w.stage, d), 0o700); err != nil {
			return err
		}
	}
	for name, file := range map[string]string{"left": leftFile, "work": workFile} {
		if _, err := w.g.cmd("-c", "gc.auto=0", "-c", "maintenance.auto=false", "fetch", "-q", "--no-tags", "--no-recurse-submodules", file, "+"+overlayRef+":"+w.ref+"/"+name); err != nil {
			return stays("what left it can't be read any more")
		}
	}
	for v, rev := range map[*string]string{&w.left: "left", &w.work: "work", &w.head: "left^^", &w.next: "work^^"} {
		if *v, err = w.g.cmd("rev-parse", "--verify", w.ref+"/"+rev+"^{commit}"); err != nil {
			return err
		}
	}
	if err := w.lock(); err != nil {
		return err
	}
	if err := w.asItLeft(q.Branch); err != nil {
		return err
	}
	if err := w.plan(q.Deleted); err != nil {
		return err
	}
	return w.stageFiles()
}

// lock takes the lock that every git command takes before it changes the index.
func (w *gitReturn) lock() error {
	f, err := os.OpenFile(w.index+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return stays("another Git command runs there")
	}
	w.locked = true
	return f.Close()
}

// asItLeft: the same branch and commit as then, the same is staged, and Git looks at every file.
func (w *gitReturn) asItLeft(branch string) error {
	if now, err := w.g.cmd("symbolic-ref", "-q", "HEAD"); err != nil || branch == "" || now != "refs/heads/"+branch {
		return stays("another branch is checked out")
	}
	if now, err := w.g.cmd("rev-parse", "--verify", "HEAD"); err != nil || now != w.head {
		return stays("another commit is checked out")
	}
	if err := w.g.unfinished(); err != nil {
		return stays("a merge, rebase or similar isn't finished there")
	}
	if _, err := w.g.cmd("merge-base", "--is-ancestor", w.head, w.next); err != nil {
		return stays("its commits were rewritten in the cloud")
	}
	// Git takes the lock itself for this, so it looks at a copy.
	seen := filepath.Join(w.stage, "index-before")
	if err := copyTo(w.index, seen); err != nil {
		return err
	}
	g := w.with(seen)
	tree, err := g.cmd("write-tree")
	if want, werr := w.g.cmd("rev-parse", w.head+"^{tree}"); err != nil || werr != nil {
		return stays("what is staged can't be read")
	} else if want, werr = w.g.cmd("rev-parse", w.left+"^^{tree}"); werr != nil || tree != want {
		return stays("something else is staged")
	}
	files, err := g.names("ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	for _, f := range files {
		if f != "" && (f[0] == 'S' || f[0] >= 'a' && f[0] <= 'z') { // the index is written anew, which would lose these marks
			return stays("Git is told there not to look at some files")
		}
	}
	if mode, err := w.g.cmd("config", "--bool", "core.fileMode"); err == nil && mode == "false" {
		return stays("Git doesn't see the rights of its files")
	}
	return nil
}

func (w *gitReturn) with(index string) git {
	g := w.g
	g.env = append(slices.Clone(g.env), "GIT_INDEX_FILE="+index)
	return g
}

// plan lists what changes, and checks that it can be done before anything is.
func (w *gitReturn) plan(deleted []string) error {
	raw, err := w.g.names("diff-tree", "-r", "--raw", "-z", "--no-renames", "--no-abbrev", w.left, w.work, "--")
	if err != nil {
		return err
	}
	if len(raw)%2 != 0 || len(raw)/2 > maxReturnChanges {
		return stays("too much has changed")
	}
	gone, goes, attrs := map[string]bool{}, map[string]bool{}, bytes.Buffer{}
	for _, p := range deleted {
		gone[p] = true
	}
	for i := 0; i < len(raw); i += 2 {
		f := strings.Fields(strings.TrimPrefix(raw[i], ":")) // mode mode sha sha status
		c := &gitChange{path: raw[i+1]}
		if len(f) != 5 || !safe(c.path) {
			return stays("a file has a name that can't be used")
		}
		for j, v := range []*gitFile{&c.before, &c.after} {
			switch f[j] {
			case "100644", "100755":
				*v = gitFile{f[j+2], f[j] == "100755"}
			case "000000":
			default:
				return stays("a link or a submodule has changed")
			}
		}
		switch {
		case c.after.sha != "":
		case !gone[c.path]:
			return stays("a file is missing, and the sandbox didn't say that it deleted it")
		default:
			goes[c.path] = true
		}
		if filepath.Base(c.path) == ".gitattributes" {
			return stays("the rules for its files have changed")
		}
		attrs.WriteString(c.path + "\x00")
		w.changes = append(w.changes, c)
	}
	if err := w.plainFiles(attrs.Bytes()); err != nil {
		return err
	}
	r, err := os.OpenRoot(w.dir)
	if err != nil {
		return err
	}
	defer r.Close()
	seen := map[string]bool{}
	for _, c := range w.changes {
		if c.before.sha != "" && !w.is(w.at(c.path), c.before) {
			return stays("a file changed meanwhile")
		}
		if err := w.free(r, c, goes); err != nil {
			return err
		}
		if d := nearestDir(filepath.Dir(w.at(c.path))); !seen[d] {
			if seen[d] = true; writable(d) != nil {
				return stays("a folder in it can't be written")
			}
		}
	}
	return nil
}

// plainFiles: what Git has of these files is what is on the disk, byte for byte.
func (w *gitReturn) plainFiles(paths []byte) error {
	if len(paths) == 0 {
		return nil
	}
	out, err := w.g.run(paths, "check-attr", "-z", "--stdin", "filter", "ident", "working-tree-encoding", "eol")
	if err != nil {
		return err
	}
	for i, f := 0, strings.Split(out, "\x00"); i+2 < len(f); i += 3 {
		if v := f[i+2]; v != "unspecified" && v != "unset" && !(f[i+1] == "eol" && v == "lf") {
			return stays("Git changes some of its files when it writes them")
		}
	}
	return nil
}

// free: nothing is where a new file comes, and the folders above it are real ones. What goes away in the same step doesn't count.
func (w *gitReturn) free(r *os.Root, c *gitChange, goes map[string]bool) error {
	for d := filepath.Dir(c.path); d != "."; d = filepath.Dir(d) {
		if st, err := r.Lstat(d); err == nil && !st.IsDir() && !goes[filepath.ToSlash(d)] {
			return stays("a file is in the way")
		}
	}
	if c.before.sha != "" {
		return nil
	}
	st, err := r.Lstat(c.path)
	if err != nil {
		return nil // it isn't there, or its folder is a file that goes away
	}
	if st.IsDir() {
		for p := range goes {
			if strings.HasPrefix(p, c.path+"/") {
				return nil // the folder is looked at again when its files are gone
			}
		}
	}
	return stays("a file is in the way")
}
