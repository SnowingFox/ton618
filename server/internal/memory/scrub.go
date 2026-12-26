package memory

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

// ErrSecretDetected is returned when a memory entry contains text resembling an API key,
// token, password, or private key.
var ErrSecretDetected = errors.New("memory entries cannot contain secrets, tokens, or credentials")

const (
	// MaxTextChars caps the one-line memory summary.
	MaxTextChars = 500
	// MaxDetailChars caps optional markdown detail attached to one entry.
	MaxDetailChars = 32 * 1024
)

type secretRule struct {
	name string
	re   *regexp.Regexp
}

var secretRules = []secretRule{
	{
		name: "private key block",
		re:   regexp.MustCompile(`(?i)-----BEGIN\s+(?:[A-Z0-9 ]+\s+)?PRIVATE KEY-----`),
	},
	{
		name: "AWS access key",
		re:   regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA|AROA|AIPA|ANPA|ANVA)[0-9A-Z]{16}\b`),
	},
	{
		name: "GitHub token",
		re:   regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
	},
	{
		name: "GitLab token",
		re:   regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	},
	{
		name: "Slack token",
		re:   regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	},
	{
		name: "OpenAI / Anthropic / Stripe secret key",
		re:   regexp.MustCompile(`\bsk-(?:ant-|proj-|live-|test-)?[A-Za-z0-9_-]{20,}\b`),
	},
	{
		name: "Google API key",
		re:   regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	},
	{
		name: "Hugging Face token",
		re:   regexp.MustCompile(`\bhf_[A-Za-z0-9]{20,}\b`),
	},
	{
		name: "npm token",
		re:   regexp.MustCompile(`\bnpm_[A-Za-z0-9]{20,}\b`),
	},
	{
		name: "Tailscale key",
		re:   regexp.MustCompile(`\btskey-(?:auth|api|client)-[A-Za-z0-9_-]{12,}\b`),
	},
	{
		name: "Ton618 token",
		re:   regexp.MustCompile(`\bton618_(?:key|tok|pat|dev|turn)_[A-Za-z0-9_-]{12,}\b`),
	},
	{
		name: "JWT token",
		re:   regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	},
	{
		name: "Bearer authorization header",
		re:   regexp.MustCompile(`(?i)\bAuthorization\s*:\s*Bearer\s+[A-Za-z0-9._~+/=-]{16,}`),
	},
	{
		name: "embedded URL credentials",
		re:   regexp.MustCompile(`(?i)\b(?:https?|postgres(?:ql)?|mysql|redis|amqp|mongodb(?:\+srv)?)://[^/\s:@]{1,64}:[^/\s@]{6,}@`),
	},
	{
		name: "credential assignment",
		re:   regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])(?:[A-Za-z0-9_-]*[_-])?(?:api[_-]?key|access[_-]?token|auth[_-]?token|secret[_-]?key|access[_-]?key|client[_-]?secret|app[_-]?secret|private[_-]?key|token|secret|password|passwd)\s*[:=]\s*["']?([A-Za-z0-9._~+/=-]{12,})["']?`),
	},
}

// placeholderValues are obvious dummy values often written in documentation or examples.
var placeholderRe = regexp.MustCompile(`(?i)^(?:x+|your[_-].*|example.*|changeme|placeholder|redacted|dummy|fake.*|test[_-]?value|<[^>]+>|\$\{?[A-Z0-9_]+\}?)$`)

// DetectSecret reports whether text contains a secret-like credential or key pattern, returning
// the matched rule name (never echoing the secret value itself).
func DetectSecret(text string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	if hiddentoken.Hide(text) != text {
		return "Ton618 token", true
	}
	for _, rule := range secretRules {
		matches := rule.re.FindAllStringSubmatch(text, -1)
		for _, m := range matches {
			if len(m) > 1 && m[1] != "" {
				if placeholderRe.MatchString(strings.TrimSpace(m[1])) {
					continue
				}
			}
			// For embedded URL credentials, ignore obvious local/dev placeholders like postgres://ton618:ton618@127.0.0.1
			if rule.name == "embedded URL credentials" && isLocalPlaceholderURL(m[0]) {
				continue
			}
			return rule.name, true
		}
	}
	return "", false
}

func isLocalPlaceholderURL(snippet string) bool {
	lower := strings.ToLower(snippet)
	schemeEnd := strings.Index(lower, "://")
	if schemeEnd < 0 {
		return false
	}
	creds := lower[schemeEnd+3 : len(lower)-1] // strip trailing '@'
	user, pass, ok := strings.Cut(creds, ":")
	if !ok {
		return false
	}
	if user == pass && len(pass) <= 12 {
		return true
	}
	return placeholderRe.MatchString(pass)
}

// NormalizeText cleans a single-line memory summary and validates length and line constraints.
func NormalizeText(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", errors.New("memory text must be a single line; put longer notes in detail")
	}
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", errors.New("memory text is required")
	}
	if len([]rune(clean)) > MaxTextChars {
		return "", fmt.Errorf("memory text is limited to %d characters", MaxTextChars)
	}
	return clean, nil
}

// ValidateEntry validates both the single-line text and optional markdown detail, refusing secrets.
func ValidateEntry(text, detail string) (string, string, error) {
	cleanText, err := NormalizeText(text)
	if err != nil {
		return "", "", err
	}
	cleanDetail := strings.TrimSpace(strings.ReplaceAll(detail, "\r\n", "\n"))
	if len(cleanDetail) > MaxDetailChars {
		return "", "", fmt.Errorf("memory detail is limited to %d bytes", MaxDetailChars)
	}
	if reason, found := DetectSecret(cleanText); found {
		return "", "", fmt.Errorf("%w (%s)", ErrSecretDetected, reason)
	}
	if reason, found := DetectSecret(cleanDetail); found {
		return "", "", fmt.Errorf("%w in detail (%s)", ErrSecretDetected, reason)
	}
	return cleanText, cleanDetail, nil
}
