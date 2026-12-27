package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A new project starts from the root of a Git repository on a computer that answers. A folder that isn't one creates nothing,
// alone, with an address beside it, or as the second of several.
func TestANewProjectNeedsAGitRoot(t *testing.T) {
	f := newGitFolders(t)
	mac := f.mac(f.ada)
	real, plain, decoy := f.folder("real", ""), filepath.Join(f.dir, "plain"), filepath.Join(f.dir, "decoy")
	sub, linked := filepath.Join(real, "nested", "sub"), filepath.Join(f.dir, "linked")
	for _, dir := range []string{plain, decoy, sub} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(decoy, ".git"), []byte("not-a-gitdir"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(real, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	f.git(real, "worktree", "add", "-q", "-b", "feat/wt", linked)
	off := f.ownComputer(f.ada) // not connected

	for name, c := range map[string]struct {
		body map[string]any
		code int
		says string
	}{
		"a plain folder":               {map[string]any{"targetId": mac, "cwd": plain}, http.StatusBadRequest, "not_a_git_repo"},
		"a file named .git":            {map[string]any{"targetId": mac, "cwd": decoy}, http.StatusBadRequest, "not_a_git_repo"},
		"a folder in a repository":     {map[string]any{"targetId": mac, "cwd": sub}, http.StatusBadRequest, "not_a_git_repo"},
		"a plain folder, an address":   {map[string]any{"targetId": mac, "cwd": plain, "repoUrl": gitHubPublic, "clone": false}, http.StatusBadRequest, "not_a_git_repo"},
		"a plain folder as the second": {map[string]any{"targetId": mac, "folders": []string{real, plain}}, http.StatusBadRequest, "not_a_git_repo"},
		"a folder with no computer":    {map[string]any{"targetId": "", "cwd": real, "repoUrl": gitHubPublic, "clone": false}, http.StatusBadRequest, "targetId is required"},
		"a computer that is off":       {map[string]any{"targetId": off.ID, "cwd": real}, http.StatusServiceUnavailable, ""},
		"no commit yet":                {map[string]any{"targetId": mac, "cwd": f.folder("fresh", "")}, http.StatusCreated, ""},
		"a linked worktree":            {map[string]any{"targetId": mac, "cwd": linked}, http.StatusCreated, ""},
	} {
		c.body["name"] = name
		if rec := f.as(f.ada, "POST", "/api/projects", c.body); rec.Code != c.code || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %s, want %d %s", name, rec.Code, rec.Body, c.code, c.says)
		}
		var made int
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM projects WHERE workspace_id = $1 AND name = $2`, f.ws, name).Scan(&made); err != nil || (made == 1) != (c.code == http.StatusCreated) {
			t.Errorf("%s: %d projects (%v)", name, made, err)
		}
	}
}

// A repository with no computer named is a cloud project, also when an older client sends a folder with it. It never falls back
// to a computer.
func TestARepositoryWithoutAComputerIsACloudProject(t *testing.T) {
	f := newGitFolders(t)
	for name, body := range map[string]map[string]any{
		"an older client": {"targetId": "", "cwd": filepath.Join(f.dir, "somewhere"), "repoUrl": gitHubPrivate, "clone": true},
		"only an address": {"targetId": "", "cwd": "", "repoUrl": gitHubPrivate, "clone": false},
	} {
		body["name"] = name
		var p protocol.Project = f.read(f.as(f.ada, "POST", "/api/projects", body), http.StatusCreated)
		if p.TargetID != "" || p.Cwd != "" || p.RepoURL != gitHubPrivate || p.LocalFolder || p.OnlyUserID != "" {
			t.Errorf("%s: %+v", name, p)
		}
	}
}
