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

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestWorkstreamChatBindingEndpointsAndSingleGroupConstraint(t *testing.T) {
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

	ws, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Payments", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("create workstream: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), ws.ID) })

	// 1. GET /api/workstreams/{id} exposes chat.available=true before any connector exists.
	rec := do(http.MethodGet, "/api/workstreams/"+ws.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET workstream = %d %s", rec.Code, rec.Body.String())
	}
	var detail protocol.WorkstreamDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || detail.Chat == nil || !detail.Chat.Available || detail.Chat.ExternalChatID != "" {
		t.Fatalf("unexpected initial workstream detail.chat: %+v (%v)", detail.Chat, err)
	}

	// 2. PUT chat-binding before a Lark connector exists -> 409 connector_required.
	rec = do(http.MethodPut, "/api/workstreams/"+ws.ID+"/chat-binding", `{"externalChatId":"oc_payments"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "connector_required") {
		t.Fatalf("bind without connector = %d %s, want 409 connector_required", rec.Code, rec.Body.String())
	}

	// 3. Create first Lark connector on workstream.
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+ws.ID+`","lark":{"appId":"cli_ws1","appSecret":"s1","domain":"lark"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create first connector = %d %s", rec.Code, rec.Body.String())
	}
	var conn1 protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &conn1)
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), conn1.ID) })

	// 4. Creating a second Lark connector on the same workstream is refused (409).
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+ws.ID+`","lark":{"appId":"cli_ws2","appSecret":"s2","domain":"lark"}}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "workstream_single_lark_group") {
		t.Fatalf("second lark connector on workstream = %d %s, want 409", rec.Code, rec.Body.String())
	}

	// 5. PUT /api/workstreams/{id}/chat-binding auto-picks conn1 and resolves group name from Lark.
	rec = do(http.MethodPut, "/api/workstreams/"+ws.ID+"/chat-binding", `{"externalChatId":"oc_payments"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT chat-binding = %d %s", rec.Code, rec.Body.String())
	}
	var binding protocol.WorkstreamChatBinding
	if err := json.Unmarshal(rec.Body.Bytes(), &binding); err != nil ||
		!binding.Available || binding.Provider != "lark" || binding.ConnectorID != conn1.ID ||
		binding.ExternalChatID != "oc_payments" || binding.Name != "Payments Group" {
		t.Fatalf("unexpected binding response: %+v (%v)", binding, err)
	}

	// GET /api/workstreams/{id} reflects the bound group in .chat.
	rec = do(http.MethodGet, "/api/workstreams/"+ws.ID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Chat == nil || detail.Chat.ExternalChatID != "oc_payments" || detail.Chat.Name != "Payments Group" {
		t.Fatalf("workstream detail.chat after bind: %+v", detail.Chat)
	}

	// Connector config stays in sync with chat_bindings.
	freshConn, err := store.GetConnector(ctx, conn1.ID)
	if err != nil || freshConn.Lark == nil || freshConn.Lark.BoundGroupID != "oc_payments" || freshConn.Lark.BoundGroupName != "Payments Group" {
		t.Fatalf("connector config not synced with chat_bindings: %+v (%v)", freshConn.Lark, err)
	}

	// 6. PATCH /api/connectors/{id} rebinding to oc_infra also updates chat_bindings.
	rec = do(http.MethodPatch, "/api/connectors/"+conn1.ID, `{"lark":{"boundGroupId":"oc_infra","boundGroupName":"Infra Group"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH connector rebind = %d %s", rec.Code, rec.Body.String())
	}
	if dbBind, err := store.GetChatBindingByThread(ctx, ws.ID); err != nil || dbBind.ExternalChatID != "oc_infra" || dbBind.ExternalChatName != "Infra Group" {
		t.Fatalf("chat_bindings not synced after PATCH connector: %+v (%v)", dbBind, err)
	}

	// 7. DELETE /api/workstreams/{id}/chat-binding unbinds both chat_bindings and connector config.
	rec = do(http.MethodDelete, "/api/workstreams/"+ws.ID+"/chat-binding", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE chat-binding = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.GetChatBindingByThread(ctx, ws.ID); err == nil {
		t.Fatal("expected chat_bindings row deleted after DELETE")
	}
	if freshConn, _ = store.GetConnector(ctx, conn1.ID); freshConn.Lark != nil && freshConn.Lark.BoundGroupID != "" {
		t.Fatalf("expected connector boundGroupId cleared after DELETE, got %q", freshConn.Lark.BoundGroupID)
	}
}
