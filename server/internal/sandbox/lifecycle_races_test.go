package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// hookDriver wraps *fake.Driver to inject deterministic synchronization/recording into provider RPCs.
type hookDriver struct {
	*fake.Driver
	onCreate     func(ctx context.Context, spec sandbox.CreateSpec)
	onConnect    func(ctx context.Context, ref string, timeout time.Duration)
	onSetTimeout func(ctx context.Context, ref string, timeout time.Duration)
}

func (d *hookDriver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	if d.onCreate != nil {
		d.onCreate(ctx, spec)
	}
	return d.Driver.Create(ctx, meta, spec)
}

func (d *hookDriver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	if d.onConnect != nil {
		d.onConnect(ctx, ref, timeout)
	}
	return d.Driver.Connect(ctx, meta, ref, timeout)
}

func (d *hookDriver) SetTimeout(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.CallResult, error) {
	if d.onSetTimeout != nil {
		d.onSetTimeout(ctx, ref, timeout)
	}
	return d.Driver.SetTimeout(ctx, meta, ref, timeout)
}

// barrierBilling releases all expected callers from AdmitSandbox simultaneously to maximize
// contention on the admission + DB transition critical section.
type barrierBilling struct {
	mu      sync.Mutex
	target  int
	arrived int
	release chan struct{}
}

func newBarrierBilling(target int) *barrierBilling {
	return &barrierBilling{target: target, release: make(chan struct{})}
}

func (b *barrierBilling) AdmitSandbox(ctx context.Context, _, _ string) (bool, string, string) {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.target {
		close(b.release)
	}
	ch := b.release
	b.mu.Unlock()
	select {
	case <-ch:
	case <-ctx.Done():
		return false, protocol.CloudErrUnavailable, ctx.Err().Error()
	case <-time.After(3 * time.Second):
	}
	return true, "", ""
}

func (b *barrierBilling) RecordSandboxUsage(context.Context, sandbox.SandboxUsage) error { return nil }

// TON-272 (1a): MaxRunning+N concurrent cold starts must admit EXACTLY MaxRunning sandboxes
// (never mutual false-rejecting all to 0, and never bypassing MaxRunning).
func TestConcurrentColdStartsMaxRunningNoFalseRejectAndNoBypass(t *testing.T) {
	const limit = 2
	const callers = 6

	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "cold-race-" + suffix, Slug: "cold-race-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})

	threads := make([]protocol.Thread, callers)
	for i := 0; i < callers; i++ {
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: wsRow.ID, Title: fmt.Sprintf("cold-%d", i), Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		threads[i] = th
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_ = store.DeleteThread(context.Background(), th.ID)
		})
	}

	svcID := "svc_cold_" + suffix
	base := fake.New(fake.Options{Record: true, TickEvery: time.Hour})
	t.Cleanup(base.Close)
	drv := &hookDriver{
		Driver: base,
		onCreate: func(context.Context, sandbox.CreateSpec) {
			time.Sleep(40 * time.Millisecond)
		},
	}
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "cold-" + suffix, Provider: "fake", Enabled: true, Priority: 0, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.MaxRunning = limit

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "cold-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return drv, nil
			},
		},
		Billing: newBarrierBilling(callers), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount, limitCount, otherErrCount atomic.Int32
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(th protocol.Thread) {
			defer wg.Done()
			<-start
			_, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
			if err == nil {
				okCount.Add(1)
				return
			}
			var ge *sandbox.GateError
			if errors.As(err, &ge) && ge.Code == protocol.CloudErrLimitReached {
				limitCount.Add(1)
				return
			}
			otherErrCount.Add(1)
			t.Errorf("unexpected Ensure error for %s: %v", th.ID, err)
		}(threads[i])
	}
	close(start)
	wg.Wait()

	if okCount.Load() != limit || limitCount.Load() != callers-limit || otherErrCount.Load() != 0 {
		t.Fatalf("concurrent cold starts: ok=%d limit=%d other=%d (want ok=%d limit=%d other=0)",
			okCount.Load(), limitCount.Load(), otherErrCount.Load(), limit, callers-limit)
	}
	if running := svc.Running(ctx, wsRow.ID); running != limit {
		t.Fatalf("Running(ws) = %d, want %d", running, limit)
	}
}

