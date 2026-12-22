package api

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// TestCloudDesktopEndToEnd verifies the entire Desktop tab backend contract (TON-225):
//   - provider capability gating (desktop: true vs false);
//   - POST /api/threads/{id}/sandbox/wake & POST /api/cloud/sandboxes/{id}/desktop/start;
//   - e2b-traffic-access-token required upstream (:6080 without token -> 403), never leaked to browsers;
//   - authenticated WebSocket proxy (/ws/cloud/sandboxes/{id}/desktop) with real RFB 3.8 handshake;
//   - editor interactive input reaches VNC, while read-only viewer input is dropped server-side;
//   - cross-origin, unauthenticated, foreign-workspace, and turn-token callers are refused;
//   - desktop_opened and desktop_closed audit events land in cloud_sandbox_events.
func TestCloudDesktopEndToEnd(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	vnc := fake.NewFakeVNCServer(640, 480)
	defer vnc.Close()

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_desktop_test",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
			if port != 6080 {
				http.Error(w, "unexpected port", http.StatusBadGateway)
				return
			}
			vnc.ServeHTTP(w, r)
		},
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_desk_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey:     "e2b_desktop_test",
		APIURL:     e2bSrv.URL,
		SandboxURL: e2bSrv.URL,
		Template:   "ton618-agent",
		Desktop:    "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-desk", Provider: "e2b", Enabled: true, Source: "db",
		Config: json.RawMessage(`{}`), APIKey: "e2b_desktop_test",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "desktop-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other test service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	// Start real HTTP test server for WebSocket upgrade tests.
	httpSrv := httptest.NewServer(f.srv.Router())
	defer httpSrv.Close()
	wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

	// Move thread to cloud.
	th := f.thread("workspace", false)
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Continue in cloud: %d %s", rec.Code, rec.Body)
	}

	// GET /api/cloud exposes desktop & ports capabilities and never leaks secrets.
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/cloud: %d %s", rec.Code, rec.Body)
	}
	var cloudCfg protocol.CloudConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &cloudCfg); err != nil {
		t.Fatal(err)
	}
	if cloudCfg.Provider == nil || !cloudCfg.Provider.Desktop || !cloudCfg.Provider.Ports || cloudCfg.Provider.DesktopPort != 6080 {
		t.Fatalf("expected desktop+ports capabilities in GET /api/cloud, got %+v", cloudCfg.Provider)
	}

	// Viewer cannot wake the thread's cloud sandbox.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer woke sandbox: %d %s", rec.Code, rec.Body)
	}

	// Creator wakes/creates the thread's cloud sandbox.
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake thread sandbox: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	if err := json.Unmarshal(rec.Body.Bytes(), &sb); err != nil {
		t.Fatal(err)
	}
	if sb.ID == "" || sb.State != protocol.CloudSandboxRunning {
		t.Fatalf("expected running sandbox from wake, got %+v", sb)
	}
	if strings.Contains(rec.Body.String(), "traffic-") || strings.Contains(rec.Body.String(), "envd-") {
		t.Fatalf("wake response leaked provider tokens: %s", rec.Body.String())
	}

	// Security check: direct request to e2b port 6080 without e2b-traffic-access-token gets 403.
	directReq, _ := http.NewRequest(http.MethodGet, e2bSrv.URL+"/websockify", nil)
	directReq.Header.Set("E2b-Sandbox-Id", sb.ProviderRef)
	directReq.Header.Set("E2b-Sandbox-Port", "6080")
	directResp, err := http.DefaultClient.Do(directReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = directResp.Body.Close()
	if directResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on direct :6080 without traffic token, got %d", directResp.StatusCode)
	}

	// Read-only viewer cannot start desktop before it is running.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer started stopped desktop: %d %s", rec.Code, rec.Body)
	}

	wantUses := func(want int64, when string) {
		t.Helper()
		if row, err := f.store.GetCloudSandbox(context.Background(), sb.ID); err != nil || row.UseCount != want {
			t.Fatalf("%s: %d uses, want %d (%v)", when, row.UseCount, want, err)
		}
	}
	wantUses(0, "after a wake and a refused viewer")

	// Creator starts the desktop on demand. That is a use of the sandbox (TON-362).
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{"width": 1280, "height": 800})
	if rec.Code != http.StatusOK {
		t.Fatalf("start desktop: %d %s", rec.Code, rec.Body)
	}
	wantUses(1, "after the desktop started")
	var sess protocol.CloudDesktopSession
	if err := json.Unmarshal(rec.Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}
	if !sess.Ready || sess.Port != 6080 || sess.WSPath != "/websockify" || sess.ViewOnly {
		t.Fatalf("unexpected desktop session: %+v", sess)
	}
	if strings.Contains(rec.Body.String(), "traffic-") {
		t.Fatalf("desktop start response leaked traffic token: %s", rec.Body.String())
	}

	// Once running, viewer gets viewOnly=true from /desktop/start, and cannot resize (403).
	rec = f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer attach desktop: %d %s", rec.Code, rec.Body)
	}
	var viewerSess protocol.CloudDesktopSession
	_ = json.Unmarshal(rec.Body.Bytes(), &viewerSess)
	if !viewerSess.Ready || !viewerSess.ViewOnly {
		t.Fatalf("expected viewer desktop session viewOnly=true, got %+v", viewerSess)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/resize", map[string]any{"width": 390, "height": 800}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer resized desktop: %d %s", rec.Code, rec.Body)
	}

	// Editor can resize desktop to follow pane dimensions (including 390px mobile!).
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/resize", map[string]any{"width": 390, "height": 800})
	if rec.Code != http.StatusOK {
		t.Fatalf("editor resize desktop: %d %s", rec.Code, rec.Body)
	}
	var resizedSess protocol.CloudDesktopSession
	_ = json.Unmarshal(rec.Body.Bytes(), &resizedSess)
	if !resizedSess.Ready || resizedSess.Width != 390 || resizedSess.Height != 800 {
		t.Fatalf("expected resized 390x800 desktop session, got %+v", resizedSess)
	}

	// Unauthenticated WebSocket upgrade is rejected (401).
	_, unauthResp, err := websocket.DefaultDialer.Dial(wsBase+"/ws/cloud/sandboxes/"+sb.ID+"/desktop", nil)
	if err == nil || unauthResp == nil || unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated WS, got err=%v resp=%v", err, unauthResp)
	}

	// Shared-thread viewer still gets non-secret provider capabilities from GET /api/cloud/sandboxes/{id}.
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+sb.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer get sandbox detail: %d %s", rec.Code, rec.Body)
	}
	var viewerDet protocol.CloudSandboxDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &viewerDet); err != nil {
		t.Fatal(err)
	}
	if viewerDet.Provider == nil || !viewerDet.Provider.Desktop {
		t.Fatalf("expected non-secret provider capabilities on viewer sandbox detail, got %+v", viewerDet.Provider)
	}

	// Cross-origin browser request is refused (403) BEFORE dialing upstream.
	beforeEvilConns := vnc.Stats().Connections
	evilHdr := http.Header{
		"Origin":         {"https://evil.example"},
		"X-Workspace-ID": {f.teamWS.ID},
		"Authorization":  {"Bearer " + f.creatorTok},
	}
	_, evilResp, err := websocket.DefaultDialer.Dial(wsBase+"/ws/cloud/sandboxes/"+sb.ID+"/desktop", evilHdr)
	if err == nil || evilResp == nil || evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin WS, got err=%v resp=%v", err, evilResp)
	}
	if vnc.Stats().Connections != beforeEvilConns {
		t.Fatalf("cross-origin request reached upstream VNC before Origin rejection")
	}

	// Outside workspace user gets 404.
	outHdr := http.Header{
		"X-Workspace-ID": {f.otherWS.ID},
		"Authorization":  {"Bearer " + f.outsideTok},
	}
	_, outResp, err := websocket.DefaultDialer.Dial(wsBase+"/ws/cloud/sandboxes/"+sb.ID+"/desktop", outHdr)
	if err == nil || outResp == nil || outResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for other workspace WS, got err=%v resp=%v", err, outResp)
	}

	// Editor opens authenticated WS -> full RFB 3.8 handshake -> receives frame -> sends key & clipboard.
	edDialer := websocket.Dialer{Subprotocols: []string{"binary"}}
	edURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.creatorTok, f.teamWS.ID)
	edConn, edResp, err := edDialer.Dial(edURL, nil)
	if err != nil {
		t.Fatalf("editor WS dial failed (resp=%v): %v", edResp, err)
	}
	if edConn.Subprotocol() != "binary" {
		t.Fatalf("expected negotiated subprotocol binary, got %q", edConn.Subprotocol())
	}
	doRFBHandshakeAndRequestFrame(t, edConn)

	// Send KeyEvent ('X') and ClientCutText ("copied-by-editor").
	keyMsg := make([]byte, 8)
	keyMsg[0] = 4
	keyMsg[1] = 1
	binary.BigEndian.PutUint32(keyMsg[4:8], 'X')
	if err := edConn.WriteMessage(websocket.BinaryMessage, keyMsg); err != nil {
		t.Fatal(err)
	}
	clipMsg := make([]byte, 8+len("copied-by-editor"))
	clipMsg[0] = 6
	binary.BigEndian.PutUint32(clipMsg[4:8], uint32(len("copied-by-editor")))
	copy(clipMsg[8:], "copied-by-editor")
	if err := edConn.WriteMessage(websocket.BinaryMessage, clipMsg); err != nil {
		t.Fatal(err)
	}
	waitDesktopFor(t, 2*time.Second, func() bool {
		st := vnc.Stats()
		return st.KeyEvents >= 1 && st.Clipboard == "copied-by-editor"
	})
	_ = edConn.Close()

	// Viewer opens authenticated WS -> can view framebuffer, but KeyEvent / PointerEvent / Clipboard are dropped server-side!
	beforeViewer := vnc.Stats()
	vwURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.viewerTok, f.teamWS.ID)
	vwConn, vwResp, err := edDialer.Dial(vwURL, nil)
	if err != nil {
		t.Fatalf("viewer WS dial failed (resp=%v): %v", vwResp, err)
	}
	doRFBHandshakeAndRequestFrame(t, vwConn)

	// Attempt to inject KeyEvent + PointerEvent + ClientCutText as a viewer.
	if err := vwConn.WriteMessage(websocket.BinaryMessage, keyMsg); err != nil {
		t.Fatal(err)
	}
	ptrMsg := []byte{5, 1, 0, 50, 0, 50}
	if err := vwConn.WriteMessage(websocket.BinaryMessage, ptrMsg); err != nil {
		t.Fatal(err)
	}
	badClip := make([]byte, 8+len("viewer-pwn"))
	badClip[0] = 6
	binary.BigEndian.PutUint32(badClip[4:8], uint32(len("viewer-pwn")))
	copy(badClip[8:], "viewer-pwn")
	if err := vwConn.WriteMessage(websocket.BinaryMessage, badClip); err != nil {
		t.Fatal(err)
	}
	// Follow with a valid FramebufferUpdateRequest so we know the pump processed every preceding frame.
	fbReq := []byte{3, 0, 0, 0, 0, 0, 2, 0x80, 1, 0xe0}
	if err := vwConn.WriteMessage(websocket.BinaryMessage, fbReq); err != nil {
		t.Fatal(err)
	}
	_ = vwConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, frame, err := vwConn.ReadMessage(); err != nil || len(frame) < 16 || frame[0] != 0 {
		t.Fatalf("viewer should still receive FramebufferUpdate after dropped inputs: err=%v len=%d", err, len(frame))
	}
	afterViewer := vnc.Stats()
	if afterViewer.KeyEvents != beforeViewer.KeyEvents || afterViewer.PointerEvents != beforeViewer.PointerEvents || afterViewer.Clipboard != "copied-by-editor" {
		t.Fatalf("server-side view-only filter leaked viewer input: before=%+v after=%+v", beforeViewer, afterViewer)
	}
	_ = vwConn.Close()

	// Downgrading an editor via PATCH /api/threads/{id} immediately disconnects their open interactive Desktop WS with 4403.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"editorUserIds": []string{f.viewer.ID}}); rec.Code != http.StatusOK {
		t.Fatalf("grant editor: %d %s", rec.Code, rec.Body)
	}
	ed2Conn, _, err := edDialer.Dial(vwURL, nil)
	if err != nil {
		t.Fatalf("editor2 WS dial: %v", err)
	}
	doRFBHandshakeAndRequestFrame(t, ed2Conn)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"editorUserIds": []string{}}); rec.Code != http.StatusOK {
		t.Fatalf("revoke editor: %d %s", rec.Code, rec.Body)
	}
	_ = ed2Conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, closeErr := ed2Conn.ReadMessage()
	var ce *websocket.CloseError
	if !errors.As(closeErr, &ce) || ce.Code != 4403 {
		t.Fatalf("expected immediate 4403 close after editor downgrade, got %v", closeErr)
	}
	_ = ed2Conn.Close()

	// Audit events desktop_opened and desktop_closed must be recorded.
	waitDesktopFor(t, 2*time.Second, func() bool {
		events, err := f.store.ListCloudSandboxEvents(ctx, sb.ID, 0, 50)
		if err != nil {
			return false
		}
		var opened, closed int
		for _, ev := range events {
			if ev.Type == protocol.CloudEventDesktopOpened {
				opened++
			}
			if ev.Type == protocol.CloudEventDesktopClosed {
				closed++
			}
		}
		return opened >= 2 && closed >= 2
	})
}

