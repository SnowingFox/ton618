package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func signHS256JWT(t *testing.T, secret string, header, claims map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hb)
	pEnc := base64.RawURLEncoding.EncodeToString(pb)
	signingInput := hEnc + "." + pEnc
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig
}

func TestSSOOAuthDiscoveryCacheAndOverrides(t *testing.T) {
	var discCalls atomic.Int32
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		discCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 ts.URL,
			"authorization_endpoint": ts.URL + "/oauth/authorize",
			"token_endpoint":         ts.URL + "/oauth/token",
			"userinfo_endpoint":      ts.URL + "/oauth/userinfo",
			"jwks_uri":               ts.URL + "/.well-known/jwks.json",
		})
	}))
	defer ts.Close()

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	sso := NewSSOOAuth(config.SSOConfig{
		ClientID:     "cid-1",
		ClientSecret: "sec-1",
		Issuer:       ts.URL,
		AuthURL:      ts.URL + "/custom/authorize?prompt=login",
		PKCE:         true,
	})
	sso.Client = ts.Client()
	sso.nowFn = func() time.Time { return now }

	u1, err := sso.AuthorizeURL(context.Background(), "https://app.example.com/api/auth/sso/callback", "st-1", "verifier-1", "nonce-1")
	if err != nil {
		t.Fatalf("AuthorizeURL 1: %v", err)
	}
	u2, err := sso.AuthorizeURL(context.Background(), "https://app.example.com/api/auth/sso/callback", "st-2", "verifier-2", "nonce-2")
	if err != nil {
		t.Fatalf("AuthorizeURL 2: %v", err)
	}
	if discCalls.Load() != 1 {
		t.Fatalf("discovery calls = %d, want 1 (cached)", discCalls.Load())
	}

	parsed, err := url.Parse(u1)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/custom/authorize" {
		t.Fatalf("explicit AuthURL override not used: %s", u1)
	}
	q := parsed.Query()
	if q.Get("prompt") != "login" || q.Get("client_id") != "cid-1" || q.Get("state") != "st-1" ||
		q.Get("nonce") != "nonce-1" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		q.Get("response_type") != "code" || q.Get("scope") != "openid email profile" {
		t.Fatalf("unexpected authorize query: %s", parsed.RawQuery)
	}
	_ = u2

	// Advance past 1h cache TTL -> refreshes discovery.
	now = now.Add(61 * time.Minute)
	if _, err := sso.AuthorizeURL(context.Background(), "https://app.example.com/api/auth/sso/callback", "st-3", "verifier-3", "nonce-3"); err != nil {
		t.Fatalf("AuthorizeURL 3: %v", err)
	}
	if discCalls.Load() != 2 {
		t.Fatalf("discovery calls after TTL = %d, want 2", discCalls.Load())
	}
}

func TestSSOOAuthDiscoveryRejectsIssuerMismatchAndBadEndpoint(t *testing.T) {
	var ts *httptest.Server
	mode := "mismatch"
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "mismatch":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 "https://other.example.com",
				"authorization_endpoint": ts.URL + "/a",
				"token_endpoint":         ts.URL + "/t",
				"userinfo_endpoint":      ts.URL + "/u",
			})
		case "bad_endpoint":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 ts.URL,
				"authorization_endpoint": "javascript:alert(1)",
				"token_endpoint":         ts.URL + "/t",
				"userinfo_endpoint":      ts.URL + "/u",
			})
		}
	}))
	defer ts.Close()

	sso := NewSSOOAuth(config.SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: ts.URL, PKCE: true})
	sso.Client = ts.Client()
	if _, err := sso.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err == nil {
		t.Fatal("expected error for discovery issuer mismatch")
	}

	mode = "bad_endpoint"
	sso2 := NewSSOOAuth(config.SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: ts.URL, PKCE: true})
	sso2.Client = ts.Client()
	if _, err := sso2.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err == nil {
		t.Fatal("expected error for invalid discovered authorization_endpoint")
	}
}

