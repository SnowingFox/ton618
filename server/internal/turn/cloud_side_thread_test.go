package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// newCloudSideEnv builds a coordinator with a fake-provider sandbox service, a cloud main thread
// ("th-cloud", code "TH-7") and a side thread ("th-side", parent "th-cloud"), plus a custom
// harness run callback so tests can synchronize concurrent main + side turns.
type cloudSideEnv struct {
	pg    *db.DB
	wsID  string
	svc   *sandbox.Service
	drv   *fake.Driver
	f     *machineTurnFixture
	cs    *cloudStore
	bc    *captureBroadcaster
	coord *turn.Coordinator
}

func newCloudSideEnv(t *testing.T, repoURL string, runFn func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error)) *cloudSideEnv {
	t.Helper()
	pg, wsID := cloudFixture(t)
	ctx := context.Background()

	svcID := fmt.Sprintf("svc_side_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond, MemoryPause: true})
	t.Cleanup(drv.Close)
	if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAfter, cfg.SaveRetryGap = 250*time.Millisecond, time.Millisecond
	cfg.TurnLeaseTTL = 2 * time.Second
	cfg.TurnLeaseHeartbeat = 60 * time.Millisecond
	svc := sandbox.New(sandbox.Options{
		Store: pg, Config: cfg, Scope: "side-turn-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("not this test's service")
				}
				return drv, nil
			},
		},
		Tokens: cloudTokens{}, Nodes: cloudNodesUp{}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	f := newMachineTurnFixture(t, repoURL, protocol.Thread{
		ID: "th-cloud", Code: "TH-7", ProjectID: "p-skills", Title: "Main Cloud", Branch: "ton/fix",
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	})
	cs := &cloudStore{memStore: f.store, reqs: map[string]string{}}
	cloudTgt := protocol.ExecutionTarget{
		ID: db.CloudTargetID(wsID), WorkspaceID: wsID, NodeID: db.CloudPlaceholderNodeID(wsID),
		Name: "Cloud", Kind: protocol.TargetKindCloud, Status: protocol.TargetStatusOnline,
	}
	f.store.targets[cloudTgt.ID] = cloudTgt
	mainTh := f.store.threads["th-cloud"]
	mainTh.TargetID, mainTh.WorkspaceID, mainTh.Code = cloudTgt.ID, wsID, "TH-7"
	f.store.threads["th-cloud"] = mainTh
	f.store.threads["th-side"] = protocol.Thread{
		ID: "th-side", Code: "TH-8", WorkspaceID: wsID, ProjectID: "p-skills", TargetID: cloudTgt.ID,
		Title: "Side Chat", Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
		ParentThreadID: "th-cloud", PermissionMode: "bypassPermissions", Status: protocol.ThreadStatusIdle,
	}
	cloudThreadRow(t, pg, wsID, "th-cloud")
	proj := f.store.projects["p-skills"]
	proj.WorkspaceID, proj.TargetID = wsID, ""
	f.store.projects["p-skills"] = proj

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: runFn})
	bc := &captureBroadcaster{}
	coord := turn.NewCoordinator(cs, stubNodeResolver{rt: &stubNodeRuntime{tgt: f.mach}}, reg, bc, nil)
	coord.SetTitleGenerator(func(context.Context, protocol.Thread, target.ExecutionTarget, harness.TurnRequest, string) (string, error) {
		return "Side title", nil
	})
	coord.SetCloud(svc, nil)
	r := cloudBYOK
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo { return r })
	coord.SetTurnTokenIssuer(&senderIssuer{})

	return &cloudSideEnv{pg: pg, wsID: wsID, svc: svc, drv: drv, f: f, cs: cs, bc: bc, coord: coord}
}

func (e *cloudSideEnv) turnReqID(turnID string) string {
	e.cs.mu.Lock()
	defer e.cs.mu.Unlock()
	return e.cs.reqs[turnID]
}

