package turn

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// gatedTarget is a device target whose ExecStream (the clone) waits on gate, so a test can
// send a message while the repository is still cloning.
type gatedTarget struct {
	*fakeMachineTarget
	gate    chan struct{}
	entered chan struct{}
	once    sync.Once
}

func (g *gatedTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	cmd := exec.Command("sh", "-c", req.Command)
	cmd.Dir = g.home
	cmd.Env = []string{"HOME=" + g.home, "PATH=" + g.path, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	return target.StartStreamingCmdForTest(ctx, cmd)
}

type checkoutTestStore struct {
	mu       sync.Mutex
	threads  map[string]protocol.Thread
	turns    map[string]protocol.TurnRecord
	events   []protocol.ThreadEventRecord
	targets  map[string]protocol.ExecutionTarget
	projects map[string]protocol.Project
	statuses []protocol.ThreadCheckoutStatus
	paths    map[string]string
	folders  []db.ProjectFolderRow // the project's folders (TON-194), when a test sets them
	origins  map[string]protocol.SessionOrigin
}

func (s *checkoutTestStore) GetThreadSessionOrigin(_ context.Context, id string) (*protocol.SessionOrigin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.origins[id]; ok {
		return &o, nil
	}
	return nil, nil
}
func (s *checkoutTestStore) PutThreadSessionOrigin(_ context.Context, id string, o protocol.SessionOrigin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.origins[id] = o
	return nil
}

func newCheckoutTestStore() *checkoutTestStore {
	return &checkoutTestStore{
		threads: map[string]protocol.Thread{}, turns: map[string]protocol.TurnRecord{},
		targets: map[string]protocol.ExecutionTarget{}, projects: map[string]protocol.Project{},
		paths: map[string]string{}, origins: map[string]protocol.SessionOrigin{},
	}
}

func (s *checkoutTestStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.threads[id]
	if !ok {
		return t, db.ErrNotFound
	}
	return t, nil
}
func (s *checkoutTestStore) UpdateThread(_ context.Context, t protocol.Thread) (protocol.Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.threads[t.ID] = t
	return t, nil
}
func (s *checkoutTestStore) UpdateThreadSessionID(context.Context, string, string, bool) error {
	return nil
}
func (s *checkoutTestStore) UpdateThreadTitleAuto(_ context.Context, id, _ string) (protocol.Thread, bool, error) {
	t, err := s.GetThread(context.Background(), id)
	return t, false, err
}
func (s *checkoutTestStore) UpdateThreadStatus(_ context.Context, id string, st protocol.ThreadStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[id]
	t.Status = st
	s.threads[id] = t
	return nil
}
func (s *checkoutTestStore) StartThreadTurn(_ context.Context, tr protocol.TurnRecord, _ []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[tr.ThreadID]
	if settings != nil {
		t = *settings
	}
	t.Status = protocol.ThreadStatusRunning
	s.threads[tr.ThreadID] = t
	delete(s.turns, tr.Replaces)
	max := 0
	for _, e := range s.turns {
		if e.ThreadID == tr.ThreadID && e.TurnIndex > max {
			max = e.TurnIndex
		}
	}
	tr.TurnIndex = max + 1
	s.turns[tr.ID] = tr
	return tr, nil
}
func (s *checkoutTestStore) GetTurn(_ context.Context, id string) (protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr, ok := s.turns[id]
	if !ok {
		return tr, ErrTurnNotFound
	}
	return tr, nil
}
func (s *checkoutTestStore) ListTurns(_ context.Context, threadID string) ([]protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []protocol.TurnRecord
	for _, tr := range s.turns {
		if tr.ThreadID == threadID {
			out = append(out, tr)
		}
	}
	return out, nil
}
func (s *checkoutTestStore) DeleteTurnsFrom(_ context.Context, threadID string, from int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, tr := range s.turns {
		if tr.ThreadID == threadID && tr.TurnIndex >= from {
			delete(s.turns, id)
		}
	}
	return nil
}
func (s *checkoutTestStore) RewindTurnsFrom(ctx context.Context, threadID string, from int, _, _ *string) ([]string, error) {
	return nil, s.DeleteTurnsFrom(ctx, threadID, from)
}
func (s *checkoutTestStore) UpdateTurnStatus(_ context.Context, id string, st protocol.TurnStatus, code, msg string, _ *int64) (protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := s.turns[id]
	tr.Status, tr.ErrorCode, tr.ErrorMessage = st, code, msg
	s.turns[id] = tr
	return tr, nil
}
func (s *checkoutTestStore) UpdateTurnHarnessIDs(context.Context, string, string, string) error {
	return nil
}
func (s *checkoutTestStore) AppendEvent(_ context.Context, threadID, turnID, typ string, payload any) (protocol.ThreadEventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev, _ := payload.(protocol.StreamEvent)
	rec := protocol.ThreadEventRecord{ThreadID: threadID, TurnID: turnID, Seq: int64(len(s.events) + 1), Type: typ, Event: ev}
	s.events = append(s.events, rec)
	return rec, nil
}
func (s *checkoutTestStore) ListEventsAfterSeq(context.Context, string, int64, int) ([]protocol.ThreadEventRecord, error) {
	return nil, nil
}
func (s *checkoutTestStore) UpsertBlock(_ context.Context, b protocol.ChatBlock) (protocol.ChatBlock, error) {
	return b, nil
}
func (s *checkoutTestStore) StoreTurnBlocks(context.Context, string, []protocol.ChatBlock, int64, bool) error {
	return nil
}
func (s *checkoutTestStore) StoreUnstoredEvents(context.Context, string) error { return nil }
func (s *checkoutTestStore) ListBlocks(context.Context, string) ([]protocol.ChatBlock, error) {
	return nil, nil
}
func (s *checkoutTestStore) InsertTurnUsage(_ context.Context, u protocol.TurnUsage) (protocol.TurnUsage, error) {
	return u, nil
}
func (s *checkoutTestStore) UpsertQuota(_ context.Context, q protocol.QuotaStatus) (protocol.QuotaStatus, error) {
	return q, nil
}
func (s *checkoutTestStore) GetTarget(_ context.Context, id string) (protocol.ExecutionTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.targets[id]
	if !ok {
		return t, errors.New("target not found")
	}
	return t, nil
}
func (s *checkoutTestStore) GetProject(_ context.Context, id string) (protocol.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return p, db.ErrNotFound
	}
	return p, nil
}
func (s *checkoutTestStore) ListMCPServers(context.Context, string, string) ([]protocol.MCPServer, error) {
	return nil, nil
}
func (s *checkoutTestStore) ListProviderConfigs(context.Context, string) ([]protocol.ProviderConfig, error) {
	return nil, nil
}
func (s *checkoutTestStore) GetProjectCheckoutPath(_ context.Context, p, t string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.paths[p+"/"+t]
	if !ok {
		return "", false, errors.New("not found")
	}
	return v, false, nil
}
func (s *checkoutTestStore) PutProjectCheckoutPath(_ context.Context, p, t, path string, _ bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths[p+"/"+t] = path
	return nil
}
func (s *checkoutTestStore) DeleteProjectCheckout(context.Context, string, string) error { return nil }
func (s *checkoutTestStore) SetThreadCheckoutStatus(_ context.Context, id string, st *protocol.ThreadCheckoutStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[id]
	t.CheckoutStatus = st
	s.threads[id] = t
	if st != nil {
		s.statuses = append(s.statuses, *st)
	}
	return nil
}

