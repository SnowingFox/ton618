package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type setupKeyResp struct {
	Key       string `json:"key"`
	Access    string `json:"access"`
	ExpiresAt string `json:"expiresAt"`
	ServerURL string `json:"serverUrl"`
}

type startApprovedResp struct {
	startResp
	Approved bool `json:"approved"`
}

// TestSetupKeyPairsWithoutApproval: a key from the Add a device dialog pairs a computer with
// the chosen scope, no approval step; the device gets its own target; the key works once.
func TestSetupKeyPairsWithoutApproval(t *testing.T) {
	_, h, fa, _, store := newDevicesTestServer(t)

	rec := doJSON(t, h, http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup key: %d %s", rec.Code, rec.Body.String())
	}
	key := decodeBody[setupKeyResp](t, rec)
	if !strings.HasPrefix(key.Key, setupKeyPrefix) || key.Access != "personal" || key.ServerURL != "https://ton.example" {
		t.Fatalf("setup key = %+v", key)
	}

	rec = doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": "mbp", "os": "darwin", "arch": "arm64", "name": "MacBook", "setupKey": key.Key,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("pair/start with key: %d %s", rec.Code, rec.Body.String())
	}
	started := decodeBody[startApprovedResp](t, rec)
	cleanupPairing(t, store, started.PairingID, "")
	if !started.Approved || started.ApproveURL != "" {
		t.Fatalf("keyed start = %+v", started)
	}

	// The first poll hands out the token straight away.
	p := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", map[string]string{
		"pairingId": started.PairingID, "pollSecret": started.PollSecret,
	}))
	if p.Status != "approved" || p.Token == "" || !strings.HasPrefix(p.NodeID, "device-") {
		t.Fatalf("poll = %+v", p)
	}
	cleanupPairing(t, store, started.PairingID, p.NodeID)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM execution_targets WHERE id = $1`, db.DeviceTargetID(p.NodeID))
	})
	if len(fa.issued) != 1 || fa.issued[0] != p.NodeID {
		t.Fatalf("issued = %v", fa.issued)
	}

	dev, err := store.GetPairedDevice(context.Background(), p.NodeID)
	if err != nil || dev.Access != "personal" || dev.Name != "MacBook" || dev.OwnerUserID != db.DefaultUserID {
		t.Fatalf("device = %+v (%v)", dev, err)
	}

	// The device has a target the new-thread picker lists.
	tgt, err := store.GetTarget(context.Background(), db.DeviceTargetID(p.NodeID))
	if err != nil || tgt.NodeID != p.NodeID || tgt.Kind != protocol.TargetKindLocal || tgt.Name != "MacBook" {
		t.Fatalf("device target = %+v (%v)", tgt, err)
	}
	listed := false
	for _, it := range decodeBody[[]protocol.ExecutionTarget](t, doJSON(t, h, http.MethodGet, "/api/targets", nil)) {
		if it.ID == tgt.ID {
			listed = true
			if it.Status != protocol.TargetStatusOffline {
				t.Fatalf("an unconnected device target must read offline, got %s", it.Status)
			}
		}
	}
	if !listed {
		t.Fatal("device target missing from /api/targets")
	}

	// Renaming the device renames its target.
	if rec := doJSON(t, h, http.MethodPatch, "/api/devices/"+p.NodeID, map[string]string{"name": "Work Mac"}); rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if tgt, _ := store.GetTarget(context.Background(), db.DeviceTargetID(p.NodeID)); tgt.Name != "Work Mac" {
		t.Fatalf("target name after rename = %q", tgt.Name)
	}

	// Single use.
	rec = doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "again", "setupKey": key.Key})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("reused key: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "x", "setupKey": "ton_dk_nope"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown key: %d", rec.Code)
	}
}

// TestSetupKeyScopeRules: Shared needs an admin; a pool host needs an admin's key and is
// always shared and gets no thread target.
func TestSetupKeyScopeRules(t *testing.T) {
	store := openAPITestDB(t)
	fa := &fakeNodeAuth{NoopAuthenticator: auth.NoopAuthenticator{WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID}}
	srv := NewServer(Dependencies{
		Config:  config.Config{PublicURL: "https://ton.example"},
		DB:      store,
		NodeHub: node.NewNodeHub(db.DefaultWorkspaceID, nil),
		Auth:    fa,
	})
	member := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}
	asMember := withPrincipal(srv.Router(), member)
	if rec := doJSON(t, asMember, http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "shared"}); rec.Code != http.StatusForbidden {
		t.Fatalf("member shared key: %d %s", rec.Code, rec.Body.String())
	}
	memberKey := decodeBody[setupKeyResp](t, doJSON(t, asMember, http.MethodPost, "/api/devices/setup-keys", map[string]string{}))
	if memberKey.Access != "personal" {
		t.Fatalf("default access = %q", memberKey.Access)
	}
	if rec := doJSON(t, asMember, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "vps", "kind": "pool", "setupKey": memberKey.Key}); rec.Code != http.StatusForbidden {
		t.Fatalf("member pool key: %d %s", rec.Code, rec.Body.String())
	}

	// The local owner is an admin: a pool host is shared and has no target.
	h := srv.Router()
	adminKey := decodeBody[setupKeyResp](t, doJSON(t, h, http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	rec := doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "vps", "kind": "pool", "setupKey": adminKey.Key})
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin pool key: %d %s", rec.Code, rec.Body.String())
	}
	started := decodeBody[startApprovedResp](t, rec)
	cleanupPairing(t, store, started.PairingID, "")
	p := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", map[string]string{"pairingId": started.PairingID, "pollSecret": started.PollSecret}))
	cleanupPairing(t, store, started.PairingID, p.NodeID)
	dev, err := store.GetPairedDevice(context.Background(), p.NodeID)
	if err != nil || dev.Kind != "pool" || dev.Access != "shared" {
		t.Fatalf("pool device = %+v (%v)", dev, err)
	}
	if _, err := store.GetTarget(context.Background(), db.DeviceTargetID(p.NodeID)); err == nil {
		t.Fatal("a pool host must not get a thread target")
	}
}

// TestPersonalDeviceTargetIsPrivate: another member never sees or uses someone's personal
// device target; sharing the device opens it to the workspace.
func TestPersonalDeviceTargetIsPrivate(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	srv := NewServer(Dependencies{DB: store, NodeHub: node.NewNodeHub(db.DefaultWorkspaceID, nil)})

	nodeID, _ := newDeviceNodeID("device")
	dev, err := store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: db.DefaultWorkspaceID, Name: "Alice Mac", Hostname: "alice",
		OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: "u-alice-ton89",
	})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := store.EnsureDeviceTarget(ctx, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(ctx, `DELETE FROM execution_targets WHERE id = $1`, tgt.ID)
		_, _ = store.Pool().Exec(ctx, `DELETE FROM nodes WHERE id = $1`, nodeID)
	})

	alice := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: "u-alice-ton89", Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}
	bob := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: "u-bob-ton89", Role: auth.RoleAdmin, Scopes: []auth.Scope{auth.ScopeAll}}
	asAlice, asBob := withPrincipal(srv.Router(), alice), withPrincipal(srv.Router(), bob)

	has := func(h http.Handler) bool {
		for _, it := range decodeBody[[]protocol.ExecutionTarget](t, doJSON(t, h, http.MethodGet, "/api/targets", nil)) {
			if it.ID == tgt.ID {
				return true
			}
		}
		return false
	}
	if !has(asAlice) {
		t.Fatal("the owner must see their device target")
	}
	if has(asBob) {
		t.Fatal("another member (even an admin) must not see a personal device target")
	}
	for _, path := range []string{"/api/targets/" + tgt.ID + "/branches", "/api/targets/" + tgt.ID + "/dirs"} {
		if rec := doJSON(t, asBob, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("bob %s: %d", path, rec.Code)
		}
	}
	rec := doJSON(t, asBob, http.MethodPost, "/api/threads", map[string]any{"title": "x", "targetId": tgt.ID})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob thread on alice's device: %d %s", rec.Code, rec.Body.String())
	}

	// Shared: the whole workspace may use it.
	if _, err := store.UpdatePairedDevice(ctx, nodeID, "", "shared"); err != nil {
		t.Fatal(err)
	}
	if !has(asBob) {
		t.Fatal("a shared device target is listed for everyone")
	}

	// Revoked: gone for everyone.
	if _, err := store.RevokePairedDevice(ctx, nodeID); err != nil {
		t.Fatal(err)
	}
	if has(asAlice) {
		t.Fatal("a revoked device target must not be listed")
	}
}
