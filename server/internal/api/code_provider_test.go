package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// onServerWith is the people of newGitPeople on a server with another code provider than GitHub (TON-534). Its GitHub App and
// everybody's connected accounts are still there, as after somebody changed the setting.
func onServerWith(t *testing.T, provider string) (*gitPeople, *madeUpHost) {
	t.Helper()
	return onServerAt(t, provider, "http://127.0.0.1:1")
}

// onServerAt is onServerWith when every address leads to at.
func onServerAt(t *testing.T, provider, at string) (*gitPeople, *madeUpHost) {
	t.Helper()
	t.Setenv("TON618_CODE_PROVIDER", provider)
	f, h := newGitPeople(t), &madeUpHost{t: t}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: provider, GitHub: f.srv.github, Store: f.store, Hosts: []githost.Host{h},
		Policy: githost.DialPolicy{AllowAllForTests: true}, GitLabBaseURLOverride: func(string) string { return at }}))
	return f, h
}

// opensThePage gives everybody the preferences that a real sign-in makes.
func (f *gitPeople) opensThePage() *gitPeople {
	f.t.Helper()
	mustExecAPI(f.t, f.store, `INSERT INTO user_preferences (user_id, workspace_id) SELECT id, workspace_id FROM users WHERE workspace_id = $1 ON CONFLICT DO NOTHING`, f.ws)
	return f
}

func (f *gitPeople) read(path, person string, out any) int {
	f.t.Helper()
	rec := f.call(http.MethodGet, path, f.session(person), "")
	if rec.Code != http.StatusOK {
		f.t.Logf("%s: %d %s", path, rec.Code, rec.Body)
	} else {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			f.t.Fatalf("%s: %v", path, err)
		}
	}
	return rec.Code
}

// What the page is told: the provider, and whether the person is connected to it.
func TestThePageLearnsTheCodeProvider(t *testing.T) {
	type boot struct {
		CodeProvider *protocol.CodeProvider `json:"codeProvider"`
	}
	rows := func(f *gitPeople, person string) string {
		var list []IntegrationSummary
		if code := f.read("/api/integrations", person, &list); code != http.StatusOK {
			t.Fatalf("integrations: %d", code)
		}
		var out []string
		for _, row := range list {
			if row.ID != "lark" && row.ID != "mcp" {
				out = append(out, strings.TrimSpace(row.ID+" "+row.Status+" "+row.Summary))
			}
		}
		return strings.Join(out, ", ")
	}
	t.Run("GitHub", func(t *testing.T) {
		f := newGitPeople(t).opensThePage()
		var b boot
		if f.read("/api/bootstrap", f.ada, &b); b.CodeProvider == nil || *b.CodeProvider != (protocol.CodeProvider{ID: "github", Name: "GitHub",
			Connect: protocol.FixButton{Label: "Connect GitHub", Page: "/settings/account/integrations/github"}}) {
			t.Errorf("provider: %+v", b.CodeProvider)
		}
		if got := rows(f, f.ada); !strings.HasPrefix(got, "github connected @ada-gh") {
			t.Errorf("ada: %s", got)
		}
		if got := rows(f, f.dan); !strings.HasPrefix(got, "github not_connected") {
			t.Errorf("dan: %s", got)
		}
	})
	t.Run("another host", func(t *testing.T) {
		f, _ := onServerWith(t, "example")
		var b boot
		if f.opensThePage().read("/api/bootstrap", f.ada, &b); b.CodeProvider == nil || *b.CodeProvider != (protocol.CodeProvider{ID: "example", Name: "Example Code",
			Connect: protocol.FixButton{Label: "Connect Example Code", Page: "/settings/account/integrations/example-code"}}) {
			t.Errorf("provider: %+v", b.CodeProvider)
		}
		if got := rows(f, f.ada); got != "example connected @ada" {
			t.Errorf("ada: %s", got)
		}
		if got := rows(f, f.bob); got != "example not_connected" {
			t.Errorf("bob: %s", got)
		}
	})
	t.Run("none", func(t *testing.T) {
		f, _ := onServerWith(t, githost.ProviderNone)
		var b map[string]json.RawMessage
		if f.opensThePage().read("/api/bootstrap", f.ada, &b); string(b["codeProvider"]) != "null" {
			t.Errorf("provider: %s", b["codeProvider"])
		}
		if got := rows(f, f.ada); got != "" {
			t.Errorf("ada: %s", got)
		}
	})
}

