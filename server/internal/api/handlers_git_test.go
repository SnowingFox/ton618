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

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// isolatedGit runs git with no user/system config so corporate hooks never interfere.
func isolatedGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TEMPLATE_DIR=",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestGitAndThreadWorktreeEndpoints(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}
	store := openAPITestDB(t)
	ctx := context.Background()

	base, _ := filepath.EvalSymlinks(t.TempDir())
	repo := filepath.Join(base, "demo")
	plain := filepath.Join(base, "notes")
	for _, d := range []string{repo, plain} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	isolatedGit(t, repo, "init", "-q", "-b", "main")
	isolatedGit(t, repo, "commit", "-q", "--allow-empty", "-m", "init")

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	warmPool := harness.NewWarmSessionPool(harness.DefaultWarmIdleTTL)
	defer warmPool.CloseAll()
	coord := turn.NewCoordinator(store, hub, harness.NewRegistry(warmPool), nil, nil)
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub, Coordinator: coord, WarmPool: warmPool})
	router := srv.Router()

	do := func(method, url string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, url, rdr)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
	tgt := "/api/targets/" + db.DefaultLocalTargetID

	// Plain folder: head says not a repo, worktrees empty, branch creation refused.
	rec := do(http.MethodGet, tgt+"/head?cwd="+plain, nil)
	var head protocol.GitHeadInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &head)
	if rec.Code != 200 || head.IsRepo {
		t.Fatalf("plain head: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, tgt+"/branches", map[string]any{"cwd": plain, "name": "x"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("branch in plain folder should be 422, got %d %s", rec.Code, rec.Body.String())
	}

	// Repo: create branch, duplicate is 409, list worktrees.
	if rec = do(http.MethodPost, tgt+"/branches", map[string]any{"cwd": repo, "name": "feat/a"}); rec.Code != http.StatusCreated {
		t.Fatalf("create branch: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodPost, tgt+"/branches", map[string]any{"cwd": repo, "name": "feat/a"}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate branch should be 409, got %d", rec.Code)
	}
	rec = do(http.MethodPost, tgt+"/worktrees", map[string]any{"cwd": repo, "branch": "feat/a"})
	var wt protocol.WorktreeInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &wt)
	if rec.Code != http.StatusCreated || wt.Branch != "feat/a" || wt.Path == "" {
		t.Fatalf("create worktree: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, tgt+"/worktrees?cwd="+repo, nil)
	var list protocol.WorktreeList
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if !list.IsRepo || len(list.Worktrees) != 2 || !list.Worktrees[0].IsMain {
		t.Fatalf("list worktrees: %s", rec.Body.String())
	}

	// Thread in the main checkout -> move into a new worktree for a new branch.
	thr, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: repo, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	rec = do(http.MethodPost, "/api/threads/"+thr.ID+"/worktree", map[string]any{"branch": "feat/b", "newBranch": true})
	var res protocol.ThreadWorktreeResult
	res = protocol.ThreadWorktreeResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || !res.Created || res.Thread.Branch != "feat/b" || res.Thread.WorktreePath == "" || res.Thread.Cwd != repo ||
		res.Head == nil || !res.Head.IsWorktree {
		t.Fatalf("thread -> new worktree: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(http.MethodGet, "/api/threads/"+thr.ID+"/git", nil)
	var tg protocol.ThreadGitInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &tg)
	if rec.Code != 200 || tg.EffectiveCwd != res.Thread.WorktreePath || tg.Head == nil || tg.Head.Branch != "feat/b" || tg.Status == nil {
		t.Fatalf("thread git: %d %s", rec.Code, rec.Body.String())
	}

	// checkout mode to a branch that lives in another worktree re-points instead of switching.
	rec = do(http.MethodPost, "/api/threads/"+thr.ID+"/worktree", map[string]any{"branch": "feat/a", "mode": "checkout"})
	res = protocol.ThreadWorktreeResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || res.Thread.WorktreePath != wt.Path || res.Thread.Branch != "feat/a" {
		t.Fatalf("checkout existing worktree: %d %s", rec.Code, rec.Body.String())
	}
	// checkout mode back to main (primary checkout) clears worktreePath.
	rec = do(http.MethodPost, "/api/threads/"+thr.ID+"/worktree", map[string]any{"branch": "main", "mode": "checkout"})
	res = protocol.ThreadWorktreeResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || res.Thread.WorktreePath != "" || res.Thread.Cwd != repo || res.Thread.Branch != "main" {
		t.Fatalf("checkout back to main: %d %s", rec.Code, rec.Body.String())
	}
	// checkout mode with a brand-new branch switches the primary checkout in place.
	rec = do(http.MethodPost, "/api/threads/"+thr.ID+"/worktree", map[string]any{"branch": "feat/c", "mode": "checkout"})
	res = protocol.ThreadWorktreeResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || res.Thread.Branch != "feat/c" || res.Thread.WorktreePath != "" || isolatedGit(t, repo, "symbolic-ref", "--short", "HEAD") != "feat/c" {
		t.Fatalf("checkout in place: %d %s", rec.Code, rec.Body.String())
	}

	// PATCH re-point: worktreePath is validated and the branch follows it.
	rec = do(http.MethodPatch, "/api/threads/"+thr.ID, map[string]any{"worktreePath": wt.Path})
	var patched protocol.Thread
	patched = protocol.Thread{}
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if rec.Code != 200 || patched.WorktreePath != wt.Path || patched.Branch != "feat/a" {
		t.Fatalf("PATCH worktreePath: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodPatch, "/api/threads/"+thr.ID, map[string]any{"worktreePath": plain}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH non-repo worktreePath should be 422, got %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodPatch, "/api/threads/"+thr.ID, map[string]any{"cwd": filepath.Join(base, "missing")}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH missing cwd should be 422, got %d", rec.Code)
	}

	// Thread creation with createWorktree in a plain folder fails loudly instead of silently ignoring it.
	rec = do(http.MethodPost, "/api/threads", map[string]any{"targetId": db.DefaultLocalTargetID, "cwd": plain, "branch": "x", "createWorktree": true})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("createWorktree on plain folder should be 422, got %d %s", rec.Code, rec.Body.String())
	}

	// Remove: main refused, linked removed.
	if rec = do(http.MethodDelete, tgt+"/worktrees", map[string]any{"cwd": repo, "path": repo}); rec.Code != http.StatusConflict {
		t.Fatalf("removing main should be 409, got %d", rec.Code)
	}
	if rec = do(http.MethodDelete, tgt+"/worktrees", map[string]any{"cwd": repo, "path": res.Thread.Cwd + "-nope"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown worktree should be 404, got %d", rec.Code)
	}
	if rec = do(http.MethodDelete, tgt+"/worktrees", map[string]any{"cwd": repo, "path": wt.Path}); rec.Code != http.StatusNoContent {
		t.Fatalf("remove worktree: %d %s", rec.Code, rec.Body.String())
	}

	// Delete branch: refused while a checkout is on it, unmerged needs force, then deleted.
	// The primary checkout is on feat/c (see "checkout in place" above).
	if rec = do(http.MethodDelete, tgt+"/branches", map[string]any{"cwd": repo, "name": "feat/c"}); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "branch_checked_out") {
		t.Fatalf("deleting the checked-out branch should be 409 branch_checked_out, got %d %s", rec.Code, rec.Body.String())
	}
	isolatedGit(t, repo, "checkout", "-q", "main")
	isolatedGit(t, repo, "checkout", "-q", "-b", "feat/unmerged")
	isolatedGit(t, repo, "commit", "-q", "--allow-empty", "-m", "wip")
	isolatedGit(t, repo, "checkout", "-q", "main")
	if rec = do(http.MethodDelete, tgt+"/branches", map[string]any{"cwd": repo, "name": "feat/unmerged"}); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "branch_not_merged") {
		t.Fatalf("unmerged branch should be 409 branch_not_merged, got %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodDelete, tgt+"/branches", map[string]any{"cwd": repo, "name": "feat/unmerged", "force": true}); rec.Code != http.StatusNoContent {
		t.Fatalf("force delete branch: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodDelete, tgt+"/branches", map[string]any{"cwd": repo, "name": "feat/a"}); rec.Code != http.StatusNoContent {
		t.Fatalf("delete merged branch whose worktree was removed: %d %s", rec.Code, rec.Body.String())
	}
	if out := isolatedGit(t, repo, "branch", "--list", "feat/a", "feat/unmerged"); strings.TrimSpace(out) != "" {
		t.Fatalf("branches still present: %q", out)
	}
	if rec = do(http.MethodDelete, tgt+"/branches", map[string]any{"cwd": repo, "name": "-rf"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("flag-like branch name should be 400, got %d", rec.Code)
	}

	// Fleet summary exposes where each thread works.
	if fleet, err := srv.BuildFleetSummary(ctx, db.DefaultWorkspaceID, ""); err == nil {
		for _, ft := range fleet.Threads {
			if ft.ThreadID == thr.ID && (ft.Cwd != repo || ft.TargetID != db.DefaultLocalTargetID) {
				t.Fatalf("fleet entry lacks location: %+v", ft)
			}
		}
	}
}

// A target pinned to a node that isn't connected must answer 503 node_unavailable instead of
// silently running git on the server's own machine.
func TestUnknownNodeTargetIsUnavailable(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	nodeID := "gone-" + uuid.NewString()[:8]
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: db.DefaultWorkspaceID, Name: nodeID, Status: protocol.NodeStatusOffline}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteNode(context.Background(), nodeID) })
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: db.DefaultWorkspaceID, NodeID: nodeID, Name: "orphan " + nodeID,
		Kind: protocol.TargetKindLocal, DefaultCwd: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteTarget(context.Background(), tgt.ID) })

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", t.TempDir()))
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub})

	for _, url := range []string{
		"/api/targets/" + tgt.ID + "/head?cwd=" + tgt.DefaultCwd,
		"/api/targets/" + tgt.ID + "/worktrees?cwd=" + tgt.DefaultCwd,
	} {
		rec := httptest.NewRecorder()
		srv.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "node_unavailable") {
			t.Fatalf("%s: want 503 node_unavailable, got %d %s", url, rec.Code, rec.Body.String())
		}
	}
}

// Target git routes (status, worktrees, branch delete…) refuse a target of another workspace.
func TestTargetGitRoutesAreWorkspaceScoped(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", t.TempDir()))
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub})
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/targets/"+db.DefaultLocalTargetID+"/head?cwd=/tmp", nil),
		httptest.NewRequest(http.MethodDelete, "/api/targets/"+db.DefaultLocalTargetID+"/branches", strings.NewReader(`{"cwd":"/tmp","name":"main","force":true}`)),
	} {
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalUser, UserID: "u-other", WorkspaceID: "ws-other", Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}))
		rec := httptest.NewRecorder()
		srv.Router().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s from another workspace: %d %s", req.Method, req.URL.Path, rec.Code, rec.Body.String())
		}
	}
}
