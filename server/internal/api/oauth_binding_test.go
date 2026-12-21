package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// TON-117: OAuth round trips are bound to the browser (and, for connect, the signed-in user)
// that started them. A link carried to anyone else's browser stores nothing.

// userOf is the fixture's user id for a session cookie.
func (f *integrationFixture) userOf(session string) string {
	f.t.Helper()
	p, err := f.authSvc.ResolveToken(context.Background(), session)
	if err != nil {
		f.t.Fatal(err)
	}
	return p.UserID
}

func (f *integrationFixture) assertNoGitHubToken(session string) {
	f.t.Helper()
	if tok, err := f.store.GetUserGitHubToken(context.Background(), f.userOf(session)); err == nil {
		f.t.Fatalf("a GitHub token was stored for %s: login %s", f.userOf(session), tok.GitHubLogin)
	}
}

// The reported attack: bob (attacker) starts a connect and sends the URL to carol (victim, who
// authorized the app before, so GitHub sends her straight back). Neither her browser without a
// ton618 session, nor with her own session, nor a replay of GitHub's return URL may put her
// GitHub token on bob's account or link her installation into bob's workspace.
func TestIntegrationsGitHubConnectLinkForwardedToAnotherBrowserStoresNothing(t *testing.T) {
	f := newIntegrationFixture(t)
	handoff, _ := f.startConnect(f.bob, `{"intent":"connect"}`)

	// The connect answer is our handoff page, never GitHub's authorize URL with a live state.
	if handoff.Host != "localhost:5178" || strings.Contains(handoff.String(), "code_challenge") {
		t.Fatalf("connect URL: %s", handoff)
	}
	// Victim's browser, not signed in to ton618: sign in first (jwt), no binding cookie.
	victim := &browser{}
	rec := f.get(victim, handoff.RequestURI())
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/signin?return=") || len(victim.jar) != 0 {
		t.Fatalf("anonymous handoff: %d %s %v", rec.Code, rec.Header().Get("Location"), victim.jar)
	}
	// Victim signed in as herself: refused, no binding cookie, nothing to continue with.
	victim.session = f.carol
	rec = f.get(victim, handoff.RequestURI())
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "belongs to someone else") || len(victim.jar) != 0 ||
		strings.Contains(rec.Header().Get("Location"), "github") {
		t.Fatalf("other user's handoff: %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}

	// Bob's own browser completes the handoff and gets GitHub's authorize URL. He forwards
	// that URL (the state is in it) to carol instead of opening it. Carol's browser comes back
	// from GitHub without bob's binding cookie: refused, whether or not she is signed in.
	for _, b := range []*browser{{}, {session: f.carol}} {
		handoff, _ := f.startConnect(f.bob, `{"intent":"connect"}`)
		gh := f.handoff(&browser{session: f.bob}, handoff)
		state, challenge := gh.Query().Get("state"), gh.Query().Get("code_challenge")
		rec = f.authorize(b, "carol-gh", state, challenge, "")
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || !strings.Contains(loc, "error=browser_mismatch") {
			t.Fatalf("victim callback (session=%v): %d %s", b.session != "", rec.Code, loc)
		}
		// The refusal spent the state: a retry (even by bob) is an unknown state.
		if loc := f.authorize(b, "carol-gh", state, challenge, "").Header().Get("Location"); !strings.Contains(loc, "error=invalid_state") {
			t.Fatalf("retry after refusal: %s", loc)
		}
	}
	f.assertNoGitHubToken(f.bob)
	if got := f.linked(f.wsA); len(got) != 0 {
		t.Fatalf("victim installations linked into the attacker's workspace: %v", got)
	}
	if rec := f.do("GET", "/api/integrations/github/repos?q=notes", "", f.bob); strings.Contains(rec.Body.String(), "carol-gh/notes") {
		t.Fatalf("attacker sees the victim's private repo: %s", rec.Body)
	}
}

// The binding cookie alone isn't enough: the browser must also still be signed in as the user
// who started the round trip (a different session in the same browser is refused).
func TestIntegrationsGitHubCallbackNeedsTheStartersSession(t *testing.T) {
	f := newIntegrationFixture(t)
	state, challenge, ab := f.connect(f.alice)
	switched := &browser{session: f.carol, jar: ab.jar} // same cookie jar, another account signed in
	rec := f.authorize(switched, "carol-gh", state, challenge, "")
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=session_mismatch") {
		t.Fatalf("switched session: %s", loc)
	}
	signedOut := &browser{jar: ab.jar}
	state, challenge, ab2 := f.connect(f.alice)
	signedOut.jar = ab2.jar
	rec = f.authorize(signedOut, "alice-gh", state, challenge, "")
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=session_mismatch") {
		t.Fatalf("signed out: %s", loc)
	}
	f.assertNoGitHubToken(f.alice)
	f.assertNoGitHubToken(f.carol)
	if got := f.linked(f.wsA); len(got) != 0 {
		t.Fatalf("linked: %v", got)
	}
	// A wrong binding cookie value is refused too.
	state, challenge, ab3 := f.connect(f.alice)
	ab3.jar[0].Value = "not-the-nonce"
	if loc := f.authorize(ab3, "alice-gh", state, challenge, "").Header().Get("Location"); !strings.Contains(loc, "error=browser_mismatch") {
		t.Fatalf("wrong cookie: %s", loc)
	}
	f.assertNoGitHubToken(f.alice)
}

