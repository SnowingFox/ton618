package turn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// reqRunner records whole turn requests (cwd, env, system prompt).
type reqRunner struct {
	mu   sync.Mutex
	reqs []harness.TurnRequest
}

func (r *reqRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (r *reqRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return doneTurn{}, nil
}

func (r *reqRunner) last(t *testing.T) harness.TurnRequest {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("the harness never started")
	}
	return r.reqs[len(r.reqs)-1]
}

// setupDeviceCaptain is a captain bound to a cloud-first GitHub-style project (no target, no
// path), running in its bot home on a device: the prod TH-2 shape from TON-140.
func setupDeviceCaptain(t *testing.T, repoURL string) (*checkoutTestStore, *gatedTarget, *reqRunner, *Coordinator, string) {
	t.Helper()
	store, gt, _, _ := setupDeviceThread(t, repoURL)
	home := filepath.Join(gt.home, ".galaxia", "bots", "galaxia-cap")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	store.threads["cap"] = protocol.Thread{ID: "cap", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Title: "galaxia",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true, Cwd: home, BotHome: home}
	run := &reqRunner{}
	reg := harness.NewRegistry(nil)
	reg.Register(run)
	c := NewCoordinator(store, testNodes{rt: testNodeRuntime{tgt: gt}}, reg, nil, nil)
	return store, gt, run, c, home
}

// TON-140: a captain with a project gets the project checked out on its device (the TON-77
// workbench, with the cloning → ready status line on its thread) while it keeps running in its
// home, and is told where the checkout is (brief + GALAXIA_PROJECT_DIR).
func TestCaptainWithProjectGetsCheckoutAndKeepsHome(t *testing.T) {
	remote := newRemoteRepo(t)
	store, gt, run, c, home := setupDeviceCaptain(t, remote)
	ctx := context.Background()

	if _, err := c.StartTurn(ctx, "cap", StartTurnInput{Message: "look at the code"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gt.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the captain's project was never cloned")
	}
	if got := store.phases(); len(got) == 0 || got[0] != protocol.CheckoutPhaseCloning {
		t.Fatalf("phases while cloning = %v, want cloning", got)
	}
	close(gt.gate)
	if err := c.WaitThreadIdle(ctx, "cap"); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(gt.home, ".galaxia", "workbench", "web"))
	if _, err := os.Stat(filepath.Join(want, "README.md")); err != nil {
		t.Fatalf("no workbench clone at %s: %v", want, err)
	}
	req := run.last(t)
	if req.Cwd != home {
		t.Fatalf("captain cwd = %q, want its home %q (SOUL/MEMORY/NOTES live there)", req.Cwd, home)
	}
	if req.ExtraEnv["GALAXIA_PROJECT_DIR"] != want {
		t.Fatalf("GALAXIA_PROJECT_DIR = %q, want %q", req.ExtraEnv["GALAXIA_PROJECT_DIR"], want)
	}
	if !strings.Contains(req.SystemInstructions, "Its checkout where you run: `"+want+"` (`$GALAXIA_PROJECT_DIR`)") {
		t.Fatalf("brief doesn't name the checkout:\n%s", req.SystemInstructions)
	}
	if got := store.phases(); got[len(got)-1] != protocol.CheckoutPhaseReady {
		t.Fatalf("phases = %v, want ... ready", got)
	}
	thr, _ := store.GetThread(ctx, "cap")
	if thr.CheckoutStatus == nil || thr.CheckoutStatus.Path != want {
		t.Fatalf("stored status = %+v", thr.CheckoutStatus)
	}
	if thr.Cwd != home || thr.WorktreePath != "" {
		t.Fatalf("captain row moved: cwd=%q worktree=%q", thr.Cwd, thr.WorktreePath)
	}
	if store.paths["p1/laptop"] != want {
		t.Fatalf("recorded checkout = %q, want %q (crew branch off it)", store.paths["p1/laptop"], want)
	}

	// A crew thread the captain starts (a branch, no cwd: what POST /threads records for a
	// foreign checkout) branches its worktree off that same checkout: no second clone.
	store.mu.Lock()
	store.threads["crew"] = protocol.Thread{ID: "crew", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Title: "Crew",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: "cap", Branch: "feat/ton-1"}
	store.mu.Unlock()
	if _, err := c.StartTurn(ctx, "crew", StartTurnInput{Message: "fix it"}); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(ctx, "crew"); err != nil {
		t.Fatal(err)
	}
	crew, _ := store.GetThread(ctx, "crew")
	if crew.WorktreePath == "" || run.last(t).Cwd != crew.WorktreePath {
		t.Fatalf("crew worktree = %q, cwd = %q", crew.WorktreePath, run.last(t).Cwd)
	}
	out, err := gt.ExecOnce(ctx, target.ExecRequest{Command: "git -C " + target.ShellQuote(crew.WorktreePath) + " rev-parse --path-format=absolute --git-common-dir", Shell: true})
	if err != nil || out.ExitCode != 0 {
		t.Fatalf("crew worktree isn't a git worktree: %v %+v", err, out)
	}
	common, _ := filepath.EvalSymlinks(strings.TrimSpace(out.Stdout))
	if common != filepath.Join(want, ".git") {
		t.Fatalf("crew worktree belongs to %q, want the captain's checkout %q", common, want)
	}
}

