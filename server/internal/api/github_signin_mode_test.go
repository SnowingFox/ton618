package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// TON-351: TON618_GITHUB_SIGNIN=off keeps the GitHub App but drops GitHub sign-in, for
// servers where people sign in only through SSO.

func TestGitHubSignInOffKeepsTheAppButNotSignIn(t *testing.T) {
	f := newGitHubAuthFixtureMode(t, "", "jwt") // the deployment's own App, as on a hosted server
	f.srv.cfg.GitHubSignIn = config.GitHubSignInOff

	// /signin offers no GitHub button; the App itself is still advertised for installs.
	rec := f.remote("GET", "/api/auth/providers", "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"github":false`) || !strings.Contains(body, `"appSlug":"ton618-test"`) || !strings.Contains(body, `"installUrl":`) {
		t.Fatalf("providers with GitHub sign-in off: %s", body)
	}

	// The login route is gone: 404, no state stored, no redirect to GitHub.
	for _, path := range []string{"/api/auth/github/login", "/api/auth/github/login?format=json&desktop_nonce=n1"} {
		rec := f.remote("GET", path, "")
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" || len(oauthBindCookieNames(rec.Result().Cookies())) != 0 {
			t.Fatalf("%s with sign-in off: %d %s %s", path, rec.Code, rec.Header().Get("Location"), rec.Body)
		}
	}

	// A sign-in round trip started before the switch (hot reload) can't finish afterwards:
	// refused before any code is exchanged, and the state is spent.
	f.srv.cfg.GitHubSignIn = config.GitHubSignInAuto
	login := f.do("GET", "/api/auth/github/login?return=/threads", "", "")
	authURL, _ := url.Parse(login.Header().Get("Location"))
	state := authURL.Query().Get("state")
	f.site.mu.Lock()
	f.site.users["code-late"] = githubapp.GitHubUser{ID: 4401, Login: "late-signup"}
	f.site.verifier["code-late"] = authURL.Query().Get("code_challenge")
	f.site.mu.Unlock()
	f.srv.cfg.GitHubSignIn = config.GitHubSignInOff
	rec = f.do("GET", "/api/auth/github/callback?code=code-late&state="+state, "", "", oauthBindCookies(t, login)...)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/signin?error=github_signin_off" || sessionCookieSet(rec) {
		t.Fatalf("callback with sign-in off: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if _, err := f.store.GetUserByGitHubID(context.Background(), 4401); err == nil {
		t.Fatal("a GitHub identity became a user with GitHub sign-in off")
	}
	if _, ok, _ := f.srv.kvValues().GetValue(context.Background(), kvOAuthPrefix+state); ok {
		t.Fatal("the refused sign-in state is still usable")
	}
	// Forged or missing state: the same refusal, nothing else.
	for _, q := range []string{"?code=x&state=forged", "", "?error=access_denied"} {
		if loc := f.remote("GET", "/api/auth/github/callback"+q, "").Header().Get("Location"); loc != "/signin?error=github_signin_off" {
			t.Fatalf("callback%s: %s", q, loc)
		}
	}
	if got := strings.Join(f.sink.actions(), ","); !strings.Contains(got, "auth.github_login:denied") {
		t.Fatalf("audit: %s", got)
	}

	// No other path admits or provisions a GitHub identity either (shared provisioning).
	if _, err := f.srv.admitGitHubUser(context.Background(), githubapp.GitHubUser{ID: 4402, Login: "direct", Email: "direct@example.com"}, "ghu_direct", true); err != errGitHubSignInOff {
		t.Fatalf("admitGitHubUser with sign-in off: %v", err)
	}
	if _, _, err := f.srv.findOrProvisionUserByIdentity(context.Background(), "github", "4403", "prov@example.com", "P", "", true, nil, "prov"); err != errGitHubSignInOff {
		t.Fatalf("provision a GitHub identity with sign-in off: %v", err)
	}
	if _, err := f.store.GetUserByGitHubID(context.Background(), 4402); err == nil {
		t.Fatal("admitGitHubUser created a user")
	}
}