// ClearThreadCheckoutFailure clears the status only when it still equals expected, like *db.DB.
func (s *checkoutTestStore) ClearThreadCheckoutFailure(_ context.Context, id string, expected protocol.ThreadCheckoutStatus) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[id]
	if t.CheckoutStatus == nil || t.CheckoutStatus.Phase != protocol.CheckoutPhaseError || !reflect.DeepEqual(*t.CheckoutStatus, expected) {
		return false, nil
	}
	t.CheckoutStatus = nil
	s.threads[id] = t
	return true, nil
}
func (s *checkoutTestStore) phases() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, st := range s.statuses {
		if len(out) == 0 || out[len(out)-1] != st.Phase {
			out = append(out, st.Phase)
		}
	}
	return out
}

type testNodeRuntime struct{ tgt target.ExecutionTarget }

func (n testNodeRuntime) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "dev-node", Status: protocol.NodeStatusOnline}
}
func (n testNodeRuntime) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.tgt, nil
}
func (n testNodeRuntime) ReadFile(context.Context, string) ([]byte, error) { return nil, nil }
func (n testNodeRuntime) HTTPGetLocal(context.Context, string) ([]byte, int, error) {
	return nil, 0, nil
}
func (n testNodeRuntime) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return &node.ProxyHTTPResponse{StatusCode: 200}, nil
}
func (n testNodeRuntime) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, nil
}

