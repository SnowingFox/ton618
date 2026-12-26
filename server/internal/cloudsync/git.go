package cloudsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const overlayRef = "refs/heads/cloud-overlay"

// bundle creates an isolated git bundle containing unpushed commits (base..HEAD) plus two
// synthetic commits capturing the staged index tree and working tree (including untracked
// non-ignored files <= 2 MB). A temporary bare gitdir borrows objects read-only via
// GIT_ALTERNATE_OBJECT_DIRECTORIES so the user's repository index, refs, and objects are
// never modified, and no network command runs.
func bundle(ctx context.Context, dir, file string, q Request, s *Summary) error {
	src := git{ctx: ctx, dir: dir}
	if prefix, err := src.cmd("rev-parse", "--show-prefix"); err != nil || prefix != "" {
		return errors.New("select the root of a Git checkout")
	}
	curBranch, _ := src.cmd("symbolic-ref", "--short", "HEAD")
	if q.Branch != "" && curBranch != q.Branch {
		return fmt.Errorf("the device checkout is on %q, not thread branch %q", curBranch, q.Branch)
	}
	head, err := src.cmd("rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if err := src.unfinished(); err != nil {
		return err
	}
	// Resolve prerequisite commit strictly from origin's remote-tracking refs (never contact the network).
	base := q.Base
	if base == "" && !q.Full {
		candidates := []string{curBranch, q.Branch, q.Default, "HEAD", "main", "master"}
		for _, b := range candidates {
			if b == "" {
				continue
			}
			if v, x := src.cmd("merge-base", head, "refs/remotes/origin/"+b); x == nil && v != "" {
				base = v
				break
			}
		}
		if base == "" {
			return errors.New("fetch the project on the device before moving this thread")
		}
	}
	s.Base = base
	revs := []string{head}
	if base != "" {
		revs = append(revs, "^"+base)
	}
	n, err := src.cmd(append([]string{"rev-list", "--count"}, revs...)...)
	if err != nil {
		return err
	}
	s.Commits, _ = strconv.Atoi(n)

	// Refuse the entire bundle if any unpushed commit touches a denied secret or unsafe path:
	// stripping it only from the tip would still ship the secret object in history.
	if s.Commits > 0 {
		history, err := src.names(append([]string{"log", "--format=", "--name-only", "-z", "--no-renames", "--diff-merges=separate", "--root"}, revs...)...)
		if err != nil {
			return err
		}
		for _, p := range history {
			if p != "" && !safe(p) {
				return errors.New("local history includes a secret or unsafe path; nothing uploaded")
			}
		}
	}

	tmp, err := os.MkdirTemp("", "cloud-git-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err = src.cmd("init", "-q", "--bare", "--template=", tmp); err != nil {
		return err
	}
	obj, err := src.cmd("rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil || strings.ContainsAny(obj, ":\n") {
		return errors.New("invalid Git object directory")
	}
	// Pin synthetic commit timestamps to HEAD's committer timestamp so interrupted chunked
	// uploads produce identical SHAs and ManifestHash on retry and resume from saved parts.
	headDate, err := src.cmd("show", "-s", "--format=%ct +0000", head)
	if err != nil || strings.TrimSpace(headDate) == "" {
		headDate = "0 +0000"
	}
	g := git{ctx: ctx, dir: dir, env: []string{
		"GIT_DIR=" + tmp,
		"GIT_WORK_TREE=" + dir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + obj,
		"GIT_AUTHOR_DATE=" + headDate,
		"GIT_COMMITTER_DATE=" + headDate,
	}}
	if _, err = g.cmd("read-tree", head); err != nil {
		return err
	}

	staged, err := src.names("diff-index", "--cached", "--no-renames", "--name-only", "-z", head, "--")
	if err != nil {
		return err
	}
	unstaged, err := src.names("diff-files", "--no-renames", "--name-only", "-z", "--")
	if err != nil {
		return err
	}
	others, err := src.names("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	idx, err := src.names("ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	entries := map[string]string{}
	for _, line := range idx {
		meta, p, ok := strings.Cut(line, "\t")
		if !ok || !strings.HasSuffix(meta, " 0") {
			return errors.New("resolve index conflicts before moving this thread")
		}
		entries[p] = line
	}

	denied := map[string]bool{}
	changed := map[string]bool{}
	var edits strings.Builder
	for _, p := range staged {
		if secret(p) {
			denied[p] = true
			continue
		}
		if !safe(p) {
			return errors.New("unsafe staged path")
		}
		line := entries[p]
		if line == "" {
			line = "0 " + strings.Repeat("0", len(head)) + "\t" + p
		} else if strings.HasPrefix(line, "160000 ") {
			return fmt.Errorf("commit submodule %s separately", p)
		}
		edits.WriteString(line + "\x00")
		changed[p] = true
	}
	if edits.Len() > 0 {
		if _, err = g.run([]byte(edits.String()), "update-index", "-z", "--index-info"); err != nil {
			return err
		}
	}
	commit := func(parent, msg string) (string, error) {
		tree, err := g.cmd("write-tree")
		if err != nil {
			return "", err
		}
		return g.cmd("commit-tree", tree, "-p", parent, "-m", msg)
	}
	index, err := commit(head, "Device index")
	if err != nil {
		return err
	}

	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()

	var paths []string
	for i, p := range append(unstaged, others...) {
		untracked := i >= len(unstaged)
		if strings.HasSuffix(p, "/") || (untracked && ignored(p)) {
			continue
		}
		if secret(p) {
			denied[p] = true
			continue
		}
		if !safe(p) {
			return errors.New("unsafe worktree path")
		}
		if strings.HasPrefix(entries[p], "160000 ") {
			return fmt.Errorf("commit submodule %s separately", p)
		}
		st, err := regular(r, p)
		if err != nil && !(os.IsNotExist(err) && !untracked) {
			if untracked {
				s.Skipped = append(s.Skipped, p)
				continue
			}
			return err
		}
		if untracked && st.Size() > DefaultGitUntrackedMaxBytes {
			s.Skipped = append(s.Skipped, p)
			continue
		}
		paths = append(paths, p)
		changed[p] = true
	}
	for _, p := range src.arrived() {
		// It came along as an untracked file and is ignored now, so git doesn't list it. It isn't deleted: it is left out.
		if _, tracked := entries[p]; tracked || changed[p] || denied[p] {
			continue
		}
		if _, err := r.Lstat(p); err == nil {
			s.Skipped = append(s.Skipped, p)
		}
	}
	s.Files = len(changed)
	s.Secrets = len(denied)
	slices.Sort(s.Skipped)
	s.Skipped = slices.Compact(s.Skipped)

	if s.Commits == 0 && s.Files == 0 {
		s.Empty = true
		return nil
	}

	if len(paths) > 0 {
		if _, err = g.run([]byte(strings.Join(paths, "\x00")+"\x00"), "add", "-f", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return err
		}
	}
	work, err := commit(index, "Device working tree")
	if err != nil {
		return err
	}
	if q.Kind == Git {
		g.sayGone(src, r, work, s)
	}
	hash := sha256.Sum256([]byte(base + ":" + head + ":" + index + ":" + work))
	s.ManifestHash = hex.EncodeToString(hash[:])

	if _, err = g.cmd("update-ref", overlayRef, work); err != nil {
		return err
	}
	if q.Kind == GitPatch {
		var diffOut string
		if base != "" {
			diffOut, err = g.cmd("diff", "--binary", base, work)
		} else {
			diffOut, err = g.cmd("diff-tree", "--root", "-p", "--binary", work)
		}
		if err != nil {
			return err
		}
		if diffOut != "" && !strings.HasSuffix(diffOut, "\n") {
			diffOut += "\n"
		}
		if err := os.WriteFile(file, []byte(diffOut), 0600); err != nil {
			return err
		}
		s.Bytes = int64(len(diffOut))
		return nil
	}
	if _, err = g.cmd(append([]string{"bundle", "create", file, overlayRef}, revs[1:]...)...); err != nil {
		return err
	}
	if st, err := os.Stat(file); err == nil {
		s.Bytes = st.Size()
	}
	return nil
}

// unfinished is an error in the middle of a merge, a rebase or similar.
func (g git) unfinished() error {
	for _, p := range []string{"MERGE_HEAD", "rebase-apply", "rebase-merge", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG"} {
		f, err := g.cmd("rev-parse", "--path-format=absolute", "--git-path", p)
		if err != nil {
			return err
		}
		if _, err = os.Lstat(f); !os.IsNotExist(err) {
			return errors.New("finish the Git operation before moving this thread")
		}
	}
	return nil
}

// overlay applies a git overlay bundle inside a sandbox checkout (never on a device).
// HEAD moves to H (preserving unpushed commits), the index matches I's tree (staged state),
// and the working tree matches W's tree (unstaged and untracked files).
func overlay(ctx context.Context, dir, file string, q Request) error {
	if strings.TrimSpace(q.Branch) == "" {
		return errors.New("sandbox branch is required")
	}
	g := git{ctx: ctx, dir: dir}
	if q.Full {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if _, err := g.cmd("init", "-q", "--template=", "--initial-branch="+q.Branch); err != nil {
			return err
		}
	} else {
		if b, err := g.cmd("symbolic-ref", "--short", "HEAD"); err != nil || b != q.Branch {
			return fmt.Errorf("wrong sandbox branch: on %q, want %q", b, q.Branch)
		}
		if v, err := g.cmd("status", "--porcelain"); err != nil || v != "" {
			return errors.New("the sandbox checkout has local edits")
		}
	}
	if _, err := g.cmd("bundle", "verify", file); err != nil {
		return errors.New("Git bundle prerequisite missing; fetch the device base and retry")
	}
	if _, err := g.cmd("fetch", "--no-tags", "--no-recurse-submodules", file, overlayRef); err != nil {
		return err
	}
	work, err := g.cmd("rev-parse", "FETCH_HEAD")
	if err != nil {
		return err
	}
	head, err := g.cmd("rev-parse", work+"^^")
	if err != nil {
		return err
	}
	if _, err = g.cmd("reset", "--hard", work); err != nil {
		return err
	}
	if _, err = g.cmd("read-tree", work+"^"); err != nil {
		return err
	}
	if _, err = g.cmd("update-ref", "HEAD", head, work); err != nil {
		return err
	}
	gitDir, err := g.cmd("rev-parse", "--git-dir")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	note, err := json.Marshal(overlayNote{Applied: true, Work: work})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(gitDir, overlayNoteFile), note, 0600)
}

