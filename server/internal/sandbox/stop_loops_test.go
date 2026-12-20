package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

type ctxAwareBuildRunner struct {
	startedOnce sync.Once
	started     chan struct{}
	ctxCanceled atomic.Bool
}

func (r *ctxAwareBuildRunner) RunSetup(ctx context.Context, _ *sandbox.Started, _ sandbox.SetupJob, _ func(string)) (sandbox.SetupResult, error) {
	r.startedOnce.Do(func() { close(r.started) })
	<-ctx.Done()
	r.ctxCanceled.Store(true)
	return sandbox.SetupResult{}, ctx.Err()
}

func (r *ctxAwareBuildRunner) Scrub(context.Context, *sandbox.Started, func(string)) error {
	return nil
}

// TON-271: Stop() (SIGTERM shutdown) must cancel an in-flight prebuild via a stop-derived ctx
// instead of blocking s.wg.Wait() for up to 30m, and must kill the prebuild sandbox cleanly.
func TestStopCancelsInFlightPrebuildPromptlyAndCleansSandbox(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	runner := &ctxAwareBuildRunner{started: make(chan struct{})}
	e.svc.SetSetupRunner(runner)

	repo := "github.com/acme/stop-pb-" + e.thread.ID[:6]
	proj := repoProject(t, e, "https://"+repo+".git")
	snapRow, err := e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatalf("RebuildSnapshot: %v", err)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("prebuild never reached RunSetup")
	}

	done := make(chan struct{})
	go func() {
		e.svc.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop() blocked on in-flight prebuild instead of cancelling it")
	}
	if !runner.ctxCanceled.Load() {
		t.Fatal("expected prebuild RunSetup ctx to be cancelled on Stop()")
	}
	for id, drv := range e.drivers {
		list, err := drv.List(ctx, sandbox.CallMeta{}, e.svc.Scope())
		if err != nil {
			t.Fatalf("driver %s List: %v", id, err)
		}
		if len(list) != 0 {
			t.Fatalf("driver %s still has %d live sandbox(es) after cancelled prebuild: %+v", id, len(list), list)
		}
	}
	gotSnap, err := e.store.GetCloudSnapshot(ctx, snapRow.ID)
	if err != nil {
		t.Fatalf("GetCloudSnapshot: %v", err)
	}
	if gotSnap.Status == string(protocol.CloudSnapshotBuilding) {
		t.Fatalf("snapshot row stayed building after Stop(): %+v", gotSnap)
	}
	if gotSnap.BuildSandboxID != "" {
		sb, err := e.store.GetCloudSandbox(ctx, gotSnap.BuildSandboxID)
		if err != nil {
			t.Fatalf("GetCloudSandbox(%s): %v", gotSnap.BuildSandboxID, err)
		}
		if sb.State != protocol.CloudSandboxKilled {
			t.Fatalf("cancelled prebuild sandbox state = %s, want killed", sb.State)
		}
	}
}

type countingDriver struct {
	*fake.Driver
	checks      atomic.Int32
	setTimeouts atomic.Int32
}

func (d *countingDriver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	d.checks.Add(1)
	return d.Driver.Check(ctx, meta)
}

func (d *countingDriver) SetTimeout(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.CallResult, error) {
	d.setTimeouts.Add(1)
	return d.Driver.SetTimeout(ctx, meta, ref, timeout)
}

// TON-271: StopLoops() cancels background health/reconcile/prebuild loops while keeping active
// turn lease heartbeats alive so draining cloud turns survive past TurnLeaseTTL until Stop().
func TestStopLoopsKeepsActiveTurnLeaseHeartbeatsAliveUntilStop(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "stoploops-" + suffix, Slug: "stoploops-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "drain-turn", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	svcID := "svc_sl_" + suffix
	baseDrv := fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond})
	t.Cleanup(baseDrv.Close)
	drv := &countingDriver{Driver: baseDrv}
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "sl-" + suffix, Provider: "fake", Enabled: true, Priority: 0, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAction = sandbox.OnTimeoutKill
	cfg.TurnLeaseTTL = 350 * time.Millisecond
	cfg.TurnLeaseHeartbeat = 70 * time.Millisecond
	cfg.HealthEvery = 50 * time.Millisecond
	cfg.ReconcileEvery = 50 * time.Millisecond

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "stoploops-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return drv, nil
			},
		},
		Billing: NoopBillingForTest{}, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// Start an active turn lease AND an in-flight prebuild AND background health/reconcile loops.
	runner := &ctxAwareBuildRunner{started: make(chan struct{})}
	svc.SetSetupRunner(runner)

	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	release, err := svc.HoldChecked(ctx, st, "trn_drain", "trn_drain")
	if err != nil {
		t.Fatalf("HoldChecked: %v", err)
	}
	defer release(context.Background())

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: wsRow.ID, Name: "sl-proj-" + suffix,
		TargetID: db.DefaultLocalTargetID, Cwd: "/tmp/sl-" + suffix, RepoURL: "https://github.com/acme/sl-" + suffix + ".git",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })
	if _, err := svc.RebuildSnapshot(ctx, proj.ID, wsRow.ID, sandbox.RepoInfo{
		Repo: "github.com/acme/sl-" + suffix, DefaultBranch: "main", Enabled: true,
	}, ""); err != nil {
		t.Fatalf("RebuildSnapshot: %v", err)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("prebuild never reached RunSetup")
	}

	svc.Start()
	// Wait until at least one health check ran.
	deadline := time.Now().Add(2 * time.Second)
	for drv.checks.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if drv.checks.Load() == 0 {
		t.Fatal("expected health loop to run before StopLoops")
	}

	// Hot reload enters drain: StopLoops cancels health/reconcile/prebuild immediately.
	stopDone := make(chan struct{})
	go func() {
		svc.StopLoops()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("StopLoops() blocked on in-flight prebuild")
	}
	if !runner.ctxCanceled.Load() {
		t.Fatal("StopLoops() must cancel in-flight prebuild")
	}

	checksAfterStopLoops := drv.checks.Load()
	heartbeatsBefore := drv.setTimeouts.Load()

	// Wait longer than TurnLeaseTTL (350ms): health loop must stay quiet, while active turn lease
	// heartbeats MUST keep firing and keep the sandbox alive at the provider!
	time.Sleep(550 * time.Millisecond)

	if got := drv.checks.Load(); got != checksAfterStopLoops {
		t.Fatalf("health checks continued after StopLoops: before=%d after=%d", checksAfterStopLoops, got)
	}
	if got := drv.setTimeouts.Load(); got <= heartbeatsBefore+2 {
		t.Fatalf("turn lease heartbeats stopped during drain after StopLoops: before=%d after=%d", heartbeatsBefore, got)
	}
	info, err := baseDrv.Info(ctx, sandbox.CallMeta{}, st.Row.ProviderRef)
	if err != nil || info.State != sandbox.ProviderRunning {
		t.Fatalf("active draining turn sandbox must stay running past TurnLeaseTTL, got state=%s err=%v", info.State, err)
	}

	// Once draining turns finish, Stop() stops remaining lease heartbeats.
	svc.Stop()
	heartbeatsAfterStop := drv.setTimeouts.Load()
	time.Sleep(220 * time.Millisecond)
	if got := drv.setTimeouts.Load(); got != heartbeatsAfterStop {
		t.Fatalf("turn lease heartbeats continued after Stop(): before=%d after=%d", heartbeatsAfterStop, got)
	}
}
