package cloudsync_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// secretText marks the content of every synthetic file that must never reach a remote.
const secretText = "SYNTHETIC_NOT_A_REAL_SECRET"

// envLines is long enough that a few new lines still leave a moved file recognizable as a rename.
var envLines = strings.Repeat("SETTING=a plain value\n", 12)

// pushRig is a bare remote with main, and a clone of it on the thread's branch ton/fix.
type pushRig struct {
	t            *testing.T
	remote, work string
	before       func(script string) // runs before each script in the sandbox
}

func newPushRig(t *testing.T) *pushRig {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	r := &pushRig{t: t, remote: filepath.Join(dir, "remote.git"), work: filepath.Join(dir, "work")}
	r.git(dir, "init", "-q", "--bare", "-b", "main", r.remote)
	r.git(dir, "clone", "-q", r.remote, r.work)
	r.write("app.txt", "v1\n")
	r.commit("init")
	r.git(r.work, "push", "-q", "origin", "HEAD:refs/heads/main")
	r.git(r.work, "fetch", "-q")
	r.git(r.work, "checkout", "-q", "-b", "ton/fix")
	return r
}

func gitTestEnv() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
}

func (r *pushRig) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, gitTestEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *pushRig) write(name, text string) {
	r.t.Helper()
	p := filepath.Join(r.work, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *pushRig) commit(msg string) string {
	r.t.Helper()
	r.git(r.work, "add", "-A")
	r.git(r.work, "commit", "-q", "-m", msg)
	return r.git(r.work, "rev-parse", "HEAD")
}

func (r *pushRig) push() cloudsync.BranchPush {
	return cloudsync.BranchPush{Branch: "ton/fix", Default: "main", Run: func(ctx context.Context, script string, stdin []byte) (cloudsync.ShellOutput, error) {
		if r.before != nil {
			r.before(script)
		}
		cmd := exec.CommandContext(ctx, "sh", "-c", script)
		cmd.Dir, cmd.Env, cmd.Stdin = r.work, gitTestEnv(), bytes.NewReader(stdin)
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return cloudsync.ShellOutput{}, err
		}
		return cloudsync.ShellOutput{Stdout: out.String(), Stderr: errOut.String(), ExitCode: cmd.ProcessState.ExitCode()}, nil
	}}
}

func (r *pushRig) save() cloudsync.PushResult {
	r.t.Helper()
	res, err := r.push().SaveAndPush(context.Background(), "WIP: test")
	if err != nil {
		r.t.Fatalf("SaveAndPush: %v", err)
	}
	return res
}

// noSecretOnRemote looks at every object the remote has, not only at the files of its branches.
func (r *pushRig) noSecretOnRemote() {
	r.t.Helper()
	if strings.Contains(r.git(r.remote, "cat-file", "--batch-all-objects", "--batch"), secretText) {
		r.t.Fatal("a secret file reached the remote")
	}
}

// remoteFiles lists the files of the thread's branch on the remote (nil = no such branch).
func (r *pushRig) remoteFiles() []string {
	r.t.Helper()
	if r.git(r.remote, "for-each-ref", "refs/heads/ton/fix") == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(r.git(r.remote, "ls-tree", "-r", "-z", "--name-only", "ton/fix"), "\x00"), "\x00")
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %q, want %q", what, got, want)
	}
}

