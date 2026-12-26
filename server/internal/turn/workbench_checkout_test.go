package turn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func deviceOpts() checkoutOptions { return checkoutOptions{device: true} }

// A new device clone goes to ~/.ton618/workbench/<owner>/<repo>; ~ is expanded on the target.
func TestDeviceCheckoutClonesIntoWorkbench(t *testing.T) {
	remote := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	// The remote is a local path (no owner), so the workbench dir is the project name.
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}
	var phases []string
	opts := deviceOpts()
	opts.progress = func(phase, step string, pct *int) { phases = append(phases, phase) }
	res, err := ensureProjectCheckout(context.Background(), m, proj, opts)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(m.home, ".ton618", "workbench", "skills"))
	if res.path != want || !res.cloned || res.legacy {
		t.Fatalf("checkout = %+v, want a fresh workbench clone at %q", res, want)
	}
	if len(phases) == 0 || phases[0] != protocol.CheckoutPhaseCloning {
		t.Fatalf("phases = %v, want cloning first", phases)
	}
	if _, err := os.Stat(filepath.Join(m.home, "skills")); !os.IsNotExist(err) {
		t.Fatal("nothing may be created at the old $HOME/<name> location")
	}
}

// Migration: a checkout already at the old location ($HOME/<name>) is kept and reported as
// legacy, never re-cloned or moved.
func TestDeviceCheckoutKeepsOldLocation(t *testing.T) {
	remote := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	old := filepath.Join(m.home, "skills")
	runGit(t, m.home, "clone", remote, old)
	marker := filepath.Join(old, "local-work.txt")
	if err := os.WriteFile(marker, []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}
	res, err := ensureProjectCheckout(context.Background(), m, proj, deviceOpts())
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(old)
	if res.path != want || !res.legacy || res.cloned {
		t.Fatalf("checkout = %+v, want the kept legacy checkout %q", res, want)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("legacy checkout lost local work: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.home, ".ton618", "workbench")); !os.IsNotExist(err) {
		t.Fatal("no workbench clone may be made when the old checkout is used")
	}
}

// A recorded path wins; a workbench path held by another repo falls back to <repo>-<id>.
func TestDeviceCheckoutRecordedAndCollision(t *testing.T) {
	remote := newRemoteRepo(t)
	other := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	custom := filepath.Join(m.home, "code", "mine")
	if err := os.MkdirAll(filepath.Dir(custom), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, m.home, "clone", remote, custom)
	proj := protocol.Project{ID: "abcdef12-99", Name: "skills", RepoURL: remote}
	opts := deviceOpts()
	opts.recorded = custom
	res, err := ensureProjectCheckout(context.Background(), m, proj, opts)
	want, _ := filepath.EvalSymlinks(custom)
	if err != nil || res.path != want {
		t.Fatalf("recorded path not used: %+v %v", res, err)
	}

	wb := filepath.Join(m.home, ".ton618", "workbench", "skills")
	if err := os.MkdirAll(filepath.Dir(wb), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, m.home, "clone", other, wb)
	res, err = ensureProjectCheckout(context.Background(), m, protocol.Project{ID: "abcdef12-99", Name: "skills", RepoURL: remote}, deviceOpts())
	if err != nil || filepath.Base(res.path) != "skills-abcdef12" || !strings.Contains(res.path, ".ton618/workbench") {
		t.Fatalf("collision = %+v %v, want workbench/skills-abcdef12", res, err)
	}
}

// memCheckoutStore records checkouts and the thread's checkout status.
type memCheckoutStore struct {
	Store
	mu       sync.Mutex
	paths    map[string]string
	legacy   map[string]bool
	statuses []protocol.ThreadCheckoutStatus
}

func (s *memCheckoutStore) GetProjectCheckoutPath(_ context.Context, projectID, targetID string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.paths[projectID+"/"+targetID]
	if !ok {
		return "", false, errors.New("not found")
	}
	return p, s.legacy[projectID+"/"+targetID], nil
}
func (s *memCheckoutStore) PutProjectCheckoutPath(_ context.Context, projectID, targetID, path string, legacy bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths[projectID+"/"+targetID] = path
	s.legacy[projectID+"/"+targetID] = legacy
	return nil
}
func (s *memCheckoutStore) DeleteProjectCheckout(context.Context, string, string) error { return nil }
func (s *memCheckoutStore) SetThreadCheckoutStatus(_ context.Context, _ string, st *protocol.ThreadCheckoutStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st != nil {
		s.statuses = append(s.statuses, *st)
	}
	return nil
}

// The device path is recorded (legacy flag included), and later lookups use it without cloning.
func TestEnsureProjectCheckoutOnDeviceRecordsPath(t *testing.T) {
	remote := newRemoteRepo(t)
	m := newFakeMachineTarget(t)
	old := filepath.Join(m.home, "skills")
	runGit(t, m.home, "clone", remote, old)
	store := &memCheckoutStore{paths: map[string]string{}, legacy: map[string]bool{}}
	c := NewCoordinator(store, nil, nil, nil, nil)
	cfg := protocol.ExecutionTarget{ID: "laptop", NodeID: "n1", Kind: protocol.TargetKindLocal}
	proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote}
	path, err := c.ensureProjectCheckoutOnTarget(context.Background(), m, cfg, proj)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.paths["p1/laptop"]; got != path || !store.legacy["p1/laptop"] {
		t.Fatalf("recorded = %q legacy=%v, want %q legacy", got, store.legacy["p1/laptop"], path)
	}
	// A fresh coordinator (server restart) finds it through the record, for out-of-band reads.
	c2 := NewCoordinator(store, nil, nil, nil, nil)
	if got := c2.cachedProjectCheckout(cfg, proj); got != path {
		t.Fatalf("cachedProjectCheckout after restart = %q, want %q", got, path)
	}
}

