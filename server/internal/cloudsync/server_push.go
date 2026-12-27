package cloudsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// Remote is asked instead of the checkout's origin (BranchPush.Remote).
type Remote interface {
	// Heads is what the remote has of ids, commits of the checkout: "id<tab>known" for the newest ones, "id<tab>ref" for the
	// branch itself, and "head<tab>contained" when the branch or the default branch has the commit head in its history.
	// Nothing else about the repository gets into the sandbox.
	Heads(ctx context.Context, head string, ids []string) ([]byte, error)
	// Refresh reads the remote again, so that what Heads says next is true now.
	Refresh(ctx context.Context) error
	// Publish makes the commit sha the tip of the branch, or fails.
	Publish(ctx context.Context, sha string) error
}

const (
	maxFetch     = 1 << 30     // from the Git host for one save
	maxPack      = 500 << 20   // from the sandbox
	publishTime  = time.Minute // a push goes on for that long also when nobody waits for it any more
	maxKnown     = 5000        // commits that both have
	savesAtOnce  = 2           // the server has little memory
	gitLeaveTime = 5 * time.Second
)

var (
	// ErrRemoteMoved: the branch at the Git host is not as this save read it. Nothing was written; the next save starts from
	// how it is now.
	ErrRemoteMoved = errors.New("the branch at the Git host changed during the save")
	// ErrNotOnTop: the branch at the Git host has commits that the checkout doesn't have. Nothing is overwritten.
	ErrNotOnTop = errors.New("the branch at the Git host has other commits than this sandbox")
	// ErrPublishUnknown: nobody can tell whether the push arrived.
	ErrPublishUnknown = errors.New("the Git host didn't say whether the work arrived")

	errPackEnded = errors.New("the pack isn't wanted any more")
)

// ServerPush saves one branch of a sandbox from the server (TON-430). The credential never gets into the sandbox: the server
// fetches from the Git host, takes the commits from the sandbox as a pack, checks them itself, and pushes exactly the one
// commit onto exactly the tip that it has checked.
type ServerPush struct {
	Branch, Default string
	// Stream runs a script in the checkout and writes what it prints to w.
	Stream func(ctx context.Context, script string, stdin []byte, w io.Writer) error
	// MayWrite is asked right before the one write, and done is called when the write is over, also when nobody waits for it.
	MayWrite func(ctx context.Context) (done func(), err error)

	dir   string
	relay *gitRelay
	leave func()
	heads map[string]string // ref → id, as last read
	known []string          // the newest commits that both have
}

var serverSaves = make(chan struct{}, savesAtOnce)

// OpenServerPush reads the repository of h into an empty one that belongs to this save. Close removes it.
func OpenServerPush(ctx context.Context, h Host, p ServerPush) (*ServerPush, error) {
	if p.Branch == "" || p.Branch == p.Default || strings.HasPrefix(p.Branch, "-") || strings.ContainsAny(p.Branch, "\n\t :^~*?[\\") {
		return nil, ErrWrongBranch
	}
	select {
	case serverSaves <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s := &p
	s.leave = func() { <-serverSaves }
	removeOldSaves()
	var err error
	if s.dir, err = os.MkdirTemp("", saveFolder); err != nil {
		s.leave()
		return nil, err
	}
	if s.relay, err = newGitRelay(h, maxFetch); err != nil {
		_ = os.RemoveAll(s.dir)
		s.leave()
		return nil, err
	}
	if err := s.fetch(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *ServerPush) Close() {
	s.relay.close()
	_ = os.RemoveAll(s.dir)
	s.leave()
}

const saveFolder = "cloud-save-"

// removeOldSaves removes what a server that crashed during a save has left.
func removeOldSaves() {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), saveFolder+"*"))
	for _, dir := range old {
		if st, err := os.Lstat(dir); err == nil && st.IsDir() && time.Since(st.ModTime()) > 6*time.Hour {
			_ = os.RemoveAll(dir)
		}
	}
}

func (s *ServerPush) repo() string     { return filepath.Join(s.dir, "remote.git") }
func (s *ServerPush) incoming() string { return filepath.Join(s.dir, "incoming") }

