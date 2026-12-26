package turn

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const maxSetupDetailRunes = 160

var (
	reSetupURLCreds   = regexp.MustCompile(`(?i)\b(https?://)([^/@\s]+)@`)
	reSetupAuthHeader = regexp.MustCompile(`(?i)\b(authorization\s*:\s*(?:bearer|basic|token)\s+|private-token\s*:\s*|x-api-key\s*:\s*|bearer\s+|basic\s+)([A-Za-z0-9._~+/=-]{6,})`)
	// Tokens of other services that hiddentoken doesn't know. Ours and GitHub's are its list.
	reSetupOtherTokens = regexp.MustCompile(`\b(?:glpat-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{12,}|xox[baprs]-[A-Za-z0-9-]{8,})\b`)
	// M10: scrub single-quoted, double-quoted, and unquoted secret env assignments.
	reSetupEnvSecretDQ = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|PASS|API_KEY|PRIVATE_KEY|ACCESS_KEY|AUTH)[A-Z0-9_]*\s*=\s*)"[^"]*"`)
	reSetupEnvSecretSQ = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|PASS|API_KEY|PRIVATE_KEY|ACCESS_KEY|AUTH)[A-Z0-9_]*\s*=\s*)'[^']*'`)
	reSetupEnvSecretUQ = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|PASS|API_KEY|PRIVATE_KEY|ACCESS_KEY|AUTH)[A-Z0-9_]*\s*=\s*)([^\s'"` + "`" + `;,]+)`)
	// M10: scrub CLI flag values carrying credentials/headers (`--token ...`, `--password=...`, `-H '...'`, `-u user:pass`).
	reSetupFlagSecret = regexp.MustCompile(`(?i)(--(?:token|password|passwd|secret|api-key|apikey|access-token|auth|key)(?:=|\s+)|(?:\s|^)(?:-H|--header|-u|--user)(?:=|\s+))(?:"[^"]*"|'[^']*'|\S+)`)
	reSetupHomePath   = regexp.MustCompile(`/(?:Users|home)/[^/\s:'"]+`)
)

// sanitizeSetupDetail scrubs credentials, bearer/token strings, quoted/unquoted secret env
// assignments, sensitive CLI flag arguments, and local home paths from any setup/sync/refresh
// detail or error before emitting live events or persisting on a turn (M10). Also collapses
// newlines/control characters and caps display length.
func sanitizeSetupDetail(raw string, secrets ...string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, sec := range secrets {
		sec = strings.TrimSpace(sec)
		if len(sec) >= 4 {
			s = strings.ReplaceAll(s, sec, "[REDACTED]")
		}
	}
	s = reSetupURLCreds.ReplaceAllString(s, "${1}[REDACTED]@")
	s = reSetupAuthHeader.ReplaceAllString(s, "${1}[REDACTED]")
	s = reSetupEnvSecretDQ.ReplaceAllString(s, `${1}"[REDACTED]"`)
	s = reSetupEnvSecretSQ.ReplaceAllString(s, `${1}'[REDACTED]'`)
	s = reSetupEnvSecretUQ.ReplaceAllString(s, `${1}[REDACTED]`)
	s = reSetupFlagSecret.ReplaceAllString(s, `${1}[REDACTED]`)
	s = hiddentoken.Hide(reSetupOtherTokens.ReplaceAllString(s, "[REDACTED]")) // after the values above, whose marks it would cut
	s = reSetupHomePath.ReplaceAllString(s, "~")

	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == ' ' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	out := strings.TrimSpace(b.String())
	runes := []rune(out)
	if len(runes) > maxSetupDetailRunes {
		return strings.TrimSpace(string(runes[:maxSetupDetailRunes-1])) + "…"
	}
	return out
}

// sanitizeSetupCommand strips sensitive inline assignments/tokens before displaying a setup
// command snippet in the Setup environment block (M10).
func sanitizeSetupCommand(script string, secrets ...string) string {
	return sanitizeSetupDetail(scriptHead(script), secrets...)
}

// safeSyncStepError reduces a raw folder/git cloudsync transport error to a bounded, safe
// user-facing line without forwarding raw stderr, filesystem paths, or internal stack errors (M10).
func safeSyncStepError(op string, err error) string {
	if err == nil {
		return op
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return op + " (timed out)"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "offline") || strings.Contains(low, "not connected") || strings.Contains(low, "disconnected"):
		return op + " (device or sandbox disconnected)"
	case strings.Contains(low, "update ton618-daemon") || strings.Contains(low, "does not support cloud folder sync"):
		return "Sandbox daemon needs an update for cloud folder sync"
	case strings.Contains(low, "timed out") || strings.Contains(low, "deadline exceeded"):
		return op + " (timed out)"
	case strings.Contains(low, "no space") || strings.Contains(low, "disk full"):
		return op + " (out of disk space)"
	case strings.Contains(low, "permission denied"):
		return op + " (permission denied)"
	case strings.Contains(low, "corrupt") || strings.Contains(low, "checksum") || strings.Contains(low, "sha256"):
		return op + " (transfer verification failed)"
	default:
		return op
	}
}

func envVarSecretValues(vars map[string]string) []string {
	if len(vars) == 0 {
		return nil
	}
	out := make([]string, 0, len(vars))
	for _, v := range vars {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

// cloneCheckoutStatusSnapshot deep-copies a ThreadCheckoutStatus (including Sandbox, Percent, and
// Steps) before releasing checkoutReporter.mu so concurrent publishers never race on shared pointers.
func cloneCheckoutStatusSnapshot(src protocol.ThreadCheckoutStatus) protocol.ThreadCheckoutStatus {
	snap := src
	if src.Sandbox != nil {
		sb := *src.Sandbox
		snap.Sandbox = &sb
	}
	if src.Place != nil {
		p := *src.Place
		snap.Place = &p
	}
	if src.Percent != nil {
		v := *src.Percent
		snap.Percent = &v
	}
	snap.Steps = cloneCheckoutSteps(src.Steps)
	return snap
}
