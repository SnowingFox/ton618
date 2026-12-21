package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

const (
	ssoDiscoveryTTL     = time.Hour
	ssoDiscoveryTimeout = 10 * time.Second
	ssoAPITimeout       = 15 * time.Second
	ssoMaxBodyBytes     = 64 << 10 // 64 KiB
)

// SSOOAuth handles generic OIDC / OAuth2 authorization code sign-in configured via env vars.
type SSOOAuth struct {
	Config config.SSOConfig
	// Client is an optional test-only HTTP client injection hook (e.g. httptest.NewServer on loopback).
	// When nil (production), all server-to-server calls use a netguard/VPC-guarded transport with
	// redirects disabled.
	Client *http.Client

	transportOnce sync.Once
	transport     *http.Transport

	mu           sync.Mutex
	discovered   *oidcDiscoveryDoc
	discoveredAt time.Time

	jwksOnce sync.Once
	jwks     *ssoJWKSCache

	nowFn func() time.Time // optional clock override for tests
}

// SSOUser is the normalized user profile returned by the SSO provider.
type SSOUser struct {
	Sub           string
	SubClaim      string // claim name that supplied Sub (e.g. "sub", "id", "username", or SubClaim override)
	Email         string
	EmailVerified bool
	Name          string
	AvatarURL     string
}

type oidcDiscoveryDoc struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserInfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type ssoEndpoints struct {
	AuthURL     string
	TokenURL    string
	UserInfoURL string
	JWKSURL     string
}

// NewSSOOAuth constructs a generic OIDC / OAuth2 SSO provider from cfg.
func NewSSOOAuth(cfg config.SSOConfig) *SSOOAuth {
	return &SSOOAuth{Config: cfg}
}

func (s *SSOOAuth) now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn().UTC()
	}
	return time.Now().UTC()
}

// Enabled reports whether SSO sign-in is configured and passes URL validation.
func (s *SSOOAuth) Enabled() bool {
	return s != nil && s.Config.Enabled()
}

// DisplayName returns the configured display name (default "SSO").
func (s *SSOOAuth) DisplayName() string {
	if s == nil {
		return config.DefaultSSOName
	}
	return s.Config.DisplayName()
}

// HasOpenIDScope reports whether the configured scopes request OIDC ("openid").
func (s *SSOOAuth) HasOpenIDScope() bool {
	return s != nil && s.Config.HasOpenIDScope()
}

// HasAllowlist reports whether TON618_SSO_ALLOWLIST restricts which SSO emails may sign in.
func (s *SSOOAuth) HasAllowlist() bool {
	return s != nil && len(s.Config.Allowlist) > 0
}

// EmailAllowed reports whether email matches TON618_SSO_ALLOWLIST (or true when empty).
func (s *SSOOAuth) EmailAllowed(email string) bool {
	return s != nil && s.Config.EmailAllowed(email)
}

// IdentityNamespace returns a deterministic, collision-resistant provider-instance namespace
// derived from the configured OIDC Issuer (canonical origin + trailing-slash-normalized escaped
// path) OR the explicit OAuth2 endpoints (canonical origin + exact escaped request path including
// trailing slashes + canonicalized query params) and ClientID (M-4).
func (s *SSOOAuth) IdentityNamespace() string {
	if s == nil {
		return ""
	}
	clientID := strings.TrimSpace(s.Config.ClientID)
	var b strings.Builder
	b.WriteString("v3\x00")
	if iss := canonicalIssuerIdentity(s.Config.Issuer); iss != "" {
		b.WriteString("iss\x00")
		writeLenPrefixed(&b, iss)
	} else {
		b.WriteString("ep\x00")
		writeLenPrefixed(&b, canonicalExplicitEndpointIdentity(s.Config.AuthURL))
		writeLenPrefixed(&b, canonicalExplicitEndpointIdentity(s.Config.TokenURL))
		writeLenPrefixed(&b, canonicalExplicitEndpointIdentity(s.Config.UserInfoURL))
	}
	writeLenPrefixed(&b, clientID)
	sum := sha256.Sum256([]byte(b.String()))
	return "sso-v3-" + hex.EncodeToString(sum[:16])
}

// ScopedProviderUserID builds the persisted provider_user_id for an SSO user, scoping it by both
// IdentityNamespace() and the exact claim name that supplied u.Sub so heterogeneous plain-OAuth2
// profiles (e.g. "id" vs "username") or changed SubClaim overrides can never collide (M-9).
func (s *SSOOAuth) ScopedProviderUserID(u SSOUser) string {
	claim := strings.TrimSpace(u.SubClaim)
	if claim == "" {
		claim = "sub"
	}
	return fmt.Sprintf("%s:%d:%s:%s", s.IdentityNamespace(), len(claim), claim, u.Sub)
}

