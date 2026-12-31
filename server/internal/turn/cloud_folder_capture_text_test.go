package turn

import (
	"errors"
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

func TestAReasonForAllReadersNamesNoFile(t *testing.T) {
	for why, want := range map[string]string{
		onlyNotCopied + ": .env, key.pem":                onlyNotCopied,
		onlyNotCopied + " (2 secret files)":            onlyNotCopied + " (2 secret files)",
		"the submodule lib/ui has to be committed first": "a submodule has to be committed first",
		"the changes are too large":                      "the changes are too large",
	} {
		if got := withoutNames(why); got != want {
			t.Errorf("%q: %q", why, got)
		}
	}
	if got := withoutNames(cloudsync.Refusal(errors.New("commit submodule lib/ui separately"))); got != "a submodule has to be committed first" {
		t.Errorf("a refusal: %q", got)
	}
}
