package turn

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

// truncateRunesHead keeps only the beginning of s (for one-line previews).
func truncateRunesHead(s string, max int) string {
	s = hiddentoken.Hide(s) // before the cut: half a token would have no format any more
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return strings.TrimRightFunc(string(runes[:max]), unicode.IsSpace) + "…"
}
