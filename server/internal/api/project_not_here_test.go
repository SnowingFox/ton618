package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestProjectNotOnDeviceRefusesWorktreesAndBtw is TON-367 at the API: for a project that lives on
// another computer, a new worktree and /btw say which computer has it and how to connect it. They
// never touch the device's default folder, even when that folder is a Git repository.
func TestProjectNotOnDeviceRefusesWorktreesAndBtw(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}
	store := openAPITestDB(t)
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	fallback := filepath.Join(base, "default-folder")
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		t.Fatal(err)
	}
	isolatedGit(t, fallback, "init", "-q", "-b", "main")
	isolatedGit(t, fallback, "commit", "-q", "--allow-empty", "-m", "init")

	here, err := store.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: db.DefaultWorkspaceID, NodeID: db.DefaultLocalNodeID,
		Name: "MacBook", Kind: protocol.TargetKindLocal, DefaultCwd: fallback})
	if err != nil {
		t.Fatal(err)
	}
	studio, err := store.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: db.DefaultWorkspaceID, NodeID: db.DefaultLocalNodeID,
		Name: "Studio Mac", Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, Name: "web", Slug: "web-" + randomHex(4), TargetID: studio.ID, Cwd: "/Users/someone/dev/web"})
	if err != nil {
		t.Fatal(err)
	}
	thr, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, CreatedByUserID: db.DefaultUserID, ProjectID: proj.ID, TargetID: here.ID, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE project_id = $1`, proj.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM projects WHERE id = $1`, proj.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE id = ANY($1)`, []string{here.ID, studio.ID})
	})

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	coord := turn.NewCoordinator(store, hub, harness.NewRegistry(nil), nil, nil)
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub, Coordinator: coord}).Router()
	post := func(url string, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"new thread with a worktree": post("/api/threads", map[string]any{"projectId": proj.ID, "targetId": here.ID, "branch": "feat/x", "createWorktree": true}),
		"worktree for the thread":    post("/api/threads/"+thr.ID+"/worktree", map[string]any{"branch": "feat/x", "newBranch": true}),
		"btw":                        post("/api/threads/"+thr.ID+"/btw", map[string]any{"question": "what is this?"}),
	} {
		var out struct{ Code, Message string }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != http.StatusConflict || out.Code != "project_folder_unavailable" ||
			!strings.Contains(out.Message, "Studio Mac") || !strings.Contains(out.Message, "Add a machine") {
			t.Errorf("%s: %d %s, want 409 naming Studio Mac and Add a machine", name, rec.Code, rec.Body)
		}
	}
	// Without a folder there is nothing to branch from: the default folder is not a stand-in.
	if rec := post("/api/targets/"+here.ID+"/worktrees", map[string]any{"branch": "feat/x", "newBranch": true}); rec.Code != http.StatusBadRequest {
		t.Errorf("worktree without a folder: %d %s, want 400", rec.Code, rec.Body)
	}
	if out := isolatedGit(t, fallback, "worktree", "list"); strings.Count(out, "\n") != 0 {
		t.Errorf("a worktree was made in the default folder:\n%s", out)
	}
	// The thread's Git panel doesn't show the default folder's repository as the project's.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+thr.ID+"/git", nil))
	var info protocol.ThreadGitInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if rec.Code != http.StatusOK || info.EffectiveCwd != "" || info.Head != nil {
		t.Errorf("thread git: %d %s, want no folder", rec.Code, rec.Body)
	}
}
