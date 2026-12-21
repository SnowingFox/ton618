package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// fakeIntegrationGitHub is github.com + api.github.com for the Integrations → GitHub flow: one
// platform app, users who see some installations, installations that reach some repositories.
type fakeIntegrationGitHub struct {
	pub        *rsa.PublicKey
	mu         sync.Mutex
	codes      map[string]string        // oauth code → login
	challenges map[string]string        // oauth code → PKCE challenge
	userIDs    map[string]int64         // login → GitHub id
	visible    map[string][]int64       // login → installations GET /user/installations returns
	installs   map[int64]map[string]any // installation id → GitHub installation JSON
	repos      map[int64][]string       // installation id → full names
	deleted    map[int64]bool           // uninstalled on GitHub
	calls      map[string]int           // "METHOD path" → count
}

func newFakeIntegrationGitHub(pub *rsa.PublicKey) *fakeIntegrationGitHub {
	return &fakeIntegrationGitHub{pub: pub, codes: map[string]string{}, challenges: map[string]string{},
		userIDs: map[string]int64{}, visible: map[string][]int64{}, installs: map[int64]map[string]any{},
		repos: map[int64][]string{}, deleted: map[int64]bool{}, calls: map[string]int{}}
}

func (f *fakeIntegrationGitHub) count(r *http.Request) {
	f.mu.Lock()
	f.calls[r.Method+" "+r.URL.Path]++
	f.mu.Unlock()
}