func (e *cloudSideEnv) threadCopy(t *testing.T, id string) protocol.Thread {
	t.Helper()
	th, err := e.f.store.GetThread(context.Background(), id)
	if err != nil {
		t.Fatalf("GetThread(%s): %v", id, err)
	}
	return th
}

func (e *cloudSideEnv) lastCheckoutFor(threadID string) *protocol.ThreadCheckoutStatus {
	var st *protocol.ThreadCheckoutStatus
	e.bc.mu.Lock()
	defer e.bc.mu.Unlock()
	for _, ev := range e.bc.wsEv {
		if ev.Type == "thread.checkout" && ev.ThreadID == threadID && ev.Checkout != nil {
			st = ev.Checkout
		}
	}
	return st
}

// TON-217: Concurrent main + side turn in ONE shared sandbox:
//   - same sandbox.ID and nodeID; 0 sandboxes keyed to side thread;
//   - side turn reads files written by main turn in workspace cwd AND in /tmp;
//   - side turn attaches without re-running git clone/checkout/setup or overwriting main Cwd/WorktreePath;
//   - side turn finishing early keeps main's lease & heartbeat alive (Busy=true, idle timeout NOT set);
//   - main turn finishing later triggers the 1 -> 0 release once.
func TestCloudSideThreadSharesRunningSandboxReadsMainFilesAndKeepsLeaseAlive(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)

	tmpMarker := filepath.Join(os.TempDir(), fmt.Sprintf("ton217-main-%d.txt", time.Now().UnixNano()))
	t.Cleanup(func() { _ = os.Remove(tmpMarker) })

	mainStarted := make(chan harness.TurnRequest, 1)
	releaseMainTurn := make(chan struct{})
	var mu sync.Mutex
	var sideReq harness.TurnRequest
	var sideSawWorkspace, sideSawTmp string

	var e *cloudSideEnv
	e = newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
		if req.ThreadID == "th-cloud" {
			// Main turn writes a file into its live workspace cwd AND into /tmp while running.
			if err := os.MkdirAll(filepath.Join(req.Cwd, "reports"), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(req.Cwd, "reports", "summary.md"), []byte("main-report-content"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(tmpMarker, []byte("main-tmp-content"), 0o644); err != nil {
				return nil, err
			}
			mainStarted <- req
			<-releaseMainTurn
			return &harness.TurnOutcome{FinalText: "main done"}, nil
		}
		// Side turn: verify read-only, read both files written by main, and deny any write approval.
		if cb.OnApproval != nil {
			dec, _ := cb.OnApproval(context.Background(), harness.ApprovalRequest{ApprovalID: "w1", ToolName: "Write"})
			if dec != string(protocol.ApprovalDecisionDeny) {
				t.Errorf("side thread write approval must be denied, got %q", dec)
			}
		}
		wsBytes, err := os.ReadFile(filepath.Join(req.Cwd, "reports", "summary.md"))
		if err != nil {
			return nil, fmt.Errorf("side could not read main workspace file: %w", err)
		}
		tmpBytes, err := os.ReadFile(tmpMarker)
		if err != nil {
			return nil, fmt.Errorf("side could not read main /tmp file: %w", err)
		}
		mu.Lock()
		sideReq = req
		sideSawWorkspace = string(wsBytes)
		sideSawTmp = string(tmpBytes)
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "side done"}, nil
	})

	// 1. Start main turn and wait until it is inside the harness (files written, sandbox running).
	mainRec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "build report"})
	if err != nil {
		t.Fatalf("main StartTurn: %v", err)
	}
	var mainReq harness.TurnRequest
	select {
	case mainReq = <-mainStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for main turn to start")
	}

	mainSandbox, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil {
		t.Fatalf("main live sandbox: %v", err)
	}
	mainBeforeSide := e.threadCopy(t, "th-cloud")
	clonesBeforeSide := e.f.mach.count(isClone)

	// 2. Start side turn while main turn is STILL running!
	sideRec, err := e.coord.StartTurn(ctx, "th-side", turn.StartTurnInput{Message: "what is in reports/summary.md?"})
	if err != nil {
		close(releaseMainTurn)
		t.Fatalf("side StartTurn: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-side"); err != nil {
		close(releaseMainTurn)
		t.Fatalf("side WaitThreadIdle: %v", err)
	}

	// Verify same sandbox & request id, 0 sandboxes keyed to side thread.
	if e.turnReqID(sideRec.ID) != e.turnReqID(mainRec.ID) || e.turnReqID(sideRec.ID) != mainSandbox.RequestID {
		close(releaseMainTurn)
		t.Fatalf("side request_id=%q != main request_id=%q (sandbox %q)", e.turnReqID(sideRec.ID), e.turnReqID(mainRec.ID), mainSandbox.RequestID)
	}
	if _, err := e.pg.GetLiveThreadSandbox(ctx, "th-side"); !errors.Is(err, db.ErrNotFound) {
		close(releaseMainTurn)
		t.Fatalf("side thread must never own a sandbox, got err=%v", err)
	}
	sideRows, _, _ := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.wsID, ThreadID: "th-side", Limit: 10})
	if len(sideRows) != 0 {
		close(releaseMainTurn)
		t.Fatalf("side cloud_sandboxes rows = %d, want 0", len(sideRows))
	}

	// Verify side read main's workspace + /tmp files, ran in main's exact cwd, read-only, no extra clone.
	mu.Lock()
	gotSideReq, gotWS, gotTmp := sideReq, sideSawWorkspace, sideSawTmp
	mu.Unlock()
	if gotSideReq.Cwd != mainReq.Cwd {
		close(releaseMainTurn)
		t.Fatalf("side cwd=%q != main cwd=%q", gotSideReq.Cwd, mainReq.Cwd)
	}
	if gotWS != "main-report-content" || gotTmp != "main-tmp-content" {
		close(releaseMainTurn)
		t.Fatalf("side saw workspace=%q tmp=%q", gotWS, gotTmp)
	}
	if !gotSideReq.ReadOnly || gotSideReq.Mode == "plan" {
		close(releaseMainTurn)
		t.Fatalf("side turn must be read-only: ReadOnly=%v Mode=%q", gotSideReq.ReadOnly, gotSideReq.Mode)
	}
	if strings.Contains(gotSideReq.SystemInstructions, "Commit and push your work") || strings.Contains(gotSideReq.SystemInstructions, "Co-Authored-By") {
		close(releaseMainTurn)
		t.Fatalf("side instructions must not carry push/commit notes:\n%s", gotSideReq.SystemInstructions)
	}
	if !strings.Contains(gotSideReq.SystemInstructions, "read-only") {
		close(releaseMainTurn)
		t.Fatalf("side instructions missing read-only note")
	}
	if clonesAfterSide := e.f.mach.count(isClone); clonesAfterSide != clonesBeforeSide {
		close(releaseMainTurn)
		t.Fatalf("side attach ran a clone: before=%d after=%d", clonesBeforeSide, clonesAfterSide)
	}
	// Side attach must NOT overwrite main's Cwd or WorktreePath.
	mainAfterSide := e.threadCopy(t, "th-cloud")
	if mainAfterSide.Cwd != mainBeforeSide.Cwd || mainAfterSide.WorktreePath != mainBeforeSide.WorktreePath {
		close(releaseMainTurn)
		t.Fatalf("side attach modified main paths: before=(%q,%q) after=(%q,%q)",
			mainBeforeSide.Cwd, mainBeforeSide.WorktreePath, mainAfterSide.Cwd, mainAfterSide.WorktreePath)
	}
	// Side Setup block reports quiet Shared sandbox with TH-7 · attached (not setting up from scratch).
	sideCheckout := e.lastCheckoutFor("th-side")
	if sideCheckout == nil || sideCheckout.Sandbox == nil || !sideCheckout.Sandbox.SharedAttached || sideCheckout.Sandbox.SharedWithCode != "TH-7" {
		close(releaseMainTurn)
		t.Fatalf("side checkout status = %+v, want SharedWithCode=TH-7 SharedAttached=true", sideCheckout)
	}
	// Side turn must NEVER push.
	if pushes := e.f.mach.count(func(r target.ExecRequest) bool {
		return r.Shell && strings.Contains(r.Command, "git push")
	}); pushes != 0 {
		close(releaseMainTurn)
		t.Fatalf("side turn ran git push (%d times)", pushes)
	}

	// 3. CRITICAL: Side finished early, main is STILL running!
	// Lease must stay held (Busy=true, ActiveHolders=1, busy_holder non-empty), and heartbeat must keep TTL > IdleAfter.
	if !e.svc.Busy(mainSandbox.ID) || e.svc.ActiveHolders(mainSandbox.ID) != 1 {
		close(releaseMainTurn)
		t.Fatalf("after side early exit: busy=%v holders=%d, want true/1", e.svc.Busy(mainSandbox.ID), e.svc.ActiveHolders(mainSandbox.ID))
	}
	time.Sleep(320 * time.Millisecond) // longer than IdleAfter (250ms)
	e.svc.Reconcile(ctx)
	liveDuringMain, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || liveDuringMain.State != protocol.CloudSandboxRunning || liveDuringMain.BusyHolder == "" {
		close(releaseMainTurn)
		t.Fatalf("main's sandbox did not stay running/busy after side exited early: %+v err=%v", liveDuringMain, err)
	}

	// 4. Now let main turn finish -> 1 -> 0 release clears Busy and busy_holder.
	close(releaseMainTurn)
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatalf("main WaitThreadIdle: %v", err)
	}
	if e.svc.Busy(mainSandbox.ID) || e.svc.ActiveHolders(mainSandbox.ID) != 0 {
		t.Fatalf("after main exit: busy=%v holders=%d, want false/0", e.svc.Busy(mainSandbox.ID), e.svc.ActiveHolders(mainSandbox.ID))
	}
	liveAfterMain, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || liveAfterMain.BusyHolder != "" || liveAfterMain.State != protocol.CloudSandboxRunning {
		t.Fatalf("after main exit: sandbox=%+v err=%v", liveAfterMain, err)
	}
}

