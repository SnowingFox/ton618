package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

type fakeSSOUser struct {
	Sub           string
	Email         string
	EmailVerified *bool
	Name          string
	AvatarURL     string
	Nonce         string
	Challenge     string
	OmitIDToken   bool
}

type fakeSSOIdP struct {
	mu         sync.Mutex
	secret     string
	issuer     string
	client     string
	codes      map[string]fakeSSOUser
	tokenCalls atomic.Int32
}

func newFakeSSOIdP(t *testing.T, clientID, secret string) (*httptest.Server, *fakeSSOIdP) {
	t.Helper()
	idp := &fakeSSOIdP{
		secret: secret,
		client: clientID,
		codes:  map[string]fakeSSOUser{},
	}
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 ts.URL,
				"authorization_endpoint": ts.URL + "/oauth/authorize",
				"token_endpoint":         ts.URL + "/oauth/token",
				"userinfo_endpoint":      ts.URL + "/oauth/userinfo",
			})
		case "/oauth/token":
			idp.tokenCalls.Add(1)
			_ = r.ParseForm()
			code := r.Form.Get("code")
			if r.Form.Get("client_id") != idp.client || r.Form.Get("client_secret") != idp.secret {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			idp.mu.Lock()
			u, ok := idp.codes[code]
			idp.mu.Unlock()
			if !ok {
				http.Error(w, "bad code", http.StatusBadRequest)
				return
			}
			if u.Challenge != "" {
				sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				got := base64.RawURLEncoding.EncodeToString(sum[:])
				if got != u.Challenge {
					http.Error(w, "pkce mismatch", http.StatusBadRequest)
					return
				}
			}
			resp := map[string]any{"access_token": "sso_at_" + code}
			if !u.OmitIDToken {
				resp["id_token"] = makeTestHS256IDToken(idp.secret, map[string]any{
					"iss":   ts.URL,
					"sub":   u.Sub,
					"aud":   idp.client,
					"iat":   time.Now().Unix(),
					"exp":   time.Now().Add(5 * time.Minute).Unix(),
					"nonce": u.Nonce,
				})
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "/oauth/userinfo":
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer sso_at_")
			idp.mu.Lock()
			u, ok := idp.codes[tok]
			idp.mu.Unlock()
			if !ok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			out := map[string]any{
				"sub":   u.Sub,
				"email": u.Email,
				"name":  u.Name,
			}
			if u.AvatarURL != "" {
				out["picture"] = u.AvatarURL
			}
			if u.EmailVerified != nil {
				out["email_verified"] = *u.EmailVerified
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	idp.issuer = ts.URL
	t.Cleanup(ts.Close)
	return ts, idp
}

func makeTestSSOAuth(ts *httptest.Server, cfg config.SSOConfig) *auth.SSOOAuth {
	sso := auth.NewSSOOAuth(cfg)
	sso.Client = ts.Client()
	return sso
}

func makeTestHS256IDToken(secret string, claims map[string]any) string {
	hb, _ := json.Marshal(map[string]any{"alg": "HS256", "typ": "JWT"})
	pb, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(pb)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(in))
	return in + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (f *githubAuthFixture) ssoSignIn(t *testing.T, idp *fakeSSOIdP, u fakeSSOUser, returnTo, desktopNonce string) (cookie, location string, bindCookies []*http.Cookie, cbPath string) {
	t.Helper()
	q := url.Values{}
	if returnTo != "" {
		q.Set("return", returnTo)
	}
	if desktopNonce != "" {
		q.Set("desktop_nonce", desktopNonce)
	}
	loginPath := "/api/auth/sso/login"
	if encoded := q.Encode(); encoded != "" {
		loginPath += "?" + encoded
	}
	rec := f.do("GET", loginPath, "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("sso login: %d %s", rec.Code, rec.Body)
	}
	authURL, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse authURL: %v", err)
	}
	u.Nonce = authURL.Query().Get("nonce")
	u.Challenge = authURL.Query().Get("code_challenge")
	code := "sso-" + uuid.NewString()[:8]
	idp.mu.Lock()
	idp.codes[code] = u
	idp.mu.Unlock()

	bindCookies = oauthBindCookies(t, rec)
	cbPath = "/api/auth/sso/callback?code=" + code + "&state=" + url.QueryEscape(authURL.Query().Get("state"))
	cbRec := f.do("GET", cbPath, "", "", bindCookies...)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("sso callback: %d %s", cbRec.Code, cbRec.Body)
	}
	for _, c := range cbRec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			cookie = c.Value
		}
	}
	return cookie, cbRec.Header().Get("Location"), bindCookies, cbPath
}

