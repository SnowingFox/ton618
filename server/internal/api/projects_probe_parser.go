package api

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/target"
)

const maxProbeBranchBytes = 255

// parseGitSmartHTTPProbe strictly validates a 200 OK `/info/refs?service=git-upload-pack` body.
//
// Security and correctness rules (H1, M11):
//   - Rejects HTML / XML sign-in portals BEFORE inspecting any Git markers.
//   - Requires valid Git Smart HTTP pkt-line framing (4-hex lengths starting with
//     `# service=git-upload-pack` + `0000` flush) or strict dumb-HTTP `<hex>\trefs/...` lines.
//   - Extracts `symref=HEAD:refs/heads/<branch>` ONLY from the HEAD ref line's NUL-delimited
//     capability section, never guessing `main` or `master` when HEAD is absent.
func parseGitSmartHTTPProbe(contentType string, body []byte, truncated bool) (ok bool, defaultBranch string) {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return false, ""
	}
	// Reject HTML / XML pages FIRST regardless of Content-Type or embedded text.
	if looksLikeHTMLOrXML(ct, trimmed) {
		return false, ""
	}

	if smartOK, branch := parseSmartPktLines(body, truncated); smartOK {
		return true, branch
	}
	if looksLikeDumbGitRefs(trimmed) {
		// Dumb HTTP does not advertise HEAD symref reliably; leave defaultBranch empty.
		return true, ""
	}
	return false, ""
}

func looksLikeHTMLOrXML(ct string, trimmed []byte) bool {
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return true
	}
	prefix := trimmed
	if len(prefix) > 64 {
		prefix = prefix[:64]
	}
	low := strings.ToLower(string(prefix))
	return strings.HasPrefix(low, "<!doctype html") ||
		strings.HasPrefix(low, "<html") ||
		strings.HasPrefix(low, "<head") ||
		strings.HasPrefix(low, "<body") ||
		strings.HasPrefix(low, "<?xml")
}

// parseSmartPktLines validates Git Smart HTTP pkt-line framing from offset 0:
//
//	<4-hex># service=git-upload-pack\n
//	0000
//	[<4-hex><sha> <ref>[\x00<caps>]\n ...]
//	0000
func parseSmartPktLines(body []byte, truncated bool) (bool, string) {
	pos := 0
	pkt, next, isFlush, ok := readPktLine(body, pos)
	if !ok || isFlush {
		return false, ""
	}
	if strings.TrimRight(string(pkt), "\r\n") != "# service=git-upload-pack" {
		return false, ""
	}
	pos = next

	// A flush packet (`0000`) MUST follow the service announcement.
	_, next, isFlush, ok = readPktLine(body, pos)
	if !ok || !isFlush {
		return false, ""
	}
	pos = next

	// Empty repo may end immediately after the first flush, or follow with a second `0000`.
	if pos >= len(body) {
		return true, ""
	}

	var headBranch string
	sawAnyRefOrFlush := false
	for pos < len(body) {
		// If we deliberately truncated at the 256 KiB cap, stop cleanly once fewer than 4 bytes
		// remain or a final packet was cut mid-frame after we already parsed valid ref packets.
		if truncated && sawAnyRefOrFlush && pos+4 > len(body) {
			return true, headBranch
		}
		pkt, next, isFlush, ok = readPktLine(body, pos)
		if !ok {
			if truncated && sawAnyRefOrFlush {
				return true, headBranch
			}
			return false, ""
		}
		pos = next
		if isFlush {
			sawAnyRefOrFlush = true
			break
		}
		if !isValidGitRefPacket(pkt) {
			return false, ""
		}
		sawAnyRefOrFlush = true
		if headBranch == "" {
			if b := extractHeadSymrefFromPacket(pkt); b != "" {
				headBranch = b
			}
		}
	}
	return sawAnyRefOrFlush, headBranch
}

func readPktLine(body []byte, pos int) (payload []byte, next int, isFlush bool, ok bool) {
	if pos+4 > len(body) {
		return nil, pos, false, false
	}
	hexLen := string(body[pos : pos+4])
	n, err := strconv.ParseInt(hexLen, 16, 32)
	if err != nil || n < 0 {
		return nil, pos, false, false
	}
	if n == 0 {
		return nil, pos + 4, true, true
	}
	if n < 4 || pos+int(n) > len(body) {
		return nil, pos, false, false
	}
	return body[pos+4 : pos+int(n)], pos + int(n), false, true
}

