package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// localWorkSource is what the form learns before a person can switch anything on.
func localWorkSource(f *sharingFixture, token, projectID string) string {
	f.t.Helper()
	var got protocol.ProjectLocalWork
	rec := f.do(token, f.teamWS.ID, "GET", "/api/projects/"+projectID+"/local-work", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		f.t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return got.Source
}

// creatorsDevice is a computer that only the creator may use.
func creatorsDevice(f *sharingFixture, name string) protocol.ExecutionTarget {
	f.t.Helper()
	id := "dev-source-" + randomHex(4)
	if _, err := f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: id, WorkspaceID: f.teamWS.ID, Name: name, Kind: "device", OwnerUserID: f.creator.ID, Access: "personal", Status: protocol.NodeStatusOnline}); err != nil {
		f.t.Fatal(err)
	}
	tgt, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: db.DeviceTargetID(id), WorkspaceID: f.teamWS.ID, NodeID: id, Name: name, Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		f.t.Fatal(err)
	}
	return tgt
}

// A person agrees to bring one folder of one device to one Git address. When any of these is another one by the time they
// start, nothing is made and nothing is read: they look again first (TH-2764's review).
func TestLocalWorkComesOnlyFromWhereThePersonAgreed(t *testing.T) {
	f := newSharingFixture(t)
	cloudOn(t, f)
	mac, other := creatorsDevice(f, "Creator Mac"), creatorsDevice(f, "Other Mac")
	const address = "https://github.com/octo/web.git"
	for what, change := range map[string]string{
		"another folder":         `UPDATE projects SET cwd = '/Users/creator/other' WHERE id = $1`,
		"another device":         `UPDATE projects SET target_id = '` + other.ID + `' WHERE id = $1`,
		"another Git address":    `UPDATE projects SET repo_url = 'https://github.com/octo/other.git' WHERE id = $1`,
	} {
		t.Run(what, func(t *testing.T) {
			proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "web " + what, TargetID: mac.ID, Cwd: "/Users/creator/web", RepoURL: address, DefaultBranch: "main"})
			if err != nil {
				t.Fatal(err)
			}
			agreed := localWorkSource(f, f.creatorTok, proj.ID)
			threads := func() (n int) {
				if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM threads WHERE project_id = $1`, proj.ID).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			start := func(path, source string) (int, string) {
				rec := f.do(f.creatorTok, f.teamWS.ID, "POST", path, map[string]any{"projectId": proj.ID, "runOn": "cloud", "title": "Go on", "name": "Go on", "carryLocal": true, "localWorkSource": source})
				return rec.Code, rec.Body.String()
			}
			mustExecAPI(t, f.store, change, proj.ID)
			for _, path := range []string{"/api/threads", "/api/workstreams"} {
				for _, source := range []string{agreed, ""} {
					if code, body := start(path, source); code != http.StatusConflict || !strings.Contains(body, errCodeLocalWorkChanged) || threads() != 0 {
						t.Errorf("%s with %q: %d %s, %d threads", path, source, code, body, threads())
					}
				}
			}
			now := localWorkSource(f, f.creatorTok, proj.ID)
			if now == "" || now == agreed {
				t.Fatalf("the same source: %q", now)
			}
			if code, body := start("/api/threads", now); code != http.StatusCreated || threads() != 1 {
				t.Errorf("agreed again: %d %s", code, body)
			}
		})
	}
	t.Run("no Git address anymore", func(t *testing.T) { // a folder on one computer: nothing of it is offered or taken along
		proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "web", TargetID: mac.ID, Cwd: "/Users/creator/web", RepoURL: address, DefaultBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		agreed := localWorkSource(f, f.creatorTok, proj.ID)
		mustExecAPI(t, f.store, `UPDATE projects SET repo_url = '' WHERE id = $1`, proj.ID)
		for _, path := range []string{"/api/threads", "/api/workstreams"} {
			rec := f.do(f.creatorTok, f.teamWS.ID, "POST", path, map[string]any{"projectId": proj.ID, "runOn": "cloud", "title": "Go on", "name": "Go on", "carryLocal": true, "localWorkSource": agreed})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), errCodeDeviceOnly) {
				t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
			}
		}
		if now := localWorkSource(f, f.creatorTok, proj.ID); now != "" {
			t.Errorf("it is still offered: %q", now)
		}
	})
	t.Run("another person's agreement", func(t *testing.T) {
		proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "web", TargetID: mac.ID, Cwd: "/Users/creator/web", RepoURL: address, DefaultBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		body := map[string]any{"projectId": proj.ID, "runOn": "cloud", "title": "Go on", "carryLocal": true, "localWorkSource": localWorkSource(f, f.creatorTok, proj.ID)}
		if rec := f.do(f.editorTok, f.teamWS.ID, "POST", "/api/threads", body); rec.Code != http.StatusConflict {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
}

// A thread that a person started without its project's code never gets that code: on a device it would work in the project's
// folder, so it stays in the cloud, and nothing asks a device for work on its behalf.
func TestWithoutCodeHoldsForTheThreadsWholeLife(t *testing.T) {
	f := newSharingFixture(t)
	cloudOn(t, f)
	mac := creatorsDevice(f, "Creator Mac")
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.teamWS.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, address := range map[string]string{"a folder project": "", "a Git project": "https://github.com/octo/web.git"} {
		t.Run(name, func(t *testing.T) {
			proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: name, TargetID: mac.ID, Cwd: "/Users/creator/web", RepoURL: address, DefaultBranch: "main"})
			if err != nil {
				t.Fatal(err)
			}
			for _, captain := range []bool{false, true} {
				th := f.thread("workspace", captain)
				th.ProjectID, th.TargetID, th.RunOn = proj.ID, cloud.ID, "cloud"
				if th, err = f.store.UpdateThread(f.ctx, th); err == nil {
					_, err = f.store.UpsertCloudThreadSync(f.ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: th.WorkspaceID, ProjectID: proj.ID, Mode: "empty"})
				}
				if err != nil {
					t.Fatal(err)
				}
				path := "/api/threads/"
				if captain {
					path = "/api/captains/"
				}
				rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", path+th.ID, map[string]any{"targetId": mac.ID})
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "thread_without_code") {
					t.Errorf("%s: moved to the device: %d %s", path, rec.Code, rec.Body)
				}
				if now, err := f.store.GetThread(f.ctx, th.ID); err != nil || now.TargetID != cloud.ID || now.Cwd == proj.Cwd {
					t.Errorf("%s: it is on %q in %q, %v", path, now.TargetID, now.Cwd, err)
				}
				// An older server may have moved it. The way back to the cloud doesn't undo the choice either.
				mustExecAPI(t, f.store, `UPDATE threads SET target_id = $2, cwd = '/Users/creator/web' WHERE id = $1`, th.ID, mac.ID)
				if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", path+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
					t.Fatalf("%s: back to the cloud: %d %s", path, rec.Code, rec.Body)
				}
				row, err := f.store.GetCloudThreadSync(f.ctx, th.ID)
				if err != nil && !errors.Is(err, db.ErrNotFound) || row.Mode != "empty" || row.HandoffPending {
					t.Errorf("%s: the choice was forgotten: %+v, %v", path, row, err)
				}
				if noSnapshot, err := f.store.CloudThreadWorksOnFolder(f.ctx, th.ID); err != nil || !noSnapshot {
					t.Errorf("%s: it could start from the repository's snapshot, %v", path, err)
				}
			}
		})
	}
}

// A workstream runs in a folder of its own, by default the device's. Its cloud work goes to the project or waits, never there.
func TestAWorkstreamsCloudWorkNeverGoesToTheDefaultFolder(t *testing.T) {
	f := newSharingFixture(t)
	mac, other := creatorsDevice(f, "Creator Mac"), creatorsDevice(f, "Other Mac")
	other.DefaultCwd = "/Users/creator"
	if _, err := f.store.UpdateTarget(f.ctx, other); err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "notes", TargetID: mac.ID, Cwd: "/Users/creator/notes"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ target, cwd, want string }{{other.ID, "/Users/creator", ""}, {mac.ID, "/Users/creator/notes", "/Users/creator/notes"}} {
		th := protocol.Thread{WorkspaceID: f.teamWS.ID, ProjectID: proj.ID, TargetID: c.target, Cwd: c.cwd, IsCaptain: true, BotHome: "/Users/creator/.ton618/bots/x"}
		if got := f.srv.returnFolder(f.ctx, th); got != c.want {
			t.Errorf("on %s: %q, want %q", c.target, got, c.want)
		}
	}
}
