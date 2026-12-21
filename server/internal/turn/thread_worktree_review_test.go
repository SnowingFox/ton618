package turn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-346 review (PR #306): failed adds, flaky listings and cancellation never show a false row
// or run the agent in another checkout.

// listFaultTarget wraps the device target: `git worktree list` fails the next failLists times,
// or blocks until the turn is cancelled while block is set. Everything else runs for real.
type listFaultTarget struct {
	*gatedTarget
	mu        sync.Mutex
	failLists int
	block     bool
	entered   chan struct{}
	lists     int
}

func (f *listFaultTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if strings.Contains(req.Command, "git worktree list") {
		f.mu.Lock()
		f.lists++
		fail, block := f.failLists > 0, f.block
		if fail {
			f.failLists--
		}
		f.mu.Unlock()
		if fail {
			return nil, errors.New("connection reset by peer")
		}
		if block {
			if f.entered != nil {
				close(f.entered)
				f.entered = nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	return f.gatedTarget.ExecOnce(ctx, req)
}

func (f *listFaultTarget) set(fn func(*listFaultTarget)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// workbenchCheckout is where the device thread's project gets cloned.
func (f *listFaultTarget) workbenchCheckout() string {
	p, _ := filepath.EvalSymlinks(filepath.Join(f.home, ".ton618", "workbench", "web"))
	return p
}

func setupFaultyDeviceThread(t *testing.T) (*checkoutTestStore, *listFaultTarget, *promptRunner, *Coordinator) {
	t.Helper()
	remote := newRemoteRepo(t)
	var lf *listFaultTarget
	store, gt, run, c := setupDeviceThreadWith(t, remote, func(g *gatedTarget) target.ExecutionTarget {
		lf = &listFaultTarget{gatedTarget: g}
		return lf
	})
	close(gt.gate)
	return store, lf, run, c
}

func setThreadBranch(store *checkoutTestStore, branch string) {
	store.mu.Lock()
	defer store.mu.Unlock()
	thr := store.threads["thr"]
	thr.Branch = branch
	store.threads["thr"] = thr
}

func promptCount(run *promptRunner) int {
	run.mu.Lock()
	defer run.mu.Unlock()
	return len(run.prompts)
}

// latestTurn is the thread's newest turn (the test store lists turns in map order).
func latestTurn(store *checkoutTestStore) protocol.TurnRecord {
	turns, _ := store.ListTurns(context.Background(), "thr")
	var last protocol.TurnRecord
	for _, tr := range turns {
		if tr.TurnIndex >= last.TurnIndex {
			last = tr
		}
	}
	return last
}

func stepByID(st *protocol.ThreadCheckoutStatus, id string) *protocol.CheckoutStep {
	if st == nil {
		return nil
	}
	for i := range st.Steps {
		if st.Steps[i].ID == id {
			return &st.Steps[i]
		}
	}
	return nil
}

// noRunningSteps fails when the stored status still claims setup work in progress.
func noRunningSteps(t *testing.T, st *protocol.ThreadCheckoutStatus, when string) {
	t.Helper()
	if st == nil {
		return
	}
	if st.Phase == protocol.CheckoutPhaseCloning || st.Phase == protocol.CheckoutPhasePreparing {
		t.Fatalf("%s: status left %q: %+v", when, st.Phase, st)
	}
	for _, s := range st.Steps {
		if s.Status == protocol.CheckoutStepRunning || s.Status == protocol.CheckoutStepPending {
			t.Fatalf("%s: step %q left %q", when, s.ID, s.Status)
		}
	}
}

// M1: the thread asks for topic/probe, but a branch named topic exists, so git can't create it.
// The turn fails with the reason and Retry, the worktree step is the failed row, and the agent
// never runs on the main checkout's branch, on this turn or the next.
func TestFailedWorktreeAddFailsTheTurnInsteadOfRunningOnMain(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	runTurnAndWait(t, c, "clone it") // no branch: clones the project
	runGit(t, lf.workbenchCheckout(), "branch", "topic")
	setThreadBranch(store, "topic/probe")
	ran := promptCount(run)

	for i := 0; i < 2; i++ {
		runTurnAndWait(t, c, "work on the probe")
		if n := promptCount(run); n != ran {
			t.Fatalf("attempt %d: the agent ran (prompts %d -> %d) without its branch", i+1, ran, n)
		}
		last := latestTurn(store)
		if last.Status != protocol.TurnStatusFailed || last.ErrorCode != ErrorCodeCheckoutFailed {
			t.Fatalf("attempt %d: turn = %s/%s, want failed/%s", i+1, last.Status, last.ErrorCode, ErrorCodeCheckoutFailed)
		}
		got, _ := store.GetThread(context.Background(), "thr")
		st := got.CheckoutStatus
		if st == nil || st.Phase != protocol.CheckoutPhaseError || st.Fix != protocol.CheckoutFixRetry {
			t.Fatalf("attempt %d: status = %+v, want error with Retry", i+1, st)
		}
		if !strings.Contains(st.Error, "topic/probe") || !strings.Contains(st.Error, "a branch named topic already exists") {
			t.Fatalf("attempt %d: error line = %q", i+1, st.Error)
		}
		if wt := stepByID(st, "worktree"); wt == nil || wt.Status != protocol.CheckoutStepError {
			t.Fatalf("attempt %d: steps = %+v, want the worktree step failed", i+1, st.Steps)
		}
		if stepByID(st, "clone") != nil {
			t.Fatalf("attempt %d: a clone row was invented for a worktree failure: %+v", i+1, st.Steps)
		}
		if got.WorktreePath != "" {
			t.Fatalf("attempt %d: worktree recorded %q", i+1, got.WorktreePath)
		}
	}
}

// M1, the other entry point: PrepareThreadCheckout reports the same failure and records nothing.
func TestPrepareThreadCheckoutReportsFailedWorktreeAdd(t *testing.T) {
	store, lf, _, c := setupFaultyDeviceThread(t)
	runTurnAndWait(t, c, "clone it")
	runGit(t, lf.workbenchCheckout(), "branch", "topic")
	setThreadBranch(store, "topic/probe")

	c.PrepareThreadCheckout(context.Background(), "thr")
	got, _ := store.GetThread(context.Background(), "thr")
	st := got.CheckoutStatus
	if st == nil || st.Phase != protocol.CheckoutPhaseError || !strings.Contains(st.Error, "a branch named topic already exists") {
		t.Fatalf("status = %+v, want the add failure", st)
	}
	if wt := stepByID(st, "worktree"); wt == nil || wt.Status != protocol.CheckoutStepError {
		t.Fatalf("steps = %+v, want the worktree step failed", st.Steps)
	}
	if got.WorktreePath != "" {
		t.Fatalf("worktree recorded %q", got.WorktreePath)
	}
}

// L1: one failed `git worktree list` is retried; the main checkout's branch still shows no
// worktree row and runs in the main checkout.
func TestTransientWorktreeListFailureIsRetried(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	setThreadBranch(store, "main")
	lf.set(func(f *listFaultTarget) { f.failLists = 1 })

	runTurnAndWait(t, c, "hi")
	if checkout := lf.workbenchCheckout(); lastCwd(run) != checkout {
		t.Fatalf("cwd = %q, want the main checkout %q", lastCwd(run), checkout)
	}
	if n := store.worktreeSteps(); n != 0 {
		t.Fatalf("a flaky listing produced %d worktree row(s): %+v", n, store.statuses)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	if got.CheckoutStatus == nil || got.CheckoutStatus.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("status = %+v, want ready", got.CheckoutStatus)
	}
}

// L1: a listing that keeps failing is reported, never guessed: the turn fails and the agent
// doesn't run.
func TestPersistentWorktreeListFailureIsReported(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	setThreadBranch(store, "main")
	lf.set(func(f *listFaultTarget) { f.failLists = 2 })

	runTurnAndWait(t, c, "hi")
	if n := promptCount(run); n != 0 {
		t.Fatalf("the agent ran %d time(s) with its checkout unknown", n)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	st := got.CheckoutStatus
	if st == nil || st.Phase != protocol.CheckoutPhaseError || !strings.Contains(st.Error, "Couldn't check out main") {
		t.Fatalf("status = %+v, want the listing failure reported", st)
	}
	for _, s := range st.Steps {
		if s.ID == "worktree" && s.Status == protocol.CheckoutStepCompleted {
			t.Fatalf("a completed worktree row after a failed listing: %+v", st.Steps)
		}
	}
}

// L2: CancelTurn while the listing runs leaves no running step behind, and the next turn is clean.
func TestCancelDuringWorktreeListLeavesNoRunningStep(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	setThreadBranch(store, "main")
	entered := make(chan struct{})
	lf.set(func(f *listFaultTarget) { f.block, f.entered = true, entered })
	ctx := context.Background()

	if _, err := c.StartTurn(ctx, "thr", StartTurnInput{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("the worktree listing never started")
	}
	if err := c.CancelTurn(ctx, "thr"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := c.WaitThreadIdle(ctx, "thr"); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetThread(ctx, "thr")
	noRunningSteps(t, got.CheckoutStatus, "after cancel")
	if n := store.worktreeSteps(); n != 0 {
		t.Fatalf("cancel left worktree row(s): %+v", store.statuses)
	}

	lf.set(func(f *listFaultTarget) { f.block = false })
	runTurnAndWait(t, c, "again")
	if n := promptCount(run); n != 1 {
		t.Fatalf("prompts = %d, want the second turn to run", n)
	}
	got, _ = store.GetThread(ctx, "thr")
	noRunningSteps(t, got.CheckoutStatus, "next turn")
}

func TestDescribeWorktreeError(t *testing.T) {
	refErr := &target.GitError{Op: "worktree add", ExitCode: 255, Stderr: "Preparing worktree (new branch 'topic/probe')\nfatal: cannot lock ref 'refs/heads/topic/probe': 'refs/heads/topic' exists; cannot create 'refs/heads/topic/probe'"}
	inUse := &target.GitError{Op: "worktree add", ExitCode: 128, Stderr: "fatal: 'feat/p' is already used by worktree at '/Users/alice/.ton618/worktrees/web/feat-p'"}
	cases := []struct {
		branch string
		err    error
		want   string
	}{
		{"topic/probe", refErr, "Couldn't check out topic/probe: a branch named topic already exists"},
		{"feat/p", inUse, "Couldn't check out feat/p: it is already checked out at ~/.ton618/worktrees/web/feat-p"},
		{"main", errWorktreeListFailed, "Couldn't check out main: couldn't list the repository's worktrees"},
	}
	for _, tc := range cases {
		if got := describeWorktreeError(tc.branch, tc.err); got != tc.want {
			t.Fatalf("describeWorktreeError(%q) = %q, want %q", tc.branch, got, tc.want)
		}
	}
}

// L3: a branch already checked out in a linked worktree (no path recorded on the thread) is
// reused on a fetch with no worktree row at all, pending or completed.
func TestFetchOfCheckoutWithLinkedBranchPreviewsNothing(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	runTurnAndWait(t, c, "clone it")
	existing := filepath.Join(t.TempDir(), "feat-y")
	runGit(t, lf.workbenchCheckout(), "worktree", "add", "-b", "feat/y", existing)
	existing, _ = filepath.EvalSymlinks(existing)
	setThreadBranch(store, "feat/y")
	// A new connection to the device: the next turn fetches the checkout again.
	c.checkouts = projectCheckouts{}
	before := store.statusCount()

	runTurnAndWait(t, c, "work on y")
	if cwd := lastCwd(run); cwd != existing {
		t.Fatalf("cwd = %q, want the linked worktree %q", cwd, existing)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.statuses) == before {
		t.Fatal("the fetch reported nothing; the test needs the fetch path")
	}
	for _, st := range store.statuses[before:] {
		if stepByID(&st, "worktree") != nil {
			t.Fatalf("worktree row on a fetch that reused a checkout: %+v", st.Steps)
		}
	}
}

// --- review v2 ---

// M2: git exits 128 on a broken repository config too. A pinned feat/x must fail the turn with
// the reason, not run on the main checkout as if the folder were not a repository.
func TestBrokenRepoConfigFailsPinnedTurn(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	runTurnAndWait(t, c, "clone it")
	ran := promptCount(run)
	appendToFile(t, filepath.Join(lf.workbenchCheckout(), ".git", "config"), "[broken\n")
	setThreadBranch(store, "feat/x")

	runTurnAndWait(t, c, "work on x")
	if n := promptCount(run); n != ran {
		t.Fatalf("the agent ran on a repository whose worktrees couldn't be read (prompts %d -> %d)", ran, n)
	}
	last := latestTurn(store)
	if last.Status != protocol.TurnStatusFailed || last.ErrorCode != ErrorCodeCheckoutFailed {
		t.Fatalf("turn = %s/%s, want failed/%s", last.Status, last.ErrorCode, ErrorCodeCheckoutFailed)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	st := got.CheckoutStatus
	if st == nil || st.Phase != protocol.CheckoutPhaseError || st.Fix != protocol.CheckoutFixRetry || !strings.Contains(st.Error, "Couldn't check out feat/x") {
		t.Fatalf("status = %+v, want the listing failure with Retry", st)
	}
	if lf.listCount() < 2 {
		t.Fatalf("lists = %d, want the failed listing retried once", lf.listCount())
	}
}

// L4: Retry after a failed listing finds the main checkout ready with no work to do. The old
// error and its Retry must not stay on the thread.
func TestRetryThatReusesMainClearsTheFailure(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	setThreadBranch(store, "main")
	runTurnAndWait(t, c, "clone it")
	lf.set(func(f *listFaultTarget) { f.failLists = 2 })
	runTurnAndWait(t, c, "hi")
	if got, _ := store.GetThread(context.Background(), "thr"); got.CheckoutStatus == nil || got.CheckoutStatus.Phase != protocol.CheckoutPhaseError {
		t.Fatalf("status before retry = %+v, want the failure", got.CheckoutStatus)
	}
	ran := promptCount(run)

	if _, err := c.RetryCheckout(context.Background(), "thr", StartTurnInput{}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if err := c.WaitThreadIdle(context.Background(), "thr"); err != nil {
		t.Fatal(err)
	}
	if n := promptCount(run); n != ran+1 {
		t.Fatalf("prompts = %d, want the retried turn to run", n)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	if st := got.CheckoutStatus; st != nil && st.Phase == protocol.CheckoutPhaseError {
		t.Fatalf("the old failure stayed after a successful retry: %+v", st)
	}
}

// L4: the branch was repaired outside (a linked worktree made by hand) before Retry. Retry
// adopts it and records it; the old error goes away without inventing a Created row.
func TestRetryThatAdoptsARepairedCheckoutClearsTheFailure(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	runTurnAndWait(t, c, "clone it")
	checkout := lf.workbenchCheckout()
	runGit(t, checkout, "branch", "topic")
	setThreadBranch(store, "topic/probe")
	runTurnAndWait(t, c, "work on the probe")
	if got, _ := store.GetThread(context.Background(), "thr"); got.CheckoutStatus == nil || got.CheckoutStatus.Phase != protocol.CheckoutPhaseError {
		t.Fatalf("status before repair = %+v, want the failure", got.CheckoutStatus)
	}

	runGit(t, checkout, "branch", "-m", "topic", "topic-old")
	repaired := filepath.Join(t.TempDir(), "probe")
	runGit(t, checkout, "worktree", "add", "-b", "topic/probe", repaired)
	repaired, _ = filepath.EvalSymlinks(repaired)
	if _, err := c.RetryCheckout(context.Background(), "thr", StartTurnInput{}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if err := c.WaitThreadIdle(context.Background(), "thr"); err != nil {
		t.Fatal(err)
	}
	if cwd := lastCwd(run); cwd != repaired {
		t.Fatalf("cwd = %q, want the repaired worktree %q", cwd, repaired)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	if got.WorktreePath != repaired {
		t.Fatalf("recorded worktree = %q, want %q", got.WorktreePath, repaired)
	}
	if st := got.CheckoutStatus; st != nil {
		if st.Phase == protocol.CheckoutPhaseError {
			t.Fatalf("the old failure stayed after a successful retry: %+v", st)
		}
		if wt := stepByID(st, "worktree"); wt != nil && wt.Status == protocol.CheckoutStepCompleted {
			t.Fatalf("a Created worktree row for a worktree made outside: %+v", st.Steps)
		}
	}
}

// L4, the other entry point: PrepareThreadCheckout (Retry with no failed turn) that finds the
// checkout ready clears the failure too.
func TestPrepareThatFindsCheckoutReadyClearsTheFailure(t *testing.T) {
	store, lf, _, c := setupFaultyDeviceThread(t)
	setThreadBranch(store, "main")
	runTurnAndWait(t, c, "clone it")
	lf.set(func(f *listFaultTarget) { f.failLists = 2 })
	c.PrepareThreadCheckout(context.Background(), "thr")
	if got, _ := store.GetThread(context.Background(), "thr"); got.CheckoutStatus == nil || got.CheckoutStatus.Phase != protocol.CheckoutPhaseError {
		t.Fatalf("status before = %+v, want the failure", got.CheckoutStatus)
	}
	c.PrepareThreadCheckout(context.Background(), "thr")
	if got, _ := store.GetThread(context.Background(), "thr"); got.CheckoutStatus != nil && got.CheckoutStatus.Phase == protocol.CheckoutPhaseError {
		t.Fatalf("the old failure stayed after a prepare that found the checkout ready: %+v", got.CheckoutStatus)
	}
}

// A newer failure is never cleared by an older success: clearing only applies to the failure
// this thread still shows, and only when no other setup is reporting.
func TestReadyWithoutWorkKeepsAFreshFailureOfAnotherReporter(t *testing.T) {
	store := newCheckoutTestStore()
	thread := protocol.Thread{ID: "thr-x", ProjectID: "p1", TargetID: "t1", Branch: "main"}
	store.threads[thread.ID] = thread
	c := NewCoordinator(store, nil, nil, nil, nil)
	proj := protocol.Project{ID: "p1", Name: "web", DefaultBranch: "main"}
	tgt := protocol.ExecutionTarget{ID: "t1"}
	quiet := c.newCheckoutReporter(thread, proj, tgt) // took its snapshot before the failure
	other := c.newCheckoutReporter(thread, proj, tgt)
	other.progress(protocol.CheckoutPhasePreparing, "Fetching", nil)
	other.fail("Couldn't clone web: network error", protocol.CheckoutFixRetry)
	quiet.ready("/repo")
	if st := store.threads[thread.ID].CheckoutStatus; st == nil || st.Phase != protocol.CheckoutPhaseError {
		t.Fatalf("a quiet ready cleared another reporter's newer failure: %+v", st)
	}
}

func appendToFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func (f *listFaultTarget) listCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lists
}

// --- review v3 ---

// M2: the project's checkout is damaged (HEAD missing): git says "not a git repository". A
// pinned feat/x must fail with Retry, not run in that folder as if it were plain.
func TestDamagedCheckoutFailsPinnedTurn(t *testing.T) {
	store, lf, run, c := setupFaultyDeviceThread(t)
	runTurnAndWait(t, c, "clone it")
	ran := promptCount(run)
	if err := os.Remove(filepath.Join(lf.workbenchCheckout(), ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	setThreadBranch(store, "feat/x")

	runTurnAndWait(t, c, "work on x")
	if n := promptCount(run); n != ran {
		t.Fatalf("the agent ran in a damaged checkout (prompts %d -> %d, cwd %q)", ran, n, lastCwd(run))
	}
	last := latestTurn(store)
	if last.Status != protocol.TurnStatusFailed || last.ErrorCode != ErrorCodeCheckoutFailed {
		t.Fatalf("turn = %s/%s, want failed/%s", last.Status, last.ErrorCode, ErrorCodeCheckoutFailed)
	}
	got, _ := store.GetThread(context.Background(), "thr")
	if st := got.CheckoutStatus; st == nil || st.Phase != protocol.CheckoutPhaseError || st.Fix != protocol.CheckoutFixRetry {
		t.Fatalf("status = %+v, want an error with Retry", st)
	}
}

// L4: the clear is conditional and reported. A store that refuses the write (or finds a newer
// status) leaves the thread as it is and broadcasts nothing.
func TestStaleFailureClearBroadcastsOnlyWhenARowChanged(t *testing.T) {
	failA := &protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseError, Error: "A", UpdatedAt: "t1"}
	for _, tc := range []struct {
		name      string
		clearErr  error
		stored    *protocol.ThreadCheckoutStatus
		wantClear bool
	}{
		{"same failure", nil, failA, true},
		{"newer failure", nil, &protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseError, Error: "B", UpdatedAt: "t2"}, false},
		{"write fails", errors.New("connection refused"), failA, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &clearingStore{checkoutTestStore: newCheckoutTestStore(), clearErr: tc.clearErr}
			thread := protocol.Thread{ID: "thr-c", ProjectID: "p1", TargetID: "t1", Branch: "main", CheckoutStatus: failA}
			stored := thread
			stored.CheckoutStatus = tc.stored
			store.threads[thread.ID] = stored
			bc := &countingBroadcaster{}
			c := NewCoordinator(store, nil, nil, bc, nil)
			c.newCheckoutReporter(thread, protocol.Project{ID: "p1", DefaultBranch: "main"}, protocol.ExecutionTarget{ID: "t1"}).ready("/repo")
			got := store.threads[thread.ID].CheckoutStatus
			if tc.wantClear != (got == nil) {
				t.Fatalf("stored after ready = %+v, want cleared=%v", got, tc.wantClear)
			}
			if n := bc.clears(); (n == 1) != tc.wantClear || n > 1 {
				t.Fatalf("clear broadcasts = %d, want %v", n, tc.wantClear)
			}
			if store.unconditional {
				t.Fatal("the clear used the unconditional SetThreadCheckoutStatus")
			}
		})
	}
}

// clearingStore is the test store with a clear that can fail, recording any unconditional clear.
type clearingStore struct {
	*checkoutTestStore
	clearErr      error
	unconditional bool
}

func (s *clearingStore) ClearThreadCheckoutFailure(ctx context.Context, threadID string, expected protocol.ThreadCheckoutStatus) (bool, error) {
	if s.clearErr != nil {
		return false, s.clearErr
	}
	return s.checkoutTestStore.ClearThreadCheckoutFailure(ctx, threadID, expected)
}

func (s *clearingStore) SetThreadCheckoutStatus(ctx context.Context, id string, st *protocol.ThreadCheckoutStatus) error {
	if st == nil {
		s.unconditional = true
	}
	return s.checkoutTestStore.SetThreadCheckoutStatus(ctx, id, st)
}

type countingBroadcaster struct {
	mu sync.Mutex
	ev []protocol.WorkspaceEvent
}

func (b *countingBroadcaster) BroadcastThreadEvent(protocol.ThreadEventRecord) {}
func (b *countingBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	b.mu.Lock()
	b.ev = append(b.ev, ev)
	b.mu.Unlock()
}
func (b *countingBroadcaster) clears() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, ev := range b.ev {
		if ev.Type == "thread.checkout" && ev.Checkout == nil {
			n++
		}
	}
	return n
}
