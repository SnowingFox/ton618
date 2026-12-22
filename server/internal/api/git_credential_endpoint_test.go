package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// POST /api/github/credential, one test per guarantee (TON-348, TON-371).

// The token belongs to the person the turn works for, whoever holds the turn token's name.
func TestCredentialIsTheTurnsPersons(t *testing.T) {
	f := newGitPeople(t)
	api := f.project(gitHubPrivate)
	captain := f.liveTurn(api, f.ada, f.bob, func(th *protocol.Thread) { th.IsCaptain = true })
	stream := f.liveTurn(api, f.ada, f.bob, func(th *protocol.Thread) {
		th.IsCaptain, th.CaptainKind, th.EditorUserIDs = true, protocol.CaptainKindWorkstream, []string{f.bob, f.eve}
	})
	for _, c := range []struct {
		name  string
		turn  liveTurn
		owner string
	}{
		{"ada's thread", f.liveTurn(api, f.ada, f.ada, nil), "ada-gh"},
		{"bob writes in ada's thread", f.liveTurn(api, f.ada, f.bob, nil), "bob-gh"},
		{"bob writes to ada's captain", captain, "ada-gh"},
		{"crew bob had ada's captain start", f.liveTurn(api, f.bob, f.bob, func(th *protocol.Thread) { th.CaptainID = captain.thread }), "ada-gh"},
		{"bob writes to a workstream", stream, "bob-gh"},
		{"crew bob had the workstream start", f.liveTurn(api, f.bob, "", func(th *protocol.Thread) { th.CaptainID = stream.thread }), "bob-gh"},
	} {
		tok, status, code := f.credential(c.turn.token, "acme/api", "")
		if status != http.StatusOK || f.gh.Owner(tok) != c.owner {
			t.Errorf("%s: %d %s, a token of %q; want %q", c.name, status, code, f.gh.Owner(tok), c.owner)
		}
	}
	// eve and dan are members without access: nothing, and a reason.
	for person, want := range map[string]string{f.eve: "github_app_missing", f.dan: "github_not_connected"} {
		if tok, status, code := f.credential(f.liveTurn(api, person, person, nil).token, "acme/api", ""); tok != "" || status != http.StatusConflict || code != want {
			t.Errorf("%s: token %v, %d %s; want 409 %s", person, tok != "", status, code, want)
		}
	}
	// bob leaves the workspace while his turn runs.
	bobs := f.nextTurn(stream.thread, f.bob)
	if err := f.store.RemoveWorkspaceMember(f.ctx, f.ws, f.bob, f.ada); err != nil {
		t.Fatal(err)
	}
	if tok, _, _ := f.credential(bobs.token, "acme/api", ""); tok != "" {
		t.Error("someone who left still gets a token")
	}
	f.noAppToken()
}

func TestCredentialOnlyForTheProjectsRepository(t *testing.T) {
	f := newGitPeople(t)
	turn := f.liveTurn(f.project("git@github.com:ACME/Api.git"), f.ada, f.ada, nil)
	for _, repo := range []string{"acme/api", "https://github.com/acme/api", "https://github.com/ACME/API.git"} {
		if tok, status, _ := f.credential(turn.token, repo, ""); tok == "" {
			t.Errorf("%q: %d", repo, status)
		}
	}
	before := len(f.gh.ScopedRequests())
	for _, repo := range []string{
		"acme/web", "ada-gh/api", "acme/api-v2", "acme/a", "https://gitlab.com/acme/api.git", "https://evil.example/acme/api",
		"acme/api/../web", "acme/web/../api", "acme/./api", "acme/api/tree/main", "/acme//api", "acme/api?x=1",
		"https://github.com/acme/api.git/../web", "https://u:p@github.com/acme/api.git", "http://github.com/acme/api.git",
		"acme", "", "../../acme/api", "acme/api\nacme/web",
	} {
		if tok, status, code := f.credential(turn.token, repo, ""); tok != "" || status != http.StatusForbidden || code != "repo_mismatch" {
			t.Errorf("%q: token %v, %d %s", repo, tok != "", status, code)
		}
	}
	if n := len(f.gh.ScopedRequests()); n != before {
		t.Errorf("refused requests asked GitHub for %d tokens", n-before)
	}
}

// GitHub is asked for one repository and the smallest permissions, although the App holds more.
func TestCredentialAsksForTheSmallestToken(t *testing.T) {
	f := newGitPeople(t)
	api := f.project(gitHubPrivate)
	turn := f.liveTurn(api, f.ada, f.ada, nil)
	last := func() string {
		all := f.gh.ScopedRequests()
		raw, _ := json.Marshal(all[len(all)-1])
		return string(raw)
	}
	const read = `{"permissions":{"checks":"read","contents":"read","issues":"read","metadata":"read","pull_requests":"read","statuses":"read"},"repositories":["api"],"target":"acme"}`
	f.credential(turn.token, "acme/api", "write")
	if want := `{"permissions":{"checks":"read","contents":"write","issues":"write","metadata":"read","pull_requests":"write","statuses":"read"},"repositories":["api"],"target":"acme"}`; last() != want {
		t.Errorf("write: %s", last())
	}
	f.credential(turn.token, "acme/api", "read")
	if last() != read {
		t.Errorf("read: %s", last())
	}
	// A side thread may only read, whatever it asks for.
	side := f.liveTurn(api, f.ada, f.ada, func(th *protocol.Thread) { th.ParentThreadID = turn.thread })
	tok, _, code := f.credential(side.token, "acme/api", "write")
	if tok == "" || f.gh.Allowed(tok, "acme/api", githubstub.Write, "contents") != http.StatusForbidden || f.gh.Allowed(tok, "acme/api", githubstub.Read, "contents") != http.StatusOK {
		t.Errorf("side thread (%s): its token must read and not push", code)
	}
}

