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

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

func TestManagedConnectorAgentsLifecycleAndIsolation(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name:                "Connector Agents " + randomHex(4),
		Slug:                "conn-agents-" + randomHex(4),
		AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	svcID := "svc_conn_agents_" + randomHex(4)
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM cloud_services WHERE id = $1`, svcID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})

	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatalf("upsert cloud service: %v", err)
	}
	if _, err := store.EnsureCloudTarget(ctx, ws.ID); err != nil {
		t.Fatalf("ensure cloud target: %v", err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{
		Name:               "Ada Lovelace",
		Email:              "ada-" + randomHex(4) + "@example.com",
		AvatarURL:          "https://example.invalid/ada.png",
		Role:               "owner",
		WorkspaceID:        ws.ID,
		DefaultWorkspaceID: ws.ID,
	})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, owner.ID)
	})
	if err := store.AddWorkspaceMember(ctx, ws.ID, owner.ID, "owner"); err != nil {
		t.Fatalf("add workspace member: %v", err)
	}
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{
		ID:          "node-mac-" + ws.ID,
		WorkspaceID: ws.ID,
		Name:        "Mac Studio",
		OwnerUserID: owner.ID,
	}); err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	deviceTgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: ws.ID,
		NodeID:      "node-mac-" + ws.ID,
		Name:        "Mac Studio",
		Kind:        protocol.TargetKindLocal,
		Status:      protocol.TargetStatusOnline,
		DefaultCwd:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create device target: %v", err)
	}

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

	sbCfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	sbCfg.Provider = "e2b"
	drv := fake.New(fake.Options{})
	cloudSvc := sandbox.New(sandbox.Options{
		Store:  store,
		Config: sbCfg,
		Scope:  "conn-agents-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				return drv, nil
			},
		},
		ServerWSURL:   "ws://test/ws/nodes",
		ServerBaseURL: "https://cloud.example",
	})
	if err := cloudSvc.LoadServices(ctx); err != nil {
		t.Fatalf("load cloud services: %v", err)
	}

	srv := NewServer(Dependencies{
		Config:     config.Config{AuthMode: "jwt"},
		DB:         store,
		Connectors: mgr,
	})
	srv.SetCloud(cloudSvc)
	router := srv.Router()

	do := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			rdr = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{
			Kind:        auth.PrincipalUser,
			UserID:      owner.ID,
			SessionID:   "sess-owner",
			ClientKind:  string(protocol.SignInWeb),
			WorkspaceID: ws.ID,
			Role:        auth.RoleOwner,
			Scopes:      []auth.Scope{auth.ScopeAll},
		}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Create a regular sidebar captain (captainKind="").
	rec := do(http.MethodPost, "/api/bots", map[string]any{
		"name":       "Sidebar Captain",
		"targetId":   deviceTgt.ID,
		"visibility": "workspace",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create regular captain: %d %s", rec.Code, rec.Body.String())
	}
	var regularCap protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &regularCap); err != nil {
		t.Fatalf("decode regular captain: %v", err)
	}
	if regularCap.CaptainKind != "" || regularCap.OwnerName != "Ada Lovelace" || regularCap.OwnerAvatarURL != "https://example.invalid/ada.png" {
		t.Fatalf("unexpected regular captain card: %+v", regularCap)
	}

	// 2. Reject invalid captainKind and conflicting runOn inputs.
	if r := do(http.MethodPost, "/api/bots", map[string]any{"name": "Bad", "captainKind": "workstream"}); r.Code != http.StatusBadRequest {
		t.Fatalf("workstream via /api/bots = %d, want 400", r.Code)
	}
	if r := do(http.MethodPost, "/api/bots", map[string]any{"name": "Bad", "captainKind": "connector", "runOn": "cloud", "targetId": deviceTgt.ID}); r.Code != http.StatusBadRequest {
		t.Fatalf("cloud+targetId = %d, want 400", r.Code)
	}
	if r := do(http.MethodPost, "/api/bots", map[string]any{"name": "Bad", "captainKind": "connector", "runOn": "target"}); r.Code != http.StatusBadRequest {
		t.Fatalf("runOn=target without targetId = %d, want 400", r.Code)
	}

	// 3. Create Cloud managed connector agent.
	rec = do(http.MethodPost, "/api/bots", map[string]any{
		"name":        "Cloud Support Bot",
		"description": "Answers incoming Lark support requests",
		"captainKind": "connector",
		"runOn":       "cloud",
		"visibility":  "workspace",
		"harness":     protocol.HarnessClaudeCode,
		"modelKey":    "claude-sonnet-5-6",
		"avatar":      map[string]any{"kind": "pixel", "value": "bot-1"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create cloud connector agent: %d %s", rec.Code, rec.Body.String())
	}
	var cloudAgent protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &cloudAgent); err != nil {
		t.Fatalf("decode cloud agent: %v", err)
	}
	if cloudAgent.CaptainKind != protocol.CaptainKindConnector || cloudAgent.RunOn != "cloud" || cloudAgent.TargetName != "Cloud" || cloudAgent.OwnerName != "Ada Lovelace" {
		t.Fatalf("unexpected cloud agent card: %+v", cloudAgent)
	}

	// 4. Create Device managed connector agent.
	rec = do(http.MethodPost, "/api/bots", map[string]any{
		"name":        "Local Ops Bot",
		"captainKind": "connector",
		"runOn":       "target",
		"targetId":    deviceTgt.ID,
		"visibility":  "private",
		"harness":     protocol.HarnessCodex,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create device connector agent: %d %s", rec.Code, rec.Body.String())
	}
	var deviceAgent protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &deviceAgent); err != nil {
		t.Fatalf("decode device agent: %v", err)
	}
	if deviceAgent.CaptainKind != protocol.CaptainKindConnector || deviceAgent.RunOn == "cloud" || deviceAgent.TargetID != deviceTgt.ID || deviceAgent.TargetName != "Mac Studio" || deviceAgent.Visibility != "private" {
		t.Fatalf("unexpected device agent card: %+v", deviceAgent)
	}

	// 5. Managed connector agents NEVER leak into GET /api/fleet/summary or default GET /api/bots / GET /api/captains.
	rec = do(http.MethodGet, "/api/fleet/summary", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fleet summary: %d %s", rec.Code, rec.Body.String())
	}
	var summary protocol.FleetSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &summary)
	if len(summary.Captains) != 1 || summary.Captains[0].ID != regularCap.ID {
		t.Fatalf("fleet summary leaked connector agents: %+v", summary.Captains)
	}

	rec = do(http.MethodGet, "/api/bots", nil)
	var defaultBots []protocol.CaptainCard
	_ = json.Unmarshal(rec.Body.Bytes(), &defaultBots)
	if rec.Code != http.StatusOK || len(defaultBots) != 1 || defaultBots[0].ID != regularCap.ID {
		t.Fatalf("GET /api/bots leaked connector agents: %d %+v", rec.Code, defaultBots)
	}

	// 6. GET /api/bots?kind=connector returns ONLY managed connector agents with full metadata.
	rec = do(http.MethodGet, "/api/bots?kind=connector", nil)
	var connAgents []protocol.CaptainCard
	_ = json.Unmarshal(rec.Body.Bytes(), &connAgents)
	if rec.Code != http.StatusOK || len(connAgents) != 2 {
		t.Fatalf("GET /api/bots?kind=connector: %d %s", rec.Code, rec.Body.String())
	}
	for _, a := range connAgents {
		if a.CaptainKind != protocol.CaptainKindConnector || a.OwnerName != "Ada Lovelace" || a.OwnerAvatarURL != "https://example.invalid/ada.png" {
			t.Fatalf("unexpected connector agent row: %+v", a)
		}
	}
	if r := do(http.MethodGet, "/api/bots?kind=bogus", nil); r.Code != http.StatusBadRequest {
		t.Fatalf("invalid kind filter = %d, want 400", r.Code)
	}

	// 7. Refuses binding connector to regular sidebar captain (422 not_a_connector_agent).
	rec = do(http.MethodPost, "/api/connectors", map[string]any{
		"kind":  "lark",
		"botId": regularCap.ID,
		"lark":  map[string]any{"appId": "cli_refused", "appSecret": "sec", "domain": "feishu"},
	})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not_a_connector_agent") {
		t.Fatalf("regular captain connector bind = %d %s, want 422 not_a_connector_agent", rec.Code, rec.Body.String())
	}

	// 8. Allows binding connector to Cloud managed connector agent and enriches response metadata.
	rec = do(http.MethodPost, "/api/connectors", map[string]any{
		"kind":  "lark",
		"name":  "Support Feishu",
		"botId": cloudAgent.ID,
		"lark":  map[string]any{"appId": "cli_cloud_ok", "appSecret": "sec", "domain": "feishu"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create connector on cloud agent: %d %s", rec.Code, rec.Body.String())
	}
	var conn protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &conn)
	if conn.AgentTitle != "Cloud Support Bot" || conn.AgentRunOn != "cloud" || conn.AgentTargetName != "Cloud" ||
		conn.AgentModelKey != "claude-sonnet-5-6" || conn.AgentHarness != protocol.HarnessClaudeCode || conn.AgentAvatar == nil {
		t.Fatalf("connector missing enriched agent metadata: %+v", conn)
	}

	// Seed one external conversation and verify GET /api/connectors reports conversationCount=1.
	if _, err := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: conn.ID, ExternalKey: "lark:oc_support",
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_support", ChatType: "group"},
	}); err != nil {
		t.Fatalf("upsert conversation: %v", err)
	}
	rec = do(http.MethodGet, "/api/connectors", nil)
	var listed []protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &listed)
	if rec.Code != http.StatusOK || len(listed) != 1 || listed[0].ConversationCount != 1 || listed[0].AgentTitle != "Cloud Support Bot" {
		t.Fatalf("GET /api/connectors enriched list: %d %+v", rec.Code, listed)
	}

	// 9. Rebind connector to Device managed connector agent via PATCH /api/connectors/{id}, refuse rebind to regular captain.
	if r := do(http.MethodPatch, "/api/connectors/"+conn.ID, map[string]any{"botId": regularCap.ID}); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "not_a_connector_agent") {
		t.Fatalf("rebind to regular captain = %d %s, want 422", r.Code, r.Body.String())
	}
	rec = do(http.MethodPatch, "/api/connectors/"+conn.ID, map[string]any{"botId": deviceAgent.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("rebind to device agent: %d %s", rec.Code, rec.Body.String())
	}
	var rebound protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &rebound)
	if rebound.BotID != deviceAgent.ID || rebound.AgentTitle != "Local Ops Bot" || rebound.AgentRunOn != "target" || rebound.AgentTargetName != "Mac Studio" || rebound.ConversationCount != 1 {
		t.Fatalf("unexpected rebound connector: %+v", rebound)
	}

	// 9b. Refuses rebinding a connector with conversation history from a private agent back to a workspace agent.
	if r := do(http.MethodPatch, "/api/connectors/"+conn.ID, map[string]any{"botId": cloudAgent.ID}); r.Code != http.StatusConflict || !strings.Contains(r.Body.String(), "visibility_mismatch") {
		t.Fatalf("rebind private->workspace with history = %d %s, want 409 visibility_mismatch", r.Code, r.Body.String())
	}

	// 10. Edit managed connector agent runtime (device -> cloud) and refuse demotion.
	if r := do(http.MethodPatch, "/api/bots/"+deviceAgent.ID, map[string]any{"isCaptain": false}); r.Code != http.StatusBadRequest {
		t.Fatalf("demote connector agent via /api/bots = %d, want 400", r.Code)
	}
	rec = do(http.MethodPatch, "/api/bots/"+deviceAgent.ID, map[string]any{"runOn": "cloud", "title": "Ops Bot Cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch connector agent to cloud: %d %s", rec.Code, rec.Body.String())
	}
	var edited protocol.CaptainCard
	_ = json.Unmarshal(rec.Body.Bytes(), &edited)
	if edited.Title != "Ops Bot Cloud" || edited.RunOn != "cloud" || edited.TargetName != "Cloud" {
		t.Fatalf("unexpected edited connector agent: %+v", edited)
	}

	// 11. Delete connector and delete managed connector agent cleanly.
	if r := do(http.MethodDelete, "/api/connectors/"+conn.ID, nil); r.Code != http.StatusNoContent {
		t.Fatalf("delete connector: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodDelete, "/api/bots/"+cloudAgent.ID, nil); r.Code != http.StatusNoContent {
		t.Fatalf("delete cloud agent: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodGet, "/api/bots?kind=connector", nil); r.Code != http.StatusOK {
		t.Fatalf("list connector agents after delete: %d", r.Code)
	} else {
		var after []protocol.CaptainCard
		_ = json.Unmarshal(r.Body.Bytes(), &after)
		if len(after) != 1 || after[0].ID != deviceAgent.ID {
			t.Fatalf("expected only deviceAgent left, got %+v", after)
		}
	}
}

func TestConnectorSummariesMaskPersonalModelKeysAndListIgnoresThreadCap(t *testing.T) {
	f := newSharingFixture(t)
	const personalModel = "personal-custom-model-secret"
	pc, err := f.store.CreateProviderConfig(f.ctx, protocol.ProviderConfig{
		WorkspaceID: f.teamWS.ID,
		Scope:       "personal",
		OwnerUserID: f.creator.ID,
		Name:        "Personal Route",
		Kind:        "custom",
		RouteKind:   protocol.RouteKindBYOK,
		BaseURL:     "https://example.invalid",
		Models:      []string{personalModel},
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("create personal provider config: %v", err)
	}

	rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/bots", map[string]any{
		"name":        "Personal Model Agent",
		"captainKind": "connector",
		"targetId":    "tgt-" + f.teamWS.ID,
		"runOn":       "target",
		"visibility":  "workspace",
		"harness":     "opencode",
		"routeId":     pc.ID,
		"modelKey":    personalModel,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create agent: %d %s", rec.Code, rec.Body.String())
	}
	var agent protocol.CaptainCard
	_ = json.Unmarshal(rec.Body.Bytes(), &agent)

	conn, err := f.store.CreateConnector(f.ctx, protocol.Connector{
		WorkspaceID: f.teamWS.ID,
		Kind:        protocol.ConnectorKindLark,
		Scope:       protocol.ConnectorScopeBot,
		Name:        "Personal Route Bot",
		BotID:       agent.ID,
		Enabled:     false,
		Lark:        &protocol.LarkConnectorConfig{AppID: "cli_pm_" + randomHex(3), Domain: "feishu", AppSecret: "sec"},
	})
	if err != nil {
		t.Fatalf("create connector: %v", err)
	}

	for _, state := range []string{"active", "removed"} {
		if state == "removed" {
			if err := f.store.DeleteProviderConfig(f.ctx, pc.ID); err != nil {
				t.Fatalf("delete provider config: %v", err)
			}
		}
		for _, who := range []struct {
			name string
			tok  string
			own  bool
		}{
			{"owner", f.creatorTok, true},
			{"member", f.viewerTok, false},
			{"admin", f.adminTok, false},
		} {
			for _, path := range []string{"/api/bots?kind=connector", "/api/connectors", "/api/connectors/" + conn.ID} {
				r := f.do(who.tok, f.teamWS.ID, http.MethodGet, path, nil)
				if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), agent.Title) {
					t.Fatalf("%s %s %s: status=%d", state, who.name, path, r.Code)
				}
				if got := strings.Contains(r.Body.String(), personalModel); got != who.own {
					t.Fatalf("%s %s %s: personalModel present=%v, want %v", state, who.name, path, got, who.own)
				}
			}
		}
	}

	// Managed connector agents remain listed even when >500 newer ordinary threads exist.
	for i := 0; i < 505; i++ {
		f.thread("workspace", false)
	}
	r := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/bots?kind=connector", nil)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), agent.ID) {
		t.Fatalf("connector agent missing after 505 ordinary threads: status=%d", r.Code)
	}
}
