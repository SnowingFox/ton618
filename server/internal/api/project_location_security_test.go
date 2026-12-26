package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TON-298: A plain workspace member MUST NOT be able to remove a shared project's home target
// (hijacking proj.TargetID onto their personal laptop and removing the shared checkout for all
// teammates), nor delete/add locations on shared targets they don't own, nor replace a shared
// home target even if they own the shared device.
func TestProjectHomeTargetHijackBlockedForNonAdmin(t *testing.T) {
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
	owner, ws := provision("owner")
	member, _ := provision("member")
	if err := store.AddWorkspaceMember(ctx, ws.ID, member.ID, "member"); err != nil {
		t.Fatalf("add member: %v", err)
	}

	suffix := randomHex(6)
	sharedNodeID := "dev-shared-" + suffix
	shared2NodeID := "dev-shared2-" + suffix
	memberSharedNodeID := "dev-mshared-" + suffix
	memberLaptopNodeID := "dev-mlaptop-" + suffix
	memberLinuxNodeID := "dev-mlinux-" + suffix

	ownerLaptopNodeID := "dev-olaptop-" + suffix

	allNodes := []string{sharedNodeID, shared2NodeID, memberSharedNodeID, memberLaptopNodeID, memberLinuxNodeID, ownerLaptopNodeID}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM projects WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM execution_targets WHERE node_id = ANY($1)`, allNodes)
		_, _ = store.Pool().Exec(bg, `DELETE FROM nodes WHERE id = ANY($1)`, allNodes)
		_, _ = store.Pool().Exec(bg, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = $1`, member.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, member.ID})
	})

	for _, d := range []db.PairedDeviceRow{
		{NodeID: sharedNodeID, WorkspaceID: ws.ID, Name: "Team Server", Hostname: "srv1", OS: "linux", Arch: "amd64", Kind: "device", Access: "shared", OwnerUserID: owner.ID},
		{NodeID: shared2NodeID, WorkspaceID: ws.ID, Name: "Team Server 2", Hostname: "srv2", OS: "linux", Arch: "amd64", Kind: "device", Access: "shared", OwnerUserID: owner.ID},
		{NodeID: memberSharedNodeID, WorkspaceID: ws.ID, Name: "Member Shared Box", Hostname: "msrv", OS: "linux", Arch: "amd64", Kind: "device", Access: "shared", OwnerUserID: member.ID},
		{NodeID: memberLaptopNodeID, WorkspaceID: ws.ID, Name: "Member Laptop", Hostname: "mlap", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: member.ID},
		{NodeID: memberLinuxNodeID, WorkspaceID: ws.ID, Name: "Member Linux", Hostname: "mlin", OS: "linux", Arch: "amd64", Kind: "device", Access: "personal", OwnerUserID: member.ID},
		{NodeID: ownerLaptopNodeID, WorkspaceID: ws.ID, Name: "Owner Laptop", Hostname: "olap", OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: owner.ID},
	} {
		dev, err := store.CreatePairedDevice(ctx, d)
		if err != nil {
			t.Fatalf("create device %s: %v", d.NodeID, err)
		}
		if _, err := store.EnsureDeviceTarget(ctx, dev); err != nil {
			t.Fatalf("ensure device target %s: %v", d.NodeID, err)
		}
	}
	tShared := db.DeviceTargetID(sharedNodeID)
	tShared2 := db.DeviceTargetID(shared2NodeID)
	tMemberShared := db.DeviceTargetID(memberSharedNodeID)
	tMemberLaptop := db.DeviceTargetID(memberLaptopNodeID)
	tMemberLinux := db.DeviceTargetID(memberLinuxNodeID)
	tOwnerLaptop := db.DeviceTargetID(ownerLaptopNodeID)

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	hub.RegisterRuntime(&dirNode{id: sharedNodeID, dirs: map[string]bool{"/srv/team-app": true}})
	hub.RegisterRuntime(&dirNode{id: shared2NodeID, dirs: map[string]bool{"/srv2/team-app": true}})
	hub.RegisterRuntime(&dirNode{id: memberSharedNodeID, dirs: map[string]bool{"/msrv/team-app": true}})
	hub.RegisterRuntime(&dirNode{id: memberLaptopNodeID, dirs: map[string]bool{"/Users/member/team-app": true, "/Users/member/my-proj": true}})
	hub.RegisterRuntime(&dirNode{id: memberLinuxNodeID, dirs: map[string]bool{"/home/member/my-proj": true}})
	hub.RegisterRuntime(&dirNode{id: ownerLaptopNodeID, dirs: map[string]bool{"/Users/owner/team-app": true}})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub})
	router := srv.Router()

	session := func(uid string) string {
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	ownerTok, memberTok := session(owner.ID), session(member.ID)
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

	// 1. Shared project homed on Team Server (tShared), with owner's personal laptop added BEFORE
	//    Team Server 2 (tShared2) so we also verify admin home-removal prefers another shared target.
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws.ID, Name: "Team App", TargetID: tShared, Cwd: "/srv/team-app", RepoURL: "https://github.com/acme/app.git",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if err := store.PutProjectCheckoutPath(ctx, proj.ID, tOwnerLaptop, "/Users/owner/team-app", false); err != nil {
		t.Fatalf("put owner laptop checkout: %v", err)
	}
	if err := store.PutProjectCheckoutPath(ctx, proj.ID, tShared2, "/srv2/team-app", false); err != nil {
		t.Fatalf("put shared2 checkout: %v", err)
	}

	// Member legitimately adds a checkout on their own personal laptop.
	if rec := do(memberTok, http.MethodPost, "/api/projects/"+proj.ID+"/locations", map[string]any{
		"targetId": tMemberLaptop, "path": "/Users/member/team-app",
	}); rec.Code != http.StatusOK {
		t.Fatalf("member add own laptop location = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Attack A: Member tries to DELETE the shared primary target (tShared) to hijack proj.TargetID
	// onto their personal laptop. MUST be rejected with 403!
	if rec := do(memberTok, http.MethodDelete, "/api/projects/"+proj.ID+"/locations/"+tShared, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member DELETE shared primary location = %d %s, want 403", rec.Code, rec.Body.String())
	}
	after, err := store.GetProject(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.TargetID != tShared || after.Cwd != "/srv/team-app" {
		t.Fatalf("project home hijacked: target=%q cwd=%q, want %q /srv/team-app", after.TargetID, after.Cwd, tShared)
	}

	// Attack B: Member tries to DELETE a non-primary shared location (tShared2) they don't own. MUST be 403!
	if rec := do(memberTok, http.MethodDelete, "/api/projects/"+proj.ID+"/locations/"+tShared2, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member DELETE non-primary shared location = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// Attack C: Member tries to POST a location onto a shared target they don't own (tShared2 on another project).
	otherProj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws.ID, Name: "Other App", TargetID: tShared, Cwd: "/srv/team-app",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(memberTok, http.MethodPost, "/api/projects/"+otherProj.ID+"/locations", map[string]any{
		"targetId": tShared2, "path": "/srv2/team-app",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("member POST location on shared target = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// Attack D: Project homed on a SHARED device owned by member (tMemberShared). Even though
	// member owns that shared device, removing/replacing a shared project's home target requires
	// a workspace admin so member cannot hijack the workspace's shared home onto their personal laptop!
	sharedByMemberProj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws.ID, Name: "Shared By Member", TargetID: tMemberShared, Cwd: "/msrv/team-app", RepoURL: "https://github.com/acme/app.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(memberTok, http.MethodPost, "/api/projects/"+sharedByMemberProj.ID+"/locations", map[string]any{
		"targetId": tMemberLaptop, "path": "/Users/member/team-app",
	}); rec.Code != http.StatusOK {
		t.Fatalf("member add laptop to sharedByMemberProj = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(memberTok, http.MethodDelete, "/api/projects/"+sharedByMemberProj.ID+"/locations/"+tMemberShared, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member DELETE home on member-owned shared target = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if got, _ := store.GetProject(ctx, sharedByMemberProj.ID); got.TargetID != tMemberShared {
		t.Fatalf("sharedByMemberProj home hijacked to %q", got.TargetID)
	}

	// Legitimate 1: Member CAN still remove their own non-primary personal laptop location.
	if rec := do(memberTok, http.MethodDelete, "/api/projects/"+proj.ID+"/locations/"+tMemberLaptop, nil); rec.Code != http.StatusOK {
		t.Fatalf("member DELETE own personal location = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Legitimate 2: Member CAN still move home between two of their OWN personal devices.
	personalProj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws.ID, Name: "Member Personal", TargetID: tMemberLaptop, Cwd: "/Users/member/my-proj", RepoURL: "https://github.com/acme/app.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(memberTok, http.MethodPost, "/api/projects/"+personalProj.ID+"/locations", map[string]any{
		"targetId": tMemberLinux, "path": "/home/member/my-proj",
	}); rec.Code != http.StatusOK {
		t.Fatalf("member add own linux location = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := do(memberTok, http.MethodDelete, "/api/projects/"+personalProj.ID+"/locations/"+tMemberLaptop, nil); rec.Code != http.StatusOK {
		t.Fatalf("member move own personal home = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if got, _ := store.GetProject(ctx, personalProj.ID); got.TargetID != tMemberLinux || got.Cwd != "/home/member/my-proj" {
		t.Fatalf("personalProj moved = %q %q, want %q /home/member/my-proj", got.TargetID, got.Cwd, tMemberLinux)
	}

	// Legitimate 3: Workspace owner/admin CAN remove tShared and promote tShared2.
	if rec := do(ownerTok, http.MethodDelete, "/api/projects/"+proj.ID+"/locations/"+tShared, nil); rec.Code != http.StatusOK {
		t.Fatalf("owner DELETE shared primary = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if got, _ := store.GetProject(ctx, proj.ID); got.TargetID != tShared2 || got.Cwd != "/srv2/team-app" {
		t.Fatalf("owner promoted = %q %q, want %q /srv2/team-app", got.TargetID, got.Cwd, tShared2)
	}
}
