package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func padBigInt(n *big.Int, size int) []byte {
	b := n.Bytes()
	if len(b) >= size {
		return b[len(b)-size:]
	}
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return out
}

func rsaToJWK(kid, alg string, pub *rsa.PublicKey) map[string]any {
	eb := big.NewInt(int64(pub.E)).Bytes()
	m := map[string]any{
		"kty": "RSA",
		"use": "sig",
		"kid": kid,
		"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(eb),
	}
	if alg != "" {
		m["alg"] = alg
	}
	return m
}

func ecToJWK(kid, alg, crv string, coordSize int, pub *ecdsa.PublicKey) map[string]any {
	m := map[string]any{
		"kty": "EC",
		"use": "sig",
		"kid": kid,
		"crv": crv,
		"x":   base64.RawURLEncoding.EncodeToString(padBigInt(pub.X, coordSize)),
		"y":   base64.RawURLEncoding.EncodeToString(padBigInt(pub.Y, coordSize)),
	}
	if alg != "" {
		m["alg"] = alg
	}
	return m
}

func edToJWK(kid string, pub ed25519.PublicKey) map[string]any {
	return map[string]any{
		"kty": "OKP",
		"use": "sig",
		"kid": kid,
		"crv": "Ed25519",
		"alg": "EdDSA",
		"x":   base64.RawURLEncoding.EncodeToString(pub),
	}
}

func signAsymmetricJWT(t *testing.T, alg, kid string, key any, claims map[string]any) string {
	t.Helper()
	hdr := map[string]any{"alg": alg, "typ": "JWT"}
	if kid != "" {
		hdr["kid"] = kid
	}
	hb, _ := json.Marshal(hdr)
	pb, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(pb)

	var sig []byte
	var err error
	switch alg {
	case "RS256":
		sig, err = rsa.SignPKCS1v15(rand.Reader, key.(*rsa.PrivateKey), crypto.SHA256, hashBytes(crypto.SHA256, []byte(in)))
	case "PS256":
		sig, err = rsa.SignPSS(rand.Reader, key.(*rsa.PrivateKey), crypto.SHA256, hashBytes(crypto.SHA256, []byte(in)), &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	case "ES256":
		r, s, e := ecdsa.Sign(rand.Reader, key.(*ecdsa.PrivateKey), hashBytes(crypto.SHA256, []byte(in)))
		err = e
		sig = append(padBigInt(r, 32), padBigInt(s, 32)...)
	case "EdDSA":
		sig = ed25519.Sign(key.(ed25519.PrivateKey), []byte(in))
	default:
		t.Fatalf("unsupported test alg %s", alg)
	}
	if err != nil {
		t.Fatalf("sign %s: %v", alg, err)
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestSSOAsymmetricJWKSAndKeyConfusion(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	otherRSA, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ec384Key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var currentToken string
	jwksKeys := []map[string]any{
		rsaToJWK("rsa-rs256", "RS256", &rsaKey.PublicKey),
		rsaToJWK("rsa-ps256", "PS256", &rsaKey.PublicKey),
		ecToJWK("ec-256", "ES256", "P-256", 32, &ecKey.PublicKey),
		ecToJWK("ec-384", "ES384", "P-384", 48, &ec384Key.PublicKey),
		edToJWK("ed-1", edPub),
	}

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tok := currentToken
		keys := append([]map[string]any(nil), jwksKeys...)
		mu.Unlock()
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 ts.URL,
				"authorization_endpoint": ts.URL + "/authorize",
				"token_endpoint":         ts.URL + "/token",
				"userinfo_endpoint":      ts.URL + "/userinfo",
				"jwks_uri":               ts.URL + "/jwks.json",
			})
		case "/jwks.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "id_token": tok})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"sub": "u-1", "email": "ada@example.com", "email_verified": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	sso := NewSSOOAuth(config.SSOConfig{
		ClientID:     "cid-jwks",
		ClientSecret: "client-secret",
		Issuer:       ts.URL,
		PKCE:         true,
	})
	sso.Client = ts.Client()
	sso.nowFn = func() time.Time { return now }

	claims := func() map[string]any {
		return map[string]any{
			"iss":   ts.URL,
			"sub":   "u-1",
			"aud":   "cid-jwks",
			"iat":   now.Unix(),
			"exp":   now.Add(5 * time.Minute).Unix(),
			"nonce": "nonce-1",
		}
	}

	// Valid RS256, PS256, ES256, EdDSA all verify cleanly.
	for _, tc := range []struct {
		alg, kid string
		key      any
	}{
		{"RS256", "rsa-rs256", rsaKey},
		{"PS256", "rsa-ps256", rsaKey},
		{"ES256", "ec-256", ecKey},
		{"EdDSA", "ed-1", edPriv},
	} {
		t.Run("valid_"+tc.alg, func(t *testing.T) {
			mu.Lock()
			currentToken = signAsymmetricJWT(t, tc.alg, tc.kid, tc.key, claims())
			mu.Unlock()
			u, err := sso.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "ver", "nonce-1")
			if err != nil {
				t.Fatalf("%s failed: %v", tc.alg, err)
			}
			if u.Sub != "u-1" || u.Email != "ada@example.com" {
				t.Fatalf("%s unexpected user: %+v", tc.alg, u)
			}
		})
	}

	// Negative tests: tampered sig, wrong RSA key, RS256-vs-PS256 alg mismatch, curve mismatch, HS256-with-RSA-pubkey confusion, no JWKS available.
	badTokens := map[string]string{
		"wrong_rsa_key":    signAsymmetricJWT(t, "RS256", "rsa-rs256", otherRSA, claims()),
		"tampered_es256":   signAsymmetricJWT(t, "ES256", "ec-256", ecKey, claims()) + "x",
		"alg_mismatch_pss": signAsymmetricJWT(t, "PS256", "rsa-rs256", rsaKey, claims()), // JWK alg is RS256
		"crv_mismatch":     signAsymmetricJWT(t, "ES256", "ec-384", ecKey, claims()),     // JWK crv is P-384
		"hs256_rsa_confusion": signHS256JWT(t, base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes()), map[string]any{
			"alg": "HS256", "kid": "rsa-rs256",
		}, claims()),
	}
	for name, tok := range badTokens {
		t.Run("reject_"+name, func(t *testing.T) {
			mu.Lock()
			currentToken = tok
			mu.Unlock()
			if _, err := sso.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "ver", "nonce-1"); err == nil {
				t.Fatalf("%s: expected rejection, got nil", name)
			}
		})
	}

	// Explicit endpoints with NO Issuer and NO JWKSURL must reject asymmetric ID token (fail closed).
	ssoNoJWKS := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid-jwks", ClientSecret: "sec",
		AuthURL: ts.URL + "/authorize", TokenURL: ts.URL + "/token", UserInfoURL: ts.URL + "/userinfo", PKCE: true,
	})
	ssoNoJWKS.Client = ts.Client()
	ssoNoJWKS.nowFn = func() time.Time { return now }
	mu.Lock()
	currentToken = signAsymmetricJWT(t, "RS256", "rsa-rs256", rsaKey, claims())
	mu.Unlock()
	if _, err := ssoNoJWKS.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "ver", "nonce-1"); err == nil {
		t.Fatal("asymmetric token without JWKS must fail closed")
	}
}

