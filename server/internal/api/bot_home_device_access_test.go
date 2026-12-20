package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// countingNode wraps a real NodeRuntime and records every Target() / ExecOnce() invocation so
// tests can assert both that authorized callers succeed and unauthorized callers never touch
// the device at all.
type countingNode struct {
	inner node.NodeRuntime
	mu    sync.Mutex
	calls []string
}

func (n *countingNode) Info() protocol.NodeInfo { return n.inner.Info() }

func (n *countingNode) record(cmd string) {
	n.mu.Lock()
	n.calls = append(n.calls, cmd)
	n.mu.Unlock()
}

func (n *countingNode) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.calls)
}

func (n *countingNode) reset() {
	n.mu.Lock()
	n.calls = nil
	n.mu.Unlock()
}

func (n *countingNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	inner, err := n.inner.Target(cfg)
	if err != nil {
		return nil, err
	}
	return &countingExecTarget{ExecutionTarget: inner, onExec: n.record}, nil
}

func (n *countingNode) ReadFile(ctx context.Context, path string) ([]byte, error) {
	n.record("ReadFile:" + path)
	return n.inner.ReadFile(ctx, path)
}

func (n *countingNode) HTTPGetLocal(ctx context.Context, u string) ([]byte, int, error) {
	n.record("HTTPGetLocal:" + u)
	return n.inner.HTTPGetLocal(ctx, u)
}

func (n *countingNode) ProxyHTTP(ctx context.Context, req node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	n.record("ProxyHTTP:" + req.URL)
	return n.inner.ProxyHTTP(ctx, req)
}

func (n *countingNode) DiscoverDocker(ctx context.Context) ([]protocol.DockerContainerInfo, error) {
	n.record("DiscoverDocker")
	return n.inner.DiscoverDocker(ctx)
}

type countingExecTarget struct {
	target.ExecutionTarget
	onExec func(string)
}

func (t *countingExecTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if t.onExec != nil {
		t.onExec(req.Command + " " + strings.Join(req.Args, " "))
	}
	return t.ExecutionTarget.ExecOnce(ctx, req)
}

