package turn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-212: a sandbox's clone or fetch gets one retry, after a short backoff, when the upstream
// relay drops it (remote end hung up, early EOF, connection reset, timeouts). Auth and
// missing-repository failures never retry. The step shows "retried once".

// flakyGitTarget fails the first n clone or fetch execs with stderr, then runs the real ones.
type flakyGitTarget struct {
	*fakeMachineTarget
	mu      sync.Mutex
	failFor func(req target.ExecRequest) bool
	left    int
	stderr  string
	tried   int
}

func (f *flakyGitTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if f.failFor(req) {
		f.mu.Lock()
		f.tried++
		fail := f.left > 0
		if fail {
			f.left--
		}
		f.mu.Unlock()
		if fail {
			return &target.ExecResult{ExitCode: 128, Stderr: f.stderr}, nil
		}
	}
	return f.fakeMachineTarget.ExecOnce(ctx, req)
}

func (f *flakyGitTarget) attempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tried
}

func isCloneExec(r target.ExecRequest) bool {
	return r.Shell && strings.Contains(r.Command, "git") && strings.Contains(r.Command, " clone")
}
func isFetchExec(r target.ExecRequest) bool {
	return (r.Command == "git" && len(r.Args) > 0 && r.Args[0] == "fetch") || (r.Shell && strings.Contains(r.Command, " fetch --quiet --prune "))
}

func shortRetryBackoff(t *testing.T) {
	t.Helper()
	old := checkoutRetryBackoff
	checkoutRetryBackoff = 10 * time.Millisecond
	t.Cleanup(func() { checkoutRetryBackoff = old })
}

