package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// keyMembershipFixture is a jwt server with a team workspace: owner Olive, admin Ada and member
// Max, each signed up the real way (their own personal workspace, users.role = owner).
type keyMembershipFixture struct {
	t       *testing.T
	store   *db.DB
	authSvc *auth.Service
	router  http.Handler
	team    protocol.Workspace
	owner   protocol.User
	admin   protocol.User
	member  protocol.User
	// sessions (ton_ss_ bearer tokens) active in the team workspace
	ownerSess, adminSess, memberSess string
}

func newKeyMembershipFixture(t *testing.T) *keyMembershipFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &keyMembershipFixture{t: t, store: store}

	provision := func(name string) (protocol.User, protocol.Workspace) {
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		if u.Role != "owner" {
			t.Fatalf("precondition: a sign-up is users.role owner, got %q", u.Role)
		}
		return u, ws
	}
	var wsO, wsA, wsM protocol.Workspace
	f.owner, wsO = provision("olive")
	f.admin, wsA = provision("ada")
	f.member, wsM = provision("max")
	team, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "Key Team", Slug: db.MakeWorkspaceSlug("key-team-" + randomHex(3)), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, f.owner.ID)
	if err != nil {
		t.Fatalf("team: %v", err)
	}
	f.team = team
	if err := store.AddWorkspaceMember(ctx, team.ID, f.admin.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, team.ID, f.member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsO.ID, wsA.ID, wsM.ID, team.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{f.owner.ID, f.admin.ID, f.member.ID})
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	f.authSvc = auth.NewService(store, kvMem, cfg, auth.Options{})
	f.authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})
	srv := NewServer(Dependencies{
		Config: cfg, DB: store, Auth: f.authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store),
		NodeHub: node.NewNodeHub(team.ID, nil), Billing: ledger, Ledger: ledger,
	})
	f.router = srv.Router()
	sess := func(u protocol.User) string {
		tok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, team.ID, u.ID, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	f.ownerSess, f.adminSess, f.memberSess = sess(f.owner), sess(f.admin), sess(f.member)
	return f
}

func (f *keyMembershipFixture) do(token, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// mintKey creates an API key with scopes from a session (POST /api/api-keys) and returns it.
func (f *keyMembershipFixture) mintKey(sess string, scopes ...string) auth.CreatedAPIKey {
	f.t.Helper()
	rec := f.do(sess, http.MethodPost, "/api/api-keys", map[string]any{"name": "k-" + randomHex(3), "scopes": scopes})
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		f.t.Fatalf("mint key %v: %d %s", scopes, rec.Code, rec.Body)
	}
	var out auth.CreatedAPIKey
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	if out.Key.WorkspaceID != f.team.ID {
		f.t.Fatalf("key pinned to %q, want the team %q", out.Key.WorkspaceID, f.team.ID)
	}
	return out
}

func (f *keyMembershipFixture) whoami(token string) (int, AuthMe) {
	f.t.Helper()
	rec := f.do(token, http.MethodGet, "/api/auth/me", nil)
	var me AuthMe
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	return rec.Code, me
}

