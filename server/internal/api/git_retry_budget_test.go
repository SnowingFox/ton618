package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// GitHub's answers to GET /repos/acme/api, in every order: to any token, or only to the ones narrowed
// to that repository while the person's own reaches it.
func refusals(n int) [][]int {
	out := [][]int{nil}
	for from := 0; n > 0; n-- {
		end := len(out)
		for _, seq := range out[from:end] {
			for _, status := range []int{401, 403, 404} {
				out = append(out, append(append([]int{}, seq...), status))
			}
		}
		from = end
	}
	return out
}

// One check of a person's access never makes more than two new tokens, whatever GitHub answers. What
// it hands out was accepted by GitHub, and when it hands out nothing it says what to do.
func TestOneCheckMakesAtMostTwoTokens(t *testing.T) {
	f := newGitPeople(t)
	f.gh.Kinder.RefreshOutlivesToken = true
	var (
		mu       sync.Mutex
		answers  []int
		narrowed bool
		last     map[string]int // token -> GitHub's last answer to it
	)
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method+" "+r.URL.Path != "GET /repos/acme/api" {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if last[token] = http.StatusOK; len(answers) == 0 || (narrowed && !f.gh.Scoped(token)) {
			return false
		}
		last[token], answers = answers[0], answers[1:]
		w.WriteHeader(last[token])
		_, _ = w.Write([]byte(`{"message":"refused"}`))
		return true
	})
	for _, seq := range refusals(4) {
		for _, onlyNarrowed := range []bool{true, false} {
			for _, write := range []bool{false, true} {
				name := fmt.Sprintf("%v, narrowed only %v, write %v", seq, onlyNarrowed, write)
				connectGitHubAs(t, f.gh, f.srv.github, f.ws, f.ada, "ada-gh", 201)
				mu.Lock()
				answers, narrowed, last = seq, onlyNarrowed, map[string]int{}
				mu.Unlock()
				before := len(f.gh.ScopedRequests())
				a, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.ada, RepoURL: gitHubPrivate, Write: write, Shared: true})
				if made := len(f.gh.ScopedRequests()) - before; made > 2 {
					t.Errorf("%s: %d new tokens", name, made)
				}
				message, _ := f.srv.gitAccessHelp(f.ctx, a)
				if err != nil {
					message = gitHostProblem("GitHub", err)
				}
				switch {
				case a.Token != "" && (err != nil || last[a.Token] != http.StatusOK || f.gh.Owner(a.Token) != "ada-gh"):
					t.Errorf("%s: handed out a token GitHub answered with %d (%v)", name, last[a.Token], err)
				case a.Token == "" && (a.usable() || message == ""):
					t.Errorf("%s: no token, state %q, says %q", name, a.State, message)
				case a.Token == "" && len(seq) < 2:
					t.Errorf("%s: one refusal ended it: %s", name, message)
				}
			}
		}
	}
	f.noAppToken()
}

// GitHub refuses the new token too, although the person reaches the repository: the turn doesn't start
// and git gets nothing, both with what to do.
func TestASecondRefusalSaysWhatToDo(t *testing.T) {
	const todo = "Try again in a few minutes, or reconnect the account: Settings → Account → Integrations → GitHub"
	f := newGitPeople(t)
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method+" "+r.URL.Path != "GET /repos/acme/api" || !f.gh.Scoped(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			return false
		}
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	if a, err := f.preflight(gitHubPrivate, inTheCloud); err == nil || a.Usable || a.Token != "" || !strings.Contains(err.Error(), todo) {
		t.Errorf("before the turn: usable %v, a token %v, %v", a.Usable, a.Token != "", err)
	}
	rec := f.call("POST", "/api/github/credential", f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil).token, `{"repo":"acme/api","action":"write"}`)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), todo) || !strings.Contains(rec.Body.String(), "git_token_refused") || strings.Contains(rec.Body.String(), "password") {
		t.Errorf("git: %d %s", rec.Code, rec.Body)
	}
}

