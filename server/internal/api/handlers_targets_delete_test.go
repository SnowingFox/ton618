package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestDeleteTargetReassignsThreadsAndProjects(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)
	h := srv.Router()
	ctx := context.Background()

	// Create a user-connected SSH devbox target.
	tgt, err := srv.db.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: db.DefaultWorkspaceID,
		NodeID:      db.DefaultLocalNodeID,
		Name:        "devbox-" + uuid.NewString()[:8],
		Kind:        protocol.TargetKindSSH,
		Status:      protocol.TargetStatusOnline,
		SSH:         &protocol.SSHTargetConfig{Host: "devbox.example.com", User: "dev"},
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteTarget(context.Background(), tgt.ID) })

	proj, err := srv.db.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    tgt.ID,
		Name:        "proj-" + uuid.NewString()[:8],
		Cwd:         "/tmp/demo",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteProject(context.Background(), proj.ID) })

	thr, err := srv.db.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj.ID,
		TargetID:    tgt.ID,
		Title:       "thread on deleted devbox",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), thr.ID) })

	// Deleting the target must succeed instead of failing with SQLSTATE 23503.
	rec := machinesDoJSON(t, h, http.MethodDelete, "/api/targets/"+tgt.ID, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete referenced target: got %d %s", rec.Code, rec.Body.String())
	}

	if _, err := srv.db.GetTarget(ctx, tgt.ID); err != db.ErrNotFound {
		t.Fatalf("expected target deleted, got err=%v", err)
	}
	gotProj, err := srv.db.GetProject(ctx, proj.ID)
	if err != nil || gotProj.TargetID != db.DefaultLocalTargetID {
		t.Fatalf("project target not reassigned to local-target: %+v err=%v", gotProj, err)
	}
	gotThr, err := srv.db.GetThread(ctx, thr.ID)
	if err != nil || gotThr.TargetID != db.DefaultLocalTargetID {
		t.Fatalf("thread target not reassigned to local-target: %+v err=%v", gotThr, err)
	}

	// Built-in default local target cannot be deleted.
	rec = machinesDoJSON(t, h, http.MethodDelete, "/api/targets/"+db.DefaultLocalTargetID, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete local-target: got %d want 400 (%s)", rec.Code, rec.Body.String())
	}

	// A target managed by a cloud sandbox is never deleted through /api/targets.
	m := testSandbox(t, srv, "del-guard", "")

	rec = machinesDoJSON(t, h, http.MethodDelete, "/api/targets/"+m.TargetID, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete machine-owned target: got %d want 409 (%s)", rec.Code, rec.Body.String())
	}
}

// TestSwitchThreadRuntimeBetweenLocalAndCloud: PATCH runOn "cloud" gives a thread its own
// sandbox; switching back to Local keeps the sandbox (asleep) and switching to cloud again
// reuses it.
func TestSwitchThreadRuntimeBetweenLocalAndCloud(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)
	h := srv.Router()
	ctx := context.Background()

	// Create a local thread first.
	thr, err := srv.db.CreateThread(ctx, protocol.Thread{
		WorkspaceID:      db.DefaultWorkspaceID,
		TargetID:         db.DefaultLocalTargetID,
		Cwd:              "/tmp/local-repo",
		WorktreePath:     "/tmp/local-wt",
		Title:            "switch runtime test",
		Harness:          protocol.HarnessClaudeCode,
		HarnessSessionID: "sess-local-1",
		Status:           protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), thr.ID) })

	// Move the thread to cloud: it gets its own sandbox, bound to it.
	rec := machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+thr.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch to cloud: got %d %s", rec.Code, rec.Body.String())
	}
	var updated protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	m, err := srv.db.GetMachineByThread(ctx, thr.ID)
	if err != nil {
		t.Fatalf("thread has no sandbox after runOn cloud: %v", err)
	}
	t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), m.ID) })
	if m.ThreadID != thr.ID || updated.TargetID != m.TargetID {
		t.Fatalf("sandbox %+v / thread target %q: want bound to %s", m, updated.TargetID, thr.ID)
	}
	if updated.WorktreePath != "" || updated.Cwd != "" || updated.HarnessSessionID != "" {
		t.Fatalf("expected target-local fields cleared, got cwd=%q wt=%q sess=%q", updated.Cwd, updated.WorktreePath, updated.HarnessSessionID)
	}

	// Machine detail should list this thread.
	rec = machinesDoJSON(t, h, http.MethodGet, "/api/machines/"+m.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get machine: %d", rec.Code)
	}
	var md lifecycle.MachineDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &md)
	found := false
	for _, tid := range md.ThreadIDs {
		if tid == thr.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected machine threadIds to contain %q, got %v", thr.ID, md.ThreadIDs)
	}

	// Switch back to Local Machine.
	rec = machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+thr.ID, map[string]any{"targetId": db.DefaultLocalTargetID})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch back to local: got %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.TargetID != db.DefaultLocalTargetID {
		t.Fatalf("targetId = %q want %q", updated.TargetID, db.DefaultLocalTargetID)
	}

	// Machine detail should no longer list this thread, but the sandbox stays bound (asleep).
	rec = machinesDoJSON(t, h, http.MethodGet, "/api/machines/"+m.ID, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &md)
	for _, tid := range md.ThreadIDs {
		if tid == thr.ID {
			t.Fatalf("expected thread %q detached from machine after switch back to local, got %v", thr.ID, md.ThreadIDs)
		}
	}
	if md.ThreadID != thr.ID || md.State == "deleted" {
		t.Fatalf("the thread's sandbox must survive a switch to local: %+v", md.Machine)
	}

	// Back to cloud: the same sandbox is reused.
	rec = machinesDoJSON(t, h, http.MethodPatch, "/api/threads/"+thr.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch back to cloud: got %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.TargetID != m.TargetID {
		t.Fatalf("switch back to cloud: target %q, want its own sandbox's %q", updated.TargetID, m.TargetID)
	}
}
