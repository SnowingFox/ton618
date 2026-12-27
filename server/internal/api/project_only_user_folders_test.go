package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// How a project of one person is decided from all of its folders, and stays on its device (TON-369).

// secondDevice is another computer of person's, with folders.
func (f *gitFolders) secondDevice(person string, folders ...string) string {
	f.t.Helper()
	dev, err := f.store.CreatePairedDevice(f.ctx, db.PairedDeviceRow{NodeID: "dev-second-" + randomHex(6), WorkspaceID: f.ws, Name: "Second", Hostname: "second", OS: "linux", Arch: "amd64", Kind: "device", Access: "personal", OwnerUserID: person})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.EnsureDeviceTarget(f.ctx, dev); err != nil {
		f.t.Fatal(err)
	}
	dirs := map[string]bool{}
	for _, d := range folders {
		dirs[d] = true
	}
	f.srv.nodeHub.RegisterRuntime(&dirNode{id: dev.NodeID, dirs: dirs})
	return db.DeviceTargetID(dev.NodeID)
}

// A project is shared only when every folder in it has an address that works, in whatever order they
// were picked. The dialog's check and the creation say the same, and which folder is the reason.
func TestEveryFolderDecidesWhoSeesTheProject(t *testing.T) {
	f := newGitFolders(t)
	good, local, hidden, second := f.folder("good", gitHubPrivate), f.folder("local", ""), f.folder("hidden", onlyBobsRepo), f.folder("second", gitHubPublic)
	for _, c := range []struct {
		name    string
		folders []string
		because string
	}{
		{"good first", []string{good, local}, local},
		{"local first", []string{local, good}, local},
		{"in the middle", []string{good, hidden, second}, hidden},
		{"all good", []string{good, second}, ""},
	} {
		rec := f.as(f.ada, "POST", "/api/projects/check-folder", map[string]any{"targetId": f.mac(f.ada), "folders": c.folders})
		var check protocol.ProjectFolderCheck
		if err := json.Unmarshal(rec.Body.Bytes(), &check); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		if check.OnlyYou != (c.because != "") || check.Folder != c.because || (c.because != "" && !strings.HasPrefix(check.Check.Message, db.FolderNameFromPath(c.because, "")+": ")) {
			t.Errorf("%s: the dialog reads %+v", c.name, check)
		}
		p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": c.name, "targetId": f.mac(f.ada), "folders": c.folders}), http.StatusCreated)
		if (p.OnlyUserID == f.ada) != (c.because != "") || (p.RepoURL == "") != (c.because != "") || len(p.Folders) != len(c.folders) {
			t.Errorf("%s: only for %q, address %q, %d folders", c.name, p.OnlyUserID, p.RepoURL, len(p.Folders))
		}
	}
	mustExecAPI(t, f.store, `UPDATE workspaces SET allow_private_threads = FALSE WHERE id = $1`, f.ws)
	for _, folders := range [][]string{{good, local}, {local, good}} {
		if rec := f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "no", "targetId": f.mac(f.ada), "folders": folders}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "local: ") {
			t.Errorf("without private threads: %d %s", rec.Code, rec.Body)
		}
	}
}

// One folder without a usable address keeps the cloud closed and the project unshared, and a project
// that is open takes none.
func TestAFolderWithoutAnAddressKeepsTheProjectClosed(t *testing.T) {
	f := newGitFolders(t)
	good, local := f.folder("good", gitHubPrivate), f.folder("local", "")
	p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "both", "targetId": f.mac(f.ada), "folders": []string{good, local}}), http.StatusCreated)
	path := "/api/projects/" + p.ID
	var look protocol.ProjectGitAddress
	if err := json.Unmarshal(f.as(f.ada, "GET", path+"/git-address", nil).Body.Bytes(), &look); err != nil || look.Check.OK || !strings.HasPrefix(look.Check.Message, "local: ") {
		t.Errorf("checking again: %+v %v", look, err)
	}
	if rec := f.as(f.ada, "PATCH", path, map[string]any{"repoUrl": gitHubPrivate}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "local: ") {
		t.Errorf("saved the first folder's address: %d %s", rec.Code, rec.Body)
	}
	i := slices.IndexFunc(p.Folders, func(d protocol.ProjectFolder) bool { return !d.Primary })
	f.read(f.as(f.ada, "DELETE", path+"/folders/"+p.Folders[i].ID, nil), http.StatusOK)
	if got := f.read(f.as(f.ada, "PATCH", path, map[string]any{"repoUrl": gitHubPrivate}), http.StatusOK); got.RepoURL != gitHubPrivate || got.OnlyUserID != f.ada {
		t.Errorf("without that folder: %q, only for %q", got.RepoURL, got.OnlyUserID)
	}

	shared := f.create(f.ada, "shared", gitHubPublic)
	for _, open := range []string{p.ID, shared.ID} {
		rec := f.as(f.ada, "POST", "/api/projects/"+open+"/folders", map[string]any{"targetId": f.mac(f.ada), "path": local})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Add it as a project of its own") {
			t.Errorf("an open project took it: %d %s", rec.Code, rec.Body)
		}
		if got := f.read(f.as(f.ada, "POST", "/api/projects/"+open+"/folders", map[string]any{"targetId": f.mac(f.ada), "path": f.folder("other-"+open[:4], gitHubPublic)}), http.StatusOK); len(got.Folders) != 2 {
			t.Errorf("a reachable one: %d folders", len(got.Folders))
		}
	}
	if now, _ := f.store.GetProject(f.ctx, shared.ID); now.OnlyUserID != "" {
		t.Error("adding a folder made a shared project private")
	}
}

