package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// ruledComputer is a computer whose git goes to another server for everything on GitHub. gh isn't signed in there: it only
// answers when it is told the repository.
type ruledComputer struct {
	*target.LocalTarget
	mu    sync.Mutex
	asked []string
}

func newRuledComputer() *ruledComputer {
	return &ruledComputer{LocalTarget: target.NewLocalTarget("", "", map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_COUNT": "1",
		"GIT_CONFIG_KEY_0": "url.https://ton618.example.com/git/.insteadOf", "GIT_CONFIG_VALUE_0": "https://github.com/"})}
}

func (c *ruledComputer) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if req.Command != "gh" {
		return c.LocalTarget.ExecOnce(ctx, req)
	}
	i := slices.Index(req.Args, "-R")
	if i < 0 {
		return &target.ExecResult{ExitCode: 4, Stderr: "none of the git remotes configured for this repository point to a known GitHub host"}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, req.Args[0]+" "+req.Args[i+1])
	return &target.ExecResult{Stdout: `[{"number":7,"title":"Seven","state":"OPEN","headRefName":"feat/x","url":"https://github.com/acme/api/pull/7"}]`}, nil
}

// checkoutOf is a repository with this origin.
func checkoutOf(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"remote", "add", "origin", origin}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// The project page and the check of a folder name the repository itself, not the server that a rule sends git to (TON-572).
func TestAFoldersAddressIsTheRepositorysOwn(t *testing.T) {
	ctx, computer := context.Background(), newRuledComputer()
	const want = "https://github.com/acme/api.git"
	for _, origin := range []string{want, "https://ada:secret@github.com/acme/api.git"} { // the rule doesn't fit the second
		dir := checkoutOf(t, origin)
		if got := inspectProjectOverview(ctx, computer, protocol.Project{ID: "p", Cwd: dir}, 5, false); got.RemoteURL != want || !got.IsGitRepo {
			t.Errorf("the overview of %s: %q, %+v", origin, got.RemoteURL, got)
		}
		if got, err := folderOrigin(ctx, computer, dir); err != nil || got != want {
			t.Errorf("the folder of %s: %q, %v", origin, got, err)
		}
	}
	if got, err := folderOrigin(ctx, computer, t.TempDir()); err != nil || got != "" {
		t.Errorf("a plain folder: %q, %v", got, err)
	}
}

// gh is told the repository when it doesn't find it by itself.
func TestGhIsAskedAboutTheRepositoryItself(t *testing.T) {
	f, computer := newGitPeopleMode(t, "local"), newRuledComputer()
	f.srv.userID = f.ada // the server is hers, so its own gh may step in
	own := f.ownComputer(f.ada)
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(&namedRuntime{fakeNodeRuntime: fakeNodeRuntime{tgt: computer}, info: protocol.NodeInfo{ID: own.NodeID, WorkspaceID: f.ws, Status: protocol.NodeStatusOnline}})
	f.srv.nodeHub = hub
	proj := protocol.Project{WorkspaceID: f.ws, TargetID: own.ID, Cwd: checkoutOf(t, gitHubPrivate)}
	if pulls, repo := f.srv.fetchRepoPRs(f.ctx, f.ada, own.ID, proj.Cwd, true); repo != "acme/api" || len(pulls) != 1 {
		t.Errorf("pull requests of %q: %+v", repo, pulls)
	}
	if issues, err := f.srv.fetchProjectGitHubIssues(f.ctx, f.ada, proj, "open"); err != nil || len(issues) != 1 {
		t.Errorf("issues: %+v, %v", issues, err)
	}
	if got := strings.Join(computer.asked, ", "); got != "pr acme/api, issue acme/api" {
		t.Errorf("gh was asked about %s", got)
	}
}

// A person's checkout goes on naming its repository to the server, whatever the rule is.
func TestAProjectFromAFolderBehindARuleKeepsItsAddress(t *testing.T) {
	f, computer := newGitPeople(t), newRuledComputer()
	own := f.ownComputer(f.ada)
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(&namedRuntime{fakeNodeRuntime: fakeNodeRuntime{tgt: computer}, info: protocol.NodeInfo{ID: own.NodeID, WorkspaceID: f.ws, Status: protocol.NodeStatusOnline}})
	f.srv.nodeHub = hub
	p, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, Name: "api", TargetID: own.ID, Cwd: checkoutOf(t, gitHubPrivate), CreatedByUserID: f.ada})
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.ProjectGitAddress
	rec := f.call("GET", "/api/projects/"+p.ID+"/git-address", f.session(f.ada), "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Detected != gitHubPrivate || !got.Check.OK {
		t.Errorf("%d %s, %v", rec.Code, rec.Body, err)
	}
}
