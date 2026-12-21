package turn

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-346: the Setup environment block lists Create worktree only when a worktree is created.

// worktreeSteps counts the worktree steps across every status the thread stored.
func (s *checkoutTestStore) worktreeSteps() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, st := range s.statuses {
		for _, step := range st.Steps {
			if step.ID == "worktree" {
				n++
			}
		}
	}
	return n
}

func (s *checkoutTestStore) statusCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.statuses)
}

func runTurnAndWait(t *testing.T, c *Coordinator, msg string) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.StartTurn(ctx, "thr", StartTurnInput{Message: msg}); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(ctx, "thr"); err != nil {
		t.Fatal(err)
	}
}

func lastCwd(run *promptRunner) string {
	run.mu.Lock()
	defer run.mu.Unlock()
	if len(run.cwds) == 0 {
		return ""
	}
	return run.cwds[len(run.cwds)-1]
}

// A thread on the branch the checkout itself is on (the owner's device thread on main): turn 1
// clones with no worktree step, preview or real; turn 2 reports nothing at all.
func TestThreadOnMainCheckoutBranchNeverShowsWorktreeStep(t *testing.T) {
	remote := newRemoteRepo(t)
	store, gt, run, c := setupDeviceThread(t, remote)
	close(gt.gate)
	thr := store.threads["thr"]
	thr.Branch = "main"
	store.threads["thr"] = thr

	runTurnAndWait(t, c, "hi")
	checkout, _ := filepath.EvalSymlinks(filepath.Join(gt.home, ".ton618", "workbench", "web"))
	if got := lastCwd(run); got != checkout {
		t.Fatalf("turn 1 cwd = %q, want the main checkout %q", got, checkout)
	}
	if n := store.worktreeSteps(); n != 0 {
		t.Fatalf("turn 1 listed %d worktree step(s) for the main checkout's branch: %+v", n, store.statuses)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	if got.WorktreePath != "" {
		t.Fatalf("main checkout stored as a worktree: %q", got.WorktreePath)
	}
	if got.CheckoutStatus == nil || got.CheckoutStatus.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("turn 1 status = %+v, want ready (the clone was real work)", got.CheckoutStatus)
	}

	before := store.statusCount()
	runTurnAndWait(t, c, "fine")
	if got := lastCwd(run); got != checkout {
		t.Fatalf("turn 2 cwd = %q, want the main checkout %q", got, checkout)
	}
	if n := store.statusCount(); n != before {
		t.Fatalf("turn 2 reported setup although the environment was ready: %+v", store.statuses[before:])
	}
}

// A branch that needs its own worktree: turn 1 shows the step once (pending while cloning, then
// created) and stores the path; turn 2 runs there with no setup at all.
func TestThreadWorktreeStepOnceThenNever(t *testing.T) {
	remote := newRemoteRepo(t)
	store, gt, run, c := setupDeviceThread(t, remote)
	close(gt.gate)
	thr := store.threads["thr"]
	thr.Branch = "feat/x"
	store.threads["thr"] = thr

	runTurnAndWait(t, c, "hi")
	got, _ := store.GetThread(context.Background(), "thr")
	if got.WorktreePath == "" {
		t.Fatal("worktree path not stored after turn 1")
	}
	if cwd := lastCwd(run); cwd != got.WorktreePath {
		t.Fatalf("turn 1 cwd = %q, want the new worktree %q", cwd, got.WorktreePath)
	}
	final := got.CheckoutStatus
	if final == nil || final.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("turn 1 status = %+v", final)
	}
	wt := 0
	for _, s := range final.Steps {
		if s.ID == "worktree" {
			wt++
			if s.Status != protocol.CheckoutStepCompleted || s.Detail != "feat/x" {
				t.Fatalf("worktree step = %+v, want completed feat/x", s)
			}
		}
	}
	if wt != 1 {
		t.Fatalf("turn 1 steps = %+v, want exactly one worktree step", final.Steps)
	}

	before := store.statusCount()
	runTurnAndWait(t, c, "again")
	if cwd := lastCwd(run); cwd != got.WorktreePath {
		t.Fatalf("turn 2 cwd = %q, want the stored worktree %q", cwd, got.WorktreePath)
	}
	if n := store.statusCount(); n != before {
		t.Fatalf("turn 2 reported setup again: %+v", store.statuses[before:])
	}
}

// A linked worktree already on the branch (made outside ton618, or by an older build that lost
// the path) is reused and recorded without claiming it was created.
func TestThreadReusesExistingWorktreeWithoutStep(t *testing.T) {
	remote := newRemoteRepo(t)
	store, gt, run, c := setupDeviceThread(t, remote)
	close(gt.gate)

	runTurnAndWait(t, c, "clone it") // no branch: clones the project only
	checkout, _ := filepath.EvalSymlinks(filepath.Join(gt.home, ".ton618", "workbench", "web"))
	existing := filepath.Join(t.TempDir(), "feat-y")
	runGit(t, checkout, "worktree", "add", "-b", "feat/y", existing)
	existing, _ = filepath.EvalSymlinks(existing)

	thr, _ := store.GetThread(context.Background(), "thr")
	thr.Branch = "feat/y"
	store.threads["thr"] = thr
	before := store.statusCount()
	runTurnAndWait(t, c, "work on y")
	if cwd := lastCwd(run); cwd != existing {
		t.Fatalf("cwd = %q, want the existing worktree %q", cwd, existing)
	}
	if got, _ := store.GetThread(context.Background(), "thr"); got.WorktreePath != existing {
		t.Fatalf("stored worktree = %q, want %q", got.WorktreePath, existing)
	}
	if n := store.statusCount(); n != before {
		t.Fatalf("reusing a worktree reported setup: %+v", store.statuses[before:])
	}
}

