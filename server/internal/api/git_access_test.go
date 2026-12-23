package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
)

const (
	gitHubPrivate = "https://github.com/acme/api.git"
	gitHubPublic  = "https://github.com/open/tool.git"
	gitLabPrivate = "https://gitlab.example.com/team/app.git"
	gitLabPublic  = "https://gitlab.example.com/team/open.git"
)

// The same repository gives a different answer to each member, and the credential is always
// their own.
func TestGitAccessIsEachPersonsOwn(t *testing.T) {
	f := newGitPeople(t)
	former := "former-" + f.ws
	for _, c := range []struct {
		name, person, repo string
		write, shared      bool
		want               gitAccessState
	}{
		{"ada reads", f.ada, gitHubPrivate, false, true, gitAccessOK},
		{"ada pushes", f.ada, gitHubPrivate, true, true, gitAccessOK},
		{"bob reads", f.bob, gitHubPrivate, false, true, gitAccessOK},
		{"eve has no access", f.eve, gitHubPrivate, false, true, gitAccessAppMissing},
		{"dan isn't connected", f.dan, gitHubPrivate, false, true, gitAccessNotConnected},
		{"someone who left", former, gitHubPrivate, false, true, gitAccessPersonLeft},
		{"nobody", "", gitHubPrivate, false, true, gitAccessNotConnected},
		{"dan, public", f.dan, gitHubPublic, false, true, gitAccessPublic},
		{"nobody, public", "", gitHubPublic, false, true, gitAccessPublic},
		{"ssh address", f.ada, "git@github.com:acme/api.git", false, true, gitAccessOK},
		{"GitLab, ada on her computer", f.ada, gitLabPrivate, true, false, gitAccessOK},
		{"GitLab, ada on a shared one", f.ada, gitLabPrivate, true, true, gitAccessNotForShared},
		{"GitLab, dan has no token", f.dan, gitLabPrivate, false, false, gitAccessNotConnected},
		{"GitLab, dan, public", f.dan, gitLabPublic, false, true, gitAccessPublic},
	} {
		got, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: c.person, RepoURL: c.repo, Write: c.write, Shared: c.shared})
		if err != nil || got.State != c.want || (got.Token != "") != (c.want == gitAccessOK) {
			t.Errorf("%s: state %s, token %v, error %v; want %s", c.name, got.State, got.Token != "", err, c.want)
		}
	}
	f.noAppToken()

	ada, _ := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.ada, RepoURL: gitHubPrivate, Write: true, Shared: true})
	bob, _ := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.bob, RepoURL: gitHubPrivate, Write: true, Shared: true})
	if f.gh.Owner(ada.Token) != "ada-gh" || f.gh.Owner(bob.Token) != "bob-gh" {
		t.Errorf("tokens belong to %q and %q", f.gh.Owner(ada.Token), f.gh.Owner(bob.Token))
	}
	if st := f.gh.Allowed(bob.Token, "acme/api", githubstub.Write, "contents"); st != http.StatusForbidden {
		t.Errorf("bob may only read, a push answers %d", st)
	}
}

// Every refusal names who has to act and what to do, and none says a private repository exists.
func TestGitAccessHelpNamesThePersonAndTheFix(t *testing.T) {
	f := newGitPeople(t)
	for _, c := range []struct {
		person, repo string
		contains     []string
	}{
		{f.dan, gitHubPrivate, []string{"Dan has to connect GitHub", "acme/api", "Settings → Account → Integrations"}},
		{f.eve, gitHubPrivate, []string{"Eve's GitHub account (@eve-gh)", "isn't installed on acme, or that account has no access"}},
		{f.dan, gitLabPrivate, []string{"Dan has to connect gitlab.example.com", "team/app"}},
		{f.ada, gitLabPrivate, []string{"Ada's gitlab.example.com token", "Allow it for the cloud"}},
	} {
		a, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: c.person, RepoURL: c.repo, Shared: true})
		if err != nil {
			t.Fatal(err)
		}
		msg, fix := f.srv.gitAccessHelp(f.ctx, a)
		for _, want := range c.contains {
			if !strings.Contains(msg, want) {
				t.Errorf("%q does not say %q", msg, want)
			}
		}
		if fix == "" {
			t.Errorf("%q offers no fix", msg)
		}
	}
	real, _ := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.eve, RepoURL: gitHubPrivate})
	made, _ := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.eve, RepoURL: "https://github.com/acme/xyz.git"})
	a, _ := f.srv.gitAccessHelp(f.ctx, real)
	b, _ := f.srv.gitAccessHelp(f.ctx, made)
	if strings.ReplaceAll(a, "acme/api", "R") != strings.ReplaceAll(b, "acme/xyz", "R") {
		t.Errorf("eve can tell the private repository exists:\n%s\n%s", a, b)
	}
}

// The person themself reads "you". Their agent, and anybody else, reads the name.
func TestGitAccessAnswerSaysYouToThePersonThemself(t *testing.T) {
	f := newGitPeople(t)
	ask := func(bearer, person, repo string) string {
		t.Helper()
		a, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: person, RepoURL: repo, Shared: true})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/", nil)
		p, err := f.authSvc.ResolveToken(f.ctx, bearer)
		if err != nil {
			t.Fatal(err)
		}
		msg, _ := f.srv.gitAccessAnswer(r.WithContext(auth.WithPrincipal(f.ctx, p)), a)
		return msg
	}
	for _, c := range []struct{ person, name, repo, want string }{
		{f.dan, "Dan", gitHubPrivate, "Connect GitHub to use acme/api: Settings → Account → Integrations → GitHub"},
		{f.dan, "Dan", gitLabPrivate, "Connect gitlab.example.com to use team/app: Settings → Account → Integrations → GitLab"},
		{f.eve, "Eve", gitHubPrivate, "You can't use acme/api: the ton618 GitHub App isn't installed on acme, or your GitHub account (@eve-gh) has no access to it"},
		{f.ada, "Ada", gitLabPrivate, "Your gitlab.example.com token may only be used on your own computer. Allow it for the cloud and shared computers in Settings → Account → Integrations → GitLab"},
	} {
		if got := ask(f.session(c.person), c.person, c.repo); got != c.want {
			t.Errorf("%s reads %q, want %q", c.name, got, c.want)
		}
		if got := ask(f.session(f.bob), c.person, c.repo); !strings.Contains(got, c.name) {
			t.Errorf("Bob reads %q, which doesn't name %s", got, c.name)
		}
		if got := ask(f.liveTurn("", c.person, c.person, nil).token, c.person, c.repo); !strings.Contains(got, c.name) {
			t.Errorf("%s's agent reads %q", c.name, got)
		}
	}
	// Every state has a wording for the person that isn't about somebody else.
	for _, state := range []gitAccessState{gitAccessNotConnected, gitAccessReconnect, gitAccessAppMissing, gitAccessAppRequested, gitAccessPersonLeft,
		gitAccessAppSuspended, gitAccessNotIncluded, gitAccessNone, gitAccessReadOnly, gitAccessNotForShared, gitAccessNotConfigured, gitAccessPublic} {
		for _, repo := range []string{gitHubPrivate, "https://gitlab.com/team/app.git"} {
			a := gitAccess{State: state, PersonID: "x"}
			a.Ref, _ = githost.ParseURL(repo)
			msg, fix := gitAccessLine(a, "You", "your GitHub account", true)
			if msg == "" || fix == "" || strings.Contains(msg, "You's") || strings.Contains(msg, "You has") || strings.Contains(msg, "their") || strings.Contains(msg, "them") {
				t.Errorf("%s: %q, fix %q", state, msg, fix)
			}
		}
	}
}