type ssoMeView struct {
	UserID            string   `json:"userId"`
	Name              string   `json:"name"`
	Email             string   `json:"email"`
	AvatarURL         string   `json:"avatarUrl"`
	ActiveWorkspaceID string   `json:"activeWorkspaceId"`
	CSRFToken         string   `json:"csrfToken"`
	Identities        []string `json:"identities"`
}

func (f *githubAuthFixture) ssoMe(t *testing.T, cookie string) ssoMeView {
	t.Helper()
	rec := f.remote("GET", "/api/auth/me", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	var m ssoMeView
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("unmarshal me: %v", err)
	}
	return m
}

func TestSSOAuthProvidersAndMachineListener(t *testing.T) {
	f, _ := newLinkingFixture(t)

	rec := f.do("GET", "/api/auth/providers", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("providers: %d", rec.Code)
	}
	var prov AuthProviders
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)
	if prov.SSO || prov.SSOName != "" {
		t.Fatalf("SSO should be off by default: %+v", prov)
	}
	if r := f.do("GET", "/api/auth/sso/login", "", ""); r.Code != http.StatusNotFound {
		t.Fatalf("unconfigured login: %d %s", r.Code, r.Body)
	}
	if r := f.do("GET", "/api/auth/sso/callback?code=x&state=y", "", ""); r.Header().Get("Location") != "/signin?error=sso_not_configured" {
		t.Fatalf("unconfigured callback: %d %s", r.Code, r.Header().Get("Location"))
	}

	ts, _ := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID:     "sso-cid",
		ClientSecret: "sso-sec",
		Name:         "Company SSO",
		Issuer:       ts.URL,
		PKCE:         true,
	})
	rec = f.do("GET", "/api/auth/providers", "", "")
	prov = AuthProviders{}
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)
	if !prov.SSO || prov.SSOName != "Company SSO" {
		t.Fatalf("providers with SSO on: %+v", prov)
	}

	jRec := f.do("GET", "/api/auth/sso/login?format=json&return=%2Fsettings", "", "")
	if jRec.Code != http.StatusOK || jRec.Header().Get("Cache-Control") != cacheNoStore {
		t.Fatalf("format=json: %d cc=%q body=%s", jRec.Code, jRec.Header().Get("Cache-Control"), jRec.Body)
	}
	var jOut map[string]string
	_ = json.Unmarshal(jRec.Body.Bytes(), &jOut)
	if !strings.HasPrefix(jOut["url"], ts.URL+"/oauth/authorize?") {
		t.Fatalf("unexpected authorize url: %q", jOut["url"])
	}

	mh := f.srv.MachineHandler(f.srv.Router())
	for _, p := range []string{"/api/auth/sso/login", "/api/auth/sso/callback?code=a&state=b"} {
		mRec := httptest.NewRecorder()
		mh.ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, p, nil))
		if mRec.Code != http.StatusNotFound {
			t.Fatalf("machine listener allowed %s: %d", p, mRec.Code)
		}
	}
}