// A clone that git was refused has used its one replacement: the token it gets then is checked once.
func TestARefusedCloneGetsOneCheckedToken(t *testing.T) {
	f := newGitPeople(t)
	first, err := f.preflight(gitHubPrivate, inTheCloud)
	if err != nil {
		t.Fatal(err)
	}
	f.gh.Answer("GET /repos/acme/api", http.StatusForbidden, `{"message":"refused"}`)
	again, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: inTheCloud, Project: protocol.Project{RepoURL: gitHubPrivate}, After: first})
	if err != nil || again.Usable || again.Token != "" || again.Message == "" || again.Fix == "" {
		t.Errorf("usable %v, a token %v, %q, %v", again.Usable, again.Token != "", again.Message, err)
	}
	if n := len(f.gh.ScopedRequests()); n != 2 {
		t.Errorf("%d tokens made, want the first and one replacement", n)
	}
}

// Somebody who may only read gets a read token when git asks to write, within the same budget. A public
// repository stays usable without a token when GitHub refuses theirs.
func TestReadersAndPublicRepositoriesKeepTheBudget(t *testing.T) {
	f := newGitPeople(t)
	bobs := f.liveTurn(f.project(gitHubPrivate), f.bob, f.bob, nil)
	if tok, status, code := f.credential(bobs.token, "acme/api", ""); status != http.StatusOK || f.gh.Owner(tok) != "bob-gh" ||
		f.gh.Allowed(tok, "acme/api", githubstub.Read, "contents") != http.StatusOK {
		t.Errorf("a reader: %d %s", status, code)
	}
	f = newGitPeople(t)
	f.gh.Kinder.PublicWithoutApp = true
	f.gh.SetRepo(githubstub.Repo{FullName: "open/tool", Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write}})
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method+" "+r.URL.Path != "GET /repos/open/tool" || !f.gh.Scoped(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			return false
		}
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	a, err := f.preflight(gitHubPublic, inTheCloud)
	if err != nil || !a.Usable || a.Token != "" {
		t.Errorf("public: usable %v, a token %v, %v", a.Usable, a.Token != "", err)
	}
	if n := len(f.gh.ScopedRequests()); n != 2 {
		t.Errorf("public: %d tokens made, want 2", n)
	}
}

// GitHub makes no token that may write, because the App may not write there yet: git still gets one to
// read. When it makes none at all, the check ends after the second try.
func TestNoTokenToWriteStillReads(t *testing.T) {
	for name, refusesAll := range map[string]bool{"to write": false, "at all": true} {
		t.Run(name, func(t *testing.T) {
			f := newGitPeople(t)
			var mu sync.Mutex
			asked := 0
			f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/token/scoped") {
					return false
				}
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				mu.Lock()
				defer mu.Unlock()
				asked++
				if !refusesAll && !strings.Contains(string(body), `"write"`) {
					return false
				}
				w.WriteHeader(http.StatusUnprocessableEntity)
				return true
			})
			a, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.ada, RepoURL: gitHubPrivate, Write: true, Shared: true})
			if refusesAll && (!errors.Is(err, errNoGitHubToken) || a.Token != "") {
				t.Errorf("a token %v, %v", a.Token != "", err)
			}
			if !refusesAll && (err != nil || f.gh.Allowed(a.Token, "acme/api", githubstub.Read, "contents") != http.StatusOK || f.gh.Allowed(a.Token, "acme/api", githubstub.Write, "contents") == http.StatusOK) {
				t.Errorf("want a token that only reads: state %q, %v", a.State, err)
			}
			if asked != 2 {
				t.Errorf("GitHub was asked for %d tokens, want 2", asked)
			}
		})
	}
}

// intercept puts before in front of the server's GitHub. It returns true when it answered itself.
func (f *gitPeople) intercept(before func(http.ResponseWriter, *http.Request) bool) {
	f.t.Helper()
	next := f.gh.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !before(w, r) {
			next.ServeHTTP(w, r)
		}
	}))
	f.t.Cleanup(srv.Close)
	app := f.app
	app.APIBaseURL, app.WebBaseURL = srv.URL, srv.URL
	f.srv.github = githubapp.New(app)
}
