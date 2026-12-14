package githubapp_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func openDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unreachable: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return store
}

func newKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

func TestAppJWTVerifiesWithPublicKey(t *testing.T) {
	k, pemText := newKey(t)
	parsed, err := githubapp.ParsePrivateKey([]byte(pemText))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	tok, err := githubapp.SignAppJWT(parsed, "Iv1.abc", now)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := githubapp.VerifyAppJWT(&k.PublicKey, tok)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if claims["iss"] != "Iv1.abc" || claims["iat"].(float64) != float64(now.Unix()-60) || claims["exp"].(float64) != float64(now.Add(9*time.Minute).Unix()) {
		t.Fatalf("claims = %v", claims)
	}
	other, _ := newKey(t)
	if _, err := githubapp.VerifyAppJWT(&other.PublicKey, tok); err == nil {
		t.Fatal("a JWT must not verify with another key")
	}
}

func TestBuildManifest(t *testing.T) {
	form, err := githubapp.BuildManifest(githubapp.ManifestInput{}, "https://github.com", "a1b2c3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(form.PostURL, "https://github.com/settings/apps/new?state=") || !strings.HasSuffix(form.PostURL, form.State) || len(form.State) != 32 {
		t.Fatalf("post url %q state %q", form.PostURL, form.State)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(form.Manifest), &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "ton618-a1b2c3", "url": "http://localhost:5178",
		"redirect_url": "http://localhost:5178/settings/github-app/callback",
		"setup_url":    "http://localhost:5178/api/integrations/github/callback",
		"public":       true, "setup_on_update": true, "request_oauth_on_install": false,
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
	if cb := m["callback_urls"].([]any); len(cb) != 1 || cb[0] != "http://localhost:5178/api/auth/github/callback" {
		t.Errorf("callback_urls = %v", cb)
	}
	if hook := m["hook_attributes"].(map[string]any); hook["active"] != false {
		t.Errorf("webhooks must be off locally: %v", hook)
	}
	perms := m["default_permissions"].(map[string]any)
	for k, v := range map[string]string{"contents": "write", "pull_requests": "write", "issues": "write", "metadata": "read",
		"actions": "read", "checks": "read", "statuses": "write", "workflows": "write", "members": "read", "email_addresses": "read"} {
		if perms[k] != v {
			t.Errorf("permission %s = %v, want %s", k, perms[k], v)
		}
	}
	if ev := m["default_events"].([]any); len(ev) != 0 {
		t.Errorf("default_events = %v", ev)
	}

	org, err := githubapp.BuildManifest(githubapp.ManifestInput{Org: "acme", BaseURL: "http://localhost:5189/", Name: "my ton"}, "https://github.com", "x")
	if err != nil || !strings.HasPrefix(org.PostURL, "https://github.com/organizations/acme/settings/apps/new?state=") || org.Parsed.Name != "my ton" || org.Parsed.RedirectURL != "http://localhost:5189/settings/github-app/callback" {
		t.Fatalf("org manifest: %+v %v", org, err)
	}
	for _, bad := range []githubapp.ManifestInput{{Org: "a/b"}, {BaseURL: "ftp://x"}, {BaseURL: "http://x/path"}, {Name: "bad/name"}} {
		if _, err := githubapp.BuildManifest(bad, "https://github.com", "x"); err == nil {
			t.Errorf("want an error for %+v", bad)
		}
	}
}

// fakeGitHub serves the endpoints the platform calls.
type fakeGitHub struct {
	t          *testing.T
	pub        *rsa.PublicKey
	pem        string
	mu         sync.Mutex
	tokenCalls atomic.Int32
	tokenBody  []map[string]any
	refreshes  atomic.Int32
	refreshErr string
	installs   []map[string]any
	selected   []string
}

func (f *fakeGitHub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /app-manifests/{code}/conversions", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("code") != "good-code" {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 123, "slug": "ton618-abc", "name": "ton618-abc", "owner": map[string]any{"login": "SnowingFox", "type": "User"},
			"html_url": "https://github.com/apps/ton618-abc", "client_id": "Iv1.client", "client_secret": "CLIENT-SECRET-PLAINTEXT",
			"webhook_secret": "WEBHOOK-SECRET-PLAINTEXT", "pem": f.pem,
			"permissions": map[string]string{"contents": "write", "metadata": "read", "workflows": "write"},
		})
	})
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		if _, err := githubapp.VerifyAppJWT(f.pub, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err != nil {
			w.WriteHeader(401)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.tokenBody = append(f.tokenBody, body)
		f.mu.Unlock()
		n := f.tokenCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": fmt.Sprintf("ghs_inst_%d", n), "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	})
	mux.HandleFunc("GET /app/installations", func(w http.ResponseWriter, r *http.Request) {
		if _, err := githubapp.VerifyAppJWT(f.pub, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err != nil {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(f.installs)
	})
	mux.HandleFunc("GET /installation/repositories", func(w http.ResponseWriter, r *http.Request) {
		repos := []map[string]any{}
		for _, r := range f.selected {
			repos = append(repos, map[string]any{"full_name": r})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(repos), "repositories": repos})
	})
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_secret") != "CLIENT-SECRET-PLAINTEXT" {
			_, _ = io.WriteString(w, `{"error":"incorrect_client_credentials"}`)
			return
		}
		switch {
		case r.Form.Get("grant_type") == "refresh_token":
			f.refreshes.Add(1)
			if f.refreshErr != "" {
				_, _ = io.WriteString(w, `{"error":"`+f.refreshErr+`"}`)
				return
			}
			_, _ = io.WriteString(w, `{"access_token":"ghu_refreshed","refresh_token":"ghr_new","expires_in":28800,"refresh_token_expires_in":15897600}`)
		case r.Form.Get("code") == "oauth-code":
			_, _ = io.WriteString(w, `{"access_token":"ghu_first","refresh_token":"ghr_first","expires_in":28800,"refresh_token_expires_in":15897600}`)
		default:
			_, _ = io.WriteString(w, `{"error":"bad_verification_code"}`)
		}
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":42,"login":"octo","name":"Octo Cat","avatar_url":"https://avatars/42"}`)
	})
	return mux
}

