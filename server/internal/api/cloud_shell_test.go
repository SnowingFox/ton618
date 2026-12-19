package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

func dialShellWS(t *testing.T, tsURL, path, token, wsID string) (*websocket.Conn, *http.Response, error) {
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
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	return d.Dial(u, nil)
}

func readShellUntil(t *testing.T, conn *websocket.Conn, wantText string, timeout time.Duration) (string, []shellControlMsg) {
	t.Helper()
	var out strings.Builder
	var ctrls []shellControlMsg
	deadline := time.Now().Add(timeout)
	for {
		_ = conn.SetReadDeadline(deadline)
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read shell ws before %q: %v (output=%q ctrls=%+v)", wantText, err, out.String(), ctrls)
		}
		if mt == websocket.BinaryMessage {
			out.Write(data)
			if wantText != "" && strings.Contains(out.String(), wantText) {
				return out.String(), ctrls
			}
			continue
		}
		var ctrl shellControlMsg
		if json.Unmarshal(data, &ctrl) == nil {
			ctrls = append(ctrls, ctrl)
			if wantText == "" && (ctrl.Type == "ready" || ctrl.Type == "exit" || ctrl.Type == "error") {
				return out.String(), ctrls
			}
		}
	}
}

func TestCloudShellPTYEndToEndAndAuth(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	// Spin up fake E2B + envd server supporting PTY.
	e2bSrv := e2btest.New(e2btest.Options{APIKey: "test-e2b-key"})
	t.Cleanup(e2bSrv.Close)

	svcID := fmt.Sprintf("svc_shell_%d", time.Now().UnixNano())
	e2bCfgRaw, _ := json.Marshal(protocol.CloudServiceE2BConfig{
		APIURL:     e2bSrv.URL,
		SandboxURL: e2bSrv.URL,
		Template:   "ton618-agent",
	})
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID:       svcID,
		Name:     "e2b-test",
		Provider: "e2b",
		Enabled:  true,
		Source:   "db",
		Config:   e2bCfgRaw,
		APIKey:   "test-e2b-key",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAction = sandbox.OnTimeoutPause
	svc := sandbox.New(sandbox.Options{
		Store:  f.store,
		Config: cfg,
		Scope:  "shell-api-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("not this test's service")
				}
				return e2b.New(e2b.Config{
					APIKey:     r.APIKey,
					APIURL:     e2bSrv.URL,
					SandboxURL: e2bSrv.URL,
					Template:   "ton618-agent",
				})
			},
		},
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	ts := httptest.NewServer(f.srv.Router())
	t.Cleanup(ts.Close)

	// 1. GET /api/cloud advertises pty=true.
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/cloud: %d %s", rec.Code, rec.Body)
	}
	var cloudCfg protocol.CloudConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &cloudCfg); err != nil {
		t.Fatal(err)
	}
	if cloudCfg.Provider == nil || !cloudCfg.Provider.PTY {
		t.Fatalf("expected provider.pty=true, got %+v", cloudCfg.Provider)
	}

	// Move a shared workspace thread to Cloud.
	th := f.thread("workspace", false)
	// Non-cloud thread wake returns 400.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("wake non-cloud thread: want 400, got %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move thread to cloud: %d %s", rec.Code, rec.Body)
	}

	// Viewer cannot wake the sandbox.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer wake: want 403, got %d %s", rec.Code, rec.Body)
	}

	// Creator wakes the thread -> fresh running sandbox with idle deadline set.
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("creator wake: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	if err := json.Unmarshal(rec.Body.Bytes(), &sb); err != nil {
		t.Fatal(err)
	}
	if sb.State != protocol.CloudSandboxRunning || sb.ExpiresAt == "" {
		t.Fatalf("woken sandbox: state=%s expiresAt=%q", sb.State, sb.ExpiresAt)
	}

	// 2. Outside workspace cannot open shell WS (404).
	if conn, resp, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.outsideTok, f.otherWS.ID); err == nil {
		conn.Close()
		t.Fatal("outside workspace connected to shell")
	} else if resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outside workspace shell: want 404, got %v %v", resp, err)
	}

	// 3. Pause the sandbox, verify viewer gets 403 on sleeping sandbox, while editor wakes it via WS!
	if _, err := svc.Pause(ctx, sb.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, "user"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if conn, resp, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.viewerTok, f.teamWS.ID); err == nil {
		conn.Close()
		t.Fatal("viewer woke sleeping sandbox")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer on paused sandbox: want 403, got %v %v", resp, err)
	}

	// Editor opens shell on paused sandbox -> receives waking status, then ready + prompt!
	edConn, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell?cols=90&rows=30", f.creatorTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("editor dial shell on paused sandbox: %v", err)
	}
	defer edConn.Close()

	_, ctrls := readShellUntil(t, edConn, "/workspace", 5*time.Second)
	var sawWaking bool
	var readyMsg shellControlMsg
	for _, m := range ctrls {
		if m.Type == "status" && m.Stage == "waking" {
			sawWaking = true
		}
		if m.Type == "ready" {
			readyMsg = m
		}
	}
	if !sawWaking {
		t.Fatalf("expected waking status frame, got %+v", ctrls)
	}
	if readyMsg.PID == 0 || readyMsg.ReadOnly || readyMsg.Cwd != "/workspace" {
		t.Fatalf("unexpected ready frame: %+v", readyMsg)
	}

	// Editor sends binary input + resize + stty size check.
	if err := edConn.WriteMessage(websocket.BinaryMessage, []byte("pwd\n")); err != nil {
		t.Fatalf("write binary pwd: %v", err)
	}
	readShellUntil(t, edConn, "/workspace\r\n", 5*time.Second)

	if err := edConn.WriteJSON(shellClientMsg{Type: "resize", Cols: 120, Rows: 40}); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	// Small sync via command that prints updated size.
	if err := edConn.WriteMessage(websocket.BinaryMessage, []byte("stty size\n")); err != nil {
		t.Fatalf("write stty: %v", err)
	}
	readShellUntil(t, edConn, "40 120", 5*time.Second)

	// 4. Read-only viewer attaches to active shell, receives live output, and cannot inject input or resize!
	vwConn, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.viewerTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("viewer dial shell: %v", err)
	}
	defer vwConn.Close()

	_, vwCtrls := readShellUntil(t, vwConn, "", 5*time.Second)
	var vwReady shellControlMsg
	for _, m := range vwCtrls {
		if m.Type == "ready" {
			vwReady = m
		}
	}
	if !vwReady.ReadOnly || vwReady.PID != readyMsg.PID {
		t.Fatalf("viewer ready frame: want readOnly=true pid=%d, got %+v", readyMsg.PID, vwReady)
	}

	// Viewer attempts input, resize, and terminate — all must be silently ignored by server!
	_ = vwConn.WriteMessage(websocket.BinaryMessage, []byte("echo VIEWER_INJECTED\n"))
	_ = vwConn.WriteJSON(shellClientMsg{Type: "resize", Cols: 50, Rows: 10})
	_ = vwConn.WriteJSON(shellClientMsg{Type: "terminate"})

	// Editor runs commands; BOTH editor and viewer see the editor's output, and NO viewer injection or resize occurred!
	if err := edConn.WriteMessage(websocket.BinaryMessage, []byte("echo EDITOR_LIVE\n")); err != nil {
		t.Fatalf("editor write: %v", err)
	}
	vwOut, _ := readShellUntil(t, vwConn, "EDITOR_LIVE", 5*time.Second)
	if strings.Contains(vwOut, "VIEWER_INJECTED") {
		t.Fatalf("viewer input was not blocked: %q", vwOut)
	}
	if err := edConn.WriteMessage(websocket.BinaryMessage, []byte("stty size\n")); err != nil {
		t.Fatalf("editor write stty: %v", err)
	}
	edOut, _ := readShellUntil(t, edConn, "40 120", 5*time.Second)
	if strings.Contains(edOut, "VIEWER_INJECTED") {
		t.Fatalf("viewer input leaked into editor session: %q", edOut)
	}
	_ = vwConn.Close()

	// 5. Several shells concurrently on the same sandbox get distinct PIDs.
	edConn2, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.creatorTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("second shell dial: %v", err)
	}
	_, ctrls2 := readShellUntil(t, edConn2, "/workspace", 5*time.Second)
	var pid2 uint32
	for _, m := range ctrls2 {
		if m.Type == "ready" {
			pid2 = m.PID
		}
	}
	if pid2 == 0 || pid2 == readyMsg.PID {
		t.Fatalf("expected distinct PID for second shell, got %d (first %d)", pid2, readyMsg.PID)
	}
	_ = edConn2.WriteJSON(shellClientMsg{Type: "terminate"})
	_ = edConn2.Close()

	// 6. Reconnect: close editor WS (without terminate), then reconnect with ?pid=<pid>!
	_ = edConn.Close()
	reConn, _, err := dialShellWS(t, ts.URL, fmt.Sprintf("/ws/cloud/sandboxes/%s/shell?pid=%d", sb.ID, readyMsg.PID), f.creatorTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("reconnect shell: %v", err)
	}
	_, reCtrls := readShellUntil(t, reConn, "", 5*time.Second)
	var reReady shellControlMsg
	for _, m := range reCtrls {
		if m.Type == "ready" {
			reReady = m
		}
	}
	if !reReady.Reattached || reReady.PID != readyMsg.PID {
		t.Fatalf("expected reattached=true pid=%d, got %+v", readyMsg.PID, reReady)
	}
	// Exit cleanly and expect exit frame.
	if err := reConn.WriteMessage(websocket.BinaryMessage, []byte("exit 0\n")); err != nil {
		t.Fatalf("write exit: %v", err)
	}
	_, exitCtrls := readShellUntil(t, reConn, "", 5*time.Second)
	var sawExit bool
	for _, m := range exitCtrls {
		if m.Type == "exit" && m.ExitCode == 0 {
			sawExit = true
		}
	}
	if !sawExit {
		t.Fatalf("expected exit frame code=0, got %+v", exitCtrls)
	}
	_ = reConn.Close()

	// 7. Audit events in GET /api/cloud/sandboxes/{id}: UI-REVIEW A2 — exactly ONE shell_opened and
	// ONE shell_closed per shell session (2 sessions started: pid1 reconnected once then exited,
	// pid2 terminated; viewer attach & editor reconnect must NOT create extra rows).
	deadline := time.Now().Add(3 * time.Second)
	var openedCount, closedCount int
	var sawReconnectCount bool
	for time.Now().Before(deadline) {
		rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+sb.ID, nil)
		var detail protocol.CloudSandboxDetail
		_ = json.Unmarshal(rec.Body.Bytes(), &detail)
		openedCount, closedCount, sawReconnectCount = 0, 0, false
		for _, ev := range detail.Events {
			if ev.Type == protocol.CloudEventShellOpened {
				openedCount++
			}
			if ev.Type == protocol.CloudEventShellClosed {
				closedCount++
				if r, ok := ev.Data["reconnects"].(float64); ok && r == 1 {
					sawReconnectCount = true
				}
			}
		}
		if openedCount == 2 && closedCount == 2 && sawReconnectCount {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if openedCount != 2 || closedCount != 2 || !sawReconnectCount {
		t.Fatalf("UI-REVIEW A2: expected exactly 2 shell_opened and 2 shell_closed (with reconnects=1 on reattached session), got opened=%d closed=%d sawReconnectCount=%v", openedCount, closedCount, sawReconnectCount)
	}

	// 8. Regression: viewer cannot attach to arbitrary PIDs or tags outside tracked editor shells.
	badViewerConn, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell?pid=1", f.viewerTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("viewer dial arbitrary pid: %v", err)
	}
	_, badCtrls := readShellUntil(t, badViewerConn, "", 3*time.Second)
	_ = badViewerConn.Close()
	var sawROErr bool
	for _, m := range badCtrls {
		if m.Type == "error" && m.Code == "read_only" {
			sawROErr = true
		}
	}
	if !sawROErr {
		t.Fatalf("viewer arbitrary pid must return read_only error, got %+v", badCtrls)
	}

	tagViewerConn, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell?tag=daemon", f.viewerTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("viewer dial tag: %v", err)
	}
	_, tagCtrls := readShellUntil(t, tagViewerConn, "", 3*time.Second)
	_ = tagViewerConn.Close()
	sawROErr = false
	for _, m := range tagCtrls {
		if m.Type == "error" && m.Code == "read_only" {
			sawROErr = true
		}
	}
	if !sawROErr {
		t.Fatalf("viewer tag must return read_only error, got %+v", tagCtrls)
	}

	// 9. Regression: TouchInteractive never shortens a user-extended (+60m) deadline.
	extRow, err := svc.Extend(ctx, sb.ID, 60, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID})
	if err != nil || extRow.ExpiresAt == nil {
		t.Fatalf("Extend: %v", err)
	}
	beforeExp := *extRow.ExpiresAt
	if err := svc.TouchInteractive(ctx, sb.ID); err != nil {
		t.Fatalf("TouchInteractive: %v", err)
	}
	afterRow, err := svc.SandboxRow(ctx, sb.ID)
	if err != nil || afterRow.ExpiresAt == nil || afterRow.ExpiresAt.Before(beforeExp) {
		t.Fatalf("TouchInteractive shortened extended deadline: before=%v after=%v", beforeExp, afterRow.ExpiresAt)
	}

	// 10. Regression: removing an editor immediately revokes their open shell WS with 4403.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"editorUserIds": []string{f.viewer.ID}}); rec.Code != http.StatusOK {
		t.Fatalf("add editor: %d %s", rec.Code, rec.Body)
	}
	collabConn, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.viewerTok, f.teamWS.ID)
	if err != nil {
		t.Fatalf("collaborator editor dial: %v", err)
	}
	readShellUntil(t, collabConn, "/workspace", 5*time.Second)
	// Creator removes collaborator from editors -> collaborator's shell WS closes with 4403!
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"editorUserIds": []string{}}); rec.Code != http.StatusOK {
		t.Fatalf("remove editor: %d %s", rec.Code, rec.Body)
	}
	_ = collabConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, _, rerr := collabConn.ReadMessage()
		if rerr != nil {
			var ce *websocket.CloseError
			if !errors.As(rerr, &ce) || ce.Code != 4403 {
				t.Fatalf("expected close 4403 after edit revocation, got %v", rerr)
			}
			break
		}
	}
	_ = collabConn.Close()

	// 11. Regression: WakeForThread detects an externally evicted provider sandbox and starts a fresh one.
	e2bSrv.Forget(sb.ProviderRef)
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake after provider eviction: %d %s", rec.Code, rec.Body)
	}
	var sb2 protocol.CloudSandbox
	_ = json.Unmarshal(rec.Body.Bytes(), &sb2)
	if sb2.ID == "" || sb2.ID == sb.ID || sb2.State != protocol.CloudSandboxRunning {
		t.Fatalf("expected fresh running sandbox after eviction, old=%s new=%+v", sb.ID, sb2)
	}
}

