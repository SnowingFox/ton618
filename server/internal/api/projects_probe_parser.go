package api

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

const maxProbeBranchBytes = 255

// parseGitSmartHTTPProbe strictly validates a 200 OK `/info/refs?service=git-upload-pack` body.
//
// Security and correctness rules (H1, M11):
//   - Rejects HTML / XML sign-in portals BEFORE inspecting any Git markers.
//   - Requires complete, valid Git Smart HTTP pkt-line framing (service announcement + `0000`
//     flush + reference section terminated by a final `0000` flush with ZERO trailing garbage for
//     non-truncated reads), or strict dumb-HTTP `<hex>\trefs/...` lines.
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

// parseSmartPktLines validates Git Smart HTTP pkt-line framing from offset 0 (M11):
//
//	<4-hex># service=git-upload-pack\n
//	0000
//	[<4-hex><sha> <ref>[\x00<caps>]\n ...]
//	0000
//
// Ordinary (non-truncated) responses MUST include the reference section's terminating `0000`
// flush packet and MUST NOT contain trailing bytes after it. Deliberately size-capped
// (`truncated == true`) responses require at least one valid ref packet and clean framing up to
// the 256 KiB boundary.
type pktReadStatus int

const (
	pktOK pktReadStatus = iota
	pktIncomplete
	pktMalformed
)

const maxGitPktLineLen = 65520

func parseSmartPktLines(body []byte, truncated bool) (bool, string) {
	pos := 0
	pkt, next, isFlush, st := readPktLine(body, pos)
	if st != pktOK || isFlush {
		return false, ""
	}
	if strings.TrimRight(string(pkt), "\r\n") != "# service=git-upload-pack" {
		return false, ""
	}
	pos = next

	// A flush packet (`0000`) MUST immediately follow the service announcement.
	_, next, isFlush, st = readPktLine(body, pos)
	if st != pktOK || !isFlush {
		return false, ""
	}
	pos = next

	// A service announcement followed by only ONE flush (no ref section / no second flush) is incomplete.
	if pos >= len(body) {
		return false, ""
	}

	var headBranch string
	sawAnyRef := false
	sawTerminalFlush := false
	for pos < len(body) {
		pkt, next, isFlush, st = readPktLine(body, pos)
		if st == pktMalformed {
			// M11: a structurally invalid packet header is ALWAYS rejected, even on a capped response.
			return false, ""
		}
		if st == pktIncomplete {
			// Valid packet header or hex prefix cut cleanly at the 256 KiB read cap.
			return truncated && sawAnyRef, headBranch
		}
		pos = next
		if isFlush {
			sawTerminalFlush = true
			break
		}
		if !isValidGitRefPacket(pkt) {
			return false, ""
		}
		sawAnyRef = true
		if headBranch == "" {
			if b := extractHeadSymrefFromPacket(pkt); b != "" {
				headBranch = b
			}
		}
	}

	if sawTerminalFlush {
		// Reject trailing garbage after the final flush packet (M11).
		if pos != len(body) {
			return false, ""
		}
		return true, headBranch
	}
	// No terminal flush seen: valid ONLY if deliberately truncated after parsing >= 1 ref packet.
	return truncated && sawAnyRef, headBranch
}

func isASCIIHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func readPktLine(body []byte, pos int) (payload []byte, next int, isFlush bool, st pktReadStatus) {
	if pos+4 > len(body) {
		// Only a valid partial hex length prefix at EOF qualifies as incomplete; non-hex is malformed.
		for i := pos; i < len(body); i++ {
			if !isASCIIHex(body[i]) {
				return nil, pos, false, pktMalformed
			}
		}
		return nil, pos, false, pktIncomplete
	}
	for i := pos; i < pos+4; i++ {
		if !isASCIIHex(body[i]) {
			return nil, pos, false, pktMalformed
		}
	}
	n, err := strconv.ParseInt(string(body[pos:pos+4]), 16, 32)
	if err != nil || n < 0 || n > maxGitPktLineLen {
		return nil, pos, false, pktMalformed
	}
	if n == 0 {
		return nil, pos + 4, true, pktOK
	}
	if n < 4 {
		return nil, pos, false, pktMalformed
	}
	if pos+int(n) > len(body) {
		// Valid packet length 4..65520 whose payload extends past the read boundary.
		return nil, pos, false, pktIncomplete
	}
	return body[pos+4 : pos+int(n)], pos + int(n), false, pktOK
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

// sanitizeProbeDefaultBranch delegates to githost.SanitizeBranchRef so probe, GitLab RepoInfo,
// and project creation enforce the exact same branch syntax and credential-reflection policy (H1).
func sanitizeProbeDefaultBranch(branch, credUser, credSecret string) string {
	return githost.SanitizeBranchRef(branch, credUser, credSecret)
}