// A server with another provider, or with none, never asks GitHub, also for people who connected it before and for projects
// that are there.
func TestAServerWithoutGitHubNeverAsksIt(t *testing.T) {
	for _, provider := range []string{"example", githost.ProviderNone} {
		t.Run(provider, func(t *testing.T) {
			f, h := onServerWith(t, provider)
			proj := f.project("https://github.com/acme/api.git")
			before := len(f.gh.Calls())
			ada := f.session(f.ada)
			for _, c := range []struct {
				method, path, body string
				code               int
			}{
				{http.MethodGet, "/api/github/status", "", http.StatusNotFound},
				{http.MethodGet, "/api/github/repos", "", http.StatusNotFound},
				{http.MethodGet, "/api/github/repos/acme/api/branches", "", http.StatusNotFound},
				{http.MethodGet, "/api/integrations/github/repos", "", http.StatusNotFound},
				{http.MethodPost, "/api/integrations/github/connect", "{}", http.StatusNotFound},
				{http.MethodPost, "/api/git-hosts/tokens", `{"host":"gitlab.example.com","token":"glpat-0123456789"}`, http.StatusBadRequest},
				{http.MethodPost, "/api/connectors", `{"kind":"github","botId":"b","github":{"repos":["acme/api"]}}`, http.StatusNotFound},
				{http.MethodGet, "/api/projects/" + proj + "/github-issues", "", http.StatusBadGateway},
			} {
				if rec := f.call(c.method, c.path, ada, c.body); rec.Code != c.code {
					t.Errorf("%s %s: %d, want %d: %s", c.method, c.path, rec.Code, c.code, rec.Body)
				}
			}
			var page GitHubIntegration
			if code := f.read("/api/integrations/github", f.ada, &page); code != http.StatusOK || page.AppConfigured || page.Account != nil {
				t.Errorf("the page of GitHub: %d %+v", code, page)
			}
			for _, path := range []string{"/prs", "/overview", "/file?path=README.md", "/files"} {
				if rec := f.call(http.MethodGet, "/api/projects/"+proj+path, ada, ""); strings.Contains(rec.Body.String(), "Connect GitHub") || strings.Contains(rec.Body.String(), "Private") {
					t.Errorf("%s: %s", path, rec.Body)
				}
			}
			if got := len(f.gh.Calls()); got != before {
				t.Errorf("GitHub was asked %d times: %v", got-before, f.gh.Calls()[before:])
			}
			if h.took("access") != 0 {
				t.Errorf("the provider was asked about somebody else's repository: %v", h.calls)
			}
			if turn.PullRequestUpdatesOn() {
				t.Error("its pull requests are still watched")
			}
		})
	}
}

// An address that isn't on the provider: on the person's own computer their git does it, everywhere else only what is public.
// Nobody is sent to a page that isn't there.
func TestAnAddressThatIsNotOnTheProvider(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "open/tool") && r.Header.Get("Authorization") == "" {
			gitRefsAnswer(w)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer host.Close()
	f, h := onServerAt(t, "example", host.URL)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	private, err := f.preflight("https://github.com/acme/api.git", cloud)
	if err != nil || private.Usable || private.Token != "" || private.Button != nil || strings.Contains(private.Message, "Settings") ||
		private.Message != "acme/api isn't public, and this server has no access to github.com. Work on it on your own computer" {
		t.Errorf("private in the cloud: %+v, %v", private, err)
	}
	if public, err := f.preflight("https://github.com/open/tool.git", cloud); err != nil || !public.Usable || public.Token != "" {
		t.Errorf("public in the cloud: %+v, %v", public, err)
	}
	if own, err := f.preflight("https://github.com/acme/api.git", f.ownComputer(f.ada)); err != nil || !own.OwnComputer || !own.Usable || own.Token != "" {
		t.Errorf("on her own computer: %+v, %v", own, err)
	}
	if h.took("access") != 0 {
		t.Errorf("the provider was asked: %v", h.calls)
	}
}

// A project whose address isn't on the provider is a folder on one computer: nobody can add one for the cloud, and one that is
// there runs only where its folder is.
func TestAnAddressElsewhereMakesAFolder(t *testing.T) {
	f := newGitFolders(t)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: githost.ProviderNone, GitHub: f.srv.github, Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	before := len(f.gh.Calls())
	mine := f.read(f.as(f.ada, "POST", "/api/projects/scoped", map[string]any{"name": "mine", "targetId": f.mac(f.ada), "cwd": f.folder("mine", gitHubPrivate), "scope": "personal"}), http.StatusCreated)
	if !mine.LocalFolder || mine.RepoURL != "" || mine.OnlyUserID != f.ada || mine.RunsOn.Cloud || mine.GitCheck == nil || mine.GitCheck.Message != "This server works with no Git host" {
		t.Errorf("her folder: local %t, %q, only for %q, runs on %+v, check %+v", mine.LocalFolder, mine.RepoURL, mine.OnlyUserID, mine.RunsOn, mine.GitCheck)
	}
	if rec := f.as(f.ada, "POST", "/api/projects/scoped", map[string]any{"name": "repo", "repoUrl": gitHubPublic, "scope": "personal"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no code provider") {
		t.Errorf("a repository without a computer: %d %s", rec.Code, rec.Body)
	}
	old, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: f.mac(f.ada), Name: "old", Cwd: f.folder("old", gitHubPrivate), RepoURL: gitHubPrivate, CreatedByUserID: f.ada})
	if err != nil {
		t.Fatal(err)
	}
	got := f.read(f.as(f.ada, "GET", "/api/projects/"+old.ID, nil), http.StatusOK)
	if !got.LocalFolder || got.RepoURL != gitHubPrivate || got.RunsOn.Cloud || got.RunsOn.AnyDevice || got.RunsOn.Devices[0] != f.mac(f.ada) {
		t.Errorf("one from before: local %t, %q, runs on %+v", got.LocalFolder, got.RepoURL, got.RunsOn)
	}
	if rec := f.as(f.ada, "POST", "/api/threads", map[string]any{"projectId": old.ID, "runOn": "cloud"}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), errCodeDeviceOnly) {
		t.Errorf("a thread in the cloud: %d %s", rec.Code, rec.Body)
	}
	if n := len(f.gh.Calls()); n != before {
		t.Errorf("GitHub was asked %d times", n-before)
	}
}

func TestWhichProvidersAServerKnows(t *testing.T) {
	hosts := []githost.Host{&madeUpHost{t: t}}
	for _, id := range []string{"", "github", "example", "none"} {
		if err := githost.CheckProvider(id, "example"); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
	if err := githost.CheckProvider("exmaple", "example"); err == nil || !strings.Contains(err.Error(), "github, example, none") {
		t.Errorf("a typo: %v", err)
	}
	if reg := githost.NewRegistry(githost.RegistryOptions{Provider: "exmaple", Hosts: hosts}); reg.Provider() != nil || reg.HasGitHub() {
		t.Error("a typo became a provider")
	}
}