// overlayNote is what a sandbox's checkout knows about the work that came into it.
type overlayNote struct {
	Applied bool   `json:"applied"`
	Work    string `json:"work,omitempty"` // the commit with the files as they came
}

const overlayNoteFile = "cloud-overlay.json"

// note reads it, empty in a checkout that nothing came into.
func (g git) note() (note overlayNote) {
	dir, err := g.cmd("rev-parse", "--absolute-git-dir")
	if err != nil {
		return note
	}
	b, err := os.ReadFile(filepath.Join(dir, overlayNoteFile))
	if err != nil || json.Unmarshal(b, &note) != nil {
		return overlayNote{}
	}
	return note
}

// arrived lists the untracked files that came with an overlay. Best effort: it only names files, it decides nothing.
func (g git) arrived() []string {
	note := g.note()
	if note.Work == "" {
		return nil
	}
	names, err := g.names("diff-tree", "-r", "--no-commit-id", "--no-renames", "--name-only", "--diff-filter=A", "-z", note.Work+"^", note.Work, "--")
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(names, func(p string) bool { return p == "" || !safe(p) })
}

// maxDeletedBytes is how much the names of the deletions take. With more the sandbox names none, and the work goes into a new
// worktree.
const maxDeletedBytes = 256 << 10

// sayGone looks at each file that came into this checkout and that work doesn't have: one that isn't on the disk was deleted,
// any other is only left out.
func (g git) sayGone(src git, r *os.Root, work string, s *Summary) {
	note := src.note()
	if note.Work == "" {
		return
	}
	names, err := g.names("diff-tree", "-r", "--no-commit-id", "--no-renames", "--name-only", "--diff-filter=D", "-z", note.Work, work, "--")
	if err != nil {
		return
	}
	size := 0
	for _, p := range names {
		if !safe(p) {
			continue
		}
		if st, err := r.Lstat(p); missing(err) || err == nil && st.IsDir() { // or a folder is in its place
			s.Deleted, size = append(s.Deleted, p), size+len(p)
		} else {
			s.Skipped = append(s.Skipped, p)
		}
	}
	if size > maxDeletedBytes {
		s.Deleted = nil
	}
	slices.Sort(s.Skipped)
	s.Skipped = slices.Compact(s.Skipped)
}
