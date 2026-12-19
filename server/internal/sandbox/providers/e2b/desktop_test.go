package e2b_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

func TestPortTargetAndTrafficTokenSecurity(t *testing.T) {
	vnc := fake.NewFakeVNCServer(640, 480)
	defer vnc.Close()

	srv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_testkey",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
			if port != 6080 {
				http.Error(w, "wrong port", http.StatusBadGateway)
				return
			}
			vnc.ServeHTTP(w, r)
		},
	})
	defer srv.Close()

	drv, err := e2b.New(e2b.Config{
		APIKey:     "e2b_testkey",
		APIURL:     srv.URL,
		SandboxURL: srv.URL,
		Template:   "ton618-agent",
		Desktop:    "auto",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Before Check(), auto mode keeps Desktop conservative (false) until template alias reports it.
	if drv.Capabilities().Desktop {
		t.Fatalf("expected Desktop=false before auto-detection check")
	}
	chk := drv.Check(context.Background(), sandbox.CallMeta{RequestID: "req_chk"})
	if !chk.OK {
		t.Fatalf("Check failed: %+v", chk)
	}
	if !drv.Capabilities().Desktop || !drv.Capabilities().Ports || drv.Capabilities().DesktopPort != 6080 {
		t.Fatalf("expected Desktop=true Ports=true DesktopPort=6080 after Check, got %+v", drv.Capabilities())
	}

	conn, _, _, err := drv.Create(context.Background(), sandbox.CallMeta{RequestID: "req_create"}, sandbox.CreateSpec{
		Key:      "sbx_port_test",
		Template: "ton618-agent",
		Size:     sandbox.Size{ID: "large", VCPU: 4, MemoryMB: 8192},
		Timeout:  5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if conn.TrafficAccessToken == "" {
		t.Fatalf("expected Create to capture TrafficAccessToken")
	}

	// Security check (Captain rule): direct request to :6080 WITHOUT e2b-traffic-access-token MUST get 403.
	noTokReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/websockify", nil)
	noTokReq.Header.Set("E2b-Sandbox-Id", conn.Ref)
	noTokReq.Header.Set("E2b-Sandbox-Port", "6080")
	resp, err := http.DefaultClient.Do(noTokReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without e2b-traffic-access-token, got %d", resp.StatusCode)
	}

	// Wrong traffic token also gets 403.
	badTokReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/websockify", nil)
	badTokReq.Header.Set("E2b-Sandbox-Id", conn.Ref)
	badTokReq.Header.Set("E2b-Sandbox-Port", "6080")
	badTokReq.Header.Set("e2b-traffic-access-token", "wrong-token")
	resp, err = http.DefaultClient.Do(badTokReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 with wrong e2b-traffic-access-token, got %d", resp.StatusCode)
	}

	// PortTarget with SandboxURL builds header-routed ws:// target with e2b-traffic-access-token.
	target, err := drv.PortTarget(conn, sandbox.CallMeta{RequestID: "req_ws"}, 6080, "/websockify", true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(target.URL, "ws://") || !strings.HasSuffix(target.URL, "/websockify") {
		t.Fatalf("unexpected PortTarget URL: %q", target.URL)
	}
	if got := target.Headers.Get("E2b-Sandbox-Port"); got != "6080" {
		t.Fatalf("expected E2b-Sandbox-Port=6080, got %q", got)
	}
	if got := target.Headers.Get("e2b-traffic-access-token"); got != conn.TrafficAccessToken {
		t.Fatalf("expected e2b-traffic-access-token header, got %q", got)
	}
	// Token must never appear in the URL itself.
	if u, err := url.Parse(target.URL); err != nil || strings.Contains(u.RawQuery, conn.TrafficAccessToken) || strings.Contains(target.URL, conn.TrafficAccessToken) {
		t.Fatalf("traffic token must never appear in URL: %q", target.URL)
	}

	// Dial WebSocket using PortTarget and verify RFB 3.8 banner arrives.
	wsConn, _, err := websocket.DefaultDialer.Dial(target.URL, target.Headers)
	if err != nil {
		t.Fatalf("dial desktop WS via PortTarget: %v", err)
	}
	defer wsConn.Close()
	mt, msg, err := wsConn.ReadMessage()
	if err != nil {
		t.Fatalf("read RFB banner: %v", err)
	}
	if mt != websocket.BinaryMessage || string(msg) != "RFB 003.008\n" {
		t.Fatalf("expected RFB 003.008 banner, got type=%d msg=%q", mt, string(msg))
	}

	// Also verify host-based routing (<port>-<id>.<domain>) when SandboxURL is unset.
	hostDrv, err := e2b.New(e2b.Config{APIKey: "e2b_testkey", Domain: "e2b.app", Desktop: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !hostDrv.Capabilities().Desktop {
		t.Fatalf("expected Desktop=true when explicitly enabled")
	}
	ht, err := hostDrv.PortTarget(sandbox.Conn{Ref: "abc123", TrafficAccessToken: "tok99"}, sandbox.CallMeta{RequestID: "req_h"}, 6080, "/websockify", true)
	if err != nil {
		t.Fatal(err)
	}
	if ht.URL != "wss://6080-abc123.e2b.app/websockify" {
		t.Fatalf("unexpected host-routed URL: %q", ht.URL)
	}
	if ht.Headers.Get("e2b-traffic-access-token") != "tok99" {
		t.Fatalf("missing traffic token on host-routed target")
	}

	// Defense-in-depth: PortTarget must reject reserved envd port 49983 on both routing modes.
	if _, err := drv.PortTarget(conn, sandbox.CallMeta{}, e2b.EnvdPort, "/websockify", true); !errors.Is(err, sandbox.ErrReservedPort) {
		t.Fatalf("header-routed PortTarget(49983) = %v, want ErrReservedPort", err)
	}
	if _, err := hostDrv.PortTarget(sandbox.Conn{Ref: "abc123", TrafficAccessToken: "tok99"}, sandbox.CallMeta{}, e2b.EnvdPort, "/websockify", true); !errors.Is(err, sandbox.ErrReservedPort) {
		t.Fatalf("host-routed PortTarget(49983) = %v, want ErrReservedPort", err)
	}
}

func TestConnectRecoversTrafficTokenOnTransientDetailFailure(t *testing.T) {
	var detailCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/sandboxes/sbx_1/connect":
			// Simulate older endpoint omitting trafficAccessToken on connect.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sandboxID":       "sbx_1",
				"envdAccessToken": "envd-tok-1",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx_1":
			if detailCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"message":"transient"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sandboxID":          "sbx_1",
				"state":              "running",
				"envdAccessToken":    "envd-tok-1",
				"trafficAccessToken": "traffic-tok-recovered",
				"domain":             "e2b.test",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	drv, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	conn, _, _, err := drv.Connect(context.Background(), sandbox.CallMeta{RequestID: "req_tok"}, "sbx_1", time.Minute)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if conn.TrafficAccessToken != "traffic-tok-recovered" || conn.AccessToken != "envd-tok-1" || conn.Domain != "e2b.test" {
		t.Fatalf("expected Connect to retry transient detail failure and recover TrafficAccessToken, got %+v (detailCalls=%d)", conn, detailCalls.Load())
	}
}

// TestLiveDesktop verifies on-demand XFCE/VNC startup, 403 enforcement without
// e2b-traffic-access-token, and a real RFB 3.8 WebSocket handshake against a live E2B endpoint
// when TON618_E2B_LIVE=1. Logs only timings and shapes (never endpoint URLs or keys).
func TestLiveDesktop(t *testing.T) {
	if os.Getenv("TON618_E2B_LIVE") != "1" {
		t.Skip("set TON618_E2B_LIVE=1 with E2B_* env vars to run live desktop test")
	}
	tpl := strings.TrimSpace(os.Getenv("TON618_E2B_TEMPLATE"))
	if tpl == "" {
		tpl = "ton618-agent"
	}
	drv, err := e2b.New(e2b.Config{
		APIKey:          os.Getenv("E2B_API_KEY"),
		APIURL:          os.Getenv("E2B_API_URL"),
		SandboxURL:      os.Getenv("E2B_SANDBOX_URL"),
		Domain:          os.Getenv("E2B_DOMAIN"),
		MemorySnapshots: os.Getenv("E2B_MEMORY_SNAPSHOTS"),
		CAFile:          os.Getenv("TON618_E2B_CA_FILE"),
		Template:        tpl,
		Desktop:         "auto",
		UserAgent:       "ton618-live-desktop-test/1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	chk := drv.Check(ctx, sandbox.CallMeta{RequestID: sandbox.NewRequestID()})
	caps := drv.Capabilities()
	t.Logf("check ok=%v latency=%dms caps={desktop:%v pty:%v ports:%v desktopPort:%d}",
		chk.OK, chk.LatencyMS, caps.Desktop, caps.PTY, caps.Ports, caps.DesktopPort)
	if !chk.OK || !caps.Desktop || !caps.Ports {
		t.Fatalf("expected healthy endpoint with desktop+ports capabilities, got ok=%v caps=%+v", chk.OK, caps)
	}

	reqID := sandbox.NewRequestID()
	conn, info, _, err := drv.Create(ctx, sandbox.CallMeta{RequestID: reqID}, sandbox.CreateSpec{
		Key:       "livedesk-" + reqID,
		Template:  tpl,
		Size:      sandbox.Size{ID: "large", VCPU: 2, MemoryMB: 2048},
		Timeout:   3 * time.Minute,
		OnTimeout: sandbox.OnTimeoutKill,
		Metadata:  map[string]string{"ton618.scope": "ton-225-live"},
	})
	if err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	t.Cleanup(func() {
		kctx, kcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer kcancel()
		_, _ = drv.Kill(kctx, sandbox.CallMeta{RequestID: reqID}, conn.Ref)
	})
	t.Logf("created ref=%s template=%s hasEnvdToken=%v hasTrafficToken=%v",
		conn.Ref, info.Template, conn.AccessToken != "", conn.TrafficAccessToken != "")
	if conn.TrafficAccessToken == "" {
		t.Fatalf("expected TrafficAccessToken on allowPublicTraffic=false sandbox")
	}

	// Start desktop stack on demand (retry briefly for envd readiness).
	var res sandbox.ExecResult
	for i := 0; i < 10; i++ {
		res, err = drv.Exec(ctx, sandbox.CallMeta{RequestID: reqID}, conn, sandbox.ExecSpec{
			Cmd:     []string{sandbox.DesktopCommand, "start", "--port", "6080"},
			Cwd:     "/workspace",
			User:    "user",
			Timeout: 60 * time.Second,
		})
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("ton618-desktop start failed: err=%v exit=%d stdout=%q stderr=%q", err, res.ExitCode, res.Stdout, res.Stderr)
	}
	t.Logf("desktop start stdout: %s", strings.TrimSpace(res.Stdout))

	// Direct request to :6080 without e2b-traffic-access-token MUST return 403.
	httpTarget, err := drv.PortTarget(conn, sandbox.CallMeta{RequestID: reqID}, 6080, "/websockify", false)
	if err != nil {
		t.Fatal(err)
	}
	noTokHdr := httpTarget.Headers.Clone()
	noTokHdr.Del("e2b-traffic-access-token")
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, httpTarget.URL, nil)
	req.Header = noTokHdr
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on :6080 without e2b-traffic-access-token, got %d", resp.StatusCode)
	}
	t.Logf("direct :6080 without token -> HTTP %d (expected 403)", resp.StatusCode)

	// HTTP GET /vnc.html WITH e2b-traffic-access-token confirms port 6080 websockify is reachable.
	vncHTMLTarget, err := drv.PortTarget(conn, sandbox.CallMeta{RequestID: reqID}, 6080, "/vnc.html", false)
	if err != nil {
		t.Fatal(err)
	}
	vncReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, vncHTMLTarget.URL, nil)
	vncReq.Header = vncHTMLTarget.Headers
	vncResp, err := http.DefaultClient.Do(vncReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = vncResp.Body.Close()
	t.Logf("HTTP GET :6080/vnc.html with token -> HTTP %d", vncResp.StatusCode)
	if vncResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on :6080/vnc.html with token, got %d", vncResp.StatusCode)
	}

	// WebSocket upgrade via PortTarget (adds e2b-traffic-access-token) -> real RFB 3.8 handshake.
	wsTarget, err := drv.PortTarget(conn, sandbox.CallMeta{RequestID: reqID}, 6080, "/websockify", true)
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{Subprotocols: []string{"binary"}, HandshakeTimeout: 15 * time.Second, TLSClientConfig: wsTarget.TLSConfig}
	wsConn, wsResp, err := dialer.DialContext(ctx, wsTarget.URL, wsTarget.Headers)
	if err != nil {
		code := 0
		serverHdr := ""
		if wsResp != nil {
			code = wsResp.StatusCode
			serverHdr = wsResp.Header.Get("Server")
			_ = wsResp.Body.Close()
		}
		t.Fatalf("WS dial to :6080 failed (status=%d server=%q): %v", code, serverHdr, err)
	}
	defer wsConn.Close()
	_ = wsConn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, ver, err := wsConn.ReadMessage()
	if err != nil || !strings.HasPrefix(string(ver), "RFB ") {
		t.Fatalf("RFB banner failed: err=%v ver=%q", err, string(ver))
	}
	if err := wsConn.WriteMessage(websocket.BinaryMessage, []byte("RFB 003.008\n")); err != nil {
		t.Fatal(err)
	}
	_, sec, err := wsConn.ReadMessage()
	if err != nil || len(sec) < 2 {
		t.Fatalf("RFB security types failed: err=%v sec=%x", err, sec)
	}
	if err := wsConn.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
		t.Fatal(err)
	}
	_, secRes, err := wsConn.ReadMessage()
	if err != nil || len(secRes) != 4 || binary.BigEndian.Uint32(secRes) != 0 {
		t.Fatalf("RFB security result failed: err=%v res=%x", err, secRes)
	}
	if err := wsConn.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
		t.Fatal(err)
	}
	_, srvInit, err := wsConn.ReadMessage()
	if err != nil || len(srvInit) < 24 {
		t.Fatalf("RFB ServerInit failed: err=%v len=%d", err, len(srvInit))
	}
	w := binary.BigEndian.Uint16(srvInit[0:2])
	h := binary.BigEndian.Uint16(srvInit[2:4])
	nameLen := binary.BigEndian.Uint32(srvInit[20:24])
	name := ""
	if int(24+nameLen) <= len(srvInit) {
		name = string(srvInit[24 : 24+nameLen])
	}
	t.Logf("REAL RFB 3.8 handshake OK! subprotocol=%q banner=%q geometry=%dx%d name=%q",
		wsConn.Subprotocol(), strings.TrimSpace(string(ver)), w, h, name)
}