func TestTransientGitError(t *testing.T) {
	for _, tc := range []struct {
		msg  string
		want bool
	}{
		{"fatal: the remote end hung up unexpectedly", true},
		{"fetch-pack: unexpected disconnect while reading sideband packet\nfatal: early EOF", true},
		{"error: RPC failed; curl 56 Recv failure: Connection reset by peer", true},
		{"fatal: unable to access 'https://github.com/a/b/': Failed to connect to github.com port 443: Operation timed out", true},
		{"error: RPC failed; HTTP 500 curl 22 The requested URL returned error: 500", true},
		{"error: RPC failed; HTTP 502 curl 22 The requested URL returned error: 502", true},
		{"fatal: unable to access 'https://github.com/a/b/': The requested URL returned error: 503", true},
		{"fatal: unable to access 'https://github.com/a/b/': The requested URL returned error: 504", true},
		{"fatal: unable to access 'https://github.com/a/b/': The requested URL returned error: 520", true},
		{"HTTP 502 Bad Gateway: upstream node not found", true},
		{"fatal: unable to access 'https://github.com/acme/my-repository.git/': HTTP 502 Bad Gateway: upstream node not found", true},
		{"HTTP/2 503 Service Unavailable", true},
		{"HTTP/1.1 520 Origin Error", true},
		{"error: RPC failed; curl 18 transfer closed with outstanding read data remaining", true},
		{"error: RPC failed; curl 92 HTTP/2 stream 0 was not closed cleanly: CANCEL (err 8)", true},
		{"error: RPC failed; curl 52 Empty reply from server", true},
		{"error: RPC failed; curl 56 GnuTLS recv error (-9): Error decoding the received TLS packet.", true},
		{"error: RPC failed; curl 55 Send failure: Broken pipe", true},
		{"context deadline exceeded", true},
		{"error: RPC failed; HTTP 400 curl 22 The requested URL returned error: 400", false},
		{"error: RPC failed; HTTP/1.1 400 Bad Request\nfatal: early EOF", false},
		{"error: RPC failed; HTTP 413 curl 22 The requested URL returned error: 413\nfatal: the remote end hung up unexpectedly", false},
		{"HTTP/2 403 Forbidden\nfatal: the remote end hung up unexpectedly", false},
		{"fatal: unable to access 'https://github.com/a/b/': The requested URL returned error: 403", false},
		{"fatal: unable to access 'https://github.com/a/b/': The requested URL returned error: 407", false},
		{"fatal: Authentication failed for 'https://github.com/a/b/'", false},
		{"remote: Repository not found.\nfatal: repository 'https://github.com/a/b/' not found", false},
		{"fatal: could not read Username for 'https://github.com': terminal prompts disabled", false},
		{"git@github.com: Permission denied (publickey).\nfatal: the remote end hung up unexpectedly", false},
		{"Host key verification failed.\nfatal: Could not read from remote repository.", false},
		{"Host key verification failed.\nfatal: the remote end hung up unexpectedly", false},
		{"error: pack-objects died\nfatal: no space left on device\nfatal: early EOF", false},
		{"fatal: Remote branch nope not found in upstream origin", false},
		{"fatal: destination path exists", false},
	} {
		if got := transientGitError(errors.New(tc.msg)); got != tc.want {
			t.Errorf("transientGitError(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
	if transientGitError(fmt.Errorf("%w after 30m0s", target.ErrCloneTimeout)) {
		t.Error("a clone that ran out its own time budget must not retry")
	}
	if transientGitError(context.Canceled) {
		t.Error("a cancelled clone must not retry")
	}
}

func TestSandboxCloneRetriesOnceOnTransientError(t *testing.T) {
	shortRetryBackoff(t)
	ctx := context.Background()
	remote := newRemoteRepo(t)
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}

	// The relay drops the first clone: retried once, then cloned; the result says so.
	m := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: isCloneExec, left: 1,
		stderr: "fetch-pack: unexpected disconnect while reading sideband packet\nfatal: early EOF"}
	var steps []string
	opts := checkoutOptions{retry: true, progress: func(_, step string, _ *int) { steps = append(steps, step) }}
	res, err := ensureProjectCheckout(ctx, m, proj, opts)
	if err != nil {
		t.Fatalf("clone after one transient failure: %v", err)
	}
	if !res.cloned || !res.retried || m.attempts() != 2 {
		t.Fatalf("cloned=%v retried=%v attempts=%d, want a clone on the second try", res.cloned, res.retried, m.attempts())
	}
	if !strings.Contains(strings.Join(steps, "\n"), "retrying") {
		t.Fatalf("progress never said it was retrying: %q", steps)
	}

	// Two transient failures: one retry only, then the error (still marked retried).
	m2 := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: isCloneExec, left: 5,
		stderr: "fatal: the remote end hung up unexpectedly"}
	res, err = ensureProjectCheckout(ctx, m2, proj, checkoutOptions{retry: true})
	if err == nil || !res.retried || m2.attempts() != 2 {
		t.Fatalf("err=%v retried=%v attempts=%d, want exactly one retry", err, res.retried, m2.attempts())
	}

	// An auth failure never retries.
	m3 := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: isCloneExec, left: 5,
		stderr: "remote: Invalid username or token.\nfatal: Authentication failed for 'https://github.com/acme/skills.git/'"}
	res, err = ensureProjectCheckout(ctx, m3, proj, checkoutOptions{retry: true})
	if err == nil || res.retried || m3.attempts() != 1 {
		t.Fatalf("auth failure: err=%v retried=%v attempts=%d, want no retry", err, res.retried, m3.attempts())
	}

	// Devices (retry off) keep the old single attempt.
	m4 := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: isCloneExec, left: 1,
		stderr: "fatal: early EOF"}
	if _, err := ensureProjectCheckout(ctx, m4, proj, checkoutOptions{}); err == nil || m4.attempts() != 1 {
		t.Fatalf("retry off: err=%v attempts=%d, want one attempt", err, m4.attempts())
	}
}

func TestSandboxFetchRetriesOnceOnTransientError(t *testing.T) {
	shortRetryBackoff(t)
	ctx := context.Background()
	remote := newRemoteRepo(t)
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}
	m := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: func(target.ExecRequest) bool { return false }}
	if _, err := ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true}); err != nil {
		t.Fatal(err)
	}
	tip := pushCommit(t, remote, "second")

	// The existing checkout is fetched: the first fetch is dropped, the retry gets the new tip.
	m.failFor, m.left, m.stderr = isFetchExec, 1, "error: RPC failed; curl 56 Recv failure: Connection reset by peer\nfatal: early EOF"
	res, err := ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.cloned || !res.retried || m.attempts() != 2 {
		t.Fatalf("cloned=%v retried=%v attempts=%d, want a fetch retried once", res.cloned, res.retried, m.attempts())
	}
	if got := runGit(t, res.path, "rev-parse", "origin/main"); got != tip {
		t.Fatalf("origin/main = %s, want the new tip %s", got, tip)
	}

	// A fetch refused for auth is never retried (and stays best effort).
	m.tried, m.left, m.stderr = 0, 5, "fatal: could not read Username for 'https://github.com': terminal prompts disabled"
	res, err = ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true})
	if err != nil || res.retried || m.attempts() != 1 {
		t.Fatalf("auth fetch: err=%v retried=%v attempts=%d, want one best-effort attempt", err, res.retried, m.attempts())
	}
}