func writeLenPrefixed(b *strings.Builder, s string) {
	_, _ = fmt.Fprintf(b, "%d:%s\x00", len(s), s)
}

// canonicalIssuerIdentity normalizes an OIDC Issuer URL per OIDC Discovery: canonical origin +
// escaped path with trailing slashes trimmed (so https://SSO.Example.COM:443/org/ ==
// https://sso.example.com/org while preserving %2F vs /).
func canonicalIssuerIdentity(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	origin, err := config.CanonicalOrigin(raw)
	if err != nil {
		return strings.TrimRight(raw, "/")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return origin
	}
	return origin + strings.TrimRight(u.EscapedPath(), "/")
}

// canonicalExplicitEndpointIdentity normalizes an explicit OAuth2 endpoint URL while preserving
// ALL routing-relevant path information — including trailing slashes (e.g. /v1/auth vs /v1/auth/),
// escaped path segments (%2F vs /), and canonicalized query parameters (?tenant=a vs ?tenant=b) (M-4).
func canonicalExplicitEndpointIdentity(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	origin, err := config.CanonicalOrigin(raw)
	if err != nil {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return origin
	}
	out := origin + u.EscapedPath()
	if u.RawQuery != "" {
		if q, err := url.ParseQuery(u.RawQuery); err == nil {
			out += "?" + q.Encode()
		} else {
			out += "?" + u.RawQuery
		}
	}
	return out
}

// resolveEndpoints returns authorization, token, userinfo, and optional JWKS URLs.
// Explicit operator-configured endpoints are kept strictly separate from discovery and are never
// overwritten. Discovery-derived endpoints are validated and pinned to the configured Issuer origin
// (or TON618_SSO_ALLOWED_ORIGINS).
func (s *SSOOAuth) resolveEndpoints(ctx context.Context) (ssoEndpoints, error) {
	if !s.Enabled() {
		return ssoEndpoints{}, errors.New("sso oauth is not configured")
	}
	issuer := strings.TrimSpace(s.Config.Issuer)
	ep := ssoEndpoints{
		AuthURL:     strings.TrimSpace(s.Config.AuthURL),
		TokenURL:    strings.TrimSpace(s.Config.TokenURL),
		UserInfoURL: strings.TrimSpace(s.Config.UserInfoURL),
		JWKSURL:     strings.TrimSpace(s.Config.JWKSURL),
	}

	needDiscovery := ep.AuthURL == "" || ep.TokenURL == "" || ep.UserInfoURL == ""
	var doc oidcDiscoveryDoc
	if needDiscovery {
		var err error
		doc, err = s.discover(ctx)
		if err != nil {
			return ssoEndpoints{}, err
		}
		if ep.AuthURL == "" {
			if err := s.validateDiscoveredEndpoint("authorization_endpoint", doc.AuthorizationEndpoint, issuer); err != nil {
				return ssoEndpoints{}, err
			}
			ep.AuthURL = strings.TrimSpace(doc.AuthorizationEndpoint)
		}
		if ep.TokenURL == "" {
			if err := s.validateDiscoveredEndpoint("token_endpoint", doc.TokenEndpoint, issuer); err != nil {
				return ssoEndpoints{}, err
			}
			ep.TokenURL = strings.TrimSpace(doc.TokenEndpoint)
		}
		if ep.UserInfoURL == "" {
			if err := s.validateDiscoveredEndpoint("userinfo_endpoint", doc.UserInfoEndpoint, issuer); err != nil {
				return ssoEndpoints{}, err
			}
			ep.UserInfoURL = strings.TrimSpace(doc.UserInfoEndpoint)
		}
		if ep.JWKSURL == "" && strings.TrimSpace(doc.JWKSURI) != "" {
			if err := s.validateDiscoveredEndpoint("jwks_uri", doc.JWKSURI, issuer); err != nil {
				return ssoEndpoints{}, err
			}
			ep.JWKSURL = strings.TrimSpace(doc.JWKSURI)
		}
	}

	// Validate explicit endpoints too (defensive in case Config was constructed without LoadSSOConfig).
	for _, pair := range []struct {
		name string
		val  string
	}{
		{"authorization_endpoint", ep.AuthURL},
		{"token_endpoint", ep.TokenURL},
		{"userinfo_endpoint", ep.UserInfoURL},
	} {
		if err := config.ValidateSSOEndpointURL(pair.val, true, s.Config.Production); err != nil {
			return ssoEndpoints{}, fmt.Errorf("sso invalid %s: %w", pair.name, err)
		}
	}
	if ep.JWKSURL != "" {
		if err := config.ValidateSSOEndpointURL(ep.JWKSURL, true, s.Config.Production); err != nil {
			return ssoEndpoints{}, fmt.Errorf("sso invalid jwks_uri: %w", err)
		}
	}
	return ep, nil
}

