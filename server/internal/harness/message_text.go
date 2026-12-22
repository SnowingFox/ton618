package harness

import (
	"strings"
	"unicode"
)

// MessageText is a message as the agent gets it: without the blank lines and spaces around it, but
// with the indentation of its first line, which a pasted snippet needs (TON-220). A slash command
// is trimmed completely and a message of only whitespace is empty, so checks for either can be made
// on the result.
func MessageText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return trimmed
	}
	before := text[:len(text)-len(strings.TrimLeftFunc(text, unicode.IsSpace))]
	return before[strings.LastIndexAny(before, "\r\n")+1:] + trimmed
}