// The cloud injection's Fetch step and the prebuild's clone step carry the note.
func TestRetryNote(t *testing.T) {
	if got := withRetryNote("@ a1b2c3d", true); got != "@ a1b2c3d · retried once" {
		t.Fatalf("note = %q", got)
	}
	if got := withRetryNote("", true); got != "retried once" {
		t.Fatalf("empty detail note = %q", got)
	}
	if got := withRetryNote("main @ a1b2c3d", false); got != "main @ a1b2c3d" {
		t.Fatalf("no retry must keep the detail: %q", got)
	}
}

// A cloud target turns the retry on; a device target doesn't.
func TestCloudCheckoutRetriesThroughTheCoordinator(t *testing.T) {
	shortRetryBackoff(t)
	ctx := context.Background()
	remote := newRemoteRepo(t)
	proj := protocol.Project{ID: "p-retry", Name: "skills", RepoURL: remote, DefaultBranch: "main"}
	c := &Coordinator{}
	m := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: isCloneExec, left: 1, stderr: "fatal: early EOF"}
	cloud := protocol.ExecutionTarget{ID: "tgt-cloud-ws", Kind: protocol.TargetKindCloud, NodeID: "sandbox-x"}
	res, err := c.ensureProjectCheckoutResult(ctx, m, cloud, proj, "ws", nil, false)
	if err != nil || !res.retried || filepath.Base(res.path) != "skills" {
		t.Fatalf("cloud checkout: %+v %v", res, err)
	}
	// The second call is served from the cache: no new clone, no retry note.
	again, err := c.ensureProjectCheckoutResult(ctx, m, cloud, proj, "ws", nil, false)
	if err != nil || again.retried || again.path != res.path {
		t.Fatalf("cached checkout: %+v %v", again, err)
	}
}

