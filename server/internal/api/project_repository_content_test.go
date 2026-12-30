package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// contentReads are the three ways to read a project's repository.
func contentReads(project string) map[string]string {
	return map[string]string{"overview": "/api/projects/" + project + "/overview", "file": "/api/projects/" + project + "/file?path=notes.txt", "files": "/api/projects/" + project + "/files"}
}

// inApp is a session of the web app: the command line is shown no repository.
func (f *gitPeople) inApp(userID string) string { return f.signedIn(userID, "web") }

// forgeWithContents is forge with a README, commits and files. It gives more than it was asked for.
type forgeWithContents struct {
	*forge
	asked []string // who, for contents
}

func (h *forgeWithContents) Provider(_ context.Context, _ githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	return ref, forgeContents{forgeProvider{madeUpProvider{}, h.forge}, h}, nil
}

type forgeContents struct {
	forgeProvider
	c *forgeWithContents
}

func (p forgeContents) note(a githost.AuthContext) {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p.c.asked = append(p.c.asked, a.ActingUserID)
	if !a.Confirmed || !a.SignIn.InApp() {
		p.c.asked = append(p.c.asked, fmt.Sprintf("confirmed %v, sign-in %q", a.Confirmed, a.SignIn))
	}
}

func (p forgeContents) Overview(_ context.Context, _ githost.RepoRef, a githost.AuthContext, _ githost.OverviewQuery) (githost.Overview, error) {
	p.note(a)
	return githost.Overview{Branch: "main", ReadmePath: "README.md", Readme: []byte("# Private readme" + strings.Repeat(".", maxProjectReadmeBytes)),
		Commits: slices.Repeat([]githost.Commit{{SHA: "0123456789", Subject: "Private commit", AuthorName: "Ada"}}, 200)}, nil
}
func (p forgeContents) File(_ context.Context, _ githost.RepoRef, a githost.AuthContext, _, path string, _ int) (githost.File, error) {
	p.note(a)
	switch path {
	case "notes.txt":
	case "film.mov":
		return githost.File{}, fmt.Errorf("team/app: %w", githost.ErrFileTooLarge)
	default:
		return githost.File{}, githost.ErrNoSuchFile
	}
	return githost.File{Content: []byte("Private notes" + strings.Repeat(".", maxProjectFileBytes)), Size: 1 << 30}, nil
}
func (p forgeContents) Files(_ context.Context, _ githost.RepoRef, a githost.AuthContext, _, _ string, _ int) ([]githost.FileEntry, error) {
	p.note(a)
	return slices.Repeat([]githost.FileEntry{{Path: "private/notes.txt"}}, 5000), nil
}

func onForgeWithContents(t *testing.T) (*gitPeople, *forgeWithContents) {
	t.Helper()
	f := newGitPeople(t)
	h := &forgeWithContents{forge: f.onForge(gitLabStub)}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "forge", Hosts: []githost.Host{h}, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	return f, h
}

// saysNothing: an answer has nothing of the repository.
func saysNothing(body string) bool {
	low := strings.ToLower(body)
	return !strings.Contains(low, "private readme") && !strings.Contains(low, "private commit") && !strings.Contains(low, "private notes") && !strings.Contains(low, "private/")
}

