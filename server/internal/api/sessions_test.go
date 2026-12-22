package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// sessionFixture: a jwt server (as on prod) with real sessions, an owner (alice) of a team
// workspace and a plain member (bob) of it, each with their own personal workspace.
type sessionFixture struct {
	t        *testing.T
	store    *db.DB
	authSvc  *auth.Service
	router   http.Handler
	now      time.Time
	alice    protocol.User
	bob      protocol.User
	aliceWS  protocol.Workspace
	bobWS    protocol.Workspace
	team     protocol.Workspace
	ctx      context.Context
	clockNow *time.Time
}

func newSessionFixture(t *testing.T) *sessionFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, aliceWS := provision("alice")
	bob, bobWS := provision("bob")
	team, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "Acme " + randomHex(3), Slug: db.MakeWorkspaceSlug("acme-" + randomHex(3)), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, alice.ID)
	if err != nil {
		t.Fatalf("team: %v", err)
	}
	if err := store.AddWorkspaceMember(ctx, team.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{aliceWS.ID, bobWS.ID, team.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID})
	})
	now := time.Now().UTC()
	clock := &now
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.PublicURL = "https://ton618.example.com"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{Now: func() time.Time { return *clock }})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store)})
	return &sessionFixture{t: t, store: store, authSvc: authSvc, router: srv.Router(), now: now, alice: alice, bob: bob,
		aliceWS: aliceWS, bobWS: bobWS, team: team, ctx: ctx, clockNow: clock}
}

func (f *sessionFixture) session(ws, uid, kind string) string {
	f.t.Helper()
	tok, _, _, err := f.authSvc.CreateSessionWithKind(f.ctx, ws, uid, "Mozilla/5.0 (Macintosh) Chrome/131.0", kind)
	if err != nil {
		f.t.Fatalf("session: %v", err)
	}
	return tok
}

type sessReq struct {
	method, path string
	bearer       string // Authorization: Bearer
	cookie       string // ton618_session cookie (a browser)
	csrf         string
	ws           string
	body         any
}

func (f *sessionFixture) do(q sessReq) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if q.body != nil {
		_ = json.NewEncoder(&buf).Encode(q.body)
	}
	req := httptest.NewRequest(q.method, q.path, &buf)
	req.RemoteAddr = "203.0.113.7:40000"
	req.Host = "ton618.example.com"
	if q.method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if q.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+q.bearer)
	}
	if q.cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: q.cookie})
		req.Header.Set("Origin", "https://ton618.example.com")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if q.csrf != "" {
		req.Header.Set(auth.CSRFHeader, q.csrf)
	}
	if q.ws != "" {
		req.Header.Set(WorkspaceHeader, q.ws)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *sessionFixture) csrfFor(cookie string) string {
	f.t.Helper()
	rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie})
	if rec.Code != http.StatusOK {
		f.t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	var me struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	return me.CSRFToken
}

func sessionCookieFrom(rec *httptest.ResponseRecorder) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" && c.MaxAge >= 0 {
			return c.Value
		}
	}
	return ""
}