func (f *fakeIntegrationGitHub) handler() http.Handler {
	mux := http.NewServeMux()
	appAuth := func(w http.ResponseWriter, r *http.Request) bool {
		if _, err := githubapp.VerifyAppJWT(f.pub, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err != nil {
			w.WriteHeader(401)
			return false
		}
		return true
	}
	userLogin := func(r *http.Request) string {
		return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ghu_")
	}
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		_ = r.ParseForm()
		f.mu.Lock()
		login, ok := f.codes[r.Form.Get("code")]
		challenge := f.challenges[r.Form.Get("code")]
		f.mu.Unlock()
		if !ok || r.Form.Get("client_secret") != "env-secret" || r.Form.Get("client_id") != "Iv1.env" ||
			(challenge != "" && githubapp.PKCEChallenge(r.Form.Get("code_verifier")) != challenge) {
			_, _ = io.WriteString(w, `{"error":"bad_verification_code"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_" + login, "refresh_token": "ghr_" + login,
			"expires_in": 28800, "refresh_token_expires_in": 15897600})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		login := userLogin(r)
		f.mu.Lock()
		id, ok := f.userIDs[login]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "login": login})
	})
	mux.HandleFunc("GET /user/installations", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		list := []map[string]any{}
		for _, id := range f.visible[userLogin(r)] {
			if !f.deleted[id] {
				list = append(list, f.installs[id])
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(list), "installations": list})
	})
	mux.HandleFunc("GET /user/installations/{id}/repositories", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		var id int64
		_, _ = fmt.Sscan(r.PathValue("id"), &id)
		f.mu.Lock()
		defer f.mu.Unlock()
		allowed := false
		for _, v := range f.visible[userLogin(r)] {
			allowed = allowed || v == id
		}
		if !allowed {
			w.WriteHeader(404)
			return
		}
		f.writeRepos(w, id)
	})
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		if !appAuth(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "ghs_inst_" + r.PathValue("id"),
			"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	})
	mux.HandleFunc("GET /app/installations/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		if !appAuth(w, r) {
			return
		}
		var id int64
		_, _ = fmt.Sscan(r.PathValue("id"), &id)
		f.mu.Lock()
		defer f.mu.Unlock()
		if in, ok := f.installs[id]; ok && !f.deleted[id] {
			_ = json.NewEncoder(w).Encode(in)
			return
		}
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
	})
	mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		if !appAuth(w, r) {
			return
		}
		_, _ = io.WriteString(w, `{"permissions":{"contents":"write","metadata":"read"}}`)
	})
	mux.HandleFunc("GET /installation/repositories", func(w http.ResponseWriter, r *http.Request) {
		f.count(r)
		var id int64
		_, _ = fmt.Sscan(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ghs_inst_"), &id)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.writeRepos(w, id)
	})
	return mux
}

// writeRepos answers a repositories list for an installation (f.mu held).
func (f *fakeIntegrationGitHub) writeRepos(w http.ResponseWriter, id int64) {
	repos := []map[string]any{}
	for i, name := range f.repos[id] {
		owner, short, _ := strings.Cut(name, "/")
		repos = append(repos, map[string]any{"full_name": name, "name": short, "owner": map[string]any{"login": owner},
			"private": true, "default_branch": "main", "html_url": "https://github.com/" + name,
			"clone_url": "https://github.com/" + name + ".git", "pushed_at": fmt.Sprintf("2026-12-0%dT00:00:00Z", i+1)})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(repos), "repositories": repos})
}

type integrationFixture struct {
	t        *testing.T
	store    *db.DB
	gh       *fakeIntegrationGitHub
	srv      *Server
	router   http.Handler
	authSvc  *auth.Service
	webhook  string
	wsA, wsB string
	// Sessions: alice owns wsA, bob is a member of wsA, carol owns wsB.
	alice, bob, carol string
	// Installation ids (random, so parallel packages sharing the database never collide).
	instAlice, instHidden, instCarol int64
	// audits records the GitHub App's audit rows (TON-348).
	audits *captureAuditSink
}

func randomInstallationID(t *testing.T) int64 {
	n, err := rand.Int(rand.Reader, big.NewInt(1<<40))
	if err != nil {
		t.Fatal(err)
	}
	return 1<<41 + n.Int64()
}

func newIntegrationFixture(t *testing.T) *integrationFixture {
	t.Helper()
	return newIntegrationFixtureWith(t, nil)
}

// newIntegrationFixtureWith lets wrap add GitHub endpoints in front of the fake's own.
func newIntegrationFixtureWith(t *testing.T, wrap func(*integrationFixture) http.Handler) *integrationFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &integrationFixture{t: t, store: store, webhook: "hook-secret-" + uuid.NewString()[:6],
		instAlice: randomInstallationID(t), instHidden: randomInstallationID(t), instCarol: randomInstallationID(t)}
	suffix := uuid.NewString()[:8]
	f.wsA, f.wsB = "intg-a-"+suffix, "intg-b-"+suffix
	users := map[string][2]string{ // user id → workspace, role
		"alice-" + suffix: {f.wsA, "owner"},
		"bob-" + suffix:   {f.wsA, "member"},
		"carol-" + suffix: {f.wsB, "owner"},
	}
	for _, ws := range []string{f.wsA, f.wsB} {
		mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	}
	t.Cleanup(func() {
		for id := range users {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
		}
		for _, ws := range []string{f.wsA, f.wsB} {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws)
		}
	})
	for id, wr := range users {
		mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, $1, $4)`, id, wr[0], id+"@example.com", wr[1])
		if err := store.AddWorkspaceMember(ctx, wr[0], id, wr[1]); err != nil {
			t.Fatal(err)
		}
	}

	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	f.gh = newFakeIntegrationGitHub(&k.PublicKey)
	f.gh.userIDs = map[string]int64{"alice-gh": 101, "bob-gh": 102, "carol-gh": 103}
	f.gh.installs[f.instAlice] = map[string]any{"id": f.instAlice, "account": map[string]any{"login": "acme", "id": 9, "type": "Organization"}, "repository_selection": "selected"}
	f.gh.installs[f.instHidden] = map[string]any{"id": f.instHidden, "account": map[string]any{"login": "secret-corp", "id": 10, "type": "Organization"}, "repository_selection": "all"}
	f.gh.installs[f.instCarol] = map[string]any{"id": f.instCarol, "account": map[string]any{"login": "carol-gh", "id": 103, "type": "User"}, "repository_selection": "all"}
	f.gh.repos[f.instAlice] = []string{"acme/api", "acme/web"}
	f.gh.repos[f.instHidden] = []string{"secret-corp/vault"}
	f.gh.repos[f.instCarol] = []string{"carol-gh/notes"}
	f.gh.visible = map[string][]int64{"alice-gh": {f.instAlice}, "carol-gh": {f.instCarol}}
	var gh http.Handler = f.gh.handler()
	if wrap != nil {
		gh = wrap(f)
	}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)

	box, _ := grants.NewSecretBox(bytes.Repeat([]byte{5}, 32))
	f.audits = &captureAuditSink{}
	platform := githubapp.New(githubapp.Options{DB: store, Secrets: box, APIBaseURL: srv.URL, WebBaseURL: srv.URL, Telemetry: f.audits,
		App: &githubapp.StaticApp{AppID: 4242, Slug: "ton618-env", ClientID: "Iv1.env", ClientSecret: "env-secret",
			PrivateKeyPEM: pemText, WebhookSecret: f.webhook}})

	cfg := config.Load()
	cfg.AuthMode, cfg.PublicURL, cfg.AllowedOrigins = "jwt", "", ""
	f.authSvc = auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	coord := turn.NewCoordinator(store, node.NewNodeHub(f.wsA, nil), harness.NewRegistry(nil), nil, nil)
	s := NewServer(Dependencies{Config: cfg, DB: store, Auth: f.authSvc, KV: kv.NewMemory(), GitHub: platform, Coordinator: coord})
	f.srv, f.router = s, s.Router()
	session := func(ws, uid string) string {
		tok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "web")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	f.alice, f.bob, f.carol = session(f.wsA, "alice-"+suffix), session(f.wsA, "bob-"+suffix), session(f.wsB, "carol-"+suffix)
	return f
}

// do sends a browser request from the web app (Origin http://localhost:5178) with a session.
func (f *integrationFixture) do(method, path, body, cookie string, extra ...*http.Cookie) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "203.0.113.7:4000"
	req.Host = "ton618.example.com"
	req.Header.Set("Origin", "http://localhost:5178")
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

// browser is one person's browser: their ton618 session plus the cookies the server set on it
// during a round trip (the OAuth binding cookie).
type browser struct {
	session string
	jar     []*http.Cookie
}

func (b *browser) keep(rec *httptest.ResponseRecorder) {
	for _, c := range rec.Result().Cookies() {
		if !strings.HasPrefix(c.Name, oauthBindCookiePrefix) {
			continue
		}
		kept := b.jar[:0]
		for _, old := range b.jar {
			if old.Name != c.Name {
				kept = append(kept, old)
			}
		}
		b.jar = kept
		if c.MaxAge >= 0 && c.Value != "" {
			b.jar = append(b.jar, &http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
}

// get is a top-level navigation in b (follows nothing).
func (f *integrationFixture) get(b *browser, path string) *httptest.ResponseRecorder {
	rec := f.do("GET", path, "", b.session, b.jar...)
	b.keep(rec)
	return rec
}

// startConnect calls POST connect from the app and returns the handoff URL it answered.
func (f *integrationFixture) startConnect(session, body string) (handoff *url.URL, intent string) {
	f.t.Helper()
	rec := f.do("POST", "/api/integrations/github/connect", body, session)
	if rec.Code != 200 {
		f.t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		URL    string `json:"url"`
		Intent string `json:"intent"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	u, err := url.Parse(out.URL)
	if err != nil || u.Path != "/api/integrations/github/handoff" || u.Query().Get("state") == "" {
		f.t.Fatalf("connect must answer the handoff URL: %+v", out)
	}
	return u, out.Intent
}

// handoff opens a handoff URL in b and returns GitHub's page it continues to.
func (f *integrationFixture) handoff(b *browser, u *url.URL) *url.URL {
	f.t.Helper()
	rec := f.get(b, u.RequestURI())
	gh, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || err != nil || gh.Query().Get("state") != u.Query().Get("state") {
		f.t.Fatalf("handoff: %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	return gh
}

// connect starts the OAuth round trip for a session in that person's browser (connect, then
// the handoff page) and returns the state, the PKCE challenge and the browser.
func (f *integrationFixture) connect(cookie string) (state, challenge string, b *browser) {
	f.t.Helper()
	handoff, intent := f.startConnect(cookie, `{}`)
	if intent != "connect" {
		f.t.Fatalf("intent = %q", intent)
	}
	b = &browser{session: cookie}
	u := f.handoff(b, handoff)
	if u.Path != "/login/oauth/authorize" {
		f.t.Fatalf("handoff target: %s", u)
	}
	q := u.Query()
	if q.Get("client_id") != "Iv1.env" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" ||
		q.Get("redirect_uri") != "http://localhost:5178/api/auth/github/callback" {
		f.t.Fatalf("authorize query: %s", u.RawQuery)
	}
	return q.Get("state"), q.Get("code_challenge"), b
}

// authorize: GitHub sends browser b back with a code for GitHub user login.
func (f *integrationFixture) authorize(b *browser, login, state, challenge, extra string) *httptest.ResponseRecorder {
	code := "code-" + login + "-" + uuid.NewString()[:4]
	f.gh.mu.Lock()
	f.gh.codes[code] = login
	f.gh.challenges[code] = challenge
	f.gh.mu.Unlock()
	// The OAuth return lands on the app's registered sign-in callback, which hands it over.
	return f.get(b, "/api/auth/github/callback?code="+code+"&state="+url.QueryEscape(state)+extra)
}

func (f *integrationFixture) linked(ws string) []int64 {
	rows, err := f.store.ListGitHubInstallations(context.Background(), ws)
	if err != nil {
		f.t.Fatal(err)
	}
	ids := []int64{}
	for _, r := range rows {
		ids = append(ids, r.InstallationID)
	}
	return ids
}

func TestIntegrationsGitHubStateMismatchRejected(t *testing.T) {
	f := newIntegrationFixture(t)
	// Not connected yet: the list and the detail page say so.
	rec := f.do("GET", "/api/integrations", "", f.alice)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `{"id":"github","status":"not_connected"}`) ||
		!strings.Contains(rec.Body.String(), `"id":"lark"`) || !strings.Contains(rec.Body.String(), `"id":"mcp"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/integrations/github", "", f.alice)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"appConfigured":true`) || !strings.Contains(rec.Body.String(), `"appSource":"env"`) ||
		!strings.Contains(rec.Body.String(), `"needsUserAuth":true`) || strings.Contains(rec.Body.String(), "env-secret") {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body)
	}
	// Unauthenticated callers can't start a connection.
	if rec := f.do("POST", "/api/integrations/github/connect", `{}`, ""); rec.Code != 401 {
		t.Fatalf("anonymous connect: %d", rec.Code)
	}

	state, challenge, ab := f.connect(f.alice)
	// A forged state never links anything.
	if rec := f.authorize(ab, "alice-gh", "forged-state", challenge, ""); rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Fatalf("forged state: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := f.do("GET", "/api/integrations/github/callback?code=x&state=forged", "", ""); rec.Header().Get("Location") != "/settings/integrations/github?error=invalid_state" {
		t.Fatalf("forged integration state: %s", rec.Header().Get("Location"))
	}
	// A wrong PKCE verifier (stolen code replayed elsewhere) fails the exchange.
	rec = f.authorize(ab, "alice-gh", state, "not-the-challenge", "")
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/settings/integrations/github?error=exchange_failed") {
		t.Fatalf("bad verifier: %s", loc)
	}
	// The state is single use, even after a failure.
	if rec := f.authorize(ab, "alice-gh", state, challenge, ""); !strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Fatalf("reused state: %s", rec.Header().Get("Location"))
	}
	if got := f.linked(f.wsA); len(got) != 0 {
		t.Fatalf("nothing may be linked: %v", got)
	}
	if _, err := f.store.GetUserGitHubToken(context.Background(), "alice-"+strings.TrimPrefix(f.wsA, "intg-a-")); err == nil {
		t.Fatal("no token may be stored")
	}
}

func TestIntegrationsGitHubCallbackLinksOnlyVisibleInstallations(t *testing.T) {
	f := newIntegrationFixture(t)
	state, challenge, ab := f.connect(f.alice)
	// The query names an installation alice can't see: it must not be linked.
	rec := f.authorize(ab, "alice-gh", state, challenge, fmt.Sprintf("&installation_id=%d&setup_action=install", f.instHidden))
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, "http://localhost:5178/settings/integrations/github?") || !strings.Contains(loc, "error=installation_not_visible") {
		t.Fatalf("callback: %d %s", rec.Code, loc)
	}
	if got := f.linked(f.wsA); len(got) != 1 || got[0] != f.instAlice {
		t.Fatalf("linked = %v, want only %d", got, f.instAlice)
	}
	// Connected: the token is sealed, and the detail page shows the account and installation.
	rec = f.do("GET", "/api/integrations/github", "", f.alice)
	body := rec.Body.String()
	if !strings.Contains(body, `"login":"alice-gh"`) || !strings.Contains(body, `"needsUserAuth":false`) ||
		!strings.Contains(body, `"account":"acme"`) || !strings.Contains(body, `"repositoryCount":2`) || strings.Contains(body, "secret-corp") ||
		!strings.Contains(body, `"canManage":true`) || strings.Contains(body, "ghu_") {
		t.Fatalf("detail: %s", body)
	}
	if rec := f.do("GET", "/api/integrations", "", f.alice); !strings.Contains(rec.Body.String(), `"id":"github","status":"connected"`) {
		t.Fatalf("list: %s", rec.Body)
	}
	// Now connected, connect opens the app's install page (state carried through).
	handoff, intent := f.startConnect(f.alice, `{}`)
	installURL := f.handoff(ab, handoff)
	if intent != "install" || !strings.HasSuffix(installURL.Path, "/apps/ton618-env/installations/new") {
		t.Fatalf("install url: %s %s", intent, installURL)
	}
	// The install round trip (setup URL) links again through alice's token only.
	installState := installURL.Query().Get("state")
	rec = f.get(ab, fmt.Sprintf("/api/integrations/github/callback?installation_id=%d&setup_action=install&state=%s", f.instAlice, installState))
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "connected=1") || !strings.Contains(loc, "installed=1") {
		t.Fatalf("setup callback: %s", loc)
	}
	// Repositories come from the installation token; the repo picker endpoint uses them too.
	rec = f.do("GET", "/api/integrations/github/repos?q=api", "", f.alice)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"fullName":"acme/api"`) || strings.Contains(rec.Body.String(), "acme/web") {
		t.Fatalf("repos: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/github/repos", "", f.bob)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"nameWithOwner":"acme/web"`) {
		t.Fatalf("workspace member repo picker: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/api/github/status", "", f.bob); !strings.Contains(rec.Body.String(), `"authenticated":true`) || !strings.Contains(rec.Body.String(), `"source":"app"`) {
		t.Fatalf("status: %s", rec.Body)
	}
	// Disconnect forgets the token; the workspace keeps its installation.
	if rec := f.do("DELETE", "/api/integrations/github/account", "", f.alice); rec.Code != 200 {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/api/integrations/github", "", f.alice); !strings.Contains(rec.Body.String(), `"account":null`) {
		t.Fatalf("after disconnect: %s", rec.Body)
	}
}

func TestIntegrationsGitHubCrossWorkspaceReposDenied(t *testing.T) {
	f := newIntegrationFixture(t)
	state, challenge, ab := f.connect(f.alice)
	f.authorize(ab, "alice-gh", state, challenge, "")
	if got := f.linked(f.wsA); len(got) != 1 {
		t.Fatalf("alice linked %v", got)
	}
	// Carol (another workspace) can't read alice's installation, by id or by listing.
	if rec := f.do("GET", fmt.Sprintf("/api/integrations/github/repos?installationId=%d", f.instAlice), "", f.carol); rec.Code != 404 {
		t.Fatalf("cross-workspace installation: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/api/integrations/github/repos", "", f.carol); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("cross-workspace listing: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/api/integrations/github", "", f.carol); strings.Contains(rec.Body.String(), "acme") {
		t.Fatalf("carol sees alice's installation: %s", rec.Body)
	}
	// Carol can't unlink it either (404, not 200), and sync never links it into her workspace.
	if rec := f.do("DELETE", fmt.Sprintf("/api/integrations/github/installations/%d", f.instAlice), "", f.carol); rec.Code != 404 {
		t.Fatalf("cross-workspace unlink: %d", rec.Code)
	}
	if rec := f.do("POST", "/api/integrations/github/sync", `{}`, f.carol); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"needsUserAuth":true`) {
		t.Fatalf("carol sync: %d %s", rec.Code, rec.Body)
	}
	if got := f.linked(f.wsB); len(got) != 0 {
		t.Fatalf("carol's workspace linked %v", got)
	}
	if got := f.linked(f.wsA); len(got) != 1 || got[0] != f.instAlice {
		t.Fatalf("alice's link must survive: %v", got)
	}
	// Carol connects her own account: only her installation joins her workspace.
	state, challenge, cb := f.connect(f.carol)
	f.authorize(cb, "carol-gh", state, challenge, "")
	if got := f.linked(f.wsB); len(got) != 1 || got[0] != f.instCarol {
		t.Fatalf("carol linked %v", got)
	}
	if rec := f.do("GET", "/api/integrations/github/repos", "", f.carol); strings.Contains(rec.Body.String(), "acme/") || !strings.Contains(rec.Body.String(), "carol-gh/notes") {
		t.Fatalf("carol repos: %s", rec.Body)
	}
}

func TestIntegrationsGitHubUnlinkNeedsAdmin(t *testing.T) {
	f := newIntegrationFixture(t)
	state, challenge, ab := f.connect(f.alice)
	f.authorize(ab, "alice-gh", state, challenge, "")
	path := fmt.Sprintf("/api/integrations/github/installations/%d", f.instAlice)
	if rec := f.do("DELETE", path, "", f.bob); rec.Code != 403 {
		t.Fatalf("member unlink: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/api/integrations/github", "", f.bob); !strings.Contains(rec.Body.String(), `"canManage":false`) {
		t.Fatalf("member canManage: %s", rec.Body)
	}
	if got := f.linked(f.wsA); len(got) != 1 {
		t.Fatalf("member must not unlink: %v", got)
	}
	if rec := f.do("DELETE", path, "", f.alice); rec.Code != 200 {
		t.Fatalf("owner unlink: %d %s", rec.Code, rec.Body)
	}
	if got := f.linked(f.wsA); len(got) != 0 {
		t.Fatalf("after unlink: %v", got)
	}
	if rec := f.do("DELETE", path, "", f.alice); rec.Code != 404 {
		t.Fatalf("second unlink: %d", rec.Code)
	}
}

func TestIntegrationsGitHubWebhook(t *testing.T) {
	f := newIntegrationFixture(t)
	state, challenge, ab := f.connect(f.alice)
	f.authorize(ab, "alice-gh", state, challenge, "")
	send := func(event, body, secret string) int {
		req := httptest.NewRequest("POST", "/api/webhooks/github", strings.NewReader(body))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("Content-Type", "application/json")
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		return rec.Code
	}
	suspend := fmt.Sprintf(`{"action":"suspend","installation":{"id":%d}}`, f.instAlice)
	if code := send("installation", suspend, "wrong-secret"); code != 401 {
		t.Fatalf("bad signature: %d", code)
	}
	if code := send("installation", suspend, f.webhook); code != 200 {
		t.Fatalf("suspend: %d", code)
	}
	rows, _ := f.store.ListGitHubInstallations(context.Background(), f.wsA)
	if len(rows) != 1 || rows[0].SuspendedAt == nil {
		t.Fatalf("suspended: %+v", rows)
	}
	if rec := f.do("GET", "/api/integrations", "", f.alice); !strings.Contains(rec.Body.String(), `"id":"github","status":"needs_reconnect"`) {
		// the only installation is suspended: the row asks for attention
		t.Fatalf("list after suspend: %s", rec.Body)
	}
	f.gh.mu.Lock()
	f.gh.deleted[f.instAlice] = true
	f.gh.mu.Unlock()
	if code := send("installation", fmt.Sprintf(`{"action":"deleted","installation":{"id":%d}}`, f.instAlice), f.webhook); code != 200 {
		t.Fatalf("deleted: %d", code)
	}
	if got := f.linked(f.wsA); len(got) != 0 {
		t.Fatalf("after uninstall: %v", got)
	}
}

func TestIntegrationsGitHubInstallAfterAuthorizeAndEnvApp(t *testing.T) {
	f := newIntegrationFixture(t)
	// Not connected yet, asked to install: authorize first, then GitHub's install page.
	handoff, intent := f.startConnect(f.alice, `{"intent":"install","returnTo":"/onboarding?step=5"}`)
	ab := &browser{session: f.alice}
	u := f.handoff(ab, handoff)
	if intent != "connect" || u.Path != "/login/oauth/authorize" {
		t.Fatalf("connect: %s %s", intent, u)
	}
	rec := f.authorize(ab, "alice-gh", u.Query().Get("state"), u.Query().Get("code_challenge"), "")
	next := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.Contains(next, "/apps/ton618-env/installations/new?state=") {
		t.Fatalf("continue to install: %d %s", rec.Code, next)
	}
	// Back from the install page in the same browser: the flow returns where it started.
	installState := strings.SplitN(next, "state=", 2)[1]
	rec = f.get(ab, fmt.Sprintf("/api/integrations/github/callback?installation_id=%d&setup_action=install&state=%s", f.instAlice, installState))
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "http://localhost:5178/onboarding?") || !strings.Contains(loc, "step=5") || !strings.Contains(loc, "installed=1") {
		t.Fatalf("return: %s", loc)
	}
	// The environment owns the app: no manifest registration or deletion from the API.
	if rec := f.do("POST", "/api/github-app/manifest", `{}`, f.alice); rec.Code != 403 && rec.Code != 409 {
		t.Fatalf("manifest with env app: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("DELETE", "/api/github-app", "", f.alice); rec.Code != 403 && rec.Code != 409 {
		t.Fatalf("delete env app: %d %s", rec.Code, rec.Body)
	}
	// The machine listener never serves integrations or the webhook.
	for _, p := range []string{"/api/integrations", "/api/integrations/github/callback", "/api/webhooks/github"} {
		if machinePathAllowed(p) {
			t.Errorf("machine listener allows %s", p)
		}
	}
}