// auto (the default) keeps today's behaviour: an App means GitHub sign-in, end to end.
func TestGitHubSignInAutoIsUnchanged(t *testing.T) {
	f := newGitHubAuthFixtureMode(t, "", "jwt")
	if f.srv.cfg.GitHubSignIn != config.GitHubSignInAuto || !f.srv.cfg.GitHubSignInEnabled() {
		t.Fatalf("default TON618_GITHUB_SIGNIN = %q", f.srv.cfg.GitHubSignIn)
	}
	if rec := f.remote("GET", "/api/auth/providers", ""); !strings.Contains(rec.Body.String(), `"github":true`) {
		t.Fatalf("providers: %s", rec.Body)
	}
	const email = "auto-snow@example.com"
	cleanupUsersByEmail(t, f, email)
	f.site.emails["auto-snow"] = []map[string]any{{"email": email, "primary": true, "verified": true}}
	cookie, loc := f.signIn(t, githubapp.GitHubUser{ID: 4404, Login: "auto-snow"}, "/threads")
	if cookie == "" || loc != "/threads" {
		t.Fatalf("auto sign-in: cookie=%q location=%q", cookie, loc)
	}
	// on is the same as auto.
	f.srv.cfg.GitHubSignIn = config.GitHubSignInOn
	if rec := f.remote("GET", "/api/auth/providers", ""); !strings.Contains(rec.Body.String(), `"github":true`) {
		t.Fatalf("providers (on): %s", rec.Body)
	}
}

// Off still lets a signed-in person connect their GitHub account and install the App from
// Settings → Integrations: those round trips share the sign-in callback URL.
func TestGitHubSignInOffIntegrationLinkingStillWorks(t *testing.T) {
	f := newIntegrationFixture(t)
	f.srv.cfg.GitHubSignIn = config.GitHubSignInOff
	if rec := f.do("GET", "/api/auth/providers", "", ""); !strings.Contains(rec.Body.String(), `"github":false`) || !strings.Contains(rec.Body.String(), `"installUrl":`) {
		t.Fatalf("providers: %s", rec.Body)
	}
	state, challenge, ab := f.connect(f.alice)
	rec := f.authorize(ab, "alice-gh", state, challenge, "")
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || !strings.Contains(loc, "connected=1") {
		t.Fatalf("connect with sign-in off: %d %s", rec.Code, loc)
	}
	if tok, err := f.store.GetUserGitHubToken(context.Background(), f.userOf(f.alice)); err != nil || tok.GitHubLogin != "alice-gh" {
		t.Fatalf("alice's GitHub token: %+v %v", tok, err)
	}
	if got := f.sees(f.alice); len(got) != 1 || got[0] != f.instAlice {
		t.Fatalf("alice sees %v", got)
	}
	// The connect callback still demands the starter's session: it is not a way to sign in.
	state, challenge, ab2 := f.connect(f.bob)
	signedOut := &browser{jar: ab2.jar}
	if loc := f.authorize(signedOut, "bob-gh", state, challenge, "").Header().Get("Location"); !strings.Contains(loc, "error=session_mismatch") {
		t.Fatalf("signed-out connect: %s", loc)
	}
	f.assertNoGitHubToken(f.bob)
	if rec := f.do("GET", "/api/integrations/github/repos", "", f.alice); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "acme/api") {
		t.Fatalf("repos with sign-in off: %d %s", rec.Code, rec.Body)
	}
}

