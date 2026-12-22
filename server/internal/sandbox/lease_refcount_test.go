package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// TON-217: s.leases is refcounted across concurrent turn holders (main + side threads) with one
// shared heartbeat goroutine. Early release by a second holder keeps Busy=true, keeps heartbeat
// alive, and does NOT set the provider idle timeout or update last_active_at; only the final
// 1 -> 0 release triggers idle timeout, clears busy_holder, and updates last_active_at.
func TestRefcountedHoldReleaseAndHeartbeat(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) {
		c.IdleAfter = 220 * time.Millisecond
		c.TurnLeaseTTL = 2 * time.Second
		c.TurnLeaseHeartbeat = 60 * time.Millisecond
		c.ReconcileEvery = 50 * time.Millisecond
	}, "a")

	st, err := e.svc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: e.ws,
		OwnerUserID: "u1",
		ThreadID:    e.thread.ID,
		Kind:        protocol.CloudSandboxKindThread,
		TurnID:      "trn_main",
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Holder 1 (main): 0 -> 1.
	releaseMain := e.svc.Hold(ctx, st, "trn_main", "trn_main")
	if !e.svc.Busy(st.Row.ID) || e.svc.ActiveHolders(st.Row.ID) != 1 {
		t.Fatalf("after main hold: busy=%v holders=%d, want true/1", e.svc.Busy(st.Row.ID), e.svc.ActiveHolders(st.Row.ID))
	}
	row1, err := e.store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil || row1.BusyHolder != "trn_main" || row1.LastActiveAt == nil {
		t.Fatalf("row after main hold: %+v err=%v", row1, err)
	}
	firstActiveAt := *row1.LastActiveAt

	// Wait a beat so timestamps differ if last_active_at were updated prematurely.
	time.Sleep(25 * time.Millisecond)

	// Holder 2 (side): 1 -> 2. Must NOT overwrite main's busy_holder or stop its heartbeat.
	releaseSide := e.svc.Hold(ctx, st, "trn_side", "trn_side")
	if !e.svc.Busy(st.Row.ID) || e.svc.ActiveHolders(st.Row.ID) != 2 {
		t.Fatalf("after side hold: busy=%v holders=%d, want true/2", e.svc.Busy(st.Row.ID), e.svc.ActiveHolders(st.Row.ID))
	}

	// Side finishes early: 2 -> 1. Must keep Busy=true, heartbeat alive, busy_holder="trn_main",
	// last_active_at untouched, and must NOT set the short IdleAfter timeout on the provider.
	releaseSide(ctx)
	// Calling releaseSide a second time must be an idempotent no-op (never decrement main's hold).
	releaseSide(ctx)

	if !e.svc.Busy(st.Row.ID) || e.svc.ActiveHolders(st.Row.ID) != 1 {
		t.Fatalf("after side early release: busy=%v holders=%d, want true/1", e.svc.Busy(st.Row.ID), e.svc.ActiveHolders(st.Row.ID))
	}
	rowAfterSide, err := e.store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatalf("GetCloudSandbox: %v", err)
	}
	if rowAfterSide.BusyHolder != "trn_main" {
		t.Fatalf("busy_holder after side early release = %q, want trn_main", rowAfterSide.BusyHolder)
	}
	if rowAfterSide.LastActiveAt == nil || !rowAfterSide.LastActiveAt.Equal(firstActiveAt) {
		t.Fatalf("last_active_at changed on 2->1 release: got %v want %v", rowAfterSide.LastActiveAt, firstActiveAt)
	}

	// Wait longer than IdleAfter and run Reconcile: main's heartbeat must keep the sandbox running
	// and extending ExpiresAt near TurnLeaseTTL (never paused/killed as idle).
	time.Sleep(320 * time.Millisecond)
	e.svc.Reconcile(ctx)
	rowStillRunning, err := e.store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatalf("GetCloudSandbox after IdleAfter: %v", err)
	}
	if rowStillRunning.State != protocol.CloudSandboxRunning || rowStillRunning.BusyHolder != "trn_main" {
		t.Fatalf("sandbox should still be running & held by main after side finished early: state=%s busy=%q", rowStillRunning.State, rowStillRunning.BusyHolder)
	}
	if rowStillRunning.ExpiresAt == nil || time.Until(*rowStillRunning.ExpiresAt) < 800*time.Millisecond {
		t.Fatalf("heartbeat stopped after side release: expires_at=%v (until=%v)", rowStillRunning.ExpiresAt, time.Until(*rowStillRunning.ExpiresAt))
	}

	// Now main releases: 1 -> 0. Must clear busy_holder, update last_active_at, set idle ExpiresAt.
	releaseMain(ctx)
	// Idempotent second call.
	releaseMain(ctx)

	if e.svc.Busy(st.Row.ID) || e.svc.ActiveHolders(st.Row.ID) != 0 {
		t.Fatalf("after main release: busy=%v holders=%d, want false/0", e.svc.Busy(st.Row.ID), e.svc.ActiveHolders(st.Row.ID))
	}
	rowDone, err := e.store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatalf("GetCloudSandbox after 1->0: %v", err)
	}
	if rowDone.BusyHolder != "" {
		t.Fatalf("busy_holder after 1->0 release = %q, want empty", rowDone.BusyHolder)
	}
	if rowDone.LastActiveAt == nil || !rowDone.LastActiveAt.After(firstActiveAt) {
		t.Fatalf("last_active_at should advance on 1->0 release: got %v, initial %v", rowDone.LastActiveAt, firstActiveAt)
	}
	if rowDone.ExpiresAt == nil || time.Until(*rowDone.ExpiresAt) > e.cfg.IdleAfter+100*time.Millisecond {
		t.Fatalf("idle ExpiresAt not set on 1->0 release: expires_at=%v (until=%v, IdleAfter=%v)", rowDone.ExpiresAt, time.Until(*rowDone.ExpiresAt), e.cfg.IdleAfter)
	}

	// Re-acquiring HoldChecked (0 -> 1) after a 1 -> 0 idle release must immediately refresh
	// ExpiresAt back to TurnLeaseTTL, and Pause must refuse with ErrConflict while busy.
	releaseAgain, err := e.svc.HoldChecked(ctx, st, "trn_reattach", "trn_reattach")
	if err != nil {
		t.Fatalf("HoldChecked reattach: %v", err)
	}
	rowReattach, err := e.store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil || rowReattach.ExpiresAt == nil || time.Until(*rowReattach.ExpiresAt) < 1*time.Second {
		t.Fatalf("HoldChecked 0->1 did not refresh ExpiresAt to TurnLeaseTTL: %+v err=%v", rowReattach, err)
	}
	if _, perr := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "user"); !errors.Is(perr, db.ErrConflict) {
		releaseAgain(ctx)
		t.Fatalf("Pause while busy: err=%v, want db.ErrConflict", perr)
	}
	if _, kerr := e.svc.Kill(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle); !errors.Is(kerr, db.ErrConflict) {
		releaseAgain(ctx)
		t.Fatalf("idle Kill while busy: err=%v, want db.ErrConflict", kerr)
	}
	releaseAgain(ctx)

	// Once released, Pause succeeds, and HoldChecked on a paused sandbox fails with db.ErrConflict
	// without setting Busy=true or writing BusyHolder.
	if _, perr := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, "user"); perr != nil {
		t.Fatalf("Pause when idle: %v", perr)
	}
	if _, herr := e.svc.HoldChecked(ctx, st, "trn_on_paused", "trn_on_paused"); !errors.Is(herr, db.ErrConflict) {
		t.Fatalf("HoldChecked on paused sandbox: err=%v, want db.ErrConflict", herr)
	}
	if e.svc.Busy(st.Row.ID) {
		t.Fatal("Busy must remain false on a paused sandbox")
	}
	if pausedRow, err := e.store.GetCloudSandbox(ctx, st.Row.ID); err != nil || pausedRow.BusyHolder != "" {
		t.Fatalf("paused row must keep empty BusyHolder: %+v err=%v", pausedRow, err)
	}
}

