package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
)

const publicRepo = "https://github.com/open/tool.git"

// askedBy counts the requests to GitHub's REST API for repositories by who asked, and lets answer replace GitHub's own answer.
type askedBy struct {
	mu     sync.Mutex
	paths  []string
	answer func(w http.ResponseWriter, r *http.Request, who string) bool
}

func (a *askedBy) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.paths
	a.paths = nil
	return out
}

func (f *gitPeople) watchGitHub() *askedBy {
	a := &askedBy{}
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/repos/") {
			return false
		}
		who, token := "nobody", strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if strings.HasPrefix(token, "ghs_") {
			who = "app"
		} else if token != "" {
			who = f.gh.Owner(token)
		}
		a.mu.Lock()
		a.paths = append(a.paths, who+" "+strings.TrimPrefix(r.URL.Path, "/repos/"))
		answer := a.answer
		a.mu.Unlock()
		return answer != nil && answer(w, r, who)
	})
	return a
}

func limitedFor(d time.Duration) func(http.ResponseWriter, *http.Request, string) bool {
	return func(w http.ResponseWriter, _ *http.Request, _ string) bool {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(d).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded for 203.0.113.7."}`))
		return true
	}
}

func pullAt(head string, checks ...map[string]any) githubstub.PullDiff {
	file := changed("a.go", "modified", "@@ "+head, 1, 1)
	file["contents_url"] = "https://api.github.com/repos/acme/api/contents/a.go?ref=" + head
	return githubstub.PullDiff{State: "open", HeadSHA: head, Title: "Open tool", Files: []map[string]any{file}, CheckRuns: checks}
}

// GitHub refuses, is silent or knows nothing: the status is one that Cloudflare passes on, and the text says why, until when, and
// what helps.
func TestWhatAGitHostRefusesArrives(t *testing.T) {
	f := newGitPeople(t)
	f.gh.SetPullDiff("open/tool", 7, pullAt("abc"))
	asked := f.watchGitHub()
	proj := f.project(publicRepo)
	dans, adas := f.captain(proj, f.dan).token, f.captain(proj, f.ada).token
	status := func(code int, header, value, body string) func(http.ResponseWriter, *http.Request, string) bool {
		return func(w http.ResponseWriter, _ *http.Request, _ string) bool {
			if header != "" {
				w.Header().Set(header, value)
			}
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
			return true
		}
	}
	for _, c := range []struct {
		name, token string
		answer      func(http.ResponseWriter, *http.Request, string) bool
		status      int
		says        string // regexp
		least, most int    // Retry-After
	}{
		{"limited, without an account", dans, limitedFor(9 * time.Minute), 429, `^GitHub's limit for people without a connected account is used up until \d\d:\d\d UTC \(in (9|10) minutes\)\. Connect GitHub: Settings → Integrations → GitHub$`, 500, 541},
		{"limited, with an account", adas, limitedFor(30 * time.Second), 429, `^GitHub takes no more requests until \d\d:\d\d UTC \(in a minute\)\. Try again then$`, 20, 31},
		{"limited, for how long isn't said", adas, status(403, "", "", `{"message":"You have exceeded a secondary rate limit."}`), 429, `^GitHub is limiting requests right now\. Try again in a few minutes$`, 60, 60},
		{"limited, 429", dans, status(429, "Retry-After", "120", ""), 429, `used up until .* \(in 2 minutes\)\. Connect GitHub`, 118, 120},
		{"down", dans, status(503, "", "", "<html>"), 424, `^GitHub didn't answer\. Try again$`, 0, 0},
		{"no connection", dans, func(w http.ResponseWriter, _ *http.Request, _ string) bool {
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = c.Close()
			}
			return true
		}, 424, `^GitHub didn't answer\. Try again$`, 0, 0},
		{"404", dans, status(404, "", "", `{"message":"Not Found"}`), 404, `^open/tool has no pull request #7$`, 0, 0},
	} {
		asked.mu.Lock()
		asked.answer = c.answer
		asked.mu.Unlock()
		rec := f.call("GET", "/api/git-hosts/pulls/7", c.token, "")
		var out struct {
			Error             string
			RetryAfterSeconds int
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		after, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
		if rec.Code != c.status || !regexp.MustCompile(c.says).MatchString(out.Error) || after < c.least || after > c.most || out.RetryAfterSeconds != after {
			t.Errorf("%s: %d, Retry-After %d, %s", c.name, rec.Code, after, rec.Body)
		}
	}
}

