package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
)

func TestLoadOrCreateLocalSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "local-secret")
	s1, created, err := auth.LoadOrCreateLocalSecret(path)
	if err != nil || !created || !strings.HasPrefix(s1, auth.LocalSecretPrefix) {
		t.Fatalf("create: %q %v %v", s1, created, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", info.Mode(), err)
	}
	s2, created, err := auth.LoadOrCreateLocalSecret(path)
	if err != nil || created || s2 != s1 {
		t.Fatalf("reload: %q %v %v", s2, created, err)
	}
	_ = os.WriteFile(path, []byte("garbage"), 0o600)
	if _, _, err := auth.LoadOrCreateLocalSecret(path); err == nil {
		t.Fatal("malformed secret should fail, not be replaced silently")
	}
}

// With GALAXIA_LOCAL_TRUST=secret a container that reaches the main port from 127.0.0.1 and
// forges `Host: 127.0.0.1` is anonymous; the secret (bearer or cookie) is the local owner.
func TestLocalTrustSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local-secret")
	secret, _, err := auth.LoadOrCreateLocalSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(trust string) *auth.Service {
		return auth.NewService(newMemStore(), kv.NewMemory(), config.Config{AuthMode: "local", LocalTrust: trust}, auth.Options{LocalSecret: secret})
	}
	req := func(host, bearer, cookie string) *http.Request {
		r := httptest.NewRequest("GET", "/api/auth/whoami", nil)
		r.RemoteAddr = "127.0.0.1:40000"
		r.Host = host
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: cookie})
		}
		return r
	}
	for _, tc := range []struct {
		name, trust, host, bearer, cookie string
		want                              auth.PrincipalKind
		wantErr                           bool
	}{
		{"secret mode, forged local host", config.LocalTrustSecret, "127.0.0.1:8618", "", "", auth.PrincipalAnonymous, false},
		{"secret mode, bearer secret", config.LocalTrustSecret, "host.docker.internal:8618", secret, "", auth.PrincipalLocalOwner, false},
		{"secret mode, cookie", config.LocalTrustSecret, "127.0.0.1:8618", "", secret, auth.PrincipalLocalOwner, false},
		{"secret mode, wrong cookie", config.LocalTrustSecret, "127.0.0.1:8618", "", "galaxia_ls_nope", auth.PrincipalAnonymous, false},
		{"secret mode, wrong bearer", config.LocalTrustSecret, "127.0.0.1:8618", auth.LocalSecretPrefix + "nope", "", "", true},
		{"loopback mode, local host", config.LocalTrustLoopback, "127.0.0.1:8618", "", "", auth.PrincipalLocalOwner, false},
		{"loopback mode, container host", config.LocalTrustLoopback, "host.docker.internal:8618", "", "", auth.PrincipalAnonymous, false},
	} {
		p, err := mk(tc.trust).Resolve(req(tc.host, tc.bearer, tc.cookie))
		if (err != nil) != tc.wantErr || (!tc.wantErr && p.Kind != tc.want) {
			t.Fatalf("%s: %+v %v", tc.name, p, err)
		}
	}
	// Never on the machine listener, even with the secret.
	r := req("127.0.0.1:8628", secret, "")
	r = r.WithContext(auth.WithUntrustedListener(r.Context()))
	if _, err := mk(config.LocalTrustSecret).Resolve(r); err == nil {
		t.Fatal("local secret accepted on the machine listener")
	}
	// The desktop daemon registers with the secret; without it (secret mode) it is refused.
	svc := mk(config.LocalTrustSecret)
	authn := svc.NodeAuthenticator()
	if id, err := authn(req("127.0.0.1:8618", secret, ""), node.RegisterPayload{NodeID: "desktop-1"}); err != nil || id.Kind != "daemon" {
		t.Fatalf("daemon with secret: %+v %v", id, err)
	}
	if _, err := authn(req("127.0.0.1:8618", "", ""), node.RegisterPayload{NodeID: "desktop-1"}); err == nil {
		t.Fatal("tokenless daemon accepted in secret mode")
	}
	if _, err := svc.ResolveToken(context.Background(), secret); err == nil {
		t.Fatal("ResolveToken must not accept the local secret (it is only valid as a request credential)")
	}
}

func TestLocalLoginHandler(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local-secret")
	secret, _, _ := auth.LoadOrCreateLocalSecret(path)
	svc := auth.NewService(newMemStore(), kv.NewMemory(), config.Config{AuthMode: "local", LocalTrust: config.LocalTrustSecret}, auth.Options{LocalSecret: secret})
	h := svc.LocalLoginHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/threads?x=1&ls="+secret, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/threads?x=1" {
		t.Fatalf("login: %d %v", rec.Code, rec.Header())
	}
	c := rec.Result().Cookies()
	if len(c) != 1 || c[0].Name != auth.LocalSecretCookie || c[0].Value != secret || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie: %+v", c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/?ls=galaxia_ls_wrong", nil))
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong secret: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/threads", nil))
	if rec.Code != 204 {
		t.Fatalf("pass-through: %d", rec.Code)
	}
	if got := auth.LocalLoginURL("http://127.0.0.1:8618/", secret); got != "http://127.0.0.1:8618/?ls="+secret {
		t.Fatalf("login url %q", got)
	}
}

// TestLocalLoginHintNeverContainsTheSecret (TON-22): the startup log line explains how to
// build the login link from the 0600 file, and never carries the secret itself.
func TestLocalLoginHintNeverContainsTheSecret(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "local-secret")
	secret, _, err := auth.LoadOrCreateLocalSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	hint := auth.LocalLoginHint("http://127.0.0.1:8618/", path)
	if strings.Contains(hint, secret) || strings.Contains(hint, auth.LocalSecretPrefix) {
		t.Fatalf("hint leaks the secret: %q", hint)
	}
	if !strings.Contains(hint, `http://127.0.0.1:8618/?ls=$(cat `+path+`)`) {
		t.Fatalf("hint should show how to build the link from %s: %q", path, hint)
	}
}
