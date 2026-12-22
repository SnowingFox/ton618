package api

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// cutThread is a thread of the fixture's team whose turn, sent by sender, a restart cut.
func (f *sharingFixture) cutThread(th protocol.Thread, sender string) protocol.TurnRecord {
	f.t.Helper()
	tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", UserID: sender, Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning})
	if err != nil {
		f.t.Fatal(err)
	}
	if tr, err = f.store.UpdateTurnStatus(f.ctx, tr.ID, protocol.TurnStatusCancelled, turn.ServerRestartedCode, turn.ServerRestartedMessage, nil); err != nil {
		f.t.Fatal(err)
	}
	return tr
}

// connect puts a real daemon connection behind the team's device.
func (f *sharingFixture) connect() {
	f.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.srv.nodeHub.HandleNodeWS))
	f.t.Cleanup(srv.Close)
	ctx, stop := context.WithCancel(context.Background())
	client := node.NewDaemonClient(node.DaemonConfig{ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http"), NodeID: "node-" + f.teamWS.ID, WorkspaceID: f.teamWS.ID, Kind: "daemon", Logger: log.New(io.Discard, "", 0)})
	done := make(chan struct{})
	go func() { defer close(done); _ = client.RunWithReconnect(ctx) }()
	f.t.Cleanup(func() { stop(); <-done })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, ok := f.srv.nodeHub.GetNode("node-" + f.teamWS.ID); ok {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatal("the device did not connect")
		}
	}
}

func TestContinueWaitsUntilTheDeviceIsBackAndSettled(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.continues.Store(true)
	th := f.thread("workspace", false)
	cut := f.cutThread(th, f.creator.ID)
	if ready, err := f.srv.checkContinue(f.ctx, th, cut); ready || err != nil {
		t.Fatalf("the device is away: ready = %v, %v", ready, err)
	}
	f.connect()
	if ready, err := f.srv.checkContinue(f.ctx, th, cut); ready || err != nil {
		t.Fatalf("its daemon may still stop the old agent: ready = %v, %v", ready, err)
	}
	settled := deviceSettled
	deviceSettled = 0
	t.Cleanup(func() { deviceSettled = settled })
	if ready, err := f.srv.checkContinue(f.ctx, th, cut); !ready || err != nil {
		t.Fatalf("ready = %v, %v", ready, err)
	}
}

func TestContinueRespectsPeopleAndLimits(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.continues.Store(true)
	settled := deviceSettled
	deviceSettled = 0
	t.Cleanup(func() { deviceSettled = settled })
	f.connect()
	th, captain := f.thread("workspace", false), f.thread("workspace", true)
	refused := func(what string, th protocol.Thread, cut protocol.TurnRecord, says string) {
		t.Helper()
		if ready, err := f.srv.checkContinue(f.ctx, th, cut); ready || err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: ready = %v, %v", what, ready, err)
		}
	}

	if ready, err := f.srv.checkContinue(f.ctx, captain, f.cutThread(captain, "")); !ready || err != nil {
		t.Fatalf("a captain: ready = %v, %v", ready, err)
	}
	for f.srv.coordinator.CanAutoWakeCaptain(f.ctx, captain.ID) {
		f.srv.coordinator.CountAutoWake(captain.ID)
	}
	refused("a captain at its wake limit", captain, f.cutThread(captain, ""), "not woken")

	cut := f.cutThread(th, f.creator.ID)
	t.Cleanup(func() { _, _ = f.srv.coordinator.ResumeTurns(context.Background(), "test") })
	if _, err := f.srv.coordinator.HoldTurns(f.ctx, "test", 5); err != nil {
		t.Fatal(err)
	}
	if ready, err := f.srv.checkContinue(f.ctx, th, cut); ready || err != nil {
		t.Errorf("while turns are held it waits: ready = %v, %v", ready, err)
	}
	if _, err := f.srv.coordinator.ResumeTurns(f.ctx, "test"); err != nil {
		t.Fatal(err)
	}

	f.srv.continues.Store(false)
	refused("switched off", th, cut, "switched off")
}

// The person whose turn was cut has left the workspace. Nobody else is asked in their name, and a
// turn without a sender ran as the thread's creator.
func TestContinueNeverRunsAsSomeoneWhoLeft(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.continues.Store(true)
	settled := deviceSettled
	deviceSettled = 0
	t.Cleanup(func() { deviceSettled = settled })
	f.connect()
	svc := automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}})
	f.srv.SetAutomations(svc)
	for name, sender := range map[string]string{"their own message": f.editor.ID, "a crew update": ""} {
		th := f.thread("workspace", false)
		if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET created_by_user_id = $2 WHERE id = $1`, th.ID, f.editor.ID); err != nil {
			t.Fatal(err)
		}
		cut := f.cutThread(th, sender)
		if n, err := f.store.PlanContinues(f.ctx, []string{cut.ID}, automations.ContinueMessage, time.Now()); err != nil || n != 1 {
			t.Fatalf("%s: planned %d, %v", name, n, err)
		}
	}
	if err := f.store.RemoveWorkspaceMember(f.ctx, f.teamWS.ID, f.editor.ID, f.creator.ID); err != nil {
		t.Fatal(err)
	}
	svc.Tick(f.ctx)
	rows, err := f.store.ListWakeups(f.ctx, db.WakeupFilter{WorkspaceID: f.teamWS.ID, Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range rows {
		turns, err := f.store.ListTurns(f.ctx, w.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		if w.Status != protocol.WakeupFailed || len(turns) != 1 {
			t.Errorf("wake-up is %s %q, the thread has %d turns", w.Status, w.Error, len(turns))
		}
	}
	if len(rows) != 2 {
		t.Fatalf("%d wake-ups", len(rows))
	}
}