func TestSSOWebSignInAndReturningAvatarSync(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID:     "sso-cid",
		ClientSecret: "sso-sec",
		Name:         "Company SSO",
		Issuer:       ts.URL,
		PKCE:         true,
	})

	tag := uuid.NewString()[:8]
	email := "sso-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email)
	verified := true

	cookie, loc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub:           "emp-" + tag,
		Email:         email,
		EmailVerified: &verified,
		Name:          "Grace Hopper",
		AvatarURL:     "https://cdn.example.com/grace-v1.png",
	}, "/threads/42", "")
	if cookie == "" || loc != "/threads/42" {
		t.Fatalf("initial sign-in: cookie=%q loc=%q", cookie, loc)
	}
	me1 := f.ssoMe(t, cookie)
	if me1.Email != email || me1.Name != "Grace Hopper" || me1.AvatarURL != "https://cdn.example.com/grace-v1.png" {
		t.Fatalf("me1: %+v", me1)
	}
	if strings.Join(me1.Identities, ",") != "sso" {
		t.Fatalf("me1 identities = %v, want [sso]", me1.Identities)
	}

	cookie2, loc2, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub:           "emp-" + tag,
		Email:         email,
		EmailVerified: &verified,
		Name:          "Different Name",
		AvatarURL:     "https://cdn.example.com/grace-v2.png",
	}, "//evil.example", "")
	if cookie2 == "" || loc2 != "/" {
		t.Fatalf("returning sign-in (unsafe return must sanitize to /): cookie=%q loc=%q", cookie2, loc2)
	}
	me2 := f.ssoMe(t, cookie2)
	if me2.UserID != me1.UserID || me2.AvatarURL != "https://cdn.example.com/grace-v2.png" || me2.Name != "Grace Hopper" {
		t.Fatalf("me2 after avatar refresh: %+v", me2)
	}

	mustExecAPI(t, f.store, `UPDATE users SET name = '' WHERE id = $1`, me1.UserID)
	cookie3, _, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub:           "emp-" + tag,
		Email:         email,
		EmailVerified: &verified,
		Name:          "Admiral Grace",
		AvatarURL:     "",
	}, "/", "")
	me3 := f.ssoMe(t, cookie3)
	if me3.AvatarURL != "https://cdn.example.com/grace-v2.png" || me3.Name != "Admiral Grace" {
		t.Fatalf("me3 after empty-name fill & omitted avatar: %+v", me3)
	}
}

func TestSSOTrustEmailAndEmailInUse(t *testing.T) {
	f, g := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")

	tag := uuid.NewString()[:8]
	verifiedEmail := "link-" + tag + "@example.com"
	squatEmail := "squat-" + tag + "@example.com"
	freshEmail := "fresh-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, verifiedEmail, squatEmail, freshEmail)

	gCookie, _ := f.googleSignIn(t, g, auth.GoogleUser{
		Sub:           "g-" + tag,
		Email:         verifiedEmail,
		EmailVerified: true,
		Name:          "Ada",
		Picture:       "https://cdn.example.com/google-old.png",
	}, "")
	googleMe := f.ssoMe(t, gCookie)

	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: false,
	})
	_, loc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "sso-unverified-" + tag, Email: verifiedEmail, Name: "Ada SSO",
	}, "/", "")
	if loc != "/signin?error=email_in_use" {
		t.Fatalf("unverified SSO onto existing email: loc=%q, want email_in_use", loc)
	}

	cFresh, locFresh, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "sso-fresh-" + tag, Email: freshEmail, Name: "Fresh User",
	}, "/", "")
	if cFresh == "" || locFresh != "/" {
		t.Fatalf("fresh unverified SSO: cookie=%q loc=%q", cFresh, locFresh)
	}
	cFresh2, locFresh2, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "sso-fresh-" + tag, Email: freshEmail, Name: "Fresh User",
	}, "/", "")
	if cFresh2 == "" || locFresh2 != "/" {
		t.Fatalf("returning unverified SSO: cookie=%q loc=%q", cFresh2, locFresh2)
	}

	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: true,
	})
	cLinked, locLinked, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "sso-linked-" + tag, Email: verifiedEmail, Name: "Ada SSO", AvatarURL: "https://cdn.example.com/sso-new.png",
	}, "/", "")
	if cLinked == "" || locLinked != "/" {
		t.Fatalf("TrustEmail linking: cookie=%q loc=%q", cLinked, locLinked)
	}
	linkedMe := f.ssoMe(t, cLinked)
	if linkedMe.UserID != googleMe.UserID || linkedMe.AvatarURL != "https://cdn.example.com/sso-new.png" {
		t.Fatalf("linked user mismatch: got %+v, google=%+v", linkedMe, googleMe)
	}

	mustExecAPI(t, f.store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, "sq-sso-"+tag)
	mustExecAPI(t, f.store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Squatter', 'owner')`, "usr-sq-sso-"+tag, "sq-sso-"+tag, squatEmail)
	_, locSquat, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "sso-squat-" + tag, Email: squatEmail, Name: "Real Owner",
	}, "/", "")
	if locSquat != "/signin?error=email_in_use" {
		t.Fatalf("SSO onto unverified account: loc=%q, want email_in_use", locSquat)
	}
}

