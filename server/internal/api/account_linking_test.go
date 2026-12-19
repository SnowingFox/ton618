package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// fakeGoogle answers Google's token and userinfo endpoints for one user per code.
type fakeGoogle struct{ users map[string]auth.GoogleUser }

func (g *fakeGoogle) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	switch {
	case r.URL.Host == "oauth2.googleapis.com" && r.URL.Path == "/token":
		_ = r.ParseForm()
		if _, ok := g.users[r.Form.Get("code")]; !ok {
			rec.WriteHeader(400)
			break
		}
		_ = json.NewEncoder(rec).Encode(map[string]any{"access_token": "gat_" + r.Form.Get("code")})
	case r.URL.Host == "openidconnect.googleapis.com":
		u, ok := g.users[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer gat_")]
		if !ok {
			rec.WriteHeader(401)
			break
		}
		_ = json.NewEncoder(rec).Encode(u)
	default:
		rec.WriteHeader(404)
	}
	return rec.Result(), nil
}

// googleSignIn runs /api/auth/google/login → callback and returns the session cookie and the
// redirect (an error redirect when sign-in is refused).
func (f *githubAuthFixture) googleSignIn(t *testing.T, g *fakeGoogle, u auth.GoogleUser, desktopNonce string) (cookie, location string) {
	t.Helper()
	path := "/api/auth/google/login?return=%2F"
	if desktopNonce != "" {
		path += "&desktop_nonce=" + url.QueryEscape(desktopNonce)
	}
	rec := f.do("GET", path, "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("google login: %d %s", rec.Code, rec.Body)
	}
	authURL, _ := url.Parse(rec.Header().Get("Location"))
	code := "g-" + u.Sub
	g.users[code] = u
	rec = f.do("GET", "/api/auth/google/callback?code="+code+"&state="+authURL.Query().Get("state"), "", "", oauthBindCookies(t, rec)...)
	if rec.Code != http.StatusFound {
		t.Fatalf("google callback: %d %s", rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			cookie = c.Value
		}
	}
	return cookie, rec.Header().Get("Location")
}

type meView struct {
	UserID            string `json:"userId"`
	Email             string `json:"email"`
	ActiveWorkspaceID string `json:"activeWorkspaceId"`
	Workspaces        []struct {
		ID string `json:"id"`
	} `json:"workspaces"`
}