type platformFixture struct {
	store *db.DB
	gh    *fakeGitHub
	p     *githubapp.Platform
	ws    string
	clock *time.Time
}

func newPlatform(t *testing.T) *platformFixture {
	t.Helper()
	store := openDB(t)
	ctx := context.Background()
	// The platform app is one per server: isolate by clearing it around the test.
	_ = store.DeleteGitHubApp(ctx)
	t.Cleanup(func() { _ = store.DeleteGitHubApp(context.Background()) })
	ws := "gha-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws) })
	k, pemText := newKey(t)
	gh := &fakeGitHub{t: t, pub: &k.PublicKey, pem: pemText}
	srv := httptest.NewServer(gh.handler())
	t.Cleanup(srv.Close)
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	f := &platformFixture{store: store, gh: gh, ws: ws, clock: &now}
	f.p = githubapp.New(githubapp.Options{DB: store, Secrets: box, APIBaseURL: srv.URL, WebBaseURL: srv.URL, Now: func() time.Time { return *f.clock }})
	return f
}

func TestCompleteManifestStoresSealedSecrets(t *testing.T) {
	f := newPlatform(t)
	ctx := context.Background()
	if _, err := f.p.CompleteManifest(ctx, "bad-code", "local-owner", ""); !githubapp.IsStatus(err, 404) {
		t.Fatalf("bad code: %v", err)
	}
	info, err := f.p.CompleteManifest(ctx, "good-code", "local-owner", "http://localhost:5178")
	if err != nil {
		t.Fatal(err)
	}
	if info.AppID != 123 || info.Slug != "ton618-abc" || info.Owner != "SnowingFox" || info.InstallURL != f.p.WebBaseURL()+"/apps/ton618-abc/installations/new" {
		t.Fatalf("info = %+v", info)
	}
	raw, _ := json.Marshal(info)
	if bytes.Contains(raw, []byte("SECRET")) || bytes.Contains(raw, []byte("PRIVATE KEY")) {
		t.Fatalf("AppInfo leaks a secret: %s", raw)
	}
	var cs, ws, pk []byte
	if err := f.store.Pool().QueryRow(ctx, `SELECT client_secret_enc, webhook_secret_enc, private_key_enc FROM github_apps`).Scan(&cs, &ws, &pk); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"client secret": cs, "webhook secret": ws, "private key": pk} {
		if len(b) == 0 || bytes.Contains(b, []byte("PLAINTEXT")) || bytes.Contains(b, []byte("BEGIN RSA")) {
			t.Fatalf("%s is not encrypted at rest", name)
		}
	}
	// A fresh platform (server restart) opens the sealed key and signs JWTs.
	again := githubapp.New(githubapp.Options{DB: f.store, Secrets: mustBox(t), APIBaseURL: "http://unused", Now: time.Now})
	jwt, err := again.AppJWT(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := githubapp.VerifyAppJWT(f.gh.pub, jwt); err != nil {
		t.Fatalf("restart JWT: %v", err)
	}
	if _, err := f.p.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.App(ctx); !errors.Is(err, githubapp.ErrNotConfigured) {
		t.Fatalf("after delete: %v", err)
	}
}

