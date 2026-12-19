package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// fakeGitHubSite is github.com + api.github.com for the sign-in and manifest flows.
type fakeGitHubSite struct {
	pem      string
	mu       sync.Mutex
	users    map[string]githubapp.GitHubUser // code → user
	verifier map[string]string               // code → expected PKCE challenge
	orgs     map[string][]string             // login → active orgs
	emails   map[string][]map[string]any     // login → GET /user/emails (default: <login>@example.com, primary + verified)
}

func (f *fakeGitHubSite) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /app-manifests/{code}/conversions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 77, "slug": "galaxia-test", "name": "galaxia-test",
			"owner": map[string]any{"login": "SnowingFox", "type": "User"}, "html_url": "https://github.com/apps/galaxia-test",
			"client_id": "Iv1.test", "client_secret": "sekret", "webhook_secret": "hook", "pem": f.pem,
			"permissions": map[string]string{"contents": "write", "metadata": "read"}})
	})
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		u, ok := f.users[r.Form.Get("code")]
		challenge := f.verifier[r.Form.Get("code")]
		f.mu.Unlock()
		if !ok || r.Form.Get("client_secret") != "sekret" || (challenge != "" && githubapp.PKCEChallenge(r.Form.Get("code_verifier")) != challenge) {
			_, _ = io.WriteString(w, `{"error":"bad_verification_code"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_" + u.Login, "refresh_token": "ghr_" + u.Login, "expires_in": 28800, "refresh_token_expires_in": 15897600})
	})
	userFor := func(r *http.Request) (githubapp.GitHubUser, bool) {
		login := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ghu_")
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, u := range f.users {
			if u.Login == login {
				return u, true
			}
		}
		return githubapp.GitHubUser{}, false
	}
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		u, ok := userFor(r)
		if !ok {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(u)
	})
	mux.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) {
		u, _ := userFor(r)
		f.mu.Lock()
		list, ok := f.emails[u.Login]
		f.mu.Unlock()
		if !ok {
			list = []map[string]any{{"email": u.Login + "@example.com", "primary": true, "verified": true}}
		}
		_ = json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("GET /user/memberships/orgs/{org}", func(w http.ResponseWriter, r *http.Request) {
		u, _ := userFor(r)
		for _, o := range f.orgs[u.Login] {
			if o == r.PathValue("org") {
				_, _ = io.WriteString(w, `{"state":"active"}`)
				return
			}
		}
		w.WriteHeader(404)
	})
	mux.HandleFunc("GET /user/installations", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"installations":[{"id":5,"account":{"login":"SnowingFox","id":26035718,"type":"User"},"repository_selection":"selected"}]}`)
	})
	mux.HandleFunc("GET /user/installations/{id}/repositories", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"total_count":1,"repositories":[{"full_name":"SnowingFox/ton618"}]}`)
	})
	return mux
}

type githubAuthFixture struct {
	store   *db.DB
	srv     *Server
	site    *fakeGitHubSite
	router  http.Handler
	authSvc *auth.Service
	sink    *ghAuditSink
	ws      string
}

type ghAuditSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	audits []telemetry.AuditEntry
}

func (s *ghAuditSink) Audit(a telemetry.AuditEntry) {
	s.mu.Lock()
	s.audits = append(s.audits, a)
	s.mu.Unlock()
}

func (s *ghAuditSink) actions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, a := range s.audits {
		out = append(out, a.Action+":"+a.Outcome)
	}
	return out
}

// newGitHubAuthFixture: a fresh workspace whose local owner is u-<ws>, the platform app
// talking to fakeGitHubSite, and the real auth service with sessions.
func newGitHubAuthFixture(t *testing.T, allowed string) *githubAuthFixture {
	t.Helper()
	return newGitHubAuthFixtureMode(t, allowed, "local")
}

// newGitHubAuthFixtureMode is newGitHubAuthFixture in the given auth mode (jwt: multi-tenant
// self-signup, every new user gets a personal workspace).
func newGitHubAuthFixtureMode(t *testing.T, allowed, mode string) *githubAuthFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	_ = store.DeleteGitHubApp(ctx)
	t.Cleanup(func() { _ = store.DeleteGitHubApp(context.Background()) })
	ws := "ghauth-" + uuid.NewString()[:8]
	mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws) })
	owner := "owner-" + ws
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Local Owner', 'owner')`, owner, ws, owner+"@local")

	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	site := &fakeGitHubSite{pem: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})),
		users: map[string]githubapp.GitHubUser{}, verifier: map[string]string{}, orgs: map[string][]string{}, emails: map[string][]map[string]any{}}
	gh := httptest.NewServer(site.handler())
	t.Cleanup(gh.Close)
	box, _ := grants.NewSecretBox(bytes.Repeat([]byte{9}, 32))
	sink := &ghAuditSink{}
	opts := githubapp.Options{DB: store, Secrets: box, APIBaseURL: gh.URL, WebBaseURL: gh.URL, Telemetry: sink}
	if mode == "jwt" {
		// A hosted deployment's own app (GALAXIA_GITHUB_APP_*), as on prod: no manifest step.
		opts.App = &githubapp.StaticApp{AppID: 77, Slug: "galaxia-test", ClientID: "Iv1.test", ClientSecret: "sekret",
			PrivateKeyPEM: site.pem, BaseURL: "http://localhost:5178"}
	}
	platform := githubapp.New(opts)

	cfg := config.Load()
	cfg.AuthMode, cfg.LocalTrust, cfg.GitHubAllowed = mode, config.LocalTrustLoopback, allowed
	authSvc := auth.NewService(store, kv.NewMemory(), cfg, auth.Options{LocalWorkspaceID: ws, LocalUserID: owner})
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kv.NewMemory(), GitHub: platform, Telemetry: sink})
	srv.workspaceID, srv.userID = ws, owner
	return &githubAuthFixture{store: store, site: site, srv: srv, router: srv.Router(), authSvc: authSvc, sink: sink, ws: ws}
}

