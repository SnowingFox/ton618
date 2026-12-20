package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestRemovedMemberSharedSSHHostUnusableInAPIAndTurns is the end-to-end API + coordinator
// regression for TON-259: after a workspace member who added a shared SSH host is removed,
// remaining members cannot list it, probe/access its target routes, create threads on it,
// re-key it, or run turns on existing threads bound to it.
func TestRemovedMemberSharedSSHHostUnusableInAPIAndTurns(t *testing.T) {
	store := openAPITestDB(t)
	box, err := grants.NewSecretBox(grants.ParseSecretKey("ton259-api-test"))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	ctx := context.Background()

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-ton259-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	owner, ws := provision("owner")
	alice, _ := provision("alice")
	bob, _ := provision("bob")
	if err := store.AddWorkspaceMember(ctx, ws.ID, alice.ID, "member"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, bob.ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = ANY($1)`, []string{alice.ID, bob.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, alice.ID, bob.ID})
	})

	key, signer := sshTestKey(t)
	host, port, hostKey := startSSHHost(t, signer.PublicKey())
	sshTgt, sshDev, err := store.CreateSSHHost(ctx, db.SSHHostInput{
		WorkspaceID:    ws.ID,
		OwnerUserID:    alice.ID,
		Access:         "shared",
		Name:           "Alice Shared Devbox",
		Host:           host,
		Port:           port,
		User:           "dev",
		DefaultCwd:     "/tmp",
		PrivateKey:     key,
		KeyFingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		HostKey:        strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey))),
		HostKeyFP:      "ED25519 " + ssh.FingerprintSHA256(hostKey),
	})
	if err != nil {
		t.Fatalf("CreateSSHHost: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteSSHHost(context.Background(), sshTgt.ID) })

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	hub.SetSSHHostStore(store)

	calls := make(chan issueWakeCall, 8)
	reg := harness.NewRegistry(nil)
	reg.Register(&issueWakeFakeRunner{id: protocol.HarnessClaudeCode, calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetStrictNodeTenancy(true)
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
	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		Auth:        authSvc,
		KV:          kvMem,
		RealtimeHub: realtime.NewHub(store),
		NodeHub:     hub,
		Coordinator: coord,
	})
	router := srv.Router()

	session := func(uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	ownerTok := session(owner.ID)
	bobTok := session(bob.ID)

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

	// Create a thread owned by Bob bound to Alice's shared SSH host before Alice is removed.
	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        sshTgt.ID,
		Cwd:             "/tmp",
		Title:           "Bob thread on Alice SSH",
		Harness:         protocol.HarnessClaudeCode,
		ModelKey:        "claude-sonnet-4-5",
		Status:          protocol.ThreadStatusIdle,
		Visibility:      "workspace",
		CreatedByUserID: bob.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Before removal: Bob sees the shared SSH host in /api/targets.
	if rec := do(bobTok, http.MethodGet, "/api/targets", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), sshTgt.ID) {
		t.Fatalf("before removal GET /api/targets = %d %s, want ssh target listed", rec.Code, rec.Body)
	}

	// Owner removes Alice from the workspace via the real HTTP handler.
	if rec := do(ownerTok, http.MethodDelete, "/api/workspaces/"+ws.ID+"/members/"+alice.ID, nil); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("DELETE member alice = %d %s", rec.Code, rec.Body)
	}

	// 1. Remaining members no longer see the revoked SSH host in /api/targets.
	for _, who := range []struct{ name, tok string }{{"bob", bobTok}, {"owner", ownerTok}} {
		rec := do(who.tok, http.MethodGet, "/api/targets", nil)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), sshTgt.ID) {
			t.Fatalf("%s GET /api/targets after removal = %d %s, must exclude revoked SSH host", who.name, rec.Code, rec.Body)
		}
	}

	// 2. Direct target endpoints refuse the revoked SSH host with 404.
	for _, path := range []string{
		"/api/targets/" + sshTgt.ID + "/files?cwd=/tmp",
		"/api/targets/" + sshTgt.ID + "/dirs",
		"/api/targets/" + sshTgt.ID + "/git?cwd=/tmp",
	} {
		if rec := do(bobTok, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("bob GET %s after removal = %d %s, want 404", path, rec.Code, rec.Body)
		}
	}
	if rec := do(bobTok, http.MethodPost, "/api/targets/"+sshTgt.ID+"/probe", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bob POST probe after removal = %d %s, want 404", rec.Code, rec.Body)
	}

	// 3. Creating a new thread on the revoked SSH host is refused with 404.
	if rec := do(bobTok, http.MethodPost, "/api/threads", map[string]any{"title": "nope", "targetId": sshTgt.ID}); rec.Code != http.StatusNotFound {
		t.Fatalf("bob POST /api/threads on revoked ssh target = %d %s, want 404", rec.Code, rec.Body)
	}

	// 4. Re-keying the revoked SSH host is refused with 404.
	if rec := do(ownerTok, http.MethodPut, "/api/devices/"+sshDev.NodeID+"/ssh-key", map[string]any{
		"privateKey": string(key),
		"hostKey":    strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey))),
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("owner PUT ssh-key on revoked host = %d %s, want 404", rec.Code, rec.Body)
	}

	// 5. Running a turn on Bob's existing thread bound to the revoked SSH host MUST fail
	// (both via HTTP and directly via Coordinator) and never start a harness.
	if rec := do(bobTok, http.MethodPost, "/api/threads/"+th.ID+"/turns", map[string]any{"message": "whoami"}); rec.Code < 400 {
		t.Fatalf("bob POST turn on revoked SSH target = %d %s, want failure", rec.Code, rec.Body)
	}
	if _, err := coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "whoami", UserID: bob.ID}); !errors.Is(err, turn.ErrNodeNotAllowed) {
		t.Fatalf("coord.StartTurn on revoked SSH target = %v, want ErrNodeNotAllowed", err)
	}
	select {
	case c := <-calls:
		t.Fatalf("harness ran on revoked SSH host: %+v", c)
	default:
	}

	// 6. Verify OpenSSHHostKey and TouchSSHHost fail on the revoked SSH host.
	if _, err := store.OpenSSHHostKey(ctx, sshTgt.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("OpenSSHHostKey after removal = %v, want ErrNotFound", err)
	}
	if err := store.TouchSSHHost(ctx, sshDev.NodeID, true); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("TouchSSHHost after removal = %v, want ErrNotFound", err)
	}
}