// A project without a computer shows its README, commits and files from the server's Git host, to those who can see them there.
// What a host answers is cut to what was asked.
func TestAProjectIsReadWithoutACheckout(t *testing.T) {
	f, h := onForgeWithContents(t)
	proj := f.project(forgePrivate)
	rec := f.call("GET", contentReads(proj)["overview"], f.inApp(f.ada), "")
	var ov protocol.ProjectOverview
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil || !strings.HasPrefix(ov.ReadmeContent, "# Private readme") || len(ov.ReadmeContent) != maxProjectReadmeBytes || ov.ReadmePath != "README.md" ||
		ov.Branch != "main" || ov.Error != "" || ov.RemoteURL != "https://forge.example.com/team/app" || len(ov.Commits) != 20 || ov.Commits[0].Subject != "Private commit" || ov.Commits[0].ShortHash != "0123456" {
		t.Errorf("overview: %d %.600s", rec.Code, rec.Body)
	}
	var file protocol.ProjectFileContent
	rec = f.call("GET", contentReads(proj)["file"], f.inApp(f.ada), "")
	if err := json.Unmarshal(rec.Body.Bytes(), &file); err != nil || !strings.HasPrefix(file.Content, "Private notes") || len(file.Content) != maxProjectFileBytes || !file.Truncated {
		t.Errorf("file: %d %.300s", rec.Code, rec.Body)
	}
	if rec := f.call("GET", "/api/projects/"+proj+"/file?path=gone.txt", f.inApp(f.ada), ""); rec.Code != http.StatusNotFound {
		t.Errorf("a file that isn't there: %d %s", rec.Code, rec.Body)
	}
	if rec := f.call("GET", "/api/projects/"+proj+"/file?path=film.mov", f.signedIn(f.ada, "desktop"), ""); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "This file is too large to show here") {
		t.Errorf("a file that is too large: %d %s", rec.Code, rec.Body)
	}
	var files []protocol.TargetFileEntry
	rec = f.call("GET", contentReads(proj)["files"]+"?limit=7", f.inApp(f.ada), "")
	if err := json.Unmarshal(rec.Body.Bytes(), &files); err != nil || len(files) != 7 || files[0].Name != "notes.txt" || files[0].Path != "private/notes.txt" {
		t.Errorf("files: %d %.300s", rec.Code, rec.Body)
	}
	if slices.ContainsFunc(h.asked, func(who string) bool { return who != f.ada }) || len(h.asked) != 5 {
		t.Errorf("asked for %v", h.asked)
	}
}

