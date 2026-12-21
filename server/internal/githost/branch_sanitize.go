package githost

import (
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/target"
)

const maxSafeBranchBytes = 255

// ContainsCredentialEncoding reports whether value contains secret verbatim, URL-encoded, Base64
// or Base64url-encoded (either alone or paired with username as `username:secret`), or echoes a
// substantial contiguous substring (>=8 chars) of secret (H1).
func ContainsCredentialEncoding(value, username, secret string) bool {
	sec := strings.TrimSpace(secret)
	if sec == "" || strings.TrimSpace(value) == "" {
		return false
	}
	lowVal := strings.ToLower(value)
	needles := []string{
		sec,
		url.QueryEscape(sec),
		url.PathEscape(sec),
		base64.StdEncoding.EncodeToString([]byte(sec)),
		base64.RawStdEncoding.EncodeToString([]byte(sec)),
		base64.URLEncoding.EncodeToString([]byte(sec)),
		base64.RawURLEncoding.EncodeToString([]byte(sec)),
	}
	for _, u := range candidateBasicUsers(username) {
		pair := u + ":" + sec
		needles = append(needles,
			pair,
			base64.StdEncoding.EncodeToString([]byte(pair)),
			base64.RawStdEncoding.EncodeToString([]byte(pair)),
			base64.URLEncoding.EncodeToString([]byte(pair)),
			base64.RawURLEncoding.EncodeToString([]byte(pair)),
		)
	}
	for _, n := range needles {
		if n == "" {
			continue
		}
		if strings.Contains(value, n) || strings.Contains(lowVal, strings.ToLower(n)) {
			return true
		}
	}
	trimmed := strings.TrimSpace(value)
	if len(trimmed) >= 8 && strings.Contains(sec, trimmed) {
		return true
	}
	return false
}

func candidateBasicUsers(username string) []string {
	u := strings.TrimSpace(username)
	if u == "" {
		return []string{"oauth2"}
	}
	if u == "oauth2" {
		return []string{"oauth2"}
	}
	return []string{u, "oauth2"}
}

// SanitizeBranchRef validates an upstream-advertised default branch name (syntax + length <=255)
// and withholds it if it contains the caller's saved credential or any authorization/URL encoding
// of that credential (H1).
func SanitizeBranchRef(branch, username, secret string) string {
	b := strings.TrimSpace(branch)
	if b == "" || len(b) > maxSafeBranchBytes {
		return ""
	}
	if err := target.ValidateBranchName(b); err != nil {
		return ""
	}
	if ContainsCredentialEncoding(b, username, secret) {
		return ""
	}
	return b
}

// RedactCredentialString scrubs both literal and encoded forms of secret from msg (H1).
func RedactCredentialString(msg, username, secret string) string {
	sec := strings.TrimSpace(secret)
	if sec == "" || msg == "" {
		return msg
	}
	out := strings.ReplaceAll(msg, sec, "[REDACTED]")
	for _, enc := range []string{
		url.QueryEscape(sec),
		url.PathEscape(sec),
		base64.StdEncoding.EncodeToString([]byte(sec)),
		base64.RawStdEncoding.EncodeToString([]byte(sec)),
		base64.URLEncoding.EncodeToString([]byte(sec)),
		base64.RawURLEncoding.EncodeToString([]byte(sec)),
	} {
		if enc != "" {
			out = strings.ReplaceAll(out, enc, "[REDACTED]")
		}
	}
	for _, u := range candidateBasicUsers(username) {
		pair := u + ":" + sec
		for _, enc := range []string{
			pair,
			base64.StdEncoding.EncodeToString([]byte(pair)),
			base64.RawStdEncoding.EncodeToString([]byte(pair)),
			base64.URLEncoding.EncodeToString([]byte(pair)),
			base64.RawURLEncoding.EncodeToString([]byte(pair)),
		} {
			if enc != "" {
				out = strings.ReplaceAll(out, enc, "[REDACTED]")
			}
		}
	}
	return out
}