func TestSSOKeyRotationAndRefreshThrottling(t *testing.T) {
	key1, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	key2, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	var mu sync.Mutex
	var jwksFetches atomic.Int32
	keys := []map[string]any{ecToJWK("k1", "ES256", "P-256", 32, &key1.PublicKey)}
	var currentToken string

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tok := currentToken
		curKeys := append([]map[string]any(nil), keys...)
		mu.Unlock()
		switch r.URL.Path {
		case "/jwks.json":
			jwksFetches.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": curKeys})
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "id_token": tok})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"sub": "u1", "email": "u@example.com", "email_verified": true})
		}
	}))
	defer ts.Close()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	sso := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: ts.URL + "/a", TokenURL: ts.URL + "/token", UserInfoURL: ts.URL + "/userinfo", JWKSURL: ts.URL + "/jwks.json",
		PKCE: true,
	})
	sso.Client = ts.Client()
	sso.nowFn = func() time.Time { return now }

	mkTok := func(kid string, k *ecdsa.PrivateKey) string {
		return signAsymmetricJWT(t, "ES256", kid, k, map[string]any{
			"sub": "u1", "aud": "cid", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": "n1",
		})
	}

	// Warm cache with k1.
	mu.Lock()
	currentToken = mkTok("k1", key1)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err != nil {
		t.Fatalf("k1 initial: %v", err)
	}
	if jwksFetches.Load() != 1 {
		t.Fatalf("jwks fetches = %d, want 1", jwksFetches.Load())
	}

	// Rotate to k2 at t+5s: within 30s throttle window, unknown kid MUST NOT trigger JWKS flood!
	now = now.Add(5 * time.Second)
	mu.Lock()
	keys = []map[string]any{ecToJWK("k2", "ES256", "P-256", 32, &key2.PublicKey)}
	currentToken = mkTok("k2", key2)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err == nil {
		t.Fatal("expected throttled unknown kid failure within 30s")
	}
	if jwksFetches.Load() != 1 {
		t.Fatalf("throttled unknown kid triggered refresh! fetches=%d", jwksFetches.Load())
	}

	// Advance past 30s throttle window -> unknown kid triggers 1 refresh and verifies k2!
	now = now.Add(30 * time.Second)
	mu.Lock()
	currentToken = mkTok("k2", key2)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err != nil {
		t.Fatalf("k2 after rotation refresh failed: %v", err)
	}
	if jwksFetches.Load() != 2 {
		t.Fatalf("jwks fetches after rotation = %d, want 2", jwksFetches.Load())
	}
}