func doRFBHandshakeAndRequestFrame(t *testing.T, c *websocket.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	mt, ver, err := c.ReadMessage()
	if err != nil || mt != websocket.BinaryMessage || string(ver) != "RFB 003.008\n" {
		t.Fatalf("RFB version failed: err=%v mt=%d ver=%q", err, mt, string(ver))
	}
	if err := c.WriteMessage(websocket.BinaryMessage, []byte("RFB 003.008\n")); err != nil {
		t.Fatal(err)
	}
	_, secTypes, err := c.ReadMessage()
	if err != nil || len(secTypes) < 2 || secTypes[1] != 1 {
		t.Fatalf("RFB security types failed: err=%v %x", err, secTypes)
	}
	if err := c.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
		t.Fatal(err)
	}
	_, secRes, err := c.ReadMessage()
	if err != nil || len(secRes) != 4 || binary.BigEndian.Uint32(secRes) != 0 {
		t.Fatalf("RFB security result failed: err=%v %x", err, secRes)
	}
	if err := c.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
		t.Fatal(err)
	}
	_, srvInit, err := c.ReadMessage()
	if err != nil || len(srvInit) < 24 {
		t.Fatalf("RFB ServerInit failed: err=%v len=%d", err, len(srvInit))
	}
	// Request initial non-incremental framebuffer update.
	fbReq := []byte{3, 0, 0, 0, 0, 0, 2, 0x80, 1, 0xe0}
	if err := c.WriteMessage(websocket.BinaryMessage, fbReq); err != nil {
		t.Fatal(err)
	}
	_, frame, err := c.ReadMessage()
	if err != nil || len(frame) < 16 || frame[0] != 0 {
		t.Fatalf("RFB FramebufferUpdate failed: err=%v len=%d", err, len(frame))
	}
	_ = io.Discard
}

