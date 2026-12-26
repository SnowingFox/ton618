package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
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

// publishedDaemon is v0.2.1: it drops a request that it doesn't know.
type publishedDaemon struct{ node.NodeRuntime }

func (d publishedDaemon) Info() protocol.NodeInfo {
	info := d.NodeRuntime.Info()
	info.Version, info.RunsAs, info.Capabilities = "v0.2.1", "service", []string{"local", "worktrees"}
	return info
}
func (publishedDaemon) CloudSync(ctx context.Context, _ cloudsync.Request) (cloudsync.Response, error) {
	<-ctx.Done()
	return cloudsync.Response{}, ctx.Err()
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
	if got.Source == "" || !got.Online || got.Mode != "git" || got.Branch != "feature" || got.Empty || got.Refused != "" || got.Changes == nil || got.Changes.Commits != 1 || got.Changes.Files != 1 {
		t.Errorf("online: %+v, changes %+v", got, got.Changes)
	}
	// The daemon that people have today never answers such a request: the offer says so instead of showing a switch.
	current, _ := f.srv.nodeHub.GetNode(device)
	f.srv.nodeHub.RegisterRuntime(publishedDaemon{current})
	old := ask(f.creatorTok)
	if !old.Online || !old.NeedsUpdate || !strings.Contains(old.Refused, "install command") || old.Changes != nil {
		t.Errorf("with the published daemon: %+v", old)
	}
	// Whoever asks for it all the same is refused before a thread exists.
	for path, name := range map[string]string{"/api/threads": "title", "/api/workstreams": "name"} {
		rec := f.do(f.creatorTok, f.teamWS.ID, "POST", path, map[string]any{"projectId": proj.ID, "runOn": "cloud", name: "Go on", "carryLocal": true, "localWorkSource": old.Source})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), errCodeLocalWorkUnavailable) || !strings.Contains(rec.Body.String(), "ton618 on Creator Mac needs an update") {
			t.Errorf("%s with the published daemon: %d %s", path, rec.Code, rec.Body)
		}
	}
	f.srv.nodeHub.RegisterRuntime(current)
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

// Both ways to start in the cloud take the choice the same way, and without it nothing is asked of the device (TON-372).
func TestANewCloudThreadBringsLocalWorkOnlyWhenAsked(t *testing.T) {
	f := newSharingFixture(t)
	cloudOn(t, f)
	device := "dev-carry-" + randomHex(4)
	if _, err := f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: device, WorkspaceID: f.teamWS.ID, Name: "Creator Mac", Kind: "device", OwnerUserID: f.creator.ID, Access: "personal", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: db.DeviceTargetID(device), WorkspaceID: f.teamWS.ID, NodeID: device, Name: "Creator Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "web", TargetID: tgt.ID, Cwd: "/Users/creator/web", RepoURL: "https://github.com/octo/web.git", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	for name, start := range map[string]struct {
		path string
		body map[string]any
	}{
		"a thread":     {"/api/threads", map[string]any{"title": "Go on"}},
		"a workstream": {"/api/workstreams", map[string]any{"name": "Go on"}},
	} {
		for _, carry := range []any{nil, false, true} {
			body := map[string]any{"projectId": proj.ID, "runOn": "cloud", "branch": "main"}
			for k, v := range start.body {
				body[k] = v
			}
			if carry != nil {
				body["carryLocal"], body["localWorkSource"] = carry, localWorkSource(f, f.creatorTok, proj.ID)
			}
			rec := f.do(f.creatorTok, f.teamWS.ID, "POST", start.path, body)
			var made struct{ ID string }
			if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
			}
			row, err := f.store.GetCloudThreadSync(f.ctx, made.ID)
			if carry != true {
				if !errors.Is(err, db.ErrNotFound) {
					t.Errorf("%s with carryLocal %v asks the device: %+v, %v", name, carry, row, err)
				}
				continue
			}
			// The device's own branch comes along, whatever branch the new thread starts from.
			if err != nil || !row.HandoffPending || row.Mode != "git_overlay" || row.HandoffSourceTargetID != tgt.ID || row.HandoffSourcePath != "/Users/creator/web" || row.HandoffSourceBranch != "" || row.HandoffRequestedBy != f.creator.ID {
				t.Errorf("%s: %+v, %v", name, row, err)
			}
		}
	}
}

// A person, and only for what the stopped start offered, can let a thread start without its code.
func TestStartWithoutCodeIsAPersonsChoice(t *testing.T) {
	f := newSharingFixture(t)
	cloudOn(t, f)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.teamWS.ID)
	if err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	th.TargetID = cloud.ID
	if th, err = f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	stopped := func(without string) {
		t.Helper()
		if err := f.store.SetThreadCheckoutStatus(f.ctx, th.ID, &protocol.ThreadCheckoutStatus{Phase: protocol.CheckoutPhaseError, Error: "no code", Without: without}); err != nil {
			t.Fatal(err)
		}
	}
	retry := func(token, without string) *httptest.ResponseRecorder {
		return f.do(token, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/checkout/retry", map[string]any{"without": without})
	}
	mode := func() string {
		row, err := f.store.GetCloudThreadSync(f.ctx, th.ID)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			t.Fatal(err)
		}
		return row.Mode
	}

	stopped(protocol.CheckoutWithoutCode)
	token, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, th.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := retry(token, protocol.CheckoutWithoutCode); rec.Code != http.StatusForbidden || mode() != "" {
		t.Errorf("an agent decided it: %d %s", rec.Code, rec.Body)
	}
	if rec := retry(f.creatorTok, protocol.CheckoutWithoutLocalWork); rec.Code != http.StatusConflict || mode() != "" {
		t.Errorf("not what was offered: %d %s", rec.Code, rec.Body)
	}
	if rec := retry(f.creatorTok, protocol.CheckoutWithoutCode); rec.Code != http.StatusAccepted || mode() != "empty" {
		t.Errorf("the person's choice: %d %s, mode %q", rec.Code, rec.Body, mode())
	}
}
