package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type pullAnswer struct {
	PullRequest   githost.ChangeRequest
	Repo, Code    string
	Files         []githost.ChangedFile
	FileCount     int
	Checks        []githost.Check
	ChecksUnknown bool
}

func (f *gitPeople) readPull(bearer, query string) (out pullAnswer, status int, body string) {
	f.t.Helper()
	rec := f.call("GET", "/api/git-hosts/pulls/"+query, bearer, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out, rec.Code, rec.Body.String()
}

func changed(path, status, patch string, plus, minus int) map[string]any {
	out := map[string]any{"filename": path, "status": status, "additions": plus, "deletions": minus}
	if patch != "" {
		out["patch"] = patch
	}
	return out
}

func (f *gitPeople) captain(projectID, person string) liveTurn {
	return f.liveTurn(projectID, person, person, func(th *protocol.Thread) { th.IsCaptain = true })
}

func (f *gitPeople) crewOf(captain liveTurn, projectID, person string) liveTurn {
	return f.liveTurn(projectID, person, person, func(th *protocol.Thread) { th.CaptainID = captain.thread })
}

// What a review needs of a pull request, in one answer.
func TestReadAPullRequest(t *testing.T) {
	f := newGitPeople(t)
	cap := f.captain(f.project(gitHubPrivate), f.ada)
	renamed := changed("new.go", "renamed", "", 0, 0)
	renamed["previous_filename"] = "old.go"
	d := githubstub.PullDiff{State: "open", HeadSHA: "abc", Title: "Limits", Files: []map[string]any{
		changed("a.go", "modified", "@@ -1 +1 @@\n-x\n+y", 1, 1), changed("logo.png", "added", "", 0, 0), renamed,
		changed("gone.go", "removed", "@@ -1 +0,0 @@\n-z", 0, 1), changed("huge.json", "modified", "", 9000, 1)},
		CheckRuns: []map[string]any{
			{"name": "lint", "status": "completed", "conclusion": "success", "html_url": "https://ci.test/1"},
			{"name": "test", "status": "in_progress", "conclusion": nil, "details_url": "https://ci.test/2"},
			{"name": "e2e", "status": "queued"}},
		Statuses: []map[string]any{{"context": "old/ci", "state": "pending", "target_url": "https://ci.test/3"}}}
	f.gh.SetPullDiff("acme/api", 7, d)

	got, status, body := f.readPull(cap.token, "7")
	if status != http.StatusOK || got.Repo != "acme/api" || got.PullRequest.State != "open" || got.PullRequest.ChecksState != "pending" || got.FileCount != 5 || got.ChecksUnknown {
		t.Fatalf("%d %s", status, body)
	}
	if want := "[{lint passed https://ci.test/1} {test running https://ci.test/2} {e2e queued } {old/ci running https://ci.test/3}]"; fmt.Sprint(got.Checks) != want {
		t.Errorf("checks %v, want %s", got.Checks, want)
	}
	for i, want := range []githost.ChangedFile{
		{Path: "a.go", Status: "modified", Additions: 1, Deletions: 1, Patch: "@@ -1 +1 @@\n-x\n+y"},
		{Path: "logo.png", Status: "added", NoPatch: "no_text"},
		{Path: "new.go", OldPath: "old.go", Status: "renamed", NoPatch: "no_text"},
		{Path: "gone.go", Status: "deleted", Deletions: 1, Patch: "@@ -1 +0,0 @@\n-z"},
		{Path: "huge.json", Status: "modified", Additions: 9000, Deletions: 1, NoPatch: "too_large"}} {
		if got.Files[i] != want {
			t.Errorf("file %d: %+v, want %+v", i, got.Files[i], want)
		}
	}
	if got, _, body := f.readPull(cap.token, "7?stat=1"); len(got.Files) != 5 || strings.Contains(body, "@@") {
		t.Errorf("only the files: %s", body)
	}
	if got, _, body := f.readPull(cap.token, "7?file=gone.go"); len(got.Files) != 5 || got.Files[0].Patch != "" || got.Files[3].Patch == "" {
		t.Errorf("one file: %s", body)
	}

	// Closed and merged ones are read too. A check that failed says so.
	d.State, d.CheckRuns = "closed", []map[string]any{{"name": "test", "status": "completed", "conclusion": "failure"}, {"name": "e2e", "status": "in_progress"}}
	f.gh.SetPullDiff("acme/api", 7, d)
	if got, status, body := f.readPull(cap.token, "7"); status != http.StatusOK || got.PullRequest.State != "closed" || got.PullRequest.ChecksState != "failing" || len(got.Files) != 5 {
		t.Errorf("closed: %d %s", status, body)
	}
	d.Merged = true
	f.gh.SetPullDiff("acme/api", 7, d)
	if got, _, body := f.readPull(cap.token, "7"); got.PullRequest.State != "merged" {
		t.Errorf("merged: %s", body)
	}

	// Checks that GitHub doesn't tell are not "no checks".
	d.ChecksAreRefused, d.Statuses = true, nil
	f.gh.SetPullDiff("acme/api", 7, d)
	if got, status, body := f.readPull(cap.token, "7"); status != http.StatusOK || !got.ChecksUnknown || got.PullRequest.ChecksState != "" {
		t.Errorf("checks are refused: %d %s", status, body)
	}
	if _, status, body := f.readPull(cap.token, "8"); status != http.StatusNotFound || !strings.Contains(body, "acme/api has no pull request #8") {
		t.Errorf("one that isn't there: %d %s", status, body)
	}
}

func TestAVeryLargePullRequest(t *testing.T) {
	f := newGitPeople(t)
	cap := f.captain(f.project(gitHubPrivate), f.ada)
	patch := "@@ -0,0 +1 @@\n+" + strings.Repeat("x", 30_000)
	d := githubstub.PullDiff{State: "open", HeadSHA: "abc", Count: 4000}
	for i := range 250 {
		d.Files = append(d.Files, changed(fmt.Sprintf("f%03d.txt", i), "added", patch, 1, 0))
	}
	for i := range 130 {
		d.CheckRuns = append(d.CheckRuns, map[string]any{"name": fmt.Sprint("c", i), "status": "completed", "conclusion": "success"})
	}
	f.gh.SetPullDiff("acme/api", 7, d)
	got, status, body := f.readPull(cap.token, "7")
	if status != http.StatusOK || len(got.Files) != 250 || got.FileCount != 4000 || len(got.Checks) != 130 || got.ChecksUnknown {
		t.Fatalf("%d, %d files of %d, %d checks", status, len(got.Files), got.FileCount, len(got.Checks))
	}
	if len(body) > maxDiffBytes+100_000 {
		t.Errorf("the answer has %d bytes", len(body))
	}
	for i, file := range got.Files {
		if file.Path != fmt.Sprintf("f%03d.txt", i) || (file.Patch == patch) == (file.NoPatch == "left_out") {
			t.Fatalf("file %d: %s, %d bytes, %q", i, file.Path, len(file.Patch), file.NoPatch)
		}
	}
	if last, _, _ := f.readPull(cap.token, "7?file=f249.txt"); got.Files[249].NoPatch != "left_out" || last.Files[249].Patch != patch {
		t.Error("a file that was left out can't be read by its name")
	}
}

// GitHub sends the patches of 100 files at once. When that is too much for one answer, they are read in smaller parts.
func TestAPageOfFilesThatIsTooLarge(t *testing.T) {
	f := newGitPeople(t)
	cap := f.captain(f.project(gitHubPrivate), f.ada)
	patch := "+" + strings.Repeat("x", 100_000)
	d := githubstub.PullDiff{State: "open", HeadSHA: "abc"}
	for i := range 120 {
		d.Files = append(d.Files, changed(fmt.Sprintf("f%03d.txt", i), "added", patch, 1, 0))
	}
	f.gh.SetPullDiff("acme/api", 7, d)
	for query, want := range map[string]int{"7": maxDiffBytes / len(patch), "7?stat=1": 0, "7?file=f099.txt": 1} {
		got, status, body := f.readPull(cap.token, query)
		if status != http.StatusOK || len(got.Files) != 120 {
			t.Fatalf("%s: %d, %d files, %.200s", query, status, len(got.Files), body)
		}
		whole := 0
		for i, file := range got.Files {
			if file.Path != fmt.Sprintf("f%03d.txt", i) {
				t.Fatalf("%s: file %d is %s", query, i, file.Path)
			}
			if file.Patch == patch {
				whole++
			}
		}
		if whole != want {
			t.Errorf("%s: %d files with their diff, want %d", query, whole, want)
		}
	}
}

// Nobody without access gets a line, and an agent only gets the repositories of its team, whoever it works for.
func TestWhoReadsAPullRequest(t *testing.T) {
	f := newGitPeople(t)
	api, web := f.project(gitHubPrivate), f.project("https://github.com/acme/web.git")
	for repo, title := range map[string]string{"acme/api": "Secret api", "acme/web": "Secret web", "open/tool": "Open tool"} {
		f.gh.SetPullDiff(repo, 7, githubstub.PullDiff{State: "open", HeadSHA: "sha-" + repo[:4] + repo[5:], Title: title, Files: []map[string]any{changed("a.go", "modified", "@@ secret @@", 1, 1)}})
	}
	refused := func(who, bearer, query string, want int) {
		t.Helper()
		if _, status, body := f.readPull(bearer, query); status != want || strings.Contains(strings.ToLower(body), "secret") {
			t.Errorf("%s, %s: %d %s", who, query, status, body)
		}
	}
	named := func(repo string) string { return "7?repo=" + url.QueryEscape(repo) }

	refused("eve, without access", f.session(f.eve), named("acme/api"), http.StatusConflict)
	refused("dan, not connected", f.session(f.dan), named("acme/api"), http.StatusConflict)
	refused("eve's captain", f.captain(api, f.eve).token, "7", http.StatusConflict)
	if got, status, body := f.readPull(f.session(f.bob), named(gitHubPrivate)); status != http.StatusOK || got.PullRequest.Title != "Secret api" {
		t.Errorf("bob can read it: %d %s", status, body)
	}

	// A diff is code: an API key gets the same answer as for the files of a project, also when it names a thread.
	for _, scopes := range [][]auth.Scope{{auth.ScopeRead}, {auth.ScopeAll}} {
		key, err := f.authSvc.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.ws, UserID: f.ada, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}, auth.CreateAPIKeyInput{Name: "k", Scopes: scopes})
		if err != nil {
			t.Fatal(err)
		}
		files, calls := f.call("GET", "/api/projects/"+api+"/file?path=secret.txt", key.Secret, ""), len(f.gh.Calls())
		for _, thread := range []string{"", f.captain(api, f.ada).thread} {
			rec := f.callWith("GET", "/api/git-hosts/pulls/"+named("acme/api"), map[string]string{"Authorization": "Bearer " + key.Secret, ActingThreadHeader: thread}, "")
			if rec.Code != http.StatusForbidden || rec.Code != files.Code || rec.Body.String() != files.Body.String() || len(f.gh.Calls()) != calls {
				t.Errorf("an API key with %v: %d %s, for a file %d %s", scopes, rec.Code, rec.Body, files.Code, files.Body)
			}
		}
	}
	if _, status, body := f.readPull(f.session(f.ada), named("acme/api")); status != http.StatusOK {
		t.Errorf("ada, signed in on the command line: %d %s", status, body)
	}

	// A captain with one repository. ada can read the other one, her captain has nothing to do with it.
	cap := f.captain(api, f.ada)
	refused("the captain", cap.token, named("acme/web"), http.StatusNotFound)
	refused("the captain", cap.token, "7?projectId="+web, http.StatusNotFound)
	calls := len(f.gh.Calls())
	_, _, there := f.readPull(cap.token, named("acme/web"))
	if _, _, not := f.readPull(cap.token, named("acme/nothing")); there != not || len(f.gh.Calls()) != calls {
		t.Errorf("a repository that is there says %s, another one %s, GitHub was asked %d times", there, not, len(f.gh.Calls())-calls)
	}
	refused("a public repository of no project", cap.token, named("open/tool"), http.StatusNotFound)

	// With crew on both, it says which.
	crew := f.crewOf(cap, web, f.ada)
	if _, status, body := f.readPull(cap.token, "7"); status != http.StatusBadRequest || !strings.Contains(body, "acme/api") || !strings.Contains(body, "acme/web") {
		t.Errorf("which one: %d %s", status, body)
	}
	for bearer, query := range map[string]string{cap.token: named("https://github.com/ACME/web"), crew.token: "7"} {
		if got, status, body := f.readPull(bearer, query); status != http.StatusOK || got.PullRequest.Title != "Secret web" {
			t.Errorf("%s: %d %s", query, status, body)
		}
	}
	if got, _, body := f.readPull(crew.token, named("acme/api")); got.PullRequest.Title != "Secret api" {
		t.Errorf("crew reads the captain's repository: %s", body)
	}
	// The captain's project has the same repository as this crew's, and other crew works elsewhere.
	for range 3 { // the order of the projects is by their random ids
		if got, status, body := f.readPull(f.crewOf(cap, f.project(gitHubPrivate), f.ada).token, "7"); status != http.StatusOK || got.PullRequest.Title != "Secret api" {
			t.Errorf("crew in a second project of one repository: %d %s", status, body)
		}
	}
	refused("a thread without a captain", f.liveTurn(web, f.ada, f.ada, nil).token, named("acme/api"), http.StatusNotFound)

	// A project of one person stays theirs, also for a captain that has crew in it.
	mine := f.project("https://github.com/open/tool.git")
	mustExecAPI(t, f.store, `UPDATE projects SET only_user_id = $2 WHERE id = $1`, mine, f.bob)
	f.crewOf(cap, mine, f.bob)
	refused("somebody's own project", cap.token, named("open/tool"), http.StatusNotFound)

	// What the workspace takes from a thread, the thread doesn't read.
	gstore := grants.NewStore(f.store, grants.StoreOptions{})
	gstore.RegisterConnector(grants.NewGitHubConnector(grants.NoHostGitHubResolver))
	if _, err := gstore.CreateGrant(f.ctx, f.ws, grants.CreateGrantInput{Connector: grants.ConnectorGitHub, PrincipalType: grants.PrincipalThread, PrincipalID: cap.thread,
		Resource: "repo:acme/web", Actions: []grants.Action{grants.ActionRead}}, "test", f.ada); err != nil {
		t.Fatal(err)
	}
	refused("a thread without the grant", cap.token, named("acme/api"), http.StatusForbidden)
	if _, status, body := f.readPull(cap.token, named("acme/web")); status != http.StatusOK {
		t.Errorf("with the grant: %d %s", status, body)
	}
	f.noAppToken()
}