// The install leg: an install state forwarded to someone else's browser links nothing, and
// the integration callback path itself (setup URL) is bound the same way.
func TestIntegrationsGitHubInstallStateForwardedIsRefused(t *testing.T) {
	f := newIntegrationFixture(t)
	state, challenge, ab := f.connect(f.alice)
	if loc := f.authorize(ab, "alice-gh", state, challenge, "").Header().Get("Location"); !strings.Contains(loc, "connected=1") {
		t.Fatalf("alice connect: %s", loc)
	}
	// Unlink so a successful forged install would be visible.
	if rec := f.do("DELETE", fmt.Sprintf("/api/integrations/github/installations/%d", f.instAlice), "", f.alice); rec.Code != 200 {
		t.Fatalf("unlink: %d", rec.Code)
	}
	handoff, intent := f.startConnect(f.alice, `{}`)
	installURL := f.handoff(ab, handoff)
	if intent != "install" {
		t.Fatalf("intent %s", intent)
	}
	other := &browser{session: f.carol}
	rec := f.get(other, fmt.Sprintf("/api/integrations/github/callback?installation_id=%d&setup_action=install&state=%s", f.instAlice, installURL.Query().Get("state")))
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=browser_mismatch") {
		t.Fatalf("forwarded install: %s", loc)
	}
	if got := f.linked(f.wsA); len(got) != 0 {
		t.Fatalf("linked after a forwarded install: %v", got)
	}
	if got := f.linked(f.wsB); len(got) != 0 {
		t.Fatalf("linked into the clicker's workspace: %v", got)
	}
}

// An expired or unknown handoff state shows a calm page, not a redirect to GitHub.
func TestIntegrationsGitHubHandoffUnknownState(t *testing.T) {
	f := newIntegrationFixture(t)
	rec := f.get(&browser{session: f.alice}, "/api/integrations/github/handoff?state=forged")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "expired") || rec.Header().Get("Location") != "" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("unknown state: %d %s", rec.Code, rec.Body)
	}
}

