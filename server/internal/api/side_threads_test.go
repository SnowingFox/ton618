package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-163: side threads. A writer of the parent opens one; it inherits the parent's target,
// working directory, worktree, harness and sharing; it is left out of thread lists; viewers of
// the parent read it and only writers send; the harness is locked; the model must fit the
// parent's harness; attachments ride on the first message.
func TestSideThreadCreateInheritAndPermissions(t *testing.T) {
	f := newSharingFixture(t)
	parent, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID,
		Visibility: "workspace", EditorUserIDs: []string{f.editor.ID}, Title: "Main work",
		Cwd: "/repo", Branch: "feat/x", WorktreePath: "/repo-wt/feat-x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", RouteID: "default",
		Effort: protocol.EffortHigh, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatalf("parent: %v", err)
	}
	ws := f.teamWS.ID
	base := "/api/threads/" + parent.ID + "/side-threads"

	// 1. The editor opens a side thread: everything runtime-related comes from the parent.
	rec := f.do(f.editorTok, ws, http.MethodPost, base, map[string]any{"effort": "low"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("editor create: %d %s", rec.Code, rec.Body)
	}
	side := decodeBody[protocol.Thread](t, rec)
	if side.ParentThreadID != parent.ID || side.TargetID != parent.TargetID || side.Cwd != "/repo" ||
		side.WorktreePath != "/repo-wt/feat-x" || side.Branch != "feat/x" || side.Harness != parent.Harness ||
		side.ModelKey != parent.ModelKey || side.RouteID != parent.RouteID || side.Effort != protocol.EffortLow ||
		side.Visibility != "workspace" || side.CreatedByUserID != f.editor.ID {
		t.Fatalf("side thread did not inherit the parent: %+v", side)
	}

	// 2. Never in thread lists; listed under its parent for anyone who can see the parent.
	rec = f.do(f.creatorTok, ws, http.MethodGet, "/api/threads", nil)
	if strings.Contains(rec.Body.String(), side.ID) {
		t.Fatalf("side thread leaked into /api/threads: %s", rec.Body)
	}
	for _, tok := range []string{f.creatorTok, f.viewerTok} {
		rec = f.do(tok, ws, http.MethodGet, base, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), side.ID) {
			t.Fatalf("side list: %d %s", rec.Code, rec.Body)
		}
	}

	// 3. Permissions follow the parent: its creator and editors write, viewers read only,
	// other workspaces see nothing.
	for _, c := range []struct {
		name, tok, ws string
		read, write   int
	}{
		{"parent creator", f.creatorTok, ws, http.StatusOK, 0},
		{"parent editor (side creator)", f.editorTok, ws, http.StatusOK, 0},
		{"viewer", f.viewerTok, ws, http.StatusOK, http.StatusForbidden},
		{"outsider", f.outsideTok, f.otherWS.ID, http.StatusNotFound, http.StatusNotFound},
	} {
		if got := f.do(c.tok, c.ws, http.MethodGet, "/api/threads/"+side.ID, nil).Code; got != c.read {
			t.Errorf("%s read side thread: %d, want %d", c.name, got, c.read)
		}
		wrec := f.do(c.tok, c.ws, http.MethodPatch, "/api/threads/"+side.ID, map[string]any{"title": "Renamed by " + c.name})
		if c.write == 0 && (wrec.Code == http.StatusForbidden || wrec.Code == http.StatusNotFound) {
			t.Errorf("%s write side thread: %d %s, want allowed", c.name, wrec.Code, wrec.Body)
		}
		if c.write != 0 && wrec.Code != c.write {
			t.Errorf("%s write side thread: %d, want %d", c.name, wrec.Code, c.write)
		}
	}
	if rec := f.do(f.viewerTok, ws, http.MethodPost, base, map[string]any{"message": "hi"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer opened a side thread: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, ws, http.MethodPost, "/api/threads/"+side.ID+"/turns", map[string]any{"message": "hi"}); rec.Code != http.StatusForbidden || codeOf(rec) != "read_only" {
		t.Fatalf("viewer sent on a side thread: %d %s", rec.Code, rec.Body)
	}

	// The parent going private takes its side threads with it.
	if rec := f.do(f.creatorTok, ws, http.MethodPatch, "/api/threads/"+parent.ID, map[string]any{"visibility": "private"}); rec.Code != http.StatusOK {
		t.Fatalf("make parent private: %d %s", rec.Code, rec.Body)
	}
	if got := f.do(f.viewerTok, ws, http.MethodGet, "/api/threads/"+side.ID, nil).Code; got != http.StatusNotFound {
		t.Fatalf("viewer still sees the side thread of a private parent: %d", got)
	}
	if got := f.do(f.editorTok, ws, http.MethodGet, "/api/threads/"+side.ID, nil).Code; got != http.StatusOK {
		t.Fatalf("editor lost the side thread of a private parent: %d", got)
	}
	if after, err := f.store.GetThread(f.ctx, side.ID); err != nil || after.Visibility != "private" {
		t.Fatalf("side thread sharing not synced: %+v %v", after.Visibility, err)
	}

	// 4. The harness is locked, on create, on PATCH and per send; sharing and runtime too.
	if rec := f.do(f.creatorTok, ws, http.MethodPost, base, map[string]any{"harness": "codex"}); rec.Code != http.StatusBadRequest || codeOf(rec) != "side_thread_harness_locked" {
		t.Fatalf("create with another harness: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, http.MethodPatch, "/api/threads/"+side.ID, map[string]any{"harness": "codex"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH side harness: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, http.MethodPost, "/api/threads/"+side.ID+"/turns", map[string]any{"message": "hi", "harness": "codex"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("send with another harness: %d %s", rec.Code, rec.Body)
	}
	for _, patch := range []map[string]any{{"visibility": "workspace"}, {"cwd": "/elsewhere"}, {"targetId": "tgt-" + ws}, {"planMode": true}} {
		if rec := f.do(f.creatorTok, ws, http.MethodPatch, "/api/threads/"+side.ID, patch); rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH side %v: %d %s", patch, rec.Code, rec.Body)
		}
	}
	if after, _ := f.store.GetThread(f.ctx, side.ID); after.Harness != protocol.HarnessClaudeCode || after.Cwd != "/repo" {
		t.Fatalf("refused changes still applied: %+v", after)
	}
	// Model and effort stay the side thread's own.
	if rec := f.do(f.creatorTok, ws, http.MethodPatch, "/api/threads/"+side.ID, map[string]any{"modelKey": "claude-sonnet-5-5", "effort": "medium"}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH side model: %d %s", rec.Code, rec.Body)
	}

	// 5. The model guard (TON-144) uses the parent's harness.
	if rec := f.do(f.creatorTok, ws, http.MethodPost, base, map[string]any{"modelKey": "gpt-6.3-astra", "routeId": "subscription:codex"}); rec.Code != http.StatusBadRequest || codeOf(rec) != "route_mismatch" {
		t.Fatalf("incompatible model: %d %s", rec.Code, rec.Body)
	}

	// 6. No side thread of a side thread.
	if rec := f.do(f.creatorTok, ws, http.MethodPost, "/api/threads/"+side.ID+"/side-threads", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("nested side thread: %d %s", rec.Code, rec.Body)
	}

	// 7. Deleting the parent deletes its side threads.
	if rec := f.do(f.creatorTok, ws, http.MethodDelete, "/api/threads/"+parent.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete parent: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.store.GetThread(f.ctx, side.ID); err != db.ErrNotFound {
		t.Fatalf("side thread survived its parent: %v", err)
	}
}