// Every other route that asks GitHub for a person passes a limit and a silence on too.
func TestNoRouteHidesWhatGitHubSaid(t *testing.T) {
	f := newGitPeople(t)
	proj := f.project(gitHubPrivate)
	limited := true
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/login/") {
			return false
		}
		if limited {
			return limitedFor(5*time.Minute)(w, r, "")
		}
		w.WriteHeader(http.StatusBadGateway)
		return true
	})
	turn := f.liveTurn(proj, f.ada, f.ada, nil).token
	for _, limited = range []bool{true, false} {
		want, says := http.StatusFailedDependency, "answer"
		if limited {
			want, says = http.StatusTooManyRequests, "takes no more requests until"
		}
		for _, c := range []struct{ method, path, as, body string }{
			{"GET", "/api/projects/" + proj + "/file?path=README.md", f.inApp(f.ada), ""},
			{"GET", "/api/projects/" + proj + "/files", f.inApp(f.ada), ""},
			{"GET", "/api/projects/" + proj + "/github-issues", f.session(f.ada), ""},
			{"POST", "/api/issues/import-github", f.session(f.ada), `{"projectId":"` + proj + `"}`},
			{"GET", "/api/github/repos", f.session(f.ada), ""},
			{"GET", "/api/github/repos/acme/api/branches", f.session(f.ada), ""},
			{"GET", "/api/integrations/github/repos", f.session(f.ada), ""},
			{"POST", "/api/integrations/github/sync", f.session(f.ada), ""},
			{"POST", "/api/github/pulls", turn, `{"head":"feat/x","base":"main","title":"x"}`},
			{"POST", "/api/git-hosts/pulls/1/merge", turn, `{}`},
			{"GET", "/api/git-hosts/pulls/1", turn, ""},
			{"POST", "/api/github/credential", turn, `{"repo":"acme/api","action":"read"}`},
			{"POST", "/api/projects", f.session(f.ada), `{"name":"n","targetId":"cloud","clone":true,"repoUrl":"` + gitHubPrivate + `"}`},
		} {
			rec := f.call(c.method, c.path, c.as, c.body)
			if rec.Code != want || !strings.Contains(rec.Body.String(), says) || limited != (rec.Header().Get("Retry-After") != "") {
				t.Errorf("limited %v, %s %s: %d %s", limited, c.method, c.path, rec.Code, rec.Body)
			}
		}
	}
}

// A 502 or 504 of ours never reaches anybody behind Cloudflare.
func TestNoGitHostAnswerIsABadGateway(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 100 {
		t.Fatal(len(files), err)
	}
	host := regexp.MustCompile(`Status(BadGateway|GatewayTimeout).*("(github|git_host|repo_unreadable|clone_failed)|about\.Code)`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if at := host.Find(text); at != nil {
			t.Errorf("%s: %s: use writeGitHostFailure", name, at)
		}
	}
}