func mustExecAPI(t *testing.T, store *db.DB, sql string, args ...any) {
	t.Helper()
	if _, err := store.Pool().Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// do sends a request as a browser: loopback peer, Host localhost:5178, optional cookie.
func (f *githubAuthFixture) do(method, path, body, cookie string, extra ...*http.Cookie) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Host = "localhost:5178"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
	}
	for _, c := range extra {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// remote is the same request from a non-local caller (no local owner fallback).
func (f *githubAuthFixture) remote(method, path, cookie string, extra ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "203.0.113.9:40000"
	req.Host = "galaxia.example.com"
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
	}
	for _, c := range extra {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *githubAuthFixture) registerApp(t *testing.T) {
	t.Helper()
	rec := f.do("POST", "/api/github-app/manifest", `{"baseUrl":"http://localhost:5178"}`, "")
	if rec.Code != 200 {
		t.Fatalf("manifest: %d %s", rec.Code, rec.Body)
	}
	var form githubapp.ManifestForm
	_ = json.Unmarshal(rec.Body.Bytes(), &form)
	rec = f.do("POST", "/api/github-app/conversions", `{"code":"c1","state":"`+form.State+`"}`, "")
	if rec.Code != 200 {
		t.Fatalf("conversion: %d %s", rec.Code, rec.Body)
	}
}

// signIn runs login → GitHub → callback for a user and returns the session cookie (or the
// redirect when sign-in is refused).
func (f *githubAuthFixture) signIn(t *testing.T, u githubapp.GitHubUser, returnTo string) (cookie, location string) {
	t.Helper()
	rec := f.do("GET", "/api/auth/github/login?return="+url.QueryEscape(returnTo), "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	authURL, _ := url.Parse(rec.Header().Get("Location"))
	q := authURL.Query()
	if q.Get("redirect_uri") != "http://localhost:5178/api/auth/github/callback" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "Iv1.test" {
		t.Fatalf("authorize url: %s", authURL)
	}
	code := "code-" + u.Login
	f.site.mu.Lock()
	f.site.users[code] = u
	f.site.verifier[code] = q.Get("code_challenge")
	f.site.mu.Unlock()
	// The same browser comes back: it carries the binding cookie the login set.
	rec = f.do("GET", "/api/auth/github/callback?code="+code+"&state="+q.Get("state"), "", "", oauthBindCookies(t, rec)...)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: %d %s", rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
				t.Fatalf("cookie flags: %+v", c)
			}
			cookie = c.Value
		}
	}
	return cookie, rec.Header().Get("Location")
}

