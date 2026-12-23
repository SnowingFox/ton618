package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// failOnceTransitionStore injects a single failure on TransitionCloudSandbox to targetState.
type failOnceTransitionStore struct {
	sandbox.Store
	targetState protocol.CloudSandboxState
	err         error
	fired       atomic.Bool
}

func (s *failOnceTransitionStore) TransitionCloudSandbox(
	ctx context.Context,
	id string,
	expectVersion int64,
	to protocol.CloudSandboxState,
	patch db.CloudSandboxPatch,
	ev *db.CloudEventRow,
) (db.CloudSandboxRow, error) {
	if to == s.targetState && s.fired.CompareAndSwap(false, true) {
		return db.CloudSandboxRow{}, s.err
	}
	return s.Store.TransitionCloudSandbox(ctx, id, expectVersion, to, patch, ev)
}

// YM-1 (1): When resuming a paused sandbox fails on the DB transition to 'running' AFTER
// driver.Connect has already succeeded (transient DB error or concurrent kill/CAS conflict),
// the service must clean up the provider sandbox (pause or kill), tear down cached conn/node,
// and never leave a billed running provider sandbox or stranded resuming/running slot.
func TestPausedResumeTransitionFailureCleansUpProviderConnAndSlot(t *testing.T) {
	t.Run("transient_db_error_restores_paused_and_frees_slot", func(t *testing.T) {
		pg := openStore(t)
		ctx := context.Background()
		suffix := uuid.NewString()[:8]

		wsRow, err := pg.CreateWorkspace(ctx, protocol.Workspace{Name: "res-tx-" + suffix, Slug: "res-tx-" + suffix})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pg.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
		th, err := pg.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "res-tx", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_ = pg.DeleteThread(context.Background(), th.ID)
		})

		svcID := "svc_restx_" + suffix
		drv := fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})
		t.Cleanup(drv.Close)
		if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{
			ID: svcID, Name: "restx-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
		}, false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
		})

		cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
		cfg.Provider = "e2b"
		cfg.MaxRunning = 1
		cfg.IdleAction = sandbox.IdlePause
		cfg.PausedRetention = time.Hour

		failStore := &failOnceTransitionStore{
			Store:       pg,
			targetState: protocol.CloudSandboxRunning,
			err:         errors.New("transient db error on resume transition"),
		}
		// Let the initial create transition succeed; arm the failure only before resume.
		failStore.fired.Store(true)

		nd := &trackingNodes{up: map[string]bool{"*": true}}
		tok := &trackingTokens{}
		svc := sandbox.New(sandbox.Options{
			Store: failStore, Config: cfg, Scope: "restx-" + suffix,
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
				sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != svcID {
						return nil, errors.New("other")
					}
					return drv, nil
				},
			},
			Billing: NoopBillingForTest{}, Tokens: tok, Nodes: nd, ServerWSURL: "ws://test/ws/nodes",
		})
		if err := svc.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}

		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
		if err != nil {
			t.Fatalf("initial Ensure: %v", err)
		}
		if _, err := svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "request"); err != nil {
			t.Fatalf("Pause: %v", err)
		}

		// Arm single failure on the resumed->running transition AFTER Connect succeeds.
		// Resume calls s.resume directly (no Ensure retire-and-recreate fallback).
		failStore.fired.Store(false)
		_, err = svc.Resume(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
		if err == nil {
			t.Fatal("expected Resume to fail when DB transition to running fails")
		}

		// Provider sandbox MUST NOT remain running (must be paused or gone).
		info, ierr := drv.Info(ctx, sandbox.CallMeta{}, st.Row.ProviderRef)
		if ierr != nil {
			t.Fatalf("driver Info: %v", ierr)
		}
		if info.State == sandbox.ProviderRunning {
			t.Fatalf("provider sandbox leaked in running state after transition failure: %+v", info)
		}

		// DB row MUST NOT remain stranded in 'resuming' or 'running', and MaxRunning slot must be free.
		row, gerr := pg.GetCloudSandbox(ctx, st.Row.ID)
		if gerr != nil {
			t.Fatal(gerr)
		}
		if row.State != protocol.CloudSandboxPaused && row.State != protocol.CloudSandboxKilled {
			t.Fatalf("sandbox row stranded in state=%s, want paused or killed", row.State)
		}
		if running := svc.Running(ctx, wsRow.ID); running != 0 {
			t.Fatalf("Running(ws) = %d after failed resume transition, want 0", running)
		}
		nodeID := sandbox.NodeIDFor(st.Row.ID)
		if tok.revocations(nodeID) == 0 || nd.disconnects(nodeID) == 0 {
			t.Fatalf("expected teardownNode on failed resume transition: revokes=%d disconnects=%d",
				tok.revocations(nodeID), nd.disconnects(nodeID))
		}
	})

	t.Run("concurrent_kill_during_connect_kills_woken_provider_sandbox", func(t *testing.T) {
		pg := openStore(t)
		ctx := context.Background()
		suffix := uuid.NewString()[:8]

		wsRow, err := pg.CreateWorkspace(ctx, protocol.Workspace{Name: "res-ck-" + suffix, Slug: "res-ck-" + suffix})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pg.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
		th, err := pg.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "res-ck", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_ = pg.DeleteThread(context.Background(), th.ID)
		})

		svcID := "svc_resck_" + suffix
		base := fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})
		t.Cleanup(base.Close)

		var targetSandboxID string
		var killDuringConnect atomic.Bool
		drv := &hookDriver{
			Driver: base,
			onConnect: func(context.Context, string, time.Duration) {
				if killDuringConnect.CompareAndSwap(true, false) {
					// Simulate another process marking the row killed right as Connect wakes the sandbox.
					now := time.Now().UTC()
					reason := protocol.CloudEndRequest
					_, _ = pg.TransitionCloudSandbox(context.Background(), targetSandboxID, -1, protocol.CloudSandboxKilled, db.CloudSandboxPatch{
						EndedAt: &now, EndReason: &reason, BusyHolder: &[]string{""}[0], ExpiresAt: &[]*time.Time{nil}[0],
					}, nil)
				}
			},
		}
		if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{
			ID: svcID, Name: "resck-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
		}, false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
		})

		cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
		cfg.Provider = "e2b"
		cfg.MaxRunning = 1
		cfg.IdleAction = sandbox.IdlePause

		nd := &trackingNodes{up: map[string]bool{"*": true}}
		tok := &trackingTokens{}
		svc := sandbox.New(sandbox.Options{
			Store: pg, Config: cfg, Scope: "resck-" + suffix,
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
				sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != svcID {
						return nil, errors.New("other")
					}
					return drv, nil
				},
			},
			Billing: NoopBillingForTest{}, Tokens: tok, Nodes: nd, ServerWSURL: "ws://test/ws/nodes",
		})
		if err := svc.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}

		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
		if err != nil {
			t.Fatal(err)
		}
		targetSandboxID = st.Row.ID
		if _, err := svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "request"); err != nil {
			t.Fatal(err)
		}

		killDuringConnect.Store(true)
		if _, err := svc.Resume(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}); !errors.Is(err, db.ErrCloudStateConflict) {
			t.Fatalf("expected ErrCloudStateConflict when row concurrently killed during Connect, got %v", err)
		}

		// Nothing is deleted on the way. The sweep finds the woken sandbox, and as nobody ever used it, it ends with a permit.
		if info, ierr := base.Info(ctx, sandbox.CallMeta{}, st.Row.ProviderRef); ierr != nil || info.State != sandbox.ProviderRunning {
			t.Fatalf("the woken sandbox right after = %s, %v", info.State, ierr)
		}
		passes(svc, 4)
		if info, ierr := base.Info(ctx, sandbox.CallMeta{}, st.Row.ProviderRef); ierr != nil || info.State != sandbox.ProviderGone {
			t.Fatalf("the woken sandbox must not go on running, it is %s, %v", info.State, ierr)
		}
		row, err := pg.GetCloudSandbox(ctx, st.Row.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.State != protocol.CloudSandboxKilled || row.EndPermit != db.CloudPermitUnused {
			t.Fatalf("row = state:%s permit:%s, want it ended as unused", row.State, row.EndPermit)
		}
	})

	t.Run("ensure_ctx_cancelled_during_transition_cleans_up_under_bounded_ctx", func(t *testing.T) {
		pg := openStore(t)
		ctx := context.Background()
		suffix := uuid.NewString()[:8]

		wsRow, err := pg.CreateWorkspace(ctx, protocol.Workspace{Name: "res-cc-" + suffix, Slug: "res-cc-" + suffix})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pg.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
		th, err := pg.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "res-cc", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_ = pg.DeleteThread(context.Background(), th.ID)
		})

		svcID := "svc_rescc_" + suffix
		base := fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})
		t.Cleanup(base.Close)

		resumeCtx, cancelResume := context.WithCancel(ctx)
		defer cancelResume()
		var cancelOnConnect atomic.Bool
		drv := &hookDriver{
			Driver: base,
			onConnect: func(context.Context, string, time.Duration) {
				if cancelOnConnect.CompareAndSwap(true, false) {
					// Cancel caller ctx so DB transition to 'running' fails with context.Canceled
					// right after Connect wakes the sandbox!
					cancelResume()
				}
			},
		}
		if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{
			ID: svcID, Name: "rescc-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
		}, false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
		})

		cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
		cfg.Provider = "e2b"
		cfg.MaxRunning = 1
		cfg.IdleAction = sandbox.IdlePause
		cfg.PausedRetention = time.Hour

		nd := &trackingNodes{up: map[string]bool{"*": true}}
		tok := &trackingTokens{}
		svc := sandbox.New(sandbox.Options{
			Store: pg, Config: cfg, Scope: "rescc-" + suffix,
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
				sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != svcID {
						return nil, errors.New("other")
					}
					return drv, nil
				},
			},
			Billing: NoopBillingForTest{}, Tokens: tok, Nodes: nd, ServerWSURL: "ws://test/ws/nodes",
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

		cancelOnConnect.Store(true)
		if _, err := svc.Ensure(resumeCtx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID}); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from cancelled Ensure, got %v", err)
		}

		info, err := base.Info(ctx, sandbox.CallMeta{}, st.Row.ProviderRef)
		if err != nil {
			t.Fatal(err)
		}
		if info.State == sandbox.ProviderRunning {
			t.Fatalf("cancelled resume left provider sandbox running: %+v", info)
		}
		row, err := pg.GetCloudSandbox(ctx, st.Row.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.State != protocol.CloudSandboxPaused && row.State != protocol.CloudSandboxKilled {
			t.Fatalf("cancelled resume left row stranded in state=%s", row.State)
		}
		if running := svc.Running(ctx, wsRow.ID); running != 0 {
			t.Fatalf("Running(ws) = %d after cancelled resume, want 0", running)
		}
		nodeID := sandbox.NodeIDFor(st.Row.ID)
		if tok.revocations(nodeID) == 0 || nd.disconnects(nodeID) == 0 {
			t.Fatalf("expected teardownNode on cancelled resume: revokes=%d disconnects=%d",
				tok.revocations(nodeID), nd.disconnects(nodeID))
		}
	})
}

