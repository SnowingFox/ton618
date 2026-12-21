package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/config"
)

const (
	ssoClockSkew       = 60 * time.Second
	ssoMaxFutureIAT    = 2 * time.Minute
	ssoMaxTokenAge     = 15 * time.Minute
	ssoMaxAvatarURLLen = 2048
	ssoMaxSubLen       = 255
	ssoMaxNameRunes    = 200
)

// ErrSSOInvalidEmail indicates that the SSO provider omitted or supplied an invalid email claim
// (including control characters or malformed syntax), allowing callers with an active email
// allowlist to route through the consistent allowlist denial contract (L-6).
var ErrSSOInvalidEmail = errors.New("sso userinfo missing or invalid email")

var (
	defaultSubClaims    = []string{"sub", "id", "user_id", "employee_id", "username"}
	defaultNameClaims   = []string{"name", "nickname", "preferred_username", "username"}
	defaultAvatarClaims = []string{"picture", "avatar_url", "avatar", "photo"}
)

// verifyIDToken cryptographically verifies an OIDC ID Token and validates all required OIDC Core
// §3.1.3.7 claims (iat, exp, nbf, aud, azp, iss, nonce). Every supported algorithm is verified
// cryptographically: HS256/384/512 with ClientSecret, and RS*/PS*/ES*/EdDSA with the issuer JWKS.
func (s *SSOOAuth) verifyIDToken(ctx context.Context, jwksURI, idToken, expectedNonce string) (map[string]any, error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, errors.New("sso id_token malformed")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("sso id_token header decode failed")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("sso id_token payload decode failed")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) == 0 {
		return nil, errors.New("sso id_token signature decode failed")
	}

	var hdr struct {
		Alg  string   `json:"alg"`
		Kid  string   `json:"kid"`
		Crit []string `json:"crit"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return nil, errors.New("sso id_token header invalid JSON")
	}
	if len(hdr.Crit) > 0 {
		return nil, errors.New("sso id_token contains unsupported crit header")
	}
	alg := strings.TrimSpace(hdr.Alg)
	if alg == "" || strings.EqualFold(alg, "none") {
		return nil, errors.New("sso id_token alg=none is not allowed")
	}

	signingInput := []byte(parts[0] + "." + parts[1])
	switch alg {
	case "HS256":
		if strings.TrimSpace(s.Config.ClientSecret) == "" || !verifyHMAC(sha256.New, []byte(s.Config.ClientSecret), signingInput, sigBytes) {
			return nil, errors.New("sso id_token HS256 signature invalid")
		}
	case "HS384":
		if strings.TrimSpace(s.Config.ClientSecret) == "" || !verifyHMAC(sha512.New384, []byte(s.Config.ClientSecret), signingInput, sigBytes) {
			return nil, errors.New("sso id_token HS384 signature invalid")
		}
	case "HS512":
		if strings.TrimSpace(s.Config.ClientSecret) == "" || !verifyHMAC(sha512.New, []byte(s.Config.ClientSecret), signingInput, sigBytes) {
			return nil, errors.New("sso id_token HS512 signature invalid")
		}
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA":
		resolvedJWKS, err := s.resolveJWKSURI(ctx, jwksURI)
		if err != nil {
			return nil, err
		}
		if err := s.verifyAsymmetricSignature(ctx, resolvedJWKS, alg, strings.TrimSpace(hdr.Kid), signingInput, sigBytes); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("sso id_token unsupported alg %q", alg)
	}

	claims, err := decodeJSONObject(payloadBytes)
	if err != nil {
		return nil, errors.New("sso id_token claims invalid JSON")
	}

	now := s.now()
	exp, ok := claimUnixTime(claims["exp"])
	if !ok {
		return nil, errors.New("sso id_token missing or invalid exp")
	}
	if now.After(exp.Add(ssoClockSkew)) {
		return nil, errors.New("sso id_token expired")
	}
	iat, ok := claimUnixTime(claims["iat"])
	if !ok {
		return nil, errors.New("sso id_token missing or invalid iat")
	}
	if iat.After(now.Add(ssoMaxFutureIAT)) {
		return nil, errors.New("sso id_token iat is in the future")
	}
	if now.Sub(iat) > ssoMaxTokenAge {
		return nil, errors.New("sso id_token iat is too old")
	}
	if rawNbf, present := claims["nbf"]; present && rawNbf != nil {
		nbf, ok := claimUnixTime(rawNbf)
		if !ok {
			return nil, errors.New("sso id_token invalid nbf")
		}
		if now.Add(ssoClockSkew).Before(nbf) {
			return nil, errors.New("sso id_token not yet valid")
		}
	}

	if err := verifyAudience(claims, s.Config.ClientID); err != nil {
		return nil, err
	}

	if issuer := strings.TrimSpace(s.Config.Issuer); issuer != "" {
		gotIss := claimString(claims["iss"])
		if gotIss == "" || normalizeIssuer(gotIss) != normalizeIssuer(issuer) {
			return nil, errors.New("sso id_token issuer mismatch")
		}
	}

	if expectedNonce != "" && s.HasOpenIDScope() {
		gotNonce := claimString(claims["nonce"])
		if gotNonce == "" || subtle.ConstantTimeCompare([]byte(gotNonce), []byte(expectedNonce)) != 1 {
			return nil, errors.New("sso id_token nonce mismatch")
		}
	}

	return claims, nil
}

func verifyHMAC(h func() hash.Hash, key, msg, sig []byte) bool {
	mac := hmac.New(h, key)
	_, _ = mac.Write(msg)
	expected := mac.Sum(nil)
	return subtle.ConstantTimeCompare(sig, expected) == 1
}

// verifyAudience enforces OIDC Core §3.1.3.7 rules 3–5:
//   - aud must be a string equal to clientID, or a non-empty string array containing clientID;
//   - whenever azp is present (single or multi aud), it must be a string equal to clientID;
//   - when aud has more than one entry, azp MUST be present and equal to clientID.
func verifyAudience(claims map[string]any, clientID string) error {
	rawAud, ok := claims["aud"]
	if !ok || rawAud == nil {
		return errors.New("sso id_token missing aud")
	}

	multiAud := false
	switch v := rawAud.(type) {
	case string:
		if v != clientID {
			return errors.New("sso id_token aud mismatch")
		}
	case []any:
		if len(v) == 0 {
			return errors.New("sso id_token aud array is empty")
		}
		found := false
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return errors.New("sso id_token aud contains non-string entry")
			}
			if s == clientID {
				found = true
			}
		}
		if !found {
			return errors.New("sso id_token aud does not include client_id")
		}
		multiAud = len(v) > 1
	default:
		return errors.New("sso id_token aud invalid type")
	}

	rawAzp, hasAzp := claims["azp"]
	if hasAzp && rawAzp != nil {
		azp, ok := rawAzp.(string)
		if !ok || azp == "" || azp != clientID {
			return errors.New("sso id_token azp mismatch")
		}
		return nil
	}
	if multiAud {
		return errors.New("sso id_token missing required azp for multi-audience token")
	}
	return nil
}

// verifyOIDCSubjectMatch enforces OIDC Core §2 and §5.3.2 whenever "openid" scope is requested:
// BOTH the signed ID token AND UserInfo must independently supply a non-empty JSON string "sub"
// (rejecting absent, null, numeric, whitespace-padded, or control-char values) and they must
// match identically, regardless of any custom TON618_SSO_SUB_CLAIM storage selector (M-10).
func verifyOIDCSubjectMatch(idClaims, userInfo map[string]any) error {
	idSub, ok := strictStringSub(idClaims["sub"])
	if !ok {
		return errors.New("sso oidc id_token missing valid string sub")
	}
	uiSub, ok := strictStringSub(userInfo["sub"])
	if !ok {
		return errors.New("sso oidc userinfo missing valid string sub")
	}
	if idSub != uiSub {
		return errors.New("sso oidc userinfo sub does not match id_token sub")
	}
	return nil
}

func strictStringSub(v any) (string, bool) {
	s, ok := v.(string)
	if !ok || s == "" || len(s) > ssoMaxSubLen || strings.TrimSpace(s) != s || strings.ContainsFunc(s, unicode.IsControl) {
		return "", false
	}
	return s, true
}

// verifySubMatch enforces OIDC Core §5.3.4 using exact opaque string comparison (without trimming
// whitespace, M-4) so non-canonical or whitespace-distinct subjects never silently collapse.
func verifySubMatch(userInfo, idClaims map[string]any, subClaim string) error {
	checkKey := func(key string) error {
		uiSub := claimIDString(userInfo[key])
		idSub := claimIDString(idClaims[key])
		if uiSub != "" && idSub != "" && uiSub != idSub {
			return errors.New("sso userinfo subject does not match id_token")
		}
		return nil
	}
	if err := checkKey("sub"); err != nil {
		return err
	}
	if subClaim != "" && subClaim != "sub" {
		if err := checkKey(subClaim); err != nil {
			return err
		}
	}
	return nil
}

func mergeClaimsWithFallback(primary, fallback map[string]any) map[string]any {
	out := make(map[string]any, len(primary)+len(fallback))
	for k, v := range primary {
		out[k] = v
	}
	for k, v := range fallback {
		existing, exists := out[k]
		if !exists || existing == nil {
			out[k] = v
			continue
		}
		if s, ok := existing.(string); ok && s == "" {
			out[k] = v
		}
	}
	return out
}

type sourceEmailEvidence struct {
	present     bool
	email       string
	hasVerified bool
	verified    bool
}

// extractSourceEmail parses the configured email claim and its paired verification evidence from
// a single claim map (either UserInfo or ID token). Rejects raw control characters before trimming
// ordinary spaces (L-6) and restricts standard "email_verified" evidence strictly to the standard
// "email" claim so custom email claims never inherit unrelated verification flags (H-3).
func extractSourceEmail(m map[string]any, emailKey string, isStandard bool) (sourceEmailEvidence, error) {
	if len(m) == 0 {
		return sourceEmailEvidence{}, nil
	}
	raw, exists := m[emailKey]
	if !exists || raw == nil {
		return sourceEmailEvidence{}, nil
	}
	rawStr, ok := raw.(string)
	if !ok {
		return sourceEmailEvidence{}, ErrSSOInvalidEmail
	}
	if strings.ContainsFunc(rawStr, unicode.IsControl) {
		return sourceEmailEvidence{}, ErrSSOInvalidEmail
	}
	if strings.TrimSpace(rawStr) == "" {
		return sourceEmailEvidence{}, nil
	}
	norm, err := NormalizeEmail(rawStr)
	if err != nil {
		return sourceEmailEvidence{}, ErrSSOInvalidEmail
	}

	ev := sourceEmailEvidence{present: true, email: norm}
	if isStandard {
		if hv, v, err := claimBoolStrict(m["email_verified"]); err == nil && hv {
			ev.hasVerified = true
			ev.verified = v
		}
	}
	return ev, nil
}

// resolveEmailAndVerification selects the winning email and pairs it strictly with verification
// evidence for THAT exact normalized address (H-3). Never transfers email_verified from an ID
// token onto a different UserInfo email (or vice versa), never inherits standard email_verified
// onto a custom EmailClaim, and treats conflicting explicit false as unverified unless TrustEmail=true.
func (s *SSOOAuth) resolveEmailAndVerification(userInfo, idClaims map[string]any) (string, bool, error) {
	emailKey := "email"
	if k := strings.TrimSpace(s.Config.EmailClaim); k != "" {
		emailKey = k
	}
	isStandard := emailKey == "email"

	uiEv, err := extractSourceEmail(userInfo, emailKey, isStandard)
	if err != nil {
		return "", false, err
	}
	idEv, err := extractSourceEmail(idClaims, emailKey, isStandard)
	if err != nil {
		return "", false, err
	}

	switch {
	case uiEv.present && idEv.present:
		if uiEv.email == idEv.email {
			// Same normalized address: explicit false in either source overrides unless TrustEmail=true.
			if (uiEv.hasVerified && !uiEv.verified) || (idEv.hasVerified && !idEv.verified) {
				return uiEv.email, s.Config.TrustEmail, nil
			}
			verified := s.Config.TrustEmail || (uiEv.hasVerified && uiEv.verified) || (idEv.hasVerified && idEv.verified)
			return uiEv.email, verified, nil
		}
		// Different addresses: UserInfo wins and keeps ONLY UserInfo's own verification evidence.
		return uiEv.email, s.Config.TrustEmail || (uiEv.hasVerified && uiEv.verified), nil
	case uiEv.present:
		return uiEv.email, s.Config.TrustEmail || (uiEv.hasVerified && uiEv.verified), nil
	case idEv.present:
		return idEv.email, s.Config.TrustEmail || (idEv.hasVerified && idEv.verified), nil
	default:
		return "", false, ErrSSOInvalidEmail
	}
}

func (s *SSOOAuth) extractUser(userInfo, idClaims map[string]any) (SSOUser, error) {
	merged := mergeClaimsWithFallback(userInfo, idClaims)

	var sub, subClaim string
	if key := strings.TrimSpace(s.Config.SubClaim); key != "" {
		subClaim = key
		sub = claimIDString(merged[key])
	} else if s.HasOpenIDScope() {
		// OIDC Core requires consistent "sub" subject evidence when no custom SubClaim override is set (M-9).
		subClaim = "sub"
		sub = claimIDString(merged["sub"])
	} else {
		for _, key := range defaultSubClaims {
			if v := claimIDString(merged[key]); v != "" {
				subClaim = key
				sub = v
				break
			}
		}
	}
	// Preserve opaque subject exactness: reject empty, overlong, control chars, or surrounding whitespace (M-4).
	if sub == "" || len(sub) > ssoMaxSubLen || strings.TrimSpace(sub) != sub || strings.ContainsFunc(sub, unicode.IsControl) {
		return SSOUser{}, errors.New("sso userinfo missing valid subject identifier")
	}

	email, emailVerified, err := s.resolveEmailAndVerification(userInfo, idClaims)
	if err != nil {
		return SSOUser{}, err
	}

	var name string
	if key := strings.TrimSpace(s.Config.NameClaim); key != "" {
		name = sanitizeDisplayName(claimString(merged[key]))
	} else {
		for _, key := range defaultNameClaims {
			if v := sanitizeDisplayName(claimString(merged[key])); v != "" {
				name = v
				break
			}
		}
	}

	var avatarURL string
	if key := strings.TrimSpace(s.Config.AvatarClaim); key != "" {
		avatarURL = SanitizeSSOAvatarURL(claimString(merged[key]), s.Config.Production)
	} else {
		for _, key := range defaultAvatarClaims {
			if v := SanitizeSSOAvatarURL(claimString(merged[key]), s.Config.Production); v != "" {
				avatarURL = v
				break
			}
		}
	}

	return SSOUser{
		Sub:           sub,
		SubClaim:      subClaim,
		Email:         email,
		EmailVerified: emailVerified,
		Name:          name,
		AvatarURL:     avatarURL,
	}, nil
}

// SanitizeSSOAvatarURL validates an external avatar URL returned by an SSO provider.
// Accepts only https:// (or loopback http:// outside production), non-empty host, no embedded
// credentials, no whitespace/control characters, max 2048 chars; returns "" on invalid input.
func SanitizeSSOAvatarURL(raw string, production bool) string {
	if strings.ContainsFunc(raw, unicode.IsControl) {
		return ""
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > ssoMaxAvatarURLLen {
		return ""
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.String()
	case "http":
		if !production && config.IsLoopbackHost(u.Hostname()) {
			return u.String()
		}
		return ""
	default:
		return ""
	}
}

func checkAppLevelError(m map[string]any, stage string) error {
	if errStr := claimString(m["error"]); errStr != "" {
		return fmt.Errorf("sso %s returned error", stage)
	}
	if rawCode, ok := m["code"]; ok && rawCode != nil {
		if num, ok := rawCode.(json.Number); ok {
			if n, err := num.Int64(); err == nil {
				if n != 0 {
					return fmt.Errorf("sso %s returned error code %d", stage, n)
				}
			} else if f, err := num.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f != 0 {
				return fmt.Errorf("sso %s returned error code", stage)
			}
		}
	}
	return nil
}

func decodeJSONObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("expected JSON object")
	}
	return m, nil
}

func claimString(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// claimIDString returns an exact opaque subject string (preserving any surrounding whitespace so
// callers can detect & reject non-canonical subjects rather than collapsing them) or exact int64.
func claimIDString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return strconv.FormatInt(n, 10)
		}
		return ""
	default:
		return ""
	}
}

func claimBoolStrict(v any) (present bool, val bool, err error) {
	if v == nil {
		return false, false, nil
	}
	switch t := v.(type) {
	case bool:
		return true, t, nil
	case string:
		if strings.ContainsFunc(t, unicode.IsControl) {
			return false, false, errors.New("invalid boolean string")
		}
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true":
			return true, true, nil
		case "false":
			return true, false, nil
		default:
			return false, false, errors.New("invalid boolean string")
		}
	default:
		return false, false, errors.New("invalid boolean type")
	}
}

func claimUnixTime(v any) (time.Time, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	if n, err := num.Int64(); err == nil && n > 0 {
		return time.Unix(n, 0).UTC(), true
	}
	if f, err := num.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 {
		sec, frac := math.Modf(f)
		return time.Unix(int64(sec), int64(frac*float64(time.Second))).UTC(), true
	}
	return time.Time{}, false
}

func sanitizeDisplayName(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	runes := []rune(cleaned)
	if len(runes) > ssoMaxNameRunes {
		cleaned = strings.TrimSpace(string(runes[:ssoMaxNameRunes]))
	}
	return cleaned
}
