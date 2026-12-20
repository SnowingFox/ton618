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

func TestSandboxPreviewPolicyValidators(t *testing.T) {
	// Forbidden internal ports MUST be hard-denied.
	for _, port := range []int{-1, 0, 22, 25, 53, 443, 1023, 5900, 6080, 18443, 18618, 18873, sandbox.EnvdPort, 65536} {
		if err := ValidatePreviewPort(port); err == nil {
			t.Errorf("ValidatePreviewPort(%d) = nil, want error", port)
		}
	}
	// Allowed HTTP ports MUST succeed.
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

	// Redirect rewriting stays inside /sandbox-preview/<token>.
	tok := "AbCdEfGhIjKlMnOpQrStUvWxYz012345"
	if got := rewritePreviewRedirect("/dashboard?x=1", tok, "8787-sbx.e2b.app", 8787); got != "/sandbox-preview/"+tok+"/dashboard?x=1" {
		t.Errorf("root-relative redirect = %q", got)
	}
	if got := rewritePreviewRedirect("http://127.0.0.1:8787/app", tok, "8787-sbx.e2b.app", 8787); got != "/sandbox-preview/"+tok+"/app" {
		t.Errorf("localhost redirect = %q", got)
	}
	if got := rewritePreviewRedirect("//evil.example/steal", tok, "8787-sbx.e2b.app", 8787); got != "//evil.example/steal" {
		t.Errorf("protocol-relative redirect must not be treated as local path: %q", got)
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
		upstreamHits   atomic.Int32
	)
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_preview_test",
		Desktop: true,
		PortHandler: func(w http.ResponseWriter, r *http.Request, sb *e2btest.Sandbox, port int) {
			upstreamHits.Add(1)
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
			if r.URL.Path == "/redirect" {
				w.Header().Set("Location", "/inside")
				w.WriteHeader(http.StatusFound)
				return
			}
			// Hostile sandbox server tries to plant cookies, relax CSP, clear site data,
			// register root service worker, and echo back the E2B traffic access token.
			w.Header().Set("Set-Cookie", "ton618_session=pwned; Path=/")
			w.Header().Set("Clear-Site-Data", `"cookies", "storage"`)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Origin", "https://evil.example")
			w.Header().Set("Content-Security-Policy", "default-src * 'unsafe-inline'")
			w.Header().Set("Service-Worker-Allowed", "/")
			w.Header().Set("E2b-Traffic-Access-Token", sb.TrafficAccessToken)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, "<!doctype html><h1>Corner Court %s</h1>", r.URL.Path)
		},
	})
	defer e2bSrv.Close()

	svcID := fmt.Sprintf("svc_prev_%d", time.Now().UnixNano())
	drv, err := e2b.New(e2b.Config{
		APIKey:     "e2b_preview_test",
		APIURL:     e2bSrv.URL,
		SandboxURL: e2bSrv.URL,
		Template:   "ton618-agent",
		Desktop:    "true",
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

	// Create a Cloud thread owned by f.creator, shared with f.editor.
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("set cloud thread: %d %s", rec.Code, rec.Body)
	}
	// Start the thread's Cloud sandbox.
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusOK {
		t.Fatalf("initial wake: %d %s", rec.Code, rec.Body)
	}
	sbx, err := f.store.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetLiveThreadSandbox: %v", err)
	}

	// Mint an API key for creator to verify API keys cannot expose previews or wake machines.
	createdKey, err := f.authn.CreateAPIKey(ctx, auth.Principal{
		Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll},
	}, auth.CreateAPIKeyInput{Name: "preview-test-key", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	apiKeyPlain := createdKey.Secret
	// Mint a real agent turn token pinned to th.ID.
	turnTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, th.ID, "turn-1", "", "", time.Hour)
	if err != nil {
		t.Fatalf("IssueTurnTokenForUser: %v", err)
	}

	// 1. AGENT-ONLY CREATION: non-turn callers MUST be rejected with 403 agent_only (or 401).
	t.Run("non-turn callers cannot create previews", func(t *testing.T) {
		payload := map[string]any{"kind": "port", "port": 8787, "title": "Unauthorized"}
		for name, tok := range map[string]string{
			"owner_session":  f.creatorTok,
			"editor_session": f.editorTok,
			"viewer_session": f.viewerTok,
			"admin_session":  f.adminTok,
			"api_key":        apiKeyPlain,
		} {
			rec := f.do(tok, f.teamWS.ID, http.MethodPost, "/api/previews", payload)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s POST /api/previews = %d %s, want 403", name, rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), "agent_only") {
				t.Errorf("%s expected agent_only code, got %s", name, rec.Body)
			}
		}
		// Anonymous -> 401.
		req := httptest.NewRequest(http.MethodPost, "/api/previews", strings.NewReader(`{"kind":"port","port":8787}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST /api/previews = %d, want 401", rec.Code)
		}
	})

	// 2. FORBIDDEN PORTS: envd (49983), VNC (5900), websockify (6080), SSH (22), relays MUST be rejected.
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

	// 3. AGENT TURN EXPOSES PORT 8787 (with forged threadId/workspaceId ignored).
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
	if portPreview.State != protocol.SandboxPreviewStateAwake {
		t.Fatalf("expected awake state, got %s", portPreview.State)
	}

	// 4. PROXIED HTTP RESPONSE SECURITY HEADERS, STRIPPING & REDIRECT REWRITING.
	t.Run("proxied preview strips cookies/auth/Set-Cookie and enforces opaque-origin CSP sandbox", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil)
		req.Header.Set("Cookie", "ton618_session=secret-session-cookie; ton618_ls=ton_ls_secret")
		req.Header.Set("Authorization", "Bearer "+f.creatorTok)
		req.Header.Set("X-Ton618-CSRF", "csrf-secret")
		req.Header.Set("X-Api-Key", apiKeyPlain)
		req.Header.Set("E2b-Traffic-Access-Token", "spoofed-token")
		req.Header.Set("Origin", "http://localhost:5178")
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("GET preview = %d %s", resp.Code, resp.Body)
		}
		if !strings.Contains(resp.Body.String(), "Corner Court /") {
			t.Fatalf("unexpected proxied body: %s", resp.Body.String())
		}
		if receivedCookie.Load() || receivedAuth.Load() || receivedCSRF.Load() || receivedAPIKey.Load() {
			t.Fatalf("sensitive inbound headers leaked upstream! cookie=%v auth=%v csrf=%v apikey=%v",
				receivedCookie.Load(), receivedAuth.Load(), receivedCSRF.Load(), receivedAPIKey.Load())
		}
		csp := resp.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "allow-scripts") {
			t.Fatalf("missing sandbox CSP: %q", csp)
		}
		if strings.Contains(csp, "allow-same-origin") {
			t.Fatalf("CSP MUST NOT include allow-same-origin: %q", csp)
		}
		if strings.Contains(csp, "allow-top-navigation") {
			t.Fatalf("CSP MUST NOT include allow-top-navigation: %q", csp)
		}
		for _, forbidden := range []string{"Set-Cookie", "Clear-Site-Data", "Access-Control-Allow-Credentials", "Service-Worker-Allowed", "E2b-Traffic-Access-Token"} {
			if got := resp.Header().Get(forbidden); got != "" {
				t.Errorf("forbidden outbound header %s leaked: %q", forbidden, got)
			}
		}
		if got := resp.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("Referrer-Policy = %q, want no-referrer", got)
		}
		if got := resp.Header().Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
			t.Errorf("X-Robots-Tag = %q, want noindex", got)
		}
		if got := resp.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}

		// Redirect stays scoped inside /sandbox-preview/<token>.
		rReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/redirect", nil)
		rResp := httptest.NewRecorder()
		f.router.ServeHTTP(rResp, rReq)
		if rResp.Code != http.StatusFound || rResp.Header().Get("Location") != "/sandbox-preview/"+portPreview.ID+"/inside" {
			t.Fatalf("redirect = %d Location=%q", rResp.Code, rResp.Header().Get("Location"))
		}
	})

	// 5. WEBSOCKET PROXY: works for Origin: null (sandboxed document) and strips cookies.
	t.Run("proxied websocket works and strips cookies", func(t *testing.T) {
		httpSrv := httptest.NewServer(f.router)
		defer httpSrv.Close()
		wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/sandbox-preview/" + portPreview.ID + "/ws"
		hdr := http.Header{
			"Origin": []string{"null"},
			"Cookie": []string{"ton618_session=ws-secret"},
		}
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
		if err != nil {
			t.Fatalf("dial preview ws: %v", err)
		}
		defer conn.Close()
		if err := conn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
			t.Fatal(err)
		}
		_, got, err := conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "echo:ping" {
			t.Fatalf("ws reply = %q, want echo:ping", string(got))
		}
		if receivedCookie.Load() {
			t.Fatal("cookie leaked over preview websocket upgrade")
		}
	})

	// 6. STATIC HTML PREVIEW (multipart upload) & PERSISTENCE AFTER SANDBOX SLEEPS.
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
		if err := json.Unmarshal(resp.Body.Bytes(), &htmlPreview); err != nil {
			t.Fatal(err)
		}
		if htmlPreview.Kind != protocol.SandboxPreviewKindHTML || htmlPreview.FilePath != "dist/index.html" {
			t.Fatalf("unexpected htmlPreview: %+v", htmlPreview)
		}
	})

	// Pause the sandbox so the port preview enters ASLEEP state.
	if _, err := svc.Pause(ctx, sbx.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, "test_sleep"); err != nil {
		t.Fatalf("Pause sandbox: %v", err)
	}

	// Static HTML preview MUST STILL WORK while sandbox is asleep!
	t.Run("static HTML preview still serves while sandbox sleeps", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+htmlPreview.ID, nil)
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Ocean Shallows") {
			t.Fatalf("static HTML while asleep = %d %s", resp.Code, resp.Body)
		}
		csp := resp.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "sandbox") || strings.Contains(csp, "allow-same-origin") {
			t.Fatalf("static HTML CSP invalid: %q", csp)
		}
	})

	// 7. OWNER-ONLY WAKE: asleep page + POST /api/previews/{id}/wake enforcement.
	t.Run("asleep page hides Wake from non-owners and POST wake returns 403 owner_only", func(t *testing.T) {
		// Anonymous asleep page has NO Wake button shown (has hidden class / no owner flag).
		anonReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID, nil)
		anonReq.Header.Set("Accept", "text/html")
		anonResp := httptest.NewRecorder()
		f.router.ServeHTTP(anonResp, anonReq)
		if anonResp.Code != http.StatusOK || !strings.Contains(anonResp.Body.String(), `data-is-owner="false"`) || !strings.Contains(anonResp.Body.String(), "Only the owner can wake this machine") {
			t.Fatalf("unexpected anonymous asleep page: %d %s", anonResp.Code, anonResp.Body)
		}

		// Non-owner callers (viewer, editor, admin, outsider, API key, turn token, anonymous) MUST NOT wake!
		for name, tc := range map[string]struct{ tok, ws string }{
			"viewer":     {f.viewerTok, f.teamWS.ID},
			"editor":     {f.editorTok, f.teamWS.ID},
			"admin":      {f.adminTok, f.teamWS.ID},
			"outsider":   {f.outsideTok, ""},
			"api_key":    {apiKeyPlain, f.teamWS.ID},
			"turn_token": {turnTok, f.teamWS.ID},
		} {
			rec := f.do(tc.tok, tc.ws, http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", map[string]any{})
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s POST /wake = %d %s, want 403", name, rec.Code, rec.Body)
			}
		}
		// Outsider claiming teamWS is blocked even earlier by workspace tenancy (404).
		if rec := f.do(f.outsideTok, f.teamWS.ID, http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", map[string]any{}); rec.Code != http.StatusNotFound {
			t.Errorf("outsider cross-workspace POST /wake = %d, want 404", rec.Code)
		}
		// Cookie session with cross-site Origin or bad CSRF MUST be rejected by CSRF guard!
		webTok, webSess, _, err := f.authn.CreateSessionWithKind(ctx, f.teamWS.ID, f.creator.ID, "browser", "web")
		if err != nil {
			t.Fatalf("create web session: %v", err)
		}
		badCsrfReq := httptest.NewRequest(http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", strings.NewReader("{}"))
		badCsrfReq.Header.Set("Content-Type", "application/json")
		badCsrfReq.Header.Set("Origin", "null") // Simulates opaque-origin sandboxed page attempting wake!
		badCsrfReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: webTok})
		badCsrfResp := httptest.NewRecorder()
		f.router.ServeHTTP(badCsrfResp, badCsrfReq)
		if badCsrfResp.Code != http.StatusForbidden {
			t.Errorf("Origin: null cookie POST /wake = %d %s, want 403", badCsrfResp.Code, badCsrfResp.Body)
		}
		badTokReq := httptest.NewRequest(http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", strings.NewReader("{}"))
		badTokReq.Header.Set("Content-Type", "application/json")
		badTokReq.Header.Set(auth.CSRFHeader, "wrong-csrf")
		badTokReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: webTok})
		badTokResp := httptest.NewRecorder()
		f.router.ServeHTTP(badTokResp, badTokReq)
		if badTokResp.Code != http.StatusForbidden {
			t.Errorf("bad CSRF cookie POST /wake = %d %s, want 403", badTokResp.Code, badTokResp.Body)
		}
		// Owner visiting asleep page with browser cookie sees data-is-owner="true" and valid CSRF.
		ownerAsleepReq := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID, nil)
		ownerAsleepReq.Header.Set("Accept", "text/html")
		ownerAsleepReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: webTok})
		ownerAsleepResp := httptest.NewRecorder()
		f.router.ServeHTTP(ownerAsleepResp, ownerAsleepReq)
		if ownerAsleepResp.Code != http.StatusOK || !strings.Contains(ownerAsleepResp.Body.String(), `data-is-owner="true"`) {
			t.Fatalf("owner asleep page = %d %s", ownerAsleepResp.Code, ownerAsleepResp.Body)
		}
		_ = webSess
		// Anonymous POST /wake -> 401.
		req := httptest.NewRequest(http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		anonWake := httptest.NewRecorder()
		f.router.ServeHTTP(anonWake, req)
		if anonWake.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST /wake = %d, want 401", anonWake.Code)
		}

		// Verify sandbox stayed PAUSED (0 wakes triggered, 0 minutes billed).
		after, err := f.store.GetCloudSandbox(ctx, sbx.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.State != protocol.CloudSandboxPaused {
			t.Fatalf("sandbox state mutated by non-owner wake attempts: got %s, want paused", after.State)
		}
	})

	// Owner wakes the machine -> succeeds and preview proxies again!
	t.Run("owner wakes sleeping preview and proxy resumes", func(t *testing.T) {
		rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", map[string]any{})
		if rec.Code != http.StatusOK {
			t.Fatalf("owner POST /wake = %d %s", rec.Code, rec.Body)
		}
		var woke protocol.SandboxPreview
		if err := json.Unmarshal(rec.Body.Bytes(), &woke); err != nil {
			t.Fatal(err)
		}
		if woke.State != protocol.SandboxPreviewStateAwake {
			t.Fatalf("expected awake after owner wake, got %s", woke.State)
		}
		req := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil)
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Corner Court /") {
			t.Fatalf("preview after wake = %d %s", resp.Code, resp.Body)
		}
	})

	// 8. REVOCATION: DELETE immediately kills public access (404).
	t.Run("revoking preview immediately returns 404", func(t *testing.T) {
		// Viewer cannot revoke.
		if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+portPreview.ID, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("viewer DELETE = %d, want 403", rec.Code)
		}
		// Owner revokes.
		if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodDelete, "/api/previews/"+portPreview.ID, nil); rec.Code != http.StatusOK {
			t.Fatalf("owner DELETE = %d %s", rec.Code, rec.Body)
		}
		// Public URL immediately returns 404.
		req := httptest.NewRequest(http.MethodGet, "/sandbox-preview/"+portPreview.ID+"/", nil)
		resp := httptest.NewRecorder()
		f.router.ServeHTTP(resp, req)
		if resp.Code != http.StatusNotFound {
			t.Fatalf("revoked preview status = %d, want 404", resp.Code)
		}
		// Wake on revoked preview also returns 404.
		if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/previews/"+portPreview.ID+"/wake", map[string]any{}); rec.Code != http.StatusNotFound {
			t.Fatalf("wake on revoked preview = %d, want 404", rec.Code)
		}
	})
}
