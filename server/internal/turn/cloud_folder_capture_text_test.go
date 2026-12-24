package turn

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

func TestNotCopiedText(t *testing.T) {
	for want, s := range map[string]cloudsync.Summary{
		"":                               {Files: 3},
		"big.bin":                        {Skipped: []string{"big.bin"}},
		"big.bin, .env":                  {Skipped: []string{"big.bin"}, LeftOut: []string{".env"}, LeftOutCount: 1, Secrets: 1},
		"a.log, b.log, c.log and 9 more": {LeftOut: []string{"a.log", "b.log", "c.log", "d.log"}, LeftOutCount: 12},
		"2 secret files":                 {Secrets: 2}, // an older agent only counts them
	} {
		if got := notCopiedText(s); got != want {
			t.Errorf("%+v: %q, want %q", s, got, want)
		}
	}
}
