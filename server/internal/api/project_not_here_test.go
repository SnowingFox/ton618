package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/SnowingFox/ton618/server/internal/telemetry"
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

// TestWorktreesOfAProjectThreadComeFromTheProject is TON-367 for a thread whose stored folder is
// the device's default folder D, also a repository: both ways to make a worktree, switching the
// branch and the Git endpoint use the project's repository P, however D is written.
func TestWorktreesOfAProjectThreadComeFromTheProject(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}
	store := openAPITestDB(t)
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	d, p := filepath.Join(base, "default"), filepath.Join(base, "web")
	for _, dir := range []string{d, p} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		isolatedGit(t, dir, "init", "-q", "-b", "main")
		isolatedGit(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(d, link); err != nil {
		t.Fatal(err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: db.DefaultWorkspaceID, NodeID: db.DefaultLocalNodeID, Name: "MacBook", Kind: protocol.TargetKindLocal, DefaultCwd: d})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, Name: "web", Slug: "web-" + randomHex(4), TargetID: tgt.ID, Cwd: p, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE project_id = $1`, proj.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM projects WHERE id = $1`, proj.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE id = $1`, tgt.ID)
	})
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	coord := turn.NewCoordinator(store, hub, harness.NewRegistry(nil), nil, nil)
	_, platform, _ := stubGitHub(t, store, telemetry.NoopSink{}, false) // the last project is on GitHub
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub, Coordinator: coord, GitHub: platform}).Router()
	do := func(method, url string, body any, out any) int {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, url, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		_ = json.Unmarshal(rec.Body.Bytes(), out)
		return rec.Code
	}
	inProject := func(what, worktree string) {
		t.Helper()
		if worktree == "" {
			t.Errorf("%s: no worktree", what)
			return
		}
		if got := isolatedGit(t, worktree, "rev-parse", "--path-format=absolute", "--git-common-dir"); got != filepath.Join(p, ".git") {
			t.Errorf("%s: the worktree belongs to %s, want the project's repository", what, got)
		}
	}
	thread := func(cwd string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, CreatedByUserID: db.DefaultUserID, ProjectID: proj.ID, TargetID: tgt.ID, Cwd: cwd, Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	n := 0
	for name, cwd := range map[string]string{"same text": d, "slash": d + "/", "dot": d + "/.", "symlink": link} {
		n++
		var info protocol.ThreadGitInfo
		th := thread(cwd)
		if code := do(http.MethodGet, "/api/threads/"+th.ID+"/git", nil, &info); code != http.StatusOK || info.EffectiveCwd != p || info.Head == nil || info.Head.RepoRoot != p {
			t.Errorf("%s: the Git endpoint answers %d %+v, want the project's repository", name, code, info)
		}
		var set protocol.ThreadWorktreeResult
		if code := do(http.MethodPost, "/api/threads/"+th.ID+"/worktree", map[string]any{"branch": fmt.Sprintf("feat/set-%d", n), "newBranch": true}, &set); code != http.StatusOK {
			t.Errorf("%s: set worktree: %d", name, code)
		}
		inProject(name+", set worktree", set.Thread.WorktreePath)
		if set.Thread.Cwd != p {
			t.Errorf("%s: the thread still names %q, want %q", name, set.Thread.Cwd, p)
		}
		var sw protocol.ThreadWorktreeResult
		if code := do(http.MethodPost, "/api/threads/"+thread(cwd).ID+"/worktree", map[string]any{"branch": fmt.Sprintf("feat/sw-%d", n), "newBranch": true, "mode": "checkout"}, &sw); code != http.StatusOK || sw.Thread.Cwd != p {
			t.Errorf("%s: switch branch: %d in %q, want the project's folder", name, code, sw.Thread.Cwd)
		}
		var created protocol.Thread
		if code := do(http.MethodPost, "/api/threads", map[string]any{"projectId": proj.ID, "targetId": tgt.ID, "cwd": cwd, "branch": fmt.Sprintf("feat/new-%d", n), "baseBranch": "main", "createWorktree": true}, &created); code != http.StatusCreated {
			t.Errorf("%s: create with a worktree: %d", name, code)
		}
		inProject(name+", new thread", created.WorktreePath)
		if created.Cwd != p {
			t.Errorf("%s: the new thread names %q, want %q", name, created.Cwd, p)
		}
	}
	if out := isolatedGit(t, d, "for-each-ref", "--format=%(refname:short)", "refs/heads"); out != "main" {
		t.Errorf("branches were made in the default folder: %s", out)
	}

	// A project that still has to be cloned here: the default folder is no stand-in, whatever it is
	// called, and the first turn makes the worktree.
	far, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, Name: "api", Slug: "api-" + randomHex(4), RepoURL: "https://github.com/acme/api.git", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE project_id = $1`, far.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM projects WHERE id = $1`, far.ID)
	})
	for name, cwd := range map[string]string{"dot": d + "/.", "symlink": link} {
		var created protocol.Thread
		if code := do(http.MethodPost, "/api/threads", map[string]any{"projectId": far.ID, "targetId": tgt.ID, "cwd": cwd, "branch": "feat/later", "createWorktree": true, "initialMessage": ""}, &created); code != http.StatusCreated || created.Cwd != "" || created.WorktreePath != "" || created.Branch != "feat/later" {
			t.Errorf("%s, not cloned yet: %d cwd %q worktree %q branch %q, want it left to the first turn", name, code, created.Cwd, created.WorktreePath, created.Branch)
		}
	}
}
