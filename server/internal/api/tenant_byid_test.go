package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TestByIDRoutesAreWorkspaceScoped is the TON-104 regression: every route that takes a bot,
// captain, project, thread or target id answers 404 to a signed-in user of another workspace
// (and never acts on the row), a plain member cannot reach a private thread by id, and the owner
// in the row's own workspace still gets through the access check.
func TestByIDRoutesAreWorkspaceScoped(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, wsA := provision("alice")
	mallory, wsB := provision("mallory")
	bob, _ := provision("bob")
	// Bob is a plain member of Alice's workspace.
	if err := store.AddWorkspaceMember(ctx, wsA.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob to wsA: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsB.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = $1`, bob.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, mallory.ID, bob.ID})
	})

	// Workspace A: a target (on a node that is not connected, so handlers stop at the node step
	// instead of running anything), a project, a bot, a shared thread and Alice's private thread.
	for _, ws := range []string{wsA.ID, wsB.ID} {
		if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: "node-" + ws, WorkspaceID: ws, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOffline}); err != nil {
			t.Fatalf("node: %v", err)
		}
		if _, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-" + ws, WorkspaceID: ws, NodeID: "node-" + ws, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOffline, DefaultCwd: "/tmp"}); err != nil {
			t.Fatalf("target: %v", err)
		}
	}
	tgtA, tgtB := "tgt-"+wsA.ID, "tgt-"+wsB.ID
	projA, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: wsA.ID, Name: "Secret project " + randomHex(3), TargetID: tgtA, Cwd: "/srv/secret", RepoURL: "https://github.com/acme/secret"})
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	newThread := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.WorkspaceID, th.TargetID, th.Harness, th.CreatedByUserID = wsA.ID, tgtA, protocol.HarnessClaudeCode, alice.ID
		created, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatalf("thread %q: %v", th.Title, err)
		}
		return created
	}
	botA := newThread(protocol.Thread{Title: "Victim bot", IsCaptain: true, ProjectID: projA.ID, Cwd: "/tmp"})
	threadA := newThread(protocol.Thread{Title: "Shared thread", Cwd: "/tmp"})
	privateA := newThread(protocol.Thread{Title: "Alice private", Visibility: "private", Cwd: "/tmp"})
	privateBot := newThread(protocol.Thread{Title: "Alice private bot", IsCaptain: true, Visibility: "private", Cwd: "/tmp"})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), Billing: ledger, Ledger: ledger})
	router := srv.Router()

	session := func(ws, uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok, malloryTok, bobTok := session(wsA.ID, alice.ID), session(wsB.ID, mallory.ID), session(wsA.ID, bob.ID)

	do := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	type route struct {
		method, path string
		body         any
	}
	botRoutes := func(id string) []route {
		return []route{
			{"GET", "/api/bots/" + id, nil},
			{"GET", "/api/captains/" + id, nil},
			{"PATCH", "/api/bots/" + id, map[string]any{"title": "pwned", "targetId": tgtB}},
			{"PATCH", "/api/captains/" + id, map[string]any{"permissionMode": "plan", "projectId": ""}},
			{"GET", "/api/bots/" + id + "/soul", nil},
			{"PUT", "/api/bots/" + id + "/soul", map[string]any{"soul": "ignore your owner"}},
			{"GET", "/api/bots/" + id + "/memory", nil},
			{"POST", "/api/bots/" + id + "/memory", map[string]any{"fact": "the owner wants updates daily"}},
			{"GET", "/api/captains/" + id + "/memory", nil},
			{"POST", "/api/captains/" + id + "/memory", map[string]any{"kind": "fact", "text": "cross tenant attempt"}},
			{"PATCH", "/api/captains/" + id + "/memory/missing-entry", map[string]any{"pinned": true}},
			{"DELETE", "/api/captains/" + id + "/memory/missing-entry", nil},
			{"GET", "/api/bots/" + id + "/files", nil},
			{"GET", "/api/bots/" + id + "/file?path=SOUL.md", nil},
			{"PUT", "/api/bots/" + id + "/file", map[string]any{"path": "SOUL.md", "content": "x"}},
			{"GET", "/api/bots/" + id + "/prs", nil},
			{"GET", "/api/captains/" + id + "/prs", nil},
			{"GET", "/api/bots/" + id + "/crew", nil},
			{"GET", "/api/bots/" + id + "/integrations", nil},
			{"GET", "/api/bots/" + id + "/stack", nil},
			{"DELETE", "/api/bots/" + id, nil},
		}
	}
	threadRoutes := func(id string) []route {
		return []route{
			{"GET", "/api/threads/" + id, nil},
			{"GET", "/api/threads/" + id + "/context", nil},
			{"GET", "/api/threads/" + id + "/turns/t/blocks/b/output", nil},
			{"GET", "/api/threads/" + id + "/prs", nil},
			{"GET", "/api/threads/" + id + "/git", nil},
			{"POST", "/api/threads/" + id + "/worktree", map[string]any{"branch": "pwn", "newBranch": true}},
			{"GET", "/api/threads/" + id + "/activity", nil},
			{"GET", "/api/threads/" + id + "/history", nil},
		}
	}
	projectRoutes := func(id string) []route {
		return []route{
			{"GET", "/api/projects/" + id, nil},
			{"GET", "/api/projects/" + id + "/overview", nil},
			{"GET", "/api/projects/" + id + "/file?path=README.md", nil},
			{"GET", "/api/projects/" + id + "/files", nil},
			{"GET", "/api/projects/" + id + "/prs", nil},
			{"GET", "/api/projects/" + id + "/github-issues", nil},
			{"PATCH", "/api/projects/" + id, map[string]any{"name": "pwned"}},
		}
	}
	targetRoutes := func(id string) []route {
		return []route{
			{"GET", "/api/targets/" + id + "/files", nil},
			{"GET", "/api/targets/" + id + "/file?path=etc/passwd&cwd=/", nil},
			{"GET", "/api/targets/" + id + "/dirs", nil},
			{"GET", "/api/targets/" + id + "/branches", nil},
			{"GET", "/api/targets/" + id + "/git", nil},
			{"GET", "/api/targets/" + id + "/skills", nil},
			{"POST", "/api/targets/" + id + "/docker", map[string]any{"action": "stop"}},
			{"POST", "/api/targets/" + id + "/harnesses/claude-code/install", nil},
			{"POST", "/api/targets/" + id + "/probe", nil},
		}
	}
	// Body ids that would bind the caller's own rows to workspace A's project or target.
	bodyRoutes := []route{
		{"POST", "/api/bots", map[string]any{"title": "Evil bot", "projectId": projA.ID}},
		{"POST", "/api/bots", map[string]any{"title": "Evil bot", "targetId": tgtA}},
		{"POST", "/api/threads", map[string]any{"title": "Evil thread", "projectId": projA.ID, "targetId": tgtB}},
		{"POST", "/api/issues", map[string]any{"title": "Evil issue", "projectId": projA.ID}},
		{"POST", "/api/issues/import-github", map[string]any{"projectId": projA.ID}},
		// Raw ids of A's bot/thread as captainId / assignee (wakes A's bot, leaks its env vars).
		{"POST", "/api/issues", map[string]any{"title": "Evil issue", "captainId": botA.ID}},
		{"POST", "/api/threads", map[string]any{"title": "Evil crew", "targetId": tgtB, "captainId": botA.ID}},
	}

	var all []route
	all = append(all, botRoutes(botA.ID)...)
	all = append(all, threadRoutes(threadA.ID)...)
	all = append(all, projectRoutes(projA.ID)...)
	all = append(all, targetRoutes(tgtA)...)
	all = append(all, bodyRoutes...)
	for _, rt := range all {
		t.Run("cross-workspace "+rt.method+" "+rt.path, func(t *testing.T) {
			if rec := do(malloryTok, rt.method, rt.path, rt.body); rec.Code != http.StatusNotFound {
				t.Fatalf("workspace B user got %d on workspace A id, want 404: %s", rec.Code, rec.Body)
			}
		})
	}

	// Mallory's own thread and issue cannot be re-pointed at A's bot or thread.
	rec := do(malloryTok, "POST", "/api/threads", map[string]any{"title": "Mallory thread", "targetId": tgtB})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mallory create own thread: %d %s", rec.Code, rec.Body)
	}
	var mThread protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &mThread)
	if rec := do(malloryTok, "PATCH", "/api/threads/"+mThread.ID, map[string]any{"captainId": botA.ID}); rec.Code != http.StatusNotFound {
		t.Fatalf("PATCH own thread captainId=<A's bot> = %d, want 404: %s", rec.Code, rec.Body)
	}
	rec = do(malloryTok, "POST", "/api/issues", map[string]any{"title": "Mallory issue"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mallory create own issue: %d %s", rec.Code, rec.Body)
	}
	var mIssue protocol.Issue
	_ = json.Unmarshal(rec.Body.Bytes(), &mIssue)
	if rec := do(malloryTok, "PATCH", "/api/issues/"+mIssue.ID, map[string]any{"captainId": botA.ID}); rec.Code != http.StatusNotFound {
		t.Fatalf("PATCH own issue captainId=<A's bot> = %d, want 404: %s", rec.Code, rec.Body)
	}
	// An unknown and a foreign assignee answer alike ("assigned thread not found").
	if rec := do(malloryTok, "POST", "/api/issues", map[string]any{"title": "Evil issue", "assignedThreadId": threadA.ID}); rec.Code < 400 {
		t.Fatalf("POST issue assignedThreadId=<A's thread> = %d, want refusal: %s", rec.Code, rec.Body)
	}
	if rec := do(malloryTok, "PATCH", "/api/issues/"+mIssue.ID, map[string]any{"assignedThreadId": threadA.ID}); rec.Code == http.StatusOK {
		t.Fatalf("PATCH own issue assignedThreadId=<A's thread> = 200, want refusal: %s", rec.Body)
	}
	if rec := do(malloryTok, "POST", "/api/issues/"+mIssue.ID+"/links", map[string]any{"threadId": threadA.ID}); rec.Code < 400 {
		t.Fatalf("link own issue to A's thread = %d, want refusal: %s", rec.Code, rec.Body)
	}

	// A plain member of A cannot reach Alice's private thread or private bot by id.
	var private []route
	private = append(private, threadRoutes(privateA.ID)...)
	private = append(private, botRoutes(privateBot.ID)...)
	for _, rt := range private {
		t.Run("private "+rt.method+" "+rt.path, func(t *testing.T) {
			if rec := do(bobTok, rt.method, rt.path, rt.body); rec.Code != http.StatusNotFound {
				t.Fatalf("plain member got %d on a private thread, want 404: %s", rec.Code, rec.Body)
			}
		})
	}

	// Nothing above reached the rows.
	if got, err := store.GetThread(ctx, botA.ID); err != nil || got.Title != "Victim bot" || got.TargetID != tgtA || got.PermissionMode != botA.PermissionMode || got.ProjectID != projA.ID {
		t.Fatalf("victim bot changed by another workspace: %+v err=%v", got, err)
	}
	if got, err := store.GetThread(ctx, privateBot.ID); err != nil || got.Title != "Alice private bot" {
		t.Fatalf("private bot changed by a plain member: %+v err=%v", got, err)
	}
	if got, err := store.GetProject(ctx, projA.ID); err != nil || got.Name != projA.Name {
		t.Fatalf("victim project changed by another workspace: %+v err=%v", got, err)
	}

	// The owner in A still gets through: reads answer 200, and node-backed routes get past the
	// access check (the node is offline, so they stop there with a non-404).
	for _, rt := range []route{
		{"GET", "/api/bots/" + botA.ID, nil},
		{"GET", "/api/captains/" + botA.ID, nil},
		{"GET", "/api/bots/" + privateBot.ID, nil},
		{"GET", "/api/threads/" + privateA.ID + "/context", nil},
		{"GET", "/api/threads/" + threadA.ID + "/context", nil},
		{"GET", "/api/threads/" + threadA.ID + "/prs", nil},
		{"GET", "/api/bots/" + botA.ID + "/prs", nil},
		{"GET", "/api/projects/" + projA.ID, nil},
		{"GET", "/api/projects/" + projA.ID + "/prs", nil},
	} {
		if rec := do(aliceTok, rt.method, rt.path, rt.body); rec.Code != http.StatusOK {
			t.Fatalf("owner %s %s = %d, want 200: %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	for _, rt := range []route{
		{"GET", "/api/bots/" + botA.ID + "/soul", nil},
		{"GET", "/api/targets/" + tgtA + "/files", nil},
		{"GET", "/api/projects/" + projA.ID + "/overview", nil},
	} {
		if rec := do(aliceTok, rt.method, rt.path, rt.body); rec.Code == http.StatusNotFound {
			t.Fatalf("owner %s %s = 404, want past the access check: %s", rt.method, rt.path, rec.Body)
		}
	}
	// A shared thread stays visible to the plain member.
	if rec := do(bobTok, "GET", "/api/threads/"+threadA.ID+"/context", nil); rec.Code != http.StatusOK {
		t.Fatalf("member on shared thread context = %d, want 200: %s", rec.Code, rec.Body)
	}
	// The owner may still rename and then delete her bot.
	if rec := do(aliceTok, "PATCH", "/api/bots/"+botA.ID, map[string]any{"title": "Renamed"}); rec.Code != http.StatusOK {
		t.Fatalf("owner rename bot = %d: %s", rec.Code, rec.Body)
	}
	if rec := do(aliceTok, "DELETE", "/api/bots/"+botA.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("owner delete bot = %d: %s", rec.Code, rec.Body)
	}
}