func waitDesktopFor(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestCloudDesktopCapabilityGating(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	svcID := fmt.Sprintf("svc_nodesk_%d", time.Now().UnixNano())
	// Fake driver with Desktop: false (default).
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "fake-nodesk", Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "nodesk-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	th := f.thread("workspace", false)
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("runOn cloud: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	_ = json.Unmarshal(rec.Body.Bytes(), &sb)

	// Provider does not support Desktop -> 501 desktop_unsupported.
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{})
	if rec.Code != http.StatusNotImplemented || codeOf(rec) != "desktop_unsupported" {
		t.Fatalf("expected 501 desktop_unsupported, got %d %s", rec.Code, rec.Body)
	}
}

func TestCloudDesktopUpgradeRejectedDoesNotDisableService(t *testing.T) {
	for _, rejectStatus := range []int{http.StatusNotFound, http.StatusUpgradeRequired} {
		t.Run(fmt.Sprintf("upstream_%d", rejectStatus), func(t *testing.T) {
			f := newSharingFixture(t)
			ctx := context.Background()

			vnc := fake.NewFakeVNCServer(640, 480)
			defer vnc.Close()
			var rejectOnce atomic.Bool
			rejectOnce.Store(true)

			e2bSrv := e2btest.New(e2btest.Options{
				APIKey:  "e2b_reject_ws",
				Desktop: true,
				PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
					if rejectOnce.Load() {
						http.Error(w, "upgrade stripped", rejectStatus)
						return
					}
					vnc.ServeHTTP(w, r)
				},
			})
			defer e2bSrv.Close()

			svcID := fmt.Sprintf("svc_rej_%d_%d", rejectStatus, time.Now().UnixNano())
			drv, err := e2b.New(e2b.Config{
				APIKey:     "e2b_reject_ws",
				APIURL:     e2bSrv.URL,
				SandboxURL: e2bSrv.URL,
				Template:   "ton618-agent",
				Desktop:    "true",
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
				ID: svcID, Name: fmt.Sprintf("e2b-rej-%d", rejectStatus), Provider: "e2b", Enabled: true, Source: "db",
				Config: json.RawMessage(`{}`), APIKey: "e2b_reject_ws",
			}, false); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
				_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
			})

			cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
			cfg.Provider = "e2b"
			svc := sandbox.New(sandbox.Options{
				Store: f.store, Config: cfg, Scope: "reject-test",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
					sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
						if r.ID != svcID {
							return nil, errors.New("other service")
						}
						return drv, nil
					},
				},
				ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
				NoPrepare: true,
			})
			if err := svc.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			f.srv.SetCloud(svc)

			httpSrv := httptest.NewServer(f.srv.Router())
			defer httpSrv.Close()
			wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

			th := f.thread("workspace", false)
			if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
				t.Fatalf("runOn cloud: %d %s", rec.Code, rec.Body)
			}
			rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("wake: %d %s", rec.Code, rec.Body)
			}
			var sb protocol.CloudSandbox
			_ = json.Unmarshal(rec.Body.Bytes(), &sb)

			if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{}); rec.Code != http.StatusOK {
				t.Fatalf("desktop start: %d %s", rec.Code, rec.Body)
			}

			// A single sandbox returning 404/426 on port 6080 must fail locally (502) and NEVER disable
			// Desktop globally for the service (Finding #33).
			wsURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.creatorTok, f.teamWS.ID)
			_, wsResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
			if err == nil || wsResp == nil || wsResp.StatusCode != http.StatusBadGateway {
				t.Fatalf("expected 502 on upstream %d, got err=%v resp=%v", rejectStatus, err, wsResp)
			}

			// Provider STILL reports desktop:true and subsequent desktop/start + WS still work.
			rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud", nil)
			var cloudCfg protocol.CloudConfig
			_ = json.Unmarshal(rec.Body.Bytes(), &cloudCfg)
			if cloudCfg.Provider == nil || !cloudCfg.Provider.Desktop {
				t.Fatalf("single sandbox upstream %d must NOT disable service Desktop capability, got %+v", rejectStatus, cloudCfg.Provider)
			}
			rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{})
			if rec.Code != http.StatusOK {
				t.Fatalf("expected desktop/start 200 after single sandbox %d, got %d %s", rejectStatus, rec.Code, rec.Body)
			}

			// Once a healthy sandbox answers on port 6080, Desktop connects cleanly on the same service.
			rejectOnce.Store(false)
			edDialer := websocket.Dialer{Subprotocols: []string{"binary"}}
			okConn, okResp, err := edDialer.Dial(wsURL, nil)
			if err != nil {
				t.Fatalf("healthy desktop WS dial after %d failed (resp=%v): %v", rejectStatus, okResp, err)
			}
			doRFBHandshakeAndRequestFrame(t, okConn)
			_ = okConn.Close()
		})
	}
}

