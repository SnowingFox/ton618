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
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TON-127: hostile repository URLs, branch names, paths, SSH/Docker fields and env names are
// refused at the API boundary (400) before anything is stored or run on a target.
func TestHostileTargetAndProjectInputRefused(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterRuntime(&spyNode{id: db.DefaultLocalNodeID})
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub})
	router := srv.Router()
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	suffix := randomHex(4)

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"ssh host is an option", map[string]any{"kind": "ssh", "ssh": map[string]any{"host": "-oProxyCommand=touch /tmp/ton127"}}},
		{"ssh alias is an option", map[string]any{"kind": "ssh", "ssh": map[string]any{"hostAlias": "-oProxyCommand=id"}}},
		{"ssh host with newline", map[string]any{"kind": "ssh", "ssh": map[string]any{"host": "h\nProxyCommand id"}}},
		{"ssh user is an option", map[string]any{"kind": "ssh", "ssh": map[string]any{"host": "h", "user": "-oProxyCommand=id"}}},
		{"ssh proxyJump with shell", map[string]any{"kind": "ssh", "ssh": map[string]any{"host": "h", "proxyJump": "b;touch /tmp/ton127"}}},
		{"ssh identity is an option", map[string]any{"kind": "ssh", "ssh": map[string]any{"host": "h", "identityFile": "-oProxyCommand=id"}}},
		{"ssh port out of range", map[string]any{"kind": "ssh", "ssh": map[string]any{"host": "h", "port": 70000}}},
		{"docker container is an option", map[string]any{"kind": "docker", "docker": map[string]any{"containerName": "--privileged"}}},
		{"docker user is an option", map[string]any{"kind": "docker", "docker": map[string]any{"containerName": "c", "user": "--privileged"}}},
		{"env name injects", map[string]any{"kind": "local", "env": map[string]string{"A;touch /tmp/ton127;B": "1"}}},
		{"env name with =", map[string]any{"kind": "local", "env": map[string]string{"PATH=/evil:": "1"}}},
		{"default cwd is an option", map[string]any{"kind": "local", "defaultCwd": "-rf"}},
		{"default cwd relative", map[string]any{"kind": "local", "defaultCwd": "../../etc"}},
	} {
		t.Run("POST /targets "+tc.name, func(t *testing.T) {
			tc.body["name"] = "hostile " + suffix
			if rec := do("POST", "/api/targets", tc.body); rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
	}

	// TON-160: an SSH host is never a bare target, however valid its fields.
	if rec := do("POST", "/api/targets", map[string]any{"name": "devbox " + suffix, "kind": "ssh", "ssh": map[string]any{"host": "devbox.example.com", "user": "first.last"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bare ssh target = %d, want 400: %s", rec.Code, rec.Body)
	}
	// A valid docker target is created, and PATCH with a hostile field is refused.
	rec := do("POST", "/api/targets", map[string]any{"name": "devbox " + suffix, "kind": "docker", "docker": map[string]any{"containerName": "devbox-" + suffix}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid docker target: %d %s", rec.Code, rec.Body)
	}
	var tgt protocol.ExecutionTarget
	_ = json.Unmarshal(rec.Body.Bytes(), &tgt)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM execution_targets WHERE id = $1`, tgt.ID)
	})
	if rec := do("PATCH", "/api/targets/"+tgt.ID, map[string]any{"docker": map[string]any{"user": "--privileged"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH hostile docker user = %d, want 400: %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", "/api/targets/"+tgt.ID, map[string]any{"name": "renamed " + suffix}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH name = %d: %s", rec.Code, rec.Body)
	}

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"ext:: transport", map[string]any{"repoUrl": "ext::sh -c touch% /tmp/ton127", "clone": true}},
		{"fd:: transport", map[string]any{"repoUrl": "fd::3", "clone": true}},
		{"upload-pack option", map[string]any{"repoUrl": "--upload-pack=touch /tmp/ton127", "clone": true}},
		{"file scheme", map[string]any{"repoUrl": "file:///etc", "clone": true}},
		{"local path", map[string]any{"repoUrl": "/srv/secret.git", "clone": true}},
		{"credentials in URL", map[string]any{"repoUrl": "https://user:pw@github.com/acme/web.git"}},
		{"newline in URL", map[string]any{"repoUrl": "https://github.com/acme/web.git\nid"}},
		{"branch is an option", map[string]any{"repoUrl": "https://github.com/acme/web.git", "defaultBranch": "--orphan"}},
		{"branch traversal", map[string]any{"repoUrl": "https://github.com/acme/web.git", "defaultBranch": "../../x"}},
		{"cwd is an option", map[string]any{"cwd": "-rf"}},
		{"cwd relative", map[string]any{"cwd": "dev/app"}},
	} {
		t.Run("POST /projects "+tc.name, func(t *testing.T) {
			tc.body["name"] = "hostile " + suffix
			tc.body["targetId"] = db.DefaultLocalTargetID
			if _, ok := tc.body["cwd"]; !ok {
				tc.body["cwd"] = "/tmp/ton127-never"
			}
			if rec := do("POST", "/api/projects", tc.body); rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
	}
	// Nothing of the above ran on the node.
	if n, ok := hub.GetNode(db.DefaultLocalNodeID); ok {
		if calls := n.(*spyNode).calls(); len(calls) != 0 {
			t.Fatalf("hostile input reached the node: %v", calls)
		}
	}
}

// TON-126/127: a project on another member's personal device is never read through that device:
// overview, file list and file content answer 403 teammate_device (no GitHub App here) and run
// nothing on it.
func TestProjectReadsNeverRunOnColleaguesPersonalDevice(t *testing.T) {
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
	if err := store.AddWorkspaceMember(ctx, wsA.ID, bob.ID, "member"); err != nil {
		t.Fatal(err)
	}
	device := "device-alice-ton127-" + randomHex(6)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = $1`, device)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = $1`, bob.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID})
	})
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: device, WorkspaceID: wsA.ID, Name: "Alice's Mac", Kind: "device", OwnerUserID: alice.ID, Access: "personal", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgtID := db.DeviceTargetID(device)
	if _, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: tgtID, WorkspaceID: wsA.ID, NodeID: device, Name: "Alice's Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}); err != nil {
		t.Fatal(err)
	}
	proj, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: wsA.ID, TargetID: tgtID, Name: "alice-private-" + randomHex(3), Cwd: "/Users/alice/secret"})
	if err != nil {
		t.Fatal(err)
	}

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	victim := &spyNode{id: device}
	hub.RegisterRuntime(victim)
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})
	router := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub, Billing: ledger, Ledger: ledger}).Router()
	tok := func(ws, uid string) string {
		t.Helper()
		s, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	get := func(token, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	bobTok, aliceTok := tok(wsA.ID, bob.ID), tok(wsA.ID, alice.ID)
	for _, p := range []string{"/overview", "/files", "/file?path=.env"} {
		if rec := get(bobTok, "/api/projects/"+proj.ID+p); rec.Code != http.StatusForbidden {
			t.Errorf("bob GET %s = %d, want 403: %s", p, rec.Code, rec.Body)
		}
	}
	if calls := victim.calls(); len(calls) != 0 {
		t.Fatalf("Alice's personal device ran commands for Bob: %v", calls)
	}
	// The owner still reads through her own device.
	_ = get(aliceTok, "/api/projects/"+proj.ID+"/file?path=README.md")
	if calls := victim.calls(); len(calls) == 0 {
		t.Fatal("the owner's own read never reached her device")
	}
}

// TON-127: a symlink inside the project tree never serves a file from outside it.
func TestTargetFileRefusesSymlinkEscape(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", ""))
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub}).Router()

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("fine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"abs-link":       secret,                         // file symlink to an absolute path outside
		"rel-link":       "../" + filepath.Base(outside), // dir symlink up and out
		"sub/inner-link": "../ok.txt",                    // stays inside: allowed
		"chain":          filepath.Join(dir, "abs-link"), // link to a link that escapes
	}
	for name, to := range links {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "outdir")); err != nil {
		t.Fatal(err)
	}
	get := func(rel string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/targets/"+db.DefaultLocalTargetID+"/file?cwd="+dir+"&path="+rel, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, rel := range []string{"abs-link", "outdir/secret.txt", "chain"} {
		rec := get(rel)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "TOP SECRET") {
			t.Errorf("GET %s = %d %s, want 404 without the secret", rel, rec.Code, rec.Body)
		}
	}
	for _, rel := range []string{"ok.txt", "sub/inner-link"} {
		if rec := get(rel); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fine") {
			t.Errorf("GET %s = %d %s, want the file", rel, rec.Code, rec.Body)
		}
	}
}