func TestSSOCallbackLoginCSRFReplayAndIdPError(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: true,
	})

	tag := uuid.NewString()[:8]
	email := "csrf-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email)

	errRec := f.do("GET", "/api/auth/sso/callback?error=access_denied&state=x", "", "")
	if errRec.Header().Get("Location") != "/signin?error=sso_access_denied" {
		t.Fatalf("access_denied redirect: %s", errRec.Header().Get("Location"))
	}

	login := f.do("GET", "/api/auth/sso/login?return=%2F", "", "")
	_ = oauthBindCookies(t, login)
	authURL, _ := url.Parse(login.Header().Get("Location"))
	code := "c-" + tag
	idp.mu.Lock()
	idp.codes[code] = fakeSSOUser{Sub: "sub-" + tag, Email: email, Nonce: authURL.Query().Get("nonce"), Challenge: authURL.Query().Get("code_challenge")}
	idp.mu.Unlock()
	cb := "/api/auth/sso/callback?code=" + code + "&state=" + authURL.Query().Get("state")
	noCookieRec := f.do("GET", cb, "", "")
	if noCookieRec.Header().Get("Location") != "/signin?error=browser_mismatch" {
		t.Fatalf("no binding cookie: %s", noCookieRec.Header().Get("Location"))
	}
	for _, c := range noCookieRec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.Value != "" {
			t.Fatal("session set without binding cookie")
		}
	}

	login2 := f.do("GET", "/api/auth/sso/login?return=%2F", "", "")
	bind2 := oauthBindCookies(t, login2)
	authURL2, _ := url.Parse(login2.Header().Get("Location"))
	idp.mu.Lock()
	idp.codes[code+"2"] = fakeSSOUser{Sub: "sub-" + tag, Email: email, Nonce: authURL2.Query().Get("nonce"), Challenge: authURL2.Query().Get("code_challenge")}
	idp.mu.Unlock()
	wrongRec := f.do("GET", "/api/auth/sso/callback?code="+code+"2&state="+authURL2.Query().Get("state"), "", "", &http.Cookie{Name: bind2[0].Name, Value: "forged"})
	if wrongRec.Header().Get("Location") != "/signin?error=browser_mismatch" {
		t.Fatalf("wrong binding cookie: %s", wrongRec.Header().Get("Location"))
	}

	cookie, loc, bindCookies, cbPath := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "sub-" + tag, Email: email}, "/", "")
	if cookie == "" || loc != "/" {
		t.Fatalf("valid sign-in: cookie=%q loc=%q", cookie, loc)
	}
	replay := f.do("GET", cbPath, "", "", bindCookies...)
	if replay.Header().Get("Location") != "/signin?error=invalid_state" {
		t.Fatalf("replay callback: %s", replay.Header().Get("Location"))
	}
}

func TestSSODesktopHandoffAndCLILogin(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: true,
	})

	tag := uuid.NewString()[:8]
	email := "desk-sso-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email)

	nonce := "dn-" + tag
	cookie, loc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub:       "desk-" + tag,
		Email:     email,
		Name:      "Desktop User",
		AvatarURL: "https://cdn.example.com/desk.png",
	}, "/", nonce)
	if cookie != "" {
		t.Fatal("desktop handoff must not set browser session cookie")
	}
	deep, err := url.Parse(loc)
	if err != nil || deep.Scheme != "ton618" || deep.Query().Get("nonce") != nonce {
		t.Fatalf("desktop deep link: %q err=%v", loc, err)
	}
	body := `{"code":"` + deep.Query().Get("code") + `","nonce":"` + nonce + `"}`
	exRec := f.do("POST", "/api/auth/desktop/exchange", body, "")
	raw, _ := io.ReadAll(exRec.Body)
	var exOut struct {
		SessionToken string `json:"sessionToken"`
		User         struct {
			Email     string `json:"email"`
			AvatarURL string `json:"avatarUrl"`
		} `json:"user"`
	}
	_ = json.Unmarshal(raw, &exOut)
	if exRec.Code != http.StatusOK || exOut.SessionToken == "" || exOut.User.Email != email || exOut.User.AvatarURL != "https://cdn.example.com/desk.png" {
		t.Fatalf("desktop exchange: %d %s", exRec.Code, raw)
	}
	if again := f.do("POST", "/api/auth/desktop/exchange", body, ""); again.Code != http.StatusUnauthorized {
		t.Fatalf("desktop code replay: %d", again.Code)
	}

	webCookie, _, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "desk-" + tag, Email: email}, "/", "")
	me := f.ssoMe(t, webCookie)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/cli/approve", strings.NewReader(`{"state":"cli-st","callbackUrl":"http://127.0.0.1:43210/callback"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.CSRFHeader, me.CSRFToken)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: webCookie})
	appRec := httptest.NewRecorder()
	f.srv.Router().ServeHTTP(appRec, req)
	if appRec.Code != http.StatusOK {
		t.Fatalf("cli approve: %d %s", appRec.Code, appRec.Body)
	}
	var appOut struct {
		RedirectURL string `json:"redirectUrl"`
	}
	_ = json.Unmarshal(appRec.Body.Bytes(), &appOut)
	cbURL, _ := url.Parse(appOut.RedirectURL)
	cliEx := f.do("POST", "/api/auth/cli/exchange", `{"code":"`+cbURL.Query().Get("code")+`","state":"cli-st"}`, "")
	if cliEx.Code != http.StatusOK || !strings.Contains(cliEx.Body.String(), `"token"`) {
		t.Fatalf("cli exchange: %d %s", cliEx.Code, cliEx.Body)
	}
}