// Sign-in: a GitHub callback URL from a login started in another browser (login CSRF) never
// signs this browser in; the right browser still does.
func TestGitHubSignInCallbackNeedsTheStartingBrowser(t *testing.T) {
	f := newGitHubAuthFixture(t, "")
	f.registerApp(t)
	u := githubapp.GitHubUser{ID: 4242, Login: "attacker-" + uuid.NewString()[:4]}

	login := f.remote("GET", "/api/auth/github/login?return=%2F", "")
	bind := oauthBindCookies(t, login)
	authURL, _ := url.Parse(login.Header().Get("Location"))
	if authURL.Query().Get("state") == "" {
		t.Fatalf("authorize: %s", authURL)
	}
	code := "code-" + u.Login
	f.site.mu.Lock()
	f.site.users[code] = u
	f.site.verifier[code] = authURL.Query().Get("code_challenge")
	f.site.mu.Unlock()
	cb := "/api/auth/github/callback?code=" + code + "&state=" + authURL.Query().Get("state")

	for name, cookies := range map[string][]*http.Cookie{
		"no cookie":    nil,
		"wrong cookie": {{Name: bind[0].Name, Value: "x" + bind[0].Value}},
		"other state":  {{Name: oauthBindCookieName("another-state"), Value: bind[0].Value}},
	} {
		// Each try needs a live state of its own (a refusal spends it).
		login := f.remote("GET", "/api/auth/github/login?return=%2F", "")
		authURL, _ := url.Parse(login.Header().Get("Location"))
		tryCode := code + "-" + strings.ReplaceAll(name, " ", "-")
		f.site.mu.Lock()
		f.site.users[tryCode] = u
		f.site.verifier[tryCode] = authURL.Query().Get("code_challenge")
		f.site.mu.Unlock()
		if name == "wrong cookie" {
			cookies = []*http.Cookie{{Name: oauthBindCookieName(authURL.Query().Get("state")), Value: "forged"}}
		}
		rec := f.remote("GET", "/api/auth/github/callback?code="+tryCode+"&state="+authURL.Query().Get("state"), "", cookies...)
		if rec.Header().Get("Location") != "/signin?error=browser_mismatch" {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Header().Get("Location"))
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == auth.SessionCookie && c.Value != "" {
				t.Fatalf("%s: a session was set", name)
			}
		}
	}
	// The browser that started it signs in.
	rec := f.remote("GET", cb, "", bind...)
	session := ""
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			session = c.Value
		}
		if c.Name == bind[0].Name && c.MaxAge >= 0 {
			t.Fatalf("binding cookie not cleared: %+v", c)
		}
	}
	if rec.Code != http.StatusFound || session == "" {
		t.Fatalf("starting browser: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	// Single use: the same callback again is refused.
	if rec := f.remote("GET", cb, "", bind...); rec.Header().Get("Location") != "/signin?error=invalid_state" {
		t.Fatalf("replay: %s", rec.Header().Get("Location"))
	}
}

// Google sign-in: same binding.
func TestGoogleSignInCallbackNeedsTheStartingBrowser(t *testing.T) {
	f, g := newLinkingFixture(t)
	tag := uuid.NewString()[:8]
	email := "g-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email)
	login := f.do("GET", "/api/auth/google/login?return=%2F", "", "")
	_ = oauthBindCookies(t, login) // set, with the right flags, but this browser won't send it
	authURL, _ := url.Parse(login.Header().Get("Location"))
	if authURL.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("google PKCE: %s", authURL)
	}
	code := "g-" + tag
	g.users[code] = auth.GoogleUser{Sub: "s-" + tag, Email: email, EmailVerified: true}
	cb := "/api/auth/google/callback?code=" + code + "&state=" + authURL.Query().Get("state")
	rec := f.do("GET", cb, "", "")
	if rec.Header().Get("Location") != "/signin?error=browser_mismatch" {
		t.Fatalf("no cookie: %s", rec.Header().Get("Location"))
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			t.Fatal("a session was set without the binding cookie")
		}
	}
	// The refusal spent the state; the starting browser has to start again, then works.
	if cookie, loc := f.googleSignIn(t, g, auth.GoogleUser{Sub: "s-" + tag, Email: email, EmailVerified: true}, ""); cookie == "" || loc != "/" {
		t.Fatalf("normal google sign-in: cookie=%q loc=%s", cookie, loc)
	}
}

