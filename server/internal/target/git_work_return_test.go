package target_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// workTrip is a device's checkout and the sandbox its work went to, with the bundles as package cloudsync makes them.
type workTrip struct {
	t       *testing.T
	device  *target.LocalTarget
	repo    string // on the device
	sandbox string
	left    []byte // the bundle that left the device
	base    string
	hash    string
}

func (w *workTrip) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *workTrip) write(dir, name, text string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *workTrip) read(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "(" + filepath.Base(err.Error()) + ")"
	}
	return string(b)
}

// state is everything a person can see of a checkout: commit, branch, what is staged and every file.
func (w *workTrip) state(dir string) string {
	w.t.Helper()
	files := ""
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.Name() == ".git" {
			if d != nil && d.IsDir() && err == nil {
				return filepath.SkipDir
			}
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files += rel + "=" + w.read(dir, rel) + "\n"
		}
		return nil
	}); err != nil {
		w.t.Fatal(err)
	}
	return w.git(dir, "rev-parse", "HEAD") + " " + w.git(dir, "rev-parse", "--abbrev-ref", "HEAD") + "\n" + w.git(dir, "ls-files", "--stage") + "\n" + w.git(dir, "status", "--porcelain") + "\n" + files
}

func (w *workTrip) pack(dir string, sandbox bool, q cloudsync.Request) ([]byte, cloudsync.Summary) {
	w.t.Helper()
	ep := &cloudsync.Endpoint{}
	q.Action, q.Kind, q.Dir, q.Limits = "pack", cloudsync.Git, dir, cloudsync.Policy()
	resp, err := ep.Handle(w.t.Context(), q, sandbox)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []byte
	for int64(len(out)) < resp.Size {
		part, err := ep.Handle(w.t.Context(), cloudsync.Request{Action: "read", ID: resp.ID, Offset: int64(len(out))}, sandbox)
		if err != nil {
			w.t.Fatal(err)
		}
		out = append(out, part.Data...)
	}
	ep.CloseAll()
	return out, resp.Summary
}

// again is a copy of the trip for one case. Making a trip starts a hundred programs, copying it one.
func (w *workTrip) again(t *testing.T) *workTrip {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cp", "-Rp", w.repo, w.sandbox, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	c := *w
	c.t, c.repo, c.sandbox = t, filepath.Join(root, "web"), filepath.Join(root, "sandbox")
	c.device = target.NewLocalTarget(c.repo, filepath.Join(root, "worktrees"), nil)
	return &c
}

func newWorkTrip(t *testing.T) *workTrip {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &workTrip{t: t, repo: filepath.Join(root, "web"), sandbox: filepath.Join(root, "sandbox")}
	w.device = target.NewLocalTarget(w.repo, filepath.Join(root, "worktrees"), nil)
	remote := filepath.Join(root, "remote.git")
	w.git(root, "init", "-q", "--bare", "-b", "main", remote)
	w.git(root, "clone", "-q", remote, w.repo)
	w.write(w.repo, "a.txt", "base\n")
	w.write(w.repo, "gone.txt", "base\n")
	w.write(w.repo, "dir/keep.txt", "base\n")
	w.write(w.repo, ".gitignore", "ignored.txt\n")
	w.git(w.repo, "add", ".")
	w.git(w.repo, "commit", "-qm", "base")
	w.git(w.repo, "push", "-q", "origin", "HEAD:main")
	w.git(w.repo, "fetch", "-q")
	w.git(w.repo, "switch", "-qc", "feature")
	w.write(w.repo, "b.txt", "commit\n")
	w.git(w.repo, "add", ".")
	w.git(w.repo, "commit", "-qm", "unpushed")
	w.write(w.repo, "staged.txt", "staged\n")
	w.git(w.repo, "add", "staged.txt")
	w.write(w.repo, "a.txt", "unstaged\n")
	w.write(w.repo, "new.txt", "untracked\n")
	w.write(w.repo, "ignored.txt", "ignored\n")
	w.write(w.repo, ".env", "KEY=1\n")

	var sum cloudsync.Summary
	w.left, sum = w.pack(w.repo, false, cloudsync.Request{Default: "main"})
	w.base, w.hash = sum.Base, sum.ManifestHash
	w.git(root, "clone", "-q", remote, w.sandbox)
	w.git(w.sandbox, "switch", "-qc", "ton618/go-on")
	ep := &cloudsync.Endpoint{}
	resp, err := ep.Handle(t.Context(), cloudsync.Request{Action: "receive", Kind: cloudsync.Git, Dir: w.sandbox, Branch: "ton618/go-on", Limits: cloudsync.Policy()}, true)
	if err == nil {
		_, err = ep.Handle(t.Context(), cloudsync.Request{Action: "write", ID: resp.ID, Data: w.left}, true)
	}
	if err == nil {
		_, err = ep.Handle(t.Context(), cloudsync.Request{Action: "finish", ID: resp.ID}, true)
	}
	if err != nil {
		t.Fatal(err)
	}
	// What the agent does there: a commit, a staged change, an edit, a new file and a deletion.
	w.write(w.sandbox, "b.txt", "cloud commit\n")
	w.git(w.sandbox, "commit", "-qm", "in the cloud", "b.txt")
	w.write(w.sandbox, "staged.txt", "cloud staged\n")
	w.git(w.sandbox, "add", "staged.txt")
	w.write(w.sandbox, "a.txt", "cloud edit\n")
	w.write(w.sandbox, "cloud/made.txt", "made there\n")
	w.git(w.sandbox, "rm", "-q", "gone.txt")
	return w
}