func isHexHash(b []byte) bool {
	if len(b) != 40 && len(b) != 64 {
		return false
	}
	for _, c := range b {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isValidGitRefPacket(pkt []byte) bool {
	line := bytes.TrimRight(pkt, "\r\n")
	sp := bytes.IndexByte(line, ' ')
	if sp < 0 || !isHexHash(line[:sp]) {
		return false
	}
	rest := line[sp+1:]
	if len(rest) == 0 {
		return false
	}
	refPart := rest
	if nul := bytes.IndexByte(rest, 0); nul >= 0 {
		refPart = rest[:nul]
	}
	ref := string(refPart)
	return ref == "HEAD" || ref == "capabilities^{}" || strings.HasPrefix(ref, "refs/")
}

// extractHeadSymrefFromPacket parses `symref=HEAD:refs/heads/<branch>` strictly from the
// NUL-delimited capability section of a `HEAD` (or `capabilities^{}`) advertisement packet.
func extractHeadSymrefFromPacket(pkt []byte) string {
	line := bytes.TrimRight(pkt, "\r\n")
	sp := bytes.IndexByte(line, ' ')
	if sp < 0 || !isHexHash(line[:sp]) {
		return ""
	}
	rest := line[sp+1:]
	nul := bytes.IndexByte(rest, 0)
	if nul < 0 {
		return ""
	}
	refName := string(rest[:nul])
	if refName != "HEAD" && refName != "capabilities^{}" {
		return ""
	}
	caps := string(rest[nul+1:])
	const prefix = "symref=HEAD:refs/heads/"
	for _, token := range strings.Fields(caps) {
		if strings.HasPrefix(token, prefix) {
			candidate := strings.TrimPrefix(token, prefix)
			if len(candidate) > 0 && len(candidate) <= maxProbeBranchBytes {
				return candidate
			}
			return ""
		}
	}
	return ""
}

func looksLikeDumbGitRefs(trimmed []byte) bool {
	firstLine := trimmed
	if idx := bytes.IndexByte(trimmed, '\n'); idx >= 0 {
		firstLine = trimmed[:idx]
	}
	firstLine = bytes.TrimRight(firstLine, "\r")
	tab := bytes.IndexByte(firstLine, '\t')
	if tab < 0 || !isHexHash(firstLine[:tab]) {
		return false
	}
	ref := string(firstLine[tab+1:])
	return ref == "HEAD" || strings.HasPrefix(ref, "refs/")
}

// sanitizeProbeDefaultBranch enforces branch syntax, length bounds, and H1 secret-reflection
// prevention: any branch containing the caller's saved credential (or its Basic/URL encodings)
// is withheld so a reflecting Git host can never disclose write-only tokens into shared project
// metadata.
func sanitizeProbeDefaultBranch(branch, credUser, credSecret string) string {
	b := strings.TrimSpace(branch)
	if b == "" || len(b) > maxProbeBranchBytes {
		return ""
	}
	if err := target.ValidateBranchName(b); err != nil {
		return ""
	}
	if branchContainsCredential(b, credUser, credSecret) {
		return ""
	}
	return b
}

func branchContainsCredential(branch, credUser, credSecret string) bool {
	secret := strings.TrimSpace(credSecret)
	if secret == "" {
		return false
	}
	lowBranch := strings.ToLower(branch)
	needles := []string{
		secret,
		url.QueryEscape(secret),
		url.PathEscape(secret),
		base64.StdEncoding.EncodeToString([]byte(secret)),
		base64.RawStdEncoding.EncodeToString([]byte(secret)),
		base64.URLEncoding.EncodeToString([]byte(secret)),
		base64.RawURLEncoding.EncodeToString([]byte(secret)),
	}
	if credUser != "" {
		pair := credUser + ":" + secret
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
		if strings.Contains(branch, n) || strings.Contains(lowBranch, strings.ToLower(n)) {
			return true
		}
	}
	// Also block a reflecting host echoing a substantial contiguous slice (>= 8 chars) of the secret.
	if len(branch) >= 8 && strings.Contains(secret, branch) {
		return true
	}
	return false
}