// PrepareThreadCheckout (a new thread before its first message) follows the same rule.
func TestPrepareThreadCheckoutSkipsMainCheckoutWorktreeStep(t *testing.T) {
	remote := newRemoteRepo(t)
	store, gt, _, c := setupDeviceThread(t, remote)
	close(gt.gate)
	thr := store.threads["thr"]
	thr.Branch = "main"
	store.threads["thr"] = thr

	c.PrepareThreadCheckout(context.Background(), "thr")
	got, _ := store.GetThread(context.Background(), "thr")
	if got.CheckoutStatus == nil || got.CheckoutStatus.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("prepare status = %+v, want ready", got.CheckoutStatus)
	}
	if n := store.worktreeSteps(); n != 0 {
		t.Fatalf("prepare listed a worktree step for the main checkout's branch: %+v", store.statuses)
	}
	if got.WorktreePath != "" {
		t.Fatalf("main checkout stored as a worktree: %q", got.WorktreePath)
	}

	// A later prepare with the clone cached does nothing visible.
	before := store.statusCount()
	c.PrepareThreadCheckout(context.Background(), "thr")
	if n := store.statusCount(); n != before {
		t.Fatalf("second prepare reported setup: %+v", store.statuses[before:])
	}
}

// The reporter previews a pending worktree step only while a fresh clone runs, for a branch that
// will get one.
func TestCheckoutReporterPreviewsWorktreeOnlyWhenOneWillBeCreated(t *testing.T) {
	proj := protocol.Project{ID: "p1", Name: "web", RepoURL: "https://github.com/acme/web.git", DefaultBranch: "main"}
	tgt := protocol.ExecutionTarget{ID: "t1", Name: "MacBook"}
	cases := []struct {
		name   string
		thread protocol.Thread
		want   bool
	}{
		{"default branch", protocol.Thread{ID: "a", Branch: "main"}, false},
		{"no branch", protocol.Thread{ID: "b"}, false},
		{"worktree stored", protocol.Thread{ID: "c", Branch: "feat/x", WorktreePath: "/wt/feat-x"}, false},
		{"feature branch", protocol.Thread{ID: "d", Branch: "feat/x"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newCheckoutTestStore()
			store.threads[tc.thread.ID] = tc.thread
			c := NewCoordinator(store, nil, harness.NewRegistry(nil), nil, nil)
			rep := c.newCheckoutReporter(tc.thread, proj, tgt)
			rep.progress(protocol.CheckoutPhaseCloning, "Receiving objects", nil)
			st := store.threads[tc.thread.ID].CheckoutStatus
			if st == nil {
				t.Fatal("no status")
			}
			if got := hasCheckoutStep(st.Steps, "worktree"); got != tc.want {
				t.Fatalf("worktree preview = %v, want %v (steps %+v)", got, tc.want, st.Steps)
			}
			// A fetch of an existing checkout never previews: it may already have the branch.
			fetchOnly := newCheckoutTestStore()
			fetchOnly.threads[tc.thread.ID] = tc.thread
			rep2 := NewCoordinator(fetchOnly, nil, harness.NewRegistry(nil), nil, nil).newCheckoutReporter(tc.thread, proj, tgt)
			rep2.progress(protocol.CheckoutPhasePreparing, "Fetching", nil)
			if st := fetchOnly.threads[tc.thread.ID].CheckoutStatus; st == nil || hasCheckoutStep(st.Steps, "worktree") {
				t.Fatalf("worktree preview while fetching: %+v", st)
			}
		})
	}
}

// The owner's case: a device thread on the project's own target (its folder is the checkout) on
// the branch that folder has checked out. No turn reports any setup: nothing is cloned, fetched
// or created.
func TestOwnDeviceThreadOnCheckedOutBranchReportsNoSetup(t *testing.T) {
	requireGit(t)
	store, gt, run, c := setupDeviceThread(t, "")
	close(gt.gate)
	repo := filepath.Join(t.TempDir(), "ton618")
	runGit(t, filepath.Dir(repo), "init", "--initial-branch=main", repo)
	runGit(t, repo, "commit", "--allow-empty", "-m", "init")
	repo, _ = filepath.EvalSymlinks(repo)
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "ton618", TargetID: "laptop", Cwd: repo, DefaultBranch: "main"}
	thr := store.threads["thr"]
	thr.Branch, thr.Cwd = "main", repo
	store.threads["thr"] = thr

	for i, msg := range []string{"hi", "fine"} {
		runTurnAndWait(t, c, msg)
		if cwd := lastCwd(run); cwd != repo {
			t.Fatalf("turn %d cwd = %q, want the project folder %q", i+1, cwd, repo)
		}
	}
	if n := store.statusCount(); n != 0 {
		t.Fatalf("a ready checkout reported setup: %+v", store.statuses)
	}
	if got, _ := store.GetThread(context.Background(), "thr"); got.WorktreePath != "" || got.CheckoutStatus != nil {
		t.Fatalf("thread = worktree %q status %+v, want neither", got.WorktreePath, got.CheckoutStatus)
	}
}
