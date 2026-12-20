package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// LegacyLine is one fact parsed from a captain's pre-existing MEMORY.md file.
type LegacyLine struct {
	Text        string
	Kind        protocol.CaptainMemoryKind
	Pinned      bool
	CreatedAt   time.Time
	Fingerprint string
}

var (
	legacyBulletRe = regexp.MustCompile(`^\s*[-*]\s+(.*)$`)
	legacyDateRe   = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(?:\s*[:\x{2013}\x{2014}-]\s*|\s+)(.*)$`)
	legacyFenceRe  = regexp.MustCompile("^\\s*(```|~~~)")
	legacySkipRe   = regexp.MustCompile(`^(?:#{1,6}(?:\s|$)|\||<!--|[\s*_=:-]+$)`)
	legacySpaceRe  = regexp.MustCompile(`\s+`)
	legacyTagRe    = regexp.MustCompile(`^\[(decision|convention|preference|learning|fact)\]\s*(.*)$`)
	legacyPinRe    = regexp.MustCompile(`^\[pinned\]\s*(.*)$`)
)

// Fingerprint returns a stable lowercase normalized hash for deduplicating memory lines.
func Fingerprint(text string) string {
	norm := strings.ToLower(legacySpaceRe.ReplaceAllString(strings.TrimSpace(text), " "))
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:16])
}

// ParseLegacyMemoryMD extracts durable fact bullets from a legacy MEMORY.md file.
// It skips headings, seed intro text, code blocks, duplicate lines, and secret-like lines.
func ParseLegacyMemoryMD(raw string) []LegacyLine {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	inFence := false
	seen := make(map[string]struct{})
	var out []LegacyLine

	for _, line := range lines {
		if legacyFenceRe.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == bothome.MemorySeedIntro || legacySkipRe.MatchString(trimmed) {
			continue
		}
		body := trimmed
		if m := legacyBulletRe.FindStringSubmatch(line); m != nil {
			body = strings.TrimSpace(m[1])
		}
		if body == "" || body == bothome.MemorySeedIntro {
			continue
		}

		var created time.Time
		if m := legacyDateRe.FindStringSubmatch(body); m != nil {
			if parsed, err := time.Parse("2006-01-02", m[1]); err == nil {
				created = parsed.UTC()
			}
			body = strings.TrimSpace(m[2])
		}

		pinned := false
		kind := protocol.MemoryKindFact
		for step := 0; step < 2; step++ {
			if m := legacyPinRe.FindStringSubmatch(body); m != nil {
				pinned = true
				body = strings.TrimSpace(m[1])
				continue
			}
			if m := legacyTagRe.FindStringSubmatch(body); m != nil {
				kind = protocol.CaptainMemoryKind(m[1])
				body = strings.TrimSpace(m[2])
				continue
			}
			break
		}

		body = legacySpaceRe.ReplaceAllString(strings.TrimSpace(body), " ")
		if body == "" {
			continue
		}
		if len([]rune(body)) > MaxTextChars {
			body = string([]rune(body)[:MaxTextChars])
		}
		if _, secret := DetectSecret(body); secret {
			continue
		}
		fp := Fingerprint(body)
		if fp == "" {
			continue
		}
		if _, dup := seen[fp]; dup {
			continue
		}
		seen[fp] = struct{}{}
		out = append(out, LegacyLine{
			Text:        body,
			Kind:        kind,
			Pinned:      pinned,
			CreatedAt:   created,
			Fingerprint: fp,
		})
	}
	return out
}

// RenderMirrorMarkdown serializes active DB memory entries into a MEMORY.md mirror so existing
// file-based tools and readers continue working cleanly alongside the DB source of truth.
func RenderMirrorMarkdown(entries []protocol.CaptainMemory) string {
	var sb strings.Builder
	sb.WriteString("# Memory\n\n")
	sb.WriteString(bothome.MemorySeedIntro + "\n")

	var active []protocol.CaptainMemory
	for _, e := range entries {
		if !e.Archived {
			active = append(active, e)
		}
	}
	if len(active) == 0 {
		return sb.String()
	}
	sb.WriteString("\n")
	for _, e := range active {
		date := shortDate(e.UpdatedAt, e.CreatedAt)
		sb.WriteString("- ")
		if date != "" {
			sb.WriteString(date + " ")
		}
		if e.Pinned {
			sb.WriteString("[pinned] ")
		}
		if e.Kind != "" && e.Kind != protocol.MemoryKindFact {
			sb.WriteString("[" + string(e.Kind) + "] ")
		}
		sb.WriteString(strings.TrimSpace(e.Text))
		sb.WriteString("\n")
	}
	return sb.String()
}

func shortDate(updatedAt, createdAt string) string {
	for _, raw := range []string{createdAt, updatedAt} {
		raw = strings.TrimSpace(raw)
		if len(raw) >= 10 {
			if _, err := time.Parse("2006-01-02", raw[:10]); err == nil {
				return raw[:10]
			}
		}
	}
	return ""
}
