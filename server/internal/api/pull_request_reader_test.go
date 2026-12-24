package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// watchedPull is a pull request as GitHub's GraphQL gives it. rollup "" = no checks.
func watchedPull(number int, state, rollup string, checks ...map[string]any) map[string]any {
	var roll any
	if rollup != "" {
		roll = map[string]any{"state": rollup, "contexts": map[string]any{"nodes": checks}}
	}
	sha := fmt.Sprintf("sha%d", number)
	return map[string]any{"number": number, "state": state, "title": "Add login", "headRefName": "feat/x", "headRefOid": sha, "baseRefName": "main",
		"mergeable": "MERGEABLE", "commits": map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"oid": sha, "statusCheckRollup": roll}}}}}
}

func pullURL(repo string, number int) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", repo, number)
}

// issueWithPR is an open issue of threadID with a linked pull request.
func (f *gitPeople) issueWithPR(threadID, url string) protocol.Issue {
	f.t.Helper()
	iss, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.ws, Title: "work", Status: protocol.IssueStatusInReview, AssignedThreadID: threadID})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.AddIssueLink(f.ctx, protocol.IssueLink{IssueID: iss.ID, Kind: protocol.IssueLinkPR, PRURL: url}); err != nil {
		f.t.Fatal(err)
	}
	return iss
}

type storedPull struct {
	State, Checks, Failed string
	Failures              int
	Next                  *time.Time
}

func (f *gitPeople) storedPull(repo string, number int) *storedPull {
	f.t.Helper()
	rows, err := f.store.Pool().Query(f.ctx, `SELECT state, checks_state, failed_checks::text, failures, next_read_at FROM pull_requests
		WHERE workspace_id = $1 AND repo = $2 AND number = $3`, f.ws, repo, number)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		return nil
	}
	var p storedPull
	if err := rows.Scan(&p.State, &p.Checks, &p.Failed, &p.Failures, &p.Next); err != nil {
		f.t.Fatal(err)
	}
	return &p
}

func (f *gitPeople) graphQLCalls() (n int) {
	for _, c := range f.gh.Calls() {
		if c == "POST /graphql" {
			n++
		}
	}
	return n
}

func (f *gitPeople) idle(threadID string) {
	mustExecAPI(f.t, f.store, `UPDATE threads SET status = 'idle', last_activity_at = now() - interval '1 day' WHERE id = $1`, threadID)
}

func TestPullRequestsAreReadInOneRequestAndOnlyWhenDue(t *testing.T) {
	f := newGitPeople(t)
	th := f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil).thread
	f.idle(th)
	f.gh.SetWatched("acme/api", 1, watchedPull(1, "OPEN", "SUCCESS", map[string]any{"name": "test", "status": "COMPLETED", "conclusion": "SUCCESS"}))
	f.gh.SetWatched("acme/api", 2, watchedPull(2, "OPEN", "PENDING", map[string]any{"name": "test", "status": "COMPLETED", "conclusion": "FAILURE", "detailsUrl": "https://github.com/run/1"},
		map[string]any{"name": "build", "status": "IN_PROGRESS"}))
	f.gh.SetWatched("acme/api", 3, watchedPull(3, "MERGED", ""))
	f.gh.SetWatched("acme/api", 4, watchedPull(4, "OPEN", "PENDING", map[string]any{"name": "build", "status": "QUEUED"}))
	for n := 1; n <= 4; n++ {
		f.issueWithPR(th, pullURL("Acme/API", n)+"/files")
	}
	now := time.Now().Add(time.Second)
	f.srv.readPullRequests(f.ctx, now)
	if n := f.graphQLCalls(); n != 1 {
		t.Fatalf("%d requests for four pull requests of one repository", n)
	}
	for n, want := range map[int]struct {
		state, checks string
		next          time.Duration
	}{1: {"open", "passing", pullReadQuiet}, 2: {"open", "failing", pullReadQuiet}, 3: {"merged", "none", 0}, 4: {"open", "pending", pullReadBusy}} {
		got := f.storedPull("acme/api", n)
		if got == nil || got.State != want.state || got.Checks != want.checks {
			t.Fatalf("#%d: %+v, want %+v", n, got, want)
		}
		if want.next == 0 != (got.Next == nil) || got.Next != nil && got.Next.Sub(now.Add(want.next)).Abs() > time.Second {
			t.Errorf("#%d is read again at %v, want in %s", n, got.Next, want.next)
		}
	}
	if got := f.storedPull("acme/api", 2).Failed; !strings.Contains(got, `"test"`) || !strings.Contains(got, "https://github.com/run/1") {
		t.Errorf("failed checks: %s", got)
	}
	f.srv.readPullRequests(f.ctx, now.Add(30*time.Second))
	if n := f.graphQLCalls(); n != 1 {
		t.Error("asked again although nothing was due")
	}
	// The thread works again: its pull requests are looked at every minute.
	f.srv.readPullRequests(f.ctx, now.Add(pullReadQuiet+time.Second))
	mustExecAPI(t, f.store, `UPDATE threads SET status = 'running' WHERE id = $1`, th)
	f.srv.readPullRequests(f.ctx, now.Add(2*pullReadQuiet+2*time.Second))
	if got := f.storedPull("acme/api", 1).Next; got == nil || got.After(now.Add(2*pullReadQuiet+2*time.Second+pullReadBusy+time.Second)) {
		t.Errorf("while its thread works #1 is read at %v", got)
	}
}

