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

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestWorkspaceWorkstreamsLarkBotAnd1To1BindingRule(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &apiFakeLark{
		groups: []connectors.ChatGroup{
			{ChatID: "oc_payments", Name: "Payments Group"},
			{ChatID: "oc_infra", Name: "Infra Group"},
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
	t.Cleanup(func() { mgr.Close(context.Background()) })
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Connectors: mgr})
	router := srv.Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}

	ws1, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Payments", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create ws1: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), ws1.ID) })

	ws2, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Infra", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create ws2: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), ws2.ID) })

	// 1. GET /api/workstreams/{id} exposes chat.available=true before any workspace Lark bot exists.
	rec := do(http.MethodGet, "/api/workstreams/"+ws1.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET workstream = %d %s", rec.Code, rec.Body.String())
	}
	var detail protocol.WorkstreamDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || detail.Chat == nil || !detail.Chat.Available || detail.Chat.ConnectorID != "" || detail.Chat.ExternalChatID != "" {
		t.Fatalf("unexpected initial workstream detail.chat: %+v (%v)", detail.Chat, err)
	}

	// 2. PUT chat-binding before a workspace Workstreams Lark bot exists -> 409 connector_required.
	rec = do(http.MethodPut, "/api/workstreams/"+ws1.ID+"/chat-binding", `{"externalChatId":"oc_payments"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "connector_required") {
		t.Fatalf("bind without workspace bot = %d %s, want 409 connector_required", rec.Code, rec.Body.String())
	}

	// 3. Per-workstream Lark connector (scope="bot", botId=ws1.ID) is rejected (409).
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+ws1.ID+`","lark":{"appId":"cli_per_ws","appSecret":"s1","domain":"lark"}}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "workstream_uses_workspace_lark_bot") {
		t.Fatalf("per-workstream lark connector = %d %s, want 409 workstream_uses_workspace_lark_bot", rec.Code, rec.Body.String())
	}

	// 4. Create the single workspace-level Workstreams Lark bot (scope="workstreams", no botId).
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"lark","scope":"workstreams","name":"Workspace Lark Bot","lark":{"appId":"cli_ws_bot","appSecret":"s1","domain":"lark"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workspace workstreams lark bot = %d %s", rec.Code, rec.Body.String())
	}
	var wsBot protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &wsBot)
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), wsBot.ID) })
	if wsBot.Scope != protocol.ConnectorScopeWorkstreams || wsBot.BotID != "" {
		t.Fatalf("unexpected workspace bot fields: scope=%q botId=%q", wsBot.Scope, wsBot.BotID)
	}

	// 5. Creating a second workspace Workstreams Lark bot is refused (409).
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"lark","scope":"workstreams","lark":{"appId":"cli_ws_bot_2","appSecret":"s2","domain":"lark"}}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "workspace_workstreams_lark_exists") {
		t.Fatalf("second workspace workstreams lark bot = %d %s, want 409 workspace_workstreams_lark_exists", rec.Code, rec.Body.String())
	}

	// 6. Bind ws1 to oc_payments: resolves group name from the workspace Lark bot.
	rec = do(http.MethodPut, "/api/workstreams/"+ws1.ID+"/chat-binding", `{"externalChatId":"oc_payments"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT ws1 chat-binding = %d %s", rec.Code, rec.Body.String())
	}
	var binding protocol.WorkstreamChatBinding
	if err := json.Unmarshal(rec.Body.Bytes(), &binding); err != nil ||
		!binding.Available || binding.Provider != "lark" || binding.ConnectorID != wsBot.ID ||
		binding.ExternalChatID != "oc_payments" || binding.Name != "Payments Group" {
		t.Fatalf("unexpected ws1 binding response: %+v (%v)", binding, err)
	}

	// 7. 1:1 rule: binding ws2 to oc_payments fails with 409 chat_group_already_bound + clear message naming Payments.
	rec = do(http.MethodPut, "/api/workstreams/"+ws2.ID+"/chat-binding", `{"externalChatId":"oc_payments"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "chat_group_already_bound") || !strings.Contains(rec.Body.String(), "Payments") {
		t.Fatalf("double-binding oc_payments = %d %s, want 409 naming Payments", rec.Code, rec.Body.String())
	}

	// 8. Binding ws2 to oc_infra succeeds through the SAME workspace bot.
	rec = do(http.MethodPut, "/api/workstreams/"+ws2.ID+"/chat-binding", `{"externalChatId":"oc_infra"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT ws2 chat-binding = %d %s", rec.Code, rec.Body.String())
	}

	// 9. GET /api/connectors/{wsBot.ID}/groups annotates both groups with their bound workstreams.
	rec = do(http.MethodGet, "/api/connectors/"+wsBot.ID+"/groups", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET connector groups = %d %s", rec.Code, rec.Body.String())
	}
	var groups []protocol.ChatGroup
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil || len(groups) != 2 {
		t.Fatalf("unexpected groups: %+v (%v)", groups, err)
	}
	if !groups[0].Bound || groups[0].BoundWorkstreamID != ws1.ID || groups[0].BoundWorkstreamName != "Payments" {
		t.Fatalf("group 0 annotation wrong: %+v", groups[0])
	}
	if !groups[1].Bound || groups[1].BoundWorkstreamID != ws2.ID || groups[1].BoundWorkstreamName != "Infra" {
		t.Fatalf("group 1 annotation wrong: %+v", groups[1])
	}

	// 10. GET /api/workstreams includes chat binding on cards.
	rec = do(http.MethodGet, "/api/workstreams", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/workstreams = %d %s", rec.Code, rec.Body.String())
	}
	var cards []protocol.WorkstreamCard
	if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil {
		t.Fatalf("decode cards: %v", err)
	}
	foundPay := false
	for _, card := range cards {
		if card.ID == ws1.ID && card.Chat != nil && card.Chat.ExternalChatID == "oc_payments" && card.Chat.Name == "Payments Group" {
			foundPay = true
		}
	}
	if !foundPay {
		t.Fatalf("expected ws1 card to include bound Lark group, got %+v", cards)
	}

	// 11. DELETE unbinds ws1 and frees oc_payments so ws2 can rebind to it.
	rec = do(http.MethodDelete, "/api/workstreams/"+ws1.ID+"/chat-binding", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE ws1 chat-binding = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/workstreams/"+ws2.ID+"/chat-binding", `{"externalChatId":"oc_payments"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rebind ws2 to freed oc_payments = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWorkspaceWorkstreamsLarkBotQRRegistration(t *testing.T) {
	store := openAPITestDB(t)
	accounts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("action") {
		case "begin":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "dev-ws-1",
				"verification_uri_complete": "https://accounts.feishu.cn/qr/ws",
				"interval":                  1,
				"expires_in":                60,
			})
		case "poll":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":     "cli_qr_ws",
				"client_secret": "sec_qr_ws",
				"user_info":     map[string]string{"open_id": "ou_installer", "tenant_brand": "feishu"},
			})
		}
	}))
	t.Cleanup(accounts.Close)

	lark := &apiFakeLark{}
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() { mgr.Close(context.Background()) })

	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Connectors: mgr})
	srv.larkRegistrar = connectors.NewLarkRegistrar(connectors.LarkRegistrarConfig{
		Client: connectors.NewLarkRegistrationClient(connectors.LarkRegistrationClientConfig{
			FeishuDomain: accounts.URL,
			LarkDomain:   accounts.URL,
			TimeUnit:     10 * time.Millisecond,
		}),
		NewLarkAPI:        func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		Logger:            log.New(io.Discard, "", 0),
		BotInfoRetryDelay: time.Millisecond,
	})
	t.Cleanup(srv.larkRegistrar.Close)

	router := srv.Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}

	// Start QR registration for scope="workstreams" (no botId required).
	rec := do(http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","scope":"workstreams"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST register workstreams = %d %s", rec.Code, rec.Body.String())
	}
	var session protocol.LarkRegistrationSession
	_ = json.Unmarshal(rec.Body.Bytes(), &session)
	if session.Scope != protocol.ConnectorScopeWorkstreams || session.BotID != "" {
		t.Fatalf("unexpected QR session: %+v", session)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rec = do(http.MethodGet, "/api/connectors/lark/register/"+session.SessionID, "")
		_ = json.Unmarshal(rec.Body.Bytes(), &session)
		if session.Status == "success" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if session.Status != "success" || session.Connector == nil || session.Connector.Scope != protocol.ConnectorScopeWorkstreams || session.Connector.BotID != "" {
		t.Fatalf("QR registration did not produce workspace workstreams bot: %+v", session)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), session.Connector.ID) })

	// Starting a second QR registration for scope="workstreams" is refused (409).
	rec = do(http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","scope":"workstreams"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "workspace_workstreams_lark_exists") {
		t.Fatalf("second workstreams QR register = %d %s, want 409", rec.Code, rec.Body.String())
	}
}