type testNodes struct{ rt node.NodeRuntime }

func (r testNodes) GetNode(string) (node.NodeRuntime, bool) { return r.rt, true }
func (r testNodes) DefaultNode() (node.NodeRuntime, bool)   { return r.rt, true }

type promptRunner struct {
	mu      sync.Mutex
	prompts []string
	cwds    []string
	session string // the agent's session, "" = none
}

func (r *promptRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (r *promptRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	r.prompts = append(r.prompts, req.Prompt)
	r.cwds = append(r.cwds, req.Cwd)
	r.mu.Unlock()
	return doneTurn{session: r.session}, nil
}

type doneTurn struct{ session string }

func (doneTurn) Steer(context.Context, string) error { return nil }
func (doneTurn) Cancel(context.Context) error        { return nil }
func (d doneTurn) Wait() (*harness.TurnOutcome, error) {
	return &harness.TurnOutcome{SessionID: d.session}, nil
}

func setupDeviceThread(t *testing.T, repoURL string) (*checkoutTestStore, *gatedTarget, *promptRunner, *Coordinator) {
	t.Helper()
	return setupDeviceThreadWith(t, repoURL, nil)
}

// setupDeviceThreadWith is setupDeviceThread with the device target wrapped (wrap may be nil).
func setupDeviceThreadWith(t *testing.T, repoURL string, wrap func(*gatedTarget) target.ExecutionTarget) (*checkoutTestStore, *gatedTarget, *promptRunner, *Coordinator) {
	t.Helper()
	store := newCheckoutTestStore()
	store.targets["laptop"] = protocol.ExecutionTarget{ID: "laptop", NodeID: "dev-node", Name: "MacBook", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", RepoURL: repoURL, DefaultBranch: "main"}
	store.threads["thr"] = protocol.Thread{ID: "thr", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	// Its own home, removed with retries: best-effort background work of the finished turn
	// (git status, auto title) may still touch it while the test's TempDir cleanup runs.
	home, err := os.MkdirTemp("", "ton77-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 20; i++ {
			if os.RemoveAll(home) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	fm := newFakeMachineTarget(t)
	fm.home = home
	gt := &gatedTarget{fakeMachineTarget: fm, gate: make(chan struct{}), entered: make(chan struct{})}
	run := &promptRunner{}
	reg := harness.NewRegistry(nil)
	reg.Register(run)
	var tgt target.ExecutionTarget = gt
	if wrap != nil {
		tgt = wrap(gt)
	}
	c := NewCoordinator(store, testNodes{rt: testNodeRuntime{tgt: tgt}}, reg, nil, nil)
	return store, gt, run, c
}

// Phase transitions cloning → ready, and a message sent while cloning is queued, then runs with
// the turn once the repository is ready.
func TestTurnClonesWithStatusAndRunsQueuedMessage(t *testing.T) {
	remote := newRemoteRepo(t)
	store, gt, run, c := setupDeviceThread(t, remote)
	ctx := context.Background()

	if _, err := c.StartTurn(ctx, "thr", StartTurnInput{Message: "set up the repo"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gt.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("clone never started")
	}
	if got := store.phases(); len(got) == 0 || got[0] != protocol.CheckoutPhaseCloning {
		t.Fatalf("phases while cloning = %v, want cloning", got)
	}
	res, err := c.SendOrSteer(ctx, "thr", StartTurnInput{Message: "and run the tests"})
	if err != nil || res.Steer == nil || res.Steer.Status != "queued" || res.Steer.SteerID == "" {
		t.Fatalf("send during clone = %+v, %v; want a queued receipt", res, err)
	}
	close(gt.gate)
	if err := c.WaitThreadIdle(ctx, "thr"); err != nil {
		t.Fatal(err)
	}
	run.mu.Lock()
	prompts, cwds := append([]string(nil), run.prompts...), append([]string(nil), run.cwds...)
	run.mu.Unlock()
	if len(prompts) != 1 || prompts[0] != "set up the repo\n\nand run the tests" {
		t.Fatalf("harness prompts = %q, want the queued message folded in", prompts)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(gt.home, ".ton618", "workbench", "web"))
	_ = want
	if cwds[0] != want {
		t.Fatalf("turn cwd = %q, want the workbench checkout %q", cwds[0], want)
	}
	if got := store.phases(); got[len(got)-1] != protocol.CheckoutPhaseReady {
		t.Fatalf("phases = %v, want ... ready", got)
	}
	thr, _ := store.GetThread(ctx, "thr")
	if thr.CheckoutStatus == nil || thr.CheckoutStatus.Phase != protocol.CheckoutPhaseReady || thr.CheckoutStatus.Repo != "web" {
		t.Fatalf("stored status = %+v", thr.CheckoutStatus)
	}
	if store.paths["p1/laptop"] != want {
		t.Fatalf("recorded checkout = %q", store.paths["p1/laptop"])
	}
	// A second turn finds the checkout ready: no new phases.
	store.mu.Lock()
	n := len(store.statuses)
	store.mu.Unlock()
	if _, err := c.StartTurn(ctx, "thr", StartTurnInput{Message: "again"}); err != nil {
		t.Fatal(err)
	}
	_ = c.WaitThreadIdle(ctx, "thr")
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.statuses) != n {
		t.Fatalf("a ready checkout reported phases again: %v", store.statuses[n:])
	}
}

// A clone that fails ends the turn with checkout_failed and a one-line error; Retry re-runs it.
func TestTurnCheckoutFailureAndRetry(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.git")
	store, gt, run, c := setupDeviceThread(t, missing)
	close(gt.gate)
	ctx := context.Background()
	if _, err := c.StartTurn(ctx, "thr", StartTurnInput{Message: "hello"}); err != nil {
		t.Fatal(err)
	}
	_ = c.WaitThreadIdle(ctx, "thr")
	thr, _ := store.GetThread(ctx, "thr")
	if thr.CheckoutStatus == nil || thr.CheckoutStatus.Phase != protocol.CheckoutPhaseError || thr.CheckoutStatus.Fix == "" {
		t.Fatalf("status = %+v, want error with a fix", thr.CheckoutStatus)
	}
	turns, _ := store.ListTurns(ctx, "thr")
	if len(turns) != 1 || turns[0].ErrorCode != ErrorCodeCheckoutFailed {
		t.Fatalf("turns = %+v", turns)
	}
	if len(run.prompts) != 0 {
		t.Fatal("the harness must not start without a checkout")
	}

	// Fix the remote, Retry: the same message runs.
	runGit(t, filepath.Dir(missing), "init", "--bare", "--initial-branch=main", missing)
	seed := filepath.Join(t.TempDir(), "s")
	runGit(t, filepath.Dir(seed), "clone", missing, seed)
	if err := os.WriteFile(filepath.Join(seed, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "add", ".")
	runGit(t, seed, "commit", "-m", "i")
	runGit(t, seed, "push", "origin", "HEAD:main")
	if _, err := c.RetryCheckout(ctx, "thr", StartTurnInput{}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	_ = c.WaitThreadIdle(ctx, "thr")
	run.mu.Lock()
	defer run.mu.Unlock()
	if len(run.prompts) != 1 || run.prompts[0] != "hello" {
		t.Fatalf("retried prompts = %q", run.prompts)
	}
	thr, _ = store.GetThread(ctx, "thr")
	if thr.CheckoutStatus == nil || thr.CheckoutStatus.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("status after retry = %+v", thr.CheckoutStatus)
	}
	if len(thr.CheckoutStatus.Steps) == 0 || thr.CheckoutStatus.Steps[0].Status != protocol.CheckoutStepCompleted {
		t.Fatalf("steps after retry = %+v, want completed clone step", thr.CheckoutStatus.Steps)
	}
}

func TestCheckoutReporterStepsAndCancel(t *testing.T) {
	store := newCheckoutTestStore()
	thread := protocol.Thread{ID: "thr-steps", ProjectID: "p1", TargetID: "t1", Branch: "feat/setup"}
	store.threads[thread.ID] = thread
	proj := protocol.Project{ID: "p1", Name: "web", RepoURL: "https://github.com/acme/web.git", DefaultBranch: "main"}
	tgt := protocol.ExecutionTarget{ID: "t1", Name: "MacBook"}
	c := NewCoordinator(store, nil, harness.NewRegistry(nil), nil, nil)
	rep := c.newCheckoutReporter(thread, proj, tgt)

	pct := 46
	rep.progress(protocol.CheckoutPhaseCloning, "Receiving objects", &pct)
	st := store.threads[thread.ID].CheckoutStatus
	if st == nil || len(st.Steps) != 2 {
		t.Fatalf("cloning steps = %+v, want [clone(running), worktree(pending)]", st)
	}
	if st.Steps[0].ID != "clone" || st.Steps[0].Status != protocol.CheckoutStepRunning || st.Steps[0].Detail != "Receiving objects" || st.Steps[0].Percent == nil || *st.Steps[0].Percent != 46 {
		t.Fatalf("clone step = %+v", st.Steps[0])
	}
	if st.Steps[1].ID != "worktree" || st.Steps[1].Status != protocol.CheckoutStepPending || st.Steps[1].Detail != "feat/setup" {
		t.Fatalf("worktree step = %+v", st.Steps[1])
	}

	rep.progress(protocol.CheckoutPhasePreparing, "Creating worktree", nil)
	st = store.threads[thread.ID].CheckoutStatus
	if st == nil || len(st.Steps) != 2 {
		t.Fatalf("preparing steps = %+v", st)
	}
	if st.Steps[0].Status != protocol.CheckoutStepCompleted || st.Steps[0].Percent != nil {
		t.Fatalf("completed clone step = %+v", st.Steps[0])
	}
	if st.Steps[1].Status != protocol.CheckoutStepRunning || st.Steps[1].Label != "Create worktree" {
		t.Fatalf("running worktree step = %+v", st.Steps[1])
	}

	rep.ready("/home/u/.ton618/worktrees/web/feat-setup")
	st = store.threads[thread.ID].CheckoutStatus
	if st == nil || st.Phase != protocol.CheckoutPhaseReady || len(st.Steps) != 2 {
		t.Fatalf("ready status = %+v", st)
	}
	if st.Steps[0].Status != protocol.CheckoutStepCompleted || st.Steps[1].Status != protocol.CheckoutStepCompleted {
		t.Fatalf("ready steps = %+v", st.Steps)
	}

	// Cancellation clears the status rather than pretending the environment is ready.
	rep2 := c.newCheckoutReporter(thread, proj, tgt)
	rep2.progress(protocol.CheckoutPhaseCloning, "Counting objects", nil)
	rep2.cancelled()
	if got := store.threads[thread.ID].CheckoutStatus; got != nil {
		t.Fatalf("status after cancel = %+v, want nil", got)
	}
}