// TON-217: Concurrent cold start (main + side start simultaneously with no running sandbox):
// exactly ONE sandbox is created, keyed to mainThread.ID, shared by both turns.
func TestCloudConcurrentColdStartMainAndSideShareOneSandbox(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)

	var mu sync.Mutex
	cwds := map[string]string{}
	e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		cwds[req.ThreadID] = req.Cwd
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	})

	start := make(chan struct{})
	var wg sync.WaitGroup
	var mainRec, sideRec protocol.TurnRecord
	var mainErr, sideErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		mainRec, mainErr = e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "main cold"})
	}()
	go func() {
		defer wg.Done()
		<-start
		sideRec, sideErr = e.coord.StartTurn(ctx, "th-side", turn.StartTurnInput{Message: "side cold"})
	}()
	close(start)
	wg.Wait()

	if mainErr != nil || sideErr != nil {
		t.Fatalf("StartTurn errors: main=%v side=%v", mainErr, sideErr)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatalf("WaitThreadIdle main: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle side: %v", err)
	}

	if e.turnReqID(mainRec.ID) == "" || e.turnReqID(mainRec.ID) != e.turnReqID(sideRec.ID) {
		t.Fatalf("cold-start request ids differ: main=%q side=%q", e.turnReqID(mainRec.ID), e.turnReqID(sideRec.ID))
	}
	allRows, _, err := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.wsID, Limit: 20})
	if err != nil {
		t.Fatalf("ListCloudSandboxes: %v", err)
	}
	if len(allRows) != 1 || allRows[0].ThreadID != "th-cloud" {
		t.Fatalf("want exactly 1 sandbox owned by th-cloud, got %d: %+v", len(allRows), allRows)
	}
	mu.Lock()
	mainCwd, sideCwd := cwds["th-cloud"], cwds["th-side"]
	mu.Unlock()
	if mainCwd == "" || mainCwd != sideCwd {
		t.Fatalf("concurrent cold start cwds differ: main=%q side=%q", mainCwd, sideCwd)
	}
}

