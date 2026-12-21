package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

const (
	// DefaultSSOName is the button label when TON618_SSO_NAME is unset.
	DefaultSSOName = "SSO"
	// MaxSSONameRunes caps the display label shown on the sign-in button.
	MaxSSONameRunes = 64
)

var defaultSSOScopes = []string{"openid", "email", "profile"}

// SSOConfig configures a generic OIDC / OAuth2 SSO sign-in provider via environment variables.
// Either Issuer (for /.well-known/openid-configuration discovery) or all three explicit endpoint
// URLs (AuthURL, TokenURL, UserInfoURL) must be set alongside ClientID and ClientSecret.
type SSOConfig struct {
	ClientID     string   // TON618_SSO_CLIENT_ID
	ClientSecret string   // TON618_SSO_CLIENT_SECRET
	Name         string   // TON618_SSO_NAME (default "SSO", trimmed, max 64 chars)
	Issuer       string   // TON618_SSO_ISSUER (optional OIDC issuer base URL for discovery)
	AuthURL      string   // TON618_SSO_AUTH_URL (explicit authorization endpoint; overrides discovery)
	TokenURL     string   // TON618_SSO_TOKEN_URL (explicit token endpoint; overrides discovery)
	UserInfoURL  string   // TON618_SSO_USERINFO_URL (explicit userinfo endpoint; overrides discovery)
	JWKSURL      string   // TON618_SSO_JWKS_URL (optional explicit JWKS URL; overrides discovery jwks_uri)
	Scopes       []string // TON618_SSO_SCOPES (space/comma-separated; default ["openid", "email", "profile"])
	PKCE         bool     // TON618_SSO_PKCE (default true)
	TrustEmail   bool     // TON618_SSO_TRUST_EMAIL (default false)
	// AllowPrivateNetwork (TON618_SSO_ALLOW_PRIVATE_NETWORK, default false) opts into allowing
	// RFC1918 and IPv6 ULA private addresses for corporate VPC IdPs while still unconditionally
	// blocking loopback, link-local / cloud metadata, unspecified, and multicast addresses.
	AllowPrivateNetwork bool
	// AllowedOrigins (TON618_SSO_ALLOWED_ORIGINS) lists optional additional origins (scheme://host[:port])
	// that discovery-derived endpoints may use beyond the configured Issuer's origin.
	AllowedOrigins []string
	// Allowlist (TON618_SSO_ALLOWLIST) restricts SSO sign-in to listed exact emails (alice@example.com)
	// and/or exact domains (@example.com). Empty (default) allows all authenticated SSO users.
	Allowlist []string
	// AllowlistRaw preserves the raw TON618_SSO_ALLOWLIST value from LoadSSOConfig so non-empty
	// malformed strings (e.g. ", ,") fail closed instead of degrading to allow-all (M-5).
	AllowlistRaw string
	SubClaim     string // TON618_SSO_SUB_CLAIM (optional override)
	EmailClaim   string // TON618_SSO_EMAIL_CLAIM (optional override)
	NameClaim    string // TON618_SSO_NAME_CLAIM (optional override)
	AvatarClaim  string // TON618_SSO_AVATAR_CLAIM (optional override)
	// Production mirrors TON618_ENV == "production" (or "prod"): rejects non-loopback http:// URLs.
	Production bool
}

// LoadSSOConfig reads TON618_SSO_* environment variables through getenv (os.Getenv in Load).
func LoadSSOConfig(getenv func(string) string, env string) SSOConfig {
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }
	getBool := func(key string, fallback bool) bool {
		raw := get(key)
		if raw == "" {
			return fallback
		}
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fallback
		}
		return b
	}

	scopes := SplitList(get("TON618_SSO_SCOPES"))
	if len(scopes) == 0 {
		scopes = append([]string(nil), defaultSSOScopes...)
	}

	rawAllowlist := getenv("TON618_SSO_ALLOWLIST")
	allowlist, _ := parseSSOAllowlistStrict(rawAllowlist)

	envNorm := strings.ToLower(strings.TrimSpace(env))
	return SSOConfig{
		ClientID:            get("TON618_SSO_CLIENT_ID"),
		ClientSecret:        get("TON618_SSO_CLIENT_SECRET"),
		Name:                sanitizeSSOName(get("TON618_SSO_NAME")),
		Issuer:              get("TON618_SSO_ISSUER"),
		AuthURL:             get("TON618_SSO_AUTH_URL"),
		TokenURL:            get("TON618_SSO_TOKEN_URL"),
		UserInfoURL:         get("TON618_SSO_USERINFO_URL"),
		JWKSURL:             get("TON618_SSO_JWKS_URL"),
		Scopes:              scopes,
		PKCE:                getBool("TON618_SSO_PKCE", true),
		TrustEmail:          getBool("TON618_SSO_TRUST_EMAIL", false),
		AllowPrivateNetwork: getBool("TON618_SSO_ALLOW_PRIVATE_NETWORK", false),
		AllowedOrigins:      SplitList(get("TON618_SSO_ALLOWED_ORIGINS")),
		Allowlist:           allowlist,
		AllowlistRaw:        rawAllowlist,
		SubClaim:            get("TON618_SSO_SUB_CLAIM"),
		EmailClaim:          get("TON618_SSO_EMAIL_CLAIM"),
		NameClaim:           get("TON618_SSO_NAME_CLAIM"),
		AvatarClaim:         get("TON618_SSO_AVATAR_CLAIM"),
		Production:          envNorm == "production" || envNorm == "prod",
	}
}

func sanitizeSSOName(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return DefaultSSOName
	}
	runes := []rune(cleaned)
	if len(runes) > MaxSSONameRunes {
		cleaned = strings.TrimSpace(string(runes[:MaxSSONameRunes]))
	}
	if cleaned == "" {
		return DefaultSSOName
	}
	return cleaned
}

// DisplayName returns the sanitized display label for the SSO provider (never empty).
func (c SSOConfig) DisplayName() string {
	return sanitizeSSOName(c.Name)
}

// EffectiveScopes returns the configured scopes, or ["openid", "email", "profile"] when empty.
func (c SSOConfig) EffectiveScopes() []string {
	out := make([]string, 0, len(c.Scopes))
	for _, s := range c.Scopes {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return append([]string(nil), defaultSSOScopes...)
	}
	return out
}

// HasOpenIDScope reports whether the effective scopes include "openid".
func (c SSOConfig) HasOpenIDScope() bool {
	for _, s := range c.EffectiveScopes() {
		if s == "openid" {
			return true
		}
	}
	return false
}

// Configured reports whether any SSO setting (including policy-only variables) was provided.
func (c SSOConfig) Configured() bool {
	return strings.TrimSpace(c.ClientID) != "" ||
		strings.TrimSpace(c.ClientSecret) != "" ||
		strings.TrimSpace(c.Issuer) != "" ||
		strings.TrimSpace(c.AuthURL) != "" ||
		strings.TrimSpace(c.TokenURL) != "" ||
		strings.TrimSpace(c.UserInfoURL) != "" ||
		strings.TrimSpace(c.JWKSURL) != "" ||
		len(c.AllowedOrigins) > 0 ||
		len(c.Allowlist) > 0 ||
		c.AllowlistRaw != ""
}

// Validate checks configured SSO URLs, policy allowlists, and required pairings without ever
// echoing ClientSecret. Returns nil only when SSO is completely unconfigured or completely valid.
func (c SSOConfig) Validate() error {
	if !c.Configured() {
		return nil
	}
	var problems []string
	if c.AllowlistRaw != "" {
		if _, err := parseSSOAllowlistStrict(c.AllowlistRaw); err != nil {
			problems = append(problems, fmt.Sprintf("TON618_SSO_ALLOWLIST: %v", err))
		}
	}
	for _, entry := range c.Allowlist {
		if err := validateSSOAllowlistEntry(entry); err != nil {
			problems = append(problems, fmt.Sprintf("TON618_SSO_ALLOWLIST (%q): %v", entry, err))
		}
	}
	for _, origin := range c.AllowedOrigins {
		if err := ValidateSSOOrigin(origin, c.Production); err != nil {
			problems = append(problems, fmt.Sprintf("TON618_SSO_ALLOWED_ORIGINS (%q): %v", origin, err))
		}
	}
	if strings.TrimSpace(c.ClientID) == "" {
		problems = append(problems, "TON618_SSO_CLIENT_ID is required")
	}
	if strings.TrimSpace(c.ClientSecret) == "" {
		problems = append(problems, "TON618_SSO_CLIENT_SECRET is required")
	}
	hasIssuer := strings.TrimSpace(c.Issuer) != ""
	hasAllExplicit := strings.TrimSpace(c.AuthURL) != "" &&
		strings.TrimSpace(c.TokenURL) != "" &&
		strings.TrimSpace(c.UserInfoURL) != ""
	if !hasIssuer && !hasAllExplicit {
		problems = append(problems, "set TON618_SSO_ISSUER or all three of TON618_SSO_AUTH_URL, TON618_SSO_TOKEN_URL, TON618_SSO_USERINFO_URL")
	}
	if hasIssuer {
		if err := ValidateSSOEndpointURL(c.Issuer, false, c.Production); err != nil {
			problems = append(problems, fmt.Sprintf("TON618_SSO_ISSUER: %v", err))
		}
	}
	for _, pair := range []struct {
		name string
		val  string
	}{
		{"TON618_SSO_AUTH_URL", c.AuthURL},
		{"TON618_SSO_TOKEN_URL", c.TokenURL},
		{"TON618_SSO_USERINFO_URL", c.UserInfoURL},
		{"TON618_SSO_JWKS_URL", c.JWKSURL},
	} {
		if strings.TrimSpace(pair.val) == "" {
			continue
		}
		if err := ValidateSSOEndpointURL(pair.val, true, c.Production); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", pair.name, err))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Enabled reports whether generic SSO sign-in is completely and validly configured.
func (c SSOConfig) Enabled() bool {
	if strings.TrimSpace(c.ClientID) == "" || strings.TrimSpace(c.ClientSecret) == "" {
		return false
	}
	hasEndpoints := strings.TrimSpace(c.Issuer) != "" ||
		(strings.TrimSpace(c.AuthURL) != "" &&
			strings.TrimSpace(c.TokenURL) != "" &&
			strings.TrimSpace(c.UserInfoURL) != "")
	return hasEndpoints && c.Validate() == nil
}

// EmailAllowed reports whether email is permitted by TON618_SSO_ALLOWLIST.
// When Allowlist is empty (and AllowlistRaw is unset), every valid email is allowed.
// If AllowlistRaw was set non-empty with zero valid entries, fails closed (returns false).
func (c SSOConfig) EmailAllowed(email string) bool {
	if len(c.Allowlist) == 0 {
		return c.AllowlistRaw == ""
	}
	if strings.ContainsFunc(email, unicode.IsControl) {
		return false
	}
	e := strings.ToLower(strings.TrimSpace(email))
	_, domain, ok := strings.Cut(e, "@")
	if !ok || e == "" || domain == "" || strings.Count(e, "@") != 1 {
		return false
	}
	for _, raw := range c.Allowlist {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		if strings.HasPrefix(entry, "@") {
			if domain == entry[1:] {
				return true
			}
			continue
		}
		if e == entry {
			return true
		}
	}
	return false
}

// parseSSOAllowlistStrict parses TON618_SSO_ALLOWLIST. An empty raw string means unset (allow all).
// Any non-empty string with control chars, empty comma segments (e.g. ", ,", "a@b.com,"), or zero
// usable entries returns an error so malformed allowlists NEVER degrade to allow-all (M-5).
func parseSSOAllowlistStrict(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	if strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, errors.New("must not contain control characters")
	}
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("is non-empty but contains no entries")
	}
	segments := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(segments))
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		fields := strings.Fields(seg)
		if len(fields) == 0 {
			return nil, errors.New("contains an empty comma-separated entry")
		}
		for _, f := range fields {
			e := strings.ToLower(f)
			if err := validateSSOAllowlistEntry(e); err != nil {
				return nil, fmt.Errorf("invalid entry %q: %w", f, err)
			}
			if _, dup := seen[e]; dup {
				continue
			}
			seen[e] = struct{}{}
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("contains no valid entries")
	}
	return out, nil
}