func mustBox(t *testing.T) *grants.SecretBox {
	b, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TON-117: on a multi-tenant (jwt) server with a manifest-registered app, a sync never copies
// the app's whole installation list (every tenant's) into the caller's workspace, and a repo
// token miss doesn't either.
func TestMultiTenantSyncNeverLinksTheAppsInstallations(t *testing.T) {
	f := newPlatform(t)
	ctx := context.Background()
	if _, err := f.p.CompleteManifest(ctx, "good-code", "u", ""); err != nil {
		t.Fatal(err)
	}
	f.gh.installs = []map[string]any{
		{"id": 7, "account": map[string]any{"login": "acme", "id": 9, "type": "Organization"}, "repository_selection": "all"},
	}
	srvURL := f.p.WebBaseURL()
	mt := githubapp.New(githubapp.Options{DB: f.store, Secrets: mustBox(t), APIBaseURL: srvURL, WebBaseURL: srvURL, MultiTenant: true, Now: time.Now})
	if _, err := mt.SyncInstallations(ctx, f.ws); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mt.RepoToken(ctx, f.ws, "acme/api", false); err == nil {
		t.Fatal("a repo token through an installation the workspace never linked")
	}
	rows, err := f.store.ListGitHubInstallations(ctx, f.ws)
	if err != nil || len(rows) != 0 {
		t.Fatalf("multi-tenant sync linked %d installations (%v)", len(rows), err)
	}
	// Single-tenant (local) servers keep linking the app's installations.
	if _, err := f.p.SyncInstallations(ctx, f.ws); err != nil {
		t.Fatal(err)
	}
	if rows, _ := f.store.ListGitHubInstallations(ctx, f.ws); len(rows) != 1 {
		t.Fatalf("single-tenant sync: %d rows", len(rows))
	}
}

func TestInstallationTokensScopedAndCached(t *testing.T) {
	f := newPlatform(t)
	ctx := context.Background()
	if _, _, err := f.p.RepoToken(ctx, f.ws, "acme/api", false); !errors.Is(err, githubapp.ErrNotConfigured) {
		t.Fatalf("no app: %v", err)
	}
	if _, err := f.p.CompleteManifest(ctx, "good-code", "u", ""); err != nil {
		t.Fatal(err)
	}
	f.gh.installs = []map[string]any{
		{"id": 7, "account": map[string]any{"login": "acme", "id": 9, "type": "Organization"}, "repository_selection": "selected"},
		{"id": 8, "account": map[string]any{"login": "octo", "id": 42, "type": "User"}, "repository_selection": "all"},
	}
	f.gh.selected = []string{"acme/api"}

	// Read: one repository, read-only permissions (workflows dropped).
	tok, inst, err := f.p.RepoToken(ctx, f.ws, "acme/api", false)
	if err != nil || inst != 7 || !strings.HasPrefix(tok.Value, "ghs_inst_") {
		t.Fatalf("RepoToken: %+v %d %v", tok, inst, err)
	}
	f.gh.mu.Lock()
	last := f.gh.tokenBody[len(f.gh.tokenBody)-1]
	f.gh.mu.Unlock()
	if fmt.Sprint(last["repositories"]) != "[api]" || fmt.Sprint(last["permissions"]) != "map[contents:read metadata:read]" {
		t.Fatalf("token request body = %v", last)
	}
	calls := f.gh.tokenCalls.Load()
	again, _, err := f.p.RepoToken(ctx, f.ws, "acme/api", false)
	if err != nil || again.Value != tok.Value || f.gh.tokenCalls.Load() != calls {
		t.Fatalf("second read must reuse the cached token (calls %d→%d)", calls, f.gh.tokenCalls.Load())
	}
	// 56 minutes later the token is inside the 5 minute margin: a new one is minted.
	*f.clock = f.clock.Add(56 * time.Minute)
	if fresh, _, err := f.p.RepoToken(ctx, f.ws, "acme/api", false); err != nil || fresh.Value == tok.Value {
		t.Fatalf("expiring token must be replaced: %v", err)
	}
	// Write: no permissions narrowing; separate cache entry.
	if _, _, err := f.p.RepoToken(ctx, f.ws, "acme/api", true); err != nil {
		t.Fatal(err)
	}
	f.gh.mu.Lock()
	last = f.gh.tokenBody[len(f.gh.tokenBody)-1]
	f.gh.mu.Unlock()
	// TON-123: a write token is least privilege: contents (and PRs/issues when the app has
	// them), never workflows, which could exfiltrate Actions secrets.
	if fmt.Sprint(last["permissions"]) != "map[contents:write metadata:read]" {
		t.Fatalf("write token permissions = %v, want contents:write metadata:read (no workflows)", last["permissions"])
	}
	// "all" installation covers any repo of the account; an unselected repo of acme isn't.
	if _, inst, err := f.p.RepoToken(ctx, f.ws, "octo/anything", false); err != nil || inst != 8 {
		t.Fatalf("all-repos installation: %d %v", inst, err)
	}
	if _, _, err := f.p.RepoToken(ctx, f.ws, "acme/other", false); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unselected repo: %v", err)
	}
	// The broker adapter maps "nothing applies" to grants.ErrNoAccount.
	if _, _, _, err := (githubapp.BrokerSource{P: f.p}).RepoToken(ctx, f.ws, "nobody/x", false); !errors.Is(err, grants.ErrNoAccount) {
		t.Fatalf("adapter: %v", err)
	}
	// Installations became github_app connector accounts.
	accts, _ := f.store.ListConnectorAccounts(ctx, f.ws, "github")
	labels := []string{}
	for _, a := range accts {
		labels = append(labels, a.AccountLabel+"/"+a.Source)
	}
	if strings.Join(labels, ",") != "app:acme/github_app,app:octo/github_app" {
		t.Fatalf("accounts = %v", labels)
	}
}