func TestCredentialOnlyForTheLiveTurn(t *testing.T) {
	f := newGitPeople(t)
	api := f.project(gitHubPrivate)
	turn := f.liveTurn(api, f.ada, f.ada, nil)
	refused := func(name, bearer, want string) {
		t.Helper()
		if tok, status, code := f.credential(bearer, "acme/api", ""); tok != "" || status != http.StatusForbidden || code != want {
			t.Errorf("%s: token %v, %d %s; want 403 %s", name, tok != "", status, code, want)
		}
	}
	for _, st := range []string{"completed", "cancelled", "failed"} {
		mustExecAPI(t, f.store, `UPDATE turns SET status = $2 WHERE id = $1`, turn.turn, st)
		refused(st+" turn", turn.token, "turn_ended")
	}
	mustExecAPI(t, f.store, `UPDATE turns SET status = 'running' WHERE id = $1`, turn.turn)
	f.peer.live[turn.thread] = "a-newer-turn"
	refused("superseded turn", turn.token, "turn_ended")
	f.peer.live[turn.thread] = turn.turn

	refused("a person's session", f.session(f.ada), "forbidden")
	owner := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.ws, UserID: f.ada, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	key, err := f.authSvc.CreateAPIKey(f.ctx, owner, auth.CreateAPIKeyInput{Name: "k", Kind: "user", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	refused("an API key", key.Secret, "forbidden")
	if tok, _, _ := f.credential(turn.token, "acme/api", ""); tok == "" {
		t.Error("control: the live turn gets one")
	}
}

// On a server without sign-in the owner's local secret opens everything else, but not this.
func TestCredentialRefusesTheLocalOwner(t *testing.T) {
	f := newGitPeopleMode(t, "local")
	turn := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	for name, headers := range map[string]map[string]string{
		"secret and acting thread": {"Authorization": "Bearer " + f.secret, ActingThreadHeader: turn.thread},
		"secret":                   {"Authorization": "Bearer " + f.secret},
		"cookie":                   {"Cookie": "ton618_ls=" + f.secret, ActingThreadHeader: turn.thread, "Origin": "http://127.0.0.1:8618"},
		"nothing":                  {ActingThreadHeader: turn.thread},
	} {
		rec := f.callWith("POST", "/api/github/credential", headers, `{"repo":"acme/api"}`)
		if (rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized) || strings.Contains(rec.Body.String(), "password") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if tok, _, _ := f.credential(turn.token, "acme/api", ""); tok == "" {
		t.Error("control: the live turn gets one")
	}
}

func TestCredentialRateLimit(t *testing.T) {
	f := newGitPeople(t)
	api := f.project(gitHubPrivate)
	turn := f.liveTurn(api, f.ada, f.ada, nil)
	for i := range credentialMintBurst {
		if _, status, _ := f.credential(turn.token, "acme/api", ""); status != http.StatusOK {
			t.Fatalf("request %d: %d", i, status)
		}
	}
	if tok, status, code := f.credential(turn.token, "acme/api", ""); tok != "" || status != http.StatusTooManyRequests || code != "rate_limited" {
		t.Errorf("over the limit: token %v, %d %s", tok != "", status, code)
	}
	if tok, _, _ := f.credential(f.liveTurn(api, f.ada, f.ada, nil).token, "acme/api", ""); tok == "" {
		t.Error("another turn has its own budget")
	}
	var l credentialMintLimiter
	now := time.Now()
	for range credentialMintBurst {
		l.allow("t", now)
	}
	if l.allow("t", now) || !l.allow("t", now.Add(credentialMintWindow+time.Second)) {
		t.Error("the budget must come back after the window")
	}
}

// GitLab projects ask the same endpoint and get the person's own saved token, when its owner
// allowed it for computers that aren't theirs.
func TestCredentialForGitLab(t *testing.T) {
	f := newGitPeople(t)
	turn := f.liveTurn(f.project(gitLabPrivate), f.ada, f.ada, nil)
	if tok, _, code := f.credential(turn.token, gitLabPrivate, ""); tok != "" || code != "sandbox_token_disallowed" {
		t.Errorf("not allowed yet: token %v, %s", tok != "", code)
	}
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	if tok, status, code := f.credential(turn.token, gitLabPrivate, ""); tok != adaGitLabToken {
		t.Errorf("allowed: %d %s", status, code)
	}
	if tok, _, code := f.credential(f.liveTurn(f.project(gitLabPrivate), f.dan, f.dan, nil).token, gitLabPrivate, ""); tok != "" || code != "git_host_auth_missing" {
		t.Errorf("dan must not get ada's token: %v %s", tok != "", code)
	}
}

func TestNoTokenInAuditOrLogs(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) }))
	t.Cleanup(func() { log.SetOutput(prev) })
	f := newGitPeople(t)
	turn := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	tok, _, _ := f.credential(turn.token, "acme/api", "")
	f.credential(turn.token, "acme/web", "")
	if tok == "" {
		t.Fatal("no token was handed out: the scan would prove nothing")
	}
	if got := f.sink.outcomes("github.credential"); !reflect.DeepEqual(got, map[string]int{"allowed": 1, "denied": 1}) {
		t.Errorf("audit rows = %v", got)
	}
	f.sink.mu.Lock()
	rows := fmt.Sprintf("%+v", f.sink.all)
	f.sink.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	for name, text := range map[string]string{"audit": rows, "log": buf.String()} {
		if m := tokenPattern.FindString(text); m != "" {
			t.Errorf("%s carries a token", name)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }
