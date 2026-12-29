package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// madeUpHost is a Git host that a server adds (TON-505). Its credentials stay on the server, and git reaches it through the
// server with a ticket for one turn. It only serves the person themself.
type madeUpHost struct {
	t     *testing.T
	mu    sync.Mutex
	calls []string
	ended []string
	cloud []bool // of every question for access that wants a credential for another computer
	away  error
	needs bool // Capabilities.NeedsPerson
	snaps bool // Capabilities.Snapshots
	diffs bool // its Provider is a githost.DiffProvider
}

const madeUpRepo = "https://code.example.test/team/app.git"

func (h *madeUpHost) note(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, fmt.Sprintf(format, args...))
}

func (h *madeUpHost) took(prefix string) (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (h *madeUpHost) ID() string                     { return "example" }
func (h *madeUpHost) Match(ref githost.RepoRef) bool { return ref.Host == "code.example.test" }
func (h *madeUpHost) About(githost.RepoRef) githost.Integration {
	return githost.Integration{Name: "Example Code", Account: "Example Code account", Page: "Settings → Integrations → Example Code",
		Fix: protocol.CheckoutFixConnectHost, Button: protocol.FixButton{Label: "Connect Example Code", Page: "/settings/account/integrations/example-code"}}
}
func (h *madeUpHost) Can(githost.RepoRef) githost.Capabilities {
	return githost.Capabilities{NeedsPerson: h.needs, Snapshots: h.snaps}
}

func (h *madeUpHost) Access(_ context.Context, in githost.AccessRequest) (githost.Access, error) {
	h.note("access %s confirmed=%v turn=%v write=%v", in.ActingUserID, in.Confirmed, in.TurnID != "", in.Write)
	if in.ForSandbox && !in.API {
		h.mu.Lock()
		h.cloud = append(h.cloud, in.Cloud)
		h.mu.Unlock()
	}
	if in.BuildID != "" {
		h.note("build %s confirmed=%v turn=%v", in.BuildID, in.Confirmed, in.TurnID != "")
	}
	out := in.Answer()
	switch {
	case h.away != nil:
		return out, h.away
	case !strings.HasPrefix(in.ActingUserID, "ada-"):
		out.State = githost.AccessNotConnected
		return out, nil
	}
	out.State, out.Login, out.Username, out.Token = githost.AccessOK, "ada", "ticket", "made-up-ticket"
	out.Through, out.OnDemand, out.NoLFS = "https://ton618.example.test/git/team/app.git", true, true
	return out, nil
}

func (h *madeUpHost) Account(_ context.Context, a githost.AuthContext, _ githost.RepoRef) (githost.Account, error) {
	h.note("account %s", a.ActingUserID)
	if !strings.HasPrefix(a.ActingUserID, "ada-") {
		return githost.Account{}, nil
	}
	return githost.Account{Login: "ada", Name: "Ada Example", Email: "ada@code.example.test", Connected: true, Version: "1"}, nil
}

func (h *madeUpHost) Provider(_ context.Context, _ githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	ref.HostKind = "example"
	if h.diffs {
		return ref, madeUpDiffs{madeUpProvider{h}}, nil
	}
	return ref, madeUpProvider{h}, nil
}

func (h *madeUpHost) TurnGit(_ context.Context, in githost.TurnRequest) (githost.GitSettings, error) {
	h.note("turn %s confirmed=%v turn=%v", in.ActingUserID, in.Confirmed, in.TurnID != "")
	return githost.GitSettings{Config: [][2]string{{"http.extraHeader", "X-Turn: one"}}, Env: map[string]string{"CODE_TICKET": "made-up-ticket"}}, nil
}

func (h *madeUpHost) TurnEnded(_ context.Context, turnID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ended = append(h.ended, turnID)
}

type madeUpProvider struct{ h *madeUpHost }

func (p madeUpProvider) Kind() githost.HostKind { return "example" }
func (p madeUpProvider) GitCredentials(context.Context, githost.RepoRef, githost.AuthContext) (githost.GitCredential, error) {
	p.h.t.Error("the credential of this host was asked for")
	return githost.GitCredential{}, githost.ErrAuthRequired
}
func (p madeUpProvider) RepoInfo(_ context.Context, ref githost.RepoRef, _ githost.AuthContext) (githost.RepoInfo, error) {
	p.h.note("info")
	return githost.RepoInfo{Ref: ref, DefaultBranch: "trunk", CloneURL: ref.HTTPSURL}, nil
}
func (p madeUpProvider) pull(n int) githost.ChangeRequest {
	return githost.ChangeRequest{Number: n, HostKind: "example", Host: "code.example.test", Kind: "mr", Title: "Made up", State: "open", HeadRef: "feat/x", BaseRef: "trunk", HTMLURL: fmt.Sprintf("https://code.example.test/team/app/changes/%d", n)}
}
func (p madeUpProvider) ListChangeRequests(_ context.Context, _ githost.RepoRef, a githost.AuthContext, _ githost.ListCROptions) ([]githost.ChangeRequest, error) {
	p.h.note("list %s confirmed=%v", a.ActingUserID, a.Confirmed)
	if p.h.away != nil {
		return nil, p.h.away
	}
	return []githost.ChangeRequest{p.pull(4)}, nil
}
func (p madeUpProvider) CreateChangeRequest(_ context.Context, _ githost.RepoRef, a githost.AuthContext, in githost.CreateCRInput) (githost.ChangeRequest, error) {
	p.h.note("create %s %s", a.ActingUserID, in.Head)
	return p.pull(5), nil
}
func (p madeUpProvider) MergeChangeRequest(_ context.Context, _ githost.RepoRef, a githost.AuthContext, n int, _ string) (string, error) {
	p.h.note("merge %s %d", a.ActingUserID, n)
	return "abc", nil
}
func (p madeUpProvider) UpdateChangeRequestBase(_ context.Context, _ githost.RepoRef, a githost.AuthContext, n int, base string) (githost.ChangeRequest, error) {
	p.h.note("base %s %d %s", a.ActingUserID, n, base)
	return p.pull(n), nil
}

func withMadeUpHost(t *testing.T) (*gitPeople, *madeUpHost) {
	f, h := newGitPeople(t), &madeUpHost{t: t}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "example", Hosts: []githost.Host{h}, Policy: githost.DialPolicy{AllowAllForTests: true},
		BaseURL: func(host string) string {
			t.Errorf("%s was asked in the way of another host", host)
			return "http://127.0.0.1:1"
		}}))
	return f, h
}