func TestUserTokenRefresh(t *testing.T) {
	f := newPlatform(t)
	ctx := context.Background()
	if _, err := f.p.CompleteManifest(ctx, "good-code", "u", ""); err != nil {
		t.Fatal(err)
	}
	authURL, err := f.p.AuthorizeURL(ctx, "http://localhost:5178/api/auth/github/callback", "st", "verifier-verifier-verifier-verifier-verifier")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if u.Path != "/login/oauth/authorize" || q.Get("client_id") != "Iv1.client" || q.Get("state") != "st" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") != githubapp.PKCEChallenge("verifier-verifier-verifier-verifier-verifier") || q.Get("redirect_uri") != "http://localhost:5178/api/auth/github/callback" {
		t.Fatalf("authorize url = %s", authURL)
	}
	if _, err := f.p.ExchangeCode(ctx, "wrong", "r", "v"); err == nil || !strings.Contains(err.Error(), "bad_verification_code") {
		t.Fatalf("bad code: %v", err)
	}
	tok, err := f.p.ExchangeCode(ctx, "oauth-code", "r", "v")
	if err != nil || tok.AccessToken != "ghu_first" || tok.ExpiresAt == nil || tok.RefreshExpiresAt == nil {
		t.Fatalf("exchange: %+v %v", tok, err)
	}
	userID := "local-owner-" + f.ws
	if _, err := f.store.Pool().Exec(ctx, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'x', 'owner')`, userID, f.ws, userID+"@x"); err != nil {
		t.Fatal(err)
	}
	who := githubapp.GitHubUser{ID: 42, Login: "octo"}
	if err := f.p.SaveUserToken(ctx, f.ws, userID, who, tok); err != nil {
		t.Fatal(err)
	}
	var enc []byte
	_ = f.store.Pool().QueryRow(ctx, `SELECT access_token_enc FROM user_github_tokens WHERE user_id = $1`, userID).Scan(&enc)
	if bytes.Contains(enc, []byte("ghu_first")) {
		t.Fatal("user token stored in plaintext")
	}
	got, _, err := f.p.UserAccessToken(ctx, f.ws, userID)
	if err != nil || got.Value != "ghu_first" || f.gh.refreshes.Load() != 0 {
		t.Fatalf("fresh token: %+v %v", got, err)
	}
	// 7h56m later: inside the refresh margin → refreshed and stored.
	*f.clock = f.clock.Add(7*time.Hour + 56*time.Minute)
	got, _, err = f.p.UserAccessToken(ctx, f.ws, userID)
	if err != nil || got.Value != "ghu_refreshed" || f.gh.refreshes.Load() != 1 {
		t.Fatalf("refresh: %+v %v (refreshes %d)", got, err, f.gh.refreshes.Load())
	}
	got, _, _ = f.p.UserAccessToken(ctx, f.ws, userID)
	if got.Value != "ghu_refreshed" || f.gh.refreshes.Load() != 1 {
		t.Fatal("the refreshed token must be reused")
	}
	// A rejected refresh token: re-authorize, and the account needs reconnecting.
	*f.clock = f.clock.Add(9 * time.Hour)
	f.gh.refreshErr = "bad_refresh_token"
	if _, _, err := f.p.UserAccessToken(ctx, f.ws, userID); !errors.Is(err, githubapp.ErrReauthorize) {
		t.Fatalf("want ErrReauthorize, got %v", err)
	}
	if _, _, _, _, err := (githubapp.BrokerSource{P: f.p}).UserToken(ctx, f.ws, userID); !errors.Is(err, grants.ErrNoAccount) {
		t.Fatalf("adapter: %v", err)
	}
	accts, _ := f.store.ListConnectorAccounts(ctx, f.ws, "github")
	if len(accts) != 1 || accts[0].AccountLabel != "user:octo" || accts[0].Status != "needs_reconnect" || accts[0].OwnerUserID != userID {
		t.Fatalf("user account = %+v", accts)
	}
	if _, _, err := f.p.UserAccessToken(ctx, f.ws, "nobody"); !errors.Is(err, githubapp.ErrNoUserToken) {
		t.Fatalf("unknown user: %v", err)
	}
}
