package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TestProjectFolders is TON-194: one project with several folders. Create with folders[] (first =
// primary = cwd), at most 10 (422 past it, nothing created), no duplicates, Make primary moves the
// home and keeps the old primary as a folder, Locate records a folder on another machine, Remove
// drops an extra folder but never the primary; a single-folder project reads as before.
func TestProjectFolders(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	email := "alice-" + randomHex(4) + "@example.com"
	alice, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: email, Name: "alice", EmailVerified: true, Provider: "email", ProviderUserID: email,
	})
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	suffix := randomHex(6)
	mac, linux := "dev-fmac-"+suffix, "dev-flinux-"+suffix
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM projects WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE node_id = ANY($1)`, []string{mac, linux})
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = ANY($1)`, []string{mac, linux})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = $1`, alice.ID)
	})
	for _, n := range []db.PairedDeviceRow{
		{NodeID: mac, WorkspaceID: ws.ID, Name: "Alice Mac", Hostname: "fmac", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: alice.ID},
		{NodeID: linux, WorkspaceID: ws.ID, Name: "Alice Linux", Hostname: "flinux", OS: "linux", Arch: "amd64", Kind: "device", Access: "personal", OwnerUserID: alice.ID},
	} {
		dev, err := store.CreatePairedDevice(ctx, n)
		if err != nil {
			t.Fatalf("device: %v", err)
		}
		if _, err := store.EnsureDeviceTarget(ctx, dev); err != nil {
			t.Fatalf("device target: %v", err)
		}
	}
	tMac, tLinux := db.DeviceTargetID(mac), db.DeviceTargetID(linux)
	macDirs := map[string]bool{"/Users/alice/web": true, "/Users/alice/api": true, "/Users/alice/docs": true}
	for i := 0; i < 12; i++ {
		macDirs[fmt.Sprintf("/Users/alice/f%d", i)] = true
	}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	hub.RegisterRuntime(&dirNode{id: mac, dirs: macDirs})
	hub.RegisterRuntime(&dirNode{id: linux, dirs: map[string]bool{"/home/alice/api": true, "/home/alice/web": true}})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub})
	router := srv.Router()
	tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, alice.ID, "test", "desktop")
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	do := func(method, path string, body any) *httptest.ResponseRecorder {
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
	names := func(p protocol.Project) string {
		out := []string{}
		for _, f := range p.Folders {
			n := f.Name
			if f.Primary {
				n += "*"
			}
			out = append(out, n)
		}
		return strings.Join(out, ",")
	}
	pathOn := func(f protocol.ProjectFolder, targetID string) string {
		for _, p := range f.Paths {
			if p.TargetID == targetID {
				return p.Path
			}
		}
		return ""
	}

	// A single-folder project: one primary folder whose paths are its locations.
	rec := do("POST", "/api/projects", map[string]any{"name": "solo", "targetId": tMac, "cwd": "/Users/alice/web"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create solo: %d %s", rec.Code, rec.Body.String())
	}
	solo := decode(rec)
	if names(solo) != "web*" || pathOn(solo.Folders[0], tMac) != "/Users/alice/web" {
		t.Fatalf("solo folders = %+v", solo.Folders)
	}

	// 11 folders at create: 422 and nothing created.
	eleven := []string{}
	for i := 0; i < 11; i++ {
		eleven = append(eleven, fmt.Sprintf("/Users/alice/f%d", i))
	}
	before, _ := store.ListProjects(ctx, ws.ID, true)
	rec = do("POST", "/api/projects", map[string]any{"name": "big", "targetId": tMac, "folders": eleven})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "too_many_folders") {
		t.Fatalf("11 folders: %d %s", rec.Code, rec.Body.String())
	}
	// A missing extra folder: refused, nothing created.
	rec = do("POST", "/api/projects", map[string]any{"name": "gap", "targetId": tMac, "folders": []string{"/Users/alice/web", "/Users/alice/nope"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "path_missing") {
		t.Fatalf("missing extra: %d %s", rec.Code, rec.Body.String())
	}
	if after, _ := store.ListProjects(ctx, ws.ID, true); len(after) != len(before) {
		t.Fatalf("a refused create left a project: %d → %d", len(before), len(after))
	}

	// Three folders: web (primary, cwd), api, docs.
	rec = do("POST", "/api/projects", map[string]any{"name": "stack", "targetId": tMac,
		"folders": []string{"/Users/alice/web", "/Users/alice/api", "/Users/alice/docs", "/Users/alice/api/"}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create stack: %d %s", rec.Code, rec.Body.String())
	}
	proj := decode(rec)
	if proj.Cwd != "/Users/alice/web" || names(proj) != "web*,api,docs" {
		t.Fatalf("stack = %s %s", proj.Cwd, names(proj))
	}
	if pathOn(proj.Folders[1], tMac) != "/Users/alice/api" {
		t.Fatalf("api path = %+v", proj.Folders[1])
	}

	// Duplicate add: 409, also for the same folder written with "~/" (the device resolves both).
	rec = do("POST", "/api/projects/"+proj.ID+"/folders", map[string]any{"targetId": tMac, "path": "/Users/alice/docs/"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "folder_exists") {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body.String())
	}
	// Up to 10, then 422 with nothing added.
	seven := []map[string]string{}
	for i := 0; i < 7; i++ {
		seven = append(seven, map[string]string{"path": fmt.Sprintf("/Users/alice/f%d", i)})
	}
	rec = do("POST", "/api/projects/"+proj.ID+"/folders", map[string]any{"targetId": tMac, "folders": seven})
	if rec.Code != http.StatusOK || len(decode(rec).Folders) != 10 {
		t.Fatalf("to 10: %d %s", rec.Code, rec.Body.String())
	}
	rec = do("POST", "/api/projects/"+proj.ID+"/folders", map[string]any{"targetId": tMac, "path": "/Users/alice/f9"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("11th: %d %s", rec.Code, rec.Body.String())
	}
	full := decode(do("GET", "/api/projects/"+proj.ID, nil))
	if len(full.Folders) != 10 {
		t.Fatalf("after refused 11th = %d folders", len(full.Folders))
	}
	// Remove one extra folder; the primary can't be removed.
	rec = do("DELETE", "/api/projects/"+proj.ID+"/folders/"+full.Folders[9].ID, nil)
	if rec.Code != http.StatusOK || len(decode(rec).Folders) != 9 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	rec = do("DELETE", "/api/projects/"+proj.ID+"/folders/"+full.Folders[0].ID, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "primary_folder") {
		t.Fatalf("remove primary: %d %s", rec.Code, rec.Body.String())
	}

	// The project on the Linux box too: web lives there, api is located there, docs is not there.
	rec = do("POST", "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": tLinux, "path": "/home/alice/web"})
	if rec.Code != http.StatusOK {
		t.Fatalf("add linux: %d %s", rec.Code, rec.Body.String())
	}
	apiID, docsID := full.Folders[1].ID, full.Folders[2].ID
	rec = do("PUT", "/api/projects/"+proj.ID+"/folders/"+docsID+"/paths/"+tLinux, map[string]any{"path": "/home/alice/docs"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "path_missing") {
		t.Fatalf("locate missing: %d %s", rec.Code, rec.Body.String())
	}
	rec = do("PUT", "/api/projects/"+proj.ID+"/folders/"+apiID+"/paths/"+tLinux, map[string]any{"path": "/home/alice/api"})
	if rec.Code != http.StatusOK {
		t.Fatalf("locate api: %d %s", rec.Code, rec.Body.String())
	}
	located := decode(rec)
	if pathOn(located.Folders[1], tLinux) != "/home/alice/api" || pathOn(located.Folders[0], tLinux) != "/home/alice/web" ||
		pathOn(located.Folders[2], tLinux) != "" {
		t.Fatalf("located = %+v", located.Folders[:3])
	}

	// Make api primary: the home stays on the Mac at api's path, the Linux checkout is api's,
	// and web keeps both its paths as an extra folder.
	rec = do("POST", "/api/projects/"+proj.ID+"/folders/"+apiID+"/primary", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("make primary: %d %s", rec.Code, rec.Body.String())
	}
	swapped := decode(rec)
	if swapped.TargetID != tMac || swapped.Cwd != "/Users/alice/api" || !strings.HasPrefix(names(swapped), "api*,") {
		t.Fatalf("swapped = %s %s %s", swapped.TargetID, swapped.Cwd, names(swapped))
	}
	var web protocol.ProjectFolder
	for _, f := range swapped.Folders {
		if f.Name == "web" {
			web = f
		}
	}
	if pathOn(web, tMac) != "/Users/alice/web" || pathOn(web, tLinux) != "/home/alice/web" || web.Primary {
		t.Fatalf("old primary = %+v", web)
	}
	linuxLoc := ""
	for _, l := range swapped.Locations {
		if l.TargetID == tLinux {
			linuxLoc = l.Path
		}
	}
	if linuxLoc != "/home/alice/api" {
		t.Fatalf("linux location after swap = %q (%+v)", linuxLoc, swapped.Locations)
	}
	// And back: web primary again, the order of the rest unchanged.
	rec = do("POST", "/api/projects/"+proj.ID+"/folders/"+web.ID+"/primary", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("swap back: %d %s", rec.Code, rec.Body.String())
	}
	back := decode(rec)
	if back.Cwd != "/Users/alice/web" || !strings.HasPrefix(names(back), "web*,api,docs,") {
		t.Fatalf("back = %s %s", back.Cwd, names(back))
	}
}

func TestProjectFoldersForImplicitPrimary(t *testing.T) {
	usable := locationTargets{"tgt-a": {ID: "tgt-a"}}
	p := protocol.Project{ID: "p", Name: "Web", TargetID: "tgt-a", Cwd: "/a/web/",
		Locations: []protocol.ProjectLocation{{TargetID: "tgt-a", Path: "/a/web/", Primary: true}}}
	got := projectFoldersFor(p, nil, usable)
	if len(got) != 1 || !got[0].Primary || got[0].Name != "web" || got[0].ID != "pf-p" || len(got[0].Paths) != 1 {
		t.Fatalf("implicit primary = %+v", got)
	}
	rows := []db.ProjectFolderRow{
		{ID: "x", ProjectID: "p", Name: "api", Paths: []protocol.ProjectFolderPath{{TargetID: "tgt-a", Path: "/a/api"}, {TargetID: "tgt-teammate", Path: "/secret"}}},
	}
	got = projectFoldersFor(p, rows, usable)
	if len(got) != 2 || got[1].Name != "api" || len(got[1].Paths) != 1 || got[1].Paths[0].Path != "/a/api" {
		t.Fatalf("extras = %+v", got)
	}
	if cloud := projectFoldersFor(protocol.Project{ID: "c", RepoURL: "https://github.com/a/b"}, nil, usable); cloud != nil {
		t.Fatalf("cloud project folders = %+v", cloud)
	}
}