func TestSSORequiresIDTokenInOIDCMode(t *testing.T) {
	cases := []struct {
		name  string
		token map[string]any
	}{
		{"missing_id_token", map[string]any{"access_token": "at"}},
		{"null_id_token", map[string]any{"access_token": "at", "id_token": nil}},
		{"numeric_id_token", map[string]any{"access_token": "at", "id_token": 12345}},
		{"empty_id_token", map[string]any{"access_token": "at", "id_token": "   "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var userinfoCalled atomic.Bool
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					_ = json.NewEncoder(w).Encode(tc.token)
				case "/userinfo":
					userinfoCalled.Store(true)
					_ = json.NewEncoder(w).Encode(map[string]any{"sub": "u1", "email": "a@example.com"})
				}
			}))
			defer ts.Close()
			sso := NewSSOOAuth(config.SSOConfig{
				ClientID: "c", ClientSecret: "s",
				AuthURL: ts.URL + "/a", TokenURL: ts.URL + "/token", UserInfoURL: ts.URL + "/userinfo",
				Scopes: []string{"openid", "email"},
			})
			sso.Client = ts.Client()
			if _, err := sso.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "", "nonce-1"); err == nil {
				t.Fatalf("%s: expected rejection in openid mode", tc.name)
			}
			if userinfoCalled.Load() {
				t.Fatalf("%s: userinfo must not be called before id_token verification succeeds", tc.name)
			}
		})
	}
}

func TestSSODiscoveryOriginPinningRedirectsAndSSRF(t *testing.T) {
	// 1. IP filter tests (default strict public-only vs AllowPrivateNetwork VPC opt-in).
	mustBlockAlways := []string{
		"127.0.0.1", "::1", "::ffff:127.0.0.1",
		"169.254.169.254", "::ffff:169.254.169.254", "fe80::1", "fd00:ec2::254",
		"0.0.0.0", "0.1.2.3", "::", "224.0.0.1", "ff02::1", "100.64.0.1",
	}
	for _, s := range mustBlockAlways {
		ip := netip.MustParseAddr(s)
		if allowSSOIP(ip, false) || allowSSOIP(ip, true) {
			t.Errorf("IP %s must ALWAYS be blocked (default and VPC mode)", s)
		}
	}
	privateVPC := []string{"10.1.2.3", "172.16.4.5", "192.168.10.20", "fd12:3456:789a::1"}
	for _, s := range privateVPC {
		ip := netip.MustParseAddr(s)
		if allowSSOIP(ip, false) {
			t.Errorf("private IP %s must be blocked when AllowPrivateNetwork=false", s)
		}
		if !allowSSOIP(ip, true) {
			t.Errorf("private IP %s must be allowed when AllowPrivateNetwork=true", s)
		}
	}
	if !allowSSOIP(netip.MustParseAddr("93.184.216.34"), false) {
		t.Error("public IP must be allowed")
	}

	// 2. Production default transport (Client == nil) blocks loopback/private/metadata at dial time.
	loopTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("loopback server must never be reached by production netguard transport")
	}))
	defer loopTS.Close()
	ssoProdTransport := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s", Issuer: loopTS.URL, PKCE: true,
	})
	if _, err := ssoProdTransport.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err == nil {
		t.Fatal("default netguard transport must block loopback discovery")
	}

	// 3. Discovery cross-origin pinning + ALLOWED_ORIGINS allowlist.
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 ts.URL,
			"authorization_endpoint": "https://secondary.example.com/authorize",
			"token_endpoint":         ts.URL + "/token",
			"userinfo_endpoint":      ts.URL + "/userinfo",
		})
	}))
	defer ts.Close()

	ssoPinned := NewSSOOAuth(config.SSOConfig{ClientID: "c", ClientSecret: "s", Issuer: ts.URL, PKCE: true})
	ssoPinned.Client = ts.Client()
	if _, err := ssoPinned.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err == nil {
		t.Fatal("cross-origin discovered endpoint must be rejected by default")
	}

	ssoAllowed := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s", Issuer: ts.URL,
		AllowedOrigins: []string{"https://secondary.example.com"},
		PKCE:           true,
	})
	ssoAllowed.Client = ts.Client()
	if u, err := ssoAllowed.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err != nil || !strings.HasPrefix(u, "https://secondary.example.com/authorize?") {
		t.Fatalf("allowed secondary origin should succeed: u=%q err=%v", u, err)
	}

	// 4. Redirects on discovery, token, and userinfo are unconditionally blocked.
	redirTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redirTS.Close()
	ssoRedir := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s", Issuer: redirTS.URL, PKCE: true,
	})
	ssoRedir.Client = redirTS.Client()
	if _, err := ssoRedir.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err == nil {
		t.Fatal("discovery redirect must be blocked")
	}
	ssoTokenRedir := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s",
		AuthURL: redirTS.URL + "/a", TokenURL: redirTS.URL + "/token", UserInfoURL: redirTS.URL + "/u",
		Scopes: []string{"email"},
	})
	ssoTokenRedir.Client = redirTS.Client()
	if _, err := ssoTokenRedir.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "", ""); err == nil {
		t.Fatal("token redirect must be blocked")
	}

	// 5. Oversized and slow upstream responses are rejected.
	bigSlowTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", 70<<10)))
		case "/slow":
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		}
	}))
	defer bigSlowTS.Close()

	ssoBig := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s",
		AuthURL: bigSlowTS.URL + "/a", TokenURL: bigSlowTS.URL + "/big", UserInfoURL: bigSlowTS.URL + "/u",
		Scopes: []string{"email"},
	})
	ssoBig.Client = bigSlowTS.Client()
	if _, err := ssoBig.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "", ""); err == nil {
		t.Fatal("oversized token response must be rejected")
	}

	ssoSlow := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s",
		AuthURL: bigSlowTS.URL + "/a", TokenURL: bigSlowTS.URL + "/slow", UserInfoURL: bigSlowTS.URL + "/u",
		Scopes: []string{"email"},
	})
	slowClient := bigSlowTS.Client()
	slowClient.Timeout = 100 * time.Millisecond
	ssoSlow.Client = slowClient
	if _, err := ssoSlow.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "", ""); err == nil {
		t.Fatal("slow upstream token response must time out and fail")
	}
}