func (f *githubAuthFixture) me(t *testing.T, cookie string) meView {
	t.Helper()
	rec := f.remote("GET", "/api/auth/me", cookie)
	if rec.Code != 200 {
		t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	var m meView
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m.UserID == "" {
		t.Fatalf("me without a user: %s", rec.Body)
	}
	return m
}

func newLinkingFixture(t *testing.T) (*githubAuthFixture, *fakeGoogle) {
	t.Helper()
	f := newGitHubAuthFixtureMode(t, "", "jwt")
	g := &fakeGoogle{users: map[string]auth.GoogleUser{}}
	f.srv.googleOAuth = &auth.GoogleOAuth{ClientID: "gid", ClientSecret: "gsecret", Client: &http.Client{Transport: g}}
	return f, g
}

func cleanupUsersByEmail(t *testing.T, f *githubAuthFixture, emails ...string) {
	t.Cleanup(func() {
		ctx := context.Background()
		for _, e := range emails {
			_, _ = f.store.Pool().Exec(ctx, `DELETE FROM workspaces WHERE id IN (SELECT workspace_id FROM users WHERE lower(email) = lower($1))`, e)
			_, _ = f.store.Pool().Exec(ctx, `DELETE FROM users WHERE lower(email) = lower($1)`, e)
		}
	})
}

// TestGoogleThenGitHubLinksByVerifiedEmail: the same person (same verified primary email)
// signing in with Google and then GitHub, or the other way round, lands on one user and one
// workspace.
func TestGoogleThenGitHubLinksByVerifiedEmail(t *testing.T) {
	f, g := newLinkingFixture(t)
	tag := uuid.NewString()[:8]
	email := "ada-" + tag + "@example.com"
	login := "ada" + tag
	cleanupUsersByEmail(t, f, email)

	gCookie, loc := f.googleSignIn(t, g, auth.GoogleUser{Sub: "sub-" + tag, Email: email, EmailVerified: true, Name: "Ada"}, "")
	if gCookie == "" || loc != "/" {
		t.Fatalf("google sign-in: cookie=%q location=%q", gCookie, loc)
	}
	first := f.me(t, gCookie)

	// GitHub: public profile email hidden; the primary verified address matches (any case).
	f.site.emails[login] = []map[string]any{
		{"email": "old-" + tag + "@example.com", "primary": false, "verified": true},
		{"email": strings.ToUpper(email), "primary": true, "verified": true},
	}
	ghCookie, loc := f.signIn(t, githubapp.GitHubUser{ID: 7_000_000 + int64(len(tag)), Login: login, Name: "Ada L"}, "/")
	if ghCookie == "" || loc != "/" {
		t.Fatalf("github sign-in: cookie=%q location=%q", ghCookie, loc)
	}
	second := f.me(t, ghCookie)
	if second.UserID != first.UserID || second.ActiveWorkspaceID != first.ActiveWorkspaceID {
		t.Fatalf("GitHub after Google made a second account: google=%+v github=%+v", first, second)
	}
	if len(second.Workspaces) != 1 {
		t.Fatalf("one person, one personal workspace: %+v", second.Workspaces)
	}
	var n int
	_ = f.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM users WHERE lower(email) = lower($1)`, email).Scan(&n)
	if n != 1 {
		t.Fatalf("users with %s: %d", email, n)
	}
	// Both identities point at the one user; signing in with Google again still lands there.
	if gh, err := f.store.GetUserByGitHubID(context.Background(), 7_000_000+int64(len(tag))); err != nil || gh.UserID != first.UserID {
		t.Fatalf("github link: %+v %v", gh, err)
	}
	again, _ := f.googleSignIn(t, g, auth.GoogleUser{Sub: "sub-" + tag, Email: email, EmailVerified: true}, "")
	if f.me(t, again).UserID != first.UserID {
		t.Fatal("Google after GitHub moved to another user")
	}
}

func TestGitHubThenGoogleLinksByVerifiedEmail(t *testing.T) {
	f, g := newLinkingFixture(t)
	tag := uuid.NewString()[:8]
	login := "bo" + tag
	email := login + "@example.com" // the fake site's default primary verified address
	cleanupUsersByEmail(t, f, email)

	ghCookie, _ := f.signIn(t, githubapp.GitHubUser{ID: 8_100_000 + int64(tag[0]), Login: login}, "/")
	first := f.me(t, ghCookie)
	if !strings.EqualFold(first.Email, email) {
		t.Fatalf("GitHub user should carry the verified address: %+v", first)
	}
	gCookie, _ := f.googleSignIn(t, g, auth.GoogleUser{Sub: "gsub-" + tag, Email: email, EmailVerified: true}, "")
	if second := f.me(t, gCookie); second.UserID != first.UserID || second.ActiveWorkspaceID != first.ActiveWorkspaceID {
		t.Fatalf("Google after GitHub made a second account: %+v vs %+v", first, second)
	}
}

// TestUnverifiedEmailsDoNotLink: an email GitHub has not verified as primary (or only shows on
// the public profile) never links to the account that owns that address, and a Google account
// with an unverified email is refused.
func TestUnverifiedEmailsDoNotLink(t *testing.T) {
	f, g := newLinkingFixture(t)
	tag := uuid.NewString()[:8]
	victim := "victim-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, victim)

	vCookie, _ := f.googleSignIn(t, g, auth.GoogleUser{Sub: "v-" + tag, Email: victim, EmailVerified: true}, "")
	owner := f.me(t, vCookie)

	cases := []struct {
		login  string
		public string
		emails []map[string]any
	}{
		// The address is on the account but not verified.
		{"mallory" + tag, "", []map[string]any{{"email": victim, "primary": true, "verified": false}}},
		// Verified, but not the primary address.
		{"trudy" + tag, "", []map[string]any{{"email": victim, "primary": false, "verified": true}, {"email": "trudy-" + tag + "@example.net", "primary": true, "verified": false}}},
		// Only the public profile email (unverified display data); /user/emails not readable.
		{"oscar" + tag, victim, []map[string]any{}},
	}
	for i, tc := range cases {
		f.site.emails[tc.login] = tc.emails
		ghID := 9_200_000 + int64(i)*1000 + int64(tag[1])
		t.Cleanup(func() {
			_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id IN (SELECT workspace_id FROM users WHERE github_id = $1)`, ghID)
		})
		cookie, _ := f.signIn(t, githubapp.GitHubUser{ID: ghID, Login: tc.login, Email: tc.public}, "/")
		got := f.me(t, cookie)
		if got.UserID == owner.UserID || got.ActiveWorkspaceID == owner.ActiveWorkspaceID {
			t.Fatalf("%s: an unverified email linked into the owner's account", tc.login)
		}
		if strings.EqualFold(got.Email, victim) || !strings.HasSuffix(got.Email, "@users.noreply.github.com") {
			t.Fatalf("%s: unverified GitHub user got email %q", tc.login, got.Email)
		}
	}

	// Google with email_verified=false is refused outright.
	_, loc := f.googleSignIn(t, g, auth.GoogleUser{Sub: "u-" + tag, Email: victim, EmailVerified: false}, "")
	if !strings.Contains(loc, "error=google_exchange_failed") {
		t.Fatalf("unverified Google email: %s", loc)
	}

	// An existing account whose own address was never verified is not taken over by a
	// verified sign-in either: refused, not linked, not duplicated.
	squat := "squat-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, squat)
	mustExecAPI(t, f.store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, "sq-"+tag)
	mustExecAPI(t, f.store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Squatter', 'owner')`, "usr-sq-"+tag, "sq-"+tag, squat)
	_, loc = f.googleSignIn(t, g, auth.GoogleUser{Sub: "s-" + tag, Email: squat, EmailVerified: true}, "")
	if !strings.Contains(loc, "error=email_in_use") {
		t.Fatalf("verified sign-in onto an unverified account: %s", loc)
	}
}

