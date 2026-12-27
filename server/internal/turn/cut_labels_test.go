package turn

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// What a turn stores or shows of a long message ends with a whole character (TON-566).
func TestShortTextsKeepCharactersWhole(t *testing.T) {
	for shift := range 4 {
		for _, char := range []string{"错", "🔥"} {
			long := strings.Repeat("a", shift) + strings.Repeat(char, 300)
			for name, got := range map[string]string{
				"title": deriveThreadTitle(long), "checkout": shortCheckoutReason("fatal: " + long), "details": rawDetail(long),
				"failure": execFailure(&target.ExecResult{ExitCode: 1, Stderr: long}),
			} {
				if !utf8.ValidString(got) || !strings.Contains(got, char) {
					t.Errorf("%s of %s shifted by %d: %q", name, char, shift, got)
				}
			}
		}
	}
	for in, want := range map[string]string{"Émile": "émile", "错误": "错误", "Not found.": "not found"} {
		if got := shortCheckoutReason(in); got != want {
			t.Errorf("reason %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"élan": "Élan", "智谱": "智谱", "acme": "Acme"} {
		if got := cleanGatewayDisplayName("", in); got != want {
			t.Errorf("provider %q = %q, want %q", in, got, want)
		}
	}
}