func TestCloudShellCapabilityGatedWhenProviderHasNoPTY(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	svcID := fmt.Sprintf("svc_nopty_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true}) // PTY defaults to false
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID:       svcID,
		Name:     "local-nopty",
		Provider: "fake",
		Enabled:  true,
		Source:   "db",
		Config:   json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "fake"
	svc := sandbox.New(sandbox.Options{
		Store:  f.store,
		Config: cfg,
		Scope:  "nopty-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other service")
				}
				return drv, nil
			},
		},
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	ts := httptest.NewServer(f.srv.Router())
	t.Cleanup(ts.Close)

	// GET /api/cloud reports pty=false.
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud", nil)
	var cloudCfg protocol.CloudConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &cloudCfg)
	if cloudCfg.Provider == nil || cloudCfg.Provider.PTY {
		t.Fatalf("expected fake provider pty=false, got %+v", cloudCfg.Provider)
	}

	// Wake thread on fake provider, then verify shell WS returns 501 pty_unsupported.
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move thread to cloud: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	_ = json.Unmarshal(rec.Body.Bytes(), &sb)

	if conn, resp, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.creatorTok, f.teamWS.ID); err == nil {
		conn.Close()
		t.Fatal("connected to shell on provider without PTY")
	} else if resp == nil || resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501 on non-PTY provider, got %v %v", resp, err)
	}
}