// TestBotHomePersonalDeviceIsolation is the TON-258 regression:
// non-owner workspace members (viewer, editor, admin) and non-owner turn tokens must receive
// 403 personal_device on all bot-home endpoints (soul, memory, files, file including CREW.md
// and NOTES.md) for a captain running on another member's personal device, with zero commands
// reaching the device. The device owner (and owner's turn token) still gets 200/201, and
// shared-device / Cloud captains stay accessible to workspace members per normal sharing rules.
func TestBotHomePersonalDeviceIsolation(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-ton258-" + randomHex(4) + "@example.com"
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
	viewer, _ := provision("viewer")
	admin, _ := provision("admin")
	for _, m := range []struct {
		uid, role string
	}{
		{bob.ID, "member"},
		{viewer.ID, "member"},
		{admin.ID, "admin"},
	} {
		if err := store.AddWorkspaceMember(ctx, wsA.ID, m.uid, m.role); err != nil {
			t.Fatalf("add member %s: %v", m.uid, err)
		}
	}

	suffix := randomHex(6)
	aliceDevice := "device-alice-" + suffix
	sharedDevice := "device-shared-" + suffix
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE workspace_id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = ANY($1)`, []string{aliceDevice, sharedDevice})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = ANY($1)`, []string{bob.ID, viewer.ID, admin.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID, viewer.ID, admin.ID})
	})

	aliceHome := t.TempDir()
	sharedHome := t.TempDir()
	for _, d := range []struct {
		row db.PairedDeviceRow
		dir string
	}{
		{db.PairedDeviceRow{NodeID: aliceDevice, WorkspaceID: wsA.ID, Name: "Alice's Mac", Hostname: "alice-mac", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: alice.ID}, aliceHome},
		{db.PairedDeviceRow{NodeID: sharedDevice, WorkspaceID: wsA.ID, Name: "Shared Box", Hostname: "shared-box", OS: "linux", Arch: "amd64", Kind: "device", Access: "shared", OwnerUserID: alice.ID}, sharedHome},
	} {
		dev, err := store.CreatePairedDevice(ctx, d.row)
		if err != nil {
			t.Fatalf("create device %s: %v", d.row.NodeID, err)
		}
		tgt, err := store.EnsureDeviceTarget(ctx, dev)
		if err != nil {
			t.Fatalf("device target %s: %v", d.row.NodeID, err)
		}
		tgt.DefaultCwd = d.dir
		tgt.Env = map[string]string{"HOME": d.dir}
		if _, err := store.UpdateTarget(ctx, tgt); err != nil {
			t.Fatalf("update device target %s: %v", d.row.NodeID, err)
		}
	}
	tgtAlice := db.DeviceTargetID(aliceDevice)
	tgtShared := db.DeviceTargetID(sharedDevice)

	aliceBotHomeDir := filepath.Join(aliceHome, "bot-alice")
	if err := os.MkdirAll(filepath.Join(aliceBotHomeDir, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"SOUL.md":          "# Alice Personal Captain\n\nSecret local persona.\n",
		"CREW.md":          "# Crew Rules\n\nPrivate rules.\n",
		"NOTES.md":         "# Notes\n\nPrivate scratch notes.\n",
		"MEMORY.md":        "# Memory\n\n- 2026-12-20 Alice local secret fact\n",
		"memory/secret.md": "# Secret Note\n\nDo not leak.\n",
	} {
		if err := os.WriteFile(filepath.Join(aliceBotHomeDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	sharedBotHomeDir := filepath.Join(sharedHome, "bot-shared")
	if err := os.MkdirAll(filepath.Join(sharedBotHomeDir, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedBotHomeDir, "SOUL.md"), []byte("# Shared Captain\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	aliceSpy := &countingNode{inner: node.NewEmbeddedLocalNode(aliceDevice, wsA.ID, "", aliceHome)}
	hub.RegisterRuntime(aliceSpy)
	hub.RegisterRuntime(node.NewEmbeddedLocalNode(sharedDevice, wsA.ID, "", sharedHome))

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub})
	router := srv.Router()

	session := func(uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsA.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok := session(alice.ID)
	bobTok := session(bob.ID)
	viewerTok := session(viewer.ID)
	adminTok := session(admin.ID)

	// Workspace-visible captain on Alice's personal Mac. Bob and admin are editors so read_only
	// alone would NOT stop them; viewer is a non-editor workspace member.
	aliceBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     wsA.ID,
		TargetID:        tgtAlice,
		Cwd:             aliceBotHomeDir,
		BotHome:         aliceBotHomeDir,
		Title:           "Alice Personal Captain",
		IsCaptain:       true,
		Visibility:      "workspace",
		CreatedByUserID: alice.ID,
		EditorUserIDs:   []string{bob.ID, admin.ID},
	})
	if err != nil {
		t.Fatalf("create alice bot: %v", err)
	}
	// A crew thread of Alice's captain on Alice's personal Mac (for /stack test and turn tokens).
	aliceCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     wsA.ID,
		TargetID:        tgtAlice,
		Cwd:             aliceBotHomeDir,
		Branch:          "feat/alice-branch",
		Title:           "Alice Crew",
		CaptainID:       aliceBot.ID,
		Visibility:      "workspace",
		CreatedByUserID: alice.ID,
		EditorUserIDs:   []string{bob.ID},
	})
	if err != nil {
		t.Fatalf("create alice crew: %v", err)
	}
	// Bob's workspace-visible thread on the shared device (source for Bob's turn token).
	bobThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     wsA.ID,
		TargetID:        tgtShared,
		Cwd:             sharedHome,
		Title:           "Bob Thread",
		Visibility:      "workspace",
		CreatedByUserID: bob.ID,
	})
	if err != nil {
		t.Fatalf("create bob thread: %v", err)
	}
	// Shared-device captain (remains accessible to teammates).
	sharedBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     wsA.ID,
		TargetID:        tgtShared,
		Cwd:             sharedBotHomeDir,
		BotHome:         sharedBotHomeDir,
		Title:           "Shared Captain",
		IsCaptain:       true,
		Visibility:      "workspace",
		CreatedByUserID: alice.ID,
		EditorUserIDs:   []string{bob.ID},
	})
	if err != nil {
		t.Fatalf("create shared bot: %v", err)
	}
	// Cloud captain (remains accessible to teammates).
	cloudTgt, err := store.EnsureCloudTarget(ctx, wsA.ID)
	if err != nil {
		t.Fatalf("cloud target: %v", err)
	}
	cloudBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     wsA.ID,
		TargetID:        cloudTgt.ID,
		Title:           "Cloud Captain",
		IsCaptain:       true,
		Visibility:      "workspace",
		CreatedByUserID: alice.ID,
		EditorUserIDs:   []string{bob.ID},
	})
	if err != nil {
		t.Fatalf("create cloud bot: %v", err)
	}

	bobTurnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, bob.ID, bobThread.ID, "tu-bob", "", "", time.Hour)
	if err != nil {
		t.Fatalf("bob turn token: %v", err)
	}
	// Even a turn token issued for Bob on Alice's captain/crew must still fail personal_device.
	bobOnAliceCrewTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, bob.ID, aliceCrew.ID, "tu-bob-crew", "", "", time.Hour)
	if err != nil {
		t.Fatalf("bob crew turn token: %v", err)
	}
	bobOnAliceBotTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, bob.ID, aliceBot.ID, "tu-bob-bot", "", "", time.Hour)
	if err != nil {
		t.Fatalf("bob bot turn token: %v", err)
	}
	aliceTurnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, alice.ID, aliceBot.ID, "tu-alice", "", "", time.Hour)
	if err != nil {
		t.Fatalf("alice turn token: %v", err)
	}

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

	base := "/api/bots/" + aliceBot.ID
	readRoutes := []struct {
		name, method, path string
		body               any
	}{
		{"get soul", http.MethodGet, base + "/soul", nil},
		{"get memory", http.MethodGet, base + "/memory", nil},
		{"list files", http.MethodGet, base + "/files", nil},
		{"get SOUL.md", http.MethodGet, base + "/file?path=SOUL.md", nil},
		{"get CREW.md", http.MethodGet, base + "/file?path=CREW.md", nil},
		{"get NOTES.md", http.MethodGet, base + "/file?path=NOTES.md", nil},
		{"get memory note", http.MethodGet, base + "/file?path=memory/secret.md", nil},
	}
	writeRoutes := []struct {
		name, method, path string
		body               any
	}{
		{"put soul", http.MethodPut, base + "/soul", map[string]any{"soul": "# Hijacked\n"}},
		{"post memory", http.MethodPost, base + "/memory", map[string]any{"fact": "Injected by teammate"}},
		{"put CREW.md", http.MethodPut, base + "/file", map[string]any{"path": "CREW.md", "content": "# Hijacked\n"}},
		{"put NOTES.md", http.MethodPut, base + "/file", map[string]any{"path": "NOTES.md", "content": "# Hijacked\n"}},
	}

	// 1. Non-owner humans (viewer, editor, admin) get 403 personal_device on ALL bot-home reads & writes.
	aliceSpy.reset()
	for _, who := range []struct{ name, tok string }{
		{"viewer", viewerTok},
		{"editor", bobTok},
		{"admin", adminTok},
	} {
		for _, rt := range append(append([]struct {
			name, method, path string
			body               any
		}{}, readRoutes...), writeRoutes...) {
			t.Run(who.name+" "+rt.name, func(t *testing.T) {
				rec := do(who.tok, rt.method, rt.path, rt.body)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), errCodePersonalDevice) {
					t.Fatalf("%s %s %s = %d %s, want 403 %s", who.name, rt.method, rt.path, rec.Code, rec.Body, errCodePersonalDevice)
				}
			})
		}
	}

	// 2. Non-owner turn tokens get 403 personal_device on bot-home reads & writes too.
	for _, rt := range readRoutes {
		t.Run("bob turn token "+rt.name, func(t *testing.T) {
			rec := do(bobTurnTok, rt.method, rt.path, rt.body)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), errCodePersonalDevice) {
				t.Fatalf("bob turn %s %s = %d %s, want 403 %s", rt.method, rt.path, rec.Code, rec.Body, errCodePersonalDevice)
			}
		})
	}
	for _, rt := range writeRoutes {
		t.Run("bob bot turn token "+rt.name, func(t *testing.T) {
			rec := do(bobOnAliceBotTok, rt.method, rt.path, rt.body)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), errCodePersonalDevice) {
				t.Fatalf("bob bot turn %s %s = %d %s, want 403 %s", rt.method, rt.path, rec.Code, rec.Body, errCodePersonalDevice)
			}
		})
	}
	for _, rt := range readRoutes {
		t.Run("bob crew turn token "+rt.name, func(t *testing.T) {
			rec := do(bobOnAliceCrewTok, rt.method, rt.path, rt.body)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), errCodePersonalDevice) {
				t.Fatalf("bob crew turn %s %s = %d %s, want 403 %s", rt.method, rt.path, rec.Code, rec.Body, errCodePersonalDevice)
			}
		})
	}

	// 3. YM-223-1: DB-backed /api/captains/{id}/memory (and /api/bots/{id}/memory/{entryId}) must
	// also enforce 403 personal_device for non-owners and leave Postgres memory rows untouched.
	seededEntry, _, err := store.CreateCaptainMemory(ctx, db.CreateCaptainMemoryInput{
		WorkspaceID:  wsA.ID,
		CaptainID:    aliceBot.ID,
		Kind:         protocol.MemoryKindFact,
		Text:         "Alice DB memory entry",
		Source:       protocol.MemorySourcePerson,
		AuthorUserID: alice.ID,
		AuthorName:   "Alice",
	})
	if err != nil {
		t.Fatalf("seed captain memory: %v", err)
	}
	captainMemRoutes := []struct {
		name, method, path string
		body               any
	}{
		{"list captain memory", http.MethodGet, "/api/captains/" + aliceBot.ID + "/memory", nil},
		{"get captain memory entry", http.MethodGet, "/api/captains/" + aliceBot.ID + "/memory/" + seededEntry.ID, nil},
		{"get bot memory entry alias", http.MethodGet, "/api/bots/" + aliceBot.ID + "/memory/" + seededEntry.ID, nil},
		{"create captain memory", http.MethodPost, "/api/captains/" + aliceBot.ID + "/memory", map[string]any{"kind": "fact", "text": "editor db note"}},
		{"patch captain memory", http.MethodPatch, "/api/captains/" + aliceBot.ID + "/memory/" + seededEntry.ID, map[string]any{"text": "hijacked"}},
		{"patch bot memory alias", http.MethodPatch, "/api/bots/" + aliceBot.ID + "/memory/" + seededEntry.ID, map[string]any{"pinned": true}},
		{"delete captain memory", http.MethodDelete, "/api/captains/" + aliceBot.ID + "/memory/" + seededEntry.ID, nil},
		{"delete bot memory alias", http.MethodDelete, "/api/bots/" + aliceBot.ID + "/memory/" + seededEntry.ID, nil},
	}
	for _, who := range []struct{ name, tok string }{
		{"viewer", viewerTok},
		{"editor", bobTok},
		{"admin", adminTok},
		{"bob bot turn token", bobOnAliceBotTok},
	} {
		for _, rt := range captainMemRoutes {
			t.Run("YM-223-1 "+who.name+" "+rt.name, func(t *testing.T) {
				rec := do(who.tok, rt.method, rt.path, rt.body)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), errCodePersonalDevice) {
					t.Fatalf("%s %s %s = %d %s, want 403 %s", who.name, rt.method, rt.path, rec.Code, rec.Body, errCodePersonalDevice)
				}
			})
		}
	}
	// Verify Postgres captain_memories row is completely unchanged after all non-owner attempts.
	afterEntries, err := store.ListAllActiveCaptainMemories(ctx, aliceBot.ID)
	if err != nil {
		t.Fatalf("list captain memories after non-owner attempts: %v", err)
	}
	if len(afterEntries) != 1 || afterEntries[0].ID != seededEntry.ID || afterEntries[0].Text != "Alice DB memory entry" || afterEntries[0].Pinned {
		t.Fatalf("Alice's Postgres captain memories were mutated by non-owner: %+v", afterEntries)
	}

	// /api/bots/{id}/stack MUST NOT touch Alice's personal Mac either.
	_ = do(bobTok, http.MethodGet, "/api/bots/"+aliceBot.ID+"/stack", nil)
	if got := aliceSpy.count(); got != 0 {
		t.Fatalf("Alice's personal device executed %d command(s) for non-owners: %v", got, aliceSpy.calls)
	}
	// Verify Alice's local files were never modified by any non-owner request.
	if b, _ := os.ReadFile(filepath.Join(aliceBotHomeDir, "SOUL.md")); !strings.Contains(string(b), "Secret local persona") {
		t.Fatalf("Alice's SOUL.md was altered: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(aliceBotHomeDir, "MEMORY.md")); strings.Contains(string(b), "editor db note") || strings.Contains(string(b), "Injected") {
		t.Fatalf("Alice's MEMORY.md was altered by non-owner: %q", string(b))
	}

	// 4. Owner Alice and Alice's own turn token still succeed (200/201) on all bot-home and captain memory routes.
	for _, who := range []struct{ name, tok string }{
		{"alice", aliceTok},
		{"alice turn token", aliceTurnTok},
	} {
		for _, rt := range readRoutes {
			rec := do(who.tok, rt.method, rt.path, rt.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s %s = %d %s, want 200", who.name, rt.method, rt.path, rec.Code, rec.Body)
			}
		}
		rec := do(who.tok, http.MethodPut, base+"/soul", map[string]any{"soul": "# Updated by " + who.name + "\n"})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s PUT soul = %d %s, want 200", who.name, rec.Code, rec.Body)
		}
		rec = do(who.tok, http.MethodPut, base+"/file", map[string]any{"path": "CREW.md", "content": "# Crew by " + who.name + "\n"})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s PUT file = %d %s, want 200", who.name, rec.Code, rec.Body)
		}
		rec = do(who.tok, http.MethodPost, base+"/memory", map[string]any{"fact": "Fact added by " + who.name})
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("%s POST memory = %d %s, want 200/201", who.name, rec.Code, rec.Body)
		}
		rec = do(who.tok, http.MethodGet, "/api/captains/"+aliceBot.ID+"/memory", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET captain memory = %d %s, want 200", who.name, rec.Code, rec.Body)
		}
		rec = do(who.tok, http.MethodPost, "/api/captains/"+aliceBot.ID+"/memory", map[string]any{"kind": "fact", "text": "Owner captain memory by " + who.name})
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("%s POST captain memory = %d %s, want 200/201", who.name, rec.Code, rec.Body)
		}
		var created protocol.CaptainMemoryMutationResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		if rec = do(who.tok, http.MethodPatch, "/api/captains/"+aliceBot.ID+"/memory/"+created.Entry.ID, map[string]any{"pinned": true}); rec.Code != http.StatusOK {
			t.Fatalf("%s PATCH captain memory = %d %s, want 200", who.name, rec.Code, rec.Body)
		}
		if rec = do(who.tok, http.MethodDelete, "/api/captains/"+aliceBot.ID+"/memory/"+created.Entry.ID, nil); rec.Code != http.StatusOK {
			t.Fatalf("%s DELETE captain memory = %d %s, want 200", who.name, rec.Code, rec.Body)
		}
	}

	// 5. Shared-device captain keeps working for workspace members (viewer read 200 / write read_only; editor CRUD 200/201).
	if rec := do(viewerTok, http.MethodGet, "/api/bots/"+sharedBot.ID+"/soul", nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET shared bot soul = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(viewerTok, http.MethodPut, "/api/bots/"+sharedBot.ID+"/soul", map[string]any{"soul": "nope"}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read_only") {
		t.Fatalf("viewer PUT shared bot soul = %d %s, want 403 read_only", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPut, "/api/bots/"+sharedBot.ID+"/soul", map[string]any{"soul": "# Shared Updated\n"}); rec.Code != http.StatusOK {
		t.Fatalf("editor PUT shared bot soul = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodGet, "/api/bots/"+sharedBot.ID+"/memory", nil); rec.Code != http.StatusOK {
		t.Fatalf("editor GET shared bot memory = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(viewerTok, http.MethodGet, "/api/captains/"+sharedBot.ID+"/memory", nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET shared captain memory = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(viewerTok, http.MethodPost, "/api/captains/"+sharedBot.ID+"/memory", map[string]any{"kind": "fact", "text": "nope"}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read_only") {
		t.Fatalf("viewer POST shared captain memory = %d %s, want 403 read_only", rec.Code, rec.Body)
	}
	sharedCreateRec := do(bobTok, http.MethodPost, "/api/captains/"+sharedBot.ID+"/memory", map[string]any{"kind": "fact", "text": "Shared captain fact"})
	if sharedCreateRec.Code != http.StatusCreated {
		t.Fatalf("editor POST shared captain memory = %d %s, want 201", sharedCreateRec.Code, sharedCreateRec.Body)
	}
	var sharedMem protocol.CaptainMemoryMutationResponse
	_ = json.Unmarshal(sharedCreateRec.Body.Bytes(), &sharedMem)
	if rec := do(bobTok, http.MethodPatch, "/api/captains/"+sharedBot.ID+"/memory/"+sharedMem.Entry.ID, map[string]any{"pinned": true}); rec.Code != http.StatusOK {
		t.Fatalf("editor PATCH shared captain memory = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodDelete, "/api/captains/"+sharedBot.ID+"/memory/"+sharedMem.Entry.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("editor DELETE shared captain memory = %d %s, want 200", rec.Code, rec.Body)
	}

	// 6. Cloud captain keeps working for teammates on both legacy and /api/captains/{id}/memory endpoints.
	if rec := do(viewerTok, http.MethodGet, "/api/bots/"+cloudBot.ID+"/memory", nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET cloud bot memory = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPost, "/api/bots/"+cloudBot.ID+"/memory", map[string]any{"fact": "Cloud shared fact"}); rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("editor POST cloud bot memory = %d %s, want 200/201", rec.Code, rec.Body)
	}
	if rec := do(viewerTok, http.MethodGet, "/api/captains/"+cloudBot.ID+"/memory", nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET cloud captain memory = %d %s, want 200", rec.Code, rec.Body)
	}
	cloudCreateRec := do(bobTok, http.MethodPost, "/api/captains/"+cloudBot.ID+"/memory", map[string]any{"kind": "fact", "text": "Cloud captain memory fact"})
	if cloudCreateRec.Code != http.StatusCreated {
		t.Fatalf("editor POST cloud captain memory = %d %s, want 201", cloudCreateRec.Code, cloudCreateRec.Body)
	}
	var cloudMem protocol.CaptainMemoryMutationResponse
	_ = json.Unmarshal(cloudCreateRec.Body.Bytes(), &cloudMem)
	if rec := do(bobTok, http.MethodPatch, "/api/captains/"+cloudBot.ID+"/memory/"+cloudMem.Entry.ID, map[string]any{"pinned": true}); rec.Code != http.StatusOK {
		t.Fatalf("editor PATCH cloud captain memory = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodDelete, "/api/captains/"+cloudBot.ID+"/memory/"+cloudMem.Entry.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("editor DELETE cloud captain memory = %d %s, want 200", rec.Code, rec.Body)
	}
}
