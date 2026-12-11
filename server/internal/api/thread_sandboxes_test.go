package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Per-thread sandboxes: every cloud thread runs on its own machine, bound by machines.thread_id.

func createCloudThread(t *testing.T, srv *Server, body map[string]any) (protocol.Thread, machines.Machine) {
	t.Helper()
	body["runOn"] = "cloud"
	rec := machinesDoJSON(t, srv.Router(), http.MethodPost, "/api/threads", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create cloud thread: %d %s", rec.Code, rec.Body.String())
	}
	var th protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &th)
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
	m, err := srv.db.GetMachineByThread(context.Background(), th.ID)
	if err != nil {
		t.Fatalf("cloud thread %s has no sandbox: %v", th.ID, err)
	}
	t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), m.ID) })
	return th, m
}

func waitMachineDeleted(t *testing.T, srv *Server, id string) machines.Machine {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, err := srv.db.GetMachine(context.Background(), id)
		if err != nil {
			t.Fatalf("get machine %s: %v", id, err)
		}
		if m.State == machines.StateDeleted {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatalf("machine %s not deleted (state %s)", id, m.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCreateCloudThreadGetsItsOwnSandbox(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)

	th, m := createCloudThread(t, srv, map[string]any{"title": "Fix the login flow"})
	if m.ThreadID != th.ID {
		t.Fatalf("machines.thread_id = %q, want %q", m.ThreadID, th.ID)
	}
	if th.TargetID != m.TargetID || th.TargetID == "" {
		t.Fatalf("thread target %q, want its sandbox target %q", th.TargetID, m.TargetID)
	}
	if m.State != machines.StateSleeping {
		t.Fatalf("a new sandbox sleeps until the first turn, got %s", m.State)
	}
	if m.Name != "Fix the login flow" {
		t.Fatalf("sandbox name %q, want the thread title", m.Name)
	}
	if m.Size != "small" && m.Size != machines.DefaultSize {
		t.Fatalf("sandbox size %q", m.Size)
	}
	ids, err := srv.db.ListThreadIDsForMachine(context.Background(), m.ID)
	if err != nil || len(ids) != 1 || ids[0] != th.ID {
		t.Fatalf("sandbox threads %v (%v): want only %s", ids, err, th.ID)
	}

	// Two cloud threads never share a sandbox; an untitled one is named "Cloud sandbox".
	th2, m2 := createCloudThread(t, srv, map[string]any{"machineSize": "small"})
	if m2.ID == m.ID || th2.TargetID == th.TargetID {
		t.Fatalf("second cloud thread reused the first sandbox: %s / %s", m2.ID, th2.TargetID)
	}
	if m2.Name != lifecycle.DefaultSandboxName || m2.Size != "small" {
		t.Fatalf("untitled sandbox: name %q size %q", m2.Name, m2.Size)
	}

	// The list carries the thread's title and last activity.
	rec := machinesDoJSON(t, srv.Router(), http.MethodGet, "/api/machines", nil)
	var list []lifecycle.MachineDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	found := false
	for _, d := range list {
		if d.ID == m.ID {
			found = true
			if d.ThreadTitle != "Fix the login flow" || d.ThreadLastActivityAt == nil || d.ThreadID != th.ID {
				t.Fatalf("list row thread fields: title %q activity %v thread %q", d.ThreadTitle, d.ThreadLastActivityAt, d.ThreadID)
			}
		}
	}
	if !found {
		t.Fatalf("sandbox %s missing from GET /api/machines", m.ID)
	}
}

func TestCreateThreadRejectsMachineID(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)
	other := testSandbox(t, srv, "someone-elses", "")
	rec := machinesDoJSON(t, srv.Router(), http.MethodPost, "/api/threads", map[string]any{"machineId": other.ID, "title": "x"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("machineId on create: %d %s", rec.Code, rec.Body.String())
	}
	var body struct{ Code, Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Code != "validation_error" || body.Error != errMachineIDOnCreate {
		t.Fatalf("machineId on create body: %+v", body)
	}
}

func TestPatchThreadRunOnCloudAndForeignMachine(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)
	ctx := context.Background()
	h := srv.Router()

	local, err := srv.db.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "moves to cloud", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), local.ID) })

	// Another thread's sandbox is refused, by machine id and by its target.
	otherThread, otherBox := createCloudThread(t, srv, map[string]any{"title": "owner"})
	for _, patch := range []map[string]any{{"machineId": otherBox.ID}, {"targetId": otherThread.TargetID}} {
		rec := machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+local.ID, patch)
		if rec.Code != http.StatusConflict || !bytes.Contains(rec.Body.Bytes(), []byte("machine_in_use")) {
			t.Fatalf("PATCH %v onto another thread's sandbox: %d %s", patch, rec.Code, rec.Body.String())
		}
	}

	// runOn cloud: the thread gets its own sandbox.
	rec := machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+local.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH runOn cloud: %d %s", rec.Code, rec.Body.String())
	}
	var moved protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &moved)
	own, err := srv.db.GetMachineByThread(ctx, local.ID)
	if err != nil {
		t.Fatalf("no sandbox after runOn cloud: %v", err)
	}
	t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), own.ID) })
	if own.ID == otherBox.ID || moved.TargetID != own.TargetID || own.ThreadID != local.ID {
		t.Fatalf("runOn cloud: sandbox %+v thread target %q", own, moved.TargetID)
	}
	// Its own machine id is accepted (a no-op move onto the same sandbox).
	if rec := machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+local.ID, map[string]any{"machineId": own.ID}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH own machineId: %d %s", rec.Code, rec.Body.String())
	}
	if rec := machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+local.ID, map[string]any{"runOn": "moon"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH runOn moon: %d", rec.Code)
	}
}