// Whose access counts: only the person's the thread works for, never another member's who could read it.
func TestAPullRequestIsReadAsItsThreadsPersonOnly(t *testing.T) {
	f := newGitPeople(t)
	f.gh.SetWatched("acme/api", 1, watchedPull(1, "OPEN", "SUCCESS"))
	f.gh.SetWatched("open/tool", 9, watchedPull(9, "OPEN", "SUCCESS"))
	proj := f.project(gitHubPrivate)
	f.issueWithPR(f.liveTurn(proj, f.eve, f.eve, nil).thread, pullURL("acme/api", 1))  // connected, without access
	f.issueWithPR(f.liveTurn(proj, f.dan, f.dan, nil).thread, pullURL("open/tool", 9)) // never connected
	nobody := f.issueWithPR("", pullURL("acme/api", 5))
	now := time.Now().Add(time.Second)
	f.srv.readPullRequests(f.ctx, now)
	for _, p := range []struct {
		repo   string
		number int
	}{{"acme/api", 1}, {"open/tool", 9}, {"acme/api", 5}} {
		if got := f.storedPull(p.repo, p.number); got == nil || got.State != "" || got.Failures != 1 {
			t.Errorf("%s#%d: %+v", p.repo, p.number, got)
		}
	}
	if n := f.graphQLCalls(); n != 0 {
		t.Errorf("%d requests for people without access", n)
	}
	// The issue gets a thread of ada, who can read it.
	th := f.liveTurn(proj, f.ada, f.ada, nil).thread
	mustExecAPI(t, f.store, `UPDATE issues SET assigned_thread_id = $2 WHERE id = $1`, nobody.ID, th)
	f.gh.SetWatched("acme/api", 5, watchedPull(5, "OPEN", "SUCCESS"))
	f.srv.readPullRequests(f.ctx, now.Add(2*time.Minute))
	if got := f.storedPull("acme/api", 5); got.State != "open" || got.Failures != 0 {
		t.Errorf("as ada: %+v", got)
	}
	f.noAppToken()
}

func TestALimitOfGitHubStopsThePersonsOtherReads(t *testing.T) {
	f := newGitPeople(t)
	f.issueWithPR(f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil).thread, pullURL("acme/api", 1))
	f.issueWithPR(f.liveTurn(f.project("https://github.com/acme/web.git"), f.ada, f.ada, nil).thread, pullURL("acme/web", 1))
	f.gh.Answer("POST /graphql", http.StatusOK, `{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`)
	now := time.Now().Add(time.Second)
	f.srv.readPullRequests(f.ctx, now)
	if n := f.graphQLCalls(); n != 1 {
		t.Errorf("%d requests after GitHub said to slow down", n)
	}
	f.gh.Answer("POST /graphql", 0, "")
	f.gh.SetWatched("acme/api", 1, watchedPull(1, "OPEN", "SUCCESS"))
	f.srv.readPullRequests(f.ctx, now.Add(pullReadBusy+time.Second))
	if got := f.storedPull("acme/api", 1); got.State != "open" || got.Failures != 0 {
		t.Errorf("later: %+v", got)
	}
}