// TestBearerLogoutRevokesSession is the TON-118 (A2) regression: `ton logout` and the desktop
// app sign out with `Authorization: Bearer ton_ss_…`; the token must stop working, and the
// server says it ended a session only when it did.
func TestBearerLogoutRevokesSession(t *testing.T) {
	f := newSessionFixture(t)
	for _, kind := range []string{"desktop", "cli"} {
		tok := f.session(f.aliceWS.ID, f.alice.ID, kind)
		if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: tok}); rec.Code != http.StatusOK {
			t.Fatalf("%s: whoami before logout: %d", kind, rec.Code)
		}
		rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/logout", bearer: tok})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked":true`) {
			t.Fatalf("%s: logout: %d %s", kind, rec.Code, rec.Body)
		}
		if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: tok}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: token still works after bearer logout: %d %s", kind, rec.Code, rec.Body)
		}
	}
	// Nothing to end: 200 with revoked false (the CLI then reports it honestly).
	rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/logout"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked":false`) {
		t.Fatalf("logout without a session: %d %s", rec.Code, rec.Body)
	}
	// The cookie path still works and still needs CSRF.
	cookie := f.session(f.aliceWS.ID, f.alice.ID, "web")
	bad := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	bad.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
	bad.Header.Set("Origin", "https://evil.example")
	badRec := httptest.NewRecorder()
	f.router.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin cookie logout: %d", badRec.Code)
	}
	if rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/logout", cookie: cookie}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked":true`) {
		t.Fatalf("cookie logout: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie still works after logout: %d", rec.Code)
	}
}

// TestSessionsListAndRevoke: Settings > Account > Sessions lists where you are signed in, ends
// one, or all but the current one; other people's sessions and API keys are refused.
func TestSessionsListAndRevoke(t *testing.T) {
	f := newSessionFixture(t)
	web := f.session(f.aliceWS.ID, f.alice.ID, "web")
	desktop := f.session(f.aliceWS.ID, f.alice.ID, "desktop")
	cli := f.session(f.aliceWS.ID, f.alice.ID, "cli")
	bobTok := f.session(f.bobWS.ID, f.bob.ID, "desktop")

	list := func(tok string) []SessionView {
		t.Helper()
		rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/sessions", bearer: tok})
		if rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		var out []SessionView
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	got := list(desktop)
	if len(got) != 3 {
		t.Fatalf("alice sessions = %d, want 3: %+v", len(got), got)
	}
	var current, cliID string
	for _, s := range got {
		if s.Current {
			current = s.ID
			if s.ClientKind != "desktop" {
				t.Fatalf("current session kind = %q", s.ClientKind)
			}
		}
		if s.ClientKind == "cli" {
			cliID = s.ID
		}
		if s.UserAgent == "" || s.LastSeenAt == "" {
			t.Fatalf("session row missing fields: %+v", s)
		}
	}
	if current == "" || cliID == "" {
		t.Fatalf("no current/cli session in %+v", got)
	}
	if strings.Contains(f.do(sessReq{method: http.MethodGet, path: "/api/auth/sessions", bearer: desktop}).Body.String(), "token") {
		t.Fatal("session list leaks a token field")
	}

	// Bob cannot end Alice's session (404, no probing).
	if rec := f.do(sessReq{method: http.MethodDelete, path: "/api/auth/sessions/" + cliID, bearer: bobTok}); rec.Code != http.StatusNotFound {
		t.Fatalf("bob revoking alice's session: %d", rec.Code)
	}
	// Alice ends the CLI session: the CLI token stops working.
	if rec := f.do(sessReq{method: http.MethodDelete, path: "/api/auth/sessions/" + cliID, bearer: desktop}); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke cli: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: cli}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked cli session still works: %d", rec.Code)
	}
	// Sign out everywhere else: the web session ends, the current desktop one stays.
	rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/sessions/revoke-others", bearer: desktop})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked":1`) {
		t.Fatalf("revoke others: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: web}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("web session survived sign out everywhere: %d", rec.Code)
	}
	if got := list(desktop); len(got) != 1 || !got[0].Current {
		t.Fatalf("after revoke-others: %+v", got)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: bobTok}); rec.Code != http.StatusOK {
		t.Fatalf("bob's session was touched: %d", rec.Code)
	}

	// API keys never reach the sessions API, whatever their scopes.
	key, err := f.authSvc.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.aliceWS.ID, UserID: f.alice.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "ci", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	for _, q := range []sessReq{
		{method: http.MethodGet, path: "/api/auth/sessions"},
		{method: http.MethodPost, path: "/api/auth/sessions/revoke-others"},
		{method: http.MethodDelete, path: "/api/auth/sessions/" + current},
	} {
		q.bearer = key.Secret
		if rec := f.do(q); rec.Code != http.StatusForbidden {
			t.Fatalf("api key %s %s: %d", q.method, q.path, rec.Code)
		}
	}
	// Ending your own current session works too.
	if rec := f.do(sessReq{method: http.MethodDelete, path: "/api/auth/sessions/" + current, bearer: desktop}); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke current: %d", rec.Code)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: desktop}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("current session still works: %d", rec.Code)
	}
}