// Email OTP verify sets a session on a public route: cross-site form posts are refused.
func TestEmailOTPVerifyRefusesCrossSiteForms(t *testing.T) {
	s := NewServer(Dependencies{Config: testConfigJWT(), KV: kv.NewMemory()})
	for name, set := range map[string]func(*http.Request){
		"text/plain form": func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		"cross-site": func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		},
		"foreign origin": func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://evil.example")
		},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/email/verify", strings.NewReader(`{"email":"a@example.com","code":"123456","x":"="}`))
		set(req)
		rec := httptest.NewRecorder()
		if !s.publicBrowserPostOK(rec, req) && rec.Code == http.StatusForbidden {
			continue
		}
		t.Fatalf("%s: allowed (%d)", name, rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/email/verify", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if !s.publicBrowserPostOK(httptest.NewRecorder(), req) {
		t.Fatal("same-origin JSON must pass")
	}
}

// CLI approve mints a full session: an API key may not call it.
func TestCLIApproveRefusesAPIKeys(t *testing.T) {
	s := NewServer(Dependencies{Config: testConfigJWT(), KV: kv.NewMemory()})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/cli/approve", strings.NewReader(`{"state":"s","callbackUrl":"http://127.0.0.1:9/cb"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalUser, UserID: "u1", WorkspaceID: "w1", APIKeyID: "k1", Scopes: []auth.Scope{auth.ScopeAll}}))
	rec := httptest.NewRecorder()
	s.handleCLIAuthApprove(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("api key approve: %d %s", rec.Code, rec.Body)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/auth/cli/approve", strings.NewReader(`{"state":"s","callbackUrl":"http://127.0.0.1:9/cb"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalUser, UserID: "u1", WorkspaceID: "w1", SessionSID: "sid"}))
	rec = httptest.NewRecorder()
	s.handleCLIAuthApprove(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "redirectUrl") {
		t.Fatalf("session approve: %d %s", rec.Code, rec.Body)
	}
}

// One-time codes are redeemed once: a wrong nonce doesn't burn the code (no DoS by whoever
// saw it), the right one works once, and never again.
func TestDesktopCodeSingleUse(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ctx := context.Background()
	link, err := f.srv.mintDesktopAuthRedirect(ctx, "email", "u-none", f.ws, "the-nonce")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	code := u.Query().Get("code")
	if rec := f.do("POST", "/api/auth/desktop/exchange", `{"code":"`+code+`","nonce":"guess"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong nonce: %d", rec.Code)
	}
	if rec := f.do("POST", "/api/auth/desktop/exchange", `{"code":"`+code+`","nonce":"the-nonce"}`, ""); rec.Code == http.StatusOK {
		t.Fatalf("a code for an unknown user must not mint a session: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/api/auth/desktop/exchange", `{"code":"`+code+`","nonce":"the-nonce"}`, ""); rec.Code != http.StatusUnauthorized ||
		!strings.Contains(rec.Body.String(), "invalid_code") {
		t.Fatalf("code redeemed twice: %d %s", rec.Code, rec.Body)
	}
}

func TestKVTakeValueIsSingleUse(t *testing.T) {
	m := kv.NewMemory()
	ctx := context.Background()
	_ = m.SetValue(ctx, "k", []byte("v"), 60e9)
	if v, ok, err := m.TakeValue(ctx, "k"); err != nil || !ok || string(v) != "v" {
		t.Fatalf("take: %q %v %v", v, ok, err)
	}
	if _, ok, _ := m.TakeValue(ctx, "k"); ok {
		t.Fatal("taken twice")
	}
	if _, ok, _ := m.GetValue(ctx, "k"); ok {
		t.Fatal("still there")
	}
}

func testConfigJWT() config.Config {
	cfg := config.Load()
	cfg.AuthMode, cfg.PublicURL, cfg.AllowedOrigins = "jwt", "", ""
	return cfg
}