// Review M1: GitHub authorization and the desktop redeem are separate steps (up to
// desktopCodeTTL apart). A GitHub handoff minted under auto and redeemed after the setting
// turned off is refused; an SSO handoff across the same flip still works (control); a record
// from an older server (no provider) is refused while GitHub sign-in is off.
func TestGitHubSignInOffRefusesPendingDesktopHandoff(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: true})
	tag := uuid.NewString()[:8]
	ghLogin, ssoEmail := "deskoff"+tag, "desk-off-sso-"+tag+"@example.com"
	cleanupUsersByEmail(t, f, ghLogin+"@example.com", ssoEmail)
	redeem := func(deepLink, nonce string) *httptest.ResponseRecorder {
		t.Helper()
		deep, err := url.Parse(deepLink)
		if err != nil || deep.Scheme != "ton618" || deep.Query().Get("code") == "" {
			t.Fatalf("desktop deep link: %q", deepLink)
		}
		return f.do("POST", "/api/auth/desktop/exchange", `{"code":"`+deep.Query().Get("code")+`","nonce":"`+nonce+`"}`, "")
	}

	// GitHub sign-in for the desktop app under auto: the handoff is pending...
	ghNonce := "gh-" + tag
	rec := f.do("GET", "/api/auth/github/login?desktop_nonce="+ghNonce, "", "")
	authURL, _ := url.Parse(rec.Header().Get("Location"))
	code := "code-" + ghLogin
	f.site.mu.Lock()
	f.site.users[code] = githubapp.GitHubUser{ID: 9_810_000 + int64(tag[1]), Login: ghLogin}
	f.site.verifier[code] = authURL.Query().Get("code_challenge")
	f.site.mu.Unlock()
	rec = f.do("GET", "/api/auth/github/callback?code="+code+"&state="+authURL.Query().Get("state"), "", "", oauthBindCookies(t, rec)...)
	ghDeep := rec.Header().Get("Location")
	// ...and an SSO one too.
	ssoNonce := "sso-" + tag
	_, ssoDeep, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "desk-off-" + tag, Email: ssoEmail}, "/", ssoNonce)
	// An older server's record: no provider.
	legacy, err := f.srv.mintDesktopAuthRedirect(context.Background(), "", "owner-"+f.ws, f.ws, "legacy-"+tag)
	if err != nil {
		t.Fatal(err)
	}

	f.srv.cfg.GitHubSignIn = config.GitHubSignInOff // hot reload while the desktop app is redeeming

	rec = redeem(ghDeep, ghNonce)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "github_signin_off") || strings.Contains(rec.Body.String(), "sessionToken") {
		t.Fatalf("GitHub handoff redeemed after GitHub sign-in turned off: %d %s", rec.Code, rec.Body)
	}
	if rec := redeem(ghDeep, ghNonce); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid_code") {
		t.Fatalf("the refused GitHub handoff must be spent: %d %s", rec.Code, rec.Body)
	}
	if rec := redeem(legacy, "legacy-"+tag); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "github_signin_off") {
		t.Fatalf("a provider-less handoff redeemed with GitHub sign-in off: %d %s", rec.Code, rec.Body)
	}
	rec = redeem(ssoDeep, ssoNonce)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sessionToken":"`) || !strings.Contains(rec.Body.String(), ssoEmail) {
		t.Fatalf("SSO handoff across the same flip: %d %s", rec.Code, rec.Body)
	}

	// Back to auto: a provider-less record from an older server is redeemed as before.
	f.srv.cfg.GitHubSignIn = config.GitHubSignInAuto
	legacy, _ = f.srv.mintDesktopAuthRedirect(context.Background(), "", "owner-"+f.ws, f.ws, "legacy2-"+tag)
	if rec := redeem(legacy, "legacy2-"+tag); rec.Code != http.StatusOK {
		t.Fatalf("provider-less handoff under auto: %d %s", rec.Code, rec.Body)
	}
}

func oauthBindCookieNames(cs []*http.Cookie) []string {
	out := []string{}
	for _, c := range cs {
		if strings.HasPrefix(c.Name, oauthBindCookiePrefix) && c.Value != "" {
			out = append(out, c.Name)
		}
	}
	return out
}

func sessionCookieSet(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			return true
		}
	}
	return false
}