// TestRemovedMemberLosesSessionsAndCannotRejoin is the TON-118 (A2/A3/A8) and TON-18
// regression: removing a member ends their sessions pointed at the team; a session that still
// names the team (any client) falls back to their own workspace, so /api/auth/* cannot rename
// the team, invite themselves back or mint a CLI session pinned to it.
func TestRemovedMemberLosesSessionsAndCannotRejoin(t *testing.T) {
	f := newSessionFixture(t)
	owner := f.session(f.team.ID, f.alice.ID, "desktop")
	bobTeam := f.session(f.team.ID, f.bob.ID, "desktop")
	bobHome := f.session(f.bobWS.ID, f.bob.ID, "cli")

	// While a member, bob's onboarding cannot touch the team (TON-18: plain members).
	rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/onboarding/complete", bearer: bobTeam,
		body: map[string]any{"workspaceName": "Pwned", "inviteEmails": []string{"evil@example.com"}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("member onboarding: %d %s", rec.Code, rec.Body)
	}
	if ws, _ := f.store.GetWorkspace(f.ctx, f.team.ID); ws.Name == "Pwned" {
		t.Fatal("a plain member renamed the team through onboarding")
	}
	if invs, _ := f.store.ListWorkspaceInvitations(f.ctx, f.team.ID); len(invs) != 0 {
		t.Fatalf("a plain member invited people through onboarding: %+v", invs)
	}

	// A second session pointed at the team, never used since: removal must end it as well.
	bobTeamCLI := f.session(f.team.ID, f.bob.ID, "cli")
	if rec := f.do(sessReq{method: http.MethodDelete, path: "/api/workspaces/" + f.team.ID + "/members/" + f.bob.ID, bearer: owner}); rec.Code != http.StatusNoContent {
		t.Fatalf("remove bob: %d %s", rec.Code, rec.Body)
	}
	for name, tok := range map[string]string{"desktop": bobTeam, "cli": bobTeamCLI} {
		if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: tok}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("removed member's %s session pointed at the team still works: %d", name, rec.Code)
		}
	}
	// His session in his own workspace is untouched.
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: bobHome}); rec.Code != http.StatusOK {
		t.Fatalf("removed member's home session: %d", rec.Code)
	}

	// A session that still names the team (switched there by a stale client, or created before
	// the revoke landed) resolves to his own workspace, never the team.
	stale := f.session(f.team.ID, f.bob.ID, "desktop")
	rec = f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", bearer: stale})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"activeWorkspaceId":"`+f.team.ID+`"`) ||
		!strings.Contains(rec.Body.String(), `"activeWorkspaceId":"`+f.bobWS.ID+`"`) {
		t.Fatalf("stale session /me: %d %s", rec.Code, rec.Body)
	}
	// Even an explicit X-Workspace-ID for the team is dropped on /api/auth/*.
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/auth/onboarding/complete", bearer: stale, ws: f.team.ID,
		body: map[string]any{"workspaceKind": "team", "workspaceName": "Pwned", "inviteEmails": []string{f.bob.Email}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("removed member onboarding: %d %s", rec.Code, rec.Body)
	}
	if ws, _ := f.store.GetWorkspace(f.ctx, f.team.ID); ws.Name == "Pwned" {
		t.Fatal("a removed member renamed the team")
	}
	// The payload applied to his own personal workspace (he owns it), never to the team.
	if invs, _ := f.store.ListWorkspaceInvitations(f.ctx, f.team.ID); len(invs) != 0 {
		t.Fatalf("a removed member invited themselves back into the team: %+v", invs)
	}
	for _, inv := range mustPending(t, f, f.bob.Email) {
		if inv.WorkspaceID == f.team.ID {
			t.Fatalf("pending team invitation for the removed member: %+v", inv)
		}
	}
	// cli/approve mints a session for his own workspace, not the team.
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/auth/cli/approve", bearer: stale, ws: f.team.ID,
		body: map[string]any{"state": "st-" + randomHex(4), "callbackUrl": "http://127.0.0.1:43123/callback"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	var approve struct {
		RedirectURL string `json:"redirectUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &approve)
	cb, _ := url.Parse(approve.RedirectURL)
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/auth/cli/exchange",
		body: map[string]any{"code": cb.Query().Get("code"), "state": cb.Query().Get("state")}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workspaceId":"`+f.bobWS.ID+`"`) {
		t.Fatalf("exchange: %d %s", rec.Code, rec.Body)
	}
	// The model gateway path resolves tokens directly: the stale session acts in his own
	// workspace there too (auth.Service moved it).
	p, err := f.authSvc.ResolveToken(f.ctx, stale)
	if err != nil || p.WorkspaceID != f.bobWS.ID || p.Role != auth.RoleOwner {
		t.Fatalf("ResolveToken(stale) = %+v, %v", p, err)
	}
}