// git runs git on what the host has. With in, what came from the sandbox is there too: it is kept apart, so that nothing from
// there ever counts as something that the host has.
func (s *ServerPush) git(ctx context.Context, in bool, stdin io.Reader, args ...string) ([]byte, error) {
	var out bytes.Buffer
	if err := s.gitTo(ctx, in, stdin, &out, args...); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (s *ServerPush) gitTo(ctx context.Context, in bool, stdin io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "pack.threads=1", "-c", "pack.windowMemory=64m",
		"-c", "http.followRedirects=false", "-c", "http.proxy=", "-c", "credential.helper=", "-c", "core.hooksPath=/dev/null", "-c", "protocol.version=2"}, args...)...)
	cmd.Dir, cmd.Stdin, cmd.WaitDelay = s.dir, stdin, gitLeaveTime
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.dir, "GIT_DIR=" + s.repo(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_LITERAL_PATHSPECS=1", "GIT_ALLOW_PROTOCOL=http", "LC_ALL=C"}
	if in {
		cmd.Env = append(cmd.Env, "GIT_OBJECT_DIRECTORY="+s.incoming(), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(s.repo(), "objects"))
	}
	var problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &problem
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		text := strings.ReplaceAll(strings.TrimSpace(problem.String()), s.relay.url, "the repository")
		return s.relay.why(fmt.Errorf("git %s: %w: %s", args[0], err, textcut.Start(text, 600)))
	}
	return nil
}

func (s *ServerPush) fetch(ctx context.Context) error {
	if _, err := s.git(ctx, false, nil, "init", "-q", "--bare", "--template=", s.repo()); err != nil {
		return err
	}
	if err := os.MkdirAll(s.incoming(), 0o700); err != nil {
		return err
	}
	if _, err := s.git(ctx, false, nil, "remote", "add", "origin", s.relay.url); err != nil {
		return err
	}
	return s.Refresh(ctx)
}

func (s *ServerPush) Refresh(ctx context.Context) error {
	// Files come later, and only those that a check looks at.
	if _, err := s.git(ctx, false, nil, "fetch", "-q", "--prune", "--no-tags", "--filter=blob:none", "origin", "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"); err != nil {
		return fmt.Errorf("read the repository: %w", err)
	}
	out, err := s.git(ctx, false, nil, "for-each-ref", "--format=%(objectname)%09%(refname)", "refs/heads/")
	if err != nil {
		return err
	}
	s.heads = map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if id, ref, ok := strings.Cut(line, "\t"); ok {
			s.heads[ref] = id
		}
	}
	return nil
}

func (s *ServerPush) Heads(ctx context.Context, head string, ids []string) ([]byte, error) {
	var out bytes.Buffer
	if id := s.heads["refs/heads/"+s.Branch]; id != "" {
		out.WriteString(id + "\trefs/heads/" + s.Branch + "\n")
	}
	if yes, err := s.contained(ctx, head); err != nil {
		return nil, err
	} else if yes {
		out.WriteString(head + "\tcontained\n")
	}
	known, err := s.newestKnown(ctx, append([]string{head}, ids...))
	if err != nil {
		return nil, err
	}
	s.known = known
	for _, id := range known {
		out.WriteString(id + "\tknown\n")
	}
	return out.Bytes(), nil
}

// contained: the branch or the default branch of the host has the commit id in its history.
func (s *ServerPush) contained(ctx context.Context, id string) (bool, error) {
	if !isObjectID(id) {
		return false, nil
	}
	var tips []string
	for _, branch := range []string{s.Branch, s.Default} {
		if tip := s.heads["refs/heads/"+branch]; tip != "" {
			tips = append(tips, tip)
		}
	}
	if len(tips) == 0 {
		return false, nil
	}
	found := false
	lines := &lineReader{each: func(line string) { found = found || line == id }}
	err := s.gitTo(ctx, false, nil, lines, append([]string{"rev-list"}, tips...)...)
	return found, err
}

