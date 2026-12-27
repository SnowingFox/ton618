package harness

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// Tokens are hidden before a text is cut: half a token would have no format any more.

func truncateString(s string, maxLen int) string {
	s = hiddentoken.Hide(s)
	if len(s) <= maxLen {
		return s
	}
	return strings.TrimSpace(textcut.Start(s, maxLen)) + "..."
}

func truncateRunesWordBoundary(s string, maxChars int) string {
	s = hiddentoken.Hide(s)
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	if maxChars <= 3 {
		return string(runes[:maxChars])
	}
	cut := maxChars - 3
	// Back up to last whitespace within the trailing 25% window to avoid slicing words in half.
	minCut := cut - cut/4
	best := cut
	for i := cut; i >= minCut && i > 0; i-- {
		if runes[i] == ' ' || runes[i] == '\t' {
			best = i
			break
		}
	}
	return strings.TrimRight(string(runes[:best]), " ,;:-") + "..."
}
