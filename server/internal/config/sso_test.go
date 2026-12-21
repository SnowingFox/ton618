package config

import (
	"strings"
	"testing"
)

func TestLoadSSOConfigDefaults(t *testing.T) {
	cfg := LoadSSOConfig(func(string) string { return "" }, "")
	if cfg.Enabled() || cfg.Configured() {
		t.Fatalf("empty env should be disabled & unconfigured: %+v", cfg)
	}
	if cfg.Validate() != nil {
		t.Fatalf("empty env should validate cleanly: %v", cfg.Validate())
	}
	if cfg.DisplayName() != "SSO" {
		t.Fatalf("default Name = %q, want SSO", cfg.DisplayName())
	}
	if !cfg.PKCE {
		t.Fatal("PKCE should default to true")
	}
	if cfg.TrustEmail {
		t.Fatal("TrustEmail should default to false")
	}
	if cfg.AllowPrivateNetwork {
		t.Fatal("AllowPrivateNetwork should default to false")
	}
	wantScopes := []string{"openid", "email", "profile"}
	if got := cfg.EffectiveScopes(); strings.Join(got, " ") != strings.Join(wantScopes, " ") {
		t.Fatalf("default scopes = %v, want %v", got, wantScopes)
	}
	if !cfg.HasOpenIDScope() {
		t.Fatal("default scopes must include openid")
	}
}

func TestLoadSSOConfigCustomValuesAndSanitization(t *testing.T) {
	longName := strings.Repeat("A", 80)
	env := map[string]string{
		"TON618_SSO_CLIENT_ID":             "  client-123 ",
		"TON618_SSO_CLIENT_SECRET":         "  super-secret-xyz ",
		"TON618_SSO_NAME":                  "  " + longName + "\n\t  ",
		"TON618_SSO_ISSUER":                "https://sso.example.com",
		"TON618_SSO_JWKS_URL":              "https://keys.example.com/.well-known/jwks.json",
		"TON618_SSO_SCOPES":                "openid, email  profile groups",
		"TON618_SSO_PKCE":                  "false",
		"TON618_SSO_TRUST_EMAIL":           "true",
		"TON618_SSO_ALLOW_PRIVATE_NETWORK": "true",
		"TON618_SSO_ALLOWED_ORIGINS":       "https://auth.example.com, https://api.example.com",
		"TON618_SSO_SUB_CLAIM":             "employee_id",
		"TON618_SSO_EMAIL_CLAIM":           "work_email",
		"TON618_SSO_NAME_CLAIM":            "display_name",
		"TON618_SSO_AVATAR_CLAIM":          "avatar_big",
	}
	cfg := LoadSSOConfig(func(k string) string { return env[k] }, "production")
	if !cfg.Enabled() {
		t.Fatalf("expected enabled, validate=%v", cfg.Validate())
	}
	if len([]rune(cfg.Name)) != MaxSSONameRunes {
		t.Fatalf("Name length = %d, want %d", len([]rune(cfg.Name)), MaxSSONameRunes)
	}
	if cfg.PKCE {
		t.Fatal("expected PKCE=false")
	}
	if !cfg.TrustEmail {
		t.Fatal("expected TrustEmail=true")
	}
	if !cfg.AllowPrivateNetwork {
		t.Fatal("expected AllowPrivateNetwork=true")
	}
	if cfg.JWKSURL != "https://keys.example.com/.well-known/jwks.json" {
		t.Fatalf("JWKSURL = %q", cfg.JWKSURL)
	}
	if got := strings.Join(cfg.AllowedOrigins, ","); got != "https://auth.example.com,https://api.example.com" {
		t.Fatalf("AllowedOrigins = %q", got)
	}
	if got := strings.Join(cfg.EffectiveScopes(), " "); got != "openid email profile groups" {
		t.Fatalf("scopes = %q", got)
	}
	if cfg.SubClaim != "employee_id" || cfg.EmailClaim != "work_email" || cfg.NameClaim != "display_name" || cfg.AvatarClaim != "avatar_big" {
		t.Fatalf("claim overrides not loaded: %+v", cfg)
	}
	if !cfg.Production {
		t.Fatal("expected Production=true")
	}
}