// A folder that only its person may see never lands in a project that others see: not in one from before that stayed the
// workspace's, and not in one that is shared while the folder is being added.
func TestAFolderOfOnePersonStaysOutOfASharedProject(t *testing.T) {
	f := newGitFolders(t)
	drafts := map[string]any{"targetId": f.mac(f.ada), "path": f.folder("local-drafts", "")}
	refused := func(id string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusConflict {
			t.Errorf("added: %d %s", rec.Code, rec.Body)
		}
		if seen := f.as(f.bob, "GET", "/api/projects/"+id, nil); seen.Code != http.StatusOK || strings.Contains(seen.Body.String(), "local-drafts") {
			t.Errorf("another member sees %d %s", seen.Code, seen.Body)
		}
	}
	legacy := f.createShared(f.ada, "legacy", "")
	refused(legacy.ID, f.as(f.ada, "POST", "/api/projects/"+legacy.ID+"/folders", drafts))
	with := f.read(f.as(f.ada, "POST", "/api/projects/"+legacy.ID+"/folders", map[string]any{"targetId": f.mac(f.ada), "path": f.folder("reachable", gitHubPublic)}), http.StatusOK)
	refused(legacy.ID, f.as(f.ada, "PUT", "/api/projects/"+legacy.ID+"/folders/"+extraOf(t, with).ID+"/paths/"+f.mac(f.ada), map[string]any{"path": drafts["path"]}))

	own := f.create(f.ada, "own", "")
	sharing, err := f.store.Pool().Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sharing.Rollback(context.Background()) }()
	if _, err := sharing.Exec(f.ctx, `UPDATE projects SET only_user_id = '', repo_url = $2 WHERE id = $1`, own.ID, gitHubPrivate); err != nil {
		t.Fatal(err)
	}
	added := make(chan *httptest.ResponseRecorder, 1)
	go func() { added <- f.as(f.ada, "POST", "/api/projects/"+own.ID+"/folders", drafts) }()
	for waits, until := false, time.Now().Add(20*time.Second); !waits; time.Sleep(5 * time.Millisecond) {
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))`,
			int(sharing.Conn().PgConn().PID())).Scan(&waits); err != nil || time.Now().After(until) {
			t.Fatalf("the folder didn't wait for the project: %v", err)
		}
	}
	if err := sharing.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	refused(own.ID, <-added)
}

// Without a saved address the project stays on the device it was made on: no thread, folder or move to
// another computer of the same person, also when a folder there was recorded before.
func TestOnlyUserProjectStaysOnItsDevice(t *testing.T) {
	f := newGitFolders(t)
	const there = "/home/bob/myrepo"
	mustExecAPI(t, f.store, `UPDATE workspace_members SET role = 'admin' WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.bob) // folders are for admins
	second := f.secondDevice(f.bob, there)
	p := f.read(f.as(f.bob, "POST", "/api/projects", map[string]any{"name": "local", "targetId": f.mac(f.bob), "cwd": f.folder("local", onlyBobsRepo)}), http.StatusCreated)
	path := "/api/projects/" + p.ID
	var th, captain protocol.Thread
	_ = json.Unmarshal(f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "title": "here"}).Body.Bytes(), &th)
	_ = json.Unmarshal(f.as(f.bob, "POST", "/api/captains", map[string]any{"projectId": p.ID, "title": "c"}).Body.Bytes(), &captain)
	if th.TargetID != f.mac(f.bob) || captain.TargetID != f.mac(f.bob) {
		t.Fatalf("on its own device: thread on %q, captain on %q", th.TargetID, captain.TargetID)
	}
	elsewhere := []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", path + "/locations", map[string]any{"targetId": second, "path": there}},
		{"POST", path + "/folders", map[string]any{"targetId": second, "path": there}},
		{"PATCH", path, map[string]any{"targetId": second, "cwd": there}},
		{"POST", "/api/threads", map[string]any{"projectId": p.ID, "targetId": second}},
		{"PATCH", "/api/threads/" + th.ID, map[string]any{"targetId": second}},
		{"POST", "/api/captains", map[string]any{"projectId": p.ID, "targetId": second, "title": "c2"}},
		{"PATCH", "/api/captains/" + captain.ID, map[string]any{"targetId": second}},
		{"POST", "/api/workstreams", map[string]any{"projectId": p.ID, "targetId": second, "name": "w"}},
	}
	for _, c := range elsewhere {
		if rec := f.as(f.bob, c.method, c.path, c.body); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "is a folder on one computer and runs only there") {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	// Recorded before, and a thread that is there already: it doesn't start.
	if err := f.store.PutProjectCheckoutPath(f.ctx, p.ID, second, there, false); err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.GetTarget(f.ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	moved := th
	moved.TargetID, moved.Cwd = second, ""
	where := func() (turn.ThreadFolder, error) {
		return turn.NewCoordinator(f.store, f.srv.nodeHub, nil, nil, nil).ThreadFolder(f.ctx, moved, tgt, nil)
	}
	if got, err := where(); err == nil || !strings.Contains(err.Error(), "runs only there") {
		t.Errorf("a thread there works in %q, %v", got.Cwd, err)
	}
	// Forgetting its own device doesn't move it to the other one.
	if rec := f.as(f.bob, "DELETE", path+"/locations/"+f.mac(f.bob), nil); rec.Code != http.StatusConflict {
		t.Errorf("forgot its own device: %d %s", rec.Code, rec.Body)
	}

	// With an address that works all of this opens up, and it is still only his.
	if got := f.read(f.as(f.bob, "PATCH", path, map[string]any{"repoUrl": gitHubPrivate}), http.StatusOK); got.OnlyUserID != f.bob {
		t.Fatalf("only for %q", got.OnlyUserID)
	}
	if got, err := where(); err != nil || got.Cwd != there {
		t.Errorf("with an address: %q %v", got.Cwd, err)
	}
	if rec := f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "targetId": second}); rec.Code != http.StatusCreated {
		t.Errorf("with an address: %d %s", rec.Code, rec.Body)
	}
}

