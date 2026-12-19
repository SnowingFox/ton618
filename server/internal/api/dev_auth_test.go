package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// devAuthTestConfig is a config dev auth accepts (loopback, jwt, not the live database).
func devAuthTestConfig(enabled bool) config.Config {
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.Addr = "127.0.0.1:18628"
	cfg.PublicURL = ""
	cfg.Env = ""
	cfg.DevAuth = enabled
	if config.DatabaseName(cfg.DatabaseURL) == config.LiveDatabaseName {
		// The guard refuses the live database by name; these tests only need the flag on.
		cfg.DatabaseURL = strings.Replace(cfg.DatabaseURL, "/ton618?", "/ton618_dev?", 1)
	}
	return cfg
}

type devAuthHarness struct {
	t      *testing.T
	store  *db.DB
	srv    *Server
	router http.Handler
	authSv *auth.Service
	mailer *captureMailer
}

func newDevAuthHarness(t *testing.T, store *db.DB, enabled bool) *devAuthHarness {
	t.Helper()
	cfg := devAuthTestConfig(enabled)
	if enabled && !cfg.DevAuthEnabled() {
		t.Fatalf("test config should enable dev auth: %v", cfg.DevAuthError())
	}
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{CSRFSecret: []byte("dev-auth-test-csrf-secret-000000")})
	authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, Billing: ledger, Ledger: ledger})
	mailer := &captureMailer{}
	srv.mailer = mailer
	srv.otpSvc = auth.NewOTPService(store, authSvc, mailer, kvMem)
	return &devAuthHarness{t: t, store: store, srv: srv, router: srv.Router(), authSv: authSvc, mailer: mailer}
}

type devReq struct {
	method, path string
	body         any
	cookies      []*http.Cookie
	csrf         string
	remote       string
	origin       string
	machine      bool
}

func (h *devAuthHarness) do(rq devReq) *httptest.ResponseRecorder {
	h.t.Helper()
	var buf bytes.Buffer
	if rq.body != nil {
		_ = json.NewEncoder(&buf).Encode(rq.body)
	}
	req := httptest.NewRequest(rq.method, rq.path, &buf)
	if rq.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.RemoteAddr = "127.0.0.1:50000"
	if rq.remote != "" {
		req.RemoteAddr = rq.remote
	}
	for _, c := range rq.cookies {
		req.AddCookie(c)
	}
	if rq.csrf != "" {
		req.Header.Set(auth.CSRFHeader, rq.csrf)
	}
	if rq.origin != "" {
		req.Header.Set("Origin", rq.origin)
	}
	rec := httptest.NewRecorder()
	if rq.machine {
		h.srv.MachineHandler(h.router).ServeHTTP(rec, req)
	} else {
		h.router.ServeHTTP(rec, req)
	}
	return rec
}

type devLoginResp struct {
	OK          bool   `json:"ok"`
	IsMock      bool   `json:"isMock"`
	Persona     string `json:"persona"`
	WorkspaceID string `json:"workspaceId"`
	CSRFToken   string `json:"csrfToken"`
	User        struct {
		ID          string `json:"id"`
		Email       string `json:"email"`
		Name        string `json:"name"`
		OnboardedAt string `json:"onboardedAt"`
	} `json:"user"`
}

func (h *devAuthHarness) login(body map[string]any) (devLoginResp, *http.Cookie) {
	h.t.Helper()
	rec := h.do(devReq{method: http.MethodPost, path: "/api/dev/auth/login", body: body})
	if rec.Code != http.StatusOK {
		h.t.Fatalf("dev login %v: %d %s", body, rec.Code, rec.Body)
	}
	if rec.Header().Get(MockSessionHeader) != "1" {
		h.t.Fatalf("dev login response lacks %s", MockSessionHeader)
	}
	var out devLoginResp
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		h.t.Fatal(err)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.MockSessionCookie {
			cookie = c
		}
		if c.Name == auth.SessionCookie && c.Value != "" {
			h.t.Fatalf("dev login must not set the real session cookie")
		}
	}
	if cookie == nil || !strings.HasPrefix(cookie.Value, auth.SessionPrefix) || !cookie.HttpOnly {
		h.t.Fatalf("dev login did not set an HttpOnly mock session cookie: %+v", cookie)
	}
	return out, cookie
}