func TestCloudDesktopRejectsOversizedUpstreamMessage(t *testing.T) {
	if desktopUpstreamMaxMessageBytes != 16<<20 {
		t.Fatalf("default desktopUpstreamMaxMessageBytes = %d, want 16 MiB", desktopUpstreamMaxMessageBytes)
	}
	origLimit := desktopUpstreamMaxMessageBytes
	desktopUpstreamMaxMessageBytes = 64 << 10 // 64 KiB cap for fast regression test
	t.Cleanup(func() { desktopUpstreamMaxMessageBytes = origLimit })

	f := newSharingFixture(t)
	ctx := context.Background()

	upstreamClosed := make(chan struct{})
	upgrader := websocket.Upgrader{
		Subprotocols: []string{"binary"},
		CheckOrigin:  func(*http.Request) bool { return true },
	}
	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_oversize",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer func() {
				_ = conn.Close()
				select {
				case <-upstreamClosed:
				default:
					close(upstreamClosed)
				}
			}()
			// Stream an oversized fragmented binary message (96 KiB > 64 KiB limit).
			writer, err := conn.NextWriter(websocket.BinaryMessage)
			if err != nil {
				return
			}
			chunk := make([]byte, 8<<10)
			for i := 0; i < 12; i++ {
				if _, werr := writer.Write(chunk); werr != nil {
					return
				}
			}
			_ = writer.Close()
			// Wait until the proxy tears down our upstream socket.
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			_, _, _ = conn.ReadMessage()
		},
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_big_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey:     "e2b_oversize",
		APIURL:     e2bSrv.URL,
		SandboxURL: e2bSrv.URL,
		Template:   "ton618-agent",
		Desktop:    "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-oversize", Provider: "e2b", Enabled: true, Source: "db",
		Config: json.RawMessage(`{}`), APIKey: "e2b_oversize",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "oversize-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	httpSrv := httptest.NewServer(f.srv.Router())
	defer httpSrv.Close()
	wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("runOn cloud: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	_ = json.Unmarshal(rec.Body.Bytes(), &sb)

	dialer := websocket.Dialer{Subprotocols: []string{"binary"}}
	wsURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.creatorTok, f.teamWS.ID)
	conn, resp, err := dialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed (resp=%v): %v", resp, err)
	}
	defer conn.Close()

	// Client must see the bridge terminate cleanly without receiving an unbounded message.
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, readErr := conn.ReadMessage()
	if readErr == nil {
		t.Fatal("expected bridge to reject oversized upstream message and close client socket")
	}
	select {
	case <-upstreamClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("expected proxy to close upstream VNC connection after oversized message")
	}
}

