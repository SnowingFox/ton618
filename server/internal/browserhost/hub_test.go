package browserhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type recordingBroadcaster struct {
	mu     sync.Mutex
	events []protocol.WorkspaceEvent
}

func (b *recordingBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	b.mu.Lock()
	b.events = append(b.events, ev)
	b.mu.Unlock()
}

func (b *recordingBroadcaster) snapshot() []protocol.WorkspaceEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]protocol.WorkspaceEvent{}, b.events...)
}

// fakeHost is a desktop browser host speaking the /ws/browser-host protocol.
type fakeHost struct {
	t    *testing.T
	conn *websocket.Conn
	mu   sync.Mutex
}

type hostRequest struct {
	ID    string          `json:"id"`
	Op    string          `json:"op"`
	TabID string          `json:"tabId"`
	Args  json.RawMessage `json:"args"`
}

func newTestServer(t *testing.T, hub *Hub) *httptest.Server {
	t.Helper()
	r := chi.NewRouter()
	hub.Mount(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func dialHost(t *testing.T, srv *httptest.Server, tabs []protocol.BrowserTab) *fakeHost {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/browser-host"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.WriteJSON(map[string]any{"type": "hello", "name": "test-desktop", "platform": "macos", "tabs": tabs}); err != nil {
		t.Fatalf("hello: %v", err)
	}
	var welcome map[string]any
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome, got %v (%v)", welcome, err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	return &fakeHost{t: t, conn: conn}
}

func (h *fakeHost) next() hostRequest {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var req hostRequest
	if err := h.conn.ReadJSON(&req); err != nil {
		h.t.Fatalf("read request: %v", err)
	}
	return req
}

func (h *fakeHost) send(v any) {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.conn.WriteJSON(v); err != nil {
		h.t.Fatalf("write: %v", err)
	}
}

// serve answers requests with fn until the connection closes.
func (h *fakeHost) serve(fn func(req hostRequest) map[string]any) {
	go func() {
		for {
			var req hostRequest
			if err := h.conn.ReadJSON(&req); err != nil {
				return
			}
			resp := fn(req)
			resp["id"] = req.ID
			h.mu.Lock()
			_ = h.conn.WriteJSON(resp)
			h.mu.Unlock()
		}
	}()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestCallWithoutHostIsUnavailable(t *testing.T) {
	hub := NewHub(nil, Options{})
	if hub.Connected(Owner{}) {
		t.Fatal("expected no host")
	}
	_, err := hub.Call(context.Background(), Owner{}, "tabs", "", nil, 0)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestCallRoundTripAndTabsEvents(t *testing.T) {
	bc := &recordingBroadcaster{}
	hub := NewHub(bc, Options{})
	srv := newTestServer(t, hub)

	initial := []protocol.BrowserTab{{TabID: "t1", URL: "https://example.com/", Title: "Example", CreatedAt: "2026-12-10T00:00:00Z"}}
	host := dialHost(t, srv, initial)
	waitFor(t, func() bool { return hub.Connected(Owner{}) })

	if st := hub.Status(Owner{}); !st.Connected || st.Host == nil || st.Host.Name != "test-desktop" || len(st.Tabs) != 1 {
		t.Fatalf("unexpected status: %+v", st)
	}

	done := make(chan json.RawMessage, 1)
	go func() {
		res, err := hub.Call(context.Background(), Owner{}, "snapshot", "t1", map[string]any{"x": 1}, 0)
		if err != nil {
			t.Errorf("call: %v", err)
		}
		done <- res
	}()
	req := host.next()
	if req.Op != "snapshot" || req.TabID != "t1" || string(req.Args) != `{"x":1}` {
		t.Fatalf("unexpected request: %+v", req)
	}
	host.send(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"snapshot": "- link \"More\" [ref=e1]"}})
	select {
	case res := <-done:
		if !strings.Contains(string(res), "ref=e1") {
			t.Fatalf("unexpected result %s", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("call did not return")
	}

	// A pushed tab list is cached and broadcast.
	host.send(map[string]any{"type": "tabs", "tabs": []protocol.BrowserTab{
		{TabID: "t1", URL: "https://example.com/", Title: "Example", CreatedAt: "2026-12-10T00:00:00Z"},
		{TabID: "t2", ThreadID: "th-1", URL: "about:blank", CreatedAt: "2026-12-10T00:00:01Z"},
	}})
	waitFor(t, func() bool { return len(hub.CachedTabs(Owner{})) == 2 })
	waitFor(t, func() bool {
		evs := bc.snapshot()
		last := evs[len(evs)-1]
		return last.Type == "browser.tabs" && last.Status == "online" && len(last.Tabs) == 2
	})

	// Disconnect: in-flight calls fail, cache clears, offline event fires.
	_ = host.conn.Close()
	waitFor(t, func() bool { return !hub.Connected(Owner{}) })
	if len(hub.CachedTabs(Owner{})) != 0 {
		t.Fatal("expected tab cache cleared on disconnect")
	}
	evs := bc.snapshot()
	if last := evs[len(evs)-1]; last.Type != "browser.tabs" || last.Status != "offline" {
		t.Fatalf("expected offline event, got %+v", last)
	}
}

func TestHostErrorAndTimeout(t *testing.T) {
	hub := NewHub(nil, Options{})
	srv := newTestServer(t, hub)
	host := dialHost(t, srv, nil)
	waitFor(t, func() bool { return hub.Connected(Owner{}) })

	host.serve(func(req hostRequest) map[string]any {
		switch req.Op {
		case "click":
			return map[string]any{"ok": false, "error": map[string]any{"code": "ref_not_found", "message": "unknown ref e9; run snapshot"}}
		case "slow":
			time.Sleep(400 * time.Millisecond)
			return map[string]any{"ok": true}
		}
		return map[string]any{"ok": true, "result": "ok"}
	})

	_, err := hub.Call(context.Background(), Owner{}, "click", "t1", map[string]any{"ref": "e9"}, 0)
	var hostErr *HostError
	if !errors.As(err, &hostErr) || hostErr.Code != "ref_not_found" {
		t.Fatalf("expected ref_not_found host error, got %v", err)
	}

	_, err = hub.Call(context.Background(), Owner{}, "slow", "t1", nil, 100*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout, got %v", err)
	}

	// The late answer to the timed-out request is dropped; the connection keeps working.
	res, err := hub.Call(context.Background(), Owner{}, "read", "t1", nil, 0)
	if err != nil || string(res) != `"ok"` {
		t.Fatalf("expected ok after timeout, got %s %v", res, err)
	}
}

func TestDisconnectFailsInFlightCall(t *testing.T) {
	hub := NewHub(nil, Options{})
	srv := newTestServer(t, hub)
	host := dialHost(t, srv, nil)
	waitFor(t, func() bool { return hub.Connected(Owner{}) })

	errCh := make(chan error, 1)
	go func() {
		_, err := hub.Call(context.Background(), Owner{}, "wait", "t1", nil, 10*time.Second)
		errCh <- err
	}()
	_ = host.next()
	_ = host.conn.Close()
	select {
	case err := <-errCh:
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight call was not failed on disconnect")
	}
}

func TestLatestHostWins(t *testing.T) {
	hub := NewHub(nil, Options{})
	srv := newTestServer(t, hub)

	first := dialHost(t, srv, nil)
	waitFor(t, func() bool { return hub.Connected(Owner{}) })
	second := dialHost(t, srv, []protocol.BrowserTab{{TabID: "from-second"}})

	// The first host is closed with CloseReplaced.
	_ = first.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err := first.conn.ReadMessage()
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != CloseReplaced {
		t.Fatalf("expected close %d for replaced host, got %v", CloseReplaced, err)
	}

	second.serve(func(req hostRequest) map[string]any {
		return map[string]any{"ok": true, "result": "second"}
	})
	res, err := hub.Call(context.Background(), Owner{}, "tabs", "", nil, 0)
	if err != nil || string(res) != `"second"` {
		t.Fatalf("expected the second host to answer, got %s %v", res, err)
	}
	if tabs := hub.CachedTabs(Owner{}); len(tabs) != 1 || tabs[0].TabID != "from-second" {
		t.Fatalf("expected second host's tabs, got %+v", tabs)
	}

	// The replaced host's disconnect must not clear the current host.
	time.Sleep(50 * time.Millisecond)
	if !hub.Connected(Owner{}) {
		t.Fatal("current host dropped when the replaced one disconnected")
	}
}

func TestHostSocketRequiresLoopbackAndNoOrigin(t *testing.T) {
	hub := NewHub(nil, Options{})

	req := httptest.NewRequest(http.MethodGet, "/ws/browser-host", nil)
	req.RemoteAddr = "10.1.2.3:5555"
	rec := httptest.NewRecorder()
	hub.HandleHostWS(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for remote peer, got %d", rec.Code)
	}

	spoofed := httptest.NewRequest(http.MethodGet, "/ws/browser-host", nil)
	spoofed.RemoteAddr = "127.0.0.1:5555"
	spoofed.Header.Set("X-Forwarded-For", "10.1.2.3")
	if IsLoopbackRequest(spoofed) {
		t.Fatal("proxied request must not count as loopback")
	}
	for _, addr := range []string{"127.0.0.1:1", "[::1]:2"} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = addr
		if !IsLoopbackRequest(r) {
			t.Fatalf("%s should be loopback", addr)
		}
	}

	// A web page (which always sends Origin) cannot pose as the host.
	srv := newTestServer(t, hub)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/browser-host"
	_, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": []string{"http://evil.example"}})
	if err == nil {
		t.Fatal("expected upgrade with Origin to be refused")
	}
	if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", resp.StatusCode)
	}

	allow := true
	remoteOK := NewHub(nil, Options{AllowRemote: &allow})
	if !remoteOK.allowRemote {
		t.Fatal("AllowRemote option ignored")
	}
}

func TestHelloRequired(t *testing.T) {
	hub := NewHub(nil, Options{})
	srv := newTestServer(t, hub)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/browser-host"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.WriteJSON(map[string]any{"type": "tabs"})
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected the connection to close without a hello")
	}
	if hub.Connected(Owner{}) {
		t.Fatal("host registered without hello")
	}
}