func TestWorkspaceLarkBotListGroupsAuthz(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID

	lark := &apiFakeLark{
		groups: []connectors.ChatGroup{
			{ChatID: "oc_secret_exec", Name: "Exec Room"},
			{ChatID: "oc_team_a", Name: "Team A"},
		},
	}
	mgr := connectors.NewManager(connectors.Deps{
		Store:      f.store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() { mgr.Close(context.Background()) })
	f.srv.connectors = mgr

	wsBot, err := f.store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws, Kind: protocol.ConnectorKindLark, Scope: protocol.ConnectorScopeWorkstreams,
		Name: "WS Bot", Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_authz", AppSecret: "sec_authz", Domain: "lark"},
	})
	if err != nil {
		t.Fatalf("create wsBot: %v", err)
	}
	t.Cleanup(func() { _ = f.store.DeleteConnector(context.Background(), wsBot.ID) })

	// 1. Workspace owner/admin can list groups (200).
	if rec := f.do(f.creatorTok, ws, http.MethodGet, "/api/connectors/"+wsBot.ID+"/groups", nil); rec.Code != http.StatusOK {
		t.Fatalf("workspace owner list groups = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 2. Ordinary workspace member cannot enumerate the workspace bot's Lark groups (403).
	if rec := f.do(f.viewerTok, ws, http.MethodGet, "/api/connectors/"+wsBot.ID+"/groups", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("ordinary member list groups = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// 3. Even a non-admin member who owns a workstream cannot enumerate all workspace Lark groups (403).
	memberWS, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: f.thread("private", false).TargetID,
		Title: "Member WS", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: f.editor.ID, Visibility: "private",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), memberWS.ID) })
	if rec := f.do(f.editorTok, ws, http.MethodGet, "/api/connectors/"+wsBot.ID+"/groups", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin workstream owner list groups = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// 4. Cross-workspace caller gets 404.
	if rec := f.do(f.outsideTok, f.otherWS.ID, http.MethodGet, "/api/connectors/"+wsBot.ID+"/groups", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace list groups = %d %s, want 404", rec.Code, rec.Body.String())
	}
}
