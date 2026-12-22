package harness

import (
	"regexp"
	"strings"
	"unicode"
)

// slashCommandRe is a command word as the composer reads it (SLASH_WORD_RE in composer-logic.ts),
// starting with a letter. "//", "/*", "/ " and a path like "/usr/bin" are ordinary text.
var slashCommandRe = regexp.MustCompile(`^\s*/[A-Za-z][A-Za-z0-9_.:-]*(?:\s|$)`)

// IsSlashCommand reports whether a message is a command for the harness, like "/compact".
func IsSlashCommand(text string) bool { return slashCommandRe.MatchString(text) }

// MessageText is a message as the agent gets it: without the blank lines and spaces around it, but
// with the indentation of its first line, which a pasted snippet needs (TON-220). A slash command
// is trimmed completely and a message of only whitespace is empty.
func MessageText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || IsSlashCommand(trimmed) {
		return trimmed
	}
	before := text[:len(text)-len(strings.TrimLeftFunc(text, unicode.IsSpace))]
	return before[strings.LastIndexAny(before, "\r\n")+1:] + trimmed
}