// resolveJWKSURI returns the JWKS URL for asymmetric ID token verification: explicit
// TON618_SSO_JWKS_URL first, then pre-resolved discovered jwks_uri, else lazy discovery when Issuer is set.
func (s *SSOOAuth) resolveJWKSURI(ctx context.Context, current string) (string, error) {
	if explicit := strings.TrimSpace(s.Config.JWKSURL); explicit != "" {
		return explicit, nil
	}
	if strings.TrimSpace(current) != "" {
		return strings.TrimSpace(current), nil
	}
	issuer := strings.TrimSpace(s.Config.Issuer)
	if issuer == "" {
		return "", errors.New("sso asymmetric id_token requires jwks_uri or TON618_SSO_JWKS_URL")
	}
	doc, err := s.discover(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(doc.JWKSURI) == "" {
		return "", errors.New("sso discovery document missing jwks_uri")
	}
	if err := s.validateDiscoveredEndpoint("jwks_uri", doc.JWKSURI, issuer); err != nil {
		return "", err
	}
	return strings.TrimSpace(doc.JWKSURI), nil
}

func (s *SSOOAuth) discover(ctx context.Context) (oidcDiscoveryDoc, error) {
	issuer := strings.TrimSpace(s.Config.Issuer)
	if issuer == "" {
		return oidcDiscoveryDoc{}, errors.New("sso discovery requires TON618_SSO_ISSUER")
	}
	s.mu.Lock()
	if s.discovered != nil && s.now().Sub(s.discoveredAt) < ssoDiscoveryTTL {
		cached := *s.discovered
		s.mu.Unlock()
		return cached, nil
	}
	s.mu.Unlock()

	wellKnown := normalizeIssuer(issuer) + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
	if err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("sso discovery request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient(ssoDiscoveryTimeout).Do(req)
	if err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("sso discovery fetch: %w", err)
	}
	defer resp.Body.Close()
	raw, err := readBoundedBody(resp.Body, ssoMaxBodyBytes)
	if err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("sso discovery body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oidcDiscoveryDoc{}, fmt.Errorf("sso discovery status %d", resp.StatusCode)
	}
	var doc oidcDiscoveryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return oidcDiscoveryDoc{}, errors.New("sso discovery document is invalid JSON")
	}
	// OIDC Discovery 1.0 §4.3: issuer is required and must match the configured issuer URL.
	if strings.TrimSpace(doc.Issuer) == "" || normalizeIssuer(doc.Issuer) != normalizeIssuer(issuer) {
		return oidcDiscoveryDoc{}, errors.New("sso discovery issuer mismatch")
	}

	s.mu.Lock()
	cp := doc
	s.discovered = &cp
	s.discoveredAt = s.now()
	s.mu.Unlock()
	return doc, nil
}