// TON-272 (1b): Concurrent resumes from 'paused' must serialize admission with the transition
// to 'resuming' so workspace MaxRunning cannot be bypassed.
func TestConcurrentResumesRespectWorkspaceMaxRunning(t *testing.T) {
	const total = 6
	const resumeLimit = 1

	e := newEnv(t, func(c *sandbox.Config) {
		c.MaxRunning = total
		c.IdleAction = sandbox.IdlePause
		c.IdleAfter = time.Hour
		c.PausedRetention = time.Hour
	}, "a")
	ctx := context.Background()

	threads := make([]protocol.Thread, total)
	sandboxes := make([]db.CloudSandboxRow, total)
	for i := 0; i < total; i++ {
		th, err := e.store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: e.ws, Title: fmt.Sprintf("res-%d", i), Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		threads[i] = th
		t.Cleanup(func() {
			_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_ = e.store.DeleteThread(context.Background(), th.ID)
		})
		st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID})
		if err != nil {
			t.Fatalf("initial Ensure[%d]: %v", i, err)
		}
		paused, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "request")
		if err != nil || paused.State != protocol.CloudSandboxPaused {
			t.Fatalf("Pause[%d]: state=%s err=%v", i, paused.State, err)
		}
		sandboxes[i] = paused
	}

	// Now enforce MaxRunning = 1 and resume all 3 concurrently.
	cfgLimit := e.cfg
	cfgLimit.MaxRunning = resumeLimit
	svcLimit := sandbox.New(sandbox.Options{
		Store: e.store, Config: cfgLimit, Scope: e.svc.Scope(), ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if d, ok := e.drivers[row.ID]; ok {
					return d, nil
				}
				return nil, errors.New("other")
			},
		},
		Billing: newBarrierBilling(total), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
	})
	if err := svcLimit.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount, limitCount atomic.Int32
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(th protocol.Thread) {
			defer wg.Done()
			<-start
			_, err := svcLimit.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID})
			if err == nil {
				okCount.Add(1)
				return
			}
			var ge *sandbox.GateError
			if errors.As(err, &ge) && ge.Code == protocol.CloudErrLimitReached {
				limitCount.Add(1)
				return
			}
			t.Errorf("unexpected resume error for %s: %v", th.ID, err)
		}(threads[i])
	}
	close(start)
	wg.Wait()

	if okCount.Load() != resumeLimit || limitCount.Load() != total-resumeLimit {
		t.Fatalf("concurrent resumes: ok=%d limit=%d (want ok=%d limit=%d)",
			okCount.Load(), limitCount.Load(), resumeLimit, total-resumeLimit)
	}
	if running := svcLimit.Running(ctx, e.ws); running != resumeLimit {
		t.Fatalf("Running(ws) = %d, want %d", running, resumeLimit)
	}
}