func TestArchiveAndDeleteThreadDeleteItsSandbox(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)
	h := srv.Router()

	archived, box := createCloudThread(t, srv, map[string]any{"title": "archive me"})
	bystander, otherBox := createCloudThread(t, srv, map[string]any{"title": "keep me"})

	rec := machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+archived.ID, map[string]any{"archived": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("archive: %d %s", rec.Code, rec.Body.String())
	}
	waitMachineDeleted(t, srv, box.ID)
	if m, err := srv.db.GetMachine(context.Background(), otherBox.ID); err != nil || m.State == machines.StateDeleted {
		t.Fatalf("archiving one thread touched another thread's sandbox: %+v %v", m, err)
	}

	rec = machinesDoJSON(t, h, http.MethodDelete, "/api/threads/"+bystander.ID, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete thread: %d %s", rec.Code, rec.Body.String())
	}
	waitMachineDeleted(t, srv, otherBox.ID)
}

// TestEnsureThreadSandboxesMovesSharedThreads: a thread still on another thread's machine
// (shared machines before migration 023) gets its own sleeping sandbox at startup.
func TestEnsureThreadSandboxesMovesSharedThreads(t *testing.T) {
	srv, ctrl := newMachinesAPITestServer(t)
	ctx := context.Background()

	ownerThread, box := createCloudThread(t, srv, map[string]any{"title": "owner"})
	guest, err := srv.db.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: box.TargetID,
		Title: "guest", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, HarnessSessionID: "s-old"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), guest.ID) })
	if err := srv.db.SetThreadMachineID(ctx, guest.ID, box.ID); err != nil {
		t.Fatal(err)
	}

	moved, err := ctrl.EnsureThreadSandboxes(ctx)
	if err != nil {
		t.Fatalf("EnsureThreadSandboxes: %v", err)
	}
	if moved < 1 {
		t.Fatalf("moved %d threads, want the guest", moved)
	}
	guestBox, err := srv.db.GetMachineByThread(ctx, guest.ID)
	if err != nil {
		t.Fatalf("guest has no sandbox: %v", err)
	}
	t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), guestBox.ID) })
	got, _ := srv.db.GetThread(ctx, guest.ID)
	if guestBox.ID == box.ID || got.TargetID != guestBox.TargetID || got.HarnessSessionID != "" {
		t.Fatalf("guest thread: target %q session %q, want its own sandbox %s", got.TargetID, got.HarnessSessionID, guestBox.TargetID)
	}
	if guestBox.State != machines.StateSleeping || guestBox.Size != box.Size || guestBox.Name != "guest" {
		t.Fatalf("guest sandbox %+v: want sleeping, size %s, named after the thread", guestBox, box.Size)
	}
	if owner, _ := srv.db.GetThread(ctx, ownerThread.ID); owner.TargetID != box.TargetID {
		t.Fatalf("owner thread moved off its sandbox: %q", owner.TargetID)
	}
	// Idempotent: nothing left to move.
	if again, err := ctrl.EnsureThreadSandboxes(ctx); err != nil || again != 0 {
		t.Fatalf("second pass moved %d (%v)", again, err)
	}
}
