package api

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

// TestCloudDesktopViewOnlyRFB33DowngradeAndClientInitSharedFlag verifies TON-256 end-to-end over
// /ws/cloud/sandboxes/{id}/desktop using a TigerVNC-compatible mock server that implements RFC 6143
// RFB 3.3 downgrade (-SecurityTypes None):
//   - a read-only viewer attempting RFB 3.3 downgrade (or RFB 3.7 / garbage) is immediately closed
//     with WebSocket policy violation (1008) before a single byte reaches upstream VNC;
//   - a read-only viewer sending valid RFB 3.8 with ClientInit shared-flag=0 (exclusive) has its
//     ClientInit rewritten to shared-flag=1 so it cannot disconnect other active desktop viewers.
func TestCloudDesktopViewOnlyRFB33DowngradeAndClientInitSharedFlag(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	var (
		upMu           sync.Mutex
		upRawBytes     int
		upKeyEvents    int
		upPointerEvs   int
		upCutTexts     int
		upClientInits  []byte
		upClientInitCh = make(chan byte, 4)
	)
	resetUpstreamStats := func() {
		upMu.Lock()
		upRawBytes = 0
		upKeyEvents = 0
		upPointerEvs = 0
		upCutTexts = 0
		upClientInits = nil
		upMu.Unlock()
	}

	upgrader := websocket.Upgrader{
		Subprotocols: []string{"binary"},
		CheckOrigin:  func(*http.Request) bool { return true },
	}
	// TigerVNC-like upstream handler: advertises RFB 3.8, downgrades to RFB 3.3 if client sends
	// "RFB 003.003\n" (omitting client SecurityType selection per RFC 6143 §7.1.1), and records
	// ClientInit shared-flag and any KeyEvent/PointerEvent/ClientCutText that reach it.
	tigerVNCHandler := func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
		if port != 6080 {
			http.Error(w, "unexpected port", http.StatusBadGateway)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		_ = conn.WriteMessage(websocket.BinaryMessage, []byte("RFB 003.008\n"))
		br := bufio.NewReader(&wsBinReader{
			conn: conn,
			onBytes: func(n int) {
				upMu.Lock()
				upRawBytes += n
				upMu.Unlock()
			},
		})
		var clientVer [12]byte
		if _, err := io.ReadFull(br, clientVer[:]); err != nil {
			return
		}
		if string(clientVer[:]) == "RFB 003.003\n" {
			// RFB 3.3: server picks SecurityType None (uint32 = 1) directly, NO client SecurityType byte!
			_ = conn.WriteMessage(websocket.BinaryMessage, []byte{0, 0, 0, 1})
		} else {
			// RFB 3.8: server offers 1 security type (None = 1), reads 1B client choice, sends SecurityResult OK.
			_ = conn.WriteMessage(websocket.BinaryMessage, []byte{1, 1})
			var sec [1]byte
			if _, err := io.ReadFull(br, sec[:]); err != nil || sec[0] != 1 {
				return
			}
			_ = conn.WriteMessage(websocket.BinaryMessage, []byte{0, 0, 0, 0})
		}
		// ClientInit (1 byte shared-flag).
		var clientInit [1]byte
		if _, err := io.ReadFull(br, clientInit[:]); err != nil {
			return
		}
		upMu.Lock()
		upClientInits = append(upClientInits, clientInit[0])
		upMu.Unlock()
		select {
		case upClientInitCh <- clientInit[0]:
		default:
		}
		// Minimal ServerInit (24B + 4B name).
		srvInit := make([]byte, 28)
		binary.BigEndian.PutUint16(srvInit[0:2], 640)
		binary.BigEndian.PutUint16(srvInit[2:4], 480)
		binary.BigEndian.PutUint32(srvInit[20:24], 4)
		copy(srvInit[24:], "test")
		_ = conn.WriteMessage(websocket.BinaryMessage, srvInit)

		// Read client RFB messages and count any input/mutation messages.
		for {
			msgType, err := br.ReadByte()
			if err != nil {
				return
			}
			switch msgType {
			case 0: // SetPixelFormat (19 remaining)
				if _, err := io.CopyN(io.Discard, br, 19); err != nil {
					return
				}
			case 2: // SetEncodings (3 remaining + 4*n)
				var hdr [3]byte
				if _, err := io.ReadFull(br, hdr[:]); err != nil {
					return
				}
				n := int(binary.BigEndian.Uint16(hdr[1:3]))
				if _, err := io.CopyN(io.Discard, br, int64(n*4)); err != nil {
					return
				}
			case 3: // FramebufferUpdateRequest (9 remaining)
				if _, err := io.CopyN(io.Discard, br, 9); err != nil {
					return
				}
				// Reply with a minimal 0-rect FramebufferUpdate (4 bytes).
				_ = conn.WriteMessage(websocket.BinaryMessage, []byte{0, 0, 0, 0})
			case 4: // KeyEvent (7 remaining)
				if _, err := io.CopyN(io.Discard, br, 7); err != nil {
					return
				}
				upMu.Lock()
				upKeyEvents++
				upMu.Unlock()
			case 5: // PointerEvent (5 remaining)
				if _, err := io.CopyN(io.Discard, br, 5); err != nil {
					return
				}
				upMu.Lock()
				upPointerEvs++
				upMu.Unlock()
			case 6: // ClientCutText (7 remaining + length)
				var hdr [7]byte
				if _, err := io.ReadFull(br, hdr[:]); err != nil {
					return
				}
				n := binary.BigEndian.Uint32(hdr[3:7])
				if _, err := io.CopyN(io.Discard, br, int64(n)); err != nil {
					return
				}
				upMu.Lock()
				upCutTexts++
				upMu.Unlock()
			default:
				return
			}
		}
	}

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:      "e2b_rfb33_sec",
		Desktop:     true,
		PortHandler: tigerVNCHandler,
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_rfb33_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey:     "e2b_rfb33_sec",
		APIURL:     e2bSrv.URL,
		SandboxURL: e2bSrv.URL,
		Template:   "ton618-agent",
		Desktop:    "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-rfb33", Provider: "e2b", Enabled: true, Source: "db",
		Config: json.RawMessage(`{}`), APIKey: "e2b_rfb33_sec",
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
		Store: f.store, Config: cfg, Scope: "rfb33-sec-test",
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
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("runOn cloud: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+th.ID+"/sandbox/wake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	var sb protocol.CloudSandbox
	_ = json.Unmarshal(rec.Body.Bytes(), &sb)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+sb.ID+"/desktop/start", map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("desktop start: %d %s", rec.Code, rec.Body)
	}

	dialer := websocket.Dialer{Subprotocols: []string{"binary"}}
	vwURL := fmt.Sprintf("%s/ws/cloud/sandboxes/%s/desktop?token=%s&workspaceId=%s", wsBase, sb.ID, f.viewerTok, f.teamWS.ID)

	// 1. RFB 3.3 downgrade + smuggled KeyEvent/PointerEvent/ClientCutText, RFB 3.7, and garbage MUST
	//    be immediately rejected with WebSocket close code 1008 (ClosePolicyViolation) and forward 0 bytes!
	smugglePayload := append([]byte("RFB 003.003\n"),
		0x01,                                          // ClientInit (consumed as SecurityType=1 under bug)
		0x03, 0x02, 0x00, 0x00, 0x06, 0, 0, 0, 0, 0, // FramebufferUpdateRequest (10B) containing SetEncodings header for filter
		0x04, 0x01, 0, 0, 0, 0, 0, 'X', // Smuggled KeyEvent!
		0x05, 0x01, 0, 10, 0, 20, // Smuggled PointerEvent!
		0x06, 0, 0, 0, 0, 0, 0, 3, 'p', 'w', 'n', // Smuggled ClientCutText!
	)
	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{"rfb_3_3_smuggle", smugglePayload},
		{"rfb_3_7", []byte("RFB 003.007\n")},
		{"garbage", []byte("GARBAGE_VERS")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetUpstreamStats()
			conn, resp, err := dialer.Dial(vwURL, nil)
			if err != nil {
				t.Fatalf("viewer dial failed (resp=%v): %v", resp, err)
			}
			defer conn.Close()

			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			// Read server's RFB 003.008\n banner first.
			if _, ver, err := conn.ReadMessage(); err != nil || string(ver) != "RFB 003.008\n" {
				t.Fatalf("server RFB banner failed: err=%v ver=%q", err, string(ver))
			}
			// Send downgraded / invalid client protocol version + smuggled payload.
			if err := conn.WriteMessage(websocket.BinaryMessage, tc.payload); err != nil {
				t.Fatalf("write payload: %v", err)
			}
			// Proxy MUST close the socket with ClosePolicyViolation (1008).
			_, _, closeErr := conn.ReadMessage()
			var ce *websocket.CloseError
			if !errors.As(closeErr, &ce) || ce.Code != websocket.ClosePolicyViolation {
				t.Fatalf("expected ClosePolicyViolation (1008) for %s, got %v", tc.name, closeErr)
			}
			upMu.Lock()
			gotBytes, gotKeys, gotPtrs, gotCuts := upRawBytes, upKeyEvents, upPointerEvs, upCutTexts
			upMu.Unlock()
			if gotBytes != 0 || gotKeys != 0 || gotPtrs != 0 || gotCuts != 0 {
				t.Fatalf("downgrade %s leaked data upstream: bytes=%d keys=%d ptrs=%d cuts=%d", tc.name, gotBytes, gotKeys, gotPtrs, gotCuts)
			}
		})
	}

	// 2. Valid RFB 3.8 viewer sending ClientInit shared-flag=0 (exclusive) MUST have it rewritten to 1!
	t.Run("client_init_forces_shared_flag", func(t *testing.T) {
		resetUpstreamStats()
		conn, resp, err := dialer.Dial(vwURL, nil)
		if err != nil {
			t.Fatalf("viewer dial failed (resp=%v): %v", resp, err)
		}
		defer conn.Close()

		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, ver, err := conn.ReadMessage(); err != nil || string(ver) != "RFB 003.008\n" {
			t.Fatalf("server banner: err=%v ver=%q", err, string(ver))
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte("RFB 003.008\n")); err != nil {
			t.Fatal(err)
		}
		if _, secTypes, err := conn.ReadMessage(); err != nil || len(secTypes) < 2 || secTypes[1] != 1 {
			t.Fatalf("security types: err=%v %x", err, secTypes)
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
			t.Fatal(err)
		}
		if _, secRes, err := conn.ReadMessage(); err != nil || len(secRes) != 4 || binary.BigEndian.Uint32(secRes) != 0 {
			t.Fatalf("security result: err=%v %x", err, secRes)
		}
		// Send ClientInit with shared-flag = 0 (exclusive mode attempt!).
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0}); err != nil {
			t.Fatal(err)
		}
		if _, srvInit, err := conn.ReadMessage(); err != nil || len(srvInit) < 24 {
			t.Fatalf("ServerInit: err=%v len=%d", err, len(srvInit))
		}
		select {
		case gotFlag := <-upClientInitCh:
			if gotFlag != 1 {
				t.Fatalf("upstream observed ClientInit shared-flag=%d, want 1 (forced shared)", gotFlag)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for upstream ClientInit")
		}
		// Follow with FramebufferUpdateRequest to prove session remains synchronized and usable.
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte{3, 0, 0, 0, 0, 0, 2, 0x80, 1, 0xe0}); err != nil {
			t.Fatal(err)
		}
		if _, frame, err := conn.ReadMessage(); err != nil || len(frame) < 4 || frame[0] != 0 {
			t.Fatalf("post-ClientInit FramebufferUpdate failed: err=%v frame=%x", err, frame)
		}
	})
}

type wsBinReader struct {
	conn    *websocket.Conn
	cur     io.Reader
	onBytes func(int)
}

func (r *wsBinReader) Read(p []byte) (int, error) {
	for {
		if r.cur == nil {
			_, rd, err := r.conn.NextReader()
			if err != nil {
				return 0, err
			}
			r.cur = rd
		}
		n, err := r.cur.Read(p)
		if n > 0 && r.onBytes != nil {
			r.onBytes(n)
		}
		if err == io.EOF {
			r.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}