func TestSaveAndPushLeavesSecretFilesOut(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		base    map[string]string // files main already has
		change  func(r *pushRig)
		leftOut []string
		pushed  []string // files of the remote branch afterwards
	}{
		"untracked": {
			change:  func(r *pushRig) { r.write(".env", secretText); r.write("new.txt", "work\n") },
			leftOut: []string{".env"}, pushed: []string{"app.txt", "new.txt"},
		},
		"staged by the agent": {
			change: func(r *pushRig) {
				r.write(".env", secretText)
				r.write("app.txt", "v2\n")
				r.git(r.work, "add", "-A")
			},
			leftOut: []string{".env"}, pushed: []string{"app.txt"},
		},
		"staged, then changed again": {
			change: func(r *pushRig) {
				r.write(".env", "x")
				r.write("app.txt", "v2\n")
				r.git(r.work, "add", "-A")
				r.write(".env", secretText)
			},
			leftOut: []string{".env"}, pushed: []string{"app.txt"},
		},
		"tracked and modified": {
			base:    map[string]string{".env": "PORT=1\n"},
			change:  func(r *pushRig) { r.write(".env", secretText); r.write("app.txt", "v2\n") },
			leftOut: []string{".env"}, pushed: []string{".env", "app.txt"},
		},
		"renamed to a harmless name": {
			base: map[string]string{".env": envLines},
			change: func(r *pushRig) {
				r.write("settings.txt", envLines+secretText)
				r.git(r.work, "rm", "-q", ".env")
				r.write("app.txt", "v2\n")
			},
			leftOut: []string{"settings.txt"}, pushed: []string{".env", "app.txt"},
		},
		"renamed to a secret name": {
			base: map[string]string{"settings.txt": envLines},
			change: func(r *pushRig) {
				r.write(".env", envLines+secretText)
				r.git(r.work, "rm", "-q", "settings.txt")
				r.write("app.txt", "v2\n")
			},
			leftOut: []string{".env"}, pushed: []string{"app.txt", "settings.txt"},
		},
		"subfolders, spaces, newlines and capitals": {
			change: func(r *pushRig) {
				for _, n := range []string{"deploy/prod/.env.local", "my keys/id_rsa", "a\nb.pem", "Config/.ENV", "*.key"} {
					r.write(n, secretText)
				}
				r.write("a\nb.txt", "work\n")
				r.write("my notes/to do.txt", "work\n")
			},
			leftOut: []string{"*.key", "Config/.ENV", "a\nb.pem", "deploy/prod/.env.local", "my keys/id_rsa"},
			pushed:  []string{"a\nb.txt", "app.txt", "my notes/to do.txt"},
		},
		"templates are allowed": {
			change: func(r *pushRig) {
				for _, n := range []string{".env.example", ".env.sample", "web/.env.template"} {
					r.write(n, "PORT=\n")
				}
			},
			pushed: []string{".env.example", ".env.sample", "app.txt", "web/.env.template"},
		},
		"a deleted secret file is a normal change": {
			base:   map[string]string{".env": "PORT=1\n"},
			change: func(r *pushRig) { r.git(r.work, "rm", "-q", ".env") },
			pushed: []string{"app.txt"},
		},
		"staged, then put back in the file": {
			change: func(r *pushRig) {
				r.write("app.txt", "only staged\n")
				r.git(r.work, "add", "app.txt")
				r.write("app.txt", "v1\n")
			},
			pushed: []string{"app.txt"},
		},
		"a secret only in the index": {
			change: func(r *pushRig) {
				r.write(".env", secretText)
				r.git(r.work, "add", ".env")
				if err := os.Remove(filepath.Join(r.work, ".env")); err != nil {
					r.t.Fatal(err)
				}
				r.write(".env", "")
			},
			leftOut: []string{".env"}, pushed: []string{"app.txt"},
		},
		"only secret files": {
			change:  func(r *pushRig) { r.write(".env", secretText); r.write("server.key", secretText) },
			leftOut: []string{".env", "server.key"}, pushed: []string{"app.txt"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			if len(tc.base) > 0 {
				for n, text := range tc.base {
					r.write(n, text)
				}
				r.commit("base")
				r.git(r.work, "push", "-q", "origin", "HEAD:refs/heads/main")
			}
			tc.change(r)
			res := r.save()
			r.noSecretOnRemote()
			same(t, "left out", res.LeftOut, tc.leftOut)
			same(t, "refused", res.Refused, nil)
			same(t, "files on the remote", r.remoteFiles(), tc.pushed)
			// What was left out is still in the sandbox, and a second save has nothing new.
			for _, n := range tc.leftOut {
				if _, err := os.Stat(filepath.Join(r.work, n)); err != nil {
					t.Fatalf("%q is gone from the sandbox: %v", n, err)
				}
			}
			again := r.save()
			same(t, "left out the second time", again.LeftOut, tc.leftOut)
			if again.Commit != "" {
				t.Fatalf("the second save pushed %s", again.Commit)
			}
		})
	}
}

