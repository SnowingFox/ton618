package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Every way ton618 shows a private repository answers each member with their own access. ada goes
// first, so that a list cached for her would show up for the others.
func TestRepositoryReadsFollowThePerson(t *testing.T) {
	f := newGitPeople(t)
	proj := f.project(gitHubPrivate)
	if rec := f.call("POST", "/api/github/pulls", f.session(f.ada), `{"projectId":"`+proj+`","head":"feat/x","base":"main","title":"Private pull"}`); rec.Code != http.StatusCreated {
		t.Fatalf("ada opens a pull request: %d %s", rec.Code, rec.Body)
	}
	for path, secret := range map[string]string{
		"/api/projects/" + proj + "/overview":             "Private readme",
		"/api/projects/" + proj + "/file?path=secret.txt": "private file",
		"/api/projects/" + proj + "/files":                "secret.txt",
		"/api/projects/" + proj + "/prs":                  "Private pull",
		"/api/projects/" + proj + "/github-issues":        "Private issue",
		"/api/github/repos":                               "acme/api",
		"/api/github/repos/acme/api/branches":             "feature",
		"/api/integrations/github/repos":                  "acme/api",
	} {
		for person, sees := range map[string]bool{f.ada: true, f.bob: true} {
			if rec := f.call("GET", path, f.session(person), ""); strings.Contains(rec.Body.String(), secret) != sees {
				t.Errorf("%s as %s: %d %s", path, person, rec.Code, rec.Body)
			}
		}
		for _, person := range []string{f.eve, f.dan} {
			if rec := f.call("GET", path, f.session(person), ""); strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), "rivate ") {
				t.Errorf("%s shows %s a private repository: %s", path, person, rec.Body)
			}
		}
	}
	f.noAppToken()
}

// A pull request is opened by the person it is for, also when an agent opens it. Without access it
// is refused with who has to do what, and gh may only step in on that person's own computer.
func TestPullRequestsAreThePersons(t *testing.T) {
	f := newGitPeople(t)
	proj := f.project(gitHubPrivate)
	author := func() string {
		all := f.gh.Pulls()
		return all[len(all)-1].Author
	}
	body := func(head string) string {
		return fmt.Sprintf(`{"head":%q,"base":"main","title":"T"}`, head)
	}
	captain := f.liveTurn(proj, f.ada, f.bob, func(th *protocol.Thread) { th.IsCaptain = true })
	if rec := f.call("POST", "/api/github/pulls", captain.token, body("a")); rec.Code != http.StatusCreated || author() != "ada-gh" {
		t.Errorf("ada's captain, bob writing: %d by %s", rec.Code, author())
	}
	// Its project's repository is implied, another one is refused, and no token is in an answer.
	agent := f.liveTurn(proj, f.ada, f.ada, nil)
	rec := f.call("POST", "/api/github/pulls", agent.token, `{"base":"main","title":"Agent PR"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"headRef":"feat/x"`) || !strings.Contains(rec.Body.String(), `"repo":"acme/api"`) || strings.Contains(rec.Body.String(), "ghu_") {
		t.Errorf("agent pull request: %d %s", rec.Code, rec.Body)
	}
	if rec := f.call("POST", "/api/github/pulls", agent.token, `{"repo":"acme/web","base":"main","title":"Elsewhere"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("another repository: %d %s", rec.Code, rec.Body)
	}
	n := len(f.gh.Pulls())
	for name, c := range map[string]struct{ person, says string }{
		"bob may only read": {f.bob, ""}, "eve": {f.eve, "Eve's GitHub account"}, "dan": {f.dan, "Dan has to connect GitHub"},
	} {
		rec := f.call("POST", "/api/github/pulls", f.liveTurn(proj, c.person, c.person, nil).token, body("b"))
		if rec.Code < 400 || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if c.says != "" && !strings.Contains(rec.Body.String(), `"hostFallback":false`) {
			t.Errorf("%s: gh on a shared computer must stay out: %s", name, rec.Body)
		}
	}
	if len(f.gh.Pulls()) != n {
		t.Error("a pull request was opened without access")
	}
	// dan's own computer: the CLI may use his gh login.
	own := f.ownComputer(f.dan)
	rec = f.call("POST", "/api/github/pulls", f.liveTurn(proj, f.dan, f.dan, func(th *protocol.Thread) { th.TargetID = own.ID }).token, body("c"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"github_app_missing"`) || !strings.Contains(rec.Body.String(), `"hostFallback":true`) {
		t.Errorf("dan's own computer: %d %s", rec.Code, rec.Body)
	}
	f.noAppToken()
}