// TestCLIApproveAndOnboardingRefuseAPIKeys is the TON-18 regression: a scoped API key never
// turns itself into a full session, and never edits the workspace through onboarding.
func TestCLIApproveAndOnboardingRefuseAPIKeys(t *testing.T) {
	f := newSessionFixture(t)
	for _, scopes := range [][]auth.Scope{{auth.ScopeRead}, {auth.ScopeGateway}, {auth.ScopeAll}} {
		key, err := f.authSvc.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.team.ID, UserID: f.alice.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
			auth.CreateAPIKeyInput{Name: "k", Scopes: scopes})
		if err != nil {
			t.Fatalf("key: %v", err)
		}
		if rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/cli/approve", bearer: key.Secret,
			body: map[string]any{"state": "s", "callbackUrl": "http://127.0.0.1:4000/cb"}}); rec.Code != http.StatusForbidden {
			t.Fatalf("approve with %v key: %d %s", scopes, rec.Code, rec.Body)
		}
		if rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/onboarding/complete", bearer: key.Secret,
			body: map[string]any{"workspaceName": "Pwned"}}); rec.Code != http.StatusForbidden {
			t.Fatalf("onboarding with %v key: %d %s", scopes, rec.Code, rec.Body)
		}
	}
	if ws, _ := f.store.GetWorkspace(f.ctx, f.team.ID); ws.Name == "Pwned" {
		t.Fatal("an API key renamed the workspace")
	}
	// The owner's own interactive session still completes onboarding with workspace settings.
	owner := f.session(f.team.ID, f.alice.ID, "desktop")
	if rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/onboarding/complete", bearer: owner,
		body: map[string]any{"workspaceName": "Acme Renamed"}}); rec.Code != http.StatusOK {
		t.Fatalf("owner onboarding: %d %s", rec.Code, rec.Body)
	}
	if ws, _ := f.store.GetWorkspace(f.ctx, f.team.ID); ws.Name != "Acme Renamed" {
		t.Fatalf("owner onboarding did not rename: %q", ws.Name)
	}
}

// TestSessionAbsoluteLifetime: however actively a session is used, it ends 90 days after
// sign-in (A7). Sliding renewal never moves the expiry past that.
func TestSessionAbsoluteLifetime(t *testing.T) {
	f := newSessionFixture(t)
	tok := f.session(f.aliceWS.ID, f.alice.ID, "desktop")
	// Use it every 20 days: the sliding window keeps it alive...
	for day := 20; day < 90; day += 20 {
		*f.clockNow = f.now.Add(time.Duration(day) * 24 * time.Hour)
		if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: tok}); rec.Code != http.StatusOK {
			t.Fatalf("day %d: %d", day, rec.Code)
		}
		// The sliding renewal runs in the background; give it a moment and force the next one.
		time.Sleep(50 * time.Millisecond)
		_, _ = f.store.Pool().Exec(f.ctx, `UPDATE sessions SET expires_at = $2 WHERE token_hash = $1 AND expires_at < $2`,
			auth.HashSecret(tok), f.clockNow.Add(auth.SessionTTL))
	}
	// ...until the absolute cap.
	*f.clockNow = f.now.Add(auth.SessionMaxLifetime + time.Minute)
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: tok}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session older than 90 days still works: %d", rec.Code)
	}
	rows, err := f.authSvc.ListSessions(f.ctx, f.alice.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("expired-by-cap session still listed: %+v", rows)
	}
}

