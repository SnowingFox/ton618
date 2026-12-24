package cloudsync_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// serverRig is a sandbox checkout whose origin can't be reached from there, and a Git host that only the server talks to.
type serverRig struct {
	*pushRig
	host    cloudsync.Host
	pushes  atomic.Int32
	answer  func(w http.ResponseWriter, r *http.Request, next http.Handler) // of the host to a push
	sent    []byte                                                          // what the sandbox gave the server
	allowed func() error                                                    // MayWrite
	writing atomic.Bool
}

func newServerRig(t *testing.T) *serverRig {
	t.Helper()
	r := &serverRig{pushRig: newPushRig(t)}
	backend := &cgi.Handler{Path: filepath.Join(r.git(r.work, "--exec-path"), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(r.remote), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=ada"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if name, secret, _ := req.BasicAuth(); name != "ada" || secret != "token-of-ada" {
			w.Header().Set("WWW-Authenticate", `Basic realm="host"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(req.URL.Path, "/git-receive-pack") {
			r.pushes.Add(1)
			if r.answer != nil {
				r.answer(w, req, backend)
				return
			}
		}
		backend.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.git(r.remote, "config", "uploadpack.allowFilter", "true")
	r.git(r.remote, "config", "http.receivepack", "true")
	r.host = cloudsync.Host{Root: srv.URL + "/remote.git", Username: "ada", Secret: "token-of-ada", Client: srv.Client()}
	r.git(r.work, "remote", "set-url", "origin", "https://nobody.invalid/remote.git")
	return r
}

func (r *serverRig) open() (*cloudsync.ServerPush, error) {
	return cloudsync.OpenServerPush(r.t.Context(), r.host, cloudsync.ServerPush{Branch: "ton/fix", Default: "main",
		Stream: func(ctx context.Context, script string, stdin []byte, w io.Writer) error {
			res, err := r.push().Run(ctx, script, stdin)
			if err == nil && res.ExitCode != 0 {
				err = errors.New(res.Stderr)
			}
			r.sent = []byte(res.Stdout)
			_, _ = w.Write(r.sent)
			return err
		},
		MayWrite: func(context.Context) (func(), error) {
			if r.allowed != nil {
				if err := r.allowed(); err != nil {
					return nil, err
				}
			}
			r.writing.Store(true)
			return func() { r.writing.Store(false) }, nil
		}})
}

// save saves the checkout and asks for the proof, like the saver does.
func (r *serverRig) save() (res cloudsync.PushResult, left []string, doubt string, err error) {
	r.t.Helper()
	remote, err := r.open()
	if err != nil {
		return res, nil, "", err
	}
	defer remote.Close()
	p := r.push()
	p.Remote = remote
	if res, err = p.SaveAndPush(r.t.Context(), "WIP"); err != nil {
		return res, nil, "", err
	}
	proof, err := p.Complete(r.t.Context(), filepath.Dir(r.work)+"/work")
	return res, proof.Left, proof.Doubt, err
}

func (r *serverRig) remoteTip(branch string) string {
	out, err := exec.Command("git", "-C", r.remote, "rev-parse", "-q", "--verify", "refs/heads/"+branch).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestServerSavesABranchWithoutACredentialInTheSandbox(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.write("committed.txt", "one\n")
	r.commit("one")
	r.write("draft.txt", "two\n")
	res, left, doubt, err := r.save()
	if err != nil || doubt != "" || len(left) != 0 || res.Commit == "" {
		t.Fatalf("save: %+v, %v, %q, %v", res, left, doubt, err)
	}
	head := r.git(r.work, "rev-parse", "HEAD")
	if got := r.remoteTip("ton/fix"); got != head || got != res.Commit {
		t.Fatalf("the host has %s, the checkout %s, the save says %s", got, head, res.Commit)
	}
	if got := r.git(r.remote, "show", "ton/fix:draft.txt"); got != "two" {
		t.Errorf("draft.txt = %q", got)
	}
	if size := len(r.sent); size == 0 || size > 4000 {
		t.Errorf("the sandbox sent %d bytes: only the new commits have to go", size)
	}
	// Once more, with nothing new: nothing is written, and it is proven again.
	if res, left, doubt, err = r.save(); err != nil || doubt != "" || len(left) != 0 {
		t.Errorf("a second save: %+v, %v, %q, %v", res, left, doubt, err)
	}
	if n := r.pushes.Load(); n != 1 {
		t.Errorf("%d pushes, want 1", n)
	}
	r.write("draft.txt", "three\n")
	if _, _, doubt, err = r.save(); err != nil || doubt != "" || r.remoteTip("ton/fix") != r.git(r.work, "rev-parse", "HEAD") {
		t.Errorf("a third save: %q, %v", doubt, err)
	}
	if out, _ := exec.Command("grep", "-rl", "token-of-ada", filepath.Dir(r.work)).Output(); len(out) != 0 {
		t.Errorf("the credential is in the sandbox: %s", out)
	}
}

// Another branch at the host has the commit already, so there is nothing to send. The branch itself still has to get it.
func TestServerSavesACommitThatAnotherBranchHas(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.write("a.txt", "a\n")
	sha := r.commit("a")
	r.git(r.work, "push", "-q", r.remote, sha+":refs/heads/elsewhere")
	res, _, doubt, err := r.save()
	if err != nil || doubt != "" || r.remoteTip("ton/fix") != sha || res.Commit != sha || len(r.sent) != 0 {
		t.Errorf("%+v, %q, %v; the host has %q, sent %d bytes", res, doubt, err, r.remoteTip("ton/fix"), len(r.sent))
	}
}

func TestServerNeverOverwritesAndNeverGuesses(t *testing.T) {
	t.Parallel()
	elsewhere := func(r *serverRig, from string) string {
		clone := filepath.Join(r.t.TempDir(), "elsewhere")
		r.git(filepath.Dir(clone), "clone", "-q", r.remote, clone)
		r.git(clone, "checkout", "-q", "-B", "ton/fix", from)
		writeFile(r.t, clone, "theirs.txt", "x")
		r.git(clone, "add", "-A")
		r.git(clone, "commit", "-qm", "theirs")
		r.git(clone, "push", "-q", "-f", "origin", "ton/fix")
		return r.git(clone, "rev-parse", "HEAD")
	}
	drop := func(w http.ResponseWriter) {
		c, _, _ := w.(http.Hijacker).Hijack()
		_ = c.Close()
	}
	for name, tc := range map[string]struct {
		before func(r *serverRig) string // the save; the commit of somebody else
		during func(r *serverRig, theirs *string) func(w http.ResponseWriter, req *http.Request, next http.Handler)
		allow  error
		want   error  // of the save
		tip    string // at the host afterwards: "mine", "theirs", "old" or "none"
		pushes int32
		again  bool // the next save works
	}{
		"somebody pushed other commits before": {before: func(r *serverRig) string { return elsewhere(r, "origin/ton/fix") }, want: cloudsync.ErrNotOnTop, tip: "theirs"},
		"somebody pushes between check and write": {during: func(r *serverRig, theirs *string) func(http.ResponseWriter, *http.Request, http.Handler) {
			return func(w http.ResponseWriter, req *http.Request, next http.Handler) {
				*theirs = elsewhere(r, "origin/ton/fix")
				next.ServeHTTP(w, req)
			}
		}, want: cloudsync.ErrRemoteMoved, tip: "theirs", pushes: 1},
		"somebody deletes the branch in between": {during: func(r *serverRig, theirs *string) func(http.ResponseWriter, *http.Request, http.Handler) {
			return func(w http.ResponseWriter, req *http.Request, next http.Handler) {
				r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix")
				next.ServeHTTP(w, req)
			}
		}, want: cloudsync.ErrRemoteMoved, tip: "none", pushes: 1, again: true},
		"the answer to the push is lost": {during: func(r *serverRig, theirs *string) func(http.ResponseWriter, *http.Request, http.Handler) {
			return func(w http.ResponseWriter, req *http.Request, next http.Handler) {
				next.ServeHTTP(httptest.NewRecorder(), req)
				drop(w)
			}
		}, tip: "mine", pushes: 1, again: true},
		"the push is lost": {during: func(r *serverRig, theirs *string) func(http.ResponseWriter, *http.Request, http.Handler) {
			return func(w http.ResponseWriter, _ *http.Request, _ http.Handler) { drop(w) }
		}, want: errAny, tip: "old", pushes: 1, again: true},
		"nobody may write now": {allow: errors.New("a side chat reads"), want: errAny, tip: "old", again: true},
		"the host refuses the push": {during: func(r *serverRig, theirs *string) func(http.ResponseWriter, *http.Request, http.Handler) {
			return func(w http.ResponseWriter, _ *http.Request, _ http.Handler) { w.WriteHeader(http.StatusForbidden) }
		}, want: errAny, tip: "old", pushes: 1, again: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, theirs := newServerRig(t), ""
			r.write("mine.txt", "1\n")
			r.commit("first")
			if _, _, doubt, err := r.save(); err != nil || doubt != "" {
				t.Fatal(doubt, err)
			}
			old := r.remoteTip("ton/fix")
			r.pushes.Store(0)
			r.write("mine.txt", "2\n")
			if tc.before != nil {
				theirs = tc.before(r)
			}
			if tc.during != nil {
				r.answer = tc.during(r, &theirs)
			}
			if tc.allow != nil {
				r.allowed = func() error { return tc.allow }
			}
			_, _, doubt, err := r.save()
			switch {
			case tc.want == nil && (err != nil || doubt != ""):
				t.Errorf("%q, %v", doubt, err)
			case errors.Is(tc.want, errAny) && err == nil, tc.want != nil && !errors.Is(tc.want, errAny) && !errors.Is(err, tc.want):
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			want := map[string]string{"mine": r.git(r.work, "rev-parse", "HEAD"), "theirs": theirs, "old": old, "none": ""}[tc.tip]
			if got := r.remoteTip("ton/fix"); got != want {
				t.Errorf("the host has %q, want %s (%q)", got, tc.tip, want)
			}
			if n := r.pushes.Load(); n != tc.pushes {
				t.Errorf("%d pushes, want %d", n, tc.pushes)
			}
			if r.writing.Load() {
				t.Error("the right to write was not given back")
			}
			if got := r.git(r.work, "show", "HEAD:mine.txt"); got != "2" {
				t.Errorf("the work in the sandbox is %q", got)
			}
			r.answer, r.allowed = nil, nil
			if _, _, doubt, err := r.save(); (err == nil && doubt == "") != tc.again {
				t.Errorf("the next save: %q, %v, want it to work: %v", doubt, err, tc.again)
			}
		})
	}
}

var errAny = errors.New("any")

func TestServerLeavesNothingBehind(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	r := newServerRig(t)
	r.write("a.txt", "a\n")
	if _, _, doubt, err := r.save(); err != nil || doubt != "" {
		t.Fatal(doubt, err)
	}
	r.host.Secret = "old"
	if _, _, _, err := r.save(); err == nil {
		t.Fatal("the host took an old credential")
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "cloud-save-*")); len(left) != 0 {
		t.Errorf("left on the server: %v", left)
	}
}

// The server looks itself at what would be published, whatever the sandbox said about it.
func TestServerChecksWhatItPublishes(t *testing.T) {
	t.Parallel()
	t.Run("a secret file in an earlier commit", func(t *testing.T) {
		t.Parallel()
		r := newServerRig(t)
		r.write(".env", secretText)
		r.commit("oops")
		r.git(r.work, "rm", "-q", ".env")
		r.git(r.work, "commit", "-qm", "gone")
		remote, err := r.open()
		if err != nil {
			t.Fatal(err)
		}
		defer remote.Close()
		var denied *cloudsync.DeniedFilesError
		if err := remote.Publish(t.Context(), r.git(r.work, "rev-parse", "HEAD")); !errors.As(err, &denied) || !slices.Equal(denied.Names, []string{".env"}) {
			t.Errorf("Publish = %v", err)
		}
		if res, _, _, _ := r.save(); !slices.Equal(res.Refused, []string{".env"}) {
			t.Errorf("save: %+v", res)
		}
		if r.remoteTip("ton/fix") != "" || r.pushes.Load() != 0 {
			t.Error("something was pushed")
		}
	})
	t.Run("a file in Git LFS", func(t *testing.T) {
		t.Parallel()
		r := newServerRig(t)
		r.write("big.bin", "version https://git-lfs.github.com/spec/v1\noid sha256:"+strings.Repeat("a", 64)+"\nsize 9\n")
		if _, _, _, err := r.save(); !errors.Is(err, cloudsync.ErrUnchecked) || r.pushes.Load() != 0 {
			t.Errorf("save: %v", err)
		}
	})
	t.Run("not a commit", func(t *testing.T) {
		t.Parallel()
		r := newServerRig(t)
		remote, err := r.open()
		if err != nil {
			t.Fatal(err)
		}
		defer remote.Close()
		for _, sha := range []string{"", "HEAD", "--all", strings.Repeat("0", 40), r.git(r.work, "rev-parse", "HEAD^{tree}")} {
			if err := remote.Publish(t.Context(), sha); err == nil {
				t.Errorf("Publish(%q) worked", sha)
			}
		}
		if r.pushes.Load() != 0 {
			t.Error("something was pushed")
		}
	})
	t.Run("the default branch", func(t *testing.T) {
		r := newServerRig(t)
		for _, branch := range []string{"main", "", "-f", "a:b", "a b"} {
			if s, err := cloudsync.OpenServerPush(t.Context(), r.host, cloudsync.ServerPush{Branch: branch, Default: "main"}); err == nil {
				s.Close()
				t.Errorf("branch %q is accepted", branch)
			}
		}
	})
	t.Run("a wrong credential", func(t *testing.T) {
		t.Parallel()
		r := newServerRig(t)
		r.host.Secret = "old"
		_, err := r.open()
		if err == nil || !strings.Contains(err.Error(), "returned error: 401") || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("open: %v", err)
		}
	})
}

// A change after the commit was taken stays unsaved.
func TestServerProofIsForTheCommitThatArrived(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(r *serverRig){
		"an edit":        func(r *serverRig) { r.write("late.txt", "x") },
		"a commit":       func(r *serverRig) { r.write("late.txt", "x"); r.commit("late") },
		"another branch": func(r *serverRig) { r.git(r.work, "checkout", "-q", "-b", "ton/other") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newServerRig(t)
			r.write("a.txt", "a\n")
			r.allowed = func() error { change(r); return nil }
			_, left, doubt, err := r.save()
			if err == nil && doubt == "" && len(left) == 0 {
				t.Error("it counts as saved")
			}
		})
	}
}

// The server has read the host once. Another client deletes a topic branch
// before our no-op save checks whether it still has a durable copy.
func TestServerProofReadsTheHostAgain(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.write("report.csv", "work\n")
	tip := r.commit("report")
	r.git(r.work, "push", "-q", r.remote, tip+":refs/heads/ton/fix")
	remote, err := r.open()
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	p := r.push()
	p.Remote = remote
	r.git(r.remote, "update-ref", "-d", "refs/heads/ton/fix")
	if r.remoteTip("ton/fix") != "" {
		t.Fatal("setup: branch still exists")
	}
	res, err := p.SaveAndPush(t.Context(), "WIP")
	if err != nil {
		t.Log("refused", err)
		return
	}
	proof, err := p.CompleteOwn(t.Context(), r.work, nil)
	left, doubt := proof.Left, proof.Doubt
	now := r.remoteTip("ton/fix")
	t.Logf("commit=%q host=%q work=%q left=%v doubt=%q err=%v writes=%d", res.Commit, now, tip, left, doubt, err, r.pushes.Load())
	if now != tip && err == nil && doubt == "" && len(left) == 0 {
		t.Error("saved even though no branch holds report.csv")
	}
}

// What the host has already is saved, wherever it is: a pull request that was merged and whose branch is gone, or a branch
// that somebody went on with. The server looks, because the sandbox can't fetch (TON-467).
func TestServerKnowsWorkThatTheHostHas(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		host func(r *serverRig, elsewhere, tip string)
	}{
		"merged, and the branch is gone": {func(r *serverRig, elsewhere, tip string) {
			r.git(elsewhere, "checkout", "-q", "main")
			r.git(elsewhere, "merge", "-q", "--no-ff", "-m", "merge", tip)
			r.git(elsewhere, "push", "-q", "origin", "main")
			r.git(elsewhere, "push", "-q", "origin", ":ton/fix")
		}},
		"somebody went on with the branch": {func(r *serverRig, elsewhere, _ string) {
			commitIn(r.pushRig, elsewhere, "more.txt", "x")
			r.git(elsewhere, "push", "-q", "origin", "ton/fix")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newServerRig(t)
			r.write("a.txt", "a\n")
			r.commit("a")
			if _, _, doubt, err := r.save(); err != nil || doubt != "" {
				t.Fatal(doubt, err)
			}
			tip := r.git(r.work, "rev-parse", "HEAD")
			elsewhere := filepath.Join(t.TempDir(), "elsewhere")
			r.git(filepath.Dir(elsewhere), "clone", "-q", "-b", "ton/fix", r.remote, elsewhere)
			tc.host(r, elsewhere, tip)
			was := r.remoteTip("ton/fix")
			r.pushes.Store(0)
			_, left, doubt, err := r.save()
			if err != nil || doubt != "" || len(left) != 0 {
				t.Errorf("save: %v, %q, %v", left, doubt, err)
			}
			if n := r.pushes.Load(); n != 0 || r.remoteTip("ton/fix") != was {
				t.Errorf("%d pushes, the branch is %q, was %q", n, r.remoteTip("ton/fix"), was)
			}
		})
	}
}