// TestAPIKeyActsWithWorkspaceMembershipRole (TON-105): a key acts with its creator's
// workspace_members role in the key's workspace, not users.role (every sign-up is "owner").
func TestAPIKeyActsWithWorkspaceMembershipRole(t *testing.T) {
	f := newKeyMembershipFixture(t)

	memberKey := f.mintKey(f.memberSess, "read")
	if code, me := f.whoami(memberKey.Secret); code != http.StatusOK || me.Role != auth.RoleMember || me.WorkspaceID != f.team.ID {
		t.Fatalf("member key whoami: %d role=%q ws=%q, want member in the team", code, me.Role, me.WorkspaceID)
	}
	ownerKey := f.mintKey(f.ownerSess, "*")
	if code, me := f.whoami(ownerKey.Secret); code != http.StatusOK || me.Role != auth.RoleOwner {
		t.Fatalf("owner key whoami: %d role=%q, want owner", code, me.Role)
	}
	adminKey := f.mintKey(f.adminSess, "*")
	if code, me := f.whoami(adminKey.Secret); code != http.StatusOK || me.Role != auth.RoleAdmin {
		t.Fatalf("admin key whoami: %d role=%q, want admin", code, me.Role)
	}
	// The owner key still works on real routes.
	if rec := f.do(ownerKey.Secret, http.MethodGet, "/api/threads", nil); rec.Code != http.StatusOK {
		t.Fatalf("owner key GET /api/threads: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(ownerKey.Secret, http.MethodGet, "/api/workspaces/"+f.team.ID+"/members", nil); rec.Code != http.StatusOK {
		t.Fatalf("owner key list members: %d %s", rec.Code, rec.Body)
	}

	// A member key cannot do admin things even with every scope it can hold.
	memberAll := f.mintKey(f.memberSess, "read", "threads", "machines", "gateway")
	if rec := f.do(memberAll.Secret, http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "shared"}); rec.Code != http.StatusForbidden {
		t.Fatalf("member key shared setup key: %d %s", rec.Code, rec.Body)
	}

	// The role follows the membership: demote the admin, their key is a member key at once.
	if rec := f.do(f.ownerSess, http.MethodPatch, "/api/workspaces/"+f.team.ID+"/members/"+f.admin.ID, map[string]string{"role": "member"}); rec.Code != http.StatusOK {
		t.Fatalf("demote admin: %d %s", rec.Code, rec.Body)
	}
	if code, me := f.whoami(adminKey.Secret); code != http.StatusOK || me.Role != auth.RoleMember {
		t.Fatalf("demoted admin key: %d role=%q, want member", code, me.Role)
	}
	if rec := f.do(adminKey.Secret, http.MethodGet, "/api/admin/overview", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("demoted admin's * key on /api/admin: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(adminKey.Secret, http.MethodPost, "/api/workspaces/"+f.team.ID+"/invitations", map[string]string{"email": "x-" + randomHex(3) + "@example.com"}); rec.Code != http.StatusForbidden {
		t.Fatalf("demoted admin key invites: %d %s", rec.Code, rec.Body)
	}
}

// TestRemovedMemberAPIKeyIsRejected (TON-105): removing a member revokes their keys in the
// workspace, and a key whose creator is not a member is refused even if it was not revoked.
func TestRemovedMemberAPIKeyIsRejected(t *testing.T) {
	f := newKeyMembershipFixture(t)
	ctx := context.Background()

	memberKey := f.mintKey(f.memberSess, "read", "threads", "gateway")
	serviceRec := f.do(f.ownerSess, http.MethodPost, "/api/api-keys", map[string]any{"name": "svc", "scopes": []string{"read"}, "kind": "service"})
	if serviceRec.Code != http.StatusCreated && serviceRec.Code != http.StatusOK {
		t.Fatalf("service key: %d %s", serviceRec.Code, serviceRec.Body)
	}
	var serviceKey auth.CreatedAPIKey
	_ = json.Unmarshal(serviceRec.Body.Bytes(), &serviceKey)
	for _, path := range []string{"/api/threads", "/api/providers", "/api/billing/account", "/api/usage/summary"} {
		if rec := f.do(memberKey.Secret, http.MethodGet, path, nil); rec.Code != http.StatusOK {
			t.Fatalf("precondition: member key GET %s: %d %s", path, rec.Code, rec.Body)
		}
	}

	if rec := f.do(f.ownerSess, http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.member.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove member: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/threads", "/api/providers", "/api/billing/account", "/api/usage/summary", "/api/usage/sandboxes", "/api/auth/me"} {
		if rec := f.do(memberKey.Secret, http.MethodGet, path, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("removed member key GET %s: %d %s, want 401", path, rec.Code, rec.Body)
		}
	}
	k, err := f.store.GetAPIKey(ctx, f.team.ID, memberKey.Key.ID)
	if err != nil || k.RevokedAt == nil {
		t.Fatalf("removed member's key must be revoked: %+v (%v)", k, err)
	}
	// The workspace's service key is not the removed person's and keeps working.
	if rec := f.do(serviceKey.Secret, http.MethodGet, "/api/threads", nil); rec.Code != http.StatusOK {
		t.Fatalf("service key after a removal: %d %s", rec.Code, rec.Body)
	}

	// A live key whose creator lost membership some other way (no revoke) is refused too.
	adminKey := f.mintKey(f.adminSess, "read")
	f.mustExec(`DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.team.ID, f.admin.ID)
	if rec := f.do(adminKey.Secret, http.MethodGet, "/api/threads", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-member's unrevoked key: %d %s, want 401", rec.Code, rec.Body)
	}
	// Re-adding the person makes the (unrevoked) key work again, with the new role.
	if err := f.store.AddWorkspaceMember(ctx, f.team.ID, f.admin.ID, "member"); err != nil {
		t.Fatal(err)
	}
	if code, me := f.whoami(adminKey.Secret); code != http.StatusOK || me.Role != auth.RoleMember {
		t.Fatalf("re-added key: %d role=%q", code, me.Role)
	}
}

func (f *keyMembershipFixture) mustExec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("exec %q: %v", sql, err)
	}
}

// TestMemberKeyCannotSeeOrChangeAdminPersonalDevice (TON-105): a personal device is visible
// and manageable only by its owner, for API keys exactly as for sessions, admins included.
func TestMemberKeyCannotSeeOrChangeAdminPersonalDevice(t *testing.T) {
	f := newKeyMembershipFixture(t)
	ctx := context.Background()

	nodeID, _ := newDeviceNodeID("device")
	dev, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: f.team.ID, Name: "Ada MacBook (personal)", Hostname: "ada",
		OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.mustExec(`DELETE FROM execution_targets WHERE node_id = $1`, nodeID)
		f.mustExec(`DELETE FROM node_tokens WHERE node_id = $1`, nodeID)
		f.mustExec(`DELETE FROM nodes WHERE id = $1`, nodeID)
	})

	sees := func(token string) bool {
		rec := f.do(token, http.MethodGet, "/api/devices", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/devices: %d %s", rec.Code, rec.Body)
		}
		var list []pairedDevice
		_ = json.Unmarshal(rec.Body.Bytes(), &list)
		for _, d := range list {
			if d.NodeID == dev.NodeID {
				return true
			}
		}
		return false
	}

	memberKey := f.mintKey(f.memberSess, "read", "threads", "machines")
	ownerKey := f.mintKey(f.ownerSess, "*")
	adminKey := f.mintKey(f.adminSess, "*")
	if sees(memberKey.Secret) || sees(f.memberSess) {
		t.Fatal("a member (key or session) must not see an admin's personal device")
	}
	if sees(ownerKey.Secret) || sees(f.ownerSess) {
		t.Fatal("the workspace owner must not see an admin's personal device either")
	}
	if !sees(adminKey.Secret) || !sees(f.adminSess) {
		t.Fatal("the device owner must see their own device (key and session)")
	}

	for _, tok := range []string{memberKey.Secret, f.memberSess, ownerKey.Secret} {
		if rec := f.do(tok, http.MethodPatch, "/api/devices/"+dev.NodeID, map[string]string{"access": "shared"}); rec.Code != http.StatusNotFound {
			t.Fatalf("PATCH someone's personal device to shared: %d %s, want 404", rec.Code, rec.Body)
		}
		if rec := f.do(tok, http.MethodDelete, "/api/devices/"+dev.NodeID, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("DELETE someone's personal device: %d %s, want 404", rec.Code, rec.Body)
		}
	}
	if got, _ := f.store.GetPairedDevice(ctx, dev.NodeID); got.Access != "personal" || got.RevokedAt != nil {
		t.Fatalf("device changed by someone else: %+v", got)
	}
	// Its owner (an admin) may still rename it and share it.
	if rec := f.do(adminKey.Secret, http.MethodPatch, "/api/devices/"+dev.NodeID, map[string]string{"name": "Ada Mac"}); rec.Code != http.StatusOK {
		t.Fatalf("owner renames own device: %d %s", rec.Code, rec.Body)
	}
}

// TestRemovedMemberDevicesAndSetupKeysAreRevoked (TON-105): removal also takes back the
// devices the member added to the workspace (their node tokens stop working) and the setup
// keys they minted before.
func TestRemovedMemberDevicesAndSetupKeysAreRevoked(t *testing.T) {
	f := newKeyMembershipFixture(t)
	ctx := context.Background()

	nodeID, _ := newDeviceNodeID("device")
	if _, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: f.team.ID, Name: "Max Mac", Hostname: "max",
		OS: "darwin", Arch: "arm64", Kind: "device", Access: "shared", OwnerUserID: f.member.ID,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.mustExec(`DELETE FROM node_tokens WHERE node_id = $1`, nodeID)
		f.mustExec(`DELETE FROM nodes WHERE id = $1`, nodeID)
	})
	nodeTok, err := f.authSvc.IssueNodeToken(ctx, f.team.ID, nodeID, "device", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.authSvc.ResolveToken(ctx, nodeTok); err != nil {
		t.Fatalf("precondition: node token resolves: %v", err)
	}
	setupRec := f.do(f.memberSess, http.MethodPost, "/api/devices/setup-keys", map[string]string{"access": "personal"})
	if setupRec.Code != http.StatusCreated {
		t.Fatalf("setup key: %d %s", setupRec.Code, setupRec.Body)
	}
	setupKey := decodeBody[setupKeyResp](t, setupRec)

	if rec := f.do(f.ownerSess, http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.member.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove member: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.authSvc.ResolveToken(ctx, nodeTok); err == nil {
		t.Fatal("a removed member's device token must stop working")
	}
	if got, _ := f.store.GetPairedDevice(ctx, nodeID); got.RevokedAt == nil {
		t.Fatalf("a removed member's device must be revoked: %+v", got)
	}
	rec := doJSON(t, f.router, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "late", "setupKey": setupKey.Key})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("removed member's setup key: %d %s, want 401", rec.Code, rec.Body)
	}
}

// TestAPIKeyScopesStillApplyOnTopOfRole (TON-105): the membership role never widens a key past
// its scopes; workspace administration needs the admin scope as well as the role.
func TestAPIKeyScopesStillApplyOnTopOfRole(t *testing.T) {
	f := newKeyMembershipFixture(t)

	ownerRead := f.mintKey(f.ownerSess, "read")
	if rec := f.do(ownerRead.Secret, http.MethodGet, "/api/workspaces/"+f.team.ID+"/members", nil); rec.Code != http.StatusOK {
		t.Fatalf("read key lists members: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodDelete, "/api/workspaces/" + f.team.ID + "/members/" + f.member.ID, nil},
		{http.MethodPatch, "/api/workspaces/" + f.team.ID + "/members/" + f.member.ID, map[string]string{"role": "admin"}},
		{http.MethodPost, "/api/workspaces/" + f.team.ID + "/invitations", map[string]string{"email": "y@example.com"}},
		{http.MethodPatch, "/api/workspaces/" + f.team.ID, map[string]string{"name": "Renamed"}},
		{http.MethodPost, "/api/threads", map[string]string{"title": "x"}},
		{http.MethodPatch, "/api/devices/none", map[string]string{"name": "x"}},
		{http.MethodPost, "/api/auth/cli/approve", map[string]string{"state": "s", "callbackUrl": "http://127.0.0.1:9/cb"}},
	} {
		if rec := f.do(ownerRead.Secret, c.method, c.path, c.body); rec.Code != http.StatusForbidden {
			t.Fatalf("owner read-only key %s %s: %d %s, want 403", c.method, c.path, rec.Code, rec.Body)
		}
	}
	// The member is still there: none of the above went through.
	if _, err := f.store.GetWorkspaceMemberRole(context.Background(), f.team.ID, f.member.ID); err != nil {
		t.Fatalf("member removed by a read-only key: %v", err)
	}
	// A key is pinned: the owner's team key cannot touch the owner's personal workspace.
	ownerAll := f.mintKey(f.ownerSess, "*")
	if rec := f.do(ownerAll.Secret, http.MethodGet, "/api/workspaces/"+f.owner.WorkspaceID+"/members", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("team key on another workspace's route: %d %s, want 404", rec.Code, rec.Body)
	}
	// A full-access owner key may administer the workspace.
	if rec := f.do(ownerAll.Secret, http.MethodPatch, "/api/workspaces/"+f.team.ID+"/members/"+f.member.ID, map[string]string{"role": "admin"}); rec.Code != http.StatusOK {
		t.Fatalf("owner * key changes a role: %d %s", rec.Code, rec.Body)
	}
}