func TestSSOJWKFiltersAndDiscoveryMetadataIPBlocked(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// JWK with use=enc, key_ops=["encrypt"], or kty=oct must all be ignored/rejected.
	badJWKS, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA", "use": "enc", "kid": "enc-only",
				"n": base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.PublicKey.E)).Bytes()),
			},
			{
				"kty": "RSA", "use": "sig", "key_ops": []string{"encrypt"}, "kid": "bad-ops",
				"n": base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.PublicKey.E)).Bytes()),
			},
			{"kty": "oct", "kid": "sym-1", "k": base64.RawURLEncoding.EncodeToString([]byte("secret-key-bytes"))},
		},
	})
	if _, err := parseJWKS(badJWKS); err == nil {
		t.Fatal("JWKS containing only enc/non-verify/oct keys must be rejected")
	}

	// Discovery returning cloud metadata endpoint IP must be rejected by origin pinning and netguard.
	var metaTS *httptest.Server
	metaTS = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 metaTS.URL,
			"authorization_endpoint": metaTS.URL + "/a",
			"token_endpoint":         "http://169.254.169.254/latest/meta-data/",
			"userinfo_endpoint":      metaTS.URL + "/u",
		})
	}))
	defer metaTS.Close()
	ssoMeta := NewSSOOAuth(config.SSOConfig{ClientID: "c", ClientSecret: "s", Issuer: metaTS.URL, PKCE: true})
	ssoMeta.Client = metaTS.Client()
	if _, err := ssoMeta.AuthorizeURL(context.Background(), "https://app.example.com/cb", "s", "v", "n"); err == nil {
		t.Fatal("discovered metadata endpoint IP must be rejected")
	}

	// Explicit TokenURL is kept separate from discovery and never overwritten.
	var expTS *httptest.Server
	expTS = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 expTS.URL,
			"authorization_endpoint": expTS.URL + "/disc-auth",
			"token_endpoint":         "https://evil.example.com/stolen-token",
			"userinfo_endpoint":      expTS.URL + "/disc-userinfo",
		})
	}))
	defer expTS.Close()
	ssoExp := NewSSOOAuth(config.SSOConfig{
		ClientID: "c", ClientSecret: "s",
		Issuer:   expTS.URL,
		TokenURL: "https://explicit.example.com/token",
		PKCE:     true,
	})
	ssoExp.Client = expTS.Client()
	ep, err := ssoExp.resolveEndpoints(context.Background())
	if err != nil {
		t.Fatalf("explicit TokenURL should bypass bad discovered token_endpoint: %v", err)
	}
	if ep.TokenURL != "https://explicit.example.com/token" {
		t.Fatalf("explicit TokenURL was overwritten: %q", ep.TokenURL)
	}
}