// AuthorizeURL builds the IdP authorization redirect URL with optional PKCE S256 and OIDC nonce.
func (s *SSOOAuth) AuthorizeURL(ctx context.Context, redirectURI, state, codeVerifier, nonce string) (string, error) {
	ep, err := s.resolveEndpoints(ctx)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(ep.AuthURL)
	if err != nil {
		return "", fmt.Errorf("sso invalid authorization endpoint: %w", err)
	}
	q := u.Query()
	q.Set("client_id", s.Config.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(s.Config.EffectiveScopes(), " "))
	q.Set("state", state)
	if s.HasOpenIDScope() && nonce != "" {
		q.Set("nonce", nonce)
	}
	if s.Config.PKCE {
		if codeVerifier == "" {
			return "", errors.New("sso PKCE verifier is required")
		}
		sum := sha256.Sum256([]byte(codeVerifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ExchangeAndFetchUser exchanges an authorization code at the token endpoint, cryptographically
// validates the ID token (required when "openid" scope is configured), fetches userinfo, and
// extracts normalized user claims.
func (s *SSOOAuth) ExchangeAndFetchUser(ctx context.Context, code, redirectURI, codeVerifier, expectedNonce string) (SSOUser, error) {
	ep, err := s.resolveEndpoints(ctx)
	if err != nil {
		return SSOUser{}, err
	}
	if strings.TrimSpace(code) == "" {
		return SSOUser{}, errors.New("sso authorization code is empty")
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", s.Config.ClientID)
	form.Set("client_secret", s.Config.ClientSecret)
	form.Set("redirect_uri", redirectURI)
	if s.Config.PKCE {
		if codeVerifier == "" {
			return SSOUser{}, errors.New("sso PKCE verifier is required")
		}
		form.Set("code_verifier", codeVerifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return SSOUser{}, errors.New("sso token request build failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient(ssoAPITimeout).Do(req)
	if err != nil {
		return SSOUser{}, errors.New("sso token exchange failed")
	}
	defer resp.Body.Close()
	raw, err := readBoundedBody(resp.Body, ssoMaxBodyBytes)
	if err != nil {
		return SSOUser{}, errors.New("sso token response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SSOUser{}, fmt.Errorf("sso token exchange status %d", resp.StatusCode)
	}

	tokMap, err := decodeJSONObject(raw)
	if err != nil {
		return SSOUser{}, errors.New("sso token response invalid JSON")
	}
	if err := checkAppLevelError(tokMap, "token"); err != nil {
		return SSOUser{}, err
	}
	accessToken := claimString(tokMap["access_token"])
	if accessToken == "" {
		return SSOUser{}, errors.New("sso token response missing access_token")
	}

	// M-2: in OIDC flows ("openid" scope), a non-empty string id_token + nonce check is mandatory.
	var idClaims map[string]any
	rawIDToken, hasIDToken := tokMap["id_token"]
	if s.HasOpenIDScope() {
		idTokenStr, ok := rawIDToken.(string)
		if !hasIDToken || !ok || strings.TrimSpace(idTokenStr) == "" {
			return SSOUser{}, errors.New("sso token response missing required id_token for openid scope")
		}
		if strings.TrimSpace(expectedNonce) == "" {
			return SSOUser{}, errors.New("sso expected nonce is required for openid scope")
		}
		idClaims, err = s.verifyIDToken(ctx, ep.JWKSURL, strings.TrimSpace(idTokenStr), expectedNonce)
		if err != nil {
			return SSOUser{}, err
		}
	} else if hasIDToken && rawIDToken != nil {
		idTokenStr, ok := rawIDToken.(string)
		if !ok || strings.TrimSpace(idTokenStr) == "" {
			return SSOUser{}, errors.New("sso token response contains invalid id_token")
		}
		idClaims, err = s.verifyIDToken(ctx, ep.JWKSURL, strings.TrimSpace(idTokenStr), expectedNonce)
		if err != nil {
			return SSOUser{}, err
		}
	}

	userInfo, err := s.fetchUserInfo(ctx, ep.UserInfoURL, accessToken)
	if err != nil {
		return SSOUser{}, err
	}

	// M-10: OIDC Core §2 & §5.3.2 require non-empty JSON string "sub" independently on BOTH
	// the signed ID token and UserInfo with exact string equality, regardless of any custom
	// TON618_SSO_SUB_CLAIM storage selector.
	if s.HasOpenIDScope() {
		if err := verifyOIDCSubjectMatch(idClaims, userInfo); err != nil {
			return SSOUser{}, err
		}
		if err := verifySubMatch(userInfo, idClaims, s.Config.SubClaim); err != nil {
			return SSOUser{}, err
		}
	} else if idClaims != nil {
		if err := verifySubMatch(userInfo, idClaims, s.Config.SubClaim); err != nil {
			return SSOUser{}, err
		}
	}

	return s.extractUser(userInfo, idClaims)
}

func (s *SSOOAuth) fetchUserInfo(ctx context.Context, userInfoURL, accessToken string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userInfoURL, nil)
	if err != nil {
		return nil, errors.New("sso userinfo request build failed")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient(ssoAPITimeout).Do(req)
	if err != nil {
		return nil, errors.New("sso userinfo request failed")
	}
	defer resp.Body.Close()
	raw, err := readBoundedBody(resp.Body, ssoMaxBodyBytes)
	if err != nil {
		return nil, errors.New("sso userinfo response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sso userinfo status %d", resp.StatusCode)
	}
	m, err := decodeJSONObject(raw)
	if err != nil {
		return nil, errors.New("sso userinfo invalid JSON")
	}
	if err := checkAppLevelError(m, "userinfo"); err != nil {
		return nil, err
	}
	return m, nil
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("response body exceeds limit")
	}
	return raw, nil
}

func normalizeIssuer(iss string) string {
	return strings.TrimRight(strings.TrimSpace(iss), "/")
}
