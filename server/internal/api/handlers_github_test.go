package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type fakeGHTarget struct {
	execFn func(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error)
}

func (f *fakeGHTarget) Kind() string { return "local" }
func (f *fakeGHTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (f *fakeGHTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	return f.execFn(ctx, req)
}
func (f *fakeGHTarget) ExecStream(context.Context, target.ExecRequest) (*target.StreamProcess, error) {
	return nil, nil
}
func (f *fakeGHTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (f *fakeGHTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (f *fakeGHTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (f *fakeGHTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{Branches: []string{}}, nil
}
func (f *fakeGHTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (f *fakeGHTarget) EnsureWorktree(context.Context, string, string) (string, error) {
	return "", nil
}

type fakeNodeRuntime struct {
	tgt target.ExecutionTarget
}

func (n *fakeNodeRuntime) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "local-node", Status: protocol.NodeStatusOnline}
}
func (n *fakeNodeRuntime) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.tgt, nil
}
func (n *fakeNodeRuntime) ReadFile(context.Context, string) ([]byte, error)                 { return nil, nil }
func (n *fakeNodeRuntime) HTTPGetLocal(context.Context, string) ([]byte, int, error)        { return nil, 0, nil }
func (n *fakeNodeRuntime) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return &node.ProxyHTTPResponse{StatusCode: 200}, nil
}
func (n *fakeNodeRuntime) DiscoverSSH(context.Context) ([]protocol.SSHConfigHost, error)    { return nil, nil }
func (n *fakeNodeRuntime) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) { return nil, nil }

func TestGitHubHandlers(t *testing.T) {
	fakeTgt := &fakeGHTarget{
		execFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
			if req.Command == "gh" && len(req.Args) >= 2 && req.Args[0] == "auth" && req.Args[1] == "status" {
				return &target.ExecResult{
					Stdout:   "github.com\n  ✓ Logged in to github.com account SnowingFox (keyring)\n",
					ExitCode: 0,
				}, nil
			}
			if req.Command == "gh" && len(req.Args) >= 2 && req.Args[0] == "repo" && req.Args[1] == "list" {
				payload := `[
					{"nameWithOwner":"SnowingFox/ton618","name":"ton618","owner":{"login":"SnowingFox"},"description":"Universal coding agent UI","defaultBranchRef":{"name":"main"},"isPrivate":false,"url":"https://github.com/SnowingFox/ton618","sshUrl":"git@github.com:SnowingFox/ton618.git","updatedAt":"2026-12-09T00:00:00Z"},
					{"nameWithOwner":"SnowingFox/other","name":"other","owner":{"login":"SnowingFox"},"description":"Unrelated project","defaultBranchRef":{"name":"master"},"isPrivate":true,"url":"https://github.com/SnowingFox/other","sshUrl":"git@github.com:SnowingFox/other.git","updatedAt":"2026-12-08T00:00:00Z"}
				]`
				return &target.ExecResult{Stdout: payload, ExitCode: 0}, nil
			}
			if req.Shell && strings.Contains(req.Command, "repos/SnowingFox/ton618/branches") {
				return &target.ExecResult{
					Stdout:   "__CUR__\tmain\nfeat/bg-tasks\nmain\nfix/dirs\n",
					ExitCode: 0,
				}, nil
			}
			return &target.ExecResult{ExitCode: 1, Stderr: "unexpected command"}, nil
		},
	}

	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(&fakeNodeRuntime{tgt: fakeTgt})
	srv := NewServer(Dependencies{NodeHub: hub})
	router := srv.Router()

	// 1. GET /api/github/status
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/github/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/github/status: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var st protocol.GitHubStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || !st.Available || st.Login != "SnowingFox" {
		t.Fatalf("unexpected github status: %+v (err=%v)", st, err)
	}

	// 2. GET /api/github/repos?q=ton618
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/github/repos?q=ton618", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/github/repos: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var repos []protocol.GitHubRepo
	if err := json.Unmarshal(rec.Body.Bytes(), &repos); err != nil || len(repos) != 1 || repos[0].NameWithOwner != "SnowingFox/ton618" || repos[0].DefaultBranch != "main" {
		t.Fatalf("unexpected github repos: %+v (err=%v)", repos, err)
	}

	// 3. GET /api/github/repos/SnowingFox/ton618/branches
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/github/repos/SnowingFox/ton618/branches", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/github/repos/.../branches: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var bl protocol.BranchList
	if err := json.Unmarshal(rec.Body.Bytes(), &bl); err != nil || bl.Current != "main" || len(bl.Branches) != 3 || bl.Branches[0] != "main" {
		t.Fatalf("unexpected github branches: %+v (err=%v)", bl, err)
	}
}