func TestSSOSameKidKeyRotationAndForgery(t *testing.T) {
	key1, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	key2, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	forgedKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	var mu sync.Mutex
	var jwksFetches atomic.Int32
	keys := []map[string]any{ecToJWK("shared-kid", "ES256", "P-256", 32, &key1.PublicKey)}
	var currentToken string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tok := currentToken
		curKeys := append([]map[string]any(nil), keys...)
		mu.Unlock()
		switch r.URL.Path {
		case "/jwks.json":
			jwksFetches.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": curKeys})
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "id_token": tok})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": true})
		}
	}))
	defer ts.Close()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	sso := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: ts.URL + "/a", TokenURL: ts.URL + "/token", UserInfoURL: ts.URL + "/userinfo", JWKSURL: ts.URL + "/jwks.json",
		PKCE: true,
	})
	sso.Client = ts.Client()
	sso.nowFn = func() time.Time { return now }

	mkTok := func(k *ecdsa.PrivateKey) string {
		return signAsymmetricJWT(t, "ES256", "shared-kid", k, map[string]any{
			"sub": "u1", "aud": "cid", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": "n1",
		})
	}

	// 1. Warm cache with key1 under "shared-kid".
	mu.Lock()
	currentToken = mkTok(key1)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err != nil {
		t.Fatalf("key1 initial failed: %v", err)
	}
	if jwksFetches.Load() != 1 {
		t.Fatalf("fetches = %d, want 1", jwksFetches.Load())
	}

	// 2. Rotate key material under the EXACT same kid ("shared-kid") -> after 30s throttle, refreshes once and succeeds!
	now = now.Add(31 * time.Second)
	mu.Lock()
	keys = []map[string]any{ecToJWK("shared-kid", "ES256", "P-256", 32, &key2.PublicKey)}
	currentToken = mkTok(key2)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err != nil {
		t.Fatalf("same-kid rotated key2 failed: %v", err)
	}
	if jwksFetches.Load() != 2 {
		t.Fatalf("fetches after same-kid rotation = %d, want 2", jwksFetches.Load())
	}

	// 3. Forged token under "shared-kid" still fails cleanly and respects 30s refresh throttle.
	mu.Lock()
	currentToken = mkTok(forgedKey)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err == nil {
		t.Fatal("forged token must fail")
	}
	if jwksFetches.Load() != 2 {
		t.Fatalf("forged token within 30s throttle triggered refresh: fetches=%d", jwksFetches.Load())
	}
	now = now.Add(31 * time.Second)
	mu.Lock()
	currentToken = mkTok(forgedKey)
	mu.Unlock()
	if _, err := sso.ExchangeAndFetchUser(context.Background(), "c", "https://app.example.com/cb", "v", "n1"); err == nil {
		t.Fatal("forged token after refresh must still fail")
	}
	if jwksFetches.Load() != 3 {
		t.Fatalf("expected 1 throttled refresh after 31s, fetches=%d", jwksFetches.Load())
	}
}

func TestSSOIdentityNamespaceIsolation(t *testing.T) {
	a1 := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", Issuer: "https://sso.example.com/tenant/"})
	a2 := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", Issuer: "HTTPS://SSO.Example.COM:443/tenant"})
	if a1.IdentityNamespace() == "" || a1.IdentityNamespace() != a2.IdentityNamespace() {
		t.Fatalf("equivalent issuer/client should match: %q vs %q", a1.IdentityNamespace(), a2.IdentityNamespace())
	}

	diffIssuer := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", Issuer: "https://other-idp.example.com/tenant"})
	diffClient := NewSSOOAuth(config.SSOConfig{ClientID: "cid-2", ClientSecret: "s", Issuer: "https://sso.example.com/tenant"})
	if a1.IdentityNamespace() == diffIssuer.IdentityNamespace() {
		t.Fatal("different issuers must produce distinct namespaces")
	}
	if a1.IdentityNamespace() == diffClient.IdentityNamespace() {
		t.Fatal("different client IDs must produce distinct namespaces")
	}

	exp1 := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", AuthURL: "https://idp-a.example.com/auth", TokenURL: "https://idp-a.example.com/token", UserInfoURL: "https://idp-a.example.com/userinfo"})
	exp2 := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", AuthURL: "https://idp-b.example.com/auth", TokenURL: "https://idp-b.example.com/token", UserInfoURL: "https://idp-b.example.com/userinfo"})
	if exp1.IdentityNamespace() == exp2.IdentityNamespace() || exp1.IdentityNamespace() == a1.IdentityNamespace() {
		t.Fatal("different explicit endpoints must produce distinct namespaces")
	}

	// M-4: distinct tenant query params and distinct percent-escaped paths must NOT collapse!
	tenantA := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", AuthURL: "https://sso.example.com/auth?tenant=acme", TokenURL: "https://sso.example.com/token?tenant=acme", UserInfoURL: "https://sso.example.com/userinfo?tenant=acme"})
	tenantB := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", AuthURL: "https://sso.example.com/auth?tenant=beta", TokenURL: "https://sso.example.com/token?tenant=beta", UserInfoURL: "https://sso.example.com/userinfo?tenant=beta"})
	if tenantA.IdentityNamespace() == tenantB.IdentityNamespace() {
		t.Fatal("distinct tenant query parameters must produce distinct namespaces")
	}
	esc1 := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", Issuer: "https://sso.example.com/org%2Fteam"})
	esc2 := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", Issuer: "https://sso.example.com/org/team"})
	if esc1.IdentityNamespace() == esc2.IdentityNamespace() {
		t.Fatal("distinct escaped path segments must produce distinct namespaces")
	}

	// M-4: explicit endpoints must preserve trailing slashes (/v1/auth vs /v1/auth/) while OIDC issuers normalize trailing slashes.
	epNoSlash := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", AuthURL: "https://gw.example.com/v1/auth", TokenURL: "https://gw.example.com/v1/token", UserInfoURL: "https://gw.example.com/v1/userinfo"})
	epWithSlash := NewSSOOAuth(config.SSOConfig{ClientID: "cid-1", ClientSecret: "s", AuthURL: "https://gw.example.com/v1/auth/", TokenURL: "https://gw.example.com/v1/token/", UserInfoURL: "https://gw.example.com/v1/userinfo/"})
	if epNoSlash.IdentityNamespace() == epWithSlash.IdentityNamespace() {
		t.Fatal("distinct explicit endpoint trailing-slash paths must produce distinct namespaces")
	}
}