// TestSessionRotatesOnWorkspaceSwitchAndRoleChange (A7): a browser session gets a new token
// when it switches workspace and after its role changes; the old token stops working after a
// short grace period, the CSRF token of open tabs stays valid, and signing out ends both.
func TestSessionRotatesOnWorkspaceSwitchAndRoleChange(t *testing.T) {
	f := newSessionFixture(t)
	cookie := f.session(f.bobWS.ID, f.bob.ID, "web")
	csrf := f.csrfFor(cookie)

	rec := f.do(sessReq{method: http.MethodPost, path: "/api/workspaces/switch", cookie: cookie, csrf: csrf, body: map[string]any{"workspaceId": f.team.ID}})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch: %d %s", rec.Code, rec.Body)
	}
	rotated := sessionCookieFrom(rec)
	if rotated == "" || rotated == cookie {
		t.Fatalf("switch did not rotate the session cookie (got %q)", rotated)
	}
	// The old cookie keeps working during the grace period (in-flight requests, other tabs)...
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie}); rec.Code != http.StatusOK {
		t.Fatalf("old cookie within grace: %d", rec.Code)
	}
	// ...the new one acts in the team, and the CSRF token from before still validates.
	if got := f.csrfFor(rotated); got != csrf {
		t.Fatalf("CSRF token changed on rotation: %q → %q", csrf, got)
	}
	rec = f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: rotated})
	if !strings.Contains(rec.Body.String(), `"activeWorkspaceId":"`+f.team.ID+`"`) {
		t.Fatalf("rotated session not in the team: %s", rec.Body)
	}
	// Only one row shows in the sessions list.
	if rows, _ := f.authSvc.ListSessions(f.ctx, f.bob.ID); len(rows) != 1 {
		t.Fatalf("sessions after rotation = %d, want 1", len(rows))
	}
	// After the grace period the old cookie is dead.
	*f.clockNow = f.now.Add(auth.SessionRotateGrace + time.Second)
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie after grace: %d", rec.Code)
	}

	// Role change: alice promotes bob; his next browser request gets a new cookie.
	owner := f.session(f.team.ID, f.alice.ID, "desktop")
	if rec := f.do(sessReq{method: http.MethodPatch, path: "/api/workspaces/" + f.team.ID + "/members/" + f.bob.ID, bearer: owner, body: map[string]any{"role": "admin"}}); rec.Code != http.StatusOK {
		t.Fatalf("promote: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: rotated})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"role":"admin"`) {
		t.Fatalf("me after promotion: %d %s", rec.Code, rec.Body)
	}
	promoted := sessionCookieFrom(rec)
	if promoted == "" || promoted == rotated {
		t.Fatal("role change did not rotate the session cookie")
	}
	// Only once: the next request with the new cookie is not rotated again.
	if again := sessionCookieFrom(f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: promoted})); again != "" {
		t.Fatal("session rotated twice for one role change")
	}
	// Signing out with the newest cookie also ends the superseded one still in its grace period.
	if rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/logout", cookie: promoted}); rec.Code != http.StatusOK {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: rotated}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("superseded cookie survived logout: %d", rec.Code)
	}

	// A desktop/CLI bearer session cannot receive a new cookie: it switches in place.
	bearer := f.session(f.bobWS.ID, f.bob.ID, "desktop")
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/workspaces/switch", bearer: bearer, body: map[string]any{"workspaceId": f.team.ID}})
	if rec.Code != http.StatusOK || sessionCookieFrom(rec) != "" {
		t.Fatalf("bearer switch: %d cookie=%q", rec.Code, sessionCookieFrom(rec))
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/whoami", bearer: bearer}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), f.team.ID) {
		t.Fatalf("bearer after switch: %d %s", rec.Code, rec.Body)
	}
}