// ownComputer is a personal device of userID in the workspace.
func (f *gitPeople) ownComputer(userID string) protocol.ExecutionTarget {
	f.t.Helper()
	nodeID := "device-" + uuid.NewString()[:8]
	mustExecAPI(f.t, f.store, `INSERT INTO nodes (id, workspace_id, name, kind, access, owner_user_id) VALUES ($1, $2, 'laptop', 'device', 'private', $3)`, nodeID, f.ws, userID)
	n, err := f.store.GetPairedDevice(f.ctx, nodeID)
	if err != nil {
		f.t.Fatal(err)
	}
	tgt, err := f.store.EnsureDeviceTarget(f.ctx, n)
	if err != nil {
		f.t.Fatal(err)
	}
	return tgt
}

// Whose git a computer has decides everything else: only the person's own keeps its login.
func TestIdentityDependsOnWhoseComputerItIs(t *testing.T) {
	f := newGitPeople(t)
	proj := f.project(gitHubPrivate)
	adas := f.ownComputer(f.ada)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := f.store.GetTarget(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	th := protocol.Thread{WorkspaceID: f.ws, ProjectID: proj}
	for _, c := range []struct {
		name, person string
		target       protocol.ExecutionTarget
		computer     turn.GitComputer
		author       string
	}{
		{"ada on her laptop", f.ada, adas, turn.GitOwnComputer, ""},
		{"bob on ada's laptop", f.bob, adas, turn.GitSharedComputer, "202+bob-gh@users.noreply.github.com"},
		{"ada on a shared computer", f.ada, shared, turn.GitSharedComputer, "201+ada-gh@users.noreply.github.com"},
		{"ada in the cloud", f.ada, cloud, turn.GitCloudComputer, "201+ada-gh@users.noreply.github.com"},
		{"dan, not connected", f.dan, shared, turn.GitSharedComputer, "noreply@ton618.dev"},
	} {
		id := f.srv.pushIdentityFor(f.ctx, turn.PushIdentityInput{Thread: th, Target: c.target, PersonID: c.person})
		if id.Computer != c.computer || id.AuthorEmail != c.author {
			t.Errorf("%s: %q as %q, want %q as %q", c.name, id.Computer, id.AuthorEmail, c.computer, c.author)
		}
		a, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: c.person, Target: c.target, Project: protocol.Project{RepoURL: "git@github.com:acme/api.git"}})
		if err != nil || a.OwnComputer != (c.computer == turn.GitOwnComputer) || a.Usable != (c.person != f.dan) {
			t.Errorf("%s: access %+v %v", c.name, a, err)
		}
		if !a.OwnComputer && a.Usable && a.CloneURL != "https://github.com/acme/api.git" {
			t.Errorf("%s: an ssh address must go over https with their token, got %q", c.name, a.CloneURL)
		}
	}
}

