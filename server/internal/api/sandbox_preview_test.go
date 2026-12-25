package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

func assertMandatoryPreviewHeaders(t *testing.T, what string, h http.Header) {
	t.Helper()
	csp := h.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "allow-scripts") {
		t.Errorf("%s: missing PreviewSandboxCSP: %q", what, csp)
	}
	if strings.Contains(csp, "allow-same-origin") {
		t.Errorf("%s: CSP MUST NOT include allow-same-origin: %q", what, csp)
	}
	if strings.Contains(csp, "allow-top-navigation") {
		t.Errorf("%s: CSP MUST NOT include allow-top-navigation: %q", what, csp)
	}
	if got := h.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("%s: Cache-Control = %q, want no-store", what, got)
	}
	if got := h.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("%s: Referrer-Policy = %q, want no-referrer", what, got)
	}
	if got := h.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
		t.Errorf("%s: X-Robots-Tag = %q, want noindex", what, got)
	}
	for _, forbidden := range []string{
		"Set-Cookie", "Set-Cookie2", "Link", "Refresh",
		"Clear-Site-Data", "Access-Control-Allow-Credentials",
		"Service-Worker-Allowed", "E2b-Traffic-Access-Token",
	} {
		if vals := h.Values(forbidden); len(vals) > 0 {
			t.Errorf("%s: forbidden outbound header %s leaked: %v", what, forbidden, vals)
		}
	}
}