// TON-217: Side turn on an idle/ended/paused main cloud thread starts or resumes a sandbox keyed
// to mainThread.ID, never creates a sandbox keyed to sideThread.ID, and runs read-only without pushing.
func TestCloudSideThreadStartsIdleOrEndedMainSandboxKeyedToMain(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)

	var reqs []harness.TurnRequest
	var mu sync.Mutex
	e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "side answer"}, nil
	})

	// 1. Main cloud thread has NEVER started a sandbox yet: side turn starts one keyed to th-cloud.
	rec1, err := e.coord.StartTurn(ctx, "th-side", turn.StartTurnInput{Message: "inspect idle main"})
	if err != nil {
		t.Fatalf("side StartTurn #1: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle #1: %v", err)
	}
	sb1, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil {
		t.Fatalf("expected sandbox owned by th-cloud, got err=%v", err)
	}
	if e.turnReqID(rec1.ID) != sb1.RequestID {
		t.Fatalf("side turn request id=%q != main sandbox %q", e.turnReqID(rec1.ID), sb1.RequestID)
	}
	if sideRows, _, _ := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.wsID, ThreadID: "th-side", Limit: 10}); len(sideRows) != 0 {
		t.Fatalf("side thread owns %d sandboxes, want 0", len(sideRows))
	}
	if pushes := e.f.mach.count(func(r target.ExecRequest) bool {
		return r.Shell && strings.Contains(r.Command, "git push")
	}); pushes != 0 {
		t.Fatalf("side turn ran git push (%d times)", pushes)
	}

	// 2. A person ends main's sandbox: next side turn starts a fresh sandbox STILL keyed to th-cloud.
	if _, err := e.svc.Pause(ctx, sb1.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "user"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := e.svc.Kill(ctx, sb1.ID, seenNow(t, e.pg, sb1.ID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, protocol.CloudEndRequest); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	rec2, err := e.coord.StartTurn(ctx, "th-side", turn.StartTurnInput{Message: "inspect after end"})
	if err != nil {
		t.Fatalf("side StartTurn #2: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle #2: %v", err)
	}
	sb2, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || sb2.ID == sb1.ID {
		t.Fatalf("expected new sandbox owned by th-cloud, got %+v err=%v", sb2, err)
	}
	if e.turnReqID(rec2.ID) != sb2.RequestID {
		t.Fatalf("side turn #2 request id=%q != %q", e.turnReqID(rec2.ID), sb2.RequestID)
	}
	if sideRows, _, _ := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.wsID, ThreadID: "th-side", Limit: 10}); len(sideRows) != 0 {
		t.Fatalf("side thread owns %d sandboxes after restart, want 0", len(sideRows))
	}

	// 3. Pause main's sandbox: next side turn resumes THAT sandbox (same ID, Runs incremented).
	if _, err := e.svc.Pause(ctx, sb2.ID, sandbox.Actor{Kind: protocol.CloudActorSystem}, "idle"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := e.coord.StartTurn(ctx, "th-side", turn.StartTurnInput{Message: "inspect after pause"}); err != nil {
		t.Fatalf("side StartTurn #3: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle #3: %v", err)
	}
	sb3, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || sb3.ID != sb2.ID || sb3.ExecutionSeq <= sb2.ExecutionSeq {
		t.Fatalf("expected paused sandbox %s resumed, got %+v err=%v", sb2.ID, sb3, err)
	}
}

