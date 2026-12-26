package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

type pwHarness struct {
	srv    *Server
	router http.Handler
}

func newPasswordHarness(t *testing.T, store *db.DB, cfg config.Config) pwHarness {
	t.Helper()
	return newPasswordHarnessAt(store, cfg, time.Now)
}

func newPasswordHarnessAt(store *db.DB, cfg config.Config, now func() time.Time) pwHarness {
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{Now: now})
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem})
	return pwHarness{srv: srv, router: srv.Router()}
}

func (h pwHarness) do(method, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.9:40000"
	req.Host = "ton618.example.com"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	return rec
}

func createPasswordUser(t *testing.T, store *db.DB, username, email, password string) string {
	t.Helper()
	ctx := context.Background()
	u, _, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{Email: email, Name: username})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreatePasswordAccount(ctx, u.ID, username, hash); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, u.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, u.WorkspaceID)
	})
	return u.ID
}

// TestPasswordSignInOffByDefault: without TON618_PASSWORD_SIGNIN the hosted-style server
// reports password:false (and email:false) and /api/auth/password/* does not exist.
func TestPasswordSignInOffByDefault(t *testing.T) {
	store := openAPITestDB(t)
	suffix := uuid.NewString()[:8]
	createPasswordUser(t, store, "off"+suffix, "", "an-existing-password")
	prod := config.Config{Addr: "127.0.0.1:8000", AuthMode: "jwt", Env: "production", PublicURL: "https://ton618.example.com",
		Email: config.EmailConfig{Provider: "dev_log", SignIn: config.EmailSignInOff}}
	h := newPasswordHarness(t, store, prod)
	if h.srv.passwordSvc != nil {
		t.Fatal("password service built without the flag")
	}
	rec := h.do(http.MethodGet, "/api/auth/providers", "", nil)
	var p AuthProviders
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
		t.Fatalf("providers: %d %s", rec.Code, rec.Body)
	}
	if p.Password || p.Email || !strings.Contains(rec.Body.String(), `"password":false`) {
		t.Fatalf("providers must report password:false and email:false: %s", rec.Body)
	}
	login := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"off`+suffix+`","password":"an-existing-password"}`, nil)
	change := h.do(http.MethodPost, "/api/auth/password/change", `{}`, nil)
	if login.Code != http.StatusNotFound || change.Code == http.StatusOK {
		t.Fatalf("flag off: login %d %s, change %d %s", login.Code, login.Body, change.Code, change.Body)
	}
	if len(login.Result().Cookies()) != 0 {
		t.Fatal("flag off: a cookie was set")
	}
}

func TestPasswordSignInFlow(t *testing.T) {
	store := openAPITestDB(t)
	suffix := uuid.NewString()[:8]
	alice, bob, carol := "alice"+suffix, "bob"+suffix, "carol"+suffix
	aliceID := createPasswordUser(t, store, alice, alice+"@example.com", "alice-password-1")
	createPasswordUser(t, store, bob, "", "bob-password-12")
	carolID := createPasswordUser(t, store, carol, "", "carol-password-1")
	if err := store.SetPasswordAccountDisabled(context.Background(), carolID, true); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Addr: "127.0.0.1:8000", AuthMode: "jwt", Env: "production", PublicURL: "https://ton618.example.com",
		PasswordSignIn: true, PasswordAllowlist: []string{alice, carol}}
	h := newPasswordHarness(t, store, cfg)

	rec := h.do(http.MethodGet, "/api/auth/providers", "", nil)
	if !strings.Contains(rec.Body.String(), `"password":true`) {
		t.Fatalf("providers: %s", rec.Body)
	}

	// Same answer for wrong password, unknown user, disabled user and a user off the allowlist.
	var firstErr string
	for _, body := range []string{
		`{"username":"` + alice + `","password":"wrong-password"}`,
		`{"username":"nobody` + suffix + `","password":"alice-password-1"}`,
		`{"username":"` + carol + `","password":"carol-password-1"}`,
		`{"username":"` + bob + `","password":"bob-password-12"}`,
	} {
		r := h.do(http.MethodPost, "/api/auth/password/login", body, nil)
		if r.Code != http.StatusUnauthorized || len(r.Result().Cookies()) != 0 {
			t.Fatalf("%s: %d %s", body, r.Code, r.Body)
		}
		var e struct{ Code, Message string }
		_ = json.Unmarshal(r.Body.Bytes(), &e)
		if firstErr == "" {
			firstErr = e.Code + "|" + e.Message
		} else if e.Code+"|"+e.Message != firstErr {
			t.Fatalf("error differs (enumeration): %q vs %q", e.Code+"|"+e.Message, firstErr)
		}
	}

	// Cross-site form post is refused before any check.
	if r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+alice+`","password":"alice-password-1"}`,
		map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d %s", r.Code, r.Body)
	}
	if r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+alice+`","password":"alice-password-1"}`,
		map[string]string{"Origin": "https://evil.example"}); r.Code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d %s", r.Code, r.Body)
	}

	// Right password (by email): session cookie HttpOnly + Secure + SameSite=Lax.
	r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+strings.ToUpper(alice)+`@example.com","password":"alice-password-1","return":"//evil.example"}`, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("login: %d %s", r.Code, r.Body)
	}
	if strings.Contains(r.Body.String(), "alice-password-1") || strings.Contains(r.Body.String(), "argon2") {
		t.Fatalf("response leaks the password or hash: %s", r.Body)
	}
	var out struct {
		CSRFToken string `json:"csrfToken"`
		Return    string `json:"return"`
	}
	_ = json.Unmarshal(r.Body.Bytes(), &out)
	if out.Return != "/" || out.CSRFToken == "" {
		t.Fatalf("login body: %s", r.Body)
	}
	var session *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			session = c
		}
	}
	if session == nil || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie: %+v", session)
	}
	me := h.do(http.MethodGet, "/api/auth/me", "", nil, session)
	if me.Code != 200 || !strings.Contains(me.Body.String(), `"userId":"`+aliceID+`"`) {
		t.Fatalf("me: %d %s", me.Code, me.Body)
	}

	// Change password: needs the CSRF token on a cookie session, the right current password,
	// and a long enough new one.
	csrf := map[string]string{auth.CSRFHeader: out.CSRFToken}
	if c := h.do(http.MethodPost, "/api/auth/password/change", `{"currentPassword":"wrong-password","newPassword":"alice-new-password"}`, csrf, session); c.Code != http.StatusUnauthorized {
		t.Fatalf("change with wrong current: %d %s", c.Code, c.Body)
	}
	if c := h.do(http.MethodPost, "/api/auth/password/change", `{"currentPassword":"alice-password-1","newPassword":"short"}`, csrf, session); c.Code != http.StatusBadRequest {
		t.Fatalf("change to short: %d %s", c.Code, c.Body)
	}
	if c := h.do(http.MethodPost, "/api/auth/password/change", `{"currentPassword":"alice-password-1","newPassword":"alice-new-password"}`, csrf, session); c.Code != http.StatusOK {
		t.Fatalf("change: %d %s", c.Code, c.Body)
	}
	if r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+alice+`","password":"alice-password-1"}`, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("old password after change: %d", r.Code)
	}
	if r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+alice+`","password":"alice-new-password"}`, nil); r.Code != http.StatusOK {
		t.Fatalf("new password: %d %s", r.Code, r.Body)
	}
}

