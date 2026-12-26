package harness

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

// A label is cut to a length, also in the middle of a token.
func TestAShortenedLabelHasNoPartOfAToken(t *testing.T) {
	token := "ghs_" + strings.Repeat("A1b2", 9)
	for at := range 130 {
		s := strings.Repeat("x ", at/2) + token + " and more of it " + strings.Repeat("y ", 80)
		for name, label := range map[string]string{
			"truncateString":            truncateString(s, 80),
			"truncateRunesWordBoundary": truncateRunesWordBoundary(s, 80),
			"claudeevents.ToolActivity": claudeevents.ToolActivity("Bash", map[string]any{"command": s}),
		} {
			if strings.Contains(label, "A1b2") {
				t.Fatalf("%s after %d: %q", name, at, label)
			}
		}
	}
	if got := truncateString("run "+token, 80); got != "run "+hiddentoken.ShownGitHub {
		t.Errorf("%q", got)
	}
}