// TON-217: when the main turn finishes BEFORE a concurrent side turn, busy_holder hands off to
// the remaining side turn and the sandbox stays busy until the side turn finishes.
func TestRefcountedMainFinishesBeforeSide(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) {
		c.IdleAfter = 250 * time.Millisecond
		c.TurnLeaseTTL = 2 * time.Second
		c.TurnLeaseHeartbeat = 60 * time.Millisecond
	}, "a")

	st, err := e.svc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: e.ws,
		OwnerUserID: "u1",
		ThreadID:    e.thread.ID,
		Kind:        protocol.CloudSandboxKindThread,
		TurnID:      "trn_main",
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	releaseMain := e.svc.Hold(ctx, st, "trn_main", "trn_main")
	releaseSide := e.svc.Hold(ctx, st, "trn_side", "trn_side")

	// Main finishes first: side still holds the sandbox.
	releaseMain(ctx)
	if !e.svc.Busy(st.Row.ID) || e.svc.ActiveHolders(st.Row.ID) != 1 {
		t.Fatalf("after main early release: busy=%v holders=%d, want true/1", e.svc.Busy(st.Row.ID), e.svc.ActiveHolders(st.Row.ID))
	}
	row, err := e.store.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil {
		t.Fatalf("GetCloudSandbox: %v", err)
	}
	if row.BusyHolder != "trn_side" {
		t.Fatalf("busy_holder should hand off to remaining holder trn_side, got %q", row.BusyHolder)
	}

	// Side finishes later: 1 -> 0 clears busy.
	releaseSide(ctx)
	if e.svc.Busy(st.Row.ID) || e.svc.ActiveHolders(st.Row.ID) != 0 {
		t.Fatalf("after final release: busy=%v holders=%d, want false/0", e.svc.Busy(st.Row.ID), e.svc.ActiveHolders(st.Row.ID))
	}
	row, _ = e.store.GetCloudSandbox(ctx, st.Row.ID)
	if row.BusyHolder != "" {
		t.Fatalf("busy_holder after final release = %q, want empty", row.BusyHolder)
	}
}