type failingKVStore struct {
	*kv.Memory
	setErr  error
	incrErr error
}

func (f *failingKVStore) SetValue(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if f.setErr != nil {
		return f.setErr
	}
	return f.Memory.SetValue(ctx, key, val, ttl)
}

func (f *failingKVStore) Incr(ctx context.Context, key string, window time.Duration) (int64, error) {
	if f.incrErr != nil {
		return 0, f.incrErr
	}
	return f.Memory.Incr(ctx, key, window)
}

type captureAuditSink struct {
	telemetry.NoopSink
	mu      sync.Mutex
	entries []telemetry.AuditEntry
}

func (c *captureAuditSink) Audit(e telemetry.AuditEntry) {
	c.mu.Lock()
	c.entries = append(c.entries, e)
	c.mu.Unlock()
}

func (c *captureAuditSink) hasAction(action string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.Action == action {
			return true
		}
	}
	return false
}

type failingRandReader struct{}

func (failingRandReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func TestSSORateLimitConcurrencyAndFailClosedErrors(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true,
	})

	// 1. Login rate limit (M-3): 20 allowed per IP per minute, 21st returns 429 + Retry-After with no binding cookie.
	router := f.srv.Router()
	doFrom := func(ip, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = ip + ":54321"
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < ssoLoginLimitPerIP; i++ {
		r := doFrom("198.51.100.10", "/api/auth/sso/login?format=json")
		if r.Code != http.StatusOK {
			t.Fatalf("login %d: %d %s", i+1, r.Code, r.Body)
		}
	}
	blockedLogin := doFrom("198.51.100.10", "/api/auth/sso/login?format=json")
	if blockedLogin.Code != http.StatusTooManyRequests || blockedLogin.Header().Get("Retry-After") == "" {
		t.Fatalf("login flood not rate-limited: %d retry=%q body=%s", blockedLogin.Code, blockedLogin.Header().Get("Retry-After"), blockedLogin.Body)
	}
	if len(blockedLogin.Result().Cookies()) != 0 {
		t.Fatalf("rate-limited login must not set binding cookie: %v", blockedLogin.Result().Cookies())
	}

	// 2. Callback rate limit (M-3): 30 allowed per IP per minute, 31st returns 429 + Retry-After before any upstream call.
	beforeTokenCalls := idp.tokenCalls.Load()
	for i := 0; i < ssoCallbackLimitPerIP; i++ {
		r := doFrom("198.51.100.11", "/api/auth/sso/callback?code=fake&state=unknown")
		if r.Code != http.StatusFound {
			t.Fatalf("callback %d: %d", i+1, r.Code)
		}
	}
	blockedCB := doFrom("198.51.100.11", "/api/auth/sso/callback?code=fake&state=unknown")
	if blockedCB.Code != http.StatusTooManyRequests || blockedCB.Header().Get("Retry-After") == "" {
		t.Fatalf("callback flood not rate-limited: %d retry=%q body=%s", blockedCB.Code, blockedCB.Header().Get("Retry-After"), blockedCB.Body)
	}
	if idp.tokenCalls.Load() != beforeTokenCalls {
		t.Fatalf("callback flood hit upstream token endpoint: %d", idp.tokenCalls.Load()-beforeTokenCalls)
	}

	// 3. Concurrency cap (M-3): when semaphore is saturated, callback returns 503 + Retry-After without calling upstream.
	loginRec := doFrom("198.51.100.12", "/api/auth/sso/login?return=%2F")
	bind := oauthBindCookies(t, loginRec)
	authURL, _ := url.Parse(loginRec.Header().Get("Location"))
	f.srv.ssoExchSem = make(chan struct{}, 1)
	f.srv.ssoExchSem <- struct{}{} // occupy sole slot
	busyRec := doFrom("198.51.100.12", "/api/auth/sso/callback?code=c&state="+authURL.Query().Get("state"), bind...)
	<-f.srv.ssoExchSem
	if busyRec.Code != http.StatusServiceUnavailable || busyRec.Header().Get("Retry-After") == "" {
		t.Fatalf("saturated concurrency cap: %d retry=%q body=%s", busyRec.Code, busyRec.Header().Get("Retry-After"), busyRec.Body)
	}
	if idp.tokenCalls.Load() != beforeTokenCalls {
		t.Fatal("saturated concurrency cap must not hit upstream token endpoint")
	}

	// 4. Sanitized KV error (L-1): never leak internal store errors in public JSON.
	origKV := f.srv.kv
	f.srv.kv = &failingKVStore{Memory: kv.NewMemory(), setErr: errors.New("dial tcp 10.0.0.42:6379: redis internal failure")}
	errRec := doFrom("198.51.100.13", "/api/auth/sso/login?format=json")
	f.srv.kv = origKV
	if errRec.Code != http.StatusInternalServerError || strings.Contains(errRec.Body.String(), "10.0.0.42") || strings.Contains(errRec.Body.String(), "redis") {
		t.Fatalf("KV error leaked backend details: %d %s", errRec.Code, errRec.Body)
	}

	// 5. CSPRNG failure fails closed (L-2): returns HTTP 500 and sets no cookie.
	origRand := apiRandReader
	apiRandReader = failingRandReader{}
	t.Cleanup(func() { apiRandReader = origRand })
	randRec := doFrom("198.51.100.14", "/api/auth/sso/login?format=json")
	apiRandReader = origRand
	if randRec.Code != http.StatusInternalServerError || len(randRec.Result().Cookies()) != 0 {
		t.Fatalf("CSPRNG failure did not fail closed: %d cookies=%v body=%s", randRec.Code, randRec.Result().Cookies(), randRec.Body)
	}

	// 6. Rate-limit counter Incr error fails closed (L-4): both login and callback return 503 + Retry-After
	// without setting cookies, creating flow state, or hitting upstream token endpoint.
	beforeIncrTokenCalls := idp.tokenCalls.Load()
	f.srv.kv = &failingKVStore{Memory: kv.NewMemory(), incrErr: errors.New("counter store unreachable")}
	loginIncrErr := doFrom("198.51.100.15", "/api/auth/sso/login?format=json")
	cbIncrErr := doFrom("198.51.100.15", "/api/auth/sso/callback?code=c&state=s")
	f.srv.kv = origKV
	if loginIncrErr.Code != http.StatusServiceUnavailable || loginIncrErr.Header().Get("Retry-After") == "" || len(loginIncrErr.Result().Cookies()) != 0 {
		t.Fatalf("login Incr error must fail closed 503: %d retry=%q cookies=%v body=%s", loginIncrErr.Code, loginIncrErr.Header().Get("Retry-After"), loginIncrErr.Result().Cookies(), loginIncrErr.Body)
	}
	if cbIncrErr.Code != http.StatusServiceUnavailable || cbIncrErr.Header().Get("Retry-After") == "" {
		t.Fatalf("callback Incr error must fail closed 503: %d retry=%q body=%s", cbIncrErr.Code, cbIncrErr.Header().Get("Retry-After"), cbIncrErr.Body)
	}
	if idp.tokenCalls.Load() != beforeIncrTokenCalls {
		t.Fatal("callback Incr error must not hit upstream token endpoint")
	}
}