func TestSandboxPreviewPolicyValidators(t *testing.T) {
	// Forbidden reserved ports MUST be hard-denied with generic message (L-1).
	for _, port := range []int{-1, 0, 22, 25, 53, 443, 1023, 5900, 6080, 18443, 18618, 18873, sandbox.EnvdPort, 65536} {
		err := ValidatePreviewPort(port)
		if err == nil {
			t.Errorf("ValidatePreviewPort(%d) = nil, want error", port)
			continue
		}
		lower := strings.ToLower(err.Error())
		for _, leaked := range []string{"envd", "vnc", "ssh", "websockify", "relay"} {
			if strings.Contains(lower, leaked) {
				t.Errorf("ValidatePreviewPort(%d) error leaks internal term %q: %q", port, leaked, err.Error())
			}
		}
	}
	for _, port := range []int{80, 1024, 3000, 4173, 5173, 8000, 8080, 8787, 65535} {
		if err := ValidatePreviewPort(port); err != nil {
			t.Errorf("ValidatePreviewPort(%d) = %v, want nil", port, err)
		}
	}

	// HTML file path sanitization.
	for _, bad := range []string{"", "../secret.html", "a/../../etc/passwd.html", "dir\\index.html", "bad\x00.html", "script.js", ".env", "notes.txt"} {
		if _, err := ValidatePreviewFilePath(bad); err == nil {
			t.Errorf("ValidatePreviewFilePath(%q) = nil, want error", bad)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"index.html", "index.html"},
		{"./dist/index.html", "dist/index.html"},
		{"/reports/chart.htm", "reports/chart.htm"},
	} {
		got, err := ValidatePreviewFilePath(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ValidatePreviewFilePath(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	// Token entropy & character set.
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		tok, err := GeneratePreviewToken()
		if err != nil {
			t.Fatal(err)
		}
		if len(tok) != PreviewTokenLength || !ValidatePreviewToken(tok) {
			t.Fatalf("unexpected token %q (len %d)", tok, len(tok))
		}
		if seen[tok] {
			t.Fatalf("duplicate token %q", tok)
		}
		seen[tok] = true
	}

	// M-2: Strict redirect validation (open redirects & non-HTTP schemes MUST be rejected).
	tok := "AbCdEfGhIjKlMnOpQrStUvWxYz012345"
	if got, ok := validateAndRewritePreviewRedirect("/dashboard?x=1", tok, "8787-sbx.e2b.app", 8787); !ok || got != "/sandbox-preview/"+tok+"/dashboard?x=1" {
		t.Errorf("root-relative redirect = (%q, %v)", got, ok)
	}
	if got, ok := validateAndRewritePreviewRedirect("http://127.0.0.1:8787/app", tok, "8787-sbx.e2b.app", 8787); !ok || got != "/sandbox-preview/"+tok+"/app" {
		t.Errorf("localhost redirect = (%q, %v)", got, ok)
	}
	if got, ok := validateAndRewritePreviewRedirect("https://8787-sbx.e2b.app/ok?a=1", tok, "8787-sbx.e2b.app", 8787); !ok || got != "/sandbox-preview/"+tok+"/ok?a=1" {
		t.Errorf("upstream host redirect = (%q, %v)", got, ok)
	}
	for _, evil := range []string{
		"//evil.example/steal",
		"https://evil.example/phish",
		"http://evil.example/",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"blob:https://ton618.example/123",
		"file:///etc/passwd",
		"/../../api/auth/me",
		"\\\\evil.example\\share",
	} {
		if got, ok := validateAndRewritePreviewRedirect(evil, tok, "8787-sbx.e2b.app", 8787); ok {
			t.Errorf("validateAndRewritePreviewRedirect(%q) allowed as %q, want blocked", evil, got)
		}
	}
}

func TestSandboxPreviewSecurityAndLifecycleEndToEnd(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs

	var (
		receivedCookie atomic.Bool
		receivedAuth   atomic.Bool
		receivedCSRF   atomic.Bool
		receivedAPIKey atomic.Bool
	)
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_preview_test",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
			if r.Header.Get("Cookie") != "" {
				receivedCookie.Store(true)
			}
			if r.Header.Get("Authorization") != "" {
				receivedAuth.Store(true)
			}
			if r.Header.Get("X-Ton618-CSRF") != "" {
				receivedCSRF.Store(true)
			}
			if r.Header.Get("X-Api-Key") != "" {
				receivedAPIKey.Store(true)
			}
			if port != 8787 {
				http.Error(w, "unexpected port", http.StatusBadGateway)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/ws") {
				conn, err := wsUpgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				for {
					mt, msg, err := conn.ReadMessage()
					if err != nil {
						return
					}
					if err := conn.WriteMessage(mt, append([]byte("echo:"), msg...)); err != nil {
						return
					}
				}
			}
			switch r.URL.Path {
			case "/redirect":
				w.Header().Set("Location", "/inside")
				w.WriteHeader(http.StatusFound)
				return
			case "/redirect-proto-rel":
				w.Header().Set("Location", "//evil.example/steal")
				w.WriteHeader(http.StatusFound)
				return
			case "/redirect-external":
				w.Header().Set("Location", "https://evil.example/phish")
				w.WriteHeader(http.StatusFound)
				return
			case "/redirect-js":
				w.Header().Set("Location", "javascript:alert(1)")
				w.WriteHeader(http.StatusFound)
				return
			case "/redirect-data":
				w.Header().Set("Location", "data:text/html,<script>alert(1)</script>")
				w.WriteHeader(http.StatusFound)
				return
			}
			// Hostile sandbox server emits duplicate Set-Cookie, Set-Cookie2, Link, Refresh,
			// Clear-Site-Data, Access-Control-Allow-Credentials, Service-Worker-Allowed, and E2B token (M-3).
			w.Header().Add("Set-Cookie", "ton618_session=pwned1; Path=/")
			w.Header().Add("Set-Cookie", "ton618_ls=pwned2; Path=/")
			w.Header().Add("Set-Cookie2", "legacy=pwned3; Version=1")
			w.Header().Add("Link", `</api/auth/me>; rel=preload; as=fetch`)
			w.Header().Set("Refresh", "0; url=https://evil.example/")
			w.Header().Set("Clear-Site-Data", `"cookies", "storage"`)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Origin", "https://evil.example")
			w.Header().Set("Content-Security-Policy", "default-src * 'unsafe-inline'")
			w.Header().Set("Service-Worker-Allowed", "/")
			w.Header().Set("E2b-Traffic-Access-Token", sb.TrafficAccessToken)
			w.Header().Set("ETag", `"v1-safe"`)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, "<!doctype html><h1>Corner Court %s</h1>", r.URL.Path)
		},
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_prev_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey: "e2b_preview_test", APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL,
		Template: "ton618-agent", Desktop: "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-preview", Provider: "e2b", Enabled: true, Source: "db",
		Config: json.RawMessage(`{}`), APIKey: "e2b_preview_test",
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
		Store: f.store, Config: cfg, Scope: "preview-test",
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

	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("set cloud thread: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusOK {
		t.Fatalf("initial wake: %d %s", rec.Code, rec.Body)
	}
	sbx, err := f.store.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetLiveThreadSandbox: %v", err)
	}

	createdKey, err := f.authn.CreateAPIKey(ctx, auth.Principal{
		Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll},
	}, auth.CreateAPIKeyInput{Name: "preview-test-key", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	apiKeyPlain := createdKey.Secret

	turnTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, th.ID, "turn-1", "", "", time.Hour)
	if err != nil {
		t.Fatalf("IssueTurnTokenForUser: %v", err)
	}

	saved := func() bool {
		t.Helper()
		r, err := f.store.GetCloudSandbox(ctx, sbx.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r.SaveOutcome == db.CloudSaveSaved
	}

	// 1. AGENT-ONLY CREATION: non-turn callers rejected with 403 agent_only / 401.
	t.Run("non-turn callers cannot create previews", func(t *testing.T) {
		payload := map[string]any{"kind": "port", "port": 8787, "title": "Unauthorized"}
		for name, tok := range map[string]string{
			"owner_session": f.creatorTok, "editor_session": f.editorTok,
			"viewer_session": f.viewerTok, "admin_session": f.adminTok, "api_key": apiKeyPlain,
		} {
			rec := f.do(tok, f.teamWS.ID, http.MethodPost, "/api/previews", payload)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "agent_only") {
				t.Errorf("%s POST /api/previews = %d %s, want 403 agent_only", name, rec.Code, rec.Body)
			}
		}
		req := httptest.NewRequest(http.MethodPost, "/api/previews", strings.NewReader(`{"kind":"port","port":8787}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST /api/previews = %d, want 401", rec.Code)
		}
	})

	// 2. FORBIDDEN PORTS rejected with 400.
	t.Run("forbidden ports rejected", func(t *testing.T) {
		for _, port := range []int{22, 443, 5900, 6080, 18618, 18873, 18443, sandbox.EnvdPort, 0, 70000} {
			rec := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
				"kind": "port", "port": port, "title": "Bad port",
			})
			if rec.Code != http.StatusBadRequest {
				t.Errorf("port %d: status = %d %s, want 400", port, rec.Code, rec.Body)
			}
		}
	})

	// 3. AGENT TURN EXPOSES PORT 8787 (forged thread/workspace/sandbox fields ignored).
	rec := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
		"kind": "port", "port": 8787, "title": "Corner Court",
		"threadId": "forged-thread", "workspaceId": f.otherWS.ID, "sandboxId": "forged-sbx",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("agent POST /api/previews port 8787: %d %s", rec.Code, rec.Body)
	}
	var portPreview protocol.SandboxPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &portPreview); err != nil {
		t.Fatal(err)
	}
	if portPreview.ThreadID != th.ID || portPreview.WorkspaceID != f.teamWS.ID || portPreview.OwnerUserID != f.creator.ID {
		t.Fatalf("preview not pinned to turn thread/workspace/owner: %+v", portPreview)
	}
	// What follows is about a preview that a person opened to everybody with the link (TON-511).
	f.openToEverybody(portPreview.ID)

	// 4. H-2: Read-only side-thread turn token MUST NOT expose (port or HTML) or revoke previews!
	t.Run("H-2 side-thread turn token rejected on create and revoke", func(t *testing.T) {
		sideThread, err := f.store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: f.teamWS.ID, TargetID: th.TargetID, ParentThreadID: th.ID,
			CreatedByUserID: f.editor.ID, Visibility: "workspace", Title: "Side Q&A", Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatalf("create side thread: %v", err)
		}
		sideTurnTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.editor.ID, sideThread.ID, "side-turn-1", "", "", time.Hour)
		if err != nil {
			t.Fatalf("IssueTurnTokenForUser side: %v", err)
		}
		for kind, payload := range map[string]map[string]any{
			"port": {"kind": "port", "port": 8787, "title": "Side port escape"},
			"html": {"kind": "html", "filePath": "index.html", "html": "<h1>side</h1>", "title": "Side html escape"},
		} {
			r := f.do(sideTurnTok, f.teamWS.ID, http.MethodPost, "/api/previews", payload)
			if r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "side_thread_read_only") {
				t.Errorf("side-thread POST (%s) = %d %s, want 403 side_thread_read_only", kind, r.Code, r.Body)
			}
		}
		del := f.do(sideTurnTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+portPreview.ID, nil)
		if del.Code != http.StatusForbidden || !strings.Contains(del.Body.String(), "side_thread_read_only") {
			t.Errorf("side-thread DELETE = %d %s, want 403 side_thread_read_only", del.Code, del.Body)
		}
	})

	// 5. M-2 & M-3: Allowlisted response headers, stripping Set-Cookie/Set-Cookie2/Link/Refresh, open-redirect blocking.
	t.Run("M-2 M-3 response allowlist and open-redirect blocking", func(t *testing.T) {
		// The app behind a preview writes when somebody uses it, so what the last save found no longer counts (TON-451).
		if _, err := f.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET save_outcome = 'saved', save_use = use_count WHERE id = $1`, sbx.ID); err != nil || !saved() {
			t.Fatalf("saved: %v", err)
		}
		defer func() {
			if saved() {
				t.Error("the preview was used, and the old save still counts")
			}
		}()
		req := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil)
		req.Header.Set("Cookie", "ton618_session=secret; ton618_ls=ton_ls_secret")
		req.Header.Set("Authorization", "Bearer "+f.creatorTok)
		req.Header.Set("X-Ton618-CSRF", "csrf-secret")
		req.Header.Set("X-Api-Key", apiKeyPlain)
		req.Header.Set("E2b-Traffic-Access-Token", "spoofed-token")
		req.Header.Set("Origin", "http://localhost:5178")
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Corner Court /") {
			t.Fatalf("GET preview = %d %s", resp.Code, resp.Body)
		}
		if receivedCookie.Load() || receivedAuth.Load() || receivedCSRF.Load() || receivedAPIKey.Load() {
			t.Fatalf("sensitive inbound headers leaked upstream")
		}
		assertMandatoryPreviewHeaders(t, "awake 200", resp.Header())
		if got := resp.Header().Get("ETag"); got != `"v1-safe"` {
			t.Errorf("allowlisted ETag = %q, want %q", got, `"v1-safe"`)
		}

		// Local redirect stays scoped inside /sandbox-preview/<id>.
		rResp := httptest.NewRecorder()
		f.router.ServeHTTP(rResp, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/redirect", nil))
		if rResp.Code != http.StatusFound || rResp.Header().Get("Location") != "/sandbox-preview/"+portPreview.ID+"/inside" {
			t.Fatalf("local redirect = %d Location=%q", rResp.Code, rResp.Header().Get("Location"))
		}
		assertMandatoryPreviewHeaders(t, "local 302", rResp.Header())

		// Open redirects & dangerous schemes MUST be blocked with sandboxed 502 and NO Location header.
		for _, path := range []string{"/redirect-proto-rel", "/redirect-external", "/redirect-js", "/redirect-data"} {
			badResp := httptest.NewRecorder()
			badReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+path, nil)
			badReq.Header.Set("Accept", "text/html")
			f.router.ServeHTTP(badResp, badReq)
			if badResp.Code != http.StatusBadGateway {
				t.Errorf("%s status = %d, want 502", path, badResp.Code)
			}
			if loc := badResp.Header().Get("Location"); loc != "" {
				t.Errorf("%s leaked Location header %q", path, loc)
			}
			assertMandatoryPreviewHeaders(t, "blocked redirect "+path, badResp.Header())
		}
	})

	// 6. WEBSOCKET PROXY (link + restricted workspace/private with Origin: null — M-4).
	t.Run("M-4 websocket proxy works with Origin: null for link and restricted previews", func(t *testing.T) {
		httpSrv := httptest.NewServer(f.router)
		defer httpSrv.Close()
		wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

		// Link preview WS with Origin: null succeeds and strips Cookie.
		conn, _, err := websocket.DefaultDialer.Dial(wsBase+"/sandbox-preview/"+portPreview.ID+"/ws", http.Header{
			"Origin": []string{"null"}, "Cookie": []string{"ton618_session=ws-secret"},
		})
		if err != nil {
			t.Fatalf("link preview ws dial: %v", err)
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte("ping"))
		_, got, _ := conn.ReadMessage()
		_ = conn.Close()
		if string(got) != "echo:ping" || receivedCookie.Load() {
			t.Fatalf("link ws reply=%q cookieLeaked=%v", string(got), receivedCookie.Load())
		}

		// Create a workspace-restricted port preview and verify Origin: null works AFTER auth!
		wsRec := f.do(turnTok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{
			"kind": "port", "port": 8787, "title": "Workspace WS", "visibility": "workspace",
		})
		if wsRec.Code != http.StatusCreated {
			t.Fatalf("create workspace preview: %d %s", wsRec.Code, wsRec.Body)
		}
		var wsPrev protocol.SandboxPreview
		_ = json.Unmarshal(wsRec.Body.Bytes(), &wsPrev)

		// Anonymous WS on workspace preview -> 401 with PreviewSandboxCSP!
		_, anonRes, anonErr := websocket.DefaultDialer.Dial(wsBase+"/sandbox-preview/"+wsPrev.ID+"/ws", http.Header{"Origin": []string{"null"}})
		if anonErr == nil || anonRes == nil || anonRes.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous workspace WS should fail 401, got err=%v resp=%v", anonErr, anonRes)
		}
		assertMandatoryPreviewHeaders(t, "401 restricted WS", anonRes.Header)

		// Authorized member with Origin: null -> 101 Switching Protocols + echo!
		webTok, _, _, err := f.authn.CreateSessionWithKind(ctx, f.teamWS.ID, f.viewer.ID, "browser", "web")
		if err != nil {
			t.Fatal(err)
		}
		authConn, _, authErr := websocket.DefaultDialer.Dial(wsBase+"/sandbox-preview/"+wsPrev.ID+"/ws", http.Header{
			"Origin": []string{"null"},
			"Cookie": []string{auth.SessionCookie + "=" + webTok},
		})
		if authErr != nil {
			t.Fatalf("authorized workspace WS with Origin: null failed: %v", authErr)
		}
		_ = authConn.WriteMessage(websocket.TextMessage, []byte("hmr"))
		_, hmrGot, _ := authConn.ReadMessage()
		_ = authConn.Close()
		if string(hmrGot) != "echo:hmr" {
			t.Fatalf("workspace WS reply = %q, want echo:hmr", string(hmrGot))
		}

		// Authorized member with foreign third-party Origin -> 403 origin_rejected with PreviewSandboxCSP!
		_, evilRes, evilErr := websocket.DefaultDialer.Dial(wsBase+"/sandbox-preview/"+wsPrev.ID+"/ws", http.Header{
			"Origin": []string{"https://evil.example"},
			"Cookie": []string{auth.SessionCookie + "=" + webTok},
		})
		if evilErr == nil || evilRes == nil || evilRes.StatusCode != http.StatusForbidden {
			t.Fatalf("foreign origin WS should fail 403, got err=%v resp=%v", evilErr, evilRes)
		}
		assertMandatoryPreviewHeaders(t, "403 evil origin WS", evilRes.Header)

		// Anonymous HTTP on restricted preview -> 401 with mandatory PreviewSandboxCSP (M-1)!
		anonHTTP := httptest.NewRecorder()
		anonReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+wsPrev.ID+"/", nil)
		anonReq.Header.Set("Accept", "text/html")
		f.router.ServeHTTP(anonHTTP, anonReq)
		if anonHTTP.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous restricted HTTP = %d, want 401", anonHTTP.Code)
		}
		assertMandatoryPreviewHeaders(t, "401 restricted HTML", anonHTTP.Header())
	})

	// 7. STATIC HTML PREVIEW & PERSISTENCE AFTER SANDBOX SLEEPS.
	var htmlPreview protocol.SandboxPreview
	t.Run("agent exposes HTML snapshot via multipart upload", func(t *testing.T) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("kind", "html")
		_ = mw.WriteField("title", "Ocean Shallows")
		_ = mw.WriteField("filePath", "dist/index.html")
		fw, _ := mw.CreateFormFile("file", "index.html")
		_, _ = io.WriteString(fw, "<!doctype html><html><body><h1>Ocean Shallows</h1></body></html>")
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/previews", &body)
		req.Header.Set("Authorization", "Bearer "+turnTok)
		req.Header.Set(WorkspaceHeader, f.teamWS.ID)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, req)
		if resp.Code != http.StatusCreated {
			t.Fatalf("multipart POST /api/previews = %d %s", resp.Code, resp.Body)
		}
		_ = json.Unmarshal(resp.Body.Bytes(), &htmlPreview)
	})

	// Pause sandbox -> port preview enters ASLEEP state.
	if _, err := svc.Pause(ctx, sbx.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, "test_sleep"); err != nil {
		t.Fatalf("Pause sandbox: %v", err)
	}

	// Static HTML preview still works while sandbox sleeps.
	t.Run("static HTML preview still serves while sandbox sleeps", func(t *testing.T) {
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+htmlPreview.ID, nil))
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Ocean Shallows") {
			t.Fatalf("static HTML while asleep = %d %s", resp.Code, resp.Body)
		}
		assertMandatoryPreviewHeaders(t, "static HTML 200", resp.Header())
	})

	// 8. M-1 ASLEEP REDIRECT + OWNER-ONLY WAKE.
	t.Run("M-1 asleep redirects to /previews/<id> with sandbox CSP and wake is strictly owner-only", func(t *testing.T) {
		// Top-level HTML navigation to sleeping /sandbox-preview/<id> -> 302 to /previews/<id> WITH PreviewSandboxCSP!
		topReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID, nil)
		topReq.Header.Set("Accept", "text/html")
		topResp := httptest.NewRecorder()
		f.router.ServeHTTP(topResp, topReq)
		if topResp.Code != http.StatusFound || topResp.Header().Get("Location") != "/previews/"+portPreview.ID {
			t.Fatalf("asleep top-level = %d Location=%q, want 302 /previews/%s", topResp.Code, topResp.Header().Get("Location"), portPreview.ID)
		}
		assertMandatoryPreviewHeaders(t, "asleep 302 redirect", topResp.Header())

		// Iframe or subresource request while asleep -> 503 WITH PreviewSandboxCSP!
		iframeReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil)
		iframeReq.Header.Set("Accept", "text/html")
		iframeReq.Header.Set("Sec-Fetch-Dest", "iframe")
		iframeResp := httptest.NewRecorder()
		f.router.ServeHTTP(iframeResp, iframeReq)
		if iframeResp.Code != http.StatusServiceUnavailable {
			t.Fatalf("asleep iframe = %d, want 503", iframeResp.Code)
		}
		assertMandatoryPreviewHeaders(t, "asleep 503 iframe", iframeResp.Header())

		// Non-owner callers MUST NOT wake!
		for name, tc := range map[string]struct{ tok, ws string }{
			"viewer": {f.viewerTok, f.teamWS.ID}, "editor": {f.editorTok, f.teamWS.ID},
			"admin": {f.adminTok, f.teamWS.ID}, "outsider": {f.outsideTok, ""},
			"api_key": {apiKeyPlain, f.teamWS.ID}, "turn_token": {turnTok, f.teamWS.ID},
		} {
			r := f.do(tc.tok, tc.ws, http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", map[string]any{})
			if r.Code != http.StatusForbidden {
				t.Errorf("%s POST /wake = %d %s, want 403", name, r.Code, r.Body)
			}
		}
		// Anonymous POST /wake -> 401.
		anonWakeReq := httptest.NewRequest(http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", strings.NewReader("{}"))
		anonWakeReq.Header.Set("Content-Type", "application/json")
		anonWake := httptest.NewRecorder()
		f.router.ServeHTTP(anonWake, anonWakeReq)
		if anonWake.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST /wake = %d, want 401", anonWake.Code)
		}
		// Cookie session with Origin: null or wrong CSRF rejected with 403!
		webTok, _, _, err := f.authn.CreateSessionWithKind(ctx, f.teamWS.ID, f.creator.ID, "browser", "web")
		if err != nil {
			t.Fatal(err)
		}
		nullOriginReq := httptest.NewRequest(http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", strings.NewReader("{}"))
		nullOriginReq.Header.Set("Content-Type", "application/json")
		nullOriginReq.Header.Set("Origin", "null")
		nullOriginReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: webTok})
		nullOriginResp := httptest.NewRecorder()
		f.router.ServeHTTP(nullOriginResp, nullOriginReq)
		if nullOriginResp.Code != http.StatusForbidden {
			t.Errorf("Origin: null cookie POST /wake = %d, want 403", nullOriginResp.Code)
		}

		// Sandbox stayed paused (0 wakes, 0 minutes billed).
		after, err := f.store.GetCloudSandbox(ctx, sbx.ID)
		if err != nil || after.State != protocol.CloudSandboxPaused {
			t.Fatalf("sandbox mutated by non-owner wake attempts: state=%v err=%v", after.State, err)
		}
	})

	// 9. Owner wakes machine -> proxy resumes.
	t.Run("owner wakes sleeping preview and proxy resumes", func(t *testing.T) {
		wakeRec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", map[string]any{})
		if wakeRec.Code != http.StatusOK {
			t.Fatalf("owner POST /wake = %d %s", wakeRec.Code, wakeRec.Body)
		}
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil))
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Corner Court /") {
			t.Fatalf("preview after wake = %d %s", resp.Code, resp.Body)
		}
	})

	// 10. Revocation returns 404 WITH mandatory PreviewSandboxCSP (M-1) and GCs orphaned HTML blob (M-6).
	t.Run("revocation returns sandboxed 404 and GCs orphaned HTML blob", func(t *testing.T) {
		if r := f.do(f.viewerTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+portPreview.ID, nil); r.Code != http.StatusForbidden {
			t.Fatalf("viewer DELETE = %d, want 403", r.Code)
		}
		if r := f.do(f.creatorTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+portPreview.ID, nil); r.Code != http.StatusOK {
			t.Fatalf("owner DELETE = %d %s", r.Code, r.Body)
		}
		revResp := httptest.NewRecorder()
		revReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil)
		revReq.Header.Set("Accept", "text/html")
		f.router.ServeHTTP(revResp, revReq)
		if revResp.Code != http.StatusNotFound {
			t.Fatalf("revoked preview status = %d, want 404", revResp.Code)
		}
		assertMandatoryPreviewHeaders(t, "revoked 404 HTML", revResp.Header())

		// Bare /sandbox-preview/ also returns 404 WITH PreviewSandboxCSP!
		bareResp := httptest.NewRecorder()
		f.router.ServeHTTP(bareResp, httptest.NewRequest(http.MethodGet, "/sandbox-preview/", nil))
		if bareResp.Code != http.StatusNotFound {
			t.Fatalf("bare /sandbox-preview/ status = %d, want 404", bareResp.Code)
		}
		assertMandatoryPreviewHeaders(t, "bare 404", bareResp.Header())

		// Revoking HTML preview deletes its orphaned blob from blobstore!
		htmlRow, err := f.store.GetSandboxPreview(ctx, htmlPreview.ID)
		if err != nil || htmlRow.BlobKey == "" {
			t.Fatalf("GetSandboxPreview html: %v", err)
		}
		if exists, _ := blobs.Exists(ctx, htmlRow.BlobKey); !exists {
			t.Fatalf("expected HTML blob %s to exist before revoke", htmlRow.BlobKey)
		}
		if r := f.do(f.creatorTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+htmlPreview.ID, nil); r.Code != http.StatusOK {
			t.Fatalf("revoke html preview = %d %s", r.Code, r.Body)
		}
		if exists, _ := blobs.Exists(ctx, htmlRow.BlobKey); exists {
			t.Fatalf("expected orphaned HTML blob %s to be deleted after revoke", htmlRow.BlobKey)
		}
	})
}