func TestDescribeCheckoutError(t *testing.T) {
	gh := "https://github.com/acme/web.git"
	for _, tc := range []struct {
		name      string
		url       string
		err       error
		onMachine bool
		line, fix string
	}{
		{"auth, not connected", gh, errors.New("fatal: could not read Username for 'https://github.com': terminal prompts disabled"), false,
			"Couldn't clone acme/web: permission denied", protocol.CheckoutFixConnectGitHub},
		{"404 on the person's own computer", gh, errors.New("remote: Repository not found.\nfatal: repository 'https://github.com/acme/web.git/' not found"), false,
			"Couldn't clone acme/web: repository not found", protocol.CheckoutFixConnectGitHub},
		{"no access", gh, fmt.Errorf("clone: %w", &gitAccessError{message: "Bob has to connect GitHub", fix: protocol.CheckoutFixConnectGitHub}), true,
			"Bob has to connect GitHub", protocol.CheckoutFixConnectGitHub},
		{"GitLab over ssh, device", "git@gitlab.com:acme/web.git", errors.New("git@gitlab.com: Permission denied (publickey)."), false,
			"Couldn't clone acme/web: permission denied", protocol.CheckoutFixUseCloud},
		{"network", gh, errors.New("fatal: unable to access 'https://github.com/acme/web.git/': Could not resolve host: github.com"), false,
			"Couldn't clone acme/web: network error", protocol.CheckoutFixRetry},
		{"offline", gh, errors.New("probe checkout: remote daemon disconnected"), false,
			"Couldn't reach acme/web: the device is offline", protocol.CheckoutFixUseCloud},
		{"occupied", gh, &checkoutOccupiedError{"x exists and is not a git repository"}, false,
			"Couldn't check out acme/web: the folder is already in use", protocol.CheckoutFixRetry},
	} {
		line, fix := (&Coordinator{}).describeCheckoutError("acme/web", tc.url, tc.err, tc.onMachine)
		if line != tc.line || fix != tc.fix {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tc.name, line, fix, tc.line, tc.fix)
		}
	}
}

func TestPendingSendsQueueOnlyWhilePreparing(t *testing.T) {
	m := &managedTurn{turnID: "t1"}
	if _, ok := m.queuePending("hi", nil, nil, false, "", nil); ok {
		t.Fatal("a turn that isn't preparing must not queue")
	}
	m.openPending()
	a, ok := m.queuePending("first", nil, nil, false, "", nil)
	b, _ := m.queuePending("second", nil, nil, false, "", nil)
	c, _ := m.queuePending("dropped", nil, nil, false, "", nil)
	if !ok || a == "" || a == b {
		t.Fatalf("queue ids = %q %q", a, b)
	}
	if !m.cancelPending(c) || m.cancelPending("nope") {
		t.Fatal("cancelPending")
	}
	got := m.drainPending()
	if len(got) != 2 || got[0].text != "first" || got[1].text != "second" {
		t.Fatalf("drained = %+v", got)
	}
	if _, ok := m.queuePending("late", nil, nil, false, "", nil); ok || m.preparing() {
		t.Fatal("queue must close once drained")
	}
	in := StartTurnInput{Message: "start"}
	foldPending(context.Background(), nil, "t1", &in, got)
	if in.Message != "start\n\nfirst\n\nsecond" {
		t.Fatalf("folded prompt = %q", in.Message)
	}
}

// TON-127: a workbench destination that is a symlink, or whose parent resolves outside
// ~/.ton618/workbench (e.g. at another member's checkout on a shared device), is never cloned
// into or reused.
func TestDeviceCheckoutRefusesSymlinkedWorkbench(t *testing.T) {
	remote := newRemoteRepo(t)
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, home, outside string)
	}{
		{"destination is a symlink", func(t *testing.T, home, outside string) {
			if err := os.MkdirAll(filepath.Join(home, ".ton618", "workbench"), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{"skills", "skills-p1"} {
				if err := os.Symlink(outside, filepath.Join(home, ".ton618", "workbench", d)); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"workbench root is a symlink", func(t *testing.T, home, outside string) {
			if err := os.MkdirAll(filepath.Join(home, ".ton618"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(home, ".ton618", "workbench")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newFakeMachineTarget(t)
			outside := t.TempDir()
			// Someone else's clone of the same repository sits behind the link.
			runGit(t, outside, "clone", remote, filepath.Join(outside, "skills"))
			tc.setup(t, m.home, outside)
			proj := protocol.Project{ID: "p1", Name: "skills", RepoURL: remote, DefaultBranch: "main"}
			res, err := ensureProjectCheckout(context.Background(), m, proj, deviceOpts())
			if err == nil {
				t.Fatalf("checkout through a symlink succeeded: %+v", res)
			}
			if !strings.Contains(err.Error(), "symbolic link or resolves outside") {
				t.Fatalf("err = %v", err)
			}
			entries, _ := os.ReadDir(outside)
			if len(entries) != 1 {
				t.Fatalf("something was written outside the workbench: %v", entries)
			}
		})
	}
}
