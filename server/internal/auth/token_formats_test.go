package auth

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

func TestTokensOfEveryKindHaveAFormat(t *testing.T) {
	for _, prefix := range []string{APIKeyPrefix, NodeTokenPrefix, TurnTokenPrefix, SessionPrefix, LocalSecretPrefix} {
		for range 200 {
			token, err := NewSecret(prefix)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{token, token[:len(token)-1], token[:len(prefix)+hiddentoken.CutOff]} { // whole or cut off
				if got := hiddentoken.Hide("TOKEN=" + s + "\n"); got != "TOKEN="+hiddentoken.Shown+"\n" {
					t.Fatalf("%s: %q", prefix, got)
				}
			}
		}
		for _, s := range []string{prefix, prefix + "ab12cd", "`" + prefix + "...`", "keys start with " + prefix + " and go on"} {
			if got := hiddentoken.Hide(s); got != s {
				t.Errorf("%q became %q", s, got)
			}
		}
	}
	byHand := LocalSecretPrefix + strings.Repeat("a-b_", 8)
	if got := hiddentoken.Hide(byHand); got != hiddentoken.Shown {
		t.Errorf("a local secret written by hand: %q", got)
	}
}
