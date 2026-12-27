package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// An agent on a person's own computer calls with their sign-in. It asks for an action on a sandbox, and they don't (TON-505).
func TestWhoAsksForASandboxAction(t *testing.T) {
	f := newGitPeople(t)
	agent := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil)
	for name, c := range map[string]struct {
		headers   map[string]string
		confirmed bool
	}{
		"ada in her browser":           {nil, true},
		"an agent on her own computer": {map[string]string{ActingThreadHeader: agent.thread}, false},
		"a thread that doesn't exist":  {map[string]string{ActingThreadHeader: "gone"}, false},
	} {
		r := httptest.NewRequest("POST", "/api/cloud/sandboxes/sbx_1/save", nil)
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.ws, UserID: f.ada}))
		if got := f.srv.askedBy(r, f.srv.cloudCallerOf(r)); got.ID != f.ada || got.Confirmed != c.confirmed {
			t.Errorf("%s: %+v, want confirmed %v", name, got, c.confirmed)
		}
	}
	// In a turn that she caused, her agent does what she asked for.
	mustExecAPI(t, f.store, `UPDATE turns SET caused_by = $2 WHERE id = $1`, agent.turn, f.ada)
	r := httptest.NewRequest("POST", "/api/cloud/sandboxes/sbx_1/save", nil)
	r.Header.Set(ActingThreadHeader, agent.thread)
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.ws, UserID: f.ada}))
	if got := f.srv.askedBy(r, f.srv.cloudCallerOf(r)); !got.Confirmed {
		t.Errorf("her agent in a turn that she caused: %+v", got)
	}
}

// A host may answer only what the person asks themself. So what it told them isn't shown in a turn that somebody else caused.
func TestAListIsKeptApartFromWhatThePersonAskedThemself(t *testing.T) {
	f, h := withMadeUpHost(t)
	proj := f.project(madeUpRepo)
	list := func(token string) {
		t.Helper()
		if rec := f.call("GET", "/api/projects/"+proj+"/prs", token, ""); rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
	}
	list(f.session(f.ada))
	list(f.session(f.ada))
	if h.took("list "+f.ada+" confirmed=true") != 1 {
		t.Fatalf("ada, twice: %v", h.calls)
	}
	list(f.liveTurn(proj, f.ada, f.ada, nil).token) // nobody knows who caused it
	if h.took("list "+f.ada+" confirmed=false") != 1 {
		t.Errorf("a turn as ada got what she had asked for herself: %v", h.calls)
	}
}

// signInHost notes how the person was signed in who asked for access or a list.
type signInHost struct {
	*madeUpHost
	mu   sync.Mutex
	seen []string
}

func (h *signInHost) saw(what string, a githost.AuthContext) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, what+" "+string(a.SignIn))
}
func (h *signInHost) Access(ctx context.Context, in githost.AccessRequest) (githost.Access, error) {
	h.saw("access", in.AuthContext)
	return h.madeUpHost.Access(ctx, in)
}
func (h *signInHost) Provider(ctx context.Context, a githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	h.saw("list", a)
	return h.madeUpHost.Provider(ctx, a, ref)
}

// A host hears how a person was signed in who asks themself, from their credential. An agent is never one of these, whatever
// sign-in it uses, and neither is a turn.
func TestAHostHearsHowAPersonIsSignedIn(t *testing.T) {
	f, made := withMadeUpHost(t)
	h := &signInHost{madeUpHost: made}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "example", Hosts: []githost.Host{h}, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	proj := f.project(madeUpRepo)
	turnOfHers := f.liveTurn(proj, f.ada, f.ada, nil)
	mustExecAPI(t, f.store, `UPDATE turns SET caused_by = $2, caused_via = 'web', caused_directly = TRUE WHERE id = $1`, turnOfHers.turn, f.ada) // and yet its agent isn't her
	last := func() string { return h.seen[len(h.seen)-1] }
	for want, headers := range map[string]map[string]string{
		"web":     {"Authorization": "Bearer " + f.signedIn(f.ada, "web")},
		"desktop": {"Authorization": "Bearer " + f.signedIn(f.ada, "desktop")},
		"cli":     {"Authorization": "Bearer " + f.session(f.ada)},
		"":        {"Authorization": "Bearer " + f.session(f.ada), ActingThreadHeader: turnOfHers.thread, ActingTurnHeader: turnOfHers.turn},
	} {
		if f.callWith("GET", "/api/projects/"+proj+"/prs", headers, ""); last() != "list "+want {
			t.Errorf("a list, signed in %q: %q", want, last())
		}
		if rec := f.callWith("PATCH", "/api/projects/"+f.project(""), headers, `{"repoUrl":"`+madeUpRepo+`"}`); rec.Code != http.StatusOK || last() != "access "+want {
			t.Errorf("an address, signed in %q: %d, %q", want, rec.Code, last())
		}
	}
	h.seen = nil
	f.call("GET", "/api/projects/"+proj+"/prs?refresh=1", turnOfHers.token, "")
	if _, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: inTheCloud, Project: protocol.Project{RepoURL: madeUpRepo}, Turn: turn.GitTurn{ID: "t1", CausedBy: f.ada}}); err != nil {
		t.Fatal(err)
	}
	if len(h.seen) < 2 || slices.ContainsFunc(h.seen, func(s string) bool { return !strings.HasSuffix(s, " ") }) {
		t.Errorf("a turn that she caused: %q", h.seen)
	}
}