// A host that a server adds gets every question, and nobody else's account stands in.
func TestAnAddedHostAnswersForItself(t *testing.T) {
	f, h := withMadeUpHost(t)
	proj := f.project(madeUpRepo)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(person, cause string) turn.GitAccess {
		t.Helper()
		a, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: person, Target: cloud, Project: protocol.Project{RepoURL: madeUpRepo}, Turn: turn.GitTurn{ID: "t1", CausedBy: cause}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := ask(f.ada, f.ada)
	if !a.Usable || a.Through != "https://ton618.example.test/git/team/app.git" || a.Token != "made-up-ticket" || !a.OnDemand || !a.NoLFS || h.took("access "+f.ada+" confirmed=true turn=true") != 1 {
		t.Errorf("ada, by herself: usable %v, through %q, %v", a.Usable, a.Through, h.calls)
	}
	if ask(f.ada, f.bob); h.took("access "+f.ada+" confirmed=false") != 1 {
		t.Errorf("ada's account in a turn that bob caused: %v", h.calls)
	}
	b := ask(f.bob, f.bob)
	if b.Usable || b.Token != "" || b.Message != "Bob has to connect Example Code to use team/app: Settings → Integrations → Example Code" ||
		b.Fix != protocol.CheckoutFixConnectHost || b.Button == nil || b.Button.Label != "Connect Example Code" {
		t.Errorf("bob: %q, fix %q, button %+v", b.Message, b.Fix, b.Button)
	}

	// Who commits, and what git gets for the turn. A side thread gets nothing.
	identity := func(turnOf turn.GitTurn) turn.PushIdentity {
		return f.srv.pushIdentityFor(f.ctx, turn.PushIdentityInput{Thread: protocol.Thread{WorkspaceID: f.ws, ProjectID: proj}, Target: cloud, PersonID: f.ada, Turn: turnOf})
	}
	id := identity(turn.GitTurn{ID: "t1", CausedBy: f.ada})
	if id.AuthorEmail != "ada@code.example.test" || id.Account != "@ada on code.example.test" || !id.Connected || id.Git.Env["CODE_TICKET"] == "" || strings.Contains(fmt.Sprint(id.Git), "made-up-ticket") {
		t.Errorf("identity: %q, %q, %v, %v", id.AuthorEmail, id.Account, id.Connected, id.Git)
	}
	if side := identity(turn.GitTurn{ID: "t2", ReadOnly: true}); len(side.Git.Env)+len(side.Git.Config) != 0 {
		t.Errorf("a side thread gets %v", side.Git)
	}
	turns := h.took("turn ")
	if who := identity(turn.GitTurn{}); who.AuthorEmail != "ada@code.example.test" || h.took("turn ") != turns {
		t.Errorf("who commits, asked for no turn: %q, the host was asked for a ticket %d times", who.AuthorEmail, h.took("turn ")-turns)
	}
	f.srv.gitHostRegistry().TurnEnded(f.ctx, "t1")
	if len(h.ended) != 1 || h.ended[0] != "t1" {
		t.Errorf("ended: %v", h.ended)
	}

	// Its credential never leaves the server, whoever asks.
	adas := f.liveTurn(proj, f.ada, f.ada, nil)
	if tok, status, code := f.credential(adas.token, madeUpRepo, ""); tok != "" || status != http.StatusConflict || code != "git_credential_stays" {
		t.Errorf("an agent asks for the credential: token %v, %d %s", tok != "", status, code)
	}

	// Merge requests, under both names of the route.
	for path, want := range map[string]int{"/api/git-hosts/pulls": 5, "/api/github/pulls": 5} {
		rec := f.call("POST", path, adas.token, `{"base":"trunk","title":"T"}`)
		var out struct {
			PullRequest githost.ChangeRequest `json:"pullRequest"`
			HostKind    string                `json:"hostKind"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusCreated || out.PullRequest.Number != want || out.HostKind != "example" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := f.call("POST", "/api/git-hosts/pulls/5/merge", adas.token, `{}`); rec.Code != http.StatusOK || h.took("merge "+f.ada) != 1 {
		t.Errorf("merge: %d %s", rec.Code, rec.Body)
	}
	if rec := f.call("PATCH", "/api/git-hosts/pulls/5", adas.token, `{"base":"next"}`); rec.Code != http.StatusOK || h.took("base "+f.ada+" 5 next") != 1 {
		t.Errorf("another base: %d %s", rec.Code, rec.Body)
	}
	rec := f.call("POST", "/api/git-hosts/pulls", f.liveTurn(proj, f.bob, f.bob, nil).token, `{"base":"trunk","title":"T"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Bob has to connect Example Code") || !strings.Contains(rec.Body.String(), `"hostFallback":false`) || h.took("create "+f.bob) != 0 {
		t.Errorf("bob opens one: %d %s", rec.Code, rec.Body)
	}
	for _, person := range []string{f.ada, f.bob} {
		if rec := f.call("GET", "/api/projects/"+proj+"/prs", f.session(person), ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"number":4`) || h.took("list "+person) != 1 {
			t.Errorf("%s lists them: %d %s", person, rec.Code, rec.Body)
		}
	}

	// A new project in the cloud, and the address of one that is there.
	rec = f.call("POST", "/api/projects", f.session(f.ada), `{"name":"added","targetId":"cloud","clone":true,"repoUrl":"`+madeUpRepo+`"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"defaultBranch":"trunk"`) {
		t.Errorf("a new project: %d %s", rec.Code, rec.Body)
	}
	for person, want := range map[string]int{f.ada: http.StatusOK, f.bob: http.StatusUnprocessableEntity} {
		own := f.project("")
		mustExecAPI(t, f.store, `UPDATE projects SET created_by_user_id = $2, only_user_id = $2 WHERE id = $1`, own, person)
		if rec := f.call("PATCH", "/api/projects/"+own, f.session(person), `{"repoUrl":"`+madeUpRepo+`"}`); rec.Code != want || want != http.StatusOK && !strings.Contains(rec.Body.String(), "Connect Example Code to use team/app") {
			t.Errorf("%s saves the address: %d %s", person, rec.Code, rec.Body)
		}
	}
	if info := f.srv.CloudRepoInfo(f.ctx, protocol.Project{WorkspaceID: f.ws, RepoURL: madeUpRepo}); !info.NoSnapshots {
		t.Error("its code goes into a snapshot")
	}
}

// The code of a host that allows it goes into a project's snapshot. The host hears for which build, and who is confirmed to have
// caused it, and only people who can read the repository read what the build printed.
func TestSnapshotsOfAnAddedHost(t *testing.T) {
	f, h := withMadeUpHost(t)
	h.snaps = true
	if info := f.srv.CloudRepoInfo(f.ctx, protocol.Project{WorkspaceID: f.ws, RepoURL: madeUpRepo}); info.NoSnapshots || !info.Enabled {
		t.Errorf("not allowed: %+v", info)
	}
	if info := f.srv.CloudRepoInfo(f.ctx, protocol.Project{WorkspaceID: f.ws, RepoURL: "/srv/git/app"}); info.Repo != "" && !info.NoSnapshots {
		t.Error("nobody's access to a folder can be checked")
	}
	a, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: inTheCloud, Project: protocol.Project{RepoURL: madeUpRepo}, Turn: turn.GitTurn{BuildID: "build-1", CausedBy: f.ada}})
	if err != nil || !a.Usable || h.took("build build-1 confirmed=true turn=false") != 1 {
		t.Errorf("for a build: usable %v, %v, %v", a.Usable, err, h.calls)
	}

	proj := f.project(madeUpRepo)
	repo := protocol.NormalizeRepoRemote(madeUpRepo)
	row, err := f.store.EnsureProjectCloudSnapshot(f.ctx, "snp_"+proj[:8], f.ws, proj, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpdateCloudSnapshotLog(f.ctx, row.ID, "a line about the code"); err != nil {
		t.Fatal(err)
	}
	for person, want := range map[string]int{f.ada: http.StatusOK, f.bob: http.StatusForbidden} {
		rec := f.call("GET", "/api/projects/"+proj+"/cloud-snapshots/"+row.ID+"/log", f.session(person), "")
		if rec.Code != want || strings.Contains(rec.Body.String(), "a line about the code") != (want == http.StatusOK) {
			t.Errorf("%s reads the log: %d %s", person, rec.Code, rec.Body)
		}
	}
}

// A terminal or a preview starts a sandbox without a question about the repository, so without its code.
func TestAWakeNeverStartsFromTheSnapshot(t *testing.T) {
	f, h := withMadeUpHost(t)
	h.snaps = true
	proj := f.project(madeUpRepo)
	req := f.srv.buildCloudWakeRequest(f.ctx, protocol.Thread{ID: "th", WorkspaceID: f.ws, ProjectID: proj, Branch: "feat/x"}, f.bob)
	if !req.NoSnapshot || req.MayRead != nil || req.Repo == "" {
		t.Errorf("%+v", req)
	}
}

// A host that can't be asked is an error, never missing access, and a list says that something is missing.
func TestAnAddedHostThatIsAway(t *testing.T) {
	f, h := withMadeUpHost(t)
	h.away = &githost.APIError{Host: "code.example.test", StatusCode: http.StatusServiceUnavailable}
	_, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: inTheCloud, Project: protocol.Project{RepoURL: madeUpRepo}})
	var problem *turn.GitHostProblem
	if !errors.As(err, &problem) || !problem.Away || problem.Message != "code.example.test didn't answer. Try again" {
		t.Errorf("access: %+v, %v", problem, err)
	}
	proj := f.project(madeUpRepo)
	rec := f.call("GET", "/api/projects/"+proj+"/prs", f.session(f.ada), "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"missing":["team/app"]`) {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}
}
