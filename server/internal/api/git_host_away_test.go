package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A Cloud turn waits only for a host that gave no answer, or one that says "later" (TON-417).
func TestWhichProblemsOfAGitHostPass(t *testing.T) {
	defer func(d time.Duration) { gitAccessTimeout = d }(gitAccessTimeout)
	gitAccessTimeout = 3 * time.Second
	f := newGitPeople(t)
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	says := func(status int, text string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, text)
		}
	}
	for name, c := range map[string]struct {
		host          http.HandlerFunc
		away, limited bool
	}{
		"502":               {says(502, ""), true, false},
		"429":               {says(429, ""), true, true},
		"403, asked often":  {says(403, `{"message":"API rate limit exceeded"}`), true, true},
		"silent":            {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, true, false},
		"cut in the middle": {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "001e# serv") }, true, false},
		"401":               {says(401, ""), false, false},
		"403":               {says(403, ""), false, false},
		"404":               {says(404, ""), false, false},
	} {
		f.atHost(c.host)
		_, err := f.preflight("https://gitlab.example.com/team/app.git", inTheCloud)
		var p *turn.GitHostProblem
		if errors.As(err, &p) != c.away || p != nil && (!p.Away || p.Limited != c.limited || p.Host != "gitlab.example.com") {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
	closed := httptest.NewServer(says(200, ""))
	closed.Close()
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return closed.URL }}))
	var p *turn.GitHostProblem
	if _, err := f.preflight("https://gitlab.example.com/team/app.git", inTheCloud); !errors.As(err, &p) || !p.Away || p.Limited {
		t.Errorf("no connection: %+v, %v", p, err)
	}

	untrusted := httptest.NewTLSServer(says(200, ""))
	defer untrusted.Close()
	_, badCertificate := (&http.Client{}).Get(untrusted.URL)
	for name, err := range map[string]error{
		"another account":     githubapp.ErrAccountChanged,
		"no working token":    errNoGitHubToken,
		"a bad certificate":   badCertificate,
		"a secret not opened": errors.New("stored secrets can't be opened"),
		"GitHub refuses":      &githubapp.APIError{Status: 422},
	} {
		if err == nil || gitHostAway(err) {
			t.Errorf("%s: a turn waits for %v", name, err)
		}
	}
	if !gitHostAway(&githubapp.APIError{Status: 503}) || !gitHostAway(&githubapp.APIError{Status: 403, Limited: true}) {
		t.Error("a turn doesn't wait for GitHub")
	}
}

// Renewing somebody's GitHub token goes to github.com too, so it fails in the same gap.
func TestGitHubAwayWhileATokenIsRenewed(t *testing.T) {
	f := newGitPeople(t)
	mustExecAPI(t, f.store, `UPDATE user_github_tokens SET expires_at = now() WHERE user_id = $1`, f.ada)
	f.gh.Answer("POST /login/oauth/access_token", http.StatusBadGateway, "<html>")
	var p *turn.GitHostProblem
	if _, err := f.preflight(gitHubPrivate, inTheCloud); !errors.As(err, &p) || !p.Away || p.Host != "github.com" {
		t.Errorf("%+v, %v", p, err)
	}
	f.gh.Answer("POST /login/oauth/access_token", 0, "")
	if a, err := f.preflight(gitHubPrivate, inTheCloud); err != nil || !a.Usable || a.Token == "" {
		t.Errorf("after it is back: usable %v, %v", a.Usable, err)
	}
}

// The answer says that the person left, also for a repository that everybody may read.
func TestTheAnswerSaysThatThePersonLeft(t *testing.T) {
	f := newGitPeople(t)
	if a, err := f.preflight(gitHubPublic, inTheCloud); err != nil || !a.Usable || a.Left != "" {
		t.Errorf("a member: usable %v, %q, %v", a.Usable, a.Left, err)
	}
	mustExecAPI(t, f.store, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.ada)
	if a, err := f.preflight(gitHubPublic, inTheCloud); err != nil || !strings.Contains(a.Left, "Ada is no longer in this workspace") {
		t.Errorf("after ada left: %q, %v", a.Left, err)
	}
	if _, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, Target: inTheCloud, Project: protocol.Project{RepoURL: gitHubPublic}}); err != nil {
		t.Errorf("nobody in particular: %v", err)
	}
}
