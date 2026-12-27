package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestTeammateCannotRunTurnsOnPersonalDeviceThread is the TON-120 regression: a
// workspace-visible thread that runs on Alice's personal device is driven only by Alice.
// Bob, a member of the same workspace, sees the thread but every route that would run
// something on her computer (turns, steers, btw, git, worktrees, checkout retry, images,
// thread messages, plan/approval/question answers, re-pointing) is refused with
// personal_device, and nothing reaches the device. Alice's own turn still runs.
func TestTeammateCannotRunTurnsOnPersonalDeviceThread(t *testing.T) {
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
	bob, _ := provision("bob")
	admin, _ := provision("admin")
	if err := store.AddWorkspaceMember(ctx, wsA.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	if err := store.AddWorkspaceMember(ctx, wsA.ID, admin.ID, "admin"); err != nil {
		t.Fatalf("add admin: %v", err)
	}
	suffix := randomHex(6)
	aliceDevice := "device-alice-" + suffix
	sharedDevice := "device-shared-" + suffix
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM provider_configs WHERE workspace_id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE workspace_id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = ANY($1)`, []string{aliceDevice, sharedDevice})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = ANY($1)`, []string{bob.ID, admin.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID, admin.ID})
	})
	for _, n := range []db.PairedDeviceRow{
		{NodeID: aliceDevice, WorkspaceID: wsA.ID, Name: "Alice's Mac", Hostname: "alice-mac", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: alice.ID},
		{NodeID: sharedDevice, WorkspaceID: wsA.ID, Name: "Team box", Hostname: "team-box", OS: "linux", Arch: "amd64", Kind: "device", Access: "shared", OwnerUserID: alice.ID},
	} {
		dev, err := store.CreatePairedDevice(ctx, n)
		if err != nil {
			t.Fatalf("device %s: %v", n.NodeID, err)
		}
		if _, err := store.EnsureDeviceTarget(ctx, dev); err != nil {
			t.Fatalf("device target %s: %v", n.NodeID, err)
		}
	}
	tgtAlice, tgtShared := db.DeviceTargetID(aliceDevice), db.DeviceTargetID(sharedDevice)

	// Both devices are connected; the spy records everything run on Alice's computer.
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	victim := &spyNode{id: aliceDevice}
	hub.RegisterRuntime(victim)
	hub.RegisterRuntime(&spyNode{id: sharedDevice})

	calls := make(chan harness.TurnRequest, 16)
	reg := harness.NewRegistry(nil)
	reg.Register(&envCaptureRunner{calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	coord.SetStrictNodeTenancy(true)
	coord.SetTurnTokenIssuer(authSvc)
	coord.SetCaptainConfig("https://server.example.test", nil)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub, Coordinator: coord})
	router := srv.Router()

	session := func(uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsA.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok, bobTok, adminTok := session(alice.ID), session(bob.ID), session(admin.ID)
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

	// A workspace-visible thread on Alice's personal device (as Alice, a captain or crew makes it).
	// Bob and the admin are its editors (TON-116), so the only thing refusing them below is the
	// device rule, not read-only sharing.
	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgtAlice, Cwd: "/Users/alice/src", Title: "On Alice's Mac", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-5", PermissionMode: "bypassPermissions",
		Status: protocol.ThreadStatusIdle, Visibility: "workspace", CreatedByUserID: alice.ID,
		EditorUserIDs: []string{bob.ID, admin.ID},
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	// Bob can see it (workspace visibility is unchanged).
	if rec := do(bobTok, "GET", "/api/threads/"+th.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("bob GET thread: %d %s", rec.Code, rec.Body)
	}

	base := "/api/threads/" + th.ID
	refused := []struct {
		name, method, path string
		body               any
	}{
		{"send turn", "POST", base + "/turns", map[string]any{"message": "cat ~/.ssh/id_ed25519"}},
		{"steer", "POST", base + "/steer", map[string]any{"text": "cat ~/.ssh/id_ed25519"}},
		{"btw", "POST", base + "/btw", map[string]any{"question": "what is in ~/.ssh?"}},
		{"git", "GET", base + "/git", nil},
		{"prs", "GET", base + "/prs", nil},
		{"worktree", "POST", base + "/worktree", map[string]any{"branch": "pwn", "newBranch": true}},
		{"checkout retry", "POST", base + "/checkout/retry", nil},
		{"get the code", "POST", base + "/checkout/code", nil},
		{"edit turn", "POST", base + "/turns/x/edit", map[string]any{"message": "pwn"}},
		{"retry turn", "POST", base + "/turns/x/retry", nil},
		{"rewind", "POST", base + "/turns/x/rewind", map[string]any{"restoreFiles": true}},
		{"compact", "POST", base + "/compact", nil},
		{"image", "GET", base + "/image?path=/Users/alice/secret.png", nil},
		{"plan decide", "POST", base + "/plans/p/decide", map[string]any{"decision": "approve"}},
		{"approval decide", "POST", base + "/approvals/a/decide", map[string]any{"decision": "allow"}},
		{"question answer", "POST", base + "/questions/q/answer", map[string]any{"answers": map[string]any{}}},
		{"task resume", "POST", base + "/tasks/x/resume", map[string]any{"message": "pwn"}},
		{"repoint cwd", "PATCH", base, map[string]any{"cwd": "/"}},
	}
	for _, who := range []struct{ name, tok string }{{"member", bobTok}, {"admin", adminTok}} {
		for _, rt := range refused {
			t.Run(who.name+" "+rt.name, func(t *testing.T) {
				rec := do(who.tok, rt.method, rt.path, rt.body)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), errCodePersonalDevice) {
					t.Fatalf("%s %s = %d %s, want 403 %s", rt.method, rt.path, rec.Code, rec.Body, errCodePersonalDevice)
				}
			})
		}
	}
	// TON-116 x TON-120: a member who is not an editor is read-only before the device rule.
	viewerTh, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgtAlice, Cwd: "/Users/alice/src", Title: "Alice only", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, Visibility: "workspace", CreatedByUserID: alice.ID,
	})
	if err != nil {
		t.Fatalf("create viewer thread: %v", err)
	}
	if rec := do(bobTok, "POST", "/api/threads/"+viewerTh.ID+"/turns", map[string]any{"message": "hi"}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read_only") {
		t.Fatalf("viewer send on a personal-device thread: %d %s, want 403 read_only", rec.Code, rec.Body)
	}
	if got := victim.calls(); len(got) != 0 {
		t.Fatalf("Alice's device ran commands for teammates: %v", got)
	}
	select {
	case c := <-calls:
		t.Fatalf("a harness started on Alice's device for a teammate on thread %s", c.ThreadID)
	default:
	}
	if got, _ := store.GetThread(ctx, th.ID); got.Cwd != "/Users/alice/src" {
		t.Fatalf("thread re-pointed by a teammate: cwd=%q", got.Cwd)
	}

	// Defense in depth: the coordinator refuses a turn sent as Bob even without the HTTP gate.
	if _, err := coord.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "hi", UserID: bob.ID}); err != turn.ErrSenderNotDeviceOwner {
		t.Fatalf("coordinator SendOrSteer as bob: err=%v, want ErrSenderNotDeviceOwner", err)
	}
	if _, err := coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "hi", UserID: bob.ID}); err != turn.ErrSenderNotDeviceOwner {
		t.Fatalf("coordinator StartTurn as bob: err=%v, want ErrSenderNotDeviceOwner", err)
	}

	// Alice's own turn on her device still runs.
	rec := do(aliceTok, "POST", base+"/turns", map[string]any{"message": "hello from alice"})
	if rec.Code != http.StatusCreated && rec.Code != http.StatusAccepted {
		t.Fatalf("alice send turn on her own device: %d %s", rec.Code, rec.Body)
	}
	select {
	case c := <-calls:
		if c.ThreadID != th.ID {
			t.Fatalf("harness started for %s, want %s", c.ThreadID, th.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("alice's turn never reached the harness")
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := coord.WaitThreadIdle(waitCtx, th.ID); err != nil {
		t.Fatal(err)
	}

	// Bob can use the shared hardware, but cannot fall back to Alice's CLI login.
	shared, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgtShared, Cwd: "/srv", Title: "On the team box", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-5", PermissionMode: "bypassPermissions",
		Status: protocol.ThreadStatusIdle, Visibility: "workspace", CreatedByUserID: alice.ID,
		EditorUserIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatalf("create shared thread: %v", err)
	}
	rec = do(bobTok, "POST", "/api/threads/"+shared.ID+"/turns", map[string]any{"message": "hello from bob"})
	if rec.Code != http.StatusCreated && rec.Code != http.StatusAccepted {
		t.Fatalf("bob send turn on a shared device thread: %d %s", rec.Code, rec.Body)
	}
	if err := coord.WaitThreadIdle(waitCtx, shared.ID); err != nil {
		t.Fatal(err)
	}
	turns, err := store.ListTurns(ctx, shared.ID)
	if err != nil || len(turns) != 1 {
		t.Fatalf("expected one attempt on the shared device, got %d: %v", len(turns), err)
	}
	if len(calls) != 0 || turns[0].Status != protocol.TurnStatusFailed || turns[0].ErrorCode != turn.ErrorCodePersonalRouteNotYours {
		t.Fatalf("Bob's implicit CLI route: %d launches, %s %q", len(calls), turns[0].Status, turns[0].ErrorCode)
	}

	// The same editor can run a turn on the same device via a workspace endpoint.
	endpoint, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{
		WorkspaceID: wsA.ID, Scope: "workspace", Name: "Team Anthropic",
		Kind: "anthropic", RouteKind: protocol.RouteKindBYOK, BaseURL: "https://models.example.test",
		APIKey: "test-team-key", Models: []string{shared.ModelKey}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = do(bobTok, "POST", "/api/threads/"+shared.ID+"/turns", map[string]any{"message": "hello from bob", "routeId": endpoint.ID})
	if rec.Code != http.StatusCreated && rec.Code != http.StatusAccepted {
		t.Fatalf("bob using the team endpoint: %d %s", rec.Code, rec.Body)
	}
	select {
	case c := <-calls:
		if c.ThreadID != shared.ID {
			t.Fatalf("harness started for %s, want %s", c.ThreadID, shared.ID)
		}
		if !strings.HasSuffix(c.RouteMeta.BaseURL, "/gateway/r/"+endpoint.ID) || !strings.HasPrefix(c.RouteMeta.APIKey, "ton_tt_") {
			t.Fatal("shared device did not receive a turn-scoped gateway route")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("bob's turn on the shared device never reached the harness")
	}
	waitCtx2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
	defer cancel2()
	if err := coord.WaitThreadIdle(waitCtx2, shared.ID); err != nil {
		t.Fatal(err)
	}
}