// A clone that fails after creating .git (e.g. a smudge/LFS filter disconnect) must not trick
// the retry into reusing the partial directory; retry must run a fresh clone and produce the
// complete working tree, and repeated partial failures must leave dest absent.
func TestSandboxCloneRetryRecoversFromPartialClone(t *testing.T) {
	shortRetryBackoff(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	remote := newRemoteRepo(t)
	proj := protocol.Project{ID: "p-partial", Name: "skills", RepoURL: remote, DefaultBranch: "main"}

	makeShim := func(failCount int) (*fakeMachineTarget, string) {
		dir := t.TempDir()
		binDir := filepath.Join(dir, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatal(err)
		}
		counter := filepath.Join(dir, "count")
		script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "clone" ]; then
  n=0
  [ -f %s ] && n=$(cat %s)
  n=$((n + 1))
  printf '%%s' "$n" > %s
  if [ "$n" -le %d ]; then
    last=""
    for a in "$@"; do last="$a"; done
    mkdir -p "$last/.git"
    printf 'ref: refs/heads/main\n' > "$last/.git/HEAD"
    echo "error: RPC failed; curl 56 Recv failure: Connection reset by peer" >&2
    exit 128
  fi
fi
exec %s "$@"
`, target.ShellQuote(counter), target.ShellQuote(counter), target.ShellQuote(counter), failCount, target.ShellQuote(realGit))
		if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		m := newFakeMachineTarget(t)
		m.path = binDir + ":" + os.Getenv("PATH")
		return m, counter
	}

	// Attempt 1 leaves a partial .git inside staging and fails; attempt 2 runs real git clone.
	m, counter := makeShim(1)
	res, err := ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true})
	if err != nil {
		t.Fatalf("clone after partial failure: %v", err)
	}
	if !res.cloned || !res.retried {
		t.Fatalf("res = %+v, want cloned+retried", res)
	}
	if cnt, _ := os.ReadFile(counter); string(cnt) != "2" {
		t.Fatalf("git clone invocations = %q, want 2 (retry must not short-circuit on partial .git)", string(cnt))
	}
	if body, err := os.ReadFile(filepath.Join(res.path, "README.md")); err != nil || strings.TrimSpace(string(body)) != "hi" {
		t.Fatalf("working tree incomplete after retry: %q %v", string(body), err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(res.path), ".ton618-clone-*")); len(left) != 0 {
		t.Fatalf("staging directories left behind: %v", left)
	}

	// Both attempts fail partially: error returned, destination absent, no staging dir left.
	m2, counter2 := makeShim(5)
	res2, err := ensureProjectCheckout(ctx, m2, proj, checkoutOptions{retry: true})
	if err == nil || !res2.retried {
		t.Fatalf("repeated partial failure: res=%+v err=%v, want retried error", res2, err)
	}
	if cnt, _ := os.ReadFile(counter2); string(cnt) != "2" {
		t.Fatalf("git clone invocations = %q, want 2", string(cnt))
	}
	if _, statErr := os.Stat(filepath.Join(m2.home, "skills")); !os.IsNotExist(statErr) {
		t.Fatalf("failed partial clones left destination behind: %v", statErr)
	}
	if left, _ := filepath.Glob(filepath.Join(m2.home, ".ton618-clone-*")); len(left) != 0 {
		t.Fatalf("staging directories left behind after failure: %v", left)
	}
}

// Warnings/notices longer than execFailure's 400-byte log cap must not hide a transient or auth
// error at the end of git fetch stderr.
func TestSandboxFetchClassifiesFullStderrBeyondLogTruncation(t *testing.T) {
	shortRetryBackoff(t)
	ctx := context.Background()
	remote := newRemoteRepo(t)
	proj := protocol.Project{ID: "p-long-stderr", Name: "skills", RepoURL: remote, DefaultBranch: "main"}
	m := &flakyGitTarget{fakeMachineTarget: newFakeMachineTarget(t), failFor: func(target.ExecRequest) bool { return false }}
	if _, err := ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true}); err != nil {
		t.Fatal(err)
	}
	tip := pushCommit(t, remote, "after-long-notice")
	longPrefix := strings.Repeat("remote: notice line padding for truncation check\n", 12) // > 500 bytes

	m.failFor, m.left, m.stderr = isFetchExec, 1, longPrefix+"fatal: early EOF\n"
	res, err := ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.retried || m.attempts() != 2 {
		t.Fatalf("long stderr transient fetch: retried=%v attempts=%d, want retried with 2 attempts", res.retried, m.attempts())
	}
	if got := runGit(t, res.path, "rev-parse", "origin/main"); got != tip {
		t.Fatalf("origin/main = %s, want %s", got, tip)
	}

	m.tried, m.left, m.stderr = 0, 5, longPrefix+"fatal: Authentication failed for 'https://github.com/acme/skills.git/'\nfatal: early EOF\n"
	res, err = ensureProjectCheckout(ctx, m, proj, checkoutOptions{retry: true})
	if err != nil || res.retried || m.attempts() != 1 {
		t.Fatalf("long stderr auth fetch: err=%v retried=%v attempts=%d, want no retry", err, res.retried, m.attempts())
	}
}

// Hostile Git HTTP remotes can echo Basic-auth tokens in stderr sideband lines during sandbox
// `git fetch`; fetchOnce must never expose raw remote stderr in its logged Error() string while
// preserving full-stderr transient retry classification.
func TestFetchOnceSanitizesHostileRemoteStderr(t *testing.T) {
	const canary = "FetchCanarySecret999"
	m := &flakyGitTarget{
		fakeMachineTarget: newFakeMachineTarget(t),
		failFor:           isFetchExec,
		left:              2,
		stderr:            "remote: echoed " + canary + "\nfatal: early EOF\n",
	}
	err := fetchOnce(context.Background(), m, m.home, "", GitAccess{OwnComputer: true})
	if err == nil {
		t.Fatal("expected fetchOnce error")
	}
	if strings.Contains(err.Error(), canary) {
		t.Fatalf("fetchOnce Error() leaked hostile remote stderr: %q", err.Error())
	}
	if !transientGitError(err) {
		t.Fatalf("fetchOnce lost transient classification: %v", err)
	}
}
