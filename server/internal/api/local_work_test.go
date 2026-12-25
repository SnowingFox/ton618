package api

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func localWorkGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// The creator's own computer has a checkout with work that is nowhere else. Only they are told about it.
func TestLocalWorkIsOfferedToThePersonWhoseDeviceItIs(t *testing.T) {
	f := newSharingFixture(t)
	cloudOn(t, f)
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	localWorkGit(t, repo, "init", "-q", "-b", "main")
	write("a.txt", "base")
	localWorkGit(t, repo, "add", ".")
	localWorkGit(t, repo, "commit", "-qm", "base")
	localWorkGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	localWorkGit(t, repo, "switch", "-qc", "feature")
	write("a.txt", "mine")
	localWorkGit(t, repo, "commit", "-qam", "unpushed")
	write("new.txt", "new")

	device := "dev-local-work-" + randomHex(4)
	if _, err := f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: device, WorkspaceID: f.teamWS.ID, Name: "Creator Mac", Kind: "device", OwnerUserID: f.creator.ID, Access: "personal", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: db.DeviceTargetID(device), WorkspaceID: f.teamWS.ID, NodeID: device, Name: "Creator Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "web", TargetID: tgt.ID, Cwd: repo, RepoURL: "https://github.com/octo/web.git", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(token string) (got protocol.ProjectLocalWork) {
		t.Helper()
		rec := f.do(token, f.teamWS.ID, "GET", "/api/projects/"+proj.ID+"/local-work", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := ask(f.creatorTok); got.DeviceID != tgt.ID || got.Online || got.Changes != nil || got.Refused != "" {
		t.Errorf("offline: %+v", got)
	}
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(device, f.teamWS.ID, "", t.TempDir()))
	got := ask(f.creatorTok)
	if !got.Online || got.Mode != "git" || got.Branch != "feature" || got.Empty || got.Refused != "" || got.Changes == nil || got.Changes.Commits != 1 || got.Changes.Files != 1 {
		t.Errorf("online: %+v, changes %+v", got, got.Changes)
	}
	if got := ask(f.editorTok); got != (protocol.ProjectLocalWork{}) {
		t.Errorf("somebody else was told about the creator's computer: %+v", got)
	}
	th := f.thread("workspace", false)
	token, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, th.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(token, f.teamWS.ID, "GET", "/api/projects/"+proj.ID+"/local-work", nil); rec.Code != http.StatusForbidden {
		t.Errorf("an agent got the offer: %d %s", rec.Code, rec.Body)
	}

	localWorkGit(t, repo, "switch", "-qc", "other", "main")
	write("b.txt", "b")
	localWorkGit(t, repo, "add", "b.txt")
	localWorkGit(t, repo, "commit", "-qm", "b")
	localWorkGit(t, repo, "merge", "-q", "--no-commit", "--no-ff", "feature")
	if got := ask(f.creatorTok); got.Refused == "" || got.Changes != nil || got.Branch != "other" {
		t.Errorf("in the middle of a merge: %+v", got)
	}
}
