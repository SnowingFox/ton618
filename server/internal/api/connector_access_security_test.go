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

// TON-290: Private captain & private workstream connectors must be hidden (filtered from list,
// 404 on single-resource reads/writes/identities/groups/test/create/register) from BOTH non-member
// workspace members AND non-member workspace admins, so excluded admins cannot read private
// connector metadata or hijack another user's private Lark connector + appSecret via PATCH botId.
// Workspace-level Workstreams Lark bot connectors remain visible to workspace members and strictly
// admin-gated for management.
func TestPrivateConnectorAccessAndHijackPrevention(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &apiFakeLark{
		groups: []connectors.ChatGroup{
			{ChatID: "oc_priv_room", Name: "Alice Secret Room"},
		},
	}
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	srv := NewServer(Dependencies{Config: cfg, DB: store, Connectors: mgr})
	router := srv.Router()

	suffix := uuid.NewString()[:8]
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-290 WS " + suffix, DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	newUser := func(name, role string) protocol.User {
		u, err := store.CreateUser(ctx, protocol.User{
			Name: name + " " + suffix, Email: strings.ToLower(name) + "-" + suffix + "@example.com",
			Role: role, WorkspaceID: ws.ID,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if err := store.AddWorkspaceMember(ctx, ws.ID, u.ID, role); err != nil {
			t.Fatalf("add member %s: %v", name, err)
		}
		return u
	}
	alice := newUser("Alice", "member")
	editor := newUser("Ed", "member")
	includedAdmin := newUser("AdaIncluded", "admin")
	excludedAdmin := newUser("EveAdmin", "admin")
	outsiderMember := newUser("Bob", "member")

	// Alice's private captain (visible only to alice, editor, includedAdmin; NOT excludedAdmin or outsiderMember).
	privBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Alice Secret Bot " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
		CreatedByUserID: alice.ID, Visibility: "private",
		EditorUserIDs: []string{editor.ID, includedAdmin.ID},
	})
	if err != nil {
		t.Fatalf("create privBot: %v", err)
	}
	cloudTgt, err := store.EnsureCloudTarget(ctx, ws.ID)
	if err != nil {
		t.Fatalf("ensure cloud target: %v", err)
	}
	// Alice's private workstream (excludedAdmin is NOT a member).
	privWS, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: cloudTgt.ID, Title: "Alice Private Workstream " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: alice.ID, Visibility: "private",
		EditorUserIDs: []string{editor.ID},
	})
	if err != nil {
		t.Fatalf("create privWS: %v", err)
	}
	// Excluded admin's own captain (hijack destination target).
	adminBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Admin Bot " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
		CreatedByUserID: excludedAdmin.ID, Visibility: "workspace",
	})
	if err != nil {
		t.Fatalf("create adminBot: %v", err)
	}

	privConn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindLark, Name: "Alice Private Lark", BotID: privBot.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{
			AppID: "cli_priv_" + suffix, AppSecret: "top-secret-app-secret", Domain: "feishu",
			BoundGroupID: "oc_priv_room", BoundGroupName: "Alice Secret Room",
		},
	})
	if err != nil {
		t.Fatalf("create privConn: %v", err)
	}
	_ = store.UpdateConnectorStatus(ctx, privConn.ID, protocol.ConnectorStatusError, "sensitive lastError notice")
	if err := store.LinkConnectorIdentity(ctx, privConn.ID, "ou_alice_"+suffix, "Alice Lark", alice.ID); err != nil {
		t.Fatalf("link identity: %v", err)
	}
	privWSConn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindGitHub, Name: "Private WS GitHub", BotID: privWS.ID, Enabled: true,
		GitHub: &protocol.GitHubConnectorConfig{Repos: []string{"acme/secret-repo"}, AllowedLogins: []string{"alice"}},
	})
	if err != nil {
		t.Fatalf("create privWSConn: %v", err)
	}
	wsLarkConn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindLark, Scope: protocol.ConnectorScopeWorkstreams,
		Name: "Workspace Workstreams Bot", Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_ws_" + suffix, AppSecret: "ws-secret", Domain: "feishu"},
	})
	if err != nil {
		t.Fatalf("create wsLarkConn: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM connectors WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM threads WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, editor.ID, includedAdmin.ID, excludedAdmin.ID, outsiderMember.ID})
	})

	idents, err := store.ListConnectorIdentities(ctx, privConn.ID)
	if err != nil || len(idents) == 0 {
		t.Fatalf("list identities: %v len=%d", err, len(idents))
	}
	aliceIdentID := idents[0].ID

	as := func(u protocol.User, role auth.Role, method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{
			Kind: auth.PrincipalUser, UserID: u.ID, WorkspaceID: ws.ID, Role: role, Scopes: []auth.Scope{auth.ScopeAll},
		}))
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Both non-member plain member AND excluded workspace admin MUST NOT see private connectors in GET /api/connectors.
	for _, tc := range []struct {
		name string
		u    protocol.User
		role auth.Role
	}{
		{"outsider member", outsiderMember, auth.RoleMember},
		{"excluded workspace admin", excludedAdmin, auth.RoleAdmin},
	} {
		rec := as(tc.u, tc.role, http.MethodGet, "/api/connectors", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET /api/connectors = %d %s", tc.name, rec.Code, rec.Body.String())
		}
		var list []protocol.Connector
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("%s decode list: %v", tc.name, err)
		}
		seenWSBot := false
		for _, c := range list {
			if c.ID == privConn.ID || c.ID == privWSConn.ID {
				t.Fatalf("%s saw private connector %s in GET /api/connectors: %s", tc.name, c.ID, rec.Body.String())
			}
			if c.ID == wsLarkConn.ID {
				seenWSBot = true
				wantManage := tc.role == auth.RoleAdmin
				if c.CanManage != wantManage {
					t.Fatalf("%s wsLarkConn.CanManage = %v, want %v", tc.name, c.CanManage, wantManage)
				}
			}
		}
		if !seenWSBot {
			t.Fatalf("%s missing workspace workstreams bot in GET /api/connectors", tc.name)
		}
		if strings.Contains(rec.Body.String(), "sensitive lastError") || strings.Contains(rec.Body.String(), "Alice Secret Room") {
			t.Fatalf("%s leaked private connector details: %s", tc.name, rec.Body.String())
		}

		// GET /api/integrations must not count inaccessible private Lark connectors.
		intRec := as(tc.u, tc.role, http.MethodGet, "/api/integrations", "")
		if intRec.Code != http.StatusOK {
			t.Fatalf("%s GET /api/integrations = %d %s", tc.name, intRec.Code, intRec.Body.String())
		}
		if strings.Contains(intRec.Body.String(), "2 bot connections") {
			t.Fatalf("%s GET /api/integrations counted inaccessible private Lark connector: %s", tc.name, intRec.Body.String())
		}

		// Single-resource reads/writes/identities/groups/test MUST all return 404 (not 200 or 403).
		for _, req := range []struct{ method, path, body string }{
			{http.MethodGet, "/api/connectors/" + privConn.ID, ""},
			{http.MethodGet, "/api/connectors/" + privWSConn.ID, ""},
			{http.MethodPatch, "/api/connectors/" + privConn.ID, `{"botId":"` + adminBot.ID + `"}`},
			{http.MethodPatch, "/api/connectors/" + privConn.ID, `{"enabled":false}`},
			{http.MethodDelete, "/api/connectors/" + privConn.ID, ""},
			{http.MethodPost, "/api/connectors/" + privConn.ID + "/test", ""},
			{http.MethodGet, "/api/connectors/" + privConn.ID + "/identities", ""},
			{http.MethodDelete, "/api/connectors/" + privConn.ID + "/identities/" + aliceIdentID, ""},
			{http.MethodGet, "/api/connectors/" + privConn.ID + "/groups", ""},
		} {
			rec := as(tc.u, tc.role, req.method, req.path, req.body)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s %s = %d %s, want 404", tc.name, req.method, req.path, rec.Code, rec.Body.String())
			}
		}

		// Creating a new connector targeting Alice's private captain/workstream MUST fail (never 201).
		for _, targetBotID := range []string{privBot.ID, privWS.ID} {
			createBody := `{"kind":"github","botId":"` + targetBotID + `","github":{"repos":["acme/hijack"]}}`
			if rec := as(tc.u, tc.role, http.MethodPost, "/api/connectors", createBody); rec.Code != http.StatusNotFound {
				t.Fatalf("%s POST /api/connectors targeting private bot %s = %d %s, want 404", tc.name, targetBotID, rec.Code, rec.Body.String())
			}
		}

		// Starting QR registration targeting Alice's private captain MUST fail (never 201).
		regRec := as(tc.u, tc.role, http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","botId":"`+privBot.ID+`"}`)
		if regRec.Code != http.StatusBadRequest && regRec.Code != http.StatusNotFound {
			t.Fatalf("%s POST /api/connectors/lark/register targeting private bot = %d %s, want 400 or 404", tc.name, regRec.Code, regRec.Body.String())
		}
	}

	// Verify Alice's connector was NOT hijacked, mutated, or unlinked by excludedAdmin.
	after, err := store.GetConnector(ctx, privConn.ID)
	if err != nil {
		t.Fatalf("privConn disappeared: %v", err)
	}
	if after.BotID != privBot.ID || !after.Enabled || after.Lark.AppSecret != "top-secret-app-secret" {
		t.Fatalf("privConn was mutated/hijacked: %+v", after)
	}

	// 2. Excluded workspace admin cannot re-point their OWN connector onto Alice's private captain.
	adminConn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindGitHub, Name: "Admin GH", BotID: adminBot.ID, Enabled: true,
		GitHub: &protocol.GitHubConnectorConfig{Repos: []string{"acme/admin"}, AllowedLogins: []string{"eve"}},
	})
	if err != nil {
		t.Fatalf("create adminConn: %v", err)
	}
	if rec := as(excludedAdmin, auth.RoleAdmin, http.MethodPatch, "/api/connectors/"+adminConn.ID, `{"botId":"`+privBot.ID+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("excluded admin repointed own connector to private bot = %d %s, want 404", rec.Code, rec.Body.String())
	}

	// 3. Editor (plain member WITH access to privBot) CAN read privConn (canManage=false),
	//    but CANNOT mutate/delete/test/list groups (403).
	if rec := as(editor, auth.RoleMember, http.MethodGet, "/api/connectors/"+privConn.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("editor GET privConn = %d %s, want 200", rec.Code, rec.Body.String())
	} else {
		var got protocol.Connector
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if got.CanManage {
			t.Fatal("editor should not see canManage=true on Alice's private captain connector")
		}
	}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/connectors/" + privConn.ID, `{"enabled":false}`},
		{http.MethodDelete, "/api/connectors/" + privConn.ID, ""},
		{http.MethodPost, "/api/connectors/" + privConn.ID + "/test", ""},
		{http.MethodGet, "/api/connectors/" + privConn.ID + "/groups", ""},
	} {
		if rec := as(editor, auth.RoleMember, req.method, req.path, req.body); rec.Code != http.StatusForbidden {
			t.Fatalf("editor %s %s = %d %s, want 403", req.method, req.path, rec.Code, rec.Body.String())
		}
	}

	// 4. Alice (owner of privBot) and includedAdmin (admin WITH access to privBot) CAN read & manage it.
	for _, tc := range []struct {
		name string
		u    protocol.User
		role auth.Role
	}{
		{"alice owner", alice, auth.RoleMember},
		{"included admin", includedAdmin, auth.RoleAdmin},
	} {
		rec := as(tc.u, tc.role, http.MethodGet, "/api/connectors/"+privConn.ID, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET privConn = %d %s, want 200", tc.name, rec.Code, rec.Body.String())
		}
		var got protocol.Connector
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if !got.CanManage {
			t.Fatalf("%s expected canManage=true", tc.name)
		}
		if rec := as(tc.u, tc.role, http.MethodGet, "/api/connectors/"+privConn.ID+"/groups", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s GET groups = %d %s, want 200", tc.name, rec.Code, rec.Body.String())
		}
		if rec := as(tc.u, tc.role, http.MethodGet, "/api/connectors/"+privConn.ID+"/identities", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s GET identities = %d %s, want 200", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 5. Workspace-level Workstreams Lark bot remains admin-gated (admin can PATCH, plain member gets 403).
	if rec := as(outsiderMember, auth.RoleMember, http.MethodPatch, "/api/connectors/"+wsLarkConn.ID, `{"name":"Hijack"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("member PATCH wsLarkConn = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := as(excludedAdmin, auth.RoleAdmin, http.MethodPatch, "/api/connectors/"+wsLarkConn.ID, `{"name":"Team Workstreams Bot"}`); rec.Code != http.StatusOK {
		t.Fatalf("admin PATCH wsLarkConn = %d %s, want 200", rec.Code, rec.Body.String())
	}
}
