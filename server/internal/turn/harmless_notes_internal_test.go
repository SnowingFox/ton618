package turn

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Only the same person with at least the same sign-in, or a text of the server that is on the list, is harmless. Whatever
// is new is not (TON-541).
func TestWhatIsHarmless(t *testing.T) {
	hers := func(via protocol.SignIn) protocol.Cause { return protocol.Cause{By: "alice", Via: via} }
	own := protocol.Cause{By: "alice", Via: protocol.SignInCLI, Directly: true}
	for name, tc := range map[string]struct {
		note db.NoteFacts
		want bool
	}{
		"hers, the same sign-in":        {db.NoteFacts{Cause: hers(protocol.SignInCLI), NoOthers: true}, true},
		"hers, a better sign-in":        {db.NoteFacts{Cause: hers(protocol.SignInWeb), NoOthers: true}, true},
		"hers, a weaker sign-in":        {db.NoteFacts{Cause: hers(protocol.SignInAPIKey), NoOthers: true}, false},
		"hers, the sign-in not known":   {db.NoteFacts{Cause: hers(protocol.SignInUnknown), NoOthers: true}, false},
		"hers, with somebody's name":    {db.NoteFacts{Cause: hers(protocol.SignInWeb)}, false},
		"hers, a sign-in that is new":   {db.NoteFacts{Cause: hers("telepathy"), NoOthers: true}, false},
		"hers, but it waits for her":    {db.NoteFacts{Cause: hers(protocol.SignInWeb), NoOthers: true, ForOwner: true}, false},
		"Bob's":                         {db.NoteFacts{Cause: protocol.Cause{By: "bob", Via: protocol.SignInWeb}, NoOthers: true}, false},
		"nobody's":                      {db.NoteFacts{NoOthers: true}, false},
		"the budget":                    {db.NoteFacts{ServerText: protocol.ServerTextBudget}, true},
		"the budget, spent by Bob":      {db.NoteFacts{ServerText: protocol.ServerTextBudget, Cause: protocol.Cause{By: "bob"}, ForOwner: true}, true},
		"a text that nobody has listed": {db.NoteFacts{ServerText: "something_new"}, false},
	} {
		if got := harmless(tc.note, own); got != tc.want {
			t.Errorf("%s: harmless %v, want %v", name, got, tc.want)
		}
	}
	if harmless(db.NoteFacts{NoOthers: true}, protocol.Cause{}) {
		t.Error("nobody's note is harmless for a turn of nobody")
	}
	if len(harmlessTexts) != 1 {
		t.Errorf("%d texts are on the list: is there really no word of a person, an agent or another site in the new one?", len(harmlessTexts))
	}
}