func TestGitHubAppManifestAndConversion(t *testing.T) {
	f := newGitHubAuthFixture(t, "")
	rec := f.do("GET", "/api/github-app", "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/github-app/manifest", `{"org":"acme","baseUrl":"http://localhost:5189"}`, "")
	var form githubapp.ManifestForm
	_ = json.Unmarshal(rec.Body.Bytes(), &form)
	if rec.Code != 200 || !strings.Contains(form.PostURL, "/organizations/acme/settings/apps/new?state="+form.State) || form.Parsed.RedirectURL != "http://localhost:5189/settings/github-app/callback" {
		t.Fatalf("manifest: %d %+v", rec.Code, form)
	}
	if rec := f.do("POST", "/api/github-app/conversions", `{"code":"c1","state":"forged"}`, ""); rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_state") {
		t.Fatalf("forged state: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/github-app/conversions", `{"code":"c1","state":"`+form.State+`"}`, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"installUrl"`) || strings.Contains(rec.Body.String(), "sekret") || strings.Contains(rec.Body.String(), "PRIVATE") {
		t.Fatalf("conversion: %d %s", rec.Code, rec.Body)
	}
	// The state is single use.
	if rec := f.do("POST", "/api/github-app/conversions", `{"code":"c1","state":"`+form.State+`"}`, ""); rec.Code != 400 {
		t.Fatalf("reused state: %d", rec.Code)
	}
	rec = f.do("GET", "/api/github-app", "", "")
	if !strings.Contains(rec.Body.String(), `"slug":"galaxia-test"`) || strings.Contains(rec.Body.String(), "sekret") {
		t.Fatalf("status: %s", rec.Body)
	}
	if rec := f.do("GET", "/api/auth/providers", "", ""); !strings.Contains(rec.Body.String(), `"github":true`) {
		t.Fatalf("providers: %s", rec.Body)
	}
	// Sign-in uses the base URL the app was registered with (Vite's proxy rewrites Host).
	login := f.remote("GET", "/api/auth/github/login", "")
	if loc, _ := url.Parse(login.Header().Get("Location")); loc == nil || loc.Query().Get("redirect_uri") != "http://localhost:5189/api/auth/github/callback" {
		t.Fatalf("redirect_uri must come from the app's base URL: %s", login.Header().Get("Location"))
	}
	// Remote callers can't register or delete the app.
	if rec := f.remote("DELETE", "/api/github-app", ""); rec.Code != 401 {
		t.Fatalf("anonymous delete: %d", rec.Code)
	}
	rec = f.do("DELETE", "/api/github-app", "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "/settings/apps/galaxia-test") {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	got := strings.Join(f.sink.actions(), ",")
	for _, want := range []string{"github_app.manifest:allowed", "github_app.created:denied", "github_app.created:allowed", "github_app.deleted:allowed"} {
		if !strings.Contains(got, want) {
			t.Errorf("audit missing %s in %s", want, got)
		}
	}
}

func TestGitHubSignInFirstUserOwnsWorkspace(t *testing.T) {
	f := newGitHubAuthFixture(t, "")
	f.registerApp(t)
	snow := githubapp.GitHubUser{ID: 26035718, Login: "SnowingFox", Name: "Snow", AvatarURL: "https://avatars/1"}
	cookie, loc := f.signIn(t, snow, "/threads")
	if cookie == "" || loc != "/threads" {
		t.Fatalf("first sign-in: cookie=%q location=%q", cookie, loc)
	}
	// The first GitHub user is linked to the local owner.
	u, err := f.store.GetUserByGitHubID(context.Background(), 26035718)
	if err != nil || u.UserID != "owner-"+f.ws || u.Role != "owner" || u.GitHubLogin != "SnowingFox" || u.Email != "SnowingFox@example.com" {
		t.Fatalf("linked user: %+v %v", u, err)
	}
	// The session works from a non-local caller (no local-owner fallback there).
	rec := f.remote("GET", "/api/auth/me", cookie)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"githubLogin":"SnowingFox"`) || !strings.Contains(rec.Body.String(), `"signedIn":true`) || !strings.Contains(rec.Body.String(), `"role":"owner"`) {
		t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	if rec := f.remote("GET", "/api/auth/me", ""); rec.Code != 401 {
		t.Fatalf("anonymous me: %d", rec.Code)
	}
	// The session can administer (owner) and list its installations.
	if rec := f.remote("GET", "/api/admin/users", cookie); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SnowingFox") {
		t.Fatalf("admin users: %d %s", rec.Code, rec.Body)
	}
	if rec := f.remote("GET", "/api/github/installations", cookie); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SnowingFox/ton618") {
		t.Fatalf("installations: %d %s", rec.Code, rec.Body)
	}
	// The user token is sealed at rest and registered as a github_user account.
	var enc []byte
	_ = f.store.Pool().QueryRow(context.Background(), `SELECT access_token_enc FROM user_github_tokens WHERE user_id = $1`, u.UserID).Scan(&enc)
	if len(enc) == 0 || bytes.Contains(enc, []byte("ghu_")) {
		t.Fatal("user token not sealed")
	}
	// A second user without an allowlist is refused.
	if c, loc := f.signIn(t, githubapp.GitHubUser{ID: 99, Login: "stranger"}, "/"); c != "" || loc != "/signin?error=not_invited" {
		t.Fatalf("stranger: cookie=%q location=%q", c, loc)
	}
	// Logout revokes the session.
	if rec := f.do("POST", "/api/auth/logout", "", cookie); rec.Code != 200 {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := f.remote("GET", "/api/auth/me", cookie); rec.Code != 401 {
		t.Fatalf("revoked session still works: %d", rec.Code)
	}
	// A forged state never signs in.
	if rec := f.do("GET", "/api/auth/github/callback?code=x&state=forged", "", ""); rec.Header().Get("Location") != "/signin?error=invalid_state" {
		t.Fatalf("forged state: %s", rec.Header().Get("Location"))
	}
	// Open redirects are refused.
	if got := safeReturn("//evil.example.com"); got != "/" {
		t.Fatalf("safeReturn = %q", got)
	}
}