// TestSafeReturnRejectsControlCharacters is the TON-118 (A4) regression: browsers strip tab and
// newlines from URLs, so "/\t/evil.example" would land on another site.
func TestSafeReturnRejectsControlCharacters(t *testing.T) {
	for _, raw := range []string{
		"/\t/evil.example/x", "/\n/evil.example", "/\r/evil.example", "/\x00/evil.example", "/\x0b/evil.example",
		"/ /evil.example", "/ /evil.example", "/ /evil.example", "//evil.example", "/\\evil.example",
		"/x\\..\\..", "https://evil.example", "evil.example", "javascript:alert(1)", "/%09/ok",
	} {
		got := safeReturn(raw)
		if raw == "/%09/ok" {
			// Percent-encoded is a plain path segment to the browser: harmless, kept.
			if got != raw {
				t.Fatalf("safeReturn(%q) = %q, want it kept", raw, got)
			}
			continue
		}
		if got != "/" {
			t.Fatalf("safeReturn(%q) = %q, want /", raw, got)
		}
	}
	for _, ok := range []string{"/", "/settings/account", "/threads/abc?tab=diff#x", "/cli-auth?state=a&callback=http%3A%2F%2F127.0.0.1"} {
		if got := safeReturn(ok); got != ok {
			t.Fatalf("safeReturn(%q) = %q", ok, got)
		}
	}
	// The real sign-in redirect: a tab in ?return= never reaches Location.
	f := newGitHubAuthFixtureMode(t, "", "jwt")
	rec := f.do("GET", "/api/auth/github/login?return="+url.QueryEscape("/\t/evil.example/x"), "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	authURL, _ := url.Parse(rec.Header().Get("Location"))
	st := authURL.Query().Get("state")
	raw, ok, _ := f.srv.kvValues().GetValue(context.Background(), kvOAuthPrefix+st)
	if !ok || strings.Contains(string(raw), "evil.example") {
		t.Fatalf("login state keeps the hostile return: %s", raw)
	}
}

func mustPending(t *testing.T, f *sessionFixture, email string) []db.WorkspaceInvitationRow {
	t.Helper()
	invs, err := f.store.ListPendingInvitationsForEmail(f.ctx, email)
	if err != nil {
		t.Fatalf("pending invitations: %v", err)
	}
	return invs
}

// TestSessionRotationReviewFixes: leaving a workspace keeps you signed in; a rotation whose
// Set-Cookie never arrived recovers on the next request; a superseded token mints no CLI
// session; revoke-others counts real sessions; rotation keeps the stored workspace.
func TestSessionRotationReviewFixes(t *testing.T) {
	f := newSessionFixture(t)

	// Leave: bob removes himself; his team session moves to his own workspace, still signed in.
	bobTeam := f.session(f.team.ID, f.bob.ID, "desktop")
	if rec := f.do(sessReq{method: http.MethodDelete, path: "/api/workspaces/" + f.team.ID + "/members/" + f.bob.ID, bearer: bobTeam}); rec.Code != http.StatusNoContent {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", bearer: bobTeam})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"activeWorkspaceId":"`+f.bobWS.ID+`"`) {
		t.Fatalf("after leaving: %d %s", rec.Code, rec.Body)
	}
	if err := f.store.AddWorkspaceMember(f.ctx, f.team.ID, f.bob.ID, "member"); err != nil {
		t.Fatalf("re-add bob: %v", err)
	}

	// Lost Set-Cookie: bob's browser switches workspace but never receives the new cookie.
	cookie := f.session(f.bobWS.ID, f.bob.ID, "web")
	csrf := f.csrfFor(cookie)
	if rec := f.do(sessReq{method: http.MethodPost, path: "/api/workspaces/switch", cookie: cookie, csrf: csrf, body: map[string]any{"workspaceId": f.team.ID}}); sessionCookieFrom(rec) == "" {
		t.Fatalf("switch did not rotate: %d", rec.Code)
	}
	// Within the grace period the old cookie is rotated again (the unused successor is dropped).
	*f.clockNow = f.now.Add(30 * time.Second)
	rec = f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie})
	recovered := sessionCookieFrom(rec)
	if rec.Code != http.StatusOK || recovered == "" || recovered == cookie {
		t.Fatalf("superseded cookie with an unused successor did not recover: %d cookie=%q", rec.Code, recovered)
	}
	if !strings.Contains(rec.Body.String(), `"activeWorkspaceId":"`+f.team.ID+`"`) {
		t.Fatalf("recovered session lost the switch: %s", rec.Body)
	}
	// The recovered cookie outlives the grace period; the old one does not.
	*f.clockNow = f.now.Add(auth.SessionRotateGrace + time.Minute)
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: recovered}); rec.Code != http.StatusOK {
		t.Fatalf("recovered cookie after grace: %d", rec.Code)
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie after grace: %d", rec.Code)
	}
	if rows, _ := f.authSvc.ListSessions(f.ctx, f.bob.ID); len(rows) != 2 { // desktop + recovered web
		t.Fatalf("sessions after recovery = %d, want 2", len(rows))
	}

	// A superseded token whose successor was used neither rotates nor mints a CLI session.
	*f.clockNow = f.now.Add(10 * time.Minute)
	csrf = f.csrfFor(recovered)
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/workspaces/switch", cookie: recovered, csrf: csrf, body: map[string]any{"workspaceId": f.bobWS.ID}})
	newest := sessionCookieFrom(rec)
	if newest == "" {
		t.Fatal("second switch did not rotate")
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: newest}); rec.Code != http.StatusOK {
		t.Fatalf("newest cookie: %d", rec.Code)
	}
	rec = f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: recovered})
	if rec.Code != http.StatusOK || sessionCookieFrom(rec) != "" {
		t.Fatalf("superseded (successor used) cookie: %d rotated=%q", rec.Code, sessionCookieFrom(rec))
	}
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/auth/cli/approve", cookie: recovered, csrf: csrf,
		body: map[string]any{"state": "s1", "callbackUrl": "http://127.0.0.1:4000/cb"}})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("superseded token approved a CLI login: %d %s", rec.Code, rec.Body)
	}

	// Revoke-others counts sessions, not superseded rows or long-dead ones.
	_, _ = f.store.Pool().Exec(f.ctx, `INSERT INTO sessions (id, sid, user_id, workspace_id, active_workspace_id, client_kind, token_hash, expires_at)
		VALUES ($1, $1, $2, $3, $3, 'web', $4, NOW() - INTERVAL '1 day')`, "dead-"+randomHex(4), f.bob.ID, f.bobWS.ID, randomHex(16))
	rec = f.do(sessReq{method: http.MethodPost, path: "/api/auth/sessions/revoke-others", cookie: newest, csrf: csrf})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked":1`) { // the desktop session
		t.Fatalf("revoke-others: %d %s", rec.Code, rec.Body)
	}
}