// TON-140: when the clone fails (no GitHub access), the captain still runs in its home; the
// status line says why in one line with its fix, and the brief says the project isn't checked
// out (no promised path, no GALAXIA_PROJECT_DIR).
func TestCaptainCheckoutFailureStillRunsInHome(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.git")
	store, gt, run, c, home := setupDeviceCaptain(t, missing)
	close(gt.gate)
	ctx := context.Background()
	if _, err := c.StartTurn(ctx, "cap", StartTurnInput{Message: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(ctx, "cap"); err != nil {
		t.Fatal(err)
	}
	req := run.last(t)
	if req.Cwd != home {
		t.Fatalf("captain cwd = %q, want its home", req.Cwd)
	}
	if _, ok := req.ExtraEnv["GALAXIA_PROJECT_DIR"]; ok {
		t.Fatalf("GALAXIA_PROJECT_DIR set without a checkout: %q", req.ExtraEnv["GALAXIA_PROJECT_DIR"])
	}
	if strings.Contains(req.SystemInstructions, "Its checkout where you run") || !strings.Contains(req.SystemInstructions, "It is not checked out where you run (Couldn't clone") {
		t.Fatalf("brief must not promise a path:\n%s", req.SystemInstructions)
	}
	thr, _ := store.GetThread(ctx, "cap")
	st := thr.CheckoutStatus
	if st == nil || st.Phase != protocol.CheckoutPhaseError || !st.Continued || st.Fix == "" || !strings.HasPrefix(st.Error, "Couldn't clone") {
		t.Fatalf("status = %+v, want a continued error with a fix", st)
	}
	turns, _ := store.ListTurns(ctx, "cap")
	if len(turns) != 1 || turns[0].ErrorCode != "" {
		t.Fatalf("the captain's turn must not fail on its checkout: %+v", turns)
	}

	// The next message doesn't pay another failing clone (backoff); Retry would clear it.
	store.mu.Lock()
	n := len(store.statuses)
	store.mu.Unlock()
	if _, err := c.StartTurn(ctx, "cap", StartTurnInput{Message: "again"}); err != nil {
		t.Fatal(err)
	}
	_ = c.WaitThreadIdle(ctx, "cap")
	run.mu.Lock()
	ran := len(run.reqs)
	run.mu.Unlock()
	if ran != 2 {
		t.Fatalf("second turn didn't run: %d", ran)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, st := range store.statuses[n:] {
		if st.Phase == protocol.CheckoutPhaseCloning {
			t.Fatalf("a recent failure was cloned again on the next message: %+v", store.statuses[n:])
		}
	}
}

// identityNodes is a NodeResolver that also reports daemon identities (node.NodeHub).
type identityNodes struct {
	testNodes
	ids map[string]node.NodeIdentity
}

func (r identityNodes) Identity(id string) (node.NodeIdentity, bool) {
	v, ok := r.ids[id]
	return v, ok
}

type embeddedNodeRuntime struct{ testNodeRuntime }

func (embeddedNodeRuntime) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "local-node", Status: protocol.NodeStatusOnline, Embedded: true}
}

// TON-140: the `galaxia` CLI of a turn needs a turn token wherever there is no local owner secret
// for it: every turn on a jwt server, every turn on a paired device or pool host. Turns on the
// server's own embedded node in local mode keep the local secret.
func TestCLINeedsTurnToken(t *testing.T) {
	ids := map[string]node.NodeIdentity{
		"device-1": {NodeID: "device-1", Kind: "device"},
		"pool-1":   {NodeID: "pool-1", Kind: "pool"},
		"daemon-1": {NodeID: "daemon-1", Kind: "daemon"},
	}
	plain := NewCoordinator(newCheckoutTestStore(), identityNodes{testNodes: testNodes{rt: testNodeRuntime{}}, ids: ids}, nil, nil, nil)
	for node, want := range map[string]bool{"device-1": true, "pool-1": true, "daemon-1": false, "": false} {
		if got := plain.cliNeedsTurnToken(protocol.ExecutionTarget{NodeID: node}); got != want {
			t.Errorf("local mode, node %q: %v, want %v", node, got, want)
		}
	}
	embedded := NewCoordinator(newCheckoutTestStore(), identityNodes{testNodes: testNodes{rt: embeddedNodeRuntime{}}, ids: ids}, nil, nil, nil)
	if embedded.cliNeedsTurnToken(protocol.ExecutionTarget{NodeID: "local-node"}) {
		t.Error("the embedded local node keeps the local secret")
	}
	plain.SetStrictNodeTenancy(true)
	if !plain.cliNeedsTurnToken(protocol.ExecutionTarget{NodeID: "daemon-1"}) || !plain.cliNeedsTurnToken(protocol.ExecutionTarget{}) {
		t.Error("a jwt server has no local owner: every turn needs a token")
	}
}
