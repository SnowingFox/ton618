package githubapp_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// members: ada pushes to acme/api, bob only reads it, eve is in the same workspace without access.
func (f *personalFixture) members() (ada, bob, eve string) {
	ada, bob, eve = f.connect("ada", 101, 8*time.Hour), f.connect("bob", 102, 8*time.Hour), f.connect("eve", 103, 8*time.Hour)
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write, "bob": githubstub.Read}})
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/web", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
	f.gh.SetRepo(githubstub.Repo{FullName: "ada/notes", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
	f.gh.SetRepo(githubstub.Repo{FullName: "open/tool", Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	return ada, bob, eve
}

// The token handed out is the person's, reaches only the one repository, and never does more than
// the person may.
func TestScopedUserTokenIsThePersonsAndOneRepository(t *testing.T) {
	f := newPersonalFixture(t)
	ada, bob, eve := f.members()
	p := f.server()

	tok, who, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", true)
	if err != nil || who.Login != "ada" || f.gh.Owner(tok.Value) != "ada" {
		t.Fatalf("ada: %+v %v (token of %q)", who, err, f.gh.Owner(tok.Value))
	}
	for _, c := range []struct {
		repo string
		need githubstub.Perm
		perm string
		want int
	}{
		{"acme/api", githubstub.Write, "contents", http.StatusOK},
		{"acme/api", githubstub.Write, "pull_requests", http.StatusOK},
		{"acme/api", githubstub.Write, "workflows", http.StatusForbidden},
		{"acme/api", githubstub.Write, "administration", http.StatusForbidden},
		{"acme/web", githubstub.Read, "contents", http.StatusNotFound}, // ada reaches it, this token doesn't
	} {
		if got := f.gh.Allowed(tok.Value, c.repo, c.need, c.perm); got != c.want {
			t.Errorf("ada's token, %s %s on %s = %d, want %d", c.need, c.perm, c.repo, got, c.want)
		}
	}
	read, _, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", false)
	if err != nil || f.gh.Allowed(read.Value, "acme/api", githubstub.Write, "contents") != http.StatusForbidden {
		t.Errorf("a read token must not push: %v", err)
	}
	// bob may only read: even his write token can't push.
	btok, _, err := p.ScopedUserToken(f.ctx, f.ws, bob, "acme/api", true)
	if err != nil || f.gh.Allowed(btok.Value, "acme/api", githubstub.Write, "contents") != http.StatusForbidden {
		t.Errorf("bob must not push: %v", err)
	}
	if tok, _, err := p.ScopedUserToken(f.ctx, f.ws, eve, "acme/api", false); !errors.Is(err, githubapp.ErrRepoUnreachable) || tok.Value != "" {
		t.Errorf("eve must get no token: %v", err)
	}
	for _, c := range f.gh.Calls() {
		if strings.HasSuffix(c, "/access_tokens") {
			t.Errorf("an App installation token stood in for a person: %s", c)
		}
	}
}

// A turn can outlive the 8 hour token. git asks again for every operation and must get a token
// that works, even if refreshing ends the ones scoped before.
func TestScopedUserTokenSurvivesARefresh(t *testing.T) {
	f := newPersonalFixture(t)
	ada, _, _ := f.members()
	p := f.server()
	first, _, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", true)
	if err != nil {
		t.Fatal(err)
	}
	if again, _, _ := p.ScopedUserToken(f.ctx, f.ws, ada, "ACME/API", true); again.Value != first.Value {
		t.Error("a live token must be reused")
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE user_github_tokens SET expires_at = NOW() + interval '1 minute' WHERE user_id = $1`, ada); err != nil {
		t.Fatal(err)
	}
	second, _, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", true)
	if err != nil {
		t.Fatal(err)
	}
	if st := f.gh.Allowed(second.Value, "acme/api", githubstub.Write, "contents"); st != http.StatusOK {
		t.Errorf("after the refresh GitHub answers %d", st)
	}
}

// Revoking on github.com is noticed on use and shows in every workspace the person is in.
func TestRevokedConnectionNeedsReconnectEverywhere(t *testing.T) {
	f := newPersonalFixture(t)
	ada, _, _ := f.members()
	other := "pers-other-" + uuid.NewString()[:8]
	if _, err := f.store.CreateWorkspace(f.ctx, protocol.Workspace{ID: other, Slug: other, Name: other}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.store.Pool().Exec(f.ctx, `DELETE FROM workspaces WHERE id = $1`, other) })
	p := f.server()
	f.gh.Revoke("ada")
	if _, _, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", true); !errors.Is(err, githubapp.ErrReauthorize) {
		t.Fatalf("revoked: %v", err)
	}
	for _, ws := range []string{f.ws, other} {
		if conn, err := f.server().UserConnectionStatus(f.ctx, ws, ada); err != nil || conn == nil || !conn.Stale {
			t.Errorf("workspace %s: %+v %v", ws, conn, err)
		}
	}
	// Connecting again in one workspace is enough for all of them.
	access, refresh := f.gh.IssueUserToken("ada", 8*time.Hour)
	exp := time.Now().Add(8 * time.Hour)
	if err := p.SaveUserToken(f.ctx, other, ada, githubapp.GitHubUser{ID: 1, Login: "ada"}, githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []string{f.ws, other} {
		if conn, err := f.server().UserConnectionStatus(f.ctx, ws, ada); err != nil || conn == nil || conn.Stale {
			t.Errorf("reconnected, workspace %s: %+v %v", ws, conn, err)
		}
	}
}

func TestCheckRepoAccessStates(t *testing.T) {
	f := newPersonalFixture(t)
	ada, bob, eve := f.members()
	nobody := "nobody-" + f.ws
	p := f.server()
	check := func(name, uid, repo string, want githubapp.RepoAccessState, certain, push bool) {
		t.Helper()
		got, err := p.CheckRepoAccess(f.ctx, f.ws, uid, repo)
		if err != nil || got.State != want || got.Certain != certain || got.CanPush != push {
			t.Errorf("%s: %+v %v, want %s certain=%v push=%v", name, got, err, want, certain, push)
		}
	}
	check("ada pushes", ada, "acme/api", githubapp.AccessOK, true, true)
	check("bob reads", bob, "acme/api", githubapp.AccessOK, true, false)
	check("eve has no access", eve, "acme/api", githubapp.AccessAppMissing, false, false)
	check("App not on ada's own account", ada, "ada/notes", githubapp.AccessAppMissing, true, false)
	check("public, App absent", ada, "open/tool", githubapp.AccessPublicOnly, true, false)
	check("public, not connected", nobody, "open/tool", githubapp.AccessPublicOnly, true, false)
	check("private, not connected", nobody, "acme/api", githubapp.AccessNotConnected, true, false)
	check("missing from an all-repositories App", ada, "acme/nope", githubapp.AccessNone, false, false)

	// Whether a private repository exists must not show: both answers are the same.
	a, _ := p.CheckRepoAccess(f.ctx, f.ws, eve, "acme/api")
	b, _ := p.CheckRepoAccess(f.ctx, f.ws, eve, "acme/does-not-exist")
	if a != b {
		t.Errorf("eve can tell a private repository exists: %+v vs %+v", a, b)
	}

	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization", Selection: "selected", Repos: []string{"acme/web"}})
	check("not selected for the App", ada, "acme/api", githubapp.AccessNotIncluded, false, false)
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization", Suspended: true})
	check("suspended", ada, "acme/api", githubapp.AccessAppSuspended, true, false)
	f.gh.Revoke("ada")
	check("revoked", ada, "acme/api", githubapp.AccessReconnect, true, false)
	check("revoked, public", ada, "open/tool", githubapp.AccessPublicOnly, true, false)
}

// Connections shows what the person's own token sees, with their own repository counts, and
// leaves nothing behind for the rest of the workspace.
func TestPersonalInstallationsArePerPerson(t *testing.T) {
	f := newPersonalFixture(t)
	ada, bob, eve := f.members()
	many := []githubstub.Installation{{ID: 7, Account: "acme", AccountType: "Organization"}}
	for i := range 120 { // more than one page
		org := fmt.Sprintf("org%03d", i)
		many = append(many, githubstub.Installation{ID: int64(1000 + i), Account: org, AccountType: "Organization"})
		f.gh.SetRepo(githubstub.Repo{FullName: org + "/x", Private: true, Access: map[string]githubstub.Perm{"bob": githubstub.Read}})
	}
	f.gh.SetInstallations(many...)
	p := f.server()
	count := func(uid string) (int, int) {
		list, err := p.PersonalInstallations(f.ctx, f.ws, uid)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(in githubapp.PersonalInstallation) bool { return in.Account == "acme" })
		if i < 0 {
			return len(list), 0
		}
		return len(list), list[i].RepositoryCount
	}
	if n, repos := count(ada); n != 1 || repos != 2 {
		t.Errorf("ada sees %d installations, %d acme repositories; want 1 and 2", n, repos)
	}
	if n, repos := count(bob); n != 121 || repos != 1 {
		t.Errorf("bob sees %d installations, %d acme repositories; want 121 and 1", n, repos)
	}
	if n, _ := count(eve); n != 0 {
		t.Errorf("eve sees %d installations, want none", n)
	}
	if rows, err := f.store.ListGitHubInstallations(f.ctx, f.ws); err != nil || len(rows) != 0 {
		t.Errorf("listing one person's installations stored %d for the workspace (%v)", len(rows), err)
	}
}

// Access taken away on GitHub is noticed although the token handed out before is still alive.
func TestLostAccessIsNoticed(t *testing.T) {
	f := newPersonalFixture(t)
	ada, _, _ := f.members()
	now := time.Now().UTC()
	p := githubapp.New(githubapp.Options{DB: f.store, Secrets: mustBox(t), APIBaseURL: f.url, WebBaseURL: f.url, Now: func() time.Time { return now },
		App: &githubapp.StaticApp{AppID: 1, Slug: "stub-app", ClientID: f.gh.ClientID, ClientSecret: f.gh.ClientSecret, PrivateKeyPEM: f.pem}})
	if _, _, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", false); err != nil {
		t.Fatal(err)
	}
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"bob": githubstub.Read}})
	now = now.Add(6 * time.Minute)
	if _, _, err := p.ScopedUserToken(f.ctx, f.ws, ada, "acme/api", false); !errors.Is(err, githubapp.ErrRepoUnreachable) {
		t.Errorf("ada lost access: %v", err)
	}
}
