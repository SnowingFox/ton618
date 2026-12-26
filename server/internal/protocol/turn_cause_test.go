package protocol

import "testing"

// A cause only gets weaker, and says nothing about a sign-in or a person that isn't confirmed (TON-528).
func TestACauseOnlyGetsWeaker(t *testing.T) {
	order := []SignIn{SignInWeb, SignInCLI, SignInAPIKey, SignInChat, SignInUnknown}
	for i, a := range order {
		for j, b := range order {
			if got, want := a.Weaker(b), order[max(i, j)]; got != want {
				t.Errorf("%q with %q = %q, want %q", a, b, got, want)
			}
		}
	}
	if got := SignInWeb.Weaker(SignInDesktop); got != SignInWeb { // the same strength: the turn stays what it was
		t.Errorf("web with desktop = %q", got)
	}
	if got := SignIn("of a later server").Weaker(SignInWeb); got != SignInUnknown {
		t.Errorf("a value nobody knows = %q", got)
	}
	web := Cause{By: "alice", Via: SignInWeb, Directly: true}
	for name, tc := range map[string]struct{ got, want Cause }{
		"her own, from the CLI":    {web.With(Cause{By: "alice", Via: SignInCLI, Directly: true}), Cause{By: "alice", Via: SignInCLI, Directly: true}},
		"what follows from her":    {web.With(web.Follows()), Cause{By: "alice", Via: SignInWeb}},
		"somebody else's":          {web.With(Cause{By: "bob", Via: SignInWeb, Directly: true}), Cause{By: "alice"}},
		"nobody's":                 {web.With(Cause{}), Cause{By: "alice"}},
		"hers, in a turn nobody's": {Cause{}.With(web), Cause{}},
		"stored without a person":  {Cause{By: " ", Via: SignInWeb, Directly: true}.Checked(), Cause{}},
		"stored, of a later server": {Cause{By: "alice", Via: "of a later server", Directly: true}.Checked(),
			Cause{By: "alice", Directly: true}},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, tc.got, tc.want)
		}
	}
}
