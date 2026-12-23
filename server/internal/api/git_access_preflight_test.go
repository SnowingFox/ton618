package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// preflight is what a launch learns about ada's access to repo on a computer.
func (f *gitPeople) preflight(repo string, tgt protocol.ExecutionTarget) (turn.GitAccess, error) {
	return f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: tgt, Project: protocol.Project{RepoURL: repo}})
}

var inTheCloud = protocol.ExecutionTarget{Kind: protocol.TargetKindCloud}

// A saved GitLab token says nothing about one project. The host is asked for the project before
// anything starts, and its "not found" never tells whether a private project exists.
func TestGitLabProjectIsAskedForBeforeATurn(t *testing.T) {
	f := newGitPeople(t)
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	var asked atomic.Int32
	var status atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { gitRefsAnswer(w) }))
	defer elsewhere.Close()
	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		_, _, signedIn := r.BasicAuth()
		switch {
		case strings.Contains(r.URL.Path, "/moved.git"):
			http.Redirect(w, r, "/team/new-name.git/info/refs?service=git-upload-pack", http.StatusMovedPermanently)
		case strings.Contains(r.URL.Path, "/away.git"):
			http.Redirect(w, r, elsewhere.URL+"/team/app.git/info/refs", http.StatusFound)
		case signedIn && strings.Contains(r.URL.Path, "/new-name.git"), !signedIn && strings.Contains(r.URL.Path, "/open.git"):
			gitRefsAnswer(w)
		case !signedIn && strings.Contains(r.URL.Path, "/login-page.git"):
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>Sign in</html>"))
		default:
			w.WriteHeader(int(status.Load()))
		}
	}))
	defer gl.Close()
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return gl.URL }}))

	const unknown = "Ada's account on gitlab.example.com has no access to team/%, or it doesn't exist"
	for _, c := range []struct {
		name, project string
		status        int
		usable, token bool
		says, fix     string
	}{
		{"readable", "new-name", 404, true, true, "", ""},
		{"renamed, the host sends git on", "moved", 404, true, true, "", ""},
		{"renamed or deleted", "old-name", 404, false, false, unknown, protocol.CheckoutFixRetry},
		{"private, not theirs", "old-name", 403, false, false, unknown, protocol.CheckoutFixRetry},
		{"another host answers", "away", 404, false, false, unknown, protocol.CheckoutFixRetry},
		{"a sign-in page isn't a public repository", "login-page", 404, false, false, unknown, protocol.CheckoutFixRetry},
		{"revoked token", "old-name", 401, false, false, "gitlab.example.com token expired or isn't accepted any more. Replace it", protocol.CheckoutFixConnectGitLab},
		{"public, with a revoked token", "open", 401, true, false, "", ""},
	} {
		status.Store(int32(c.status))
		before := asked.Load()
		a, err := f.preflight("https://gitlab.example.com/team/"+c.project+".git", inTheCloud)
		if err != nil || a.Usable != c.usable || (a.Token != "") != c.token || !strings.Contains(a.Message, strings.Replace(c.says, "%", c.project, 1)) || a.Fix != c.fix || asked.Load() == before {
			t.Errorf("%s: usable %v, token %v, %q, fix %q, %v (asked %d times)", c.name, a.Usable, a.Token != "", a.Message, a.Fix, err, asked.Load()-before)
		}
	}
	status.Store(http.StatusBadGateway)
	if a, err := f.preflight("https://gitlab.example.com/team/old-name.git", inTheCloud); err == nil || a.Usable {
		t.Errorf("a host that is down: usable %v, %v; want an error", a.Usable, err)
	}

	// The agent's git asks again for every operation, with the same answers.
	turnToken := f.liveTurn(f.project("https://gitlab.example.com/team/old-name.git"), f.ada, f.ada, nil).token
	for code, want := range map[int]string{404: "git_repo_unavailable", 401: "git_host_auth_missing"} {
		status.Store(int32(code))
		if tok, _, got := f.credential(turnToken, "https://gitlab.example.com/team/old-name.git", ""); tok != "" || got != want {
			t.Errorf("git after a %d: token %v, %s, want %s", code, tok != "", got, want)
		}
	}

	// On ada's own computer git finds out by itself: nothing is asked, nothing changes.
	before := asked.Load()
	if a, err := f.preflight("https://gitlab.example.com/team/old-name.git", f.ownComputer(f.ada)); err != nil || !a.OwnComputer || !a.Usable || asked.Load() != before {
		t.Errorf("own computer: %+v %v, asked %d times", a.Usable, err, asked.Load()-before)
	}
}

// A host this server can't find or may not reach is left to git on the computer that can.
func TestGitHostOutOfThisServersReach(t *testing.T) {
	f := newGitPeople(t)
	if _, err := f.store.SaveUserGitHostToken(f.ctx, db.GitHostTokenRow{UserID: f.ada, Host: "127.0.0.1", HostKind: "gitlab", TokenKind: "pat",
		AccessToken: adaGitLabToken, AllowSandbox: true}); err != nil {
		t.Fatal(err)
	}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store}))
	if a, err := f.preflight("https://127.0.0.1/team/app.git", inTheCloud); err != nil || !a.Usable || a.Token == "" {
		t.Errorf("a private address: usable %v, token %v, %q, %v", a.Usable, a.Token != "", a.Message, err)
	}
}

// Work of somebody who left says so on every path, and never asks its reader to connect.
func TestWorkOfSomeoneWhoLeftSaysSo(t *testing.T) {
	f := newGitPeople(t)
	hub := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	lab := f.liveTurn(f.project(gitLabPrivate), f.ada, f.ada, nil)
	mustExecAPI(t, f.store, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.ada)
	const left = "Ada is no longer in this workspace"
	for _, repo := range []string{gitHubPrivate, gitLabPrivate} {
		a, err := f.preflight(repo, inTheCloud)
		if err != nil || a.Usable || a.Token != "" || !strings.Contains(a.Message, left) || a.Fix != protocol.CheckoutFixRetry {
			t.Errorf("launch, %s: usable %v, %q, fix %q, %v", repo, a.Usable, a.Message, a.Fix, err)
		}
	}
	if a, err := f.preflight(gitHubPublic, inTheCloud); err != nil || !a.Usable || a.Token != "" {
		t.Errorf("a public repository still clones: %+v %v", a.Usable, err)
	}
	for repo, tok := range map[string]string{"acme/api": hub.token, gitLabPrivate: lab.token} {
		if got, _, code := f.credential(tok, repo, ""); got != "" || code != "git_person_left" {
			t.Errorf("git, %s: token %v, %s", repo, got != "", code)
		}
	}
	for path, tok := range map[string]string{"/api/github/pulls": hub.token, "/api/git-hosts/pulls": lab.token} {
		rec := f.call("POST", path, tok, `{"head":"feat/x","base":"main","title":"T"}`)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), left) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

// A push asks for more than a clone: a public repository can be cloned without an account, and the answer says who has to
// connect (TON-419). No answer stays an error, never "no access".
func TestAccessForAPushNeedsAnAccount(t *testing.T) {
	f := newGitPeople(t)
	ask := func(write bool) (turn.GitAccess, error) {
		return f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.dan, Target: inTheCloud, Project: protocol.Project{RepoURL: gitHubPublic}, Write: write})
	}
	if a, err := ask(false); err != nil || !a.Usable {
		t.Errorf("a clone: %+v, %v", a, err)
	}
	if a, err := ask(true); err != nil || a.Usable || a.Token != "" || !strings.Contains(a.Message, "To push") {
		t.Errorf("a push: %+v, %v", a, err)
	}
}
