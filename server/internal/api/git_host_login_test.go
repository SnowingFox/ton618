package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// namedRuntime is a fakeNodeRuntime with its own node.
type namedRuntime struct {
	fakeNodeRuntime
	info protocol.NodeInfo
}

func (n *namedRuntime) Info() protocol.NodeInfo { return n.info }

// ghLoginTarget is a computer whose owner is signed in to gh: it answers every gh call, with
// private data, and remembers them.
type ghLoginTarget struct {
	fakeGHTarget
	mu    sync.Mutex
	calls []string
}

func (g *ghLoginTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	line := req.Command + " " + strings.Join(req.Args, " ")
	switch {
	case strings.HasPrefix(req.Command, target.RemoteAddressShellFn):
		return &target.ExecResult{Stdout: "https://github.com/acme/api.git\thttps://github.com/acme/api.git\n"}, nil
	case req.Command != "gh" && !strings.Contains(req.Command, "gh api"):
		return nil, errors.New("not in this test")
	}
	g.mu.Lock()
	g.calls = append(g.calls, line)
	g.mu.Unlock()
	return &target.ExecResult{Stdout: `[{"number":7,"title":"Owner-only secret","state":"OPEN","headRefName":"feat/x","url":"https://github.com/acme/api/pull/7"}]`}, nil
}

func (g *ghLoginTarget) used() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.calls...)
}

// A computer's gh is its owner's login. It answers for them alone, however the computer is shared:
// anybody else would read their private repositories with it.
func TestAComputersGhLoginAnswersOnlyItsOwner(t *testing.T) {
	f := newGitPeople(t)
	dans := f.ownComputer(f.dan) // dan hasn't connected GitHub: his gh may step in for him
	mustExecAPI(t, f.store, `UPDATE nodes SET access = 'shared' WHERE id = $1`, dans.NodeID)
	gh := &ghLoginTarget{}
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(&namedRuntime{fakeNodeRuntime: fakeNodeRuntime{tgt: gh}, info: protocol.NodeInfo{ID: dans.NodeID, WorkspaceID: f.ws, Status: protocol.NodeStatusOnline}})
	f.srv.nodeHub = hub
	p, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, Name: "shared", RepoURL: gitHubPrivate, TargetID: dans.ID, Cwd: t.TempDir(), CreatedByUserID: f.dan})
	if err != nil {
		t.Fatal(err)
	}
	thread := f.liveTurn(p.ID, f.dan, f.dan, func(th *protocol.Thread) { th.TargetID, th.Cwd = dans.ID, p.Cwd }).thread
	paths := []string{
		"/api/projects/" + p.ID + "/prs", "/api/threads/" + thread + "/prs", "/api/projects/" + p.ID + "/github-issues",
		"/api/github/repos?nodeId=" + dans.NodeID, "/api/github/repos/acme/api/branches?nodeId=" + dans.NodeID, "/api/github/status?nodeId=" + dans.NodeID,
	}
	for _, path := range paths {
		// eve is connected without access. Refreshing skips the caches.
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		rec := f.call("GET", path+sep+"refresh=1", f.session(f.eve), "")
		if strings.Contains(rec.Body.String(), "Owner-only secret") || len(gh.used()) != 0 {
			t.Errorf("%s used dan's gh for eve: %v %s", path, gh.used(), rec.Body)
		}
		gh.calls = nil
	}
	rec := f.call("GET", paths[0]+"?refresh=1", f.session(f.dan), "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Owner-only secret") {
		t.Errorf("dan's own computer: %d %s (gh calls %v)", rec.Code, rec.Body, gh.used())
	}
	// What gh told dan is not kept for the next person.
	if rec := f.call("GET", paths[0], f.session(f.eve), ""); strings.Contains(rec.Body.String(), "Owner-only secret") {
		t.Errorf("eve reads dan's cached answer: %s", rec.Body)
	}
}