func TestPasswordSignInLockout(t *testing.T) {
	store := openAPITestDB(t)
	suffix := uuid.NewString()[:8]
	user := "lock" + suffix
	createPasswordUser(t, store, user, "", "the-right-password")
	cfg := config.Config{Addr: "127.0.0.1:8000", AuthMode: "jwt", PublicURL: "https://ton618.example.com", PasswordSignIn: true}
	h := newPasswordHarness(t, store, cfg)
	for i := 0; i < auth.PasswordLockoutThreshold; i++ {
		if r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+user+`","password":"wrong-password"}`, nil); r.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, r.Code)
		}
	}
	r := h.do(http.MethodPost, "/api/auth/password/login", `{"username":"`+user+`","password":"the-right-password"}`, nil)
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" || len(r.Result().Cookies()) != 0 {
		t.Fatalf("locked: %d %s", r.Code, r.Body)
	}
}

// TestPasswordLoginIgnoresSpoofedCFConnectingIPByDefault (TON-269):
// Without explicit proxy trust (TON618_TRUST_CF_CONNECTING_IP), rotating CF-Connecting-IP on a
// loopback peer (nginx/Caddy/Docker reverse proxy) must NOT bypass PasswordIPLimit.
func TestPasswordLoginIgnoresSpoofedCFConnectingIPByDefault(t *testing.T) {
	store := openAPITestDB(t)
	suffix := uuid.NewString()[:8]
	cfg := config.Config{
		Addr:           "127.0.0.1:8000",
		AuthMode:       "jwt",
		PublicURL:      "https://ton618.example.com",
		PasswordSignIn: true,
	}
	// Attempts are counted in fixed windows of 15 minutes. The clock stands still, so that the run never crosses into
	// the next one, where the count starts again.
	began := time.Now()
	h := newPasswordHarnessAt(store, cfg, func() time.Time { return began })
	doLoopback := func(i int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/password/login",
			strings.NewReader(`{"username":"nobody-`+suffix+`-`+string(rune('a'+i%26))+string(rune('0'+i/26))+`","password":"wrong-password"}`))
		req.RemoteAddr = "127.0.0.1:40000"
		req.Host = "ton618.example.com"
		req.Header.Set("Content-Type", "application/json")
		// Rotate CF-Connecting-IP on every request to simulate spoofing behind nginx/Caddy.
		req.Header.Set("CF-Connecting-IP", "198.51.100."+string(rune('1'+i%9)))
		rec := httptest.NewRecorder()
		h.router.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < auth.PasswordIPLimit; i++ {
		if rec := doLoopback(i); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: got %d, want 401 (%s)", i, rec.Code, rec.Body.String())
		}
	}
	if rec := doLoopback(auth.PasswordIPLimit); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("SECURITY VIOLATION: rotating CF-Connecting-IP bypassed PasswordIPLimit on loopback proxy: got %d, want 429 (%s)", rec.Code, rec.Body.String())
	}
}