type madeUpDiffs struct{ madeUpProvider }

func (p madeUpDiffs) ReadChangeRequest(_ context.Context, _ githost.RepoRef, a githost.AuthContext, n int) (githost.ChangeRequestDiff, error) {
	p.h.note("read %s %d write=%v", a.ActingUserID, n, a.Write)
	return githost.ChangeRequestDiff{ChangeRequest: p.pull(n), FileCount: 1, Files: []githost.ChangedFile{{Path: "a.go", Status: "added", Additions: 1, Patch: "+x"}}}, nil
}

// A host that a server adds answers for itself, and one that can't do it says so.
func TestAnAddedHostShowsAPullRequest(t *testing.T) {
	f, h := withMadeUpHost(t)
	proj := f.project(madeUpRepo)
	adas, bobs := f.captain(proj, f.ada), f.captain(proj, f.bob)
	if _, status, body := f.readPull(adas.token, "4"); status != http.StatusUnprocessableEntity || !strings.Contains(body, "git_host_unsupported") {
		t.Errorf("a host that can't: %d %s", status, body)
	}
	h.diffs = true
	for _, query := range []string{"4", "4?repo=team/app", "4?repo=" + url.QueryEscape("https://code.example.test/team/app")} {
		if got, status, body := f.readPull(adas.token, query); status != http.StatusOK || got.PullRequest.Number != 4 || got.Files[0].Patch != "+x" {
			t.Errorf("%s: %d %s", query, status, body)
		}
	}
	if h.took("read "+f.ada+" 4 write=false") != 3 {
		t.Errorf("asked %v", h.calls)
	}
	if _, status, body := f.readPull(bobs.token, "4"); status != http.StatusConflict || !strings.Contains(body, "Bob has to connect Example Code") || h.took("read "+f.bob) != 0 {
		t.Errorf("bob: %d %s", status, body)
	}
}