func TestSSOSubjectClaimScopedKeys(t *testing.T) {
	// Plain OAuth2 heterogeneous profiles: "id" vs "username" with identical value "42" MUST NOT collide (M-9).
	oauth2 := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: "https://idp.example.com/a", TokenURL: "https://idp.example.com/t", UserInfoURL: "https://idp.example.com/u",
		Scopes: []string{"email", "profile"},
	})
	uID, err := oauth2.extractUser(map[string]any{"id": json.Number("42"), "email": "alice@example.com", "email_verified": true}, nil)
	if err != nil || uID.SubClaim != "id" || uID.Sub != "42" {
		t.Fatalf("uID: %+v err=%v", uID, err)
	}
	uUsername, err := oauth2.extractUser(map[string]any{"username": "42", "email": "bob@example.com", "email_verified": true}, nil)
	if err != nil || uUsername.SubClaim != "username" || uUsername.Sub != "42" {
		t.Fatalf("uUsername: %+v err=%v", uUsername, err)
	}
	if oauth2.ScopedProviderUserID(uID) == oauth2.ScopedProviderUserID(uUsername) {
		t.Fatalf("heterogeneous subject claims collided: %q", oauth2.ScopedProviderUserID(uID))
	}

	// Changing SubClaim override from auto ("id") to explicit ("employee_id") produces a distinct scoped key.
	override := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: "https://idp.example.com/a", TokenURL: "https://idp.example.com/t", UserInfoURL: "https://idp.example.com/u",
		Scopes: []string{"email", "profile"}, SubClaim: "employee_id",
	})
	uEmp, err := override.extractUser(map[string]any{"id": 999, "employee_id": "42", "email": "carol@example.com", "email_verified": true}, nil)
	if err != nil || uEmp.SubClaim != "employee_id" {
		t.Fatalf("uEmp: %+v err=%v", uEmp, err)
	}
	if oauth2.ScopedProviderUserID(uID) == override.ScopedProviderUserID(uEmp) {
		t.Fatalf("changed SubClaim override collided with automatic claim key: %q", override.ScopedProviderUserID(uEmp))
	}

	// Repeat sign-ins with the same claim produce identical scoped keys.
	uIDRepeat, err := oauth2.extractUser(map[string]any{"id": "42", "email": "alice@example.com", "email_verified": true}, nil)
	if err != nil || oauth2.ScopedProviderUserID(uID) != oauth2.ScopedProviderUserID(uIDRepeat) {
		t.Fatalf("repeat sign-in key mismatch: %q vs %q err=%v", oauth2.ScopedProviderUserID(uID), oauth2.ScopedProviderUserID(uIDRepeat), err)
	}

	// OIDC mode (openid scope without SubClaim override) requires "sub" and never falls back to "username".
	oidc := NewSSOOAuth(config.SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: "https://sso.example.com"})
	if _, err := oidc.extractUser(map[string]any{"username": "alice", "email": "alice@example.com", "email_verified": true}, nil); err == nil {
		t.Fatal("OIDC mode without SubClaim override must require 'sub'")
	}
}