type meResp struct {
	SignedIn                bool   `json:"signedIn"`
	IsMock                  bool   `json:"isMock"`
	Email                   string `json:"email"`
	OnboardedAt             string `json:"onboardedAt"`
	ActiveWorkspaceID       string `json:"activeWorkspaceId"`
	PendingInvitationsCount int    `json:"pendingInvitationsCount"`
	Role                    string `json:"role"`
	Workspaces              []struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	} `json:"workspaces"`
}

func (h *devAuthHarness) me(cookie *http.Cookie) (meResp, *httptest.ResponseRecorder) {
	h.t.Helper()
	rec := h.do(devReq{method: http.MethodGet, path: "/api/auth/me", cookies: []*http.Cookie{cookie}})
	var out meResp
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out, rec
}

func cleanupMockData(t *testing.T, store *db.DB) {
	t.Helper()
	if _, _, err := store.DeleteMockData(context.Background()); err != nil {
		t.Fatalf("DeleteMockData: %v", err)
	}
}

// TestDevAuthDisabledByDefault: without GALAXIA_DEV_AUTH the endpoints do not exist and
// /api/auth/providers reports devAuth false.
func TestDevAuthDisabledByDefault(t *testing.T) {
	store := openAPITestDB(t)
	h := newDevAuthHarness(t, store, false)
	for _, rq := range []devReq{
		{method: http.MethodGet, path: "/api/dev/auth/personas"},
		{method: http.MethodPost, path: "/api/dev/auth/login", body: map[string]any{"persona": "new-github"}},
		{method: http.MethodPost, path: "/api/dev/auth/reset-onboarding", body: map[string]any{}},
		{method: http.MethodPost, path: "/api/dev/auth/logout-all-mock", body: map[string]any{}},
		{method: http.MethodDelete, path: "/api/dev/auth/mock-data"},
	} {
		if rec := h.do(rq); rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s with dev auth off: %d %s, want 404", rq.method, rq.path, rec.Code, rec.Body)
		}
	}
	rec := h.do(devReq{method: http.MethodGet, path: "/api/auth/providers"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"devAuth":false`) {
		t.Fatalf("providers: %d %s", rec.Code, rec.Body)
	}

	// A refused configuration (e.g. local auth mode) is off too, even with GALAXIA_DEV_AUTH=1.
	cfg := devAuthTestConfig(true)
	cfg.AuthMode = "local"
	if NewServer(Dependencies{Config: cfg, DB: store}).devAuth {
		t.Fatal("dev auth must stay off for a configuration DevAuthError refuses")
	}
}

// TestDevAuthPersonasLoginAndSeeds covers the persona list, sign-in, reuse, fresh users, custom
// users with forced mock emails, and the per-persona seeds.
func TestDevAuthPersonasLoginAndSeeds(t *testing.T) {
	store := openAPITestDB(t)
	cleanupMockData(t, store)
	t.Cleanup(func() { cleanupMockData(t, store) })
	h := newDevAuthHarness(t, store, true)
	ctx := context.Background()

	rec := h.do(devReq{method: http.MethodGet, path: "/api/dev/auth/personas"})
	if rec.Code != http.StatusOK {
		t.Fatalf("personas: %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{"new-github", "new-google", "new-email", "onboarded-owner", "team-admin", "team-member", "out-of-credits", "invited"} {
		if !strings.Contains(rec.Body.String(), `"id":"`+id+`"`) {
			t.Fatalf("persona %s missing: %s", id, rec.Body)
		}
	}
	if rec := h.do(devReq{method: http.MethodGet, path: "/api/auth/providers"}); !strings.Contains(rec.Body.String(), `"devAuth":true`) {
		t.Fatalf("providers should report devAuth: %s", rec.Body)
	}

	// new-github: not onboarded, mock identity, isMock in /api/auth/me, mock header on responses.
	gh, ghCookie := h.login(map[string]any{"persona": "new-github"})
	if !gh.IsMock || gh.Persona != "new-github" || gh.CSRFToken == "" || gh.WorkspaceID == "" || gh.User.OnboardedAt != "" {
		t.Fatalf("new-github login: %+v", gh)
	}
	if gh.User.Email != "new-github@mock.galaxia.test" {
		t.Fatalf("persona email = %q", gh.User.Email)
	}
	me, meRec := h.me(ghCookie)
	if meRec.Code != http.StatusOK || !me.IsMock || !me.SignedIn || me.OnboardedAt != "" {
		t.Fatalf("me for mock user: %d %+v", meRec.Code, me)
	}
	if meRec.Header().Get(MockSessionHeader) != "1" {
		t.Fatal("responses to a mock session must carry X-Galaxia-Mock-Session: 1")
	}
	idents, _ := store.ListUserIdentities(ctx, gh.User.ID)
	if len(idents) != 1 || idents[0].Provider != "mock_github" {
		t.Fatalf("identities = %+v, want one mock_github", idents)
	}

	// Signing in again reuses the same user; fresh creates another one.
	again, _ := h.login(map[string]any{"persona": "new-github"})
	if again.User.ID != gh.User.ID {
		t.Fatalf("persona login should reuse the user: %s vs %s", again.User.ID, gh.User.ID)
	}
	fresh, _ := h.login(map[string]any{"persona": "new-github", "fresh": true})
	if fresh.User.ID == gh.User.ID || !strings.HasSuffix(fresh.User.Email, "@mock.galaxia.test") {
		t.Fatalf("fresh login should create a new mock user: %+v", fresh.User)
	}

	// Custom user: any email is forced into the mock domain.
	custom, _ := h.login(map[string]any{"provider": "google", "email": "Real.Person@gmail.com", "name": "Real Person", "onboarded": true})
	if custom.User.Email != "real.person@mock.galaxia.test" || custom.User.OnboardedAt == "" {
		t.Fatalf("custom login: %+v", custom.User)
	}

	// onboarded-owner: onboarded, personal workspace on free with balance.
	owner, ownerCookie := h.login(map[string]any{"persona": "onboarded-owner"})
	if owner.User.OnboardedAt == "" {
		t.Fatal("onboarded-owner should be onboarded")
	}
	acct, err := store.GetBillingAccount(ctx, owner.WorkspaceID)
	if err != nil || acct.PlanID != "free" || acct.BalanceMicros <= 0 {
		t.Fatalf("onboarded-owner billing: %+v %v", acct, err)
	}
	if me, _ := h.me(ownerCookie); me.ActiveWorkspaceID != owner.WorkspaceID || len(me.Workspaces) != 1 || me.Workspaces[0].Kind != "personal" {
		t.Fatalf("onboarded-owner me: %+v", me)
	}

	// out-of-credits: $0 balance.
	ooc, _ := h.login(map[string]any{"persona": "out-of-credits"})
	if acct, _ := store.GetBillingAccount(ctx, ooc.WorkspaceID); acct.BalanceMicros != 0 || acct.PlanID != "free" {
		t.Fatalf("out-of-credits billing: %+v", acct)
	}

	// team-admin and team-member share the mock team workspace.
	admin, _ := h.login(map[string]any{"persona": "team-admin"})
	member, _ := h.login(map[string]any{"persona": "team-member"})
	if admin.WorkspaceID != mockTeamWorkspaceID || member.WorkspaceID != mockTeamWorkspaceID {
		t.Fatalf("team personas should start in the mock team: %s %s", admin.WorkspaceID, member.WorkspaceID)
	}
	if role, _ := store.GetWorkspaceMemberRole(ctx, mockTeamWorkspaceID, admin.User.ID); role != "admin" {
		t.Fatalf("team-admin role = %q", role)
	}
	if role, _ := store.GetWorkspaceMemberRole(ctx, mockTeamWorkspaceID, member.User.ID); role != "member" {
		t.Fatalf("team-member role = %q", role)
	}

	// invited: pending invitation to the mock team, not onboarded.
	inv, invCookie := h.login(map[string]any{"persona": "invited"})
	if me, _ := h.me(invCookie); me.PendingInvitationsCount != 1 || me.OnboardedAt != "" {
		t.Fatalf("invited me: %+v", me)
	}
	if invs, _ := store.ListPendingInvitationsForEmail(ctx, inv.User.Email); len(invs) != 1 || invs[0].WorkspaceID != mockTeamWorkspaceID {
		t.Fatalf("invited invitations: %+v", invs)
	}

	// Reset onboarding (current mock user only, CSRF-protected).
	if rec := h.do(devReq{method: http.MethodPost, path: "/api/dev/auth/reset-onboarding", body: map[string]any{}, cookies: []*http.Cookie{ownerCookie}, csrf: "forged"}); rec.Code != http.StatusForbidden {
		t.Fatalf("reset-onboarding with forged CSRF: %d", rec.Code)
	}
	if rec := h.do(devReq{method: http.MethodPost, path: "/api/dev/auth/reset-onboarding", body: map[string]any{}, cookies: []*http.Cookie{ownerCookie}, csrf: owner.CSRFToken}); rec.Code != http.StatusOK {
		t.Fatalf("reset-onboarding: %d %s", rec.Code, rec.Body)
	}
	if me, _ := h.me(ownerCookie); me.OnboardedAt != "" {
		t.Fatalf("onboarding should be reset: %+v", me)
	}
	if rec := h.do(devReq{method: http.MethodPost, path: "/api/dev/auth/reset-onboarding", body: map[string]any{}}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("reset-onboarding without a session: %d", rec.Code)
	}

	// Cross-site pages cannot sign the browser in.
	if rec := h.do(devReq{method: http.MethodPost, path: "/api/dev/auth/login", body: map[string]any{"persona": "new-github"}, origin: "https://evil.example"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin dev login: %d, want 403", rec.Code)
	}
	// Only callers on this computer.
	if rec := h.do(devReq{method: http.MethodGet, path: "/api/dev/auth/personas", remote: "10.1.2.3:4444"}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback personas: %d, want 403", rec.Code)
	}
	// Never on the machine listener.
	if rec := h.do(devReq{method: http.MethodGet, path: "/api/dev/auth/personas", machine: true}); rec.Code != http.StatusNotFound {
		t.Fatalf("machine listener personas: %d, want 404", rec.Code)
	}

	// Log out every mock session.
	if rec := h.do(devReq{method: http.MethodPost, path: "/api/dev/auth/logout-all-mock", body: map[string]any{}}); rec.Code != http.StatusOK {
		t.Fatalf("logout-all-mock: %d %s", rec.Code, rec.Body)
	}
	if _, rec := h.me(ghCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mock session after logout-all-mock: %d, want 401", rec.Code)
	}

	// Clear all mock data.
	rec = h.do(devReq{method: http.MethodDelete, path: "/api/dev/auth/mock-data"})
	if rec.Code != http.StatusOK {
		t.Fatalf("delete mock data: %d %s", rec.Code, rec.Body)
	}
	var n int
	_ = store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_mock`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d mock users left", n)
	}
	_ = store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM workspaces WHERE is_mock OR id = $1`, mockTeamWorkspaceID).Scan(&n)
	if n != 0 {
		t.Fatalf("%d mock workspaces left", n)
	}
}

// TestDevAuthMockSessionsRejectedWhenDisabled: separation rule (a). A database that once held
// mock sessions (and mock users' API keys) never authenticates them on a server without dev auth.
func TestDevAuthMockSessionsRejectedWhenDisabled(t *testing.T) {
	store := openAPITestDB(t)
	cleanupMockData(t, store)
	t.Cleanup(func() { cleanupMockData(t, store) })
	on := newDevAuthHarness(t, store, true)
	login, cookie := on.login(map[string]any{"persona": "onboarded-owner"})
	if me, rec := on.me(cookie); rec.Code != http.StatusOK || !me.IsMock {
		t.Fatalf("mock session with dev auth on: %d %+v", rec.Code, me)
	}

	// The same database behind a server without dev auth.
	off := newDevAuthHarness(t, store, false)
	if _, rec := off.me(cookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mock cookie on a server without dev auth: %d %s, want 401", rec.Code, rec.Body)
	}
	// Smuggled as the real session cookie or as a bearer token: still refused.
	realCookie := &http.Cookie{Name: auth.SessionCookie, Value: cookie.Value}
	if _, rec := off.me(realCookie); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "mock") {
		t.Fatalf("mock session as galaxia_session without dev auth: %d %s, want 401", rec.Code, rec.Body)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set("Authorization", "Bearer "+cookie.Value)
	rec := httptest.NewRecorder()
	off.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("mock session as bearer without dev auth: %d, want 401", rec.Code)
	}
	if _, _, _, err := off.authSv.CreateMockSession(context.Background(), login.WorkspaceID, login.User.ID, "test"); err == nil {
		t.Fatal("CreateMockSession must fail without dev auth")
	}

	// An API key a mock user minted dies with dev auth too.
	key, err := on.authSv.CreateAPIKey(context.Background(), auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: login.WorkspaceID, UserID: login.User.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "mock key", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatalf("create mock user key: %v", err)
	}
	if _, err := on.authSv.ResolveToken(context.Background(), key.Secret); err != nil {
		t.Fatalf("mock user key with dev auth on: %v", err)
	}
	if _, err := off.authSv.ResolveToken(context.Background(), key.Secret); err == nil {
		t.Fatal("mock user's API key must be rejected without dev auth")
	}
}

// TestDevAuthRealFlowsRefuseMockDomain: separation rules (b) and (c).
func TestDevAuthRealFlowsRefuseMockDomain(t *testing.T) {
	store := openAPITestDB(t)
	cleanupMockData(t, store)
	t.Cleanup(func() { cleanupMockData(t, store) })
	h := newDevAuthHarness(t, store, true)
	ctx := context.Background()

	// (b) Email OTP refuses the reserved domain (start and verify).
	for _, path := range []string{"/api/auth/email/start", "/api/auth/email/verify"} {
		rec := h.do(devReq{method: http.MethodPost, path: path, body: map[string]any{"email": "Someone@Mock.Galaxia.Test", "code": "123456"}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("%s with a mock email: %d %s", path, rec.Code, rec.Body)
		}
	}
	if len(h.mailer.msgs) != 0 {
		t.Fatal("no code may be mailed to the mock domain")
	}
	// (b) Google and GitHub: the shared provisioning refuses mock emails and mock providers.
	if _, _, err := h.srv.findOrProvisionUserByIdentity(ctx, "google", "g-123", "eve@mock.galaxia.test", "Eve", "", true, nil, ""); err == nil {
		t.Fatal("Google sign-in with a mock email must be refused")
	}
	if _, _, err := h.srv.findOrProvisionUserByIdentity(ctx, "mock_google", "x", "eve@example.com", "Eve", "", true, nil, ""); err == nil {
		t.Fatal("a real flow must never use a mock provider")
	}
	if _, err := h.srv.admitGitHubUser(ctx, githubapp.GitHubUser{ID: 987654321, Login: "eve", Email: "eve@mock.galaxia.test"}, "", true); err == nil {
		t.Fatal("GitHub sign-in with a mock email must be refused")
	}

	// (c) A real identity can never be linked to a mock user: a real Google sign-in whose
	// identity row points at a mock user is refused, and the database refuses the link itself.
	mock, _ := h.login(map[string]any{"persona": "new-google"})
	if _, err := store.UpsertUserIdentity(ctx, db.UserIdentityRow{UserID: mock.User.ID, Provider: "google", ProviderUserID: "real-google-sub-" + randomHex(4), Email: mock.User.Email}); err == nil {
		t.Fatal("the database must refuse a real identity on a mock user")
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE users SET github_id = 424242 WHERE id = $1`, mock.User.ID); err == nil {
		t.Fatal("the database must refuse a GitHub link on a mock user")
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE users SET email = 'renamed@example.com' WHERE id = $1`, mock.User.ID); err == nil {
		t.Fatal("a mock user can never leave the mock domain")
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE users SET email = 'x@mock.galaxia.test' WHERE id = $1`, db.DefaultUserID); err == nil {
		t.Fatal("a real user can never move into the mock domain")
	}
	// And a mock identity never attaches to a real user.
	if _, err := store.UpsertUserIdentity(ctx, db.UserIdentityRow{UserID: db.DefaultUserID, Provider: "mock_email", ProviderUserID: "x-" + randomHex(4), Email: "x@mock.galaxia.test"}); err == nil {
		t.Fatal("the database must refuse a mock identity on a real user")
	}
	// Dev login never takes over a real user (the mock domain is forced, so it cannot even ask).
	real, _ := h.login(map[string]any{"provider": "email", "email": db.DefaultUserEmail})
	if real.User.ID == db.DefaultUserID || real.User.Email != "local@mock.galaxia.test" {
		t.Fatalf("dev login with a real email must map to a mock user: %+v", real.User)
	}

	// Clearing mock data leaves real users alone.
	if _, _, err := store.DeleteMockData(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetUser(ctx, db.DefaultUserID); err != nil {
		t.Fatalf("real local owner must survive DeleteMockData: %v", err)
	}
}

func TestForceMockEmail(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"alice@example.com", ""}:   "alice@mock.galaxia.test",
		{"Bob", ""}:                 "bob@mock.galaxia.test",
		{"", "Carol Danvers"}:       "carol-danvers@mock.galaxia.test",
		{"", ""}:                    "mock-user@mock.galaxia.test",
		{"x@mock.galaxia.test", ""}: "x@mock.galaxia.test",
		{"../../etc@evil.com", ""}:  "etc@mock.galaxia.test",
		{"a+b@c.d", ""}:             "a+b@mock.galaxia.test",
	} {
		if got := ForceMockEmail(in[0], in[1]); got != want {
			t.Fatalf("ForceMockEmail(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
		if !config.IsMockEmail(ForceMockEmail(in[0], in[1])) {
			t.Fatalf("ForceMockEmail(%q) left the mock domain", in[0])
		}
	}
}
