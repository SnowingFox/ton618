package connectors

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// FormatInboundMessage builds the text a bot receives for one external message: the contract
// header line `[via <kind> · conversation <id> · from <sender> · <where>]`, then the message.
// Bots answer with `galaxia connectors reply <conversationId> "..."`.
func FormatInboundMessage(kind protocol.ConnectorKind, conversationID, sender, where, text string) string {
	header := fmt.Sprintf("[via %s · conversation %s · from %s · %s]",
		kind, conversationID, oneLine(sender, "unknown"), oneLine(where, "unknown"))
	return header + "\n" + strings.TrimSpace(text)
}

// oneLine collapses whitespace so a header field cannot break the header line.
func oneLine(s, fallback string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return fallback
	}
	return s
}

// truncateRunes shortens s to at most n runes, adding an ellipsis when cut.
func truncateRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}

// splitText splits text into chunks of at most maxRunes runes, preferring paragraph, then line,
// then word boundaries.
func splitText(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if maxRunes <= 0 || utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	rest := []rune(text)
	for len(rest) > maxRunes {
		window := string(rest[:maxRunes])
		cut := -1
		for _, sep := range []string{"\n\n", "\n", " "} {
			if i := strings.LastIndex(window, sep); i > 0 && utf8.RuneCountInString(window[:i]) > maxRunes/2 {
				cut = utf8.RuneCountInString(window[:i])
				break
			}
		}
		if cut <= 0 {
			cut = maxRunes
		}
		if chunk := strings.TrimSpace(string(rest[:cut])); chunk != "" {
			chunks = append(chunks, chunk)
		}
		rest = []rune(strings.TrimLeftFunc(string(rest[cut:]), unicode.IsSpace))
	}
	if tail := strings.TrimSpace(string(rest)); tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}

// containsTrigger reports whether body mentions trigger (case-insensitive) as a whole token:
// `@galaxia` matches "hey @galaxia, look" but not "@galaxiabot".
func containsTrigger(body, trigger string) bool {
	trigger = strings.TrimSpace(trigger)
	if trigger == "" {
		return false
	}
	lb, lt := strings.ToLower(body), strings.ToLower(trigger)
	for from := 0; from <= len(lb)-len(lt); {
		i := strings.Index(lb[from:], lt)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(lt)
		if tokenBoundary(lb, start-1, true) && tokenBoundary(lb, end, false) {
			return true
		}
		from = start + 1
	}
	return false
}

func tokenBoundary(s string, idx int, before bool) bool {
	if idx < 0 || idx >= len(s) {
		return true
	}
	var r rune
	if before {
		r, _ = utf8.DecodeLastRuneInString(s[:idx+1])
	} else {
		r, _ = utf8.DecodeRuneInString(s[idx:])
	}
	return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-')
}

// normalizeList trims, drops empties and de-duplicates (case-insensitively), keeping order.
func normalizeList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[strings.ToLower(v)] {
			continue
		}
		seen[strings.ToLower(v)] = true
		out = append(out, v)
	}
	return out
}

func firstLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