// TON-217: concurrent cold starts for the same owner thread ID (main + side starting at the
// exact same instant) are serialized so exactly ONE sandbox is created and shared by all callers.
func TestConcurrentEnsureColdStartCreatesOneSandbox(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil, "a")

	const callers = 4
	start := make(chan struct{})
	results := make([]*sandbox.Started, callers)
	errs := make([]error, callers)

	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = e.svc.Ensure(ctx, sandbox.StartRequest{
				WorkspaceID: e.ws,
				OwnerUserID: "u1",
				ThreadID:    e.thread.ID,
				Kind:        protocol.CloudSandboxKindThread,
				TurnID:      "trn_concurrent",
			})
		}(i)
	}
	close(start)
	wg.Wait()

	var wantID string
	reusedCount := 0
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d Ensure failed: %v", i, errs[i])
		}
		if results[i] == nil {
			t.Fatalf("caller %d returned nil Started", i)
		}
		if wantID == "" {
			wantID = results[i].Row.ID
		} else if results[i].Row.ID != wantID {
			t.Fatalf("caller %d got sandbox %s, want shared %s", i, results[i].Row.ID, wantID)
		}
		if results[i].Reused {
			reusedCount++
		}
	}
	if reusedCount != callers-1 {
		t.Fatalf("reused count = %d, want %d (exactly 1 cold create + %d reuses)", reusedCount, callers-1, callers-1)
	}
	rows, _, err := e.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.ws, ThreadID: e.thread.ID, Limit: 10})
	if err != nil {
		t.Fatalf("ListCloudSandboxes: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("cloud_sandboxes rows for owner thread = %d, want 1", len(rows))
	}
}

type noPauseDriver struct {
	sandbox.Driver
}

func (d noPauseDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Pause = false
	return c
}

type countWorkSaver struct {
	mu    sync.Mutex
	calls int
}

func (w *countWorkSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SaveResult, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	return sandbox.SaveResult{State: protocol.CloudSaveSaved, Branch: "ton618/wip", Commit: "abc1234"}, nil
}

// TON-213 x TON-217 risk #3: POST /pause on a provider without pause falls back to Kill(..., user, CloudEndIdle).
// When the sandbox is busy with an active turn, Pause/Kill must return db.ErrConflict BEFORE running
// the save so WIP commit/capture never runs against the live checkout mid-turn.
func TestBusyUserPauseFallbackKillNeverSavesWorkMidTurn(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil, "a")
	var svcRow db.CloudServiceRow
	var err error
	for id := range e.drivers {
		svcRow, err = e.store.GetCloudService(ctx, id)
		break
	}
	if err != nil {
		t.Fatalf("GetCloudService: %v", err)
	}
	noPauseSvc := sandbox.New(sandbox.Options{
		Store:  e.store,
		Config: e.cfg,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if d, ok := e.drivers[row.ID]; ok {
					return noPauseDriver{Driver: d}, nil
				}
				return nil, errors.New("not a test service")
			},
		},
		Billing:     e.bill,
		Tokens:      tokens{},
		Nodes:       &nodes{up: map[string]bool{"*": true}},
		Scope:       svcRow.Name,
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := noPauseSvc.LoadServices(ctx); err != nil {
		t.Fatalf("LoadServices: %v", err)
	}
	ws := &countWorkSaver{}
	noPauseSvc.SetWorkSaver(ws)

	st, err := noPauseSvc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: e.ws,
		OwnerUserID: "u1",
		ThreadID:    e.thread.ID,
		Kind:        protocol.CloudSandboxKindThread,
		TurnID:      "trn_busy",
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	release := noPauseSvc.Hold(ctx, st, "trn_busy", "trn_busy")
	defer release(ctx)

	_, err = noPauseSvc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"}, protocol.CloudEndRequest)
	if !errors.Is(err, db.ErrConflict) {
		t.Fatalf("Pause on busy no-pause sandbox err = %v, want db.ErrConflict", err)
	}
	ws.mu.Lock()
	calls := ws.calls
	ws.mu.Unlock()
	if calls != 0 {
		t.Fatalf("SaveWork called %d times on refused busy kill, want 0", calls)
	}
}