func TestSSOOAuthExplicitURLsAndPKCEOffNoOpenID(t *testing.T) {
	var gotVerifier, gotGrant, gotSecret string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			gotVerifier = r.Form.Get("code_verifier")
			gotGrant = r.Form.Get("grant_type")
			gotSecret = r.Form.Get("client_secret")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-1"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             987654321012345,
				"email":          "Ada@Example.COM",
				"nickname":       "Ada",
				"avatar_url":     "https://cdn.example.com/ada.png",
				"email_verified": "true",
			})
		default:
			t.Errorf("unexpected path %s (discovery must not be called)", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	sso := NewSSOOAuth(config.SSOConfig{
		ClientID:     "cid",
		ClientSecret: "sec-123",
		AuthURL:      ts.URL + "/authorize",
		TokenURL:     ts.URL + "/token",
		UserInfoURL:  ts.URL + "/userinfo",
		Scopes:       []string{"email", "profile"},
		PKCE:         false,
	})
	sso.Client = ts.Client()
	authURL, err := sso.AuthorizeURL(context.Background(), "https://app.example.com/cb", "st-1", "", "ignored-nonce")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	q := mustParseURL(t, authURL).Query()
	if q.Get("code_challenge") != "" || q.Get("code_challenge_method") != "" {
		t.Fatalf("PKCE disabled should omit challenge: %s", authURL)
	}
	if q.Get("nonce") != "" {
		t.Fatalf("non-openid scopes should omit nonce: %s", authURL)
	}

	u, err := sso.ExchangeAndFetchUser(context.Background(), "code-1", "https://app.example.com/cb", "", "")
	if err != nil {
		t.Fatalf("ExchangeAndFetchUser: %v", err)
	}
	if gotVerifier != "" || gotGrant != "authorization_code" || gotSecret != "sec-123" {
		t.Fatalf("token form mismatch: verifier=%q grant=%q", gotVerifier, gotGrant)
	}
	if u.Sub != "987654321012345" || u.Email != "ada@example.com" || u.Name != "Ada" || u.AvatarURL != "https://cdn.example.com/ada.png" || !u.EmailVerified {
		t.Fatalf("unexpected user: %+v", u)
	}
}

func TestSSOOAuthIDTokenVerificationAndFallbacks(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	secret := "shared-hmac-secret"

	newTestServer := func(idToken string, userInfo map[string]any) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "at-1",
					"id_token":     idToken,
				})
			case "/userinfo":
				_ = json.NewEncoder(w).Encode(userInfo)
			default:
				http.NotFound(w, r)
			}
		}))
	}

	makeSSO := func(ts *httptest.Server) *SSOOAuth {
		sso := NewSSOOAuth(config.SSOConfig{
			ClientID:     "client-a",
			ClientSecret: secret,
			Issuer:       "https://sso.example.com/",
			AuthURL:      ts.URL + "/auth",
			TokenURL:     ts.URL + "/token",
			UserInfoURL:  ts.URL + "/userinfo",
			PKCE:         true,
		})
		sso.Client = ts.Client()
		sso.nowFn = func() time.Time { return now }
		return sso
	}

	// 1. Valid HS256 id_token + fallback claims from id_token when absent in userinfo.
	validIDTok := signHS256JWT(t, secret, map[string]any{"alg": "HS256", "typ": "JWT"}, map[string]any{
		"iss":            "https://sso.example.com",
		"sub":            "sub-42",
		"aud":            []string{"other", "client-a"},
		"azp":            "client-a",
		"iat":            now.Add(-10 * time.Second).Unix(),
		"exp":            now.Add(5 * time.Minute).Unix(),
		"nbf":            now.Add(-1 * time.Minute).Unix(),
		"nonce":          "nonce-ok",
		"email":          "fallback@example.com",
		"email_verified": true,
		"name":           "Fallback Name",
		"picture":        "https://cdn.example.com/from-id.png",
	})
	ts := newTestServer(validIDTok, map[string]any{
		"sub":  "sub-42",
		"name": "Primary Name",
	})
	u, err := makeSSO(ts).ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "ver", "nonce-ok")
	ts.Close()
	if err != nil {
		t.Fatalf("valid HS256 failed: %v", err)
	}
	if u.Sub != "sub-42" || u.Email != "fallback@example.com" || u.Name != "Primary Name" || u.AvatarURL != "https://cdn.example.com/from-id.png" || !u.EmailVerified {
		t.Fatalf("unexpected merged user: %+v", u)
	}

	baseClaims := func(over map[string]any) map[string]any {
		m := map[string]any{
			"iss":   "https://sso.example.com",
			"sub":   "s",
			"aud":   "client-a",
			"iat":   now.Unix(),
			"exp":   now.Add(time.Minute).Unix(),
			"nonce": "n",
		}
		for k, v := range over {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}

	// 2. Rejections: alg=none, crit header, bad sig, expired, future nbf, iat checks, aud/azp checks, iss, nonce, sub mismatch.
	badCases := []struct {
		name     string
		idToken  string
		userInfo map[string]any
		nonce    string
	}{
		{
			name:     "alg none",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "none"}, baseClaims(nil)),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "unsupported crit header",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256", "crit": []string{"exp"}}, baseClaims(nil)),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "bad HS256 signature",
			idToken:  signHS256JWT(t, "wrong-secret", map[string]any{"alg": "HS256"}, baseClaims(nil)),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "expired past skew",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"exp": now.Add(-2 * time.Minute).Unix()})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "nbf in future past skew",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"exp": now.Add(10 * time.Minute).Unix(), "nbf": now.Add(2 * time.Minute).Unix()})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "missing iat",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"iat": nil})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "non-numeric iat",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"iat": "now"})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "future iat beyond skew",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"iat": now.Add(3 * time.Minute).Unix(), "exp": now.Add(10 * time.Minute).Unix()})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "stale iat older than max age",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"iat": now.Add(-16 * time.Minute).Unix(), "exp": now.Add(10 * time.Minute).Unix()})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "wrong aud",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"aud": "someone-else"})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "multi aud missing azp",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"aud": []string{"client-a", "other"}})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "multi aud wrong azp",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"aud": []string{"client-a", "other"}, "azp": "other"})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "single aud wrong azp",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"aud": "client-a", "azp": "other"})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "wrong iss",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"iss": "https://evil.example.com"})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "wrong nonce",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"nonce": "wrong"})),
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "expected",
		},
		{
			name:     "sub mismatch userinfo vs id_token",
			idToken:  signHS256JWT(t, secret, map[string]any{"alg": "HS256"}, baseClaims(map[string]any{"sub": "sub-1"})),
			userInfo: map[string]any{"sub": "sub-2", "email": "a@example.com"},
			nonce:    "n",
		},
		{
			name:     "malformed jwt",
			idToken:  "not-a-jwt",
			userInfo: map[string]any{"sub": "s", "email": "a@example.com"},
			nonce:    "n",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(tc.idToken, tc.userInfo)
			defer s.Close()
			if _, err := makeSSO(s).ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "ver", tc.nonce); err == nil {
				t.Fatalf("case %q: expected error, got nil", tc.name)
			}
		})
	}
}