// A sandbox's git asks the broker. It gets the account of the person the current turn works for,
// after the turn too, because the branch is pushed then.
func TestSandboxGitUsesTheTurnsPerson(t *testing.T) {
	f := newGitPeople(t)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	first := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, func(th *protocol.Thread) { th.TargetID = cloud.ID })
	sb := "sb_" + uuid.NewString()[:8]
	mustExecAPI(t, f.store, `INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, kind, state, provider, service_id, size, request_id)
		VALUES ($1, $2, $3, 'thread', 'running', 'fake', 'svc', 'small', $1)`, sb, f.ws, first.thread)
	id := node.NodeIdentity{WorkspaceID: f.ws, NodeID: "sandbox-" + sb, Kind: "sandbox", MachineID: sb}
	ask := func(action string) (string, string, error) {
		raw, _ := json.Marshal(node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "acme/api.git", ThreadID: first.thread, Action: action})
		reply, err := f.srv.HandleNodeFrame(id, node.Frame{ID: "f", Type: node.FrameCredential, Payload: raw})
		if err != nil {
			return "", "", err
		}
		raw, _ = json.Marshal(node.GitIdentityRequestPayload{ThreadID: first.thread})
		who, err := f.srv.HandleNodeFrame(id, node.Frame{ID: "g", Type: node.FrameGitIdentity, Payload: raw})
		return f.gh.Owner(reply.(node.CredentialResultPayload).Password), who.(node.GitIdentityPayload).Email, err
	}
	for _, c := range []struct{ person, login, email string }{
		{f.ada, "ada-gh", "201+ada-gh@users.noreply.github.com"}, {f.bob, "bob-gh", "202+bob-gh@users.noreply.github.com"},
	} {
		turn := f.nextTurn(first.thread, c.person)
		if owner, email, err := ask("read"); err != nil || owner != c.login || email != c.email {
			t.Errorf("%s's turn: a token of %q, commits by %q, %v", c.login, owner, email, err)
		}
		delete(f.peer.live, first.thread)
		mustExecAPI(t, f.store, `UPDATE turns SET status = 'completed' WHERE id = $1`, turn.turn)
		if owner, _, err := ask("write"); err != nil || owner != c.login {
			t.Errorf("after %s's turn: a token of %q, %v", c.login, owner, err)
		}
	}
	f.nextTurn(first.thread, f.dan)
	if _, _, err := ask("read"); err == nil || !strings.Contains(err.Error(), "Dan has to connect GitHub") {
		t.Errorf("dan's turn: %v", err)
	}
	f.noAppToken()
}

// Making a project checks the repository as the person who makes it.
func TestCloudProjectNeedsTheCreatorsAccess(t *testing.T) {
	f := newGitPeople(t)
	create := func(person, repo string) (int, string) {
		rec := f.call("POST", "/api/projects", f.session(person), `{"name":"p","targetId":"cloud","repoUrl":"`+repo+`","clone":true}`)
		return rec.Code, rec.Body.String()
	}
	if code, body := create(f.ada, gitHubPrivate); code != http.StatusCreated || !strings.Contains(body, `"defaultBranch":"main"`) {
		t.Errorf("ada: %d %s", code, body)
	}
	for person, says := range map[string]string{f.eve: "You can't use acme/api", f.dan: "Connect GitHub to use acme/api"} {
		if code, body := create(person, gitHubPrivate); code != http.StatusConflict || !strings.Contains(body, says) {
			t.Errorf("%s: %d %s", person, code, body)
		}
	}
	if code, body := create(f.dan, gitHubPublic); code != http.StatusCreated {
		t.Errorf("dan, public repository: %d %s", code, body)
	}
}

// Disconnecting ends what was handed out before, and the settings page is about the caller alone.
func TestDisconnectEndsAccess(t *testing.T) {
	f := newGitPeople(t)
	turn := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	tok, _, _ := f.credential(turn.token, "acme/api", "")
	page := func(person string) string {
		return f.call("GET", "/api/integrations/github", f.session(person), "").Body.String()
	}
	if p := page(f.ada); !strings.Contains(p, `"login":"ada-gh"`) || !strings.Contains(p, `"account":"acme"`) || !strings.Contains(p, `"repositoryCount":2`) {
		t.Errorf("ada's page: %s", p)
	}
	if p := page(f.eve); !strings.Contains(p, `"login":"eve-gh"`) || strings.Contains(p, "acme") {
		t.Errorf("eve's page: %s", p)
	}
	if p := page(f.dan); !strings.Contains(p, `"account":null`) || strings.Contains(p, "acme") || strings.Contains(p, "ada-gh") {
		t.Errorf("dan's page: %s", p)
	}
	if rec := f.call("DELETE", "/api/integrations/github/account", f.session(f.ada), ""); rec.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body)
	}
	if st := f.gh.Allowed(tok, "acme/api", githubstub.Read, "contents"); st != http.StatusUnauthorized {
		t.Errorf("the token handed to the running turn still works: %d", st)
	}
	if again, _, code := f.credential(turn.token, "acme/api", ""); again != "" || code != "github_not_connected" {
		t.Errorf("after disconnecting: token %v, %s", again != "", code)
	}
}