func TestSSOConfigEnabledVariants(t *testing.T) {
	// Issuer-only discovery mode
	disc := SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: "https://sso.example.com"}
	if !disc.Enabled() {
		t.Fatalf("discovery mode should be enabled: %v", disc.Validate())
	}

	// Explicit endpoints without Issuer
	explicit := SSOConfig{
		ClientID:     "cid",
		ClientSecret: "sec",
		AuthURL:      "https://sso.example.com/authorize",
		TokenURL:     "https://sso.example.com/token",
		UserInfoURL:  "https://sso.example.com/userinfo",
		JWKSURL:      "https://sso.example.com/jwks.json",
	}
	if !explicit.Enabled() {
		t.Fatalf("explicit mode should be enabled: %v", explicit.Validate())
	}

	// Missing one explicit endpoint without Issuer
	partial := explicit
	partial.UserInfoURL = ""
	if partial.Enabled() {
		t.Fatal("partial explicit endpoints without issuer must be disabled")
	}
	if err := partial.Validate(); err == nil {
		t.Fatal("expected validation error for missing UserInfoURL")
	}

	// Invalid JWKSURL or AllowedOrigins must disable SSO
	badJWKS := explicit
	badJWKS.JWKSURL = "ftp://sso.example.com/jwks"
	if badJWKS.Enabled() || badJWKS.Validate() == nil {
		t.Fatal("invalid JWKSURL must disable SSO")
	}
	badOrigin := disc
	badOrigin.AllowedOrigins = []string{"https://auth.example.com/path-not-allowed"}
	if badOrigin.Enabled() || badOrigin.Validate() == nil {
		t.Fatal("origin with path must fail validation")
	}

	// Missing ClientSecret must be disabled and validation error must not leak secrets
	noSecret := SSOConfig{ClientID: "cid", Issuer: "https://sso.example.com"}
	if noSecret.Enabled() || noSecret.Validate() == nil {
		t.Fatal("missing secret must disable and fail validation")
	}
}

func TestValidateSSOEndpointURLAndCanonicalOrigin(t *testing.T) {
	validCases := []struct {
		raw        string
		allowQuery bool
		prod       bool
	}{
		{"https://sso.example.com", false, true},
		{"https://sso.example.com/oauth/authorize?tenant=acme", true, true},
		{"http://127.0.0.1:9000/oauth/token", true, true},
		{"http://localhost:8080", false, true},
		{"http://[::1]:8080/userinfo", true, true},
		{"http://sso.example.com/authorize", true, false}, // non-prod allows http
	}
	for _, tc := range validCases {
		if err := ValidateSSOEndpointURL(tc.raw, tc.allowQuery, tc.prod); err != nil {
			t.Errorf("ValidateSSOEndpointURL(%q, allowQuery=%v, prod=%v) unexpected error: %v", tc.raw, tc.allowQuery, tc.prod, err)
		}
	}

	invalidCases := []struct {
		raw        string
		allowQuery bool
		prod       bool
	}{
		{"", false, false},
		{"ftp://sso.example.com", false, false},
		{"javascript:alert(1)", true, false},
		{"https:///no-host", false, false},
		{"https://user:pass@sso.example.com/token", true, false},
		{"https://sso.example.com/auth#frag", true, false},
		{"https://sso.example.com?foo=bar", false, false}, // issuer forbids query
		{"http://sso.example.com", false, true},           // non-loopback http in prod
		{"https://sso.example.com/a\nb", true, false},     // control char
	}
	for _, tc := range invalidCases {
		if err := ValidateSSOEndpointURL(tc.raw, tc.allowQuery, tc.prod); err == nil {
			t.Errorf("ValidateSSOEndpointURL(%q, allowQuery=%v, prod=%v) expected error, got nil", tc.raw, tc.allowQuery, tc.prod)
		}
	}

	// CanonicalOrigin normalizes default ports and host casing.
	if got, err := CanonicalOrigin("HTTPS://SSO.Example.COM:443/oauth/token"); err != nil || got != "https://sso.example.com" {
		t.Fatalf("CanonicalOrigin https:443 = %q err=%v", got, err)
	}
	if got, err := CanonicalOrigin("http://sso.example.com:80/a"); err != nil || got != "http://sso.example.com" {
		t.Fatalf("CanonicalOrigin http:80 = %q err=%v", got, err)
	}
	if got, err := CanonicalOrigin("https://sso.example.com:8443/a"); err != nil || got != "https://sso.example.com:8443" {
		t.Fatalf("CanonicalOrigin https:8443 = %q err=%v", got, err)
	}

	// Ensure invalid URL disables SSOConfig and never leaks ClientSecret in error message.
	bad := SSOConfig{
		ClientID:     "cid",
		ClientSecret: "super-sensitive-secret-value",
		Issuer:       "http://sso.example.com",
		Production:   true,
	}
	if bad.Enabled() {
		t.Fatal("invalid production HTTP issuer must disable SSO")
	}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected validation error")
	} else if strings.Contains(err.Error(), "super-sensitive-secret-value") {
		t.Fatalf("validation error leaked secret: %v", err)
	}
}