// Whoever asks a host about an address in their browser is confirmed.
func TestAnAddressIsCheckedForAConfirmedPerson(t *testing.T) {
	f, h := withMadeUpHost(t)
	rec := f.call("PATCH", "/api/projects/"+f.project(""), f.session(f.ada), `{"repoUrl":"`+madeUpRepo+`"}`)
	if rec.Code != http.StatusOK || h.took("access "+f.ada+" confirmed=true") == 0 || h.took("access "+f.ada+" confirmed=false") != 0 {
		t.Errorf("%d %s, asked %v", rec.Code, rec.Body, h.calls)
	}
}

// Only a sandbox or a cloud machine reaches this server at its own http address, and the host is told so.
func TestOnlyTheCloudIsToldTheServersOwnAddress(t *testing.T) {
	f, h := withMadeUpHost(t)
	f.srv.cfg.CloudServerURL = "http://10.0.0.5:8618"
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := f.store.GetTarget(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	for tgt, want := range map[string]string{cloud.ID: "http://10.0.0.5:8618", shared.ID: ""} {
		on := map[string]protocol.ExecutionTarget{cloud.ID: cloud, shared.ID: shared}[tgt]
		a, err := f.srv.turnGitAccess(f.ctx, turn.GitAccessInput{WorkspaceID: f.ws, PersonID: f.ada, Target: on, Project: protocol.Project{RepoURL: madeUpRepo}, Turn: turn.GitTurn{ID: "t1"}})
		if err != nil || a.ServerURL != want {
			t.Errorf("%s: %q, %v, want %q", on.Kind, a.ServerURL, err, want)
		}
	}
	if len(h.cloud) != 2 || h.cloud[0] == h.cloud[1] {
		t.Errorf("the host was told that it is the cloud: %v", h.cloud)
	}
}

// What an agent reads before it pushes is about its own host.
func TestTheNoteForAgentsIsAboutTheirHost(t *testing.T) {
	f, _ := withMadeUpHost(t)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	id := f.srv.pushIdentityFor(f.ctx, turn.PushIdentityInput{Thread: protocol.Thread{WorkspaceID: f.ws, ProjectID: f.project(madeUpRepo)}, Target: cloud, PersonID: f.ada, Turn: turn.GitTurn{ID: "t1"}})
	note := turn.PushIdentityNote(id)
	if strings.Contains(note, "GitHub") || !strings.Contains(note, "reconnect Example Code in Settings → Account → Integrations → Example Code.") {
		t.Errorf("an added host: %s", note)
	}
	other, _ := githost.AboutAddress("https://git.example.com/team/app.git")
	if help := other.PushHelp(); strings.Contains(help, "GitHub") || strings.Contains(help, "Settings") || !strings.Contains(help, "(403)") {
		t.Errorf("a host that isn't the server's: %s", help)
	}
	gitHub, _ := githost.AboutAddress("https://github.com/team/app.git")
	const before = "GitHub refuses pushes that change files in `.github/workflows`, because ton618 doesn't ask for that permission. If that happens, tell the user in plain words and leave that file for them to push. If GitHub refuses the sign-in itself, run the same command once more: that uses a new token. If it is refused again, stop and tell the user to reconnect GitHub in Settings → Account → Integrations → GitHub. If it says permission denied (403), don't try again: the user needs write access to the repository, and the ton618 GitHub App has to be installed for it (same page)."
	if help := gitHub.PushHelp(); help != before {
		t.Errorf("GitHub: %s", help)
	}
}