// Nobody gets anything of a repository through this who can't read it themself, and no agent and no API key does, on GitHub as
// on a host of the build. The host isn't even asked for contents.
func TestWhoReadsNothingOfARepository(t *testing.T) {
	for host, start := range map[string]func(t *testing.T) (*gitPeople, string, func() int){
		"a host of the build": func(t *testing.T) (*gitPeople, string, func() int) {
			f, h := onForgeWithContents(t)
			return f, f.project(forgePrivate), func() int { return len(h.asked) }
		},
		"GitHub": func(t *testing.T) (*gitPeople, string, func() int) {
			f := newGitPeople(t)
			return f, f.project(gitHubPrivate), func() int {
				n := 0
				for _, c := range f.gh.Calls() {
					if strings.Contains(c, "/readme") || strings.Contains(c, "/contents/") || strings.Contains(c, "/commits") || strings.Contains(c, "/git/trees") {
						n++
					}
				}
				return n
			}
		},
	} {
		t.Run(host, func(t *testing.T) {
			f, proj, contents := start(t)
			key, err := f.authSvc.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.ws, UserID: f.ada, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}, auth.CreateAPIKeyInput{Name: "k", Scopes: []auth.Scope{auth.ScopeAll}})
			if err != nil {
				t.Fatal(err)
			}
			for who, token := range map[string]string{
				"dan, never connected": f.inApp(f.dan), "eve, no access": f.inApp(f.eve),
				"ada's agent": f.liveTurn(proj, f.ada, f.ada, nil).token, "ada's API key": key.Secret, "ada's command line": f.session(f.ada), "nobody": "",
			} {
				for name, path := range contentReads(proj) {
					if rec := f.call("GET", path, token, ""); !saysNothing(rec.Body.String()) || rec.Code == http.StatusOK && name != "overview" {
						t.Errorf("%s, %s: %d %.300s", who, name, rec.Code, rec.Body)
					}
				}
			}
			if n := contents(); n != 0 {
				t.Errorf("the host was asked for contents %d times", n)
			}
			if rec := f.call("GET", contentReads(proj)["overview"], f.inApp(f.ada), ""); saysNothing(rec.Body.String()) || contents() == 0 {
				t.Errorf("setup: ada reads nothing: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// An agent on a computer can call with its person's sign-in, and names its thread then: the server's own computer, or a paired one.
func TestAnAgentWithItsPersonsSignInReadsNoRepository(t *testing.T) {
	for mode, token := range map[string]func(f *gitPeople) string{
		"local": func(f *gitPeople) string { return f.secret },
		"jwt":   func(f *gitPeople) string { return f.session(f.ada) },
	} {
		t.Run(mode, func(t *testing.T) {
			f := newGitPeopleMode(t, mode)
			proj := f.project(gitHubPrivate)
			agent := f.liveTurn(proj, f.ada, f.ada, nil)
			for name, path := range contentReads(proj) {
				rec := f.callWith("GET", path, map[string]string{"Authorization": "Bearer " + token(f), ActingThreadHeader: agent.thread}, "")
				if !saysNothing(rec.Body.String()) || !strings.Contains(rec.Body.String(), "only shown in the web and the desktop app") {
					t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
				}
			}
		})
	}
}

// Why nothing is there: a silent host isn't missing access, and an address elsewhere or a host that can't do it is read from a
// checkout only.
func TestWhyARepositoryCantBeRead(t *testing.T) {
	f := newGitPeople(t)
	silent := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
	proj := f.project(forgePrivate)
	reads := func(what, person, says string, overview, other int) {
		t.Helper()
		for name, path := range contentReads(proj) {
			want := other
			if name == "overview" {
				want = overview
			}
			if rec := f.call("GET", path, f.inApp(person), ""); rec.Code != want || !strings.Contains(rec.Body.String(), says) || !saysNothing(rec.Body.String()) {
				t.Errorf("%s, %s: %d %s", what, name, rec.Code, rec.Body)
			}
		}
	}
	h := &forgeWithContents{forge: f.onForge(silent)}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "forge", Hosts: []githost.Host{h}, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	reads("silent", f.ada, "Forge didn't answer. Try again", http.StatusOK, http.StatusFailedDependency)
	f.onForge(gitLabStub)
	reads("no contents", f.ada, "only read from a checkout", http.StatusOK, http.StatusConflict)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{GitHub: f.srv.github, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	mustExecAPI(t, f.store, `UPDATE projects SET repo_url = $2 WHERE id = $1`, proj, gitHubPrivate)
	reads("GitHub, not connected", f.dan, "Connect GitHub to use acme/api", http.StatusOK, http.StatusConflict)
}

// readableHost is the made-up host with contents, but without a list of files.
type readableHost struct{ *madeUpHost }

func (h readableHost) Provider(ctx context.Context, a githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	ref, _, err := h.madeUpHost.Provider(ctx, a, ref)
	return ref, readableProvider{madeUpProvider{h.madeUpHost}}, err
}

type readableProvider struct{ madeUpProvider }

func (p readableProvider) Overview(_ context.Context, _ githost.RepoRef, a githost.AuthContext, q githost.OverviewQuery) (githost.Overview, error) {
	p.h.note("overview %s confirmed=%v", a.ActingUserID, a.Confirmed)
	return githost.Overview{Branch: "trunk", ReadmePath: "README", Readme: []byte("Made up"), Commits: []githost.Commit{{SHA: "abc", Subject: "Short"}}[:min(q.Commits, 1)]}, nil
}
func (p readableProvider) File(_ context.Context, _ githost.RepoRef, _ githost.AuthContext, _, path string, max int) (githost.File, error) {
	if path != "notes.txt" {
		return githost.File{}, githost.ErrNoSuchFile
	}
	return githost.File{Content: []byte("Made-up notes"), Size: 13}, nil
}

func TestAnAddedHostShowsItsContents(t *testing.T) {
	f, h := withMadeUpHost(t)
	proj := f.project(madeUpRepo)
	for name, path := range contentReads(proj) { // a host that can't do it says so
		if rec := f.call("GET", path, f.inApp(f.ada), ""); !strings.Contains(rec.Body.String(), "only read from a checkout") {
			t.Errorf("%s, without contents: %d %s", name, rec.Code, rec.Body)
		}
	}
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "example", Hosts: []githost.Host{readableHost{h}}, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	for path, want := range map[string]string{
		contentReads(proj)["overview"]:                       `"readmeContent":"Made up"`,
		contentReads(proj)["overview"] + "?summaryOnly=true": `"readmeExcerpt":"Made up"`,
		contentReads(proj)["file"]:                           "Made-up notes",
		contentReads(proj)["files"]:                          "only read from a checkout",
	} {
		if rec := f.call("GET", path, f.inApp(f.ada), ""); !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if rec := f.call("GET", path, f.inApp(f.bob), ""); strings.Contains(rec.Body.String(), "Made") && !strings.Contains(rec.Body.String(), "Connect Example Code") {
			t.Errorf("%s as bob: %d %s", path, rec.Code, rec.Body)
		}
	}
	if h.took("overview "+f.ada+" confirmed=true") != 2 || h.took("overview "+f.bob) != 0 {
		t.Errorf("asked: %v", h.calls)
	}
}

// Somebody else's computer, or one that is away, stays the reason when the Git host can't help either.
func TestAnAwayComputerStaysTheReason(t *testing.T) {
	f, _ := onForgeWithContents(t)
	proj := f.project(forgePrivate)
	mustExecAPI(t, f.store, `UPDATE projects SET target_id = $2, cwd = '/x' WHERE id = $1`, proj, f.target)
	agent := f.liveTurn(proj, f.ada, f.ada, nil).token
	for name, path := range contentReads(proj) {
		if rec := f.call("GET", path, f.inApp(f.bob), ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "node_unavailable") {
			t.Errorf("%s as bob: %d %s", name, rec.Code, rec.Body)
		}
		if rec := f.call("GET", path, f.inApp(f.ada), ""); rec.Code != http.StatusOK || saysNothing(rec.Body.String()) {
			t.Errorf("%s as ada: %d %.300s", name, rec.Code, rec.Body)
		}
		if rec := f.call("GET", path, agent, ""); !saysNothing(rec.Body.String()) {
			t.Errorf("%s as ada's agent: %d %.300s", name, rec.Code, rec.Body)
		}
	}
}

// A project that is a folder is never read from a Git host, whatever its address says.
func TestAFolderIsReadFromItsComputerOnly(t *testing.T) {
	f, h := onForgeWithContents(t)
	proj := f.project("https://git.example.com/team/app.git")
	for name, path := range contentReads(proj) {
		if rec := f.call("GET", path, f.inApp(f.ada), ""); !strings.Contains(rec.Body.String(), folderGone) || rec.Code == http.StatusOK && name != "overview" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if len(h.asked) != 0 {
		t.Errorf("asked for %v", h.asked)
	}
}

// GitHub gives a file of more than 1 MB by its size alone. It isn't an empty file, and trying again doesn't help.
func TestALargeFileOnGitHub(t *testing.T) {
	f := newGitPeople(t)
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/big", Private: true, Files: map[string]string{"big.txt": strings.Repeat("x", 1<<20+1), "empty.txt": ""}, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Read}})
	proj := f.project("https://github.com/acme/big.git")
	if rec := f.call("GET", "/api/projects/"+proj+"/file?path=big.txt", f.inApp(f.ada), ""); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "too large to show") {
		t.Errorf("a large one: %d %s", rec.Code, rec.Body)
	}
	if rec := f.call("GET", "/api/projects/"+proj+"/file?path=empty.txt", f.inApp(f.ada), ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"size":0`) {
		t.Errorf("an empty one: %d %s", rec.Code, rec.Body)
	}
}

// refusing has contents, and says for each of them that the person lost the access meanwhile.
type refusing struct{ *forgeWithContents }

func (h refusing) Provider(_ context.Context, _ githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	return ref, refusingContents{forgeProvider{madeUpProvider{}, h.forge}}, nil
}

type refusingContents struct{ forgeProvider }

func (p refusingContents) no(ref githost.RepoRef, a githost.AuthContext) error {
	out := githost.AccessRequest{AuthContext: a, Ref: ref}.Answer()
	out.State = githost.AccessReconnect
	return &githost.AccessError{Access: out}
}
func (p refusingContents) Overview(_ context.Context, ref githost.RepoRef, a githost.AuthContext, _ githost.OverviewQuery) (githost.Overview, error) {
	return githost.Overview{}, p.no(ref, a)
}
func (p refusingContents) File(_ context.Context, ref githost.RepoRef, a githost.AuthContext, _, _ string, _ int) (githost.File, error) {
	return githost.File{}, p.no(ref, a)
}
func (p refusingContents) Files(_ context.Context, ref githost.RepoRef, a githost.AuthContext, _, _ string, _ int) ([]githost.FileEntry, error) {
	return nil, p.no(ref, a)
}

// A host can refuse the contents after all. Then people read about their own host.
func TestAHostThatRefusesContentsIsNamed(t *testing.T) {
	f, h := onForgeWithContents(t)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "forge", Hosts: []githost.Host{refusing{h}}, Policy: githost.DialPolicy{AllowAllForTests: true}}))
	proj := f.project(forgePrivate)
	for name, path := range contentReads(proj) {
		rec := f.call(http.MethodGet, path, f.inApp(f.ada), "")
		if !strings.Contains(rec.Body.String(), "Forge") {
			t.Errorf("%s: the answer doesn't name the server's own host or where to connect it", name)
		}
	}
}

// GitHub doesn't answer the question about access: a computer that is away, or somebody else's, stays the reason, as before
// and as in the overview.
func TestTheComputerStaysTheReasonWhenGitHubIsSilent(t *testing.T) {
	f := newGitPeople(t)
	away, his := f.project(gitHubPrivate), f.project(gitHubPrivate)
	mustExecAPI(t, f.store, `UPDATE projects SET target_id = $2, cwd = '/x' WHERE id = $1`, away, f.target)
	mustExecAPI(t, f.store, `UPDATE projects SET target_id = $2, cwd = '/x' WHERE id = $1`, his, f.ownComputer(f.bob).ID)
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/applications/") {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		return false
	})
	for name, path := range contentReads(away) {
		if rec := f.call(http.MethodGet, path, f.inApp(f.ada), ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "node_unavailable") {
			t.Errorf("away, %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	for name, path := range contentReads(his) {
		if rec := f.call(http.MethodGet, path, f.inApp(f.ada), ""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "teammate_device") {
			t.Errorf("bob's computer, %s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// GitHub limits requests: the project is still a Git repository. The page says "This directory is not a git repository" for
// isGitRepo false.
func TestAProjectStaysARepositoryWhenGitHubFails(t *testing.T) {
	f := newGitPeople(t)
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		return false
	})
	if rec := f.call(http.MethodGet, contentReads(f.project(gitHubPrivate))["overview"], f.inApp(f.ada), ""); !strings.Contains(rec.Body.String(), `"isGitRepo":true`) || !strings.Contains(rec.Body.String(), "limiting requests") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

// Projects from before addresses were checked can have GitHub's short ones. They are no folders.
func TestOldSpellingsOfAnAddress(t *testing.T) {
	f := newGitPeople(t)
	for _, address := range []string{"acme/api", "http://github.com/acme/api.git", "https://ada@github.com/acme/api.git", "git@github.com:acme/api.git"} {
		if rec := f.call(http.MethodGet, contentReads(f.project(address))["overview"], f.inApp(f.ada), ""); !strings.Contains(rec.Body.String(), "# Private readme") {
			t.Errorf("%s: %d %s", address, rec.Code, rec.Body)
		}
	}
}

// Without the GitHub App git can still clone a public repository, and nothing else reads it.
func TestAPublicRepositoryWithoutTheApp(t *testing.T) {
	f := newGitPeople(t)
	git := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { gitRefsAnswer(w) }))
	t.Cleanup(git.Close)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Policy: githost.DialPolicy{AllowAllForTests: true}, BaseURL: func(string) string { return git.URL }}))
	f.srv.github = nil
	proj := f.project(gitHubPublic)
	for name, path := range contentReads(proj) {
		if rec := f.call(http.MethodGet, path, f.inApp(f.ada), ""); !strings.Contains(rec.Body.String(), "only read from a checkout") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// A repository without a commit is no failure: the page says that there are none.
func TestAnEmptyRepositoryOnGitHub(t *testing.T) {
	f := newGitPeople(t)
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/commits") && !strings.HasSuffix(r.URL.Path, "/readme") {
			return false
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"Git Repository is empty."}`))
		return true
	})
	overview := contentReads(f.project(gitHubPrivate))["overview"]
	for _, path := range []string{overview, overview + "?summaryOnly=true"} {
		rec := f.call(http.MethodGet, path, f.inApp(f.ada), "")
		if body := rec.Body.String(); !strings.Contains(body, `"isGitRepo":true`) || !strings.Contains(body, `"commits":[]`) || strings.Contains(body, `"error"`) {
			t.Errorf("%s: %d %s", path, rec.Code, body)
		}
	}
}