func TestSSOAllowlistParsingValidationAndMatching(t *testing.T) {
	// Default empty allowlist allows any valid email.
	empty := SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: "https://sso.example.com"}
	if !empty.EmailAllowed("anyone@example.com") {
		t.Fatal("empty allowlist must allow any valid email")
	}

	// Parsing trims, lowercases, and deduplicates comma/whitespace-separated entries.
	env := map[string]string{
		"TON618_SSO_CLIENT_ID":     "cid",
		"TON618_SSO_CLIENT_SECRET": "sec",
		"TON618_SSO_ISSUER":        "https://sso.example.com",
		"TON618_SSO_ALLOWLIST":     "  Alice@Example.COM, @Corp.Example.com  alice@example.com ",
	}
	cfg := LoadSSOConfig(func(k string) string { return env[k] }, "production")
	if !cfg.Enabled() {
		t.Fatalf("valid allowlist should be enabled: %v", cfg.Validate())
	}
	if got := strings.Join(cfg.Allowlist, ","); got != "alice@example.com,@corp.example.com" {
		t.Fatalf("Allowlist = %q", got)
	}

	// Exact email (case-insensitive) and exact @domain matches.
	for _, okEmail := range []string{"alice@example.com", "ALICE@Example.COM", "bob@corp.example.com", "CAROL@CORP.EXAMPLE.COM"} {
		if !cfg.EmailAllowed(okEmail) {
			t.Errorf("EmailAllowed(%q) = false, want true", okEmail)
		}
	}
	// Reject unlisted emails and suffix/subdomain tricks.
	for _, badEmail := range []string{
		"", "not-an-email",
		"bob@example.com",
		"alice@evil-example.com",
		"bob@evil-corp.example.com",
		"bob@sub.corp.example.com",
		"corp.example.com@other.example.com",
	} {
		if cfg.EmailAllowed(badEmail) {
			t.Errorf("EmailAllowed(%q) = true, want false", badEmail)
		}
	}

	// Invalid allowlist entries must fail Validate() and disable SSO.
	for _, badEntry := range []string{
		"@", "@localhost", "@.example.com", "@example.com.", "@@example.com",
		"@*.example.com", "@example.com/path", "@example.com:443", "@-bad.example.com",
		"@bad-.example.com", "@xn--bcher-kva.example.com", "@example.123", "@a..b.com",
		"not-an-email", "alice@localhost", "a@b@example.com", "alice@example.com\n",
	} {
		c := SSOConfig{ClientID: "cid", ClientSecret: "sec", Issuer: "https://sso.example.com", Allowlist: []string{badEntry}}
		if c.Enabled() || c.Validate() == nil {
			t.Errorf("invalid allowlist entry %q should fail validation", badEntry)
		}
	}

	// Malformed non-empty raw TON618_SSO_ALLOWLIST must NEVER degrade to allow-all (M-5).
	for _, badRaw := range []string{",", " , , ", "   ", "alice@example.com,", ",alice@example.com", "alice@example.com,,bob@example.com", "alice@example.com\n"} {
		e := map[string]string{
			"TON618_SSO_CLIENT_ID":     "cid",
			"TON618_SSO_CLIENT_SECRET": "sec",
			"TON618_SSO_ISSUER":        "https://sso.example.com",
			"TON618_SSO_ALLOWLIST":     badRaw,
		}
		loaded := LoadSSOConfig(func(k string) string { return e[k] }, "production")
		if loaded.Enabled() || loaded.Validate() == nil {
			t.Errorf("malformed raw allowlist %q must fail validation and disable SSO", badRaw)
		}
		if loaded.EmailAllowed("alice@example.com") {
			t.Errorf("malformed raw allowlist %q must fail closed in EmailAllowed", badRaw)
		}
	}

	// Policy-only (allowlist-only) config must still be validated.
	onlyAL := LoadSSOConfig(func(k string) string {
		if k == "TON618_SSO_ALLOWLIST" {
			return "@*.example.com"
		}
		return ""
	}, "production")
	if !onlyAL.Configured() || onlyAL.Validate() == nil {
		t.Fatal("allowlist-only invalid config must fail Validate()")
	}
}
