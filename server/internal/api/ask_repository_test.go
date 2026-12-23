package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

// atHost makes every Git host but GitHub answer with h.
func (f *gitPeople) atHost(h http.HandlerFunc) {
	f.t.Helper()
	srv := httptest.NewServer(h)
	f.t.Cleanup(srv.Close)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return srv.URL }}))
}

// A repository with very many branches sends its list slowly. The check before a turn needs only its
// start, with a person's token and without one (TON-411).
func TestALongBranchListDoesNotHoldUpATurn(t *testing.T) {
	defer func(d time.Duration) { gitAccessTimeout = d }(gitAccessTimeout)
	gitAccessTimeout = 5 * time.Second
	f := newGitPeople(t)
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	f.atHost(func(w http.ResponseWriter, r *http.Request) {
		if _, _, signedIn := r.BasicAuth(); !signedIn && !strings.Contains(r.URL.Path, "/open.git") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = io.WriteString(w, strings.TrimSuffix(smartInfoRefsWithHead("main"), "0000")) // the end never comes
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	if a, err := f.preflight("https://gitlab.example.com/team/app.git", inTheCloud); err != nil || !a.Usable || a.Token == "" {
		t.Errorf("with ada's token: usable %v, a token %v, %q, %v", a.Usable, a.Token != "", a.Message, err)
	}
	mustExecAPI(t, f.store, `DELETE FROM user_git_host_tokens WHERE user_id = $1`, f.ada)
	if a, err := f.preflight("https://gitlab.example.com/team/open.git", inTheCloud); err != nil || !a.Usable || a.Token != "" {
		t.Errorf("a public one, without a token: usable %v, %q, %v", a.Usable, a.Message, err)
	}
}

// A host that doesn't answer says nothing about access: the turn says so, and nobody has to connect.
func TestASilentHostIsNotMissingAccess(t *testing.T) {
	defer func(d time.Duration) { gitAccessTimeout = d }(gitAccessTimeout)
	gitAccessTimeout = 1500 * time.Millisecond
	f := newGitPeople(t)
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	f.atHost(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	a, err := f.preflight("https://gitlab.example.com/team/app.git", inTheCloud)
	if err == nil || err.Error() != "gitlab.example.com didn't answer. Try again" || a.Message != "" || a.Fix != "" {
		t.Errorf("err = %v, message %q, fix %q", err, a.Message, a.Fix)
	}
}

// A host that was asked too often may say so with a 403. That is never missing access, with a token or
// without one.
func TestARequestLimitIsNotMissingAccess(t *testing.T) {
	f := newGitPeople(t)
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	f.atHost(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"API rate limit exceeded for 192.0.2.1."}`)
	})
	for _, with := range []string{"with ada's token", "without one"} {
		a, err := f.preflight("https://gitlab.example.com/team/app.git", inTheCloud)
		if err == nil || err.Error() != "gitlab.example.com is limiting requests right now. Try again in a few minutes" || a.Message != "" || a.Fix != "" {
			t.Errorf("%s: err = %v, message %q, fix %q", with, err, a.Message, a.Fix)
		}
		mustExecAPI(t, f.store, `DELETE FROM user_git_host_tokens WHERE user_id = $1`, f.ada)
	}
}

// The project page reads the default branch from the list, which only the older protocol sends.
func TestTheProjectProbeKeepsTheOlderProtocol(t *testing.T) {
	f := newGitPeople(t)
	protocol := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocol <- r.Header.Get("Git-Protocol")
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = io.WriteString(w, smartInfoRefsWithHead("trunk"))
	}))
	defer srv.Close()
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Policy: githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return srv.URL }}))
	rec := f.call("POST", "/api/projects/probe-git-url", f.session(f.dan), `{"repoUrl":"https://git.example.com/team/app.git"}`)
	if got := <-protocol; got != "" || !strings.Contains(rec.Body.String(), `"defaultBranch":"trunk"`) {
		t.Errorf("Git-Protocol = %q, %d %s", got, rec.Code, rec.Body)
	}
}
