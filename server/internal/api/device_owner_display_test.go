package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestListDevicesReturnsOwnerDisplayWithoutEmailOrCrossWorkspaceLeak(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	wsA, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Workspace A", Slug: "ws-dev-a-" + uuid.NewString()[:8]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsA.ID) })

	wsB, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Workspace B", Slug: "ws-dev-b-" + uuid.NewString()[:8]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsB.ID) })

	alex, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: wsA.ID,
		Email:       "alex-private@example.com",
		Name:        "Alex Kim",
		AvatarURL:   "https://avatars.example.test/alex.png",
		Role:        "owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	noa, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: wsA.ID,
		Email:       "noa-private@example.com",
		Name:        "Noa Weiss",
		AvatarURL:   "https://avatars.example.test/noa.png",
		Role:        "member",
	})
	if err != nil {
		t.Fatal(err)
	}
	nameless, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: wsA.ID,
		Email:       "must-not-leak@example.com",
		Name:        "",
		AvatarURL:   "",
		Role:        "member",
	})
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: wsB.ID,
		Email:       "outsider@example.com",
		Name:        "Outside User",
		AvatarURL:   "https://avatars.example.test/outside.png",
		Role:        "owner",
	})
	if err != nil {
		t.Fatal(err)
	}

	makeDev := func(name, kind, access, ownerID string) db.PairedDeviceRow {
		t.Helper()
		dev, err := store.CreatePairedDevice(ctx, db.PairedDeviceRow{
			NodeID:      "dev-" + uuid.NewString()[:8],
			WorkspaceID: wsA.ID,
			Name:        name,
			Hostname:    strings.ToLower(strings.ReplaceAll(name, " ", "-")) + ".local",
			OS:          "darwin",
			Arch:        "arm64",
			Kind:        kind,
			Access:      access,
			OwnerUserID: ownerID,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return dev
	}

	dAlex := makeDev("Studio Mac", "device", "personal", alex.ID)
	dNoa := makeDev("Build Server", "device", "shared", noa.ID)
	dNameless := makeDev("Quiet Box", "device", "shared", nameless.ID)
	dPool := makeDev("CI Runner", "pool", "shared", "")
	dOutside := makeDev("Foreign Owner Box", "device", "shared", outsider.ID)

	tokens := map[string]auth.Principal{
		"tok_alex": {Kind: auth.PrincipalUser, WorkspaceID: wsA.ID, UserID: alex.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config:  cfg,
		DB:      store,
		NodeHub: node.NewNodeHub(wsA.ID, nil),
		Auth:    fakeResolver{tokens: tokens},
	}).Router()

	req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	req.Header.Set("Authorization", "Bearer tok_alex")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secret := range []string{"alex-private@example.com", "noa-private@example.com", "must-not-leak@example.com", "outsider@example.com", "Outside User", "https://avatars.example.test/outside.png"} {
		if strings.Contains(body, secret) {
			t.Fatalf("GET /api/devices leaked %q in body: %s", secret, body)
		}
	}

	var list []pairedDevice
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode devices: %v", err)
	}
	byID := make(map[string]pairedDevice, len(list))
	for _, d := range list {
		byID[d.NodeID] = d
	}

	if got := byID[dAlex.NodeID]; got.OwnerName != "Alex Kim" || got.OwnerAvatarURL != "https://avatars.example.test/alex.png" {
		t.Errorf("Studio Mac owner = (%q, %q), want Alex Kim + avatar", got.OwnerName, got.OwnerAvatarURL)
	}
	if got := byID[dNoa.NodeID]; got.OwnerName != "Noa Weiss" || got.OwnerAvatarURL != "https://avatars.example.test/noa.png" {
		t.Errorf("Build Server owner = (%q, %q), want Noa Weiss + avatar", got.OwnerName, got.OwnerAvatarURL)
	}
	if got := byID[dNameless.NodeID]; got.OwnerName != "" || got.OwnerAvatarURL != "" {
		t.Errorf("Quiet Box (nameless user) owner = (%q, %q), want empty (never email)", got.OwnerName, got.OwnerAvatarURL)
	}
	if got := byID[dPool.NodeID]; got.OwnerUserID != "" || got.OwnerName != "" || got.OwnerAvatarURL != "" {
		t.Errorf("CI Runner (unowned pool) owner = (%q, %q, %q), want all empty", got.OwnerUserID, got.OwnerName, got.OwnerAvatarURL)
	}
	if got := byID[dOutside.NodeID]; got.OwnerName != "" || got.OwnerAvatarURL != "" {
		t.Errorf("Foreign Owner Box leaked cross-workspace owner = (%q, %q)", got.OwnerName, got.OwnerAvatarURL)
	}

	// Single-device GET and PATCH also populate ownerName and ownerAvatarUrl.
	getReq := httptest.NewRequest(http.MethodGet, "/api/devices/"+dNoa.NodeID, nil)
	getReq.Header.Set("Authorization", "Bearer tok_alex")
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices/{id} = %d: %s", getRec.Code, getRec.Body.String())
	}
	var one pairedDevice
	if err := json.Unmarshal(getRec.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one.OwnerName != "Noa Weiss" || one.OwnerAvatarURL != "https://avatars.example.test/noa.png" {
		t.Errorf("GET /api/devices/{id} owner = (%q, %q), want Noa Weiss + avatar", one.OwnerName, one.OwnerAvatarURL)
	}

	patchReq := httptest.NewRequest(http.MethodPatch, "/api/devices/"+dNoa.NodeID, strings.NewReader(`{"name":"Build Server 2"}`))
	patchReq.Header.Set("Authorization", "Bearer tok_alex")
	patchReq.Header.Set("Content-Type", "application/json")
	patchRec := httptest.NewRecorder()
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/devices/{id} = %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patched pairedDevice
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.OwnerName != "Noa Weiss" || patched.OwnerAvatarURL != "https://avatars.example.test/noa.png" {
		t.Errorf("PATCH /api/devices/{id} owner = (%q, %q), want Noa Weiss + avatar", patched.OwnerName, patched.OwnerAvatarURL)
	}

	// Removing a member hides their display metadata even with includeRevoked=true.
	if err := store.RemoveWorkspaceMember(ctx, wsA.ID, noa.ID, alex.ID); err != nil {
		t.Fatal(err)
	}
	revReq := httptest.NewRequest(http.MethodGet, "/api/devices?includeRevoked=true", nil)
	revReq.Header.Set("Authorization", "Bearer tok_alex")
	revRec := httptest.NewRecorder()
	router.ServeHTTP(revRec, revReq)
	if revRec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices?includeRevoked=true = %d", revRec.Code)
	}
	if strings.Contains(revRec.Body.String(), "Noa Weiss") || strings.Contains(revRec.Body.String(), "noa.png") {
		t.Errorf("removed member's name/avatar leaked in includeRevoked list: %s", revRec.Body.String())
	}
}