// Removing its computer leaves a folder project without one, whoever sees it. It isn't handed to another computer.
func TestRemovingItsDeviceMovesNoOnlyUserProject(t *testing.T) {
	f := newGitFolders(t)
	device := f.secondDevice(f.bob, "/home/bob/x")
	own, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: device, Name: "own", Cwd: "/home/bob/x", OnlyUserID: f.bob})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: device, Name: "shared", Cwd: "/home/bob/x"})
	if err != nil {
		t.Fatal(err)
	}
	reachable, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: device, Name: "reachable", Cwd: "/home/bob/x", RepoURL: gitHubPublic})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteTarget(f.ctx, device); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{own.ID, shared.ID} {
		if now, err := f.store.GetProject(f.ctx, id); err != nil || now.TargetID != "" || now.RunsOn.Cloud || len(now.RunsOn.Devices) != 0 {
			t.Errorf("%s is on %q now and runs on %+v, %v", now.Name, now.TargetID, now.RunsOn, err)
		}
	}
	if now, err := f.store.GetProject(f.ctx, reachable.ID); err != nil || now.TargetID == "" {
		t.Errorf("one with an address is on %q now, %v", now.TargetID, err)
	}
	if rec := f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": own.ID}); rec.Code != http.StatusConflict {
		t.Errorf("a thread started somewhere: %d %s", rec.Code, rec.Body)
	}
}