// GitHub counts requests per account: the person's own goes first, then the App's, and nobody's only when there is neither.
func TestWhoAsksForAPublicRepository(t *testing.T) {
	f := newGitPeople(t)
	f.gh.SetPullDiff("open/tool", 7, pullAt("abc"))
	asked := f.watchGitHub()
	proj := f.project(publicRepo)
	only := func(who, by string, token string) {
		t.Helper()
		asked.take()
		if _, status, body := f.readPull(token, "7"); status != http.StatusOK {
			t.Fatalf("%s: %d %s", who, status, body)
		}
		paths := asked.take()
		for _, p := range paths {
			if !strings.HasPrefix(p, by+" ") {
				t.Errorf("%s: asked as %s, want %s", who, p, by)
			}
		}
		if len(paths) == 0 {
			t.Errorf("%s: nothing was asked", who)
		}
	}
	only("ada, the App isn't on open", "ada-gh", f.captain(proj, f.ada).token)
	only("dan, no App in the workspace", "nobody", f.captain(proj, f.dan).token)
	f.noAppToken()

	if err := f.store.UpsertGitHubInstallation(f.ctx, db.GitHubInstallationRow{InstallationID: 7, WorkspaceID: f.ws, AccountLogin: "acme", AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	only("dan, with the App in the workspace", "app", f.captain(proj, f.dan).token)

	// The App never opens a private repository for somebody.
	f.gh.SetPullDiff("acme/api", 7, pullAt("def"))
	asked.take()
	private := f.captain(f.project(gitHubPrivate), f.dan)
	if _, status, body := f.readPull(private.token, "7"); status != http.StatusConflict || strings.Contains(body, "def") {
		t.Errorf("dan, a private repository: %d %s", status, body)
	}
	if paths := asked.take(); strings.Contains(strings.Join(paths, "\n"), "acme/api") {
		t.Errorf("asked %v", paths)
	}

	// An App that is refused is no reason to fail.
	asked.mu.Lock()
	asked.answer = func(w http.ResponseWriter, r *http.Request, who string) bool {
		if who == "nobody" || !strings.Contains(r.URL.Path, "/pulls/") {
			return false
		}
		w.WriteHeader(http.StatusForbidden)
		return true
	}
	asked.mu.Unlock()
	for _, person := range []string{f.dan, f.ada} {
		if _, status, body := f.readPull(f.captain(proj, person).token, "7"); status != http.StatusOK {
			t.Errorf("%s, account and App are refused: %d %s", person, status, body)
		}
	}
}

// The files of one head commit are read once for a person. Access and the newest commit are asked about every time.
func TestAPullRequestIsKeptForAWhile(t *testing.T) {
	f := newGitPeople(t)
	done := map[string]any{"name": "lint", "status": "completed", "conclusion": "success"}
	f.gh.SetPullDiff("acme/api", 7, pullAt("one", done))
	asked := f.watchGitHub()
	proj := f.project(gitHubPrivate)
	adas := f.captain(proj, f.ada).token
	reads := func(who, token, head string, files, checks int) {
		t.Helper()
		asked.take()
		got, status, body := f.readPull(token, "7")
		if status != http.StatusOK || got.Files[0].Patch != "@@ "+head {
			t.Fatalf("%s: %d %s", who, status, body)
		}
		all := strings.Join(asked.take(), "\n")
		if n := strings.Count(all, "/pulls/7/files"); n != files {
			t.Errorf("%s: asked %d times for the files, want %d", who, n, files)
		}
		if n := strings.Count(all, "/check-runs"); n != checks {
			t.Errorf("%s: asked %d times for the checks, want %d", who, n, checks)
		}
		if !strings.Contains(all, "/pulls/7\n") && !strings.HasSuffix(all, "/pulls/7") {
			t.Errorf("%s: the newest commit wasn't asked for: %s", who, all)
		}
	}
	reads("ada", adas, "one", 1, 1)
	if got, _, _ := f.readPull(adas, "7?stat=1"); got.Files[0].Patch != "" {
		t.Error("only the files")
	}
	reads("ada again, after a list without a diff", adas, "one", 0, 0)
	reads("bob, for himself", f.captain(proj, f.bob).token, "one", 1, 1)
	f.gh.SetPullDiff("acme/api", 7, pullAt("two", map[string]any{"name": "lint", "status": "in_progress"}))
	reads("a new commit", adas, "two", 1, 1)
	reads("a check that runs", adas, "two", 0, 1)

	// GitHub still lists the files of the commit before: they aren't kept for the new one.
	late := pullAt("two")
	late.HeadSHA = "three"
	f.gh.SetPullDiff("acme/api", 7, late)
	reads("right after a push", adas, "two", 1, 1)
	f.gh.SetPullDiff("acme/api", 7, pullAt("three"))
	reads("a moment later", adas, "three", 1, 1)

	// Who loses access gets nothing that was kept.
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"bob-gh": githubstub.Read}})
	if _, status, body := f.readPull(adas, "7"); status != http.StatusConflict || strings.Contains(body, "@@") {
		t.Errorf("ada lost access: %d %s", status, body)
	}
}

func TestLimitMessage(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 30, 0, time.UTC)
	for want, err := range map[string]error{
		"GitHub's limit for people without a connected account is used up until 09:10 UTC (in 9 minutes). Connect GitHub: Settings → Integrations → GitHub": &githubapp.APIError{Limited: true, Nobody: true, Until: now.Add(9 * time.Minute)},
		"GitHub's limit for people without a connected account is used up. Try again in a few minutes, or connect GitHub: Settings → Integrations → GitHub": fmt.Errorf("x: %w", &githubapp.APIError{Limited: true, Nobody: true}),
		"GitHub takes no more requests until 09:01 UTC (in a minute). Try again then":                                                                       &githubapp.APIError{Limited: true, Until: now.Add(10 * time.Second)},
		"GitHub is limiting requests right now. Try again in a few minutes":                                                                                 &githubapp.APIError{Limited: true, Until: now.Add(-time.Second)},
	} {
		if got := limitMessage("GitHub", err, now); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if gitHostLimits(errors.New("x")) {
		t.Error("not every error is a limit")
	}
}