// newestKnown returns those of ids that a branch or tag of the host has, without the ones that another of them comes after.
func (s *ServerPush) newestKnown(ctx context.Context, ids []string) ([]string, error) {
	offered := map[string]bool{} // → another known one comes after it
	for _, id := range ids {
		if isObjectID(id) {
			offered[id] = false
		}
	}
	if len(offered) == 0 {
		return nil, nil
	}
	var known []string
	// The whole history can be long, so it is read line by line.
	lines := &lineReader{each: func(line string) {
		f := strings.Fields(line)
		if len(f) == 0 {
			return
		}
		if _, ok := offered[f[0]]; !ok {
			return
		}
		known = append(known, f[0])
		for _, parent := range f[1:] {
			if _, ok := offered[parent]; ok {
				offered[parent] = true
			}
		}
	}}
	if err := s.gitTo(ctx, false, nil, lines, "rev-list", "--parents", "--branches", "--tags"); err != nil {
		return nil, err
	}
	known = slices.DeleteFunc(known, func(id string) bool { return offered[id] })
	return known[:min(len(known), maxKnown)], nil
}

// lineReader calls each for every whole line that is written to it.
type lineReader struct {
	each func(string)
	rest []byte
}

func (l *lineReader) Write(b []byte) (int, error) {
	l.rest = append(l.rest, b...)
	for {
		i := bytes.IndexByte(l.rest, '\n')
		if i < 0 {
			return len(b), nil
		}
		l.each(string(l.rest[:i]))
		l.rest = l.rest[i+1:]
	}
}

func isObjectID(id string) bool {
	return (len(id) == 40 || len(id) == 64) && strings.Trim(id, "0123456789abcdef") == ""
}

func (s *ServerPush) Publish(ctx context.Context, sha string) error {
	ref := "refs/heads/" + s.Branch
	old := s.heads[ref]
	if !isObjectID(sha) {
		return fmt.Errorf("%w: unknown commit", ErrUnchecked)
	}
	if old == sha {
		return nil
	}
	there, err := s.newestKnown(ctx, []string{sha})
	if err != nil {
		return err
	}
	if len(there) == 0 { // else another branch has it already, and there is nothing to send
		if err := s.receive(ctx, sha); err != nil {
			return err
		}
	}
	if err := s.check(ctx, sha, old); err != nil {
		return err
	}
	done, err := s.MayWrite(ctx)
	if err != nil {
		return err
	}
	defer done()
	// From here on it goes to its end: whoever lets others write waits for done.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTime)
	defer cancel()
	s.relay.allowWrites(true)
	_, perr := s.git(wctx, true, nil, "-c", "push.followTags=false", "-c", "push.recurseSubmodules=no", "push", "-q", "--no-verify", "--force-with-lease="+ref+":"+old, "origin", sha+":"+ref)
	s.relay.allowWrites(false)
	// Whatever the push said: what counts is what the host has now.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer rcancel()
	now, rerr := s.readTip(rctx, ref)
	switch {
	case rerr != nil && perr != nil:
		return fmt.Errorf("%w: %w", ErrPublishUnknown, perr)
	case rerr != nil:
		return fmt.Errorf("%w: %w", ErrPublishUnknown, rerr)
	case now == sha:
		s.heads[ref] = sha
		return nil
	case now != old:
		return ErrRemoteMoved
	case perr != nil:
		return perr
	}
	return ErrPublishUnknown
}

func (s *ServerPush) readTip(ctx context.Context, ref string) (string, error) {
	out, err := s.git(ctx, false, nil, "ls-remote", "origin", ref)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if id, name, _ := strings.Cut(line, "\t"); name == ref {
			return id, nil
		}
	}
	return "", nil
}

// receive takes the commit from the sandbox, without what the host has. Nothing that arrives is trusted before check.
func (s *ServerPush) receive(ctx context.Context, sha string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, w := io.Pipe()
	sent := make(chan error, 1)
	go func() {
		err := s.Stream(ctx, "branch="+shQuote(s.Branch)+"\ndefault="+shQuote(s.Default)+"\n"+checkoutScript+"sha="+shQuote(sha)+"\n"+packScript, []byte(strings.Join(s.known, "\n")+"\n"), w)
		_ = w.CloseWithError(err)
		sent <- err
	}()
	_, err := s.git(ctx, true, r, "index-pack", "--stdin", fmt.Sprintf("--max-input-size=%d", maxPack))
	_ = r.CloseWithError(errPackEnded)
	if serr := <-sent; serr != nil && err != nil && !errors.Is(serr, errPackEnded) {
		err = serr // why the pack was cut says more than that it was
	} else if serr != nil && err == nil {
		err = serr
	}
	if err != nil {
		return fmt.Errorf("take the commits from the sandbox: %w", err)
	}
	return nil
}

// check looks at everything that a push of sha onto old would publish.
func (s *ServerPush) check(ctx context.Context, sha, old string) error {
	kind, err := s.git(ctx, true, nil, "cat-file", "-t", sha)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(kind)) != "commit" {
		return fmt.Errorf("%w: it is not a commit", ErrUnchecked)
	}
	if old != "" {
		base, err := s.git(ctx, true, nil, "rev-list", "--max-count=1", old, "^"+sha)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(base)) != 0 {
			return ErrNotOnTop
		}
	}
	commits, err := s.git(ctx, true, nil, "rev-list", sha, "--not", "--all")
	if err != nil {
		return err
	}
	if len(commits) == 0 {
		return nil
	}
	files, err := s.git(ctx, true, bytes.NewReader(commits), "diff-tree", "--stdin", "-r", "--root", "-c", "-M", "--combined-all-paths", "--no-commit-id", "--name-status", "-z")
	if err != nil {
		return err
	}
	if len(files) > maxPathListBytes {
		return fmt.Errorf("%w: too many changed files", ErrUnchecked)
	}
	var names []string
	if len(files) > 0 {
		if files[len(files)-1] != 0 {
			return fmt.Errorf("%w: unreadable list of files", ErrUnchecked)
		}
		names = strings.Split(string(files[:len(files)-1]), "\x00")
	}
	changes, err := parseChanges(names)
	if err != nil {
		return err
	}
	if denied := changeNames(deniedChanges(changes)); len(denied) > 0 {
		return &DeniedFilesError{Names: denied}
	}
	return s.checkLargeFiles(ctx, sha)
}

// lfsPointer starts a file that stands for one in Git LFS. A push from here can't bring that one along.
const lfsPointer = "version https://git-lfs.github.com/spec/"

func (s *ServerPush) checkLargeFiles(ctx context.Context, sha string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	found := false
	var small bytes.Buffer
	sizes := &lineReader{each: func(line string) { // "id type size"
		f := strings.Fields(line)
		if len(f) == 3 && f[1] == "blob" && len(f[2]) <= 3 && f[2] >= "1" {
			small.WriteString(f[0] + "\n")
		}
	}}
	var ids bytes.Buffer
	objects := &lineReader{each: func(line string) {
		id, _, _ := strings.Cut(line, " ")
		ids.WriteString(id + "\n")
	}}
	if err := s.gitTo(ctx, true, nil, objects, "rev-list", "--objects", sha, "--not", "--all"); err != nil {
		return err
	}
	if err := s.gitTo(ctx, true, &ids, sizes, "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize)", "--buffer"); err != nil {
		return err
	}
	if small.Len() == 0 {
		return nil
	}
	texts := &lineReader{each: func(line string) { found = found || strings.HasPrefix(line, lfsPointer) }}
	if err := s.gitTo(ctx, true, &small, texts, "cat-file", "--batch", "--buffer"); err != nil {
		return err
	}
	if found {
		return fmt.Errorf("%w: files in Git LFS can't be saved from the server. Push them from the sandbox", ErrUnchecked)
	}
	return nil
}

// DeniedFilesError: the commits have files that never leave a sandbox this way.
type DeniedFilesError struct{ Names []string }

func (e *DeniedFilesError) Error() string { return "the commits contain secret files" }

// packScript prints $sha and its history as a pack, without the commits named on stdin.
const packScript = `cat > "$tmp/known"
{ echo "$sha"; sed -n 's/^\([0-9a-f][0-9a-f]*\)$/^\1/p' "$tmp/known"; } > "$tmp/range"
git -c pack.threads=1 pack-objects -q --revs --stdout --delta-base-offset < "$tmp/range"
`