// TON-272 (1c): Per-service MaxRunning must persist the candidate service_id BEFORE driver.Create
// runs so concurrent creates cannot exceed a service's cap and cleanly spill over to the next service.
func TestConcurrentCreatesRespectPerServiceMaxRunningAndFailover(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "svc-cap-" + suffix, Slug: "svc-cap-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})

	threads := make([]protocol.Thread, 3)
	for i := range threads {
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: wsRow.ID, Title: fmt.Sprintf("svccap-%d", i), Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		threads[i] = th
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_ = store.DeleteThread(context.Background(), th.ID)
		})
	}

	svcA := "svc_cap_a_" + suffix
	svcB := "svc_cap_b_" + suffix
	baseA := fake.New(fake.Options{Record: true, TickEvery: time.Hour})
	baseB := fake.New(fake.Options{Record: true, TickEvery: time.Hour})
	t.Cleanup(baseA.Close)
	t.Cleanup(baseB.Close)

	var aCreates, bCreates atomic.Int32
	var persistedBeforeCreate atomic.Bool
	persistedBeforeCreate.Store(true)

	checkServiceIDPersisted := func(wantSvc string, spec sandbox.CreateSpec) {
		sbID := spec.Metadata["ton618.sandbox"]
		if sbID != "" {
			if row, err := store.GetCloudSandbox(context.Background(), sbID); err != nil || row.ServiceID != wantSvc {
				persistedBeforeCreate.Store(false)
			}
		}
		time.Sleep(80 * time.Millisecond)
	}

	drvA := &hookDriver{Driver: baseA, onCreate: func(_ context.Context, spec sandbox.CreateSpec) {
		aCreates.Add(1)
		checkServiceIDPersisted(svcA, spec)
	}}
	drvB := &hookDriver{Driver: baseB, onCreate: func(_ context.Context, spec sandbox.CreateSpec) {
		bCreates.Add(1)
		checkServiceIDPersisted(svcB, spec)
	}}

	for _, row := range []db.CloudServiceRow{
		{ID: svcA, Name: "cap-a-" + suffix, Provider: "fake", Enabled: true, Priority: 0, MaxRunning: 1, Source: "db", Config: json.RawMessage(`{}`)},
		{ID: svcB, Name: "cap-b-" + suffix, Provider: "fake", Enabled: true, Priority: 1, MaxRunning: 1, Source: "db", Config: json.RawMessage(`{}`)},
	} {
		if _, err := store.UpsertCloudService(ctx, row, false); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id IN ($1,$2)`, svcA, svcB)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id IN ($1,$2)`, svcA, svcB)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.MaxRunning = 5

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "svccap-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				switch row.ID {
				case svcA:
					return drvA, nil
				case svcB:
					return drvB, nil
				default:
					return nil, errors.New("other")
				}
			},
		},
		Billing: NoopBillingForTest{}, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount, unavailCount atomic.Int32
	for _, th := range threads {
		wg.Add(1)
		go func(th protocol.Thread) {
			defer wg.Done()
			<-start
			_, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
			if err == nil {
				okCount.Add(1)
				return
			}
			var ge *sandbox.GateError
			if errors.As(err, &ge) && ge.Code == protocol.CloudErrLimitReached {
				unavailCount.Add(1)
				return
			}
			t.Errorf("unexpected error for %s: %v", th.ID, err)
		}(th)
	}
	close(start)
	wg.Wait()

	if !persistedBeforeCreate.Load() {
		t.Fatal("expected candidate service_id to be persisted on cloud_sandboxes BEFORE driver.Create runs")
	}
	if aCreates.Load() != 1 || bCreates.Load() != 1 {
		t.Fatalf("driver Create counts: svcA=%d svcB=%d (want 1 each)", aCreates.Load(), bCreates.Load())
	}
	if okCount.Load() != 2 || unavailCount.Load() != 1 {
		t.Fatalf("results: ok=%d unavailable=%d (want ok=2 unavailable=1)", okCount.Load(), unavailCount.Load())
	}
}