func TestSSOEmailVerificationNoCrossAddressTransfer(t *testing.T) {
	sso := NewSSOOAuth(config.SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: "https://sso.example.com", TrustEmail: false})

	// 1. ID token verifies alice@example.com; UserInfo returns bob@example.com without email_verified.
	// Verification of A must NEVER transfer to B!
	u, err := sso.extractUser(
		map[string]any{"sub": "u1", "email": "bob@example.com"},
		map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": true},
	)
	if err != nil {
		t.Fatalf("extractUser: %v", err)
	}
	if u.Email != "bob@example.com" || u.EmailVerified {
		t.Fatalf("ID token verification transferred to different UserInfo email: %+v", u)
	}

	// 2. Reverse direction: UserInfo has email_verified:true without email; ID token supplies bob@example.com unverified.
	u2, err := sso.extractUser(
		map[string]any{"sub": "u1", "email_verified": true},
		map[string]any{"sub": "u1", "email": "bob@example.com"},
	)
	if err != nil {
		t.Fatalf("extractUser reverse: %v", err)
	}
	if u2.Email != "bob@example.com" || u2.EmailVerified {
		t.Fatalf("UserInfo verification transferred to ID token email without matching address: %+v", u2)
	}

	// 3. Same email, conflicting explicit false in UserInfo vs true in ID token -> unverified.
	u3, err := sso.extractUser(
		map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": false},
		map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": true},
	)
	if err != nil {
		t.Fatalf("extractUser conflicting: %v", err)
	}
	if u3.EmailVerified {
		t.Fatalf("conflicting explicit false must not verify: %+v", u3)
	}

	// 4. Same normalized email where ID token verifies it and UserInfo omits email_verified -> verified.
	u4, err := sso.extractUser(
		map[string]any{"sub": "u1", "email": "Alice@Example.COM"},
		map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": true},
	)
	if err != nil || !u4.EmailVerified {
		t.Fatalf("same verified email should stay verified: u=%+v err=%v", u4, err)
	}

	// 5. Custom EmailClaim never inherits standard "email_verified" when TrustEmail=false.
	ssoCustom := NewSSOOAuth(config.SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: "https://sso.example.com", EmailClaim: "corp_mail", TrustEmail: false})
	u5, err := ssoCustom.extractUser(
		map[string]any{"sub": "u1", "email": "a@example.com", "email_verified": true, "corp_mail": "b@example.com"},
		nil,
	)
	if err != nil {
		t.Fatalf("custom claim: %v", err)
	}
	if u5.Email != "b@example.com" || u5.EmailVerified {
		t.Fatalf("custom email claim inherited standard email_verified: %+v", u5)
	}

	// 6. Outer CR/LF control chars on email must be rejected with ErrSSOInvalidEmail (L-6), and whitespace-padded sub rejected (M-4).
	if _, err := sso.extractUser(map[string]any{"sub": "u1", "email": "\ralice@example.com\n", "email_verified": true}, nil); err == nil || !strings.Contains(err.Error(), ErrSSOInvalidEmail.Error()) {
		t.Fatalf("CR/LF wrapped email must fail with ErrSSOInvalidEmail: err=%v", err)
	}
	if _, err := sso.extractUser(map[string]any{"sub": " u1 ", "email": "alice@example.com", "email_verified": true}, nil); err == nil {
		t.Fatal("whitespace-padded opaque sub must be rejected")
	}
}

