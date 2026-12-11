package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestBrowserEndpointsWithoutHostReturn503(t *testing.T) {
	srv := NewServer(Dependencies{BrowserHost: browserhost.NewHub(nil, browserhost.Options{})})
	router := srv.Router()

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/browser/tabs", ""},
		{http.MethodPost, "/api/browser/tabs", `{"url":"https://example.com"}`},
		{http.MethodPost, "/api/browser/tabs/t1/exec", `{"command":"snapshot"}`},
		{http.MethodDelete, "/api/browser/tabs/t1", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s: expected 503, got %d", tc.method, tc.path, rec.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["code"] != "browser_host_unavailable" || !strings.Contains(body["error"].(string), "desktop app") {
			t.Fatalf("unexpected body %v", body)
		}
	}

	// Status is always 200.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/browser/status", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connected":false`) {
		t.Fatalf("unexpected status response %d %s", rec.Code, rec.Body.String())
	}

	// No hub at all behaves the same.
	bare := NewServer(Dependencies{}).Router()
	rec = httptest.NewRecorder()
	bare.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/browser/tabs", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without hub, got %d", rec.Code)
	}
}

func TestBrowserEndpointsThroughFakeHost(t *testing.T) {
	hub := browserhost.NewHub(nil, browserhost.Options{})
	srv := NewServer(Dependencies{BrowserHost: hub})
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/browser-host", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(map[string]any{"type": "hello", "name": "fake"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := conn.ReadJSON(&welcome); err != nil {
		t.Fatal(err)
	}

	type req struct {
		ID    string          `json:"id"`
		Op    string          `json:"op"`
		TabID string          `json:"tabId"`
		Args  json.RawMessage `json:"args"`
	}
	seen := make(chan req, 16)
	go func() {
		for {
			var r req
			if err := conn.ReadJSON(&r); err != nil {
				return
			}
			seen <- r
			resp := map[string]any{"id": r.ID, "ok": true}
			switch r.Op {
			case "tabs":
				resp["result"] = []protocol.BrowserTab{
					{TabID: "b", ThreadID: "th-2", URL: "https://b.test/", CreatedAt: "2026-12-10T00:00:02Z"},
					{TabID: "a", ThreadID: "th-1", URL: "https://a.test/", CreatedAt: "2026-12-10T00:00:01Z"},
				}
			case "open":
				resp["result"] = protocol.BrowserTab{TabID: "new", URL: "https://example.com/"}
			case "click":
				resp = map[string]any{"id": r.ID, "ok": false, "error": map[string]any{"code": "tab_not_found", "message": "no tab zzz"}}
			case "screenshot":
				resp["result"] = map[string]any{"format": "png", "data": "iVBORw0KGgo="}
			default:
				resp["result"] = map[string]any{"op": r.Op}
			}
			_ = conn.WriteJSON(resp)
		}
	}()

	do := func(method, path, body string) *http.Response {
		t.Helper()
		r, _ := http.NewRequest(method, ts.URL+path, bytes.NewBufferString(body))
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	decode := func(resp *http.Response, v any) {
		t.Helper()
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatal(err)
		}
	}

	var tabs []protocol.BrowserTab
	resp := do(http.MethodGet, "/api/browser/tabs", "")
	decode(resp, &tabs)
	if len(tabs) != 2 || tabs[0].TabID != "a" {
		t.Fatalf("expected tabs sorted by createdAt, got %+v", tabs)
	}
	resp = do(http.MethodGet, "/api/browser/tabs?threadId=th-2", "")
	decode(resp, &tabs)
	if len(tabs) != 1 || tabs[0].TabID != "b" {
		t.Fatalf("expected thread filter, got %+v", tabs)
	}
	<-seen
	<-seen

	resp = do(http.MethodPost, "/api/browser/tabs", `{"threadId":"th-1","url":"https://example.com"}`)
	var opened protocol.BrowserTab
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("open: expected 201, got %d", resp.StatusCode)
	}
	decode(resp, &opened)
	if r := <-seen; r.Op != "open" || !strings.Contains(string(r.Args), `"threadId":"th-1"`) {
		t.Fatalf("unexpected open request %+v", r)
	}

	resp = do(http.MethodPost, "/api/browser/tabs/new/exec", `{"command":"screenshot","args":{"fullPage":false}}`)
	var shot map[string]any
	decode(resp, &shot)
	if shot["format"] != "png" || shot["data"] == "" {
		t.Fatalf("unexpected screenshot %v", shot)
	}
	if r := <-seen; r.Op != "screenshot" || r.TabID != "new" {
		t.Fatalf("unexpected exec request %+v", r)
	}

	resp = do(http.MethodPost, "/api/browser/tabs/zzz/exec", `{"command":"click","args":{"ref":"e1"}}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for tab_not_found, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	<-seen

	resp = do(http.MethodPost, "/api/browser/tabs/new/exec", `{"command":"rm -rf"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown command, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = do(http.MethodDelete, "/api/browser/tabs/new", "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on close, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	if r := <-seen; r.Op != "close" || r.TabID != "new" {
		t.Fatalf("unexpected close request %+v", r)
	}
}

func TestBrowserExecTimeout(t *testing.T) {
	if d := browserExecTimeout("snapshot", nil, 0); d != 0 {
		t.Fatalf("expected default timeout, got %v", d)
	}
	if d := browserExecTimeout("wait", json.RawMessage(`{"timeoutMs":90000}`), 0); d != 95*time.Second {
		t.Fatalf("expected wait to extend to 95s, got %v", d)
	}
	if d := browserExecTimeout("wait", json.RawMessage(`{"timeoutMs":1000}`), 0); d != browserhost.DefaultTimeout {
		t.Fatalf("short waits keep the default, got %v", d)
	}
	if d := browserExecTimeout("eval", nil, 120000); d != 125*time.Second {
		t.Fatalf("explicit timeoutMs honoured, got %v", d)
	}
}