// TON-272 (2a & 2b): TouchInteractive and Extend must guard with lockSandboxOp + CAS on running
// state (never overwriting ExpiresAt on paused/killed rows), and Extend must reject left <= 0.
func TestTouchInteractiveAndExtendSafetyAndMaxRunBound(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "clock-race-" + suffix, Slug: "clock-race-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "clock", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
		_ = store.DeleteThread(context.Background(), th.ID)
	})

	svcID := "svc_clk_" + suffix
	base := fake.New(fake.Options{Record: true, Clock: clock, TickEvery: time.Hour, MemoryPause: true})
	t.Cleanup(base.Close)

	var timeoutMu sync.Mutex
	var recordedTimeouts []time.Duration
	var setTimeoutHook func(ref string, timeout time.Duration)
	drv := &hookDriver{
		Driver: base,
		onSetTimeout: func(_ context.Context, ref string, timeout time.Duration) {
			timeoutMu.Lock()
			recordedTimeouts = append(recordedTimeouts, timeout)
			fn := setTimeoutHook
			timeoutMu.Unlock()
			if fn != nil {
				fn(ref, timeout)
			}
		},
	}

	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "clk-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAfter = 5 * time.Minute
	cfg.TurnLeaseTTL = 5 * time.Minute
	cfg.MaxRun = 30 * time.Minute
	cfg.PausedRetention = 24 * time.Hour
	cfg.ReconcileEvery = 30 * time.Second

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "clk-" + suffix, Clock: clock,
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

	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Sub-check 1: Simulate a cross-process Pause transitioning the row to 'paused' while
	// TouchInteractive is mid-SetTimeout. CAS must prevent TouchInteractive from overwriting
	// the paused row's retention ExpiresAt!
	pausedExp := clock().Add(cfg.PausedRetention)
	pausedAt := clock()
	timeoutMu.Lock()
	setTimeoutHook = func(string, time.Duration) {
		// Another server process paused the sandbox while SetTimeout was in flight.
		_, _ = store.TransitionCloudSandbox(ctx, st.Row.ID, -1, protocol.CloudSandboxPaused, db.CloudSandboxPatch{
			PausedAt:  &[]*time.Time{&pausedAt}[0],
			ExpiresAt: &[]*time.Time{&pausedExp}[0],
		}, nil)
	}
	timeoutMu.Unlock()

	if err := svc.TouchInteractive(ctx, st.Row.ID); err != nil {
		t.Fatalf("TouchInteractive on concurrently paused row returned err: %v", err)
	}
	timeoutMu.Lock()
	setTimeoutHook = nil
	timeoutMu.Unlock()

	gotPaused, err := store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotPaused.State != protocol.CloudSandboxPaused {
		t.Fatalf("state = %s, want paused", gotPaused.State)
	}
	if gotPaused.ExpiresAt == nil || !gotPaused.ExpiresAt.Equal(pausedExp) {
		t.Fatalf("TouchInteractive corrupted paused ExpiresAt: got=%v want=%v", gotPaused.ExpiresAt, pausedExp)
	}

	// Sub-check 2 (TON-272 2c): Manual Resume must set provider TTL to IdleAfter + idleGrace(),
	// NOT bare IdleAfter!
	timeoutMu.Lock()
	recordedTimeouts = nil
	timeoutMu.Unlock()

	resumed, err := svc.Resume(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
	if err != nil || resumed.State != protocol.CloudSandboxRunning {
		t.Fatalf("Resume: state=%s err=%v", resumed.State, err)
	}
	timeoutMu.Lock()
	resumeTimeouts := append([]time.Duration(nil), recordedTimeouts...)
	timeoutMu.Unlock()
	if len(resumeTimeouts) == 0 {
		t.Fatal("expected Resume to call SetTimeout on provider")
	}
	lastTTL := resumeTimeouts[len(resumeTimeouts)-1]
	if lastTTL <= cfg.IdleAfter {
		t.Fatalf("Resume set bare IdleAfter (%s) without +idleGrace(); got provider TTL=%s", cfg.IdleAfter, lastTTL)
	}

	// Sub-check 3: Simulate a concurrent Kill while Extend is mid-SetTimeout -> Extend must NOT
	// write a non-nil ExpiresAt onto the killed row and must return db.ErrConflict!
	killedAt := clock()
	timeoutMu.Lock()
	setTimeoutHook = func(string, time.Duration) {
		_, _ = store.TransitionCloudSandbox(ctx, st.Row.ID, -1, protocol.CloudSandboxKilled, db.CloudSandboxPatch{
			EndedAt:   &killedAt,
			ExpiresAt: &[]*time.Time{nil}[0],
		}, nil)
	}
	timeoutMu.Unlock()

	if _, err := svc.Extend(ctx, st.Row.ID, 15, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("Extend racing with Kill must return db.ErrConflict, got %v", err)
	}
	timeoutMu.Lock()
	setTimeoutHook = nil
	timeoutMu.Unlock()

	gotKilled, err := store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotKilled.State != protocol.CloudSandboxKilled || gotKilled.ExpiresAt != nil {
		t.Fatalf("Extend corrupted killed row: state=%s expiresAt=%v", gotKilled.State, gotKilled.ExpiresAt)
	}

	// Sub-check 4 (TON-272 2b): Extend must reject left <= 0 when MaxRun has elapsed!
	st2, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	advance(cfg.MaxRun + time.Minute)
	timeoutMu.Lock()
	recordedTimeouts = nil
	timeoutMu.Unlock()
	if _, err := svc.Extend(ctx, st2.Row.ID, 10, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("Extend past MaxRun (left <= 0) must return db.ErrConflict, got %v", err)
	}
	timeoutMu.Lock()
	for _, d := range recordedTimeouts {
		if d <= 0 {
			timeoutMu.Unlock()
			t.Fatalf("Extend called SetTimeout with non-positive duration %s", d)
		}
	}
	timeoutMu.Unlock()
}

// TON-272 (2d): ResumeForInteractive must acquire lockThread so concurrent Ensure and
// ResumeForInteractive on the same paused thread sandbox serialize cleanly without CAS conflict.
func TestResumeForInteractiveSerializesWithEnsureViaLockThread(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "rfi-lock-" + suffix, Slug: "rfi-lock-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "rfi", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
		_ = store.DeleteThread(context.Background(), th.ID)
	})

	svcID := "svc_rfi_" + suffix
	base := fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})
	t.Cleanup(base.Close)
	var connects atomic.Int32
	drv := &hookDriver{
		Driver: base,
		onConnect: func(context.Context, string, time.Duration) {
			connects.Add(1)
			time.Sleep(60 * time.Millisecond)
		},
	}
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "rfi-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAction = sandbox.IdlePause
	cfg.IdleAfter = time.Hour

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "rfi-" + suffix,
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

	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "request"); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var errEnsure, errRFI error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, errEnsure = svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	}()
	go func() {
		defer wg.Done()
		<-start
		_, errRFI = svc.ResumeForInteractive(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
	}()
	close(start)
	wg.Wait()

	if errEnsure != nil || errRFI != nil {
		t.Fatalf("concurrent Ensure + ResumeForInteractive must both succeed: errEnsure=%v errRFI=%v", errEnsure, errRFI)
	}
	got, err := store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != protocol.CloudSandboxRunning || got.ExecutionSeq != 2 {
		t.Fatalf("expected single clean resume (ExecutionSeq=2, state=running), got seq=%d state=%s", got.ExecutionSeq, got.State)
	}
}

