package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// TON-187: pre-rename wire names (X-Ton618-* headers, ton618_* cookies) are still accepted;
// responses carry the new X-Galaxia-* names.

func TestCSRFAcceptsLegacyHeaderOnAmbientLocalOwner(t *testing.T) {
	f := newListenerFixtureWith(t, config.LocalTrustLoopback)
	do := func(headers map[string]string) int {
		req := httptest.NewRequest("POST", "/api/attachments/upload", strings.NewReader("--x--\r\n"))
		req.RemoteAddr = "127.0.0.1:40000"
		req.Host = "127.0.0.1:8661"
		req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		req.Header.Set("Origin", "http://127.0.0.1:5178")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: f.localSecret})
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		f.main.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := do(nil); code != http.StatusForbidden {
		t.Fatalf("multipart without CSRF header: %d, want 403", code)
	}
	if code := do(map[string]string{auth.LegacyCSRFHeader: "1"}); code == http.StatusForbidden {
		t.Fatalf("legacy %s header was rejected", auth.LegacyCSRFHeader)
	}
	if code := do(map[string]string{auth.CSRFHeader: "1"}); code == http.StatusForbidden {
		t.Fatalf("current %s header was rejected", auth.CSRFHeader)
	}
	if auth.LegacyCSRFHeader != "X-Ton618-CSRF" || auth.CSRFHeader != "X-Galaxia-CSRF" {
		t.Fatalf("CSRF header names: new=%q legacy=%q", auth.CSRFHeader, auth.LegacyCSRFHeader)
	}
}

func TestActingThreadHeaderAcceptsLegacyName(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(LegacyActingThreadHeader, "th-old")
	if got := actingThreadFrom(req); got != "th-old" {
		t.Fatalf("actingThreadFrom(legacy) = %q", got)
	}
	req.Header.Set(ActingThreadHeader, "th-new")
	if got := actingThreadFrom(req); got != "th-new" {
		t.Fatalf("actingThreadFrom(both) = %q, want the new header to win", got)
	}
	if ActingThreadHeader != "X-Galaxia-Acting-Thread" || LegacyActingThreadHeader != "X-Ton618-Acting-Thread" {
		t.Fatalf("acting-thread header names: new=%q legacy=%q", ActingThreadHeader, LegacyActingThreadHeader)
	}
}

func TestFromBrowserSeesLegacyCookies(t *testing.T) {
	for _, name := range []string{auth.LegacyLocalSecretCookie, auth.LegacyMockSessionCookie, auth.LegacySessionCookie} {
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(&http.Cookie{Name: name, Value: "x"})
		if !fromBrowser(req) {
			t.Errorf("fromBrowser with legacy cookie %s = false", name)
		}
	}
	if auth.LegacyLocalSecretCookie != "ton618_ls" || auth.LegacyMockSessionCookie != "ton618_mock_session" || auth.LegacySessionCookie != "ton618_session" {
		t.Fatal("legacy cookie names changed")
	}
}

func TestMockSessionHeaderSetsBothNames(t *testing.T) {
	rec := httptest.NewRecorder()
	setMockSessionHeader(rec)
	if rec.Header().Get("X-Galaxia-Mock-Session") != "1" || rec.Header().Get("X-Ton618-Mock-Session") != "1" {
		t.Fatalf("mock session headers = %v", rec.Header())
	}
}

func TestOAuthBindCookieAcceptsLegacyName(t *testing.T) {
	s := &Server{cfg: config.Config{PublicURL: "http://localhost:8618"}}
	state := "state-abc"
	rec := httptest.NewRecorder()
	want := s.bindOAuthBrowser(rec, httptest.NewRequest("GET", "/", nil), state, 10*time.Minute)
	var nonce string
	for _, c := range rec.Result().Cookies() {
		if c.Name == oauthBindCookieName(state) {
			nonce = c.Value
		}
	}
	if nonce == "" || !strings.HasPrefix(oauthBindCookieName(state), "galaxia_oauth_") {
		t.Fatalf("bind did not set the new cookie: %v", rec.Result().Cookies())
	}
	if !strings.HasPrefix(legacyOAuthBindCookieName(state), "ton618_oauth_") {
		t.Fatalf("legacy cookie name = %q", legacyOAuthBindCookieName(state))
	}

	// A sign-in round trip started before the upgrade carries the legacy cookie name.
	legacyReq := httptest.NewRequest("GET", "/", nil)
	legacyReq.AddCookie(&http.Cookie{Name: legacyOAuthBindCookieName(state), Value: nonce})
	if !s.oauthBrowserMatches(httptest.NewRecorder(), legacyReq, state, want) {
		t.Fatal("legacy ton618_oauth_ cookie was not matched")
	}
	// Wrong nonce is still rejected.
	badReq := httptest.NewRequest("GET", "/", nil)
	badReq.AddCookie(&http.Cookie{Name: legacyOAuthBindCookieName(state), Value: "other-nonce"})
	if s.oauthBrowserMatches(httptest.NewRecorder(), badReq, state, want) {
		t.Fatal("wrong legacy nonce accepted")
	}
}