// A folder that can't be a workspace project is never made personal without asking, and a check that
// failed is never taken for "everybody".
func TestCreatingAsksAgainWhenTheAnswerChanged(t *testing.T) {
	f := newGitFolders(t)
	count := func() (n int) {
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM projects WHERE workspace_id = $1`, f.ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	add := func(name, origin string, said map[string]any) (int, protocol.Project, protocol.ProjectFolderCheck) {
		body := map[string]any{"name": name, "targetId": f.mac(f.ada), "cwd": f.folder(name, origin)}
		for k, v := range said {
			body[k] = v
		}
		path := "/api/projects"
		if said["scope"] != nil {
			path += "/scoped"
		}
		rec := f.as(f.ada, "POST", path, body)
		var p protocol.Project
		var again struct {
			Code        string
			FolderCheck protocol.ProjectFolderCheck
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		_ = json.Unmarshal(rec.Body.Bytes(), &again)
		if rec.Code == http.StatusConflict && again.Code != "project_only_you" {
			t.Errorf("%s: %s", name, rec.Body)
		}
		return rec.Code, p, again.FolderCheck
	}
	for name, asked := range map[string]map[string]any{"scope": {"scope": "workspace"}, "older dialog": {"onlyYou": false}} {
		before := count()
		code, _, check := add(name, "", asked)
		if code != http.StatusConflict || !check.OnlyYou || check.Check.Status != "no_remote" || count() != before {
			t.Errorf("%s: %d, the answer is %+v", name, code, check)
		}
		// Having read that, they create it for themselves.
		if code, p, _ := add(name+"-again", "", map[string]any{"scope": "personal"}); code != http.StatusCreated || p.OnlyUserID != f.ada {
			t.Errorf("%s: %d, only for %q", name, code, p.OnlyUserID)
		}
	}
	code, p, _ := add("unchecked", gitHubPrivate, map[string]any{"scope": "workspace", "notChecked": true})
	if code != http.StatusCreated || p.OnlyUserID != f.ada || p.RepoURL != "" {
		t.Errorf("not checked: %d, only for %q, address %q", code, p.OnlyUserID, p.RepoURL)
	}
	// A client that shows nothing gets what is true now, and reads it in the answer.
	if code, p, _ := add("no-dialog", "", nil); code != http.StatusCreated || p.OnlyUserID != f.ada || p.GitCheck == nil || p.GitCheck.OK {
		t.Errorf("without a dialog: %d %+v", code, p)
	}
}

// A thread whose stated visibility doesn't fit its project is refused, not quietly changed.
func TestAThreadStatedForEverybodyIsRefusedInAnOnlyUserProject(t *testing.T) {
	f := newGitFolders(t)
	p := f.create(f.bob, "own", "")
	rec := f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "visibility": "workspace"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Only you can open this thread's project") {
		t.Errorf("stated for everybody: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []map[string]any{{"projectId": p.ID}, {"projectId": p.ID, "visibility": "private"}} {
		var th protocol.Thread
		rec := f.as(f.bob, "POST", "/api/threads", body)
		if err := json.Unmarshal(rec.Body.Bytes(), &th); err != nil || rec.Code != http.StatusCreated || th.Visibility != "private" {
			t.Errorf("%v: %d %q", body, rec.Code, th.Visibility)
		}
	}
}

// By id each thing of the project answers its person, and everybody else exactly 404.
func TestEachThingOfAnOnlyUserProjectIs404ForOthers(t *testing.T) {
	f := newOnlyBobs(t)
	env, err := f.srv.envs.GetForProject(f.ctx, f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := "/api/projects/" + f.project.ID
	for _, path := range []string{p, p + "/git-address", p + "/overview", p + "/files", p + "/folders", p + "/prs", p + "/environment", p + "/cloud-snapshots",
		p + "/cloud-folder-copy", "/api/threads/" + f.thread.ID, "/api/threads/" + f.thread.ID + "/context", "/api/captains/" + f.captain.ID, "/api/captains/" + f.captain.ID + "/crew",
		"/api/issues/" + f.issue.ID, "/api/issues/" + f.issue.Code, "/api/issues/" + f.issue.ID + "/events", "/api/automations/" + f.automate.ID,
		"/api/environments/" + env.ID + "/versions", "/api/environments/" + env.ID + "/prebuilds"} {
		if rec := f.as(f.bob, "GET", path, nil); rec.Code != http.StatusOK {
			t.Errorf("%s: Bob gets %d %.200s", path, rec.Code, rec.Body)
		}
		for who, person := range map[string]string{"owner": f.ada, "admin": f.eve, "member": f.dan} {
			if rec := f.as(person, "GET", path, nil); rec.Code != http.StatusNotFound {
				t.Errorf("%s: the %s gets %d, want 404", path, who, rec.Code)
			}
		}
	}
}