// TON-272 (3): If bootstrap fails after driver.Create() succeeds (for both thread cold-starts and
// prebuilds), the freshly created sandbox must be immediately killed/retired so it does not leak
// billing, hold a MaxRunning slot, or pin the next turn to the broken sandbox/service.
func TestFailedBootstrapImmediatelyKillsSandboxAndFreesSlot(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "boot-leak-" + suffix, Slug: "boot-leak-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "boot", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
		_ = store.DeleteThread(context.Background(), th.ID)
	})

	svcID := "svc_boot_" + suffix
	drv := fake.New(fake.Options{Record: true, TickEvery: time.Hour})
	t.Cleanup(drv.Close)
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "boot-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	nd := &nodes{up: map[string]bool{}} // agent NEVER connects during first attempt!
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.MaxRunning = 1
	cfg.AgentWait = 180 * time.Millisecond

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "boot-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return drv, nil
			},
		},
		Billing: NoopBillingForTest{}, Tokens: tokens{}, Nodes: nd,
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// 1) Thread cold start fails during bootstrap (agent timeout).
	_, err = svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if !errors.Is(err, sandbox.ErrAgentTimeout) {
		t.Fatalf("expected ErrAgentTimeout on broken bootstrap, got %v", err)
	}
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.SandboxID == "" {
		t.Fatalf("expected GateError with SandboxID, got %v", err)
	}

	// Sandbox must be KILLED immediately in DB and at the provider, freeing MaxRunning!
	failedRow, err := store.GetCloudSandbox(ctx, ge.SandboxID)
	if err != nil {
		t.Fatal(err)
	}
	if failedRow.State != protocol.CloudSandboxKilled || failedRow.EndReason != protocol.CloudEndCreateFailed {
		t.Fatalf("failed bootstrap row must be killed/create_failed, got state=%s reason=%s", failedRow.State, failedRow.EndReason)
	}
	if list, _ := drv.List(ctx, sandbox.CallMeta{}, svc.Scope()); len(list) != 0 {
		t.Fatalf("provider still has %d leaked sandbox(es) after failed bootstrap: %+v", len(list), list)
	}
	if running := svc.Running(ctx, wsRow.ID); running != 0 {
		t.Fatalf("Running(ws) = %d after failed bootstrap, want 0", running)
	}

	// 2) Prebuild fails during bootstrap -> prebuild sandbox must also be killed immediately!
	svc.SetSetupRunner(&scrubRunner{})
	repo := "github.com/acme/bootpb-" + suffix
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: wsRow.ID, Name: "bootpb-" + suffix,
		TargetID: db.DefaultLocalTargetID, Cwd: "/tmp/bootpb-" + suffix, RepoURL: "https://" + repo + ".git",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })
	snapRow, err := svc.RebuildSnapshot(ctx, proj.ID, wsRow.ID, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		cur, gerr := store.GetCloudSnapshot(ctx, snapRow.ID)
		if gerr == nil && cur.Status == string(protocol.CloudSnapshotFailed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("prebuild did not fail in time: %+v", cur)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if list, _ := drv.List(ctx, sandbox.CallMeta{}, svc.Scope()); len(list) != 0 {
		t.Fatalf("provider still has %d leaked prebuild sandbox(es) after failed bootstrap: %+v", len(list), list)
	}
	if running := svc.Running(ctx, wsRow.ID); running != 0 {
		t.Fatalf("Running(ws) = %d after failed prebuild bootstrap, want 0", running)
	}

	// 3) Once agent connectivity recovers, the thread starts a FRESH sandbox cleanly (not pinned!).
	nd.mu.Lock()
	nd.up["*"] = true
	nd.mu.Unlock()
	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatalf("Ensure after recovery failed: %v", err)
	}
	if st.Row.ID == failedRow.ID {
		t.Fatalf("next turn was pinned to broken sandbox %s instead of starting fresh", failedRow.ID)
	}
}
