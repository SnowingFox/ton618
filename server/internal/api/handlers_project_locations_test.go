package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// dirNode is a connected device whose shell knows a fixed set of folders: "[ -d $p ]" checks
// pass for them (printing the path), mkdir/git init creates one, everything else fails.
type dirNode struct {
	id     string
	mu     sync.Mutex
	dirs   map[string]bool
	nonGit map[string]bool
	ran    []string
}

func (n *dirNode) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: n.id, Status: protocol.NodeStatusOnline}
}

func (n *dirNode) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return &fakeGHTarget{execFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.ran = append(n.ran, req.Command)
		// p='<path>' (or "$HOME/"'<rel>') on the first line.
		first := strings.SplitN(req.Command, "\n", 2)[0]
		first = strings.SplitN(first, ";", 2)[0]
		p := strings.TrimPrefix(first, "p=")
		p = strings.ReplaceAll(p, `"$HOME/"`, "/home/me/")
		p = strings.Trim(p, "'")
		p = strings.ReplaceAll(p, "''", "")
		p = strings.ReplaceAll(p, "'", "")
		switch {
		case strings.Contains(req.Command, "TON618_GIT_ROOT="):
			if !n.dirs[p] {
				return &target.ExecResult{ExitCode: 2}, nil
			}
			isGit := "1"
			if n.nonGit[p] {
				isGit = "0"
			}
			return &target.ExecResult{ExitCode: 0, Stdout: "TON618_GIT_ROOT=" + isGit + "\t" + p + "\t/home/me\n"}, nil
		case strings.Contains(req.Command, "mkdir -p"):
			n.dirs[p] = true
			return &target.ExecResult{ExitCode: 0, Stdout: p + "\n"}, nil
		case n.dirs[p]:
			return &target.ExecResult{ExitCode: 0, Stdout: p + "\n"}, nil
		}
		return &target.ExecResult{ExitCode: 1}, nil
	}}, nil
}

func (n *dirNode) ReadFile(context.Context, string) ([]byte, error) { return nil, nil }
func (n *dirNode) HTTPGetLocal(context.Context, string) ([]byte, int, error) {
	return nil, 0, nil
}
func (n *dirNode) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return nil, nil
}
func (n *dirNode) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, nil
}