func TestGitHubSignInAllowlistAndRoles(t *testing.T) {
	f := newGitHubAuthFixture(t, "SnowingFox, alice, org:acme")
	f.registerApp(t)
	f.site.orgs["bob"] = []string{"acme"}
	ownerCookie, _ := f.signIn(t, githubapp.GitHubUser{ID: 1, Login: "SnowingFox"}, "/")
	aliceCookie, _ := f.signIn(t, githubapp.GitHubUser{ID: 2, Login: "alice"}, "/")
	bobCookie, _ := f.signIn(t, githubapp.GitHubUser{ID: 3, Login: "bob"}, "/")
	if ownerCookie == "" || aliceCookie == "" || bobCookie == "" {
		t.Fatalf("allowlisted users must sign in: %q %q %q", ownerCookie, aliceCookie, bobCookie)
	}
	if c, _ := f.signIn(t, githubapp.GitHubUser{ID: 4, Login: "mallory"}, "/"); c != "" {
		t.Fatal("mallory is not on the allowlist")
	}
	alice, _ := f.store.GetUserByGitHubID(context.Background(), 2)
	if alice.Role != "member" || alice.WorkspaceID != f.ws {
		t.Fatalf("alice = %+v", alice)
	}
	// Members can't administer.
	if rec := f.remote("GET", "/api/admin/users", aliceCookie); rec.Code != 403 {
		t.Fatalf("member admin: %d", rec.Code)
	}
	// The owner promotes alice to admin; admins can't make owners.
	req := func(cookie, id, role string) int {
		r := httptest.NewRequest("PATCH", "/api/admin/users/"+id, strings.NewReader(`{"role":"`+role+`"}`))
		r.RemoteAddr, r.Host = "203.0.113.9:1", "galaxia.example.com"
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, r)
		return rec.Code
	}
	// Session cookies are browser-attached, so CSRF checks apply to mutations.
	csrfReq := httptest.NewRequest("PATCH", "/api/admin/users/"+alice.UserID, strings.NewReader(`{"role":"admin"}`))
	csrfReq.RemoteAddr, csrfReq.Host = "203.0.113.9:1", "galaxia.example.com"
	csrfReq.Header.Set("Content-Type", "text/plain")
	csrfReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: ownerCookie})
	csrfRec := httptest.NewRecorder()
	f.router.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != 403 {
		t.Fatalf("session cookie CSRF text/plain: %d", csrfRec.Code)
	}
	if code := req(ownerCookie, alice.UserID, "admin"); code != 200 {
		t.Fatalf("promote: %d", code)
	}
	bob, _ := f.store.GetUserByGitHubID(context.Background(), 3)
	if code := req(aliceCookie, bob.UserID, "owner"); code != 403 {
		t.Fatalf("admin making an owner: %d", code)
	}
	owner, _ := f.store.GetUserByGitHubID(context.Background(), 1)
	if code := req(ownerCookie, owner.UserID, "member"); code != 409 {
		t.Fatalf("demoting the last owner: %d", code)
	}
	if code := req(ownerCookie, bob.UserID, "superuser"); code != 400 {
		t.Fatalf("bad role: %d", code)
	}
}

// oauthBindCookies are the browser-binding cookies (TON-117) a login/handoff response set, as
// the browser sends them back; it checks their flags.
func oauthBindCookies(t *testing.T, rec *httptest.ResponseRecorder) []*http.Cookie {
	t.Helper()
	var out []*http.Cookie
	for _, c := range rec.Result().Cookies() {
		if !strings.HasPrefix(c.Name, oauthBindCookiePrefix) || c.Value == "" {
			continue
		}
		if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/api/" || c.MaxAge <= 0 || c.MaxAge > 600 {
			t.Fatalf("binding cookie flags: %+v", c)
		}
		out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
	}
	if len(out) != 1 {
		t.Fatalf("want one binding cookie, got %d (%v)", len(out), rec.Result().Cookies())
	}
	return out
}
