package turn

import (
	"context"
	"errors"
	"fmt"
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
	return r.Command == "git" && len(r.Args) > 0 && r.Args[0] == "fetch"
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
		{"error: RPC failed; HTTP 502 curl 22 The requested URL returned error: 502", true},
		{"fatal: Authentication failed for 'https://github.com/a/b/'", false},
		{"remote: Repository not found.\nfatal: repository 'https://github.com/a/b/' not found", false},
		{"fatal: could not read Username for 'https://github.com': terminal prompts disabled", false},
		{"git@github.com: Permission denied (publickey).\nfatal: the remote end hung up unexpectedly", false},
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