func TestSSOOAuthAppLevelErrorAndClaimOverridesAndAvatarSanitization(t *testing.T) {
	// HTTP 200 with {"code": 401} must be rejected.
	tsErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok"})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "invalid token"})
		}
	}))
	defer tsErr.Close()
	ssoErr := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s", AuthURL: tsErr.URL + "/a", TokenURL: tsErr.URL + "/token", UserInfoURL: tsErr.URL + "/userinfo", Scopes: []string{"email", "profile"}, PKCE: false,
	})
	ssoErr.Client = tsErr.Client()
	if _, err := ssoErr.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "", ""); err == nil {
		t.Fatal("HTTP 200 with {code: 401} must be rejected")
	}

	// Custom claims + TrustEmail + invalid avatar dropped without failing login (pure OAuth2 mode).
	tsCustom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok"})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":       0,
				"emp_no":     "E-1007",
				"corp_mail":  "bob@example.com",
				"full_name":  "Bob Builder",
				"photo_href": "javascript:alert(1)",
			})
		}
	}))
	defer tsCustom.Close()
	ssoCustom := NewSSOOAuth(config.SSOConfig{
		ClientID:     "c",
		ClientSecret: "s",
		AuthURL:      tsCustom.URL + "/a",
		TokenURL:     tsCustom.URL + "/token",
		UserInfoURL:  tsCustom.URL + "/userinfo",
		Scopes:       []string{"email", "profile"},
		TrustEmail:   true,
		SubClaim:     "emp_no",
		EmailClaim:   "corp_mail",
		NameClaim:    "full_name",
		AvatarClaim:  "photo_href",
	})
	ssoCustom.Client = tsCustom.Client()
	u, err := ssoCustom.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "", "")
	if err != nil {
		t.Fatalf("custom claims failed: %v", err)
	}
	if u.Sub != "E-1007" || u.Email != "bob@example.com" || u.Name != "Bob Builder" || u.AvatarURL != "" || !u.EmailVerified {
		t.Fatalf("unexpected custom user: %+v", u)
	}
}

func TestSanitizeSSOAvatarURL(t *testing.T) {
	if got := SanitizeSSOAvatarURL("https://cdn.example.com/u/1.png?s=128", true); got != "https://cdn.example.com/u/1.png?s=128" {
		t.Fatalf("valid https rejected: %q", got)
	}
	if got := SanitizeSSOAvatarURL("http://127.0.0.1:9000/a.png", false); got != "http://127.0.0.1:9000/a.png" {
		t.Fatalf("loopback http in non-prod rejected: %q", got)
	}
	if got := SanitizeSSOAvatarURL("http://127.0.0.1:9000/a.png", true); got != "" {
		t.Fatalf("loopback http in prod must be rejected: %q", got)
	}
	for _, bad := range []string{
		"http://cdn.example.com/a.png",
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"https://user:pass@cdn.example.com/a.png",
		"https:///no-host.png",
		"https://cdn.example.com/" + strings.Repeat("a", 2100),
		"https://cdn.example.com/a\nb.png",
	} {
		if got := SanitizeSSOAvatarURL(bad, false); got != "" {
			t.Errorf("SanitizeSSOAvatarURL(%q) = %q, want empty", bad, got)
		}
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}