func TestPushRefusesCommitsWithSecretFiles(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		commits func(r *pushRig)
		refused []string
	}{
		"in the last commit": {func(r *pushRig) { r.write(".env", secretText); r.commit("add") }, []string{".env"}},
		"added, then deleted": {func(r *pushRig) {
			r.write("a/.env", secretText)
			r.commit("add")
			r.git(r.work, "rm", "-q", "a/.env")
			r.commit("remove")
		}, []string{"a/.env"}},
		"added, then renamed": {func(r *pushRig) {
			r.write("id_rsa", secretText)
			r.commit("add")
			r.git(r.work, "mv", "id_rsa", "notes.txt")
			r.commit("rename")
		}, []string{"id_rsa", "notes.txt"}},
		"on a merged side branch": {func(r *pushRig) {
			r.git(r.work, "checkout", "-q", "-b", "side")
			r.write("s.pem", secretText)
			r.commit("add")
			r.git(r.work, "rm", "-q", "s.pem")
			r.commit("remove")
			r.git(r.work, "checkout", "-q", "ton/fix")
			r.write("b.txt", "b")
			r.commit("b")
			r.git(r.work, "merge", "-q", "--no-edit", "side")
		}, []string{"s.pem"}},
		"in the merge commit itself": {func(r *pushRig) {
			r.git(r.work, "checkout", "-q", "-b", "side")
			r.write("s.txt", "s")
			r.commit("s")
			r.git(r.work, "checkout", "-q", "ton/fix")
			r.write("b.txt", "b")
			r.commit("b")
			r.git(r.work, "merge", "-q", "--no-commit", "side")
			r.write(".env", secretText)
			r.commit("merge")
		}, []string{".env"}},
		"behind a stale remote-tracking ref": {func(r *pushRig) {
			r.write(".env", secretText)
			r.commit("add")
			r.git(r.work, "update-ref", "refs/remotes/origin/gone", "HEAD")
			r.write("b.txt", "b")
			r.commit("b")
		}, []string{".env"}},
		"behind a replaced commit": {func(r *pushRig) {
			r.write(".env", secretText)
			bad := r.commit("add")
			r.git(r.work, "rm", "-q", ".env")
			r.commit("remove")
			r.git(r.work, "replace", bad, r.git(r.work, "rev-parse", "origin/main"))
		}, []string{".env"}},
	} {
		for _, how := range []string{"end of turn", "before the sandbox ends"} {
			t.Run(name+"/"+how, func(t *testing.T) {
				t.Parallel()
				r := newPushRig(t)
				tc.commits(r)
				r.write("later.txt", "uncommitted\n")
				head := r.git(r.work, "rev-parse", "HEAD")
				res, err := r.push().Push(context.Background())
				if how != "end of turn" {
					res, err = r.push().SaveAndPush(context.Background(), "WIP: test")
				}
				if err != nil {
					t.Fatal(err)
				}
				same(t, "refused", res.Refused, tc.refused)
				same(t, "files on the remote", r.remoteFiles(), nil)
				r.noSecretOnRemote()
				if res.Commit != "" || r.git(r.work, "rev-parse", "HEAD") != head {
					t.Fatalf("commit %q; the agent's own commits must stay as they are", res.Commit)
				}
			})
		}
	}
}

