package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The server has no token for GraphQL in a public repository without the App, and GitHub refuses GraphQL without one. There
// the gh of the person's own computer reads the news, also when they have connected an account.
func TestNewsOfAPublicRepositoryWithoutTheApp(t *testing.T) {
	f := newGitPeople(t)
	adas, gh := f.ownComputer(f.ada), &ghGraphQL{}
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(&namedRuntime{fakeNodeRuntime: fakeNodeRuntime{tgt: gh}, info: protocol.NodeInfo{ID: adas.NodeID, WorkspaceID: f.ws, Status: protocol.NodeStatusOnline}})
	f.srv.nodeHub = hub
	th := f.liveTurn(f.project(publicRepo), f.ada, f.ada, func(th *protocol.Thread) { th.TargetID = adas.ID }).thread
	f.issueWithPR(th, pullURL("open/tool", 1))
	f.srv.readPullRequests(f.ctx, time.Now().Add(time.Second))
	if got := f.storedPull("open/tool", 1); got.State != "open" || len(gh.asked) != 1 || f.graphQLCalls() != 0 {
		t.Errorf("state %q, gh asked %d times, GraphQL %d times", got.State, len(gh.asked), f.graphQLCalls())
	}
}

// One that nobody can read, because there is no gh either, doesn't hold up the person's other pull requests. GitHub refuses
// GraphQL without an account in the words of a request limit.
func TestAPublicRepositoryDoesntHoldUpTheOthers(t *testing.T) {
	f := newGitPeople(t)
	f.gh.SetWatched("acme/api", 1, watchedPull(1, "OPEN", "SUCCESS"))
	f.issueWithPR(f.liveTurn(f.project(publicRepo), f.ada, f.ada, nil).thread, pullURL("open/tool", 1))
	f.issueWithPR(f.liveTurn(f.project(gitHubPrivate), f.ada, f.ada, nil).thread, pullURL("acme/api", 1))
	f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		return r.URL.Path == "/graphql" && r.Header.Get("Authorization") == "" && limitedFor(time.Hour)(w, r, "")
	})
	if err := f.store.TrackLinkedPullRequests(f.ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	mustExecAPI(t, f.store, `UPDATE pull_requests SET next_read_at = $2::timestamptz - CASE WHEN repo = 'open/tool' THEN interval '2 seconds' ELSE interval '1 second' END WHERE workspace_id = $1`, f.ws, now)
	f.srv.readPullRequests(f.ctx, now) // the public one first. Later their random ids decide
	if got := f.storedPull("acme/api", 1); got.State != "open" {
		t.Errorf("not read in the same round: state %q, %d failed tries", got.State, got.Failures)
	}
}