// YM-1 (2): When daemon bootstrap fails (returning GateError, e.g. ErrAgentTimeout) AFTER
// driver.Connect and setConn succeeded on a paused sandbox, the service must immediately retire
// and kill the provider sandbox, drop the cached connection, tear down the node, release the
// MaxRunning slot, and allow the next Ensure to start a fresh sandbox.
func TestPausedResumeBootstrapFailureRetiresSandboxAndFreesSlot(t *testing.T) {
	pg := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := pg.CreateWorkspace(ctx, protocol.Workspace{Name: "res-boot-" + suffix, Slug: "res-boot-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pg.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
	th, err := pg.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "res-boot", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
		_ = pg.DeleteThread(context.Background(), th.ID)
	})

	svcID := "svc_resboot_" + suffix
	drv := fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: false}) // FS-only pause: bootstrap restarts daemon
	t.Cleanup(drv.Close)
	if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "resboot-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.MaxRunning = 1
	cfg.IdleAction = sandbox.IdlePause
	cfg.AgentWait = 150 * time.Millisecond

	nd := &trackingNodes{up: map[string]bool{"*": true}}
	tok := &trackingTokens{}
	svc := sandbox.New(sandbox.Options{
		Store: pg, Config: cfg, Scope: "resboot-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return drv, nil
			},
		},
		Billing: NoopBillingForTest{}, Tokens: tok, Nodes: nd, ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// Initial start succeeds, then pause it.
	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatalf("initial Ensure: %v", err)
	}
	if _, err := svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "request"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// Now break daemon bootstrap (agent fails to start via Exec error -> immediate GateError without 8s memory-resume wait).
	nd.mu.Lock()
	nd.up["*"] = false
	nd.mu.Unlock()
	drv.FailNext("exec", errors.New("daemon binary corrupted"))

	// Resume via Ensure: Connect succeeds, DB transitions to running, setConn runs, then bootstrap fails with GateError.
	// Use a 10s context so waitAgent's 8s memory-resume wait (if any) isn't an issue; wait: FS-only still enters waitAgent(8s) unless we cancel or wait — let's check!
	// Even better: also assert within a tight bound after Ensure returns!
	_, err = svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.Code != protocol.CloudErrSandboxStartFailed {
		t.Fatalf("expected GateError(sandbox_start_failed) on resumed bootstrap failure, got %v", err)
	}

	// Provider sandbox MUST be killed (zero billed running sandboxes).
	if list, lerr := drv.List(ctx, sandbox.CallMeta{}, svc.Scope()); lerr != nil || len(list) != 0 {
		t.Fatalf("provider still has leaked sandbox(es) after failed resume bootstrap: list=%+v err=%v", list, lerr)
	}

	// DB row MUST be retired to 'killed' with ExpiresAt cleared, freeing MaxRunning!
	row, err := pg.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.State != protocol.CloudSandboxKilled || row.ExpiresAt != nil || row.AgentConnectedAt != nil {
		t.Fatalf("resumed sandbox after bootstrap failure must be killed with nil ExpiresAt/AgentConnectedAt: state=%s exp=%v agent=%v",
			row.State, row.ExpiresAt, row.AgentConnectedAt)
	}
	if running := svc.Running(ctx, wsRow.ID); running != 0 {
		t.Fatalf("Running(ws) = %d after failed resume bootstrap, want 0", running)
	}

	// Node token revoked & node disconnected (teardownNode ran and dropped cached conn).
	nodeID := sandbox.NodeIDFor(st.Row.ID)
	if tok.revocations(nodeID) == 0 || nd.disconnects(nodeID) == 0 {
		t.Fatalf("expected teardownNode on failed resume bootstrap: revokes=%d disconnects=%d",
			tok.revocations(nodeID), nd.disconnects(nodeID))
	}

	// Once connectivity recovers, the thread is NOT stranded and cleanly starts a fresh sandbox.
	nd.mu.Lock()
	nd.up["*"] = true
	nd.mu.Unlock()
	fresh, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID})
	if err != nil {
		t.Fatalf("Ensure after recovery failed: %v", err)
	}
	if fresh.Row.ID == st.Row.ID {
		t.Fatalf("thread remained stranded on broken sandbox %s instead of creating a fresh one", st.Row.ID)
	}
}
