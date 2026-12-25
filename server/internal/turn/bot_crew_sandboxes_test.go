package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A captain whose crew run in Cloud knows how many sandboxes run at once, and what to do then (TON-495).
func TestACaptainKnowsHowManySandboxesRunAtOnce(t *testing.T) {
	rules := func(kind protocol.TargetKind, shares bool, most int) string {
		return BuildBotPreamble(BotPreambleInput{Bot: testBot(), Home: "/home/x", APIURL: "http://127.0.0.1:8618", Setup: BotSetup{TargetID: "t", TargetKind: kind}, SharesSandboxes: shares, MostSandboxes: most})
	}
	for name, tc := range map[string]struct {
		got  string
		want string // "" = no word about it
	}{
		"it can share":   {rules(protocol.TargetKindCloud, true, 16), "so share one or wait instead of starting more"},
		"sharing is off": {rules(protocol.TargetKindCloud, false, 16), "so wait instead of starting more"},
		"no limit":       {rules(protocol.TargetKindCloud, true, 0), ""},
		"not in Cloud":   {rules("local", true, 16), ""},
	} {
		if has := strings.Contains(tc.got, "At most 16 Cloud sandboxes of one person run at once"); has != (tc.want != "") || !strings.Contains(tc.got, tc.want) {
			t.Errorf("%s: the limit is there = %v, want %q", name, has, tc.want)
		}
	}
}