func TestSSOAllowlistEnforcement(t *testing.T) {
	f, _ := newLinkingFixture(t)
	auditSink := &captureAuditSink{}
	f.srv.telemetry = auditSink
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")

	tag := uuid.NewString()[:8]
	allowedEmail := "alice-" + tag + "@example.com"
	deniedEmail := "bob-" + tag + "@example.com"
	domainEmail := "carol@team-" + tag + ".example.com"
	suffixTrickEmail := "mallory@evil-team-" + tag + ".example.com"
	cleanupUsersByEmail(t, f, allowedEmail, deniedEmail, domainEmail, suffixTrickEmail)
	verified := true
	unverified := false

	// 1. Exact-email allowlist: listed user (case-insensitive) passes; non-listed user rejected without provisioning or session.
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true,
		Allowlist: []string{allowedEmail},
	})
	cookie, loc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "al-1-" + tag, Email: strings.ToUpper(allowedEmail), EmailVerified: &verified, Name: "Alice",
	}, "/", "")
	if cookie == "" || loc != "/" {
		t.Fatalf("allowlisted user should succeed: cookie=%q loc=%q", cookie, loc)
	}

	// Unlisted user rejected (web AND desktop handoff) with sso_not_allowed, zero session, zero user row, and audit entry.
	for _, dn := range []string{"", "desk-nonce-" + tag} {
		deniedCookie, deniedLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
			Sub: "al-2-" + tag, Email: deniedEmail, EmailVerified: &verified, Name: "Bob",
		}, "/", dn)
		if deniedCookie != "" || deniedLoc != "/signin?error=sso_not_allowed" {
			t.Fatalf("non-listed user (desktop=%q): cookie=%q loc=%q", dn, deniedCookie, deniedLoc)
		}
	}
	if _, err := f.store.GetUserByEmailGlobal(context.Background(), deniedEmail); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("non-listed user must not be provisioned in DB: err=%v", err)
	}
	if !auditSink.hasAction("auth.sso_denied") {
		t.Fatal("expected auth.sso_denied audit entry for rejected allowlist sign-in")
	}

	// Unverified email claim without TrustEmail must fail closed when allowlist is active.
	unvCookie, unvLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "al-unv-" + tag, Email: allowedEmail, EmailVerified: &unverified, Name: "Spoof",
	}, "/", "")
	if unvCookie != "" || unvLoc != "/signin?error=sso_not_allowed" {
		t.Fatalf("unverified email must be rejected by allowlist: cookie=%q loc=%q", unvCookie, unvLoc)
	}

	// Missing/empty email from IdP must also fail closed before any DB writes.
	var usersBefore int
	_ = f.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&usersBefore)
	missCookie, missLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "al-missing-" + tag, Email: "", EmailVerified: &verified, Name: "NoEmail",
	}, "/", "")
	var usersAfter int
	_ = f.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&usersAfter)
	if missCookie != "" || missLoc != "/signin?error=sso_not_allowed" || usersAfter != usersBefore {
		t.Fatalf("missing email must fail with sso_not_allowed before writes: cookie=%q loc=%q users %d->%d", missCookie, missLoc, usersBefore, usersAfter)
	}

	// 2. Domain allowlist (@domain): matches exact domain, rejects suffix trick.
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: true,
		Allowlist: []string{"@team-" + tag + ".example.com"},
	})
	domCookie, domLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "dom-1-" + tag, Email: domainEmail, Name: "Carol",
	}, "/", "")
	if domCookie == "" || domLoc != "/" {
		t.Fatalf("domain-allowlisted user should succeed: cookie=%q loc=%q", domCookie, domLoc)
	}
	trickCookie, trickLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "dom-2-" + tag, Email: suffixTrickEmail, Name: "Mallory",
	}, "/", "")
	if trickCookie != "" || trickLoc != "/signin?error=sso_not_allowed" {
		t.Fatalf("domain suffix trick must be rejected: cookie=%q loc=%q", trickCookie, trickLoc)
	}
	if _, err := f.store.GetUserByEmailGlobal(context.Background(), suffixTrickEmail); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("suffix-trick user must not be provisioned: err=%v", err)
	}
}

