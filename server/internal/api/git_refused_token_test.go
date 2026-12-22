package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// While a turn runs, GitHub may end the tokens it works with. The next git command and the next pull
// request get a new one, always of the same person.
func TestATurnGoesOnAfterGitHubEndedItsTokens(t *testing.T) {
	for name, end := range map[string]func(*gitPeople, string){
		"one token": func(f *gitPeople, token string) { f.gh.End(token) },
		"all but a few": func(f *gitPeople, _ string) {
			f.gh.LimitTokens(1)
			f.gh.IssueUserToken("bob-gh", time.Hour)
			f.gh.LimitTokens(0)
		},
		"refreshed meanwhile": func(f *gitPeople, _ string) {
			mustExecAPI(f.t, f.store, `UPDATE user_github_tokens SET expires_at = NOW() WHERE user_id = $1`, f.bob)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGitPeople(t)
			f.gh.Kinder.RefreshOutlivesToken = true
			f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write, "bob-gh": githubstub.Write}})
			turn := f.liveTurn(f.project(gitHubPrivate), f.ada, f.bob, nil)
			first, status, code := f.credential(turn.token, "acme/api", "")
			if status != http.StatusOK {
				t.Fatal(status, code)
			}
			end(f, first)
			next, status, code := f.credential(turn.token, "acme/api", "")
			if status != http.StatusOK || f.gh.Owner(next) != "bob-gh" || f.gh.Allowed(next, "acme/api", githubstub.Write, "contents") != http.StatusOK {
				t.Errorf("git gets %d %s, a token of %q", status, code, f.gh.Owner(next))
			}
			end(f, next)
			rec := f.call("POST", "/api/github/pulls", turn.token, `{"head":"feat/x","base":"main","title":"Go on"}`)
			if rec.Code != http.StatusCreated {
				t.Fatalf("pull request: %d %s", rec.Code, rec.Body)
			}
			if all := f.gh.Pulls(); len(all) != 1 || all[0].Author != "bob-gh" {
				t.Errorf("pull requests: %+v", all)
			}
			f.noAppToken()
		})
	}
}

// A push to a public repository the App isn't installed on works or doesn't, as GitHub decides. When
// it doesn't, the person reads what to do, and nobody else's access steps in.
func TestPushToAPublicRepositoryWithoutTheApp(t *testing.T) {
	for name, allows := range map[string]bool{"GitHub allows it": true, "GitHub refuses it": false} {
		t.Run(name, func(t *testing.T) {
			f := newGitPeople(t)
			f.gh.Kinder.PublicWithoutApp = allows
			f.gh.SetRepo(githubstub.Repo{FullName: "open/tool", Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write}})
			turn := f.liveTurn(f.project("https://github.com/open/tool.git"), f.ada, f.ada, nil)
			in, _ := json.Marshal(map[string]string{"repo": "open/tool", "action": "write"})
			rec := f.call("POST", "/api/github/credential", turn.token, string(in))
			var out struct{ Password, Code, Message string }
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			pull := f.call("POST", "/api/github/pulls", turn.token, `{"head":"feat/x","base":"main","title":"x"}`)
			if allows {
				if rec.Code != http.StatusOK || f.gh.Owner(out.Password) != "ada-gh" || pull.Code != http.StatusCreated {
					t.Errorf("credential %d %s, pull request %d %s", rec.Code, out.Code, pull.Code, pull.Body)
				}
			} else {
				const todo = "open/tool is public, so it can be cloned. To push as Ada's GitHub account (@ada-gh), the ton618 GitHub App has to be installed on open"
				if rec.Code != http.StatusConflict || out.Password != "" || !strings.Contains(rec.Body.String(), todo) || pull.Code != http.StatusConflict || !strings.Contains(pull.Body.String(), todo) {
					t.Errorf("credential %d %s, pull request %d %s", rec.Code, rec.Body, pull.Code, pull.Body)
				}
			}
			f.noAppToken()
		})
	}
}