type revokeFailsStore struct {
	*db.DB
	fail bool
}

func (s *revokeFailsStore) RevokeSession(ctx context.Context, hash string, at time.Time) error {
	if s.fail {
		return errors.New("database is away")
	}
	return s.DB.RevokeSession(ctx, hash, at)
}

// TON-383: a sign-out the server could not do says so and keeps the cookie, so the person is still
// signed in, sees it, and can try again. It used to drop the cookie and leave the session alive.
func TestFailedLogoutKeepsTheSession(t *testing.T) {
	f := newSessionFixture(t)
	store := &revokeFailsStore{DB: f.store, fail: true}
	f.authSvc.SetSessionStore(store)
	cookie := f.session(f.aliceWS.ID, f.alice.ID, "web")
	rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/logout", cookie: cookie})
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("failed logout: %d, Set-Cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	if rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie}); rec.Code != http.StatusOK {
		t.Fatalf("still signed in: %d", rec.Code)
	}
	store.fail = false
	if rec := f.do(sessReq{method: http.MethodPost, path: "/api/auth/logout", cookie: cookie}); rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("second try: %d %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}

// TON-383: the page learns how long its session lasts, so it can look again when it is over. The
// 90-day cap counts, also when the sliding expiry is later.
func TestAuthMeTellsWhenTheSessionEnds(t *testing.T) {
	f := newSessionFixture(t)
	cookie := f.session(f.aliceWS.ID, f.alice.ID, "web")
	left := func() time.Duration {
		t.Helper()
		rec := f.do(sessReq{method: http.MethodGet, path: "/api/auth/me", cookie: cookie})
		var me struct {
			SessionExpiresInMs int64 `json:"sessionExpiresInMs"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("me: %d %v", rec.Code, err)
		}
		return time.Duration(me.SessionExpiresInMs) * time.Millisecond
	}
	if got := left(); got < auth.SessionTTL-time.Minute || got > auth.SessionTTL {
		t.Fatalf("fresh session: %s left", got)
	}
	created := f.clockNow.Add(-auth.SessionMaxLifetime + 12*time.Second)
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE sessions SET created_at = $1 WHERE user_id = $2`, created, f.alice.ID); err != nil {
		t.Fatal(err)
	}
	if got := left(); got < 11*time.Second || got > 12*time.Second {
		t.Fatalf("near the cap: %s left", got)
	}
}
