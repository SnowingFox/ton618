package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-90: workspace owners and admins, and the captain's owner, manage a captain's chat
// connections; other members see them (canManage=false) and get 403 on every change.
func TestConnectorManagePermissionsAndAccessPolicy(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return &apiFakeLark{} },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr})
	router := srv.Router()

	suffix := uuid.NewString()[:8]
	newUser := func(name, role string) protocol.User {
		u, err := store.CreateUser(ctx, protocol.User{Name: name + " " + suffix, Email: strings.ToLower(name) + "-" + suffix + "@example.com", Role: role})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	owner := newUser("Olive", "member") // owns the captain, plain member of the workspace
	admin := newUser("Ada", "admin")
	member := newUser("Max", "member")
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Perm Bot " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindConnector, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM connectors WHERE bot_id = $1`, bot.ID)
		_ = store.DeleteThread(bg, bot.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, admin.ID, member.ID})
	})

	as := func(u protocol.User, role auth.Role, method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalUser, UserID: u.ID, WorkspaceID: db.DefaultWorkspaceID, Role: role, Scopes: []auth.Scope{auth.ScopeAll}}))
		router.ServeHTTP(rec, req)
		return rec
	}
	create := `{"kind":"lark","botId":"` + bot.ID + `","lark":{"appId":"cli_perm_` + suffix + `","appSecret":"s"}}`

	// A plain member can't connect a bot to someone else's captain.
	if rec := as(member, auth.RoleMember, http.MethodPost, "/api/connectors", create); rec.Code != http.StatusForbidden {
		t.Fatalf("member created a connector: %d %s", rec.Code, rec.Body.String())
	}
	if rec := as(member, auth.RoleMember, http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","botId":"`+bot.ID+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("member started a QR setup: %d %s", rec.Code, rec.Body.String())
	}
	// The captain's owner can, without being a workspace admin.
	rec := as(owner, auth.RoleMember, http.MethodPost, "/api/connectors", create)
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner create: %d %s", rec.Code, rec.Body.String())
	}
	var conn protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &conn)
	if !conn.CanManage {
		t.Fatal("the captain's owner should see canManage")
	}

	// Everyone in the workspace sees it; only managers get canManage.
	for _, tc := range []struct {
		u    protocol.User
		role auth.Role
		want bool
	}{{owner, auth.RoleMember, true}, {admin, auth.RoleAdmin, true}, {member, auth.RoleMember, false}} {
		rec := as(tc.u, tc.role, http.MethodGet, "/api/connectors/"+conn.ID, "")
		var got protocol.Connector
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != http.StatusOK || got.CanManage != tc.want {
			t.Fatalf("%s: GET %d canManage=%v, want %v", tc.u.Name, rec.Code, got.CanManage, tc.want)
		}
	}

	// A member can't change access, pause, test or disconnect it.
	accessBody := `{"lark":{"access":{"mode":"allowlist","people":["` + member.ID + `"],"groups":["oc_team"],"groupChats":false}}}`
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/connectors/" + conn.ID, accessBody},
		{http.MethodPatch, "/api/connectors/" + conn.ID, `{"enabled":false}`},
		{http.MethodPost, "/api/connectors/" + conn.ID + "/test", ""},
		{http.MethodDelete, "/api/connectors/" + conn.ID, ""},
	} {
		if rec := as(member, auth.RoleMember, req.method, req.path, req.body); rec.Code != http.StatusForbidden {
			t.Fatalf("member %s %s: %d %s", req.method, req.path, rec.Code, rec.Body.String())
		}
	}

	// An admin sets the access policy; it is stored and returned.
	rec = as(admin, auth.RoleAdmin, http.MethodPatch, "/api/connectors/"+conn.ID, accessBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin patch access: %d %s", rec.Code, rec.Body.String())
	}
	stored, err := store.GetConnector(ctx, conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := stored.Lark.EffectiveLarkAccess()
	if a.Mode != protocol.LarkAccessAllowlist || len(a.People) != 1 || a.People[0] != member.ID || len(a.Groups) != 1 || *a.GroupChats {
		t.Fatalf("stored access %+v", a)
	}
	if stored.Lark.AppSecret != "s" {
		t.Fatal("patching access lost the app secret")
	}

	// Validation: unknown mode, non-chat-id groups.
	for _, bad := range []string{
		`{"lark":{"access":{"mode":"everyone"}}}`,
		`{"lark":{"access":{"mode":"allowlist","groups":["team-room"]}}}`,
	} {
		if rec := as(admin, auth.RoleAdmin, http.MethodPatch, "/api/connectors/"+conn.ID, bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad access accepted (%s): %d", bad, rec.Code)
		}
	}

	// Moving the bot to a captain the caller doesn't manage is refused, even for its owner.
	other, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Other " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CreatedByUserID: admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), other.ID) })
	if rec := as(owner, auth.RoleMember, http.MethodPatch, "/api/connectors/"+conn.ID, `{"botId":"`+other.ID+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("owner moved the bot to someone else's captain: %d %s", rec.Code, rec.Body.String())
	}

	// The captain's owner disconnects it.
	if rec := as(owner, auth.RoleMember, http.MethodDelete, "/api/connectors/"+conn.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("owner delete: %d %s", rec.Code, rec.Body.String())
	}
}