// TON-217 security:
//   - missing/deleted parent fails closed with ErrParentThreadUnavailable (never creates a side sandbox);
//   - cross-workspace parent fails closed;
//   - cloudNodeAllowed permits main + its side thread on the main sandbox node, and rejects unrelated threads;
//   - side thread aux requests resolve to the parent's running sandbox, unrelated threads get rejected.
func TestCloudSideThreadSecurityNodeTenancyAndMissingParent(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)

	e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	})

	// Start main turn so main owns a running sandbox.
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "boot"}); err != nil {
		t.Fatalf("main StartTurn: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatalf("main WaitThreadIdle: %v", err)
	}
	live, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil {
		t.Fatalf("GetLiveThreadSandbox: %v", err)
	}

	// BuildAuxTurnRequest exercises cloudNodeAllowed + runningSandboxNode:
	// - main thread succeeds;
	// - side thread of main succeeds (resolves parent's running sandbox);
	// - unrelated thread pointing directly at main's sandbox node is REJECTED by cloudNodeAllowed.
	if tgt, _, _ := e.coord.BuildAuxTurnRequest(ctx, e.threadCopy(t, "th-cloud")); tgt == nil {
		t.Fatal("main thread BuildAuxTurnRequest should resolve its running sandbox")
	}
	if tgt, _, _ := e.coord.BuildAuxTurnRequest(ctx, e.threadCopy(t, "th-side")); tgt == nil {
		t.Fatal("side thread BuildAuxTurnRequest should resolve its parent's running sandbox")
	}

	// - a sandbox that only a copy left running is nobody's run (TON-497): a side question isn't answered in it.
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET op_seq = op_seq + 1, copy_op = op_seq + 1 WHERE id = $1`, live.ID); err != nil {
		t.Fatal(err)
	}
	if tgt, _, _ := e.coord.BuildAuxTurnRequest(ctx, e.threadCopy(t, "th-cloud")); tgt != nil {
		t.Fatal("a sandbox that a copy left running was used without a place")
	}
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET copy_op = 0 WHERE id = $1`, live.ID); err != nil {
		t.Fatal(err)
	}

	// Unrelated thread pointing at a target whose NodeID is main's sandbox node -> rejected by cloudNodeAllowed!
	sbNodeID := sandbox.NodeIDFor(live.ID)
	e.f.store.mu.Lock()
	e.f.store.targets["tgt-hijack"] = protocol.ExecutionTarget{
		ID: "tgt-hijack", WorkspaceID: e.wsID, NodeID: sbNodeID, Name: "Hijack", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
	}
	e.f.store.threads["th-unrelated"] = protocol.Thread{
		ID: "th-unrelated", WorkspaceID: e.wsID, TargetID: "tgt-hijack",
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	}
	e.f.store.mu.Unlock()
	if _, err := e.coord.StartTurn(ctx, "th-unrelated", turn.StartTurnInput{Message: "steal sandbox"}); !errors.Is(err, turn.ErrNodeNotAllowed) {
		t.Fatalf("unrelated thread on main's sandbox node: err=%v, want ErrNodeNotAllowed", err)
	}

	// Side thread of ANOTHER main thread pointing at main's sandbox node -> rejected!
	e.f.store.mu.Lock()
	e.f.store.threads["th-other-main"] = protocol.Thread{
		ID: "th-other-main", WorkspaceID: e.wsID, TargetID: "tgt-hijack",
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	}
	e.f.store.threads["th-other-side"] = protocol.Thread{
		ID: "th-other-side", WorkspaceID: e.wsID, TargetID: "tgt-hijack", ParentThreadID: "th-other-main",
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	}
	e.f.store.mu.Unlock()
	if _, err := e.coord.StartTurn(ctx, "th-other-side", turn.StartTurnInput{Message: "steal via side"}); !errors.Is(err, turn.ErrNodeNotAllowed) {
		t.Fatalf("other thread's side thread on main's sandbox node: err=%v, want ErrNodeNotAllowed", err)
	}

	// Missing / deleted parent thread: fails closed with ErrParentThreadUnavailable, 0 sandboxes created.
	e.f.store.mu.Lock()
	e.f.store.threads["th-orphan-side"] = protocol.Thread{
		ID: "th-orphan-side", WorkspaceID: e.wsID, TargetID: db.CloudTargetID(e.wsID), ParentThreadID: "th-does-not-exist",
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	}
	e.f.store.mu.Unlock()
	if _, err := e.coord.StartTurn(ctx, "th-orphan-side", turn.StartTurnInput{Message: "orphan"}); !errors.Is(err, turn.ErrParentThreadUnavailable) {
		t.Fatalf("orphan side thread: err=%v, want ErrParentThreadUnavailable", err)
	}
	if orphanRows, _, _ := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.wsID, ThreadID: "th-orphan-side", Limit: 10}); len(orphanRows) != 0 {
		t.Fatalf("orphan side thread created %d sandboxes, want 0", len(orphanRows))
	}

	// Cross-workspace parent: fails closed with ErrParentThreadUnavailable.
	e.f.store.mu.Lock()
	e.f.store.threads["th-foreign-parent"] = protocol.Thread{
		ID: "th-foreign-parent", WorkspaceID: "ws-other", TargetID: db.CloudTargetID("ws-other"),
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	}
	e.f.store.threads["th-cross-ws-side"] = protocol.Thread{
		ID: "th-cross-ws-side", WorkspaceID: e.wsID, TargetID: db.CloudTargetID(e.wsID), ParentThreadID: "th-foreign-parent",
		Harness: protocol.HarnessClaudeCode, ModelKey: "deepseek-flash", RouteID: "byok-test",
	}
	e.f.store.mu.Unlock()
	if _, err := e.coord.StartTurn(ctx, "th-cross-ws-side", turn.StartTurnInput{Message: "cross-ws"}); !errors.Is(err, turn.ErrParentThreadUnavailable) {
		t.Fatalf("cross-workspace side thread: err=%v, want ErrParentThreadUnavailable", err)
	}

	// Pre-kill WIP save defense-in-depth: even if a legacy sandbox row were keyed to a side thread,
	// cloudWorkSaver refuses with ErrProtectedBranch and never runs a WIP commit/push.
	cloudThreadRow(t, e.pg, e.wsID, "th-side")
	legacySideSt, err := e.svc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: e.wsID, OwnerUserID: "u1", ThreadID: "th-side", Kind: protocol.CloudSandboxKindThread,
	})
	if err != nil {
		t.Fatalf("seed legacy side sandbox: %v", err)
	}
	e.svc.Hold(ctx, legacySideSt, "legacy", "")(ctx)
	wipBefore := e.f.mach.count(func(r target.ExecRequest) bool {
		return strings.Contains(strings.Join(r.Args, " "), "WIP:")
	})
	e.svc.EndThread(ctx, "th-side", protocol.CloudEndIdle)
	wipAfter := e.f.mach.count(func(r target.ExecRequest) bool {
		return strings.Contains(strings.Join(r.Args, " "), "WIP:")
	})
	if wipAfter != wipBefore {
		t.Fatalf("side thread must never run WIP commit/push: before=%d after=%d", wipBefore, wipAfter)
	}
	events, err := e.pg.ListCloudSandboxEvents(ctx, legacySideSt.Row.ID, 0, 50)
	if err != nil {
		t.Fatalf("ListCloudSandboxEvents: %v", err)
	}
	sawRefused := false
	for _, ev := range events {
		if ev.Type == protocol.CloudEventWIPPushed {
			t.Fatalf("side thread must never emit wip_pushed: %+v", ev)
		}
		if ev.Type == protocol.CloudEventWIPFailed {
			sawRefused = true
		}
	}
	if !sawRefused {
		t.Fatalf("expected wip_failed (protected branch refusal) event for legacy side sandbox, got %+v", events)
	}
}
