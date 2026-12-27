package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The account an agent is told it pushes with is the person's on that repository's host. A GitHub
// login is never named as an account on another host.
func TestAccountIsTheOneOfTheRepositorysHost(t *testing.T) {
	f := newGitPeople(t)
	shared, err := f.store.GetTarget(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	gitHub, gitLab := f.project("https://github.com/acme/api.git"), f.project("https://gitlab.example.com/team/app.git")
	check := func(name, person, project, account, email string, connected bool) {
		t.Helper()
		id := f.srv.pushIdentityFor(f.ctx, turn.PushIdentityInput{Thread: protocol.Thread{WorkspaceID: f.ws, ProjectID: project}, Target: shared, PersonID: person})
		if id.Account != account || id.Connected != connected || id.AuthorEmail != email {
			t.Errorf("%s: account %q connected %v author %q, want %q %v %q", name, id.Account, id.Connected, id.AuthorEmail, account, connected, email)
		}
	}
	const bobMail = "202+bob-gh@users.noreply.github.com"
	check("GitHub", f.bob, gitHub, "@bob-gh on github.com", bobMail, true)
	check("GitHub, not connected", f.dan, gitHub, "", "noreply@ton618.dev", false)
	check("another host", f.bob, gitLab, "", bobMail, false)
}