// TestDesktopSignInThroughGitHub: /api/auth/github/login?desktop_nonce=… ends in the
// galaxia:// deep link, and the code exchanges for a desktop session of the same user.
func TestDesktopSignInThroughGitHub(t *testing.T) {
	f, _ := newLinkingFixture(t)
	tag := uuid.NewString()[:8]
	login := "desk" + tag
	cleanupUsersByEmail(t, f, login+"@example.com")

	rec := f.do("GET", "/api/auth/github/login?desktop_nonce=nonce-"+tag, "", "")
	authURL, _ := url.Parse(rec.Header().Get("Location"))
	code := "code-" + login
	f.site.users[code] = githubapp.GitHubUser{ID: 9_900_000 + int64(tag[2]), Login: login}
	f.site.verifier[code] = authURL.Query().Get("code_challenge")
	rec = f.do("GET", "/api/auth/github/callback?code="+code+"&state="+authURL.Query().Get("state"), "", "", oauthBindCookies(t, rec)...)
	deep, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || deep == nil || deep.Scheme != "galaxia" || deep.Query().Get("nonce") != "nonce-"+tag {
		t.Fatalf("desktop callback: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			t.Fatal("the desktop flow must not set a browser session")
		}
	}
	body := `{"code":"` + deep.Query().Get("code") + `","nonce":"nonce-` + tag + `"}`
	rec = f.do("POST", "/api/auth/desktop/exchange", body, "")
	raw, _ := io.ReadAll(rec.Body)
	var out struct {
		SessionToken string `json:"sessionToken"`
		User         struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	_ = json.Unmarshal(raw, &out)
	if rec.Code != 200 || out.SessionToken == "" || !strings.EqualFold(out.User.Email, login+"@example.com") {
		t.Fatalf("desktop exchange: %d %s", rec.Code, raw)
	}
	if rec := f.do("POST", "/api/auth/desktop/exchange", body, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("desktop code reuse: %d", rec.Code)
	}
}
