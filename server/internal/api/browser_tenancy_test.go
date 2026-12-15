package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-135 regression tests: /api/browser/* reaches only the caller's own desktop browser.

// fakeBrowserHost is a desktop app on /ws/browser-host that records the ops it was asked to run.
type fakeBrowserHost struct {
	t    *testing.T
	conn *websocket.Conn
	name string

	mu  sync.Mutex
	ops []string

	closed chan int // the server's close code (-1: dropped without one), once the host is closed
}

// dialBrowserHost connects a fake desktop browser host with the given Authorization header
// (empty: none). ok=false with the HTTP status when the upgrade is refused.
func dialBrowserHost(t *testing.T, ts *httptest.Server, authorization, name string, tabs []protocol.BrowserTab) (*fakeBrowserHost, int) {
	t.Helper()
	hdr := http.Header{}
	if authorization != "" {
		hdr.Set("Authorization", authorization)
	}
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/browser-host"
	conn, res, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial(url, hdr)
	if err != nil {
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		return nil, status
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.WriteJSON(map[string]any{"type": "hello", "name": name, "tabs": tabs}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("%s: expected welcome, got %v (%v)", name, welcome, err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	h := &fakeBrowserHost{t: t, conn: conn, name: name, closed: make(chan int, 1)}
	go h.serve(tabs)
	return h, http.StatusSwitchingProtocols
}

func (h *fakeBrowserHost) serve(tabs []protocol.BrowserTab) {
	for {
		var req struct {
			ID    string `json:"id"`
			Op    string `json:"op"`
			TabID string `json:"tabId"`
		}
		if err := h.conn.ReadJSON(&req); err != nil {
			code := -1
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				code = ce.Code
			}
			h.closed <- code
			return
		}
		h.mu.Lock()
		h.ops = append(h.ops, req.Op+":"+req.TabID)
		h.mu.Unlock()
		resp := map[string]any{"id": req.ID, "ok": true}
		switch req.Op {
		case "tabs":
			resp["result"] = tabs
		case "open":
			resp["result"] = protocol.BrowserTab{TabID: h.name + "-new", URL: "https://example.com/"}
		default:
			resp["result"] = map[string]any{"host": h.name, "op": req.Op}
		}
		_ = h.conn.WriteJSON(resp)
	}
}

// closeCode waits for the server to close the host and returns its close code.
func (h *fakeBrowserHost) closeCode() int {
	h.t.Helper()
	select {
	case code := <-h.closed:
		return code
	case <-time.After(5 * time.Second):
		h.t.Fatalf("%s: host still connected after 5s", h.name)
		return 0
	}
}

func (h *fakeBrowserHost) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.ops...)
}

// TestBrowserRoutesAreScopedToTheCallersOwnHost: two people in one team and one in another
// workspace. Olive and Bruno (another workspace) each connect a desktop browser. Every
// /api/browser route answers each caller from their own host only; Max (Olive's teammate, no
// desktop) and API keys see "no desktop app", never Olive's tabs, and none of their calls
// reach her host.
func TestBrowserRoutesAreScopedToTheCallersOwnHost(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	hub := browserhost.NewHub(f.hub, browserhost.Options{})
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	srv := NewServer(Dependencies{Config: cfg, DB: f.store, Auth: f.authSvc, KV: kv.NewMemory(), RealtimeHub: f.hub, BrowserHost: hub})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	// Bruno signs up on his own: a personal workspace, nobody else in it.
	bruno, brunoWS, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "bruno-" + randomHex(4) + "@example.com", Name: "bruno", EmailVerified: true, Provider: "email", ProviderUserID: "bruno-" + randomHex(4),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = f.store.Pool().Exec(c, `DELETE FROM api_keys WHERE workspace_id = ANY($1)`, []string{brunoWS.ID, f.team.ID})
		_, _ = f.store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, brunoWS.ID)
		_, _ = f.store.Pool().Exec(c, `DELETE FROM users WHERE id = $1`, bruno.ID)
	})
	brunoSess, _, _, err := f.authSvc.CreateSessionWithKind(ctx, brunoWS.ID, bruno.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}

	oliveTabs := []protocol.BrowserTab{{TabID: "olive-tab", ThreadID: f.thread.ID, URL: "https://mail.example/olive-inbox", Title: "Olive's inbox", CreatedAt: "2026-12-15T00:00:00Z"}}
	brunoTabs := []protocol.BrowserTab{{TabID: "bruno-tab", URL: "https://bank.example/bruno", Title: "Bruno's bank", CreatedAt: "2026-12-15T00:00:01Z"}}

	// Max watches the workspace: Olive's tab events must not reach him.
	maxEvents := f.events(f.memberSess)
	oliveEvents := f.events(f.ownerSess)

	olive, _ := dialBrowserHost(t, ts, "Bearer "+f.ownerSess, "olive", oliveTabs)
	brunoHost, _ := dialBrowserHost(t, ts, "Bearer "+brunoSess, "bruno", brunoTabs)
	if olive == nil || brunoHost == nil {
		t.Fatal("hosts with a signed-in session must connect")
	}

	// Olive's own clients hear about her tabs; Max hears nothing before his barrier.
	if ev := readFrame(t, oliveEvents); ev["type"] != "browser.tabs" || !strings.Contains(mustJSON(ev), "olive-tab") {
		t.Fatalf("olive should get her own browser.tabs event, got %v", ev)
	}
	f.barrier(maxEvents, "after-olive-host")

	call := func(token, method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}

	// Each owner sees only their own host and tabs.
	if code, body := call(f.ownerSess, http.MethodGet, "/api/browser/status", ""); code != http.StatusOK ||
		!strings.Contains(body, `"connected":true`) || !strings.Contains(body, "olive-tab") || strings.Contains(body, "bruno") {
		t.Fatalf("olive status: %d %s", code, body)
	}
	if code, body := call(brunoSess, http.MethodGet, "/api/browser/tabs", ""); code != http.StatusOK ||
		!strings.Contains(body, "bruno-tab") || strings.Contains(body, "olive") {
		t.Fatalf("bruno tabs: %d %s", code, body)
	}
	if code, body := call(f.ownerSess, http.MethodPost, "/api/browser/tabs/olive-tab/exec", `{"command":"read"}`); code != http.StatusOK || !strings.Contains(body, `"host":"olive"`) {
		t.Fatalf("olive exec on her own tab: %d %s", code, body)
	}

	// Max (same team, no desktop app): no host, no tabs, nothing reaches Olive's browser.
	if code, body := call(f.memberSess, http.MethodGet, "/api/browser/status", ""); code != http.StatusOK ||
		!strings.Contains(body, `"connected":false`) || strings.Contains(body, "olive") {
		t.Fatalf("max status must not show olive's browser: %d %s", code, body)
	}
	before := len(olive.seen())
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/browser/tabs", ""},
		{http.MethodGet, "/api/browser/tabs?threadId=" + f.thread.ID, ""},
		{http.MethodPost, "/api/browser/tabs", `{"url":"https://evil.example"}`},
		{http.MethodPost, "/api/browser/tabs/olive-tab/exec", `{"command":"eval","args":{"script":"document.cookie"}}`},
		{http.MethodPost, "/api/browser/tabs/olive-tab/exec", `{"command":"screenshot"}`},
		{http.MethodDelete, "/api/browser/tabs/olive-tab", ""},
	} {
		code, body := call(f.memberSess, tc.method, tc.path, tc.body)
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "browser_host_unavailable") {
			t.Fatalf("max %s %s: want 503 browser_host_unavailable, got %d %s", tc.method, tc.path, code, body)
		}
	}
	// Bruno (another workspace) drives his own browser, never Olive's.
	if code, body := call(brunoSess, http.MethodPost, "/api/browser/tabs/olive-tab/exec", `{"command":"read"}`); code != http.StatusOK || !strings.Contains(body, `"host":"bruno"`) {
		t.Fatalf("bruno's exec must go to his own host: %d %s", code, body)
	}
	if got := olive.seen()[before:]; len(got) != 0 {
		t.Fatalf("other people's calls reached olive's browser: %v", got)
	}

	// A tab can only be tagged with a thread the caller may see.
	if code, _ := call(brunoSess, http.MethodPost, "/api/browser/tabs", `{"threadId":"`+f.thread.ID+`","url":"https://example.com"}`); code != http.StatusNotFound {
		t.Fatalf("bruno tagging a tab with olive's team thread: want 404, got %d", code)
	}

	// A user API key of Max never registers a browser host and never reaches Olive's.
	maxKey, err := f.authSvc.CreateAPIKey(ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.team.ID, UserID: f.member.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "max key", Kind: "user", Scopes: []auth.Scope{auth.ScopeThreads, auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	if h, status := dialBrowserHost(t, ts, "Bearer "+maxKey.Secret, "max-key", nil); h != nil || status != http.StatusForbidden {
		t.Fatalf("an API key must not register a browser host: status %d", status)
	}
	if code, body := call(maxKey.Secret, http.MethodGet, "/api/browser/tabs", ""); code != http.StatusServiceUnavailable || strings.Contains(body, "olive") {
		t.Fatalf("max's key must not list olive's tabs: %d %s", code, body)
	}

	// No credential at all: refused before the upgrade.
	if h, status := dialBrowserHost(t, ts, "", "anon", nil); h != nil || status != http.StatusUnauthorized {
		t.Fatalf("anonymous host: want 401, got %d", status)
	}

	// Max's events socket never carried Olive's tabs.
	f.barrier(maxEvents, "end")
}

// TestBrowserHostReplacedOnlyByItsOwner: a second host of the same person replaces the first;
// another person's host connecting does not.
func TestBrowserHostReplacedOnlyByItsOwner(t *testing.T) {
	f := newWSFixture(t)
	hub := browserhost.NewHub(nil, browserhost.Options{})
	srv := NewServer(Dependencies{Config: func() config.Config { c := config.Load(); c.AuthMode = "jwt"; return c }(), DB: f.store, Auth: f.authSvc, KV: kv.NewMemory(), BrowserHost: hub})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	olive1, _ := dialBrowserHost(t, ts, "Bearer "+f.ownerSess, "olive-1", nil)
	maxHost, _ := dialBrowserHost(t, ts, "Bearer "+f.memberSess, "max", nil)
	if olive1 == nil || maxHost == nil {
		t.Fatal("hosts must connect")
	}
	time.Sleep(50 * time.Millisecond)
	ownerOf := func(p auth.Principal) browserhost.Owner {
		o, ok := srv.browserOwner(p)
		if !ok {
			t.Fatalf("no browser owner for %+v", p)
		}
		return o
	}
	oliveOwner := ownerOf(auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.team.ID, UserID: f.owner.ID})
	maxOwner := ownerOf(auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.team.ID, UserID: f.member.ID})
	if !hub.Connected(oliveOwner) || !hub.Connected(maxOwner) {
		t.Fatal("max's host must not replace olive's")
	}

	olive2, _ := dialBrowserHost(t, ts, "Bearer "+f.ownerSess, "olive-2", nil)
	if olive2 == nil {
		t.Fatal("second olive host must connect")
	}
	if code := olive1.closeCode(); code != browserhost.CloseReplaced {
		t.Fatalf("olive's first host should be replaced (close %d), got %d", browserhost.CloseReplaced, code)
	}
	if st := hub.Status(oliveOwner); st.Host == nil || st.Host.Name != "olive-2" {
		t.Fatalf("olive's current host should be olive-2, got %+v", st.Host)
	}
	if st := hub.Status(maxOwner); st.Host == nil || st.Host.Name != "max" {
		t.Fatalf("max's host must survive olive's replacement, got %+v", st.Host)
	}
}

// TestBrowserHostClosedWhenSessionEnds: signing out disconnects the desktop browser host
// within the recheck interval (TON-124's re-check, applied to the host socket).
func TestBrowserHostClosedWhenSessionEnds(t *testing.T) {
	f := newWSFixture(t)
	hub := browserhost.NewHub(nil, browserhost.Options{RecheckInterval: 100 * time.Millisecond})
	srv := NewServer(Dependencies{Config: func() config.Config { c := config.Load(); c.AuthMode = "jwt"; return c }(), DB: f.store, Auth: f.authSvc, KV: kv.NewMemory(), BrowserHost: hub})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	host, _ := dialBrowserHost(t, ts, "Bearer "+f.erinSess, "erin", nil)
	if host == nil {
		t.Fatal("erin's host must connect")
	}
	if err := f.authSvc.RevokeSessionToken(context.Background(), f.erinSess); err != nil {
		t.Fatal(err)
	}
	if code := host.closeCode(); code != browserhost.CloseAccessRevoked {
		t.Fatalf("close code %d, want %d", code, browserhost.CloseAccessRevoked)
	}
}

// TestBrowserOwnerLocalMode: in local mode the server owner's desktop serves them from any of
// their workspaces; another local-mode user is keyed by workspace.
func TestBrowserOwnerLocalMode(t *testing.T) {
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}})
	a, ok := srv.browserOwner(auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: "ws-a", UserID: db.DefaultUserID})
	b, ok2 := srv.browserOwner(auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: "ws-b", UserID: db.DefaultUserID})
	if !ok || !ok2 || a != b {
		t.Fatalf("local owner must have one browser across workspaces: %+v %+v", a, b)
	}
	anon, ok := srv.browserOwner(auth.Principal{Kind: auth.PrincipalAnonymous})
	if !ok || anon != a {
		t.Fatalf("local-mode tokenless callers are the local owner: %+v", anon)
	}
	other, ok := srv.browserOwner(auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws-a", UserID: "u-other"})
	if !ok || other == a || other.WorkspaceID != "ws-a" {
		t.Fatalf("another user's browser is their own: %+v", other)
	}

	jwt := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt"}})
	if _, ok := jwt.browserOwner(auth.Principal{Kind: auth.PrincipalUser, UserID: "u1"}); ok {
		t.Fatal("jwt: a principal without a workspace has no browser")
	}
	if _, ok := jwt.browserOwner(auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws"}); ok {
		t.Fatal("jwt: a principal without a user (service key) has no browser")
	}
}
