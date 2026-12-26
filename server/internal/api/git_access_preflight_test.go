package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// preflight is what a launch learns about ada's access to repo on a computer.
func (f *gitPeople) preflight(repo string, tgt protocol.ExecutionTarget) (turn.GitAccess, error) {
	return f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: tgt, Project: protocol.Project{RepoURL: repo}})
}

var inTheCloud = protocol.ExecutionTarget{Kind: protocol.TargetKindCloud}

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
	pull := func(path, token string) *httptest.ResponseRecorder {
		return f.call("POST", path, token, `{"head":"feat/x","base":"main","title":"T"}`)
	}
	if rec := pull("/api/github/pulls", hub.token); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), left) {
		t.Errorf("a pull request: %d %s", rec.Code, rec.Body)
	}
	if rec := pull("/api/git-hosts/pulls", lab.token); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "git_host_unsupported") {
		t.Errorf("a pull request on a host that isn't the server's: %d %s", rec.Code, rec.Body)
	}
	f.onForge(gitLabStub) // a build with a host of its own
	forge := f.liveTurn(f.project(forgePrivate), f.ada, f.ada, nil)
	if rec := pull("/api/git-hosts/pulls", forge.token); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), left) {
		t.Errorf("a pull request on the server's own host: %d %s", rec.Code, rec.Body)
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