// TestProjectLocationsAcrossMachines is TON-161: a project lives on several of a person's own
// devices; each caller sees only the locations on devices they may use; adding records an
// existing folder (or refuses a missing one without a repository); forgetting the home moves it
// to another location; the last one can't be forgotten. Empty projects need a device.
func TestProjectLocationsAcrossMachines(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, ws := provision("alice")
	bob, _ := provision("bob")
	if err := store.AddWorkspaceMember(ctx, ws.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	suffix := randomHex(6)
	mac, linux, bobMac := "dev-amac-"+suffix, "dev-alinux-"+suffix, "dev-bmac-"+suffix
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM projects WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE node_id = ANY($1)`, []string{mac, linux, bobMac})
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = ANY($1)`, []string{mac, linux, bobMac})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = $1`, bob.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID})
	})
	for _, n := range []db.PairedDeviceRow{
		{NodeID: mac, WorkspaceID: ws.ID, Name: "Alice Mac", Hostname: "amac", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: alice.ID},
		{NodeID: linux, WorkspaceID: ws.ID, Name: "Alice Linux", Hostname: "alinux", OS: "linux", Arch: "amd64", Kind: "device", Access: "personal", OwnerUserID: alice.ID},
		{NodeID: bobMac, WorkspaceID: ws.ID, Name: "Bob Mac", Hostname: "bmac", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: bob.ID},
	} {
		dev, err := store.CreatePairedDevice(ctx, n)
		if err != nil {
			t.Fatalf("device %s: %v", n.NodeID, err)
		}
		if _, err := store.EnsureDeviceTarget(ctx, dev); err != nil {
			t.Fatalf("device target: %v", err)
		}
	}
	tMac, tLinux, tBob := db.DeviceTargetID(mac), db.DeviceTargetID(linux), db.DeviceTargetID(bobMac)

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	macNode := &dirNode{id: mac, dirs: map[string]bool{"/Users/alice/web": true}}
	linuxNode := &dirNode{id: linux, dirs: map[string]bool{"/home/alice/web": true}}
	bobNode := &dirNode{id: bobMac, dirs: map[string]bool{"/Users/bob/web": true}}
	hub.RegisterRuntime(macNode)
	hub.RegisterRuntime(linuxNode)
	hub.RegisterRuntime(bobNode)

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub})
	router := srv.Router()
	session := func(uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok, bobTok := session(alice.ID), session(bob.ID)
	do := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Workspace-ID", ws.ID)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder) protocol.Project {
		t.Helper()
		var p protocol.Project
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
		return p
	}
	locs := func(p protocol.Project) map[string]protocol.ProjectLocation {
		out := map[string]protocol.ProjectLocation{}
		for _, l := range p.Locations {
			out[l.TargetID] = l
		}
		return out
	}

	// A folder project on Alice's Mac.
	rec := do(aliceTok, "POST", "/api/projects", map[string]any{"name": "web", "targetId": tMac, "cwd": "/Users/alice/web"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	proj := decode(rec)
	if l := locs(proj); len(l) != 1 || !l[tMac].Primary || l[tMac].Path != "/Users/alice/web" {
		t.Fatalf("create locations = %+v", proj.Locations)
	}

	// Without an address it stays on this computer.
	rec = do(aliceTok, "POST", "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": tLinux, "path": "/home/alice/web"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "project_device_only") {
		t.Fatalf("a folder on a second computer: %d %s", rec.Code, rec.Body.String())
	}
	mustExecAPI(t, store, `UPDATE projects SET only_user_id = '', repo_url = 'https://github.com/acme/web.git' WHERE id = $1`, proj.ID)
	// The home target can't be added twice.
	rec = do(aliceTok, "POST", "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": tMac, "path": "/Users/alice/web"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already_primary") {
		t.Fatalf("already primary: %d %s", rec.Code, rec.Body.String())
	}
	// Bob can't add a location on Alice's personal device.
	rec = do(bobTok, "POST", "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": tLinux, "path": "/home/alice/web"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("teammate device: %d %s", rec.Code, rec.Body.String())
	}
	// Alice adds her Linux box; Bob adds his own Mac.
	rec = do(aliceTok, "POST", "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": tLinux, "path": "/home/alice/web"})
	if rec.Code != http.StatusOK {
		t.Fatalf("add linux: %d %s", rec.Code, rec.Body.String())
	}
	if l := locs(decode(rec)); len(l) != 2 || l[tLinux].Path != "/home/alice/web" || l[tLinux].Primary {
		t.Fatalf("after add = %+v", l)
	}
	rec = do(bobTok, "POST", "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": tBob, "path": "/Users/bob/web"})
	if rec.Code != http.StatusOK {
		t.Fatalf("bob add: %d %s", rec.Code, rec.Body.String())
	}
	// Bob sees only his own location; Alice never sees Bob's path (list and detail).
	if l := locs(decode(rec)); len(l) != 1 || l[tBob].Path != "/Users/bob/web" {
		t.Fatalf("bob sees %+v", l)
	}
	rec = do(aliceTok, "GET", "/api/projects", nil)
	var list []protocol.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 {
		t.Fatalf("list = %s", rec.Body.String())
	}
	if l := locs(list[0]); len(l) != 2 || l[tBob].Path != "" {
		t.Fatalf("alice list locations = %+v", l)
	}
	rec = do(aliceTok, "GET", "/api/projects/"+proj.ID, nil)
	if strings.Contains(rec.Body.String(), "/Users/bob/web") {
		t.Fatalf("alice detail leaks bob's path: %s", rec.Body.String())
	}

	// A thread for this project on Alice's Linux box starts in the recorded folder.
	rec = do(aliceTok, "POST", "/api/threads", map[string]any{"projectId": proj.ID, "targetId": tLinux, "title": "On linux", "harness": "claude-code"})
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("thread: %d %s", rec.Code, rec.Body.String())
	}
	var th protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &th)
	linuxTgt, err := store.GetTarget(ctx, tLinux)
	if err != nil {
		t.Fatal(err)
	}
	if folder, err := turn.NewCoordinator(store, nil, nil, nil, nil).ThreadFolder(ctx, th, linuxTgt, nil); err != nil || folder.Cwd != "/home/alice/web" {
		t.Fatalf("the thread works in %+v, %v, want the recorded folder", folder, err)
	}

	// Forgetting the Mac (home) moves the project's home to the Linux box.
	rec = do(aliceTok, "DELETE", "/api/projects/"+proj.ID+"/locations/"+tMac, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("forget home: %d %s", rec.Code, rec.Body.String())
	}
	moved := decode(rec)
	if moved.TargetID != tLinux || moved.Cwd != "/home/alice/web" {
		t.Fatalf("promoted = %s %s", moved.TargetID, moved.Cwd)
	}
	if l := locs(moved); len(l) != 1 || !l[tLinux].Primary {
		t.Fatalf("after promote = %+v", l)
	}
	// Alice's last location can't be forgotten (Bob's own record doesn't count for her).
	rec = do(aliceTok, "DELETE", "/api/projects/"+proj.ID+"/locations/"+tLinux, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "last_location") {
		t.Fatalf("last location: %d %s", rec.Code, rec.Body.String())
	}
	// Bob forgets his own; he can't touch Alice's.
	if rec = do(bobTok, "DELETE", "/api/projects/"+proj.ID+"/locations/"+tLinux, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bob forgets alice's: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(bobTok, "DELETE", "/api/projects/"+proj.ID+"/locations/"+tBob, nil); rec.Code != http.StatusOK {
		t.Fatalf("bob forgets his: %d %s", rec.Code, rec.Body.String())
	}

	// Empty projects: a device is required; the folder defaults under the workbench.
	if rec = do(aliceTok, "POST", "/api/projects", map[string]any{"name": "Scratch", "empty": true, "targetId": "cloud"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty on cloud: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(aliceTok, "POST", "/api/projects", map[string]any{"name": "Scratch", "empty": true, "targetId": tMac, "repoUrl": "https://github.com/a/b.git"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty with repo: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(aliceTok, "POST", "/api/projects", map[string]any{"name": "My Scratch", "empty": true, "targetId": tMac})
	if rec.Code != http.StatusCreated {
		t.Fatalf("empty: %d %s", rec.Code, rec.Body.String())
	}
	empty := decode(rec)
	if empty.Cwd != "/home/me/.ton618/workbench/my-scratch" || empty.TargetID != tMac {
		t.Fatalf("empty project = %s %s", empty.TargetID, empty.Cwd)
	}
	foundInit := false
	for _, c := range macNode.ran {
		if strings.Contains(c, "git init -q") {
			foundInit = true
		}
	}
	if !foundInit {
		t.Fatalf("empty project should git init on the device: %v", macNode.ran)
	}
}

func TestProjectLocationsForFilters(t *testing.T) {
	usable := locationTargets{"tgt-a": {ID: "tgt-a"}, "tgt-b": {ID: "tgt-b"}}
	p := protocol.Project{ID: "p", TargetID: "tgt-a", Cwd: "/a"}
	rows := []db.ProjectCheckoutRow{
		{ProjectID: "p", TargetID: "tgt-a", Path: "/stale"}, // the home target: its cwd wins
		{ProjectID: "p", TargetID: "tgt-b", Path: "/b", Legacy: true},
		{ProjectID: "p", TargetID: "tgt-teammate", Path: "/secret"},
	}
	got := projectLocationsFor(p, rows, usable)
	if len(got) != 2 || !got[0].Primary || got[0].Path != "/a" || got[1].Path != "/b" || !got[1].Legacy {
		t.Fatalf("locations = %+v", got)
	}
	// A cloud project has no home; its device checkouts still show.
	cloud := projectLocationsFor(protocol.Project{ID: "p"}, rows, usable)
	if len(cloud) != 2 || cloud[0].Primary {
		t.Fatalf("cloud locations = %+v", cloud)
	}
	// Home on a teammate's device: hidden.
	other := projectLocationsFor(protocol.Project{ID: "p", TargetID: "tgt-teammate", Cwd: "/x"}, nil, usable)
	if len(other) != 0 {
		t.Fatalf("teammate home leaked: %+v", other)
	}
}

// TestListThreadsParticipantMe: GET /api/threads?participant=me is the caller's own and shared
// threads (TON-161 sidebar), archived=only is the Archived tab.
func TestListThreadsParticipantMe(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, ws := provision("alice")
	bob, _ := provision("bob")
	if err := store.AddWorkspaceMember(ctx, ws.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = $1`, bob.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID})
	})
	mk := func(title, owner string, editors []string, archived bool) {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Cwd: "/tmp", Title: title, TitleSource: "user",
			Harness: protocol.HarnessClaudeCode, ModelKey: "m", PermissionMode: "bypassPermissions",
			Status: protocol.ThreadStatusIdle, Visibility: "workspace", CreatedByUserID: owner, EditorUserIDs: editors,
		})
		if err != nil {
			t.Fatalf("thread: %v", err)
		}
		if archived {
			th.Archived = true
			if _, err := store.UpdateThread(ctx, th); err != nil {
				t.Fatalf("archive: %v", err)
			}
		}
	}
	mk("alice-1", alice.ID, nil, false)
	mk("bob-1", bob.ID, nil, false)
	mk("bob-shared", bob.ID, []string{alice.ID}, false)
	mk("alice-old", alice.ID, nil, true)

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: node.NewNodeHub(db.DefaultWorkspaceID, nil)})
	router := srv.Router()
	tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, alice.ID, "test", "desktop")
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	titles := func(q string) []string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/threads?"+q, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Workspace-ID", ws.ID)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q, rec.Code, rec.Body.String())
		}
		var list []protocol.Thread
		_ = json.Unmarshal(rec.Body.Bytes(), &list)
		out := []string{}
		for _, th := range list {
			out = append(out, th.Title)
		}
		return out
	}
	join := func(s []string) string { return strings.Join(s, ",") }
	if got := titles("participant=me"); len(got) != 2 || !strings.Contains(join(got), "alice-1") || !strings.Contains(join(got), "bob-shared") {
		t.Fatalf("mine = %v", got)
	}
	if got := titles(""); len(got) != 3 {
		t.Fatalf("all = %v", got)
	}
	if got := titles("archived=only"); join(got) != "alice-old" {
		t.Fatalf("archived only = %v", got)
	}
	if got := titles("participant=" + bob.ID); len(got) != 2 {
		t.Fatalf("bob's = %v", got)
	}
}