func validateSSOAllowlistEntry(raw string) error {
	if raw == "" {
		return errors.New("allowlist entry is empty")
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return errors.New("allowlist entry must not contain whitespace or control characters")
	}
	e := strings.ToLower(raw)
	if strings.HasPrefix(e, "@") {
		if !isValidSSODomain(e[1:]) {
			return errors.New("invalid @domain entry (must be an exact DNS domain like @example.com)")
		}
		return nil
	}
	if len(e) > 254 || strings.Count(e, "@") != 1 {
		return errors.New("must be a valid email address or @domain")
	}
	parsed, err := mail.ParseAddress(e)
	if err != nil || !strings.EqualFold(parsed.Address, e) {
		return errors.New("must be a valid email address or @domain")
	}
	local, domain, ok := strings.Cut(e, "@")
	if !ok || local == "" || !isValidSSODomain(domain) {
		return errors.New("must be a valid email address or @domain")
	}
	return nil
}

// isValidSSODomain validates an exact ASCII DNS domain (RFC 1035/1123): 2+ labels of [a-z0-9-],
// no wildcards, paths, ports, leading/trailing dots/hyphens, empty labels, or xn-- punycode labels,
// ending with an alphabetic TLD of length >= 2.
func isValidSSODomain(domain string) bool {
	if len(domain) < 4 || len(domain) > 253 {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for i, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		if strings.HasPrefix(lbl, "xn--") {
			return false
		}
		isTLD := i == len(labels)-1
		if isTLD && len(lbl) < 2 {
			return false
		}
		for j := 0; j < len(lbl); j++ {
			ch := lbl[j]
			if isTLD {
				if ch < 'a' || ch > 'z' {
					return false
				}
			} else {
				if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
					return false
				}
			}
		}
	}
	return true
}

// IsLoopbackHost reports whether host names localhost or a loopback IP (127.0.0.0/8, ::1).
func IsLoopbackHost(host string) bool {
	return loopbackHost(host)
}

// ValidateSSOOrigin verifies that raw is a clean scheme://host[:port] origin (no path beyond "/",
// no query, no fragment, no credentials) permitted under the SSO scheme rules.
func ValidateSSOOrigin(raw string, production bool) error {
	if err := ValidateSSOEndpointURL(raw, false, production); err != nil {
		return err
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	if u.Path != "" && u.Path != "/" {
		return errors.New("origin must not include a path")
	}
	return nil
}

// CanonicalOrigin normalizes an http(s) URL to lowercase "scheme://host[:port]" with default
// ports (:443 for https, :80 for http) stripped.
func CanonicalOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return "", errors.New("invalid URL origin")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), nil
	}
	if strings.Contains(host, ":") {
		return scheme + "://[" + host + "]", nil
	}
	return scheme + "://" + host, nil
}

// ValidateSSOEndpointURL validates an OIDC / OAuth2 endpoint URL (configured or discovered):
//   - valid absolute URL with non-empty host, no whitespace/control characters, no embedded userinfo, no fragment;
//   - https:// is always accepted;
//   - http:// is accepted only for loopback hosts or outside production (TON618_ENV != "production");
//   - when allowQuery is false (OIDC issuer URL), query strings are rejected per OIDC Discovery §3.
func ValidateSSOEndpointURL(raw string, allowQuery, production bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("URL is empty")
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return errors.New("URL must not contain whitespace or control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Host == "" || u.Hostname() == "" {
		return errors.New("URL must have a non-empty host")
	}
	if u.User != nil {
		return errors.New("URL must not embed userinfo credentials")
	}
	if u.Fragment != "" {
		return errors.New("URL must not contain a fragment")
	}
	if !allowQuery && u.RawQuery != "" {
		return errors.New("issuer URL must not contain a query string")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if loopbackHost(u.Hostname()) || !production {
			return nil
		}
		return errors.New("must use https:// in production (http:// is allowed only for loopback)")
	default:
		return fmt.Errorf("unsupported URL scheme %q (expected https)", u.Scheme)
	}
}