func TestSSOIdentityNamespacePreventsCrossIdPCollision(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts1, idp1 := newFakeSSOIdP(t, "cid-shared", "sec-1")
	ts2, idp2 := newFakeSSOIdP(t, "cid-shared", "sec-2")
	ts3, idp3 := newFakeSSOIdP(t, "cid-other", "sec-3")

	tag := uuid.NewString()[:8]
	sharedSub := "emp-42-" + tag
	email1 := "ns-alice-" + tag + "@example.com"
	email2 := "ns-bob-" + tag + "@example.com"
	email3 := "ns-carol-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email1, email2, email3)
	verified := true

	// 1. User signs in via IdP 1 with sub = sharedSub.
	f.srv.ssoOAuth = makeTestSSOAuth(ts1, config.SSOConfig{
		ClientID: "cid-shared", ClientSecret: "sec-1", Issuer: ts1.URL, PKCE: true,
	})
	ns1 := f.srv.ssoOAuth.IdentityNamespace()
	c1, loc1, _, _ := f.ssoSignIn(t, idp1, fakeSSOUser{
		Sub: sharedSub, Email: email1, EmailVerified: &verified, Name: "Alice IdP1",
	}, "/", "")
	if c1 == "" || loc1 != "/" {
		t.Fatalf("IdP 1 sign-in: cookie=%q loc=%q", c1, loc1)
	}
	me1 := f.ssoMe(t, c1)

	// Verify DB row stores provider_namespace = ns1, claim-scoped provider_user_id, and raw sub in profile.
	scopedKey1 := f.srv.ssoOAuth.ScopedProviderUserID(auth.SSOUser{Sub: sharedSub, SubClaim: "sub"})
	ident1, err := f.store.GetUserIdentityScoped(context.Background(), "sso", ns1, scopedKey1)
	if err != nil || ident1.UserID != me1.UserID || ident1.ProviderNamespace != ns1 || ident1.Profile["sub"] != sharedSub || ident1.Profile["subClaim"] != "sub" {
		t.Fatalf("unexpected IdP 1 identity row: %+v err=%v", ident1, err)
	}

	// 2. Switch server to IdP 2 (different Issuer, same ClientID) returning the EXACT SAME sub!
	// Must NOT collide onto Alice's account; must provision a separate account for Bob.
	f.srv.ssoOAuth = makeTestSSOAuth(ts2, config.SSOConfig{
		ClientID: "cid-shared", ClientSecret: "sec-2", Issuer: ts2.URL, PKCE: true,
	})
	c2, loc2, _, _ := f.ssoSignIn(t, idp2, fakeSSOUser{
		Sub: sharedSub, Email: email2, EmailVerified: &verified, Name: "Bob IdP2",
	}, "/", "")
	if c2 == "" || loc2 != "/" {
		t.Fatalf("IdP 2 sign-in: cookie=%q loc=%q", c2, loc2)
	}
	me2 := f.ssoMe(t, c2)
	if me2.UserID == me1.UserID || me2.Email != email2 {
		t.Fatalf("CROSS-IDP SUB COLLISION: IdP 2 user landed on IdP 1 account! me1=%+v me2=%+v", me1, me2)
	}

	// 3. Switch ClientID (cid-other) returning the EXACT SAME sub -> also must NOT collide!
	f.srv.ssoOAuth = makeTestSSOAuth(ts3, config.SSOConfig{
		ClientID: "cid-other", ClientSecret: "sec-3", Issuer: ts3.URL, PKCE: true,
	})
	c3, loc3, _, _ := f.ssoSignIn(t, idp3, fakeSSOUser{
		Sub: sharedSub, Email: email3, EmailVerified: &verified, Name: "Carol OtherClient",
	}, "/", "")
	if c3 == "" || loc3 != "/" {
		t.Fatalf("IdP 3 sign-in: cookie=%q loc=%q", c3, loc3)
	}
	me3 := f.ssoMe(t, c3)
	if me3.UserID == me1.UserID || me3.UserID == me2.UserID || me3.Email != email3 {
		t.Fatalf("CROSS-CLIENT SUB COLLISION: me1=%+v me2=%+v me3=%+v", me1, me2, me3)
	}

	// 4. DB-level CHECK constraint prevents inserting an un-namespaced SSO identity row.
	if _, err := f.store.UpsertUserIdentity(context.Background(), db.UserIdentityRow{
		UserID: me1.UserID, Provider: "sso", ProviderNamespace: "", ProviderUserID: "bare-sub-" + tag, Email: email1,
	}); err == nil {
		t.Fatal("DB CHECK constraint must reject provider='sso' with empty provider_namespace")
	}
}