// Secret files the remote already has don't stop a push: main moved on, and the branch merged it.
func TestPushIgnoresWhatTheRemoteAlreadyHas(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.write("b.txt", "b")
	r.commit("b")
	r.git(r.work, "push", "-q", "origin", "HEAD:refs/heads/ton/fix")
	// Another clone puts .env on main; this one merges main by address, so origin/main is stale here.
	other := filepath.Join(t.TempDir(), "other")
	r.git(filepath.Dir(other), "clone", "-q", r.remote, other)
	if err := os.WriteFile(filepath.Join(other, ".env"), []byte("PORT=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.git(other, "add", "-A")
	r.git(other, "commit", "-q", "-m", "their own .env")
	r.git(other, "push", "-q", "origin", "HEAD:refs/heads/main")
	r.git(r.work, "pull", "-q", "--no-rebase", "--no-edit", r.remote, "main")
	// main moves once more, to a commit this checkout has never seen.
	r.git(other, "commit", "-q", "--allow-empty", "-m", "later")
	r.git(other, "push", "-q", "origin", "HEAD:refs/heads/main")

	res, err := r.push().Push(context.Background())
	if err != nil || len(res.Refused) > 0 || res.Commit != r.git(r.work, "rev-parse", "HEAD") {
		t.Fatalf("push = %+v, %v", res, err)
	}
	if got := r.git(r.remote, "rev-parse", "ton/fix"); got != res.Commit {
		t.Fatalf("the remote has %s, want %s", got, res.Commit)
	}
	// Nothing new: nothing to do.
	if res, err := r.push().Push(context.Background()); err != nil || res.Commit != "" || len(res.Refused) > 0 {
		t.Fatalf("second push = %+v, %v", res, err)
	}
}

// A merge in progress: files the other side brings in stay in the merge, new secrets do not.
func TestSaveDuringAMergeKeepsTheOtherSide(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.write("b.txt", "b")
	r.commit("b")
	r.git(r.work, "checkout", "-q", "main")
	r.write(".env", "PORT=1\n")
	r.commit("their own .env")
	r.git(r.work, "push", "-q", "origin", "main")
	r.git(r.work, "checkout", "-q", "ton/fix")
	r.git(r.work, "merge", "-q", "--no-commit", "main")
	r.write("new.pem", secretText)
	res := r.save()
	r.noSecretOnRemote()
	same(t, "left out", res.LeftOut, []string{"new.pem"})
	same(t, "files on the remote", r.remoteFiles(), []string{".env", "app.txt", "b.txt"})
}

// When the outgoing commits can't be told, nothing is pushed.
func TestPushNeedsAKnownRange(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(r *pushRig){
		"the remote does not answer": func(r *pushRig) { r.git(r.work, "remote", "set-url", "origin", r.remote+"-gone") },
		"there is no origin":         func(r *pushRig) { r.git(r.work, "remote", "rename", "origin", "upstream") },
		"origin has two push addresses": func(r *pushRig) {
			r.git(r.work, "remote", "set-url", "--add", "--push", "origin", r.remote)
			r.git(r.work, "remote", "set-url", "--add", "--push", "origin", r.remote+"-gone")
		},
		"a commit is missing": func(r *pushRig) {
			r.write("c.txt", "c")
			r.commit("c")
			id := r.git(r.work, "rev-parse", "HEAD~1")
			if err := os.Remove(filepath.Join(r.work, ".git", "objects", id[:2], id[2:])); err != nil {
				r.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			r.write("b.txt", "b")
			r.commit("b")
			breakIt(r)
			if res, err := r.push().Push(context.Background()); err == nil {
				t.Fatalf("Push = %+v, want an error", res)
			}
			if res, err := r.push().SaveAndPush(context.Background(), "WIP"); err == nil {
				t.Fatalf("SaveAndPush = %+v, want an error", res)
			}
			same(t, "files on the remote", r.remoteFiles(), nil)
		})
	}
}

// The checked commit is the one that is pushed, even when the branch moves in between.
func TestPushPublishesOnlyTheCheckedCommit(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.write("b.txt", "b")
	checked := r.commit("b")
	r.before = func(script string) {
		if strings.Contains(script, " push -q ") {
			r.before = nil
			r.write(".env", secretText)
			r.commit("late")
		}
	}
	res, err := r.push().Push(context.Background())
	if err != nil || res.Commit != checked {
		t.Fatalf("push = %+v, %v, want %s", res, err, checked)
	}
	r.noSecretOnRemote()
	same(t, "files on the remote", r.remoteFiles(), []string{"app.txt", "b.txt"})
}

func TestPushStaysOnTheThreadBranch(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.write("b.txt", "b")
	for _, branch := range []string{"main", "someone-else"} {
		r.git(r.work, "checkout", "-q", "-B", branch)
		if _, err := r.push().SaveAndPush(context.Background(), "WIP"); !errors.Is(err, cloudsync.ErrWrongBranch) {
			t.Fatalf("on %s: %v, want ErrWrongBranch", branch, err)
		}
	}
	p := r.push()
	p.Branch = "main"
	r.git(r.work, "checkout", "-q", "main")
	if _, err := p.Push(context.Background()); !errors.Is(err, cloudsync.ErrWrongBranch) {
		t.Fatalf("the default branch: %v, want ErrWrongBranch", err)
	}
	r.git(r.work, "checkout", "-q", "ton/fix")
	res := r.save()
	if res.Commit == "" || r.git(r.work, "log", "-1", "--format=%s") != "WIP: test" {
		t.Fatalf("save = %+v", res)
	}
	if up := r.git(r.work, "rev-parse", "--abbrev-ref", "@{u}"); up != "origin/ton/fix" {
		t.Fatalf("upstream = %s", up)
	}
}

// A repository without a commit: the first save is its first commit.
func TestSaveInAnEmptyRepository(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.git(r.work, "checkout", "-q", "--orphan", "fresh")
	r.git(r.work, "rm", "-rfq", ".")
	r.git(r.work, "branch", "-D", "-q", "ton/fix")
	r.git(r.work, "checkout", "-q", "--orphan", "ton/fix")
	r.write(".env", secretText)
	if res := r.save(); res.Commit != "" || !slices.Equal(res.LeftOut, []string{".env"}) {
		t.Fatalf("only a secret file: %+v", res)
	}
	r.write("a.txt", "a")
	if res := r.save(); res.Commit == "" {
		t.Fatalf("first commit: %+v", res)
	}
	r.noSecretOnRemote()
	same(t, "files on the remote", r.remoteFiles(), []string{"a.txt"})
}