func TestPullReadBackoff(t *testing.T) {
	for failures, want := range map[int]time.Duration{0: time.Minute, 1: 2 * time.Minute, 5: 32 * time.Minute, 6: time.Hour, 900: time.Hour} {
		if got := pullReadBackoff(failures); got != want {
			t.Errorf("after %d: %s, want %s", failures, got, want)
		}
	}
}

// ghGraphQL is a computer with a gh login.
type ghGraphQL struct {
	fakeGHTarget
	mu    sync.Mutex
	asked []string
}

func (g *ghGraphQL) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if req.Command != "gh" {
		return nil, errors.New("not in this test")
	}
	g.mu.Lock()
	g.asked = append(g.asked, string(req.Stdin))
	g.mu.Unlock()
	return &target.ExecResult{ExitCode: 1, Stdout: `{"data":{"repository":{"p1":{"number":1,"state":"OPEN","headRefOid":"a"},"p2":null}},"errors":[{"type":"NOT_FOUND"}]}`}, nil
}

// Without a connected account the gh login of the person's own computer reads it, as the lists do, and
// never the one of a computer that somebody else owns.
func TestPullRequestsThroughGhOnlyOnThePersonsOwnComputer(t *testing.T) {
	f := newGitPeople(t)
	dans := f.ownComputer(f.dan)
	mustExecAPI(t, f.store, `UPDATE nodes SET access = 'shared' WHERE id = $1`, dans.NodeID)
	gh := &ghGraphQL{}
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(&namedRuntime{fakeNodeRuntime: fakeNodeRuntime{tgt: gh}, info: protocol.NodeInfo{ID: dans.NodeID, WorkspaceID: f.ws, Status: protocol.NodeStatusOnline}})
	f.srv.nodeHub = hub
	on := func(th *protocol.Thread) { th.TargetID = dans.ID }
	proj := f.project(gitHubPrivate)
	f.issueWithPR(f.liveTurn(proj, f.eve, f.eve, on).thread, pullURL("acme/api", 1))
	now := time.Now().Add(time.Second)
	f.srv.readPullRequests(f.ctx, now)
	if len(gh.asked) != 0 {
		t.Fatalf("eve's pull request was read with dan's gh: %v", gh.asked)
	}
	dan := f.liveTurn(proj, f.dan, f.dan, on).thread
	mustExecAPI(t, f.store, `UPDATE issues SET assigned_thread_id = $2 WHERE workspace_id = $1`, f.ws, dan)
	f.issueWithPR(dan, pullURL("acme/api", 2))
	f.srv.readPullRequests(f.ctx, now.Add(2*time.Minute))
	if len(gh.asked) != 1 || !strings.Contains(gh.asked[0], "p1:") || !strings.Contains(gh.asked[0], "p2:") {
		t.Fatalf("gh was asked %d times: %v", len(gh.asked), gh.asked)
	}
	if one, two := f.storedPull("acme/api", 1), f.storedPull("acme/api", 2); one.State != "open" || two.State != "" || two.Failures != 1 {
		t.Errorf("#1 %+v, #2 (which gh doesn't find) %+v", one, two)
	}
}

func TestAnOpenedPullRequestBelongsToItsThread(t *testing.T) {
	f := newGitPeople(t)
	proj := f.project(gitHubPrivate)
	lt := f.liveTurn(proj, f.ada, f.ada, nil)
	rec := f.call("POST", "/api/github/pulls", lt.token, `{"title":"Add login","head":"feat/x","base":"main"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Linked to the issue of another thread too: the one that opened it stays the owner.
	f.issueWithPR(f.liveTurn(proj, f.bob, f.bob, nil).thread, pullURL("acme/api", 1))
	if err := f.store.TrackLinkedPullRequests(f.ctx); err != nil {
		t.Fatal(err)
	}
	due, err := f.store.DuePullRequests(f.ctx, time.Now().Add(time.Second), 100)
	if err != nil {
		t.Fatal(err)
	}
	var mine []db.PullRequestRow
	for _, pr := range due {
		if pr.WorkspaceID == f.ws {
			mine = append(mine, pr)
		}
	}
	if len(mine) != 1 || mine[0].OwnerID != lt.thread || !mine[0].OwnerActive && mine[0].ReadAt != nil {
		t.Errorf("%+v, want one of %s", mine, lt.thread)
	}
}