func TestSSOConcurrentSameKidRefreshAndColdFailureBackoff(t *testing.T) {
	// 1. Overlapping concurrent callers during same-kid rotation share ONE refresh and both succeed (L-5).
	key1, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	key2, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	var mu sync.Mutex
	var fetches atomic.Int32
	keys := []map[string]any{ecToJWK("rot-kid", "ES256", "P-256", 32, &key1.PublicKey)}
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	blockSecondFetch := false

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := fetches.Add(1)
		mu.Lock()
		block := blockSecondFetch && n == 2
		mu.Unlock()
		if block {
			close(refreshStarted)
			<-releaseRefresh
		}
		mu.Lock()
		cur := append([]map[string]any(nil), keys...)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": cur})
	}))
	defer ts.Close()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	sso := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: ts.URL + "/a", TokenURL: ts.URL + "/t", UserInfoURL: ts.URL + "/u", JWKSURL: ts.URL + "/jwks",
	})
	sso.Client = ts.Client()
	sso.nowFn = func() time.Time { return now }

	sign := func(k *ecdsa.PrivateKey) string {
		return signAsymmetricJWT(t, "ES256", "rot-kid", k, map[string]any{
			"sub": "u1", "aud": "cid", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": "n",
		})
	}

	// Warm cache with key1.
	if _, err := sso.verifyIDToken(context.Background(), ts.URL+"/jwks", sign(key1), "n"); err != nil {
		t.Fatalf("warm cache: %v", err)
	}

	// Rotate to key2 after 31s, pause the refresh fetch so a second overlapping caller joins it!
	now = now.Add(31 * time.Second)
	mu.Lock()
	keys = []map[string]any{ecToJWK("rot-kid", "ES256", "P-256", 32, &key2.PublicKey)}
	blockSecondFetch = true
	mu.Unlock()
	tok2 := sign(key2)

	errCh := make(chan error, 2)
	go func() {
		_, err := sso.verifyIDToken(context.Background(), ts.URL+"/jwks", tok2, "n")
		errCh <- err
	}()
	<-refreshStarted
	// Second concurrent caller starts while first refresh is in flight.
	go func() {
		_, err := sso.verifyIDToken(context.Background(), ts.URL+"/jwks", tok2, "n")
		errCh <- err
	}()
	time.Sleep(30 * time.Millisecond)
	close(releaseRefresh)

	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("overlapping caller %d failed during same-kid rotation: %v", i+1, err)
		}
	}
	if fetches.Load() != 2 {
		t.Fatalf("overlapping callers caused redundant JWKS fetches: got %d, want 2", fetches.Load())
	}

	// 2. Cold/expired failure backoff: 3 consecutive calls to 503 JWKS server send only 1 HTTP request (L-5).
	var failFetches atomic.Int32
	failTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failFetches.Add(1)
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer failTS.Close()

	failNow := time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC)
	ssoFail := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: failTS.URL + "/a", TokenURL: failTS.URL + "/t", UserInfoURL: failTS.URL + "/u", JWKSURL: failTS.URL + "/jwks",
	})
	ssoFail.Client = failTS.Client()
	ssoFail.nowFn = func() time.Time { return failNow }

	for i := 0; i < 3; i++ {
		if _, _, err := ssoFail.getJWKS(context.Background(), failTS.URL+"/jwks"); err == nil {
			t.Fatalf("call %d expected 503 error", i+1)
		}
	}
	if failFetches.Load() != 1 {
		t.Fatalf("cold JWKS failure did not back off: fetches=%d, want 1", failFetches.Load())
	}
	failNow = failNow.Add(31 * time.Second)
	_, _, _ = ssoFail.getJWKS(context.Background(), failTS.URL+"/jwks")
	if failFetches.Load() != 2 {
		t.Fatalf("expected retry after backoff window: fetches=%d, want 2", failFetches.Load())
	}

	// 3. L-10: Leader request cancellation MUST NOT abort the shared JWKS fetch or poison subsequent callers with 30s backoff!
	keyLead, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var leadFetches atomic.Int32
	leadStarted := make(chan struct{})
	leadRelease := make(chan struct{})
	leadTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if leadFetches.Add(1) == 1 {
			close(leadStarted)
			<-leadRelease
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{ecToJWK("lead-k", "ES256", "P-256", 32, &keyLead.PublicKey)}})
	}))
	defer leadTS.Close()

	leadNow := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	ssoLead := NewSSOOAuth(config.SSOConfig{
		ClientID: "cid", ClientSecret: "sec",
		AuthURL: leadTS.URL + "/a", TokenURL: leadTS.URL + "/t", UserInfoURL: leadTS.URL + "/u", JWKSURL: leadTS.URL + "/jwks",
	})
	ssoLead.Client = leadTS.Client()
	ssoLead.nowFn = func() time.Time { return leadNow }

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		_, _, err := ssoLead.getJWKS(leaderCtx, leadTS.URL+"/jwks")
		leaderDone <- err
	}()
	<-leadStarted
	followerDone := make(chan error, 1)
	go func() {
		_, _, err := ssoLead.getJWKS(context.Background(), leadTS.URL+"/jwks")
		followerDone <- err
	}()
	time.Sleep(25 * time.Millisecond)
	cancelLeader()
	if err := <-leaderDone; err == nil {
		t.Fatal("canceled leader should observe context cancellation")
	}
	close(leadRelease)
	if err := <-followerDone; err != nil {
		t.Fatalf("healthy follower failed after leader cancellation: %v", err)
	}
	// Immediate next caller (same clock time, 0s elapsed) must hit warm cache without 30s backoff!
	if keys, _, err := ssoLead.getJWKS(context.Background(), leadTS.URL+"/jwks"); err != nil || len(keys) != 1 {
		t.Fatalf("subsequent caller after leader cancel failed: len=%d err=%v", len(keys), err)
	}
	if leadFetches.Load() != 1 {
		t.Fatalf("expected exactly 1 shared JWKS fetch, got %d", leadFetches.Load())
	}
}
