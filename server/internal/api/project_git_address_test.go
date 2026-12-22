package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// gitFolders is gitPeople with a shared computer that answers, and Git folders on it. Ada owns the
// workspace, Eve is an admin, Bob and Dan are members.
type gitFolders struct {
	*gitPeople
	dir string
}

func newGitFolders(t *testing.T) *gitFolders {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary required")
	}
	f := &gitFolders{gitPeople: newGitPeople(t)}
	mustExecAPI(t, f.store, `UPDATE workspace_members SET role = 'admin' WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.eve)
	// Under /tmp: the macOS temp folder resolves below /private/var, which the folder guard refuses.
	dir, err := os.MkdirTemp("/tmp", "ton368-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f.dir = dir
	tgt, err := f.store.GetTarget(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(node.NewEmbeddedLocalNode(tgt.NodeID, f.ws, "", filepath.Join(dir, "worktrees")))
	f.srv.nodeHub, f.srv.envs = hub, envs.NewService(f.store, envs.Options{Nodes: hub})
	return f
}

// folder makes a Git folder with the given origin ("" = none).
func (f *gitFolders) folder(name, origin string) string {
	f.t.Helper()
	dir := filepath.Join(f.dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.git(dir, "init", "-q")
	if origin != "" {
		f.git(dir, "remote", "add", "origin", origin)
	}
	return dir
}

func (f *gitFolders) git(dir string, args ...string) {
	f.t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (f *gitFolders) as(person, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	raw := ""
	if body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	return f.call(method, path, f.session(person), raw)
}

func (f *gitFolders) read(rec *httptest.ResponseRecorder, status int) protocol.Project {
	f.t.Helper()
	var p protocol.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != status {
		f.t.Fatalf("got %d %s, want %d", rec.Code, rec.Body.String(), status)
	}
	return p
}

func (f *gitFolders) create(person, name, origin string) protocol.Project {
	f.t.Helper()
	return f.read(f.as(person, "POST", "/api/projects", map[string]any{"name": name, "targetId": f.target, "cwd": f.folder(name, origin)}), http.StatusCreated)
}

// saved is the address in the database, whatever an answer said.
func (f *gitFolders) saved(projectID string) string {
	f.t.Helper()
	p, err := f.store.GetProject(f.ctx, projectID)
	if err != nil {
		f.t.Fatal(err)
	}
	return p.RepoURL
}

// A project made from a folder keeps the folder's origin when the person's own account lets the
// cloud clone it. Otherwise it is created without an address, and the answer says why.
func TestProjectFromFolderSavesItsOrigin(t *testing.T) {
	f := newGitFolders(t)
	for _, c := range []struct {
		name, person, origin string
		saved, status        string
		says, fix            string
	}{
		{"private", f.ada, gitHubPrivate, gitHubPrivate, "ok", "with your account", ""},
		{"read-only", f.bob, gitHubPrivate, gitHubPrivate, "ok", "", ""},
		{"public", f.dan, gitHubPublic, gitHubPublic, "ok", "It is public", ""},
		// The app treats an SSH address as one for devices only, and a sandbox has no SSH key.
		{"ssh", f.ada, "git@github.com:acme/api.git", gitHubPrivate, "ok", "", ""},
		{"credentials", f.ada, "https://ada:s3cret-value@github.com/acme/api.git", gitHubPrivate, "ok", "", ""},
		{"not-connected", f.dan, gitHubPrivate, "", "no_access", "Dan has to connect GitHub", "connect_github"},
		{"app-missing", f.eve, gitHubPrivate, "", "no_access", "isn't installed on acme", "install_github_app"},
		{"token-stays-home", f.ada, gitLabPrivate, "", "no_access", "Allow it for the cloud", "connect_gitlab"},
		{"no-remote", f.ada, "", "", "no_remote", "no Git remote", ""},
		{"local-path", f.ada, filepath.Join(f.dir, "private"), "", "not_cloneable", "can't clone", ""},
		{"file-url", f.ada, "file://" + filepath.Join(f.dir, "private"), "", "not_cloneable", "can't clone", ""},
	} {
		p := f.create(c.person, c.name, c.origin)
		if p.RepoURL != c.saved || f.saved(p.ID) != c.saved {
			t.Errorf("%s: answered %q, saved %q, want %q", c.name, p.RepoURL, f.saved(p.ID), c.saved)
		}
		if p.GitCheck == nil || p.GitCheck.Status != c.status || p.GitCheck.OK != (c.saved != "") || p.GitCheck.Fix != c.fix || !strings.Contains(p.GitCheck.Message, c.says) {
			t.Errorf("%s: check %+v", c.name, p.GitCheck)
		}
		if raw, _ := json.Marshal(p); strings.Contains(string(raw), "s3cret-value") {
			t.Errorf("%s: the answer shows the credentials", c.name)
		}
	}

	// Of several folders the first one counts.
	p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "stack", "targetId": f.target,
		"folders": []string{f.folder("one", gitHubPrivate), f.folder("two", gitHubPublic)}}), http.StatusCreated)
	if p.RepoURL != gitHubPrivate || len(p.Folders) != 2 {
		t.Errorf("several folders: address %q, %d folders", p.RepoURL, len(p.Folders))
	}
}

// A host that doesn't answer is not a missing permission, with a saved token and without one.
func TestSilentGitHostIsNotAMissingPermission(t *testing.T) {
	f := newGitFolders(t)
	mustExecAPI(t, f.store, `UPDATE user_git_host_tokens SET allow_sandbox = TRUE WHERE user_id = $1`, f.ada)
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer silent.Close()
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return silent.URL }}))
	old := projectGitCheckTimeout
	projectGitCheckTimeout = 300 * time.Millisecond
	defer func() { projectGitCheckTimeout = old }()
	for name, person := range map[string]string{"with-token": f.ada, "without-token": f.dan} {
		p := f.create(person, name, gitLabPrivate)
		if p.RepoURL != "" || p.GitCheck == nil || p.GitCheck.Status != "no_answer" || !strings.Contains(p.GitCheck.Message, "gitlab.example.com didn't answer") {
			t.Errorf("%s: address %q, check %+v", name, p.RepoURL, p.GitCheck)
		}
	}
}

// Checks that are already running, in other tabs, only delay the next one.
func TestProjectOriginCheckWaitsForItsTurn(t *testing.T) {
	f := newGitFolders(t)
	for range defaultProbeMaxPerUserInFlight {
		release, _, _, ok := f.srv.getProbeLimiter().acquire("user:" + f.ada)
		if !ok {
			t.Fatal("no slot")
		}
		time.AfterFunc(500*time.Millisecond, release)
	}
	if p := f.create(f.ada, "queued", gitHubPrivate); p.RepoURL != gitHubPrivate {
		t.Fatalf("address %q, check %+v", p.RepoURL, p.GitCheck)
	}
}

// Setting, changing and clearing the address of an existing project: one permission rule, the
// reason when it can't work, and nothing half done.
func TestProjectGitAddressSetChangeClear(t *testing.T) {
	f := newGitFolders(t)
	p := f.create(f.ada, "plain", "")
	path := "/api/projects/" + p.ID
	set := func(person string, address any) *httptest.ResponseRecorder {
		return f.as(person, "PATCH", path, map[string]any{"repoUrl": address, "description": "with it"})
	}
	if got := f.read(set(f.eve, "https://github.com/open/tool"), http.StatusOK); got.RepoURL != gitHubPublic || got.Description != "with it" {
		t.Fatalf("set by an admin: %+v", got)
	}
	if got := f.read(set(f.ada, gitHubPrivate), http.StatusOK); got.RepoURL != gitHubPrivate || f.saved(p.ID) != gitHubPrivate {
		t.Fatalf("changed: %+v", got)
	}
	for _, address := range []string{gitHubPublic, ""} {
		if rec := set(f.bob, address); rec.Code != http.StatusForbidden || f.saved(p.ID) != gitHubPrivate {
			t.Errorf("a member changed it to %q: %d %s", address, rec.Code, rec.Body.String())
		}
	}
	f.read(set(f.bob, gitHubPrivate), http.StatusOK) // the same address is no change

	mustExecAPI(t, f.store, `UPDATE projects SET description = '' WHERE id = $1`, p.ID)
	for _, c := range []struct {
		person, address string
		status          int
		says            string
	}{
		{f.eve, "https://github.com/acme/web.git", http.StatusUnprocessableEntity, "isn't installed on acme"},
		{f.ada, "https://github.com/acme/none.git", http.StatusUnprocessableEntity, "acme/none"},
		{f.ada, "file:///srv/web.git", http.StatusBadRequest, "unsupported"},
		{f.ada, "https://a:b@github.com/open/tool", http.StatusBadRequest, "credentials"},
	} {
		rec := set(c.person, c.address)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %s", c.address, rec.Code, rec.Body.String())
		}
		if now, _ := f.store.GetProject(f.ctx, p.ID); now.RepoURL != gitHubPrivate || now.Description != "" {
			t.Errorf("%s changed the project: %q %q", c.address, now.RepoURL, now.Description)
		}
	}

	if got := f.read(set(f.ada, ""), http.StatusOK); got.RepoURL != "" || f.saved(p.ID) != "" {
		t.Fatalf("cleared: %q", got.RepoURL)
	}
	// A project without a folder has nothing but its address.
	cloud := f.project(gitHubPublic)
	if rec := f.as(f.ada, "PATCH", "/api/projects/"+cloud, map[string]any{"repoUrl": ""}); rec.Code != http.StatusBadRequest || f.saved(cloud) != gitHubPublic {
		t.Errorf("cleared a project without a folder: %d %s", rec.Code, rec.Body.String())
	}
}

// Setup scripts belong to a repository. They are not moved, and the person is told.
func TestNewGitAddressSaysThatTheSetupScriptStays(t *testing.T) {
	f := newGitFolders(t)
	p := f.create(f.ada, "app", gitHubPublic)
	env, err := f.srv.envs.GetForProject(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.envs.Update(f.ctx, env.ID, machines.EnvironmentSpec{Repositories: []machines.EnvironmentRepo{
		{URL: gitHubPublic, Scripts: machines.SetupScripts{Initialize: "make deps"}}}}, "ada", ""); err != nil {
		t.Fatal(err)
	}
	change := func(address string) *protocol.ProjectGitCheck {
		return f.read(f.as(f.ada, "PATCH", "/api/projects/"+p.ID, map[string]any{"repoUrl": address}), http.StatusOK).GitCheck
	}
	if got := change(gitHubPrivate); got == nil || !strings.Contains(got.Note, "open/tool") {
		t.Errorf("another repository: %+v", got)
	}
	if got := change("https://github.com/acme/web.git"); got == nil || got.Note != "" {
		t.Errorf("no script for the address it had: %+v", got)
	}
}

// Reading an existing project never changes its address. The folder's origin is offered instead.
func TestExistingProjectAddressIsOfferedNotWritten(t *testing.T) {
	f := newGitFolders(t)
	dir := f.folder("older", "https://ada:s3cret-value@github.com/acme/api.git")
	old, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: f.target, Name: "older", Cwd: dir, CreatedByUserID: f.ada})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/projects/" + old.ID
	look := func(person string) (out protocol.ProjectGitAddress) {
		t.Helper()
		rec := f.as(person, "GET", path+"/git-address", nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "s3cret-value") {
			t.Fatalf("git address: %d %s", rec.Code, rec.Body.String())
		}
		return out
	}
	for _, read := range []string{"/environment", "/overview", ""} {
		if rec := f.as(f.bob, "GET", path+read, nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "s3cret-value") {
			t.Fatalf("GET %s: %d %s", read, rec.Code, rec.Body.String())
		}
	}
	if got := look(f.bob); got.Address != "" || got.Detected != gitHubPrivate || !got.Check.OK || got.CanEdit {
		t.Errorf("a member: %+v", got)
	}
	if got := look(f.eve); got.Detected != gitHubPrivate || got.Check.OK || got.Check.Fix != "install_github_app" || !got.CanEdit {
		t.Errorf("an admin without access: %+v", got)
	}
	if f.saved(old.ID) != "" {
		t.Fatalf("reading saved %q", f.saved(old.ID))
	}

	f.read(f.as(f.ada, "PATCH", path, map[string]any{"repoUrl": gitHubPrivate}), http.StatusOK)
	f.git(dir, "remote", "set-url", "origin", "ssh://git@github.com:22/Acme/api.git")
	if got := look(f.ada); got.Address != gitHubPrivate || got.Detected != "" || !got.Check.OK {
		t.Errorf("the same repository over SSH: %+v", got)
	}
	f.git(dir, "remote", "set-url", "origin", gitHubPublic)
	if got := look(f.ada); got.Detected != gitHubPublic || f.saved(old.ID) != gitHubPrivate {
		t.Errorf("another origin: %+v", got)
	}
	// Somebody outside the workspace doesn't learn that the project exists.
	if rec := f.as(f.ada, "GET", "/api/projects/nope/git-address", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown project: %d", rec.Code)
	}
}