// GitHub gives a token for a public repository and still refuses the pull request: the answer says
// what to do instead of quoting GitHub.
func TestARefusedPullRequestSaysWhatToDo(t *testing.T) {
	f := newGitPeople(t)
	turn := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	for name, c := range map[string]struct {
		status     int
		body, says string
	}{
		"not permitted": {http.StatusForbidden, `{"message":"Resource not accessible by integration"}`, "The ton618 GitHub App has to be installed for this repository"},
		"limited":       {http.StatusForbidden, `{"message":"You have exceeded a secondary rate limit."}`, "GitHub is limiting requests right now. Try again in a few minutes"},
		"refused twice": {http.StatusUnauthorized, `{"message":"Bad credentials"}`, "401 Bad credentials"},
	} {
		f.gh.Answer("POST /repos/acme/api/pulls", c.status, c.body)
		before := len(f.gh.Calls())
		rec := f.call("POST", "/api/github/pulls", turn.token, `{"head":"feat/x","base":"main","title":"x"}`)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		tries := 0
		for _, call := range f.gh.Calls()[before:] {
			if call == "POST /repos/acme/api/pulls" {
				tries++
			}
		}
		if want := map[bool]int{true: 2, false: 1}[c.status == http.StatusUnauthorized]; tries != want {
			t.Errorf("%s: tried %d times, want %d", name, tries, want)
		}
	}
	f.noAppToken()
}

// A request limit isn't missing access: the turn and git say to wait, and the person stays connected.
func TestAGitHubLimitSaysToWait(t *testing.T) {
	f := newGitPeople(t)
	turn := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	f.gh.Answer("POST /applications/"+f.gh.ClientID+"/token/scoped", http.StatusForbidden, `{"message":"You have exceeded a secondary rate limit."}`)
	if tok, status, code := f.credential(turn.token, "acme/api", ""); tok != "" || status != http.StatusBadGateway || code != "git_host_limited" {
		t.Errorf("credential: %d %s", status, code)
	}
	shared, err := f.store.GetTarget(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.preflight(gitHubPrivate, shared); err == nil || !strings.Contains(err.Error(), "github.com is limiting requests right now. Try again in a few minutes") {
		t.Errorf("before the turn: %v", err)
	}
	if conn, err := f.srv.github.UserConnectionStatus(f.ctx, f.ws, f.ada); err != nil || conn == nil || conn.Stale {
		t.Errorf("ada's connection: %+v %v", conn, err)
	}
}

// A GitHub that takes the request and never answers: the question ends in time, for each of several
// turns of the same person.
func TestAGitHubThatNeverAnswersHoldsUpNoTurn(t *testing.T) {
	for name, expired := range map[string]bool{"asking": false, "refreshing": true} {
		t.Run(name, func(t *testing.T) { neverAnswers(t, expired) })
	}
}

func neverAnswers(t *testing.T, expired bool) {
	f := newGitPeople(t)
	if expired {
		mustExecAPI(t, f.store, `UPDATE user_github_tokens SET expires_at = NOW() WHERE user_id = $1`, f.ada)
	}
	stop := make(chan struct{})
	hangs := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hangs.Close)
	t.Cleanup(func() { close(stop) })
	app := f.app
	app.APIBaseURL, app.WebBaseURL = hangs.URL, hangs.URL
	f.srv.github = githubapp.New(app)
	defer func(d time.Duration) { gitAccessTimeout = d }(gitAccessTimeout)
	gitAccessTimeout = 400 * time.Millisecond
	shared, err := f.store.GetTarget(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	done := make(chan error, 4)
	for range cap(done) {
		go func() {
			_, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: shared, Project: protocol.Project{RepoURL: gitHubPrivate}})
			done <- err
		}()
	}
	for range cap(done) {
		if err := <-done; err == nil || !strings.Contains(err.Error(), "didn't answer") {
			t.Errorf("err = %v", err)
		}
	}
	if took := time.Since(started); took > 1500*time.Millisecond {
		t.Errorf("four turns waited %s for a GitHub that doesn't answer", took)
	}
}