func TestCloudDesktopHeartbeatAndViewerKeepalive(t *testing.T) {
	origPing := desktopWSPingPeriod
	origRead := desktopWSReadDeadline
	origWrite := desktopWSWriteDeadline
	desktopWSPingPeriod = 50 * time.Millisecond
	desktopWSReadDeadline = 160 * time.Millisecond
	desktopWSWriteDeadline = 1 * time.Second
	t.Cleanup(func() {
		desktopWSPingPeriod = origPing
		desktopWSReadDeadline = origRead
		desktopWSWriteDeadline = origWrite
	})

	f := newSharingFixture(t)
	ctx := context.Background()

	vnc := fake.NewFakeVNCServer(640, 480)
	defer vnc.Close()

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_hb_test",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
			vnc.ServeHTTP(w, r)
		},
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_hb_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey:     "e2b_hb_test",
		APIURL:     e2bSrv.URL,
		SandboxURL: e2bSrv.URL,
		Template:   "ton618-agent",
		Desktop:    "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-hb", Provider: "e2b", Enabled: true, Source: "db",
		Config: json.RawMessage(`{}`), APIKey: "e2b_hb_test",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAfter = 5 * time.Minute
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "hb-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	httpSrv := httptest.NewServer(f.srv.Router())
	defer httpSrv.Close()
	wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("runOn cloud: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	_ = json.Unmarshal(rec.Body.Bytes(), &sb)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("desktop start: %d %s", rec.Code, rec.Body)
	}

	// 1. Read-only viewer connecting to Desktop must NOT extend the sandbox idle deadline (Finding #32).
	shortExp := time.Now().Add(45 * time.Second).UTC().Truncate(time.Second)
	if _, err := f.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET expires_at = $1 WHERE id = $2`, shortExp, sb.ID); err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{Subprotocols: []string{"binary"}}
	vwURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.viewerTok, f.teamWS.ID)
	vwConn, _, err := dialer.Dial(vwURL, nil)
	if err != nil {
		t.Fatalf("viewer dial: %v", err)
	}
	doRFBHandshakeAndRequestFrame(t, vwConn)
	_ = vwConn.Close()
	waitDesktopFor(t, 2*time.Second, func() bool {
		events, _ := f.store.ListCloudSandboxEvents(ctx, sb.ID, 0, 20)
		for _, ev := range events {
			if ev.Type == protocol.CloudEventDesktopClosed {
				return true
			}
		}
		return false
	})
	rowAfterViewer, err := svc.SandboxRow(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rowAfterViewer.ExpiresAt == nil || !rowAfterViewer.ExpiresAt.Equal(shortExp) {
		t.Fatalf("viewer Desktop session must NOT extend sandbox idle deadline: want %v, got %v", shortExp, rowAfterViewer.ExpiresAt)
	}

	// 2. Editor Desktop session DOES refresh idle deadline AND stays alive while answering pings,
	//    then gets closed automatically when the client stops replying to pings (Finding #32).
	edURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.creatorTok, f.teamWS.ID)
	edConn, _, err := dialer.Dial(edURL, nil)
	if err != nil {
		t.Fatalf("editor dial: %v", err)
	}
	defer edConn.Close()
	doRFBHandshakeAndRequestFrame(t, edConn)

	rowAfterEditor, err := svc.SandboxRow(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rowAfterEditor.ExpiresAt == nil || !rowAfterEditor.ExpiresAt.After(shortExp.Add(2*time.Minute)) {
		t.Fatalf("editor Desktop session should refresh idle deadline beyond %v, got %v", shortExp, rowAfterEditor.ExpiresAt)
	}

	// Stop answering pings (simulates a slept laptop / half-open TCP socket).
	edConn.SetPingHandler(func(string) error { return nil })
	_ = edConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, _, rerr := edConn.ReadMessage(); rerr != nil {
			break
		}
	}

	// Confirm the handler exited and recorded the second desktop_closed event promptly.
	waitDesktopFor(t, 2*time.Second, func() bool {
		events, _ := f.store.ListCloudSandboxEvents(ctx, sb.ID, 0, 20)
		closed := 0
		for _, ev := range events {
			if ev.Type == protocol.CloudEventDesktopClosed {
				closed++
			}
		}
		return closed >= 2
	})
}