// GitHub tells the server when someone revokes the App: their connection ends in every workspace,
// nobody else's does, and a late message doesn't end a new connection.
func TestRevokedOnGitHubEndsTheConnection(t *testing.T) {
	f := newGitPeople(t)
	hook := func(id int64) {
		t.Helper()
		body := fmt.Sprintf(`{"action":"revoked","sender":{"id":%d,"login":"x"}}`, id)
		mac := hmac.New(sha256.New, []byte("hook"))
		mac.Write([]byte(body))
		rec := f.callWith("POST", "/api/webhooks/github", map[string]string{"X-GitHub-Event": "github_app_authorization",
			"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))}, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("webhook: %d %s", rec.Code, rec.Body)
		}
	}
	connected := func(person string) bool {
		return strings.Contains(f.call("GET", "/api/integrations/github", f.session(person), "").Body.String(), `"connected":true`)
	}
	hook(201) // the account is still good on GitHub
	if !connected(f.ada) {
		t.Fatal("a late message ended a working connection")
	}
	f.gh.Revoke("ada-gh")
	hook(201)
	if conn, err := f.srv.github.UserConnectionStatus(f.ctx, f.ws, f.ada); err != nil || conn == nil || !conn.Stale {
		t.Errorf("ada after revoking: %+v %v", conn, err)
	}
	if !connected(f.bob) {
		t.Error("bob's connection ended with ada's")
	}
}

// An organization whose owner hasn't answered yet, and an account that left, each say so.
func TestAccessWaitingForAnOwnerOrGone(t *testing.T) {
	f := newGitPeople(t)
	f.gh.SetInstallRequests(githubstub.InstallRequest{Account: "acme", Requester: "eve-gh"}, githubstub.InstallRequest{Account: "secret-org", Requester: "bob-gh"})
	page := func(person string) string {
		return f.call("GET", "/api/integrations/github", f.session(person), "").Body.String()
	}
	if p := page(f.eve); !strings.Contains(p, `"installRequests":[{"account":"acme"`) || strings.Contains(p, "secret-org") {
		t.Errorf("eve's page: %s", p)
	}
	if p := page(f.ada); !strings.Contains(p, `"installRequests":[]`) {
		t.Errorf("ada's page shows someone else's request: %s", p)
	}
	help := func(person string) (gitAccessState, string) {
		a, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: person, RepoURL: gitHubPrivate, Shared: true})
		if err != nil {
			t.Fatal(err)
		}
		msg, _ := f.srv.gitAccessHelp(f.ctx, a)
		return a.State, msg
	}
	if st, msg := help(f.eve); st != gitAccessAppRequested || !strings.Contains(msg, "Eve asked an owner of acme") {
		t.Errorf("eve: %s %q", st, msg)
	}
	mustExecAPI(t, f.store, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.ada)
	if st, msg := help(f.ada); st != gitAccessPersonLeft || !strings.Contains(msg, "Ada is no longer in this workspace") {
		t.Errorf("ada left: %s %q", st, msg)
	}
}

// A GitLab token may leave its owner's computers only when they allow it, and only they can.
func TestOwnerDecidesWhereTheirTokenIsUsed(t *testing.T) {
	f := newGitPeople(t)
	var tokens []gitHostTokenDTO
	_ = json.Unmarshal(f.call("GET", "/api/git-hosts/tokens", f.session(f.ada), "").Body.Bytes(), &tokens)
	if len(tokens) != 1 || tokens[0].AllowSandbox {
		t.Fatalf("ada's tokens: %+v", tokens)
	}
	inCloud := func() gitAccessState {
		a, err := f.srv.gitAccessFor(f.ctx, gitAccessRequest{WorkspaceID: f.ws, PersonID: f.ada, RepoURL: gitLabPrivate, Shared: true})
		if err != nil {
			t.Fatal(err)
		}
		return a.State
	}
	path := "/api/git-hosts/tokens/" + tokens[0].ID
	if rec := f.call("PATCH", path, f.session(f.bob), `{"allowSandbox":true}`); rec.Code != http.StatusNotFound || inCloud() != gitAccessNotForShared {
		t.Errorf("bob changed ada's token: %d %s", rec.Code, inCloud())
	}
	if rec := f.call("PATCH", path, f.session(f.ada), `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("nothing to change: %d", rec.Code)
	}
	for _, allow := range []bool{true, false} {
		want := map[bool]gitAccessState{true: gitAccessOK, false: gitAccessNotForShared}[allow]
		rec := f.call("PATCH", path, f.session(f.ada), fmt.Sprintf(`{"allowSandbox":%v}`, allow))
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), adaGitLabToken) || inCloud() != want {
			t.Errorf("allow=%v: %d, %s", allow, rec.Code, inCloud())
		}
	}
}