// comeBack is what the server does: it asks the device whether the folder has what left it, and brings the work back.
func (w *workTrip) comeBack() (target.GitWorkReturned, error) {
	w.t.Helper()
	back, _ := w.pack(w.sandbox, true, cloudsync.Request{Base: w.base, Branch: "ton618/go-on"})
	_, now := w.pack(w.repo, false, cloudsync.Request{Default: "main"})
	return target.ReturnGitWork(w.t.Context(), w.device, target.GitWorkReturn{Repo: w.repo, Before: bytes.NewReader(w.left), After: bytes.NewReader(back), Branch: "ton618/go-on"}, now.ManifestHash == w.hash)
}

func (w *workTrip) wantClean() {
	w.t.Helper()
	if refs := w.git(w.repo, "for-each-ref", "refs/ton618"); refs != "" {
		w.t.Errorf("left on the device: %s", refs)
	}
	if left, _ := filepath.Glob(filepath.Join(w.repo, ".git", "ton618-return-index*")); len(left) != 0 {
		w.t.Errorf("left in the repository: %v", left)
	}
}

func TestCloudWorkComesBack(t *testing.T) {
	sent, _ := filepath.Glob("/tmp/ton618-return-*")
	trip := newWorkTrip(t)
	t.Cleanup(func() { // after the cases, which run at the same time
		if now, _ := filepath.Glob("/tmp/ton618-return-*"); len(now) > len(sent) {
			t.Errorf("left on the device: %v", now)
		}
	})
	t.Run("into the unchanged folder", func(t *testing.T) { t.Parallel(); intoTheFolder(t, trip.again(t)) })
	t.Run("nothing stays after a failure", func(t *testing.T) { t.Parallel(); failsCleanly(t, trip.again(t)) })
	for name, change := range changedSince {
		t.Run("beside a folder where "+name, func(t *testing.T) { t.Parallel(); besideTheFolder(t, trip.again(t), change) })
	}
}

func intoTheFolder(t *testing.T, w *workTrip) {
	got, err := w.comeBack()
	if err != nil || !got.InPlace || got.Branch != "feature" || got.Worktree != "" {
		t.Fatalf("%+v, %v", got, err)
	}
	if head := w.git(w.repo, "rev-parse", "HEAD"); head != w.git(w.sandbox, "rev-parse", "HEAD") {
		t.Errorf("the commit of the cloud is not there: %s", head)
	}
	if a, b := w.git(w.repo, "status", "--porcelain"), w.git(w.sandbox, "status", "--porcelain"); strings.ReplaceAll(a, "?? .env\n", "") != b {
		t.Errorf("staged and changed on the device:\n%s\nin the sandbox:\n%s", a, b)
	}
	for name, want := range map[string]string{"a.txt": "cloud edit\n", "b.txt": "cloud commit\n", "staged.txt": "cloud staged\n", "new.txt": "untracked\n", "cloud/made.txt": "made there\n", "dir/keep.txt": "base\n", "ignored.txt": "ignored\n", ".env": "KEY=1\n"} {
		if got := w.read(w.repo, name); got != want {
			t.Errorf("%s has %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(w.repo, "gone.txt")); !os.IsNotExist(err) {
		t.Errorf("a file that was deleted in the cloud: %v", err)
	}
	if n := w.git(w.repo, "worktree", "list"); strings.Contains(n, "\n") {
		t.Errorf("worktrees: %s", n)
	}
	w.wantClean()
}

var changedSince = map[string]func(w *workTrip){
	"a file was edited":          func(w *workTrip) { w.write(w.repo, "a.txt", "mine\n") },
	"something else is staged":   func(w *workTrip) { w.git(w.repo, "add", "a.txt") },
	"nothing is staged any more": func(w *workTrip) { w.git(w.repo, "reset", "-q") },
	"another commit":             func(w *workTrip) { w.git(w.repo, "commit", "-qm", "mine") },
	"another branch":             func(w *workTrip) { w.git(w.repo, "stash", "-qu"); w.git(w.repo, "switch", "-q", "main") },
	"no branch":                  func(w *workTrip) { w.git(w.repo, "checkout", "-q", "--detach") },
	"an untracked file is new":   func(w *workTrip) { w.write(w.repo, "mine.txt", "mine\n") },
	"an ignored file is in the way": func(w *workTrip) {
		w.write(w.repo, ".git/info/exclude", "cloud/\n")
		w.write(w.repo, "cloud/made.txt", "mine\n")
	},
	"a folder is where a file comes": func(w *workTrip) {
		w.write(w.repo, ".git/info/exclude", "cloud/\n")
		w.write(w.repo, "cloud/made.txt/mine", "mine\n")
	},
	"a file is where a folder comes": func(w *workTrip) { w.write(w.repo, ".git/info/exclude", "cloud\n"); w.write(w.repo, "cloud", "mine\n") },
	"the commits were rewritten there": func(w *workTrip) {
		w.git(w.sandbox, "commit", "-q", "--amend", "-m", "x")
		w.git(w.sandbox, "reset", "-q", "--soft", "HEAD~2")
		w.git(w.sandbox, "commit", "-qm", "squashed")
	},
	"the branch's name is in use there": func(w *workTrip) { w.git(w.repo, "branch", "ton618/go-on"); w.write(w.repo, "a.txt", "mine\n") },
}

// Whatever changed on the device since: its folder stays byte for byte, and the work of the cloud is beside it.
func besideTheFolder(t *testing.T, w *workTrip, change func(w *workTrip)) {
	change(w)
	before, refs := w.state(w.repo), w.git(w.repo, "for-each-ref", "refs/heads")
	got, err := w.comeBack()
	if err != nil || got.InPlace || got.Worktree == "" {
		t.Fatalf("%+v, %v", got, err)
	}
	if now := w.state(w.repo); now != before {
		t.Errorf("the person's folder changed.\nbefore:\n%s\nafter:\n%s", before, now)
	}
	for _, ref := range strings.Split(refs, "\n") {
		if !strings.Contains(w.git(w.repo, "for-each-ref", "refs/heads"), ref) {
			t.Errorf("a branch of the person moved: %s", ref)
		}
	}
	w.write(w.repo, ".git/info/exclude", "") // a rule of a case counts in the worktree too
	if a, b := w.git(got.Worktree, "status", "--porcelain"), w.git(w.sandbox, "status", "--porcelain"); a != b {
		t.Errorf("in the worktree:\n%s\nin the sandbox:\n%s", a, b)
	}
	if a, b := w.git(got.Worktree, "rev-parse", "HEAD"), w.git(w.sandbox, "rev-parse", "HEAD"); a != b {
		t.Errorf("commit %s, want %s", a, b)
	}
	for _, f := range []string{"a.txt", "b.txt", "staged.txt", "new.txt", "cloud/made.txt"} {
		if a, b := w.read(got.Worktree, f), w.read(w.sandbox, f); a != b {
			t.Errorf("%s has %q, want %q", f, a, b)
		}
	}
	w.wantClean()
}

// brokenAt fails the command that has the given text, as a device that goes away in the middle.
type brokenAt struct {
	*target.LocalTarget
	text string
}

func (b brokenAt) ExecOnce(ctx context.Context, r target.ExecRequest) (*target.ExecResult, error) {
	if strings.Contains(r.Command, b.text) {
		return &target.ExecResult{ExitCode: 1, Stderr: "broken"}, nil
	}
	return b.LocalTarget.ExecOnce(ctx, r)
}

func failsCleanly(t *testing.T, w *workTrip) {
	before, branches := w.state(w.repo), w.git(w.repo, "for-each-ref", "refs/heads")
	if _, err := target.ReturnGitWork(t.Context(), w.device, target.GitWorkReturn{Repo: w.repo, After: io.LimitReader(bytes.NewReader(w.left), 100), Branch: "x"}, true); err == nil {
		t.Error("half a bundle came back")
	}
	back, _ := w.pack(w.sandbox, true, cloudsync.Request{Base: w.base, Branch: "ton618/go-on"})
	if _, err := target.ReturnGitWork(t.Context(), brokenAt{w.device, "read-tree -m -u HEAD"}, target.GitWorkReturn{Repo: w.repo, After: bytes.NewReader(back), Branch: "ton618/go-on"}, false); err == nil {
		t.Error("a worktree without its files")
	}
	if now := w.state(w.repo); now != before || w.git(w.repo, "for-each-ref", "refs/heads") != branches {
		t.Errorf("the device changed:\n%s", now)
	}
	if n := w.git(w.repo, "worktree", "list"); strings.Contains(n, "\n") {
		t.Errorf("worktrees: %s", n)
	}
	w.wantClean()
}
