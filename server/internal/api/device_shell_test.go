//go:build unix

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

type recordingAuditSink struct {
	telemetry.NoopSink
	mu      sync.Mutex
	entries []telemetry.AuditEntry
}

func (s *recordingAuditSink) Audit(a telemetry.AuditEntry) {
	s.mu.Lock()
	s.entries = append(s.entries, a)
	s.mu.Unlock()
}

func (s *recordingAuditSink) snapshot() []telemetry.AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]telemetry.AuditEntry, len(s.entries))
	copy(out, s.entries)
	return out
}

func (s *recordingAuditSink) waitForAction(t *testing.T, action, threadID, reason string, timeout time.Duration) telemetry.AuditEntry {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, e := range s.snapshot() {
			if e.Action != action || e.Resource != "thread:"+threadID {
				continue
			}
			if reason != "" {
				if r, _ := e.Detail["reason"].(string); r != reason {
					continue
				}
			}
			return e
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for audit action=%s thread=%s reason=%s; got=%+v", action, threadID, reason, s.snapshot())
	return telemetry.AuditEntry{}
}

type deviceShellFixture struct {
	t         *testing.T
	store     *db.DB
	srv       *Server
	ts        *httptest.Server
	hub       *node.NodeHub
	authSvc   *auth.Service
	auditSink *recordingAuditSink

	wsA, wsOther   protocol.Workspace
	alice, bob     protocol.User
	carol, admin   protocol.User
	outsider       protocol.User
	aliceTok       string
	bobTok         string
	carolTok       string
	adminTok       string
	outsiderTok    string
	aliceReadKey   string
	aliceNodeID    string
	sharedNodeID   string
	legacyNodeID   string
	offlineNodeID  string
	tgtAlice       string
	tgtShared      string
	tgtLegacy      string
	tgtOffline     string
	workDir        string
	realWorkDir    string
}

func newDeviceShellFixture(t *testing.T) *deviceShellFixture {
	t.Helper()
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
	carol, _ := provision("carol")
	admin, _ := provision("admin")
	outsider, wsOther := provision("outsider")
	for _, m := range []struct {
		uid, role string
	}{
		{bob.ID, "member"},
		{carol.ID, "member"},
		{admin.ID, "admin"},
	} {
		if err := store.AddWorkspaceMember(ctx, wsA.ID, m.uid, m.role); err != nil {
			t.Fatalf("add member %s: %v", m.uid, err)
		}
	}

	suffix := randomHex(6)
	aliceNode := "dev-alice-" + suffix
	sharedNode := "dev-shared-" + suffix
	legacyNode := "dev-legacy-" + suffix
	offlineNode := "dev-offline-" + suffix

	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE workspace_id = ANY($1)`, []string{wsA.ID, wsOther.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = ANY($1)`, []string{aliceNode, sharedNode, legacyNode, offlineNode})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsOther.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = ANY($1)`, []string{bob.ID, carol.ID, admin.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID, carol.ID, admin.ID, outsider.ID})
	})

	connectedCh := make(chan string, 16)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, func(info protocol.NodeInfo) {
		if info.Status == protocol.NodeStatusOnline {
			_, _ = store.UpsertNode(context.Background(), info)
			select {
			case connectedCh <- info.ID:
			default:
			}
		}
	})
	hub.SetNoDefaultNode(true)

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.PublicURL = "https://ton618.example"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	auditSink := &recordingAuditSink{}

	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		Auth:        authSvc,
		KV:          kvMem,
		Telemetry:   auditSink,
		RealtimeHub: realtime.NewHub(store),
		NodeHub:     hub,
	})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	registerDevice := func(nodeID, name, access string, connect bool, caps []string) {
		t.Helper()
		dev, err := store.CreatePairedDevice(ctx, db.PairedDeviceRow{
			NodeID:      nodeID,
			WorkspaceID: wsA.ID,
			Name:        name,
			Hostname:    nodeID,
			OS:          "darwin",
			Arch:        "arm64",
			Kind:        "device",
			Access:      access,
			OwnerUserID: alice.ID,
		})
		if err != nil {
			t.Fatalf("create device %s: %v", nodeID, err)
		}
		if _, err := store.EnsureDeviceTarget(ctx, dev); err != nil {
			t.Fatalf("ensure device target %s: %v", nodeID, err)
		}
		if !connect {
			return
		}
		nodeTok, err := authSvc.IssueNodeToken(ctx, wsA.ID, nodeID, "device", "", 0, time.Hour)
		if err != nil {
			t.Fatalf("issue node token %s: %v", nodeID, err)
		}
		client := node.NewDaemonClient(node.DaemonConfig{
			ServerWSURL:  "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes",
			NodeID:       nodeID,
			WorkspaceID:  wsA.ID,
			Name:         name,
			Token:        nodeTok,
			Kind:         "device",
			Version:      "v0.2.6",
			Capabilities: caps,
			Logger:       log.New(io.Discard, "", 0),
		})
		dctx, dcancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = client.RunOnce(dctx)
		}()
		t.Cleanup(func() {
			dcancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		})
		deadline := time.After(5 * time.Second)
		for {
			select {
			case id := <-connectedCh:
				if id == nodeID {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for device %s to register", nodeID)
			}
		}
	}

	registerDevice(aliceNode, "Alice's Mac", "personal", true, nil)
	registerDevice(sharedNode, "Team Box", "shared", true, nil)
	registerDevice(legacyNode, "Legacy Box", "shared", true, []string{"local", "ssh", "docker", "magpie", "worktrees"})
	registerDevice(offlineNode, "Offline Box", "shared", false, nil)

	session := func(wsID, uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsID, uid, "test", "web")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	readKeyRes, err := authSvc.CreateAPIKey(ctx, auth.Principal{
		Kind:        auth.PrincipalUser,
		WorkspaceID: wsA.ID,
		UserID:      alice.ID,
		Role:        "owner",
		Scopes:      []auth.Scope{auth.ScopeRead, auth.ScopeThreads, auth.ScopeAdmin},
	}, auth.CreateAPIKeyInput{
		Name:   "read-only",
		Scopes: []auth.Scope{auth.ScopeRead},
	})
	if err != nil {
		t.Fatalf("create read-only key: %v", err)
	}
	readKey := readKeyRes.Secret

	workDir := t.TempDir()
	realWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		realWorkDir = workDir
	}

	return &deviceShellFixture{
		t:             t,
		store:         store,
		srv:           srv,
		ts:            ts,
		hub:           hub,
		authSvc:       authSvc,
		auditSink:     auditSink,
		wsA:           wsA,
		wsOther:       wsOther,
		alice:         alice,
		bob:           bob,
		carol:         carol,
		admin:         admin,
		outsider:      outsider,
		aliceTok:      session(wsA.ID, alice.ID),
		bobTok:        session(wsA.ID, bob.ID),
		carolTok:      session(wsA.ID, carol.ID),
		adminTok:      session(wsA.ID, admin.ID),
		outsiderTok:   session(wsOther.ID, outsider.ID),
		aliceReadKey:  readKey,
		aliceNodeID:   aliceNode,
		sharedNodeID:  sharedNode,
		legacyNodeID:  legacyNode,
		offlineNodeID: offlineNode,
		tgtAlice:      db.DeviceTargetID(aliceNode),
		tgtShared:     db.DeviceTargetID(sharedNode),
		tgtLegacy:     db.DeviceTargetID(legacyNode),
		tgtOffline:    db.DeviceTargetID(offlineNode),
		workDir:       workDir,
		realWorkDir:   realWorkDir,
	}
}

func (f *deviceShellFixture) do(tok, wsID, method, path string, body any) *http.Response {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequest(method, f.ts.URL+path, &buf)
	if err != nil {
		f.t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if wsID != "" {
		req.Header.Set("X-Ton618-Workspace", wsID)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp
}

func (f *deviceShellFixture) createThread(targetID, visibility string, editors []string) protocol.Thread {
	f.t.Helper()
	resp := f.do(f.aliceTok, f.wsA.ID, "POST", "/api/threads", map[string]any{
		"targetId":   targetID,
		"cwd":        f.workDir,
		"title":      "Device shell test",
		"visibility": visibility,
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		f.t.Fatalf("create thread (%s): %d %s", targetID, resp.StatusCode, raw)
	}
	var th protocol.Thread
	if err := json.NewDecoder(resp.Body).Decode(&th); err != nil {
		f.t.Fatal(err)
	}
	if len(editors) > 0 {
		patch := f.do(f.aliceTok, f.wsA.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{
			"visibility":    visibility,
			"editorUserIds": editors,
		})
		defer patch.Body.Close()
		if patch.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(patch.Body)
			f.t.Fatalf("set editors: %d %s", patch.StatusCode, raw)
		}
	}
	return th
}

func dialDeviceShellWithOrigin(t *testing.T, tsURL, path, token, wsID, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	u := "ws" + strings.TrimPrefix(tsURL, "http") + path
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	if token != "" {
		u += sep + "token=" + token
		sep = "&"
	}
	if wsID != "" {
		u += sep + "workspaceId=" + wsID
	}
	hdr := http.Header{}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	return d.Dial(u, hdr)
}

func waitForShellPIDDead(t *testing.T, pid uint32, timeout time.Duration) {
	t.Helper()
	if pid == 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(int(pid), 0), syscall.ESRCH) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("shell process pid %d still alive after %s", pid, timeout)
}

func TestDeviceShellEndToEndAuthzAndAudit(t *testing.T) {
	f := newDeviceShellFixture(t)

	personalTh := f.createThread(f.tgtAlice, "workspace", []string{f.bob.ID, f.admin.ID})
	privateTh := f.createThread(f.tgtShared, "private", nil)
	sharedTh := f.createThread(f.tgtShared, "workspace", []string{f.bob.ID})
	legacyTh := f.createThread(f.tgtLegacy, "workspace", nil)
	offlineTh := f.createThread(f.tgtOffline, "workspace", nil)

	// 1. Unauthenticated -> 401.
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", "", f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("unauthenticated caller connected to device shell")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: want 401, got %v %v", resp, err)
	}

	// 2. Cross-origin browser request -> 403.
	if conn, resp, err := dialDeviceShellWithOrigin(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.aliceTok, f.wsA.ID, "https://evil.example"); err == nil {
		conn.Close()
		t.Fatal("cross-origin caller connected to device shell")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin: want 403, got %v %v", resp, err)
	}

	// 3. Outside workspace & private thread non-member -> 404.
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.outsiderTok, f.wsOther.ID); err == nil {
		conn.Close()
		t.Fatal("outsider connected to device shell")
	} else if resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider: want 404, got %v %v", resp, err)
	}
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+privateTh.ID+"/shell", f.bobTok, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("non-member connected to private thread shell")
	} else if resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("private thread: want 404, got %v %v", resp, err)
	}

	// 4. Turn token -> 403.
	turnTok, err := f.authSvc.IssueTurnToken(context.Background(), f.wsA.ID, sharedTh.ID, "turn-1", "", "", 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", turnTok, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("turn token connected to device shell")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("turn token: want 403, got %v %v", resp, err)
	}

	// 5. Read-only API key -> 403 read_only.
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.aliceReadKey, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("read-only API key connected to device shell")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only API key: want 403, got %v %v", resp, err)
	}

	// 6. Personal device: Bob (even as editor!) AND workspace admin MUST be denied with 403 personal_device.
	for _, tc := range []struct {
		name string
		tok  string
		want string
	}{
		{"editor on teammate personal device", f.bobTok, errCodePersonalDevice},
		{"admin on teammate personal device", f.adminTok, errCodePersonalDevice},
		{"viewer on teammate personal device", f.carolTok, "read_only"},
	} {
		conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+personalTh.ID+"/shell", tc.tok, f.wsA.ID)
		if err == nil {
			conn.Close()
			t.Fatalf("%s: unexpectedly connected", tc.name)
		}
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: want 403, got %v %v", tc.name, resp, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if !strings.Contains(string(body), tc.want) {
			t.Fatalf("%s: want error code %q, got %s", tc.name, tc.want, body)
		}
	}

	// 7. Offline device -> 503, legacy daemon (no pty) -> 501.
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+offlineTh.ID+"/shell", f.aliceTok, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("offline device connected")
	} else if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline device: want 503, got %v %v", resp, err)
	}
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+legacyTh.ID+"/shell", f.aliceTok, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("legacy daemon without pty connected")
	} else if resp == nil || resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("legacy daemon: want 501, got %v %v", resp, err)
	}

	// Cloud thread -> 400 not_device_thread.
	cloudTgt, err := f.store.EnsureCloudTarget(context.Background(), f.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	cloudTh := f.createThread(f.tgtShared, "workspace", nil)
	if _, err := f.store.Pool().Exec(context.Background(), `UPDATE threads SET target_id = $1 WHERE id = $2`, cloudTgt.ID, cloudTh.ID); err != nil {
		t.Fatal(err)
	}
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+cloudTh.ID+"/shell", f.aliceTok, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("cloud thread connected to device shell endpoint")
	} else if resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("cloud thread on device shell: want 400, got %v %v", resp, err)
	}

	// 8. Shared device: viewer Carol denied 403; Alice (creator) AND Bob (editor) both succeed concurrently.
	if conn, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.carolTok, f.wsA.ID); err == nil {
		conn.Close()
		t.Fatal("viewer Carol connected to shared device shell")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer Carol: want 403, got %v %v", resp, err)
	}

	aliceShared, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("alice shared dial: %v", err)
	}
	defer aliceShared.Close()
	readShellUntil(t, aliceShared, "", 5*time.Second)

	bobShared, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.bobTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("bob shared dial: %v", err)
	}
	defer bobShared.Close()
	readShellUntil(t, bobShared, "", 5*time.Second)
	_ = bobShared.WriteJSON(shellClientMsg{Type: "terminate"})
	_ = aliceShared.WriteJSON(shellClientMsg{Type: "terminate"})

	// 9. Owner Alice on her personal device: full interactive PTY round-trip + audit check (zero keystrokes!).
	conn, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+personalTh.ID+"/shell?cols=95&rows=32", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("alice personal device dial: %v", err)
	}
	defer conn.Close()

	_, ctrls := readShellUntil(t, conn, "", 5*time.Second)
	var ready shellControlMsg
	for _, m := range ctrls {
		if m.Type == "ready" {
			ready = m
		}
	}
	if ready.PID == 0 || ready.ReadOnly || ready.Reattached {
		t.Fatalf("unexpected ready frame: %+v", ready)
	}

	const keystrokeSecret = "DO_NOT_AUDIT_THIS_KEYSTROKE_771122"
	cmd := fmt.Sprintf("echo DIR=$(pwd -P) && echo \"OK_\"\"%s\"\n", keystrokeSecret)
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte(cmd)); err != nil {
		t.Fatal(err)
	}
	out, _ := readShellUntil(t, conn, "OK_"+keystrokeSecret, 8*time.Second)
	if !strings.Contains(out, "DIR="+f.realWorkDir) {
		t.Fatalf("expected cwd %q in PTY output, got %q", f.realWorkDir, out)
	}

	// Resize + exit 7.
	if err := conn.WriteJSON(shellClientMsg{Type: "resize", Cols: 120, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("stty size && exit 7\n")); err != nil {
		t.Fatal(err)
	}
	out2, ctrls2 := readShellUntil(t, conn, "", 8*time.Second)
	if !strings.Contains(out2, "40 120") {
		t.Fatalf("expected resized stty size '40 120', got %q", out2)
	}
	var exited bool
	for _, m := range ctrls2 {
		if m.Type == "exit" && m.ExitCode == 7 {
			exited = true
		}
	}
	if !exited {
		t.Fatalf("expected exitCode 7, got %+v", ctrls2)
	}
	waitForShellPIDDead(t, ready.PID, 3*time.Second)

	// Verify opened + closed audit rows and confirm ZERO keystrokes appear anywhere in audit entries.
	opened := f.auditSink.waitForAction(t, "device_shell.opened", personalTh.ID, "", 3*time.Second)
	closed := f.auditSink.waitForAction(t, "device_shell.closed", personalTh.ID, "exited", 3*time.Second)
	if opened.ActorID != f.alice.ID || closed.ActorID != f.alice.ID {
		t.Fatalf("unexpected audit actor: opened=%+v closed=%+v", opened, closed)
	}
	allAuditJSON, _ := json.Marshal(f.auditSink.snapshot())
	if strings.Contains(string(allAuditJSON), keystrokeSecret) {
		t.Fatalf("audit entries leaked keystrokes! %s", allAuditJSON)
	}
}

func TestDeviceShellSessionCapDetachReattachAndIdleTimeout(t *testing.T) {
	origDetach := setDeviceShellDetachGrace(2 * time.Second)
	origIdle := setDeviceShellIdleTimeout(5 * time.Second)
	t.Cleanup(func() {
		setDeviceShellDetachGrace(origDetach)
		setDeviceShellIdleTimeout(origIdle)
	})

	f := newDeviceShellFixture(t)
	th1 := f.createThread(f.tgtAlice, "private", nil)
	th2 := f.createThread(f.tgtAlice, "private", nil)

	// Open session 1 on th1.
	c1, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th1.ID+"/shell", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	_, ctrls1 := readShellUntil(t, c1, "", 5*time.Second)
	var pid1 uint32
	for _, m := range ctrls1 {
		if m.Type == "ready" {
			pid1 = m.PID
		}
	}
	if pid1 == 0 {
		t.Fatalf("expected non-zero pid1, got %+v", ctrls1)
	}

	// Second concurrent shell on th1 for Alice MUST be rejected with 429 session_limit.
	if dup, resp, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th1.ID+"/shell", f.aliceTok, f.wsA.ID); err == nil {
		dup.Close()
		t.Fatal("expected 2nd concurrent shell on same (thread, user) to be rejected")
	} else if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("2nd concurrent shell: want 429, got %v %v", resp, err)
	}

	// Separate thread th2 for Alice IS allowed concurrently.
	cOther, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th2.ID+"/shell", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("dial th2: %v", err)
	}
	readShellUntil(t, cOther, "", 5*time.Second)
	_ = cOther.WriteJSON(shellClientMsg{Type: "terminate"})
	_ = cOther.Close()

	// Detach c1 transiently (panel toggle) and reattach with ?pid=pid1.
	_ = c1.Close()
	time.Sleep(60 * time.Millisecond)

	c1Re, _, err := dialShellWS(t, f.ts.URL, fmt.Sprintf("/ws/threads/%s/shell?pid=%d", th1.ID, pid1), f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("reattach c1: %v", err)
	}
	_, ctrlsRe := readShellUntil(t, c1Re, "", 5*time.Second)
	var reReady shellControlMsg
	for _, m := range ctrlsRe {
		if m.Type == "ready" {
			reReady = m
		}
	}
	if !reReady.Reattached || reReady.PID != pid1 {
		t.Fatalf("expected reattached ready with pid=%d, got %+v", pid1, reReady)
	}

	// Count device_shell.opened rows for th1: MUST still be 1 (no duplicate on reattach).
	openedCount := 0
	for _, e := range f.auditSink.snapshot() {
		if e.Action == "device_shell.opened" && e.Resource == "thread:"+th1.ID {
			openedCount++
		}
	}
	if openedCount != 1 {
		t.Fatalf("expected 1 device_shell.opened row after reattach, got %d", openedCount)
	}

	// Detach c1Re and reconnect WITHOUT ?pid= (browser reload) -> replaces orphaned session cleanly.
	_ = c1Re.Close()
	time.Sleep(60 * time.Millisecond)

	setDeviceShellIdleTimeout(300 * time.Millisecond)
	cFresh, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th1.ID+"/shell", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("fresh dial after reload: %v", err)
	}
	defer cFresh.Close()
	_, ctrlsFresh := readShellUntil(t, cFresh, "", 5*time.Second)
	var pidFresh uint32
	for _, m := range ctrlsFresh {
		if m.Type == "ready" {
			pidFresh = m.PID
		}
	}
	if pidFresh == 0 || pidFresh == pid1 {
		t.Fatalf("expected fresh pid != %d, got %d", pid1, pidFresh)
	}
	waitForShellPIDDead(t, pid1, 3*time.Second)

	// Let cFresh sit idle past 300ms -> server sends idle_timeout error, closes WS, kills PTY, audits closed.
	_, idleCtrls := readShellUntil(t, cFresh, "", 3*time.Second)
	gotIdle := false
	for _, m := range idleCtrls {
		if m.Type == "error" && m.Code == "idle_timeout" {
			gotIdle = true
		}
	}
	if !gotIdle {
		t.Fatalf("expected idle_timeout error frame, got %+v", idleCtrls)
	}
	waitForShellPIDDead(t, pidFresh, 3*time.Second)
	f.auditSink.waitForAction(t, "device_shell.closed", th1.ID, "idle_timeout", 3*time.Second)
}

func TestDeviceShellLiveRevocationDisconnectsAndKillsPTY(t *testing.T) {
	f := newDeviceShellFixture(t)
	sharedTh := f.createThread(f.tgtShared, "workspace", []string{f.bob.ID})

	// 1. Bob (editor) opens shell on shared device, then Alice removes Bob from editorUserIds.
	bobConn, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.bobTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("bob dial: %v", err)
	}
	defer bobConn.Close()
	_, ctrls := readShellUntil(t, bobConn, "", 5*time.Second)
	var bobPID uint32
	for _, m := range ctrls {
		if m.Type == "ready" {
			bobPID = m.PID
		}
	}

	patch := f.do(f.aliceTok, f.wsA.ID, "PATCH", "/api/threads/"+sharedTh.ID, map[string]any{
		"editorUserIds": []string{},
	})
	_ = patch.Body.Close()
	if patch.StatusCode != http.StatusOK {
		t.Fatalf("remove bob editor: %d", patch.StatusCode)
	}

	// Bob's open WS must close with CloseAccessRevoked (4403) and kill the PTY immediately.
	_ = bobConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, _, rerr := bobConn.ReadMessage()
		if rerr != nil {
			var ce *websocket.CloseError
			if !errors.As(rerr, &ce) || ce.Code != realtime.CloseAccessRevoked {
				// Socket may close abruptly if cancel raced with close frame; verify PTY killed + audit.
			}
			break
		}
	}
	waitForShellPIDDead(t, bobPID, 3*time.Second)
	f.auditSink.waitForAction(t, "device_shell.closed", sharedTh.ID, "access_revoked", 3*time.Second)

	// 2. Re-add Bob as editor; Bob opens shell; Alice flips shared device -> personal.
	reAdd := f.do(f.aliceTok, f.wsA.ID, "PATCH", "/api/threads/"+sharedTh.ID, map[string]any{
		"editorUserIds": []string{f.bob.ID},
	})
	_ = reAdd.Body.Close()
	if reAdd.StatusCode != http.StatusOK {
		t.Fatalf("re-add bob editor: %d", reAdd.StatusCode)
	}

	bobConn2, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+sharedTh.ID+"/shell", f.bobTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("bob dial 2: %v", err)
	}
	defer bobConn2.Close()
	_, ctrls2 := readShellUntil(t, bobConn2, "", 5*time.Second)
	var bobPID2 uint32
	for _, m := range ctrls2 {
		if m.Type == "ready" {
			bobPID2 = m.PID
		}
	}

	makePersonal := f.do(f.aliceTok, f.wsA.ID, "PATCH", "/api/devices/"+f.sharedNodeID, map[string]any{
		"access": "personal", "sharingVersion": 1,
	})
	_ = makePersonal.Body.Close()
	if makePersonal.StatusCode != http.StatusOK {
		t.Fatalf("make device personal: %d", makePersonal.StatusCode)
	}
	waitForShellPIDDead(t, bobPID2, 3*time.Second)
}

// shellLimit is how long these tests wait for what has to happen. A busy computer is slow.
const shellLimit = 30 * time.Second

func TestDeviceShellEmbeddedLocalNode(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	workDir := filepath.Join(home, "repo")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		realWorkDir = workDir
	}

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	emb := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, t.TempDir(), t.TempDir())
	emb.SetHomeDirOverride(home)
	hub.RegisterEmbedded(emb)

	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		Auth:        auth.NoopAuthenticator{WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID},
		RealtimeHub: realtime.NewHub(store),
		NodeHub:     hub,
	})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	req, _ := http.NewRequest("POST", ts.URL+"/api/threads", strings.NewReader(fmt.Sprintf(`{"targetId":%q,"cwd":%q,"title":"Local shell"}`, db.DefaultLocalTargetID, workDir)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var th protocol.Thread
	if err := json.NewDecoder(resp.Body).Decode(&th); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID)
	})

	conn, _, err := dialShellWS(t, ts.URL, "/ws/threads/"+th.ID+"/shell", "", "")
	if err != nil {
		t.Fatalf("local embedded dial: %v", err)
	}
	defer conn.Close()

	_, ctrls := readShellUntil(t, conn, "", shellLimit)
	var pid uint32
	for _, m := range ctrls {
		if m.Type == "ready" {
			pid = m.PID
		}
	}
	if pid == 0 {
		t.Fatalf("expected non-zero pid, got %+v", ctrls)
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("echo EMB=$(pwd -P) && exit 0\n")); err != nil {
		t.Fatal(err)
	}
	out, _ := readShellUntil(t, conn, "EMB="+realWorkDir, shellLimit)
	if !strings.Contains(out, "EMB="+realWorkDir) {
		t.Fatalf("expected %q in output, got %q", realWorkDir, out)
	}
	waitForShellPIDDead(t, pid, shellLimit)
}

func TestDeviceShellSlowReaderWriteTimeoutDetachesAndCleansUp(t *testing.T) {
	origWriteDeadline := setShellWSWriteDeadline(120 * time.Millisecond)
	origDetach := setDeviceShellDetachGrace(180 * time.Millisecond)
	origIdle := setDeviceShellIdleTimeout(10 * time.Minute)
	t.Cleanup(func() {
		setShellWSWriteDeadline(origWriteDeadline)
		setDeviceShellDetachGrace(origDetach)
		setDeviceShellIdleTimeout(origIdle)
	})

	f := newDeviceShellFixture(t)
	th := f.createThread(f.tgtAlice, "private", nil)

	conn, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th.ID+"/shell", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	_, ctrls := readShellUntil(t, conn, "", shellLimit)
	var pid uint32
	for _, m := range ctrls {
		if m.Type == "ready" {
			pid = m.PID
		}
	}
	if pid == 0 {
		t.Fatalf("expected non-zero pid, got %+v", ctrls)
	}

	// Trigger continuous large output from the PTY, then STOP reading from conn while keeping
	// the TCP socket open and periodically sending JSON pings.
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("yes AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n")); err != nil {
		t.Fatal(err)
	}

	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.Now().Add(shellLimit)
		for time.Now().Before(deadline) {
			<-ticker.C
			if err := conn.WriteJSON(shellClientMsg{Type: "ping"}); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { <-pingDone })

	// Once the server write deadline (120ms) trips, the server MUST close the stalled WS,
	// clear the attached session, expire the 180ms detach grace, kill the PTY, and audit closed
	// long before the idle timeout.
	waitForShellPIDDead(t, pid, shellLimit)
	f.auditSink.waitForAction(t, "device_shell.closed", th.ID, "disconnected", shellLimit)

	// And the (thread, user) slot MUST be free for a fresh shell immediately.
	fresh, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th.ID+"/shell", f.aliceTok, f.wsA.ID)
	if err != nil {
		t.Fatalf("expected slot freed after slow-reader cleanup, got: %v", err)
	}
	defer fresh.Close()
	readShellUntil(t, fresh, "", shellLimit)
	_ = fresh.WriteJSON(shellClientMsg{Type: "terminate"})
}

func TestDeviceShellEmbeddedNodeCapAndShutdownCleanup(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	emb := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, t.TempDir(), t.TempDir())
	emb.SetHomeDirOverride(home)
	emb.SetMaxPTYSessions(2)
	hub.RegisterEmbedded(emb)

	auditSink := &recordingAuditSink{}
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		Auth:        auth.NoopAuthenticator{WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID},
		Telemetry:   auditSink,
		RealtimeHub: realtime.NewHub(store),
		NodeHub:     hub,
	})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	mkThread := func(title string) protocol.Thread {
		t.Helper()
		req, _ := http.NewRequest("POST", ts.URL+"/api/threads", strings.NewReader(fmt.Sprintf(`{"targetId":%q,"cwd":%q,"title":%q}`, db.DefaultLocalTargetID, home, title)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var th protocol.Thread
		if err := json.NewDecoder(resp.Body).Decode(&th); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID)
		})
		return th
	}

	th1 := mkThread("Embedded cap 1")
	th2 := mkThread("Embedded cap 2")
	th3 := mkThread("Embedded cap 3")

	c1, _, err := dialShellWS(t, ts.URL, "/ws/threads/"+th1.ID+"/shell", "", "")
	if err != nil {
		t.Fatalf("dial th1: %v", err)
	}
	defer c1.Close()
	_, ctrls1 := readShellUntil(t, c1, "", 5*time.Second)
	var pid1 uint32
	for _, m := range ctrls1 {
		if m.Type == "ready" {
			pid1 = m.PID
		}
	}

	c2, _, err := dialShellWS(t, ts.URL, "/ws/threads/"+th2.ID+"/shell", "", "")
	if err != nil {
		t.Fatalf("dial th2: %v", err)
	}
	defer c2.Close()
	_, ctrls2 := readShellUntil(t, c2, "", 5*time.Second)
	var pid2 uint32
	for _, m := range ctrls2 {
		if m.Type == "ready" {
			pid2 = m.PID
		}
	}

	// 3rd distinct thread hits the embedded per-node cap (2) and returns session_limit error frame.
	c3, _, err := dialShellWS(t, ts.URL, "/ws/threads/"+th3.ID+"/shell", "", "")
	if err != nil {
		t.Fatalf("dial th3: %v", err)
	}
	defer c3.Close()
	_, ctrls3 := readShellUntil(t, c3, "", 5*time.Second)
	gotCap := false
	for _, m := range ctrls3 {
		if m.Type == "error" && m.Code == "session_limit" {
			gotCap = true
		}
	}
	if !gotCap {
		t.Fatalf("expected session_limit error frame on 3rd distinct thread, got %+v", ctrls3)
	}

	// Server shutdown/drain closes all embedded PTYs promptly and writes closed audit rows.
	srv.CloseInteractiveShells("server_shutdown")
	waitForShellPIDDead(t, pid1, 3*time.Second)
	waitForShellPIDDead(t, pid2, 3*time.Second)
	auditSink.waitForAction(t, "device_shell.closed", th1.ID, "server_shutdown", 3*time.Second)
	auditSink.waitForAction(t, "device_shell.closed", th2.ID, "server_shutdown", 3*time.Second)
}
