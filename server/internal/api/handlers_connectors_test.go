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
	"sync"
	"testing"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type apiFakeLark struct {
	mu       sync.Mutex
	replies  []string
	groups   []connectors.ChatGroup
	groupErr error
}

func (f *apiFakeLark) ListChats(context.Context) ([]connectors.ChatGroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.groupErr != nil {
		return nil, f.groupErr
	}
	return append([]connectors.ChatGroup(nil), f.groups...), nil
}

func (f *apiFakeLark) BotInfo(context.Context) (connectors.LarkBot, error) {
	return connectors.LarkBot{OpenID: "ou_bot", Name: "Bot"}, nil
}

func (f *apiFakeLark) Reply(_ context.Context, messageID, msgType, content string, _ bool, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, messageID+"|"+msgType+"|"+content)
	return "om_reply", nil
}

func (f *apiFakeLark) ResolveEmails(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *apiFakeLark) Send(_ context.Context, idType, id, msgType, content, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, idType+":"+id+"|"+msgType+"|"+content)
	return "om_send", nil
}

func (f *apiFakeLark) RecentMessages(context.Context, string, int) ([]connectors.LarkHistoryMessage, error) {
	return nil, nil
}

func (f *apiFakeLark) Resource(context.Context, string, string, string) (connectors.LarkResource, error) {
	return connectors.LarkResource{Data: []byte("hello"), FileName: "notes.txt", MimeType: "text/plain"}, nil
}

func (f *apiFakeLark) UploadImage(context.Context, []byte) (string, error) { return "img_up", nil }

func (f *apiFakeLark) UploadFile(context.Context, string, []byte) (string, error) {
	return "file_up", nil
}

func (f *apiFakeLark) AddReaction(context.Context, string, string) (string, error) {
	return "re_1", nil
}

func (f *apiFakeLark) RemoveReaction(context.Context, string, string) error { return nil }

type blockingStream struct{}

func (blockingStream) Start(ctx context.Context) error { <-ctx.Done(); return nil }

type nopSender struct{}

func (nopSender) SendOrSteer(context.Context, string, turn.StartTurnInput) (turn.SendResult, error) {
	return turn.SendResult{}, nil
}

func TestConnectorsCRUDMasksSecretsAndReplies(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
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
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr})
	router := srv.Router()

	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		router.ServeHTTP(rec, httptest.NewRequest(method, path, rdr))
		return rec
	}

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Conn Bot",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindConnector,
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	plain, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Plain", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	t.Cleanup(func() {
		_ = store.DeleteThread(context.Background(), bot.ID)
		_ = store.DeleteThread(context.Background(), plain.ID)
	})

	// Validation: bot must be a bot thread, secret required.
	if rec := do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+plain.ID+`","lark":{"appId":"cli_x","appSecret":"s"}}`); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not_a_captain") {
		t.Fatalf("non-bot thread accepted: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+bot.ID+`","lark":{"appId":"cli_x"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing secret accepted: %d", rec.Code)
	}

	rec := do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+bot.ID+`","lark":{"appId":"cli_x","appSecret":"super-secret","domain":"lark","allowedUsers":["ou_me"," ou_me "]}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create connector: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret") {
		t.Fatalf("create response leaked the secret: %s", rec.Body.String())
	}
	var created protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	// allowedUsers ("allowed without linking") is accepted and ignored since TON-133 L6.
	if created.Name != "Lark" || created.BotName != "Conn Bot" || created.Lark == nil || !created.Lark.AppSecretSet || len(created.Lark.AllowedUsers) != 0 {
		t.Fatalf("unexpected created connector %+v lark=%+v", created, created.Lark)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), created.ID) })

	// PATCH without a secret keeps the stored one.
	rec = do(http.MethodPatch, "/api/connectors/"+created.ID, `{"name":"Team Lark","lark":{"appSecret":"","allowedUsers":["ou_me","ou_you"]}}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "super-secret") {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	full, _ := store.GetConnector(ctx, created.ID)
	if full.Lark.AppSecret != "super-secret" || full.Name != "Team Lark" || len(full.Lark.AllowedUsers) != 0 {
		t.Fatalf("patch lost data: %+v", full.Lark)
	}

	rec = do(http.MethodGet, "/api/connectors", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "super-secret") || !strings.Contains(rec.Body.String(), created.ID) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	// Conversations: list and reply (through the fake Lark API).
	conv, err := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: created.ID, ExternalKey: "lark:oc_dm", ThreadID: bot.ID,
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_dm", ChatType: "p2p", ReplyToMessageID: "om_1", Where: "direct message"},
	})
	if err != nil {
		t.Fatalf("upsert conversation: %v", err)
	}
	again, _ := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: created.ID, ExternalKey: "lark:oc_dm", Meta: protocol.ExternalConversationMeta{ReplyToMessageID: "om_2", ChatType: "p2p"},
	})
	if again.ID != conv.ID || again.ThreadID != bot.ID || again.Meta.ReplyToMessageID != "om_2" {
		t.Fatalf("upsert should keep id/thread and refresh meta: %+v", again)
	}
	if fresh, _ := store.MarkConnectorMessage(ctx, created.ID, "lark:om_2"); !fresh {
		t.Fatal("first mark should be fresh")
	}
	if fresh, _ := store.MarkConnectorMessage(ctx, created.ID, "lark:om_2"); fresh {
		t.Fatal("second mark should be a duplicate")
	}

	rec = do(http.MethodGet, "/api/connectors/conversations?botId="+bot.ID, "")
	var convs []protocol.ExternalConversation
	_ = json.Unmarshal(rec.Body.Bytes(), &convs)
	if rec.Code != http.StatusOK || len(convs) != 1 || convs[0].ConnectorKind != protocol.ConnectorKindLark || convs[0].ConnectorName != "Team Lark" {
		t.Fatalf("conversations: %d %s", rec.Code, rec.Body.String())
	}

	if rec := do(http.MethodPost, "/api/connectors/conversations/"+conv.ID+"/reply", `{"text":"  "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty reply accepted: %d", rec.Code)
	}
	rec = do(http.MethodPost, "/api/connectors/conversations/"+conv.ID+"/reply", `{"text":"All green."}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reply: %d %s", rec.Code, rec.Body.String())
	}
	var reply protocol.ConnectorReplyResult
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	if !reply.OK || reply.ExternalMessageID != "om_reply" || len(lark.replies) != 1 || !strings.HasPrefix(lark.replies[0], "om_2|text|") {
		t.Fatalf("reply result %+v, lark calls %v", reply, lark.replies)
	}
	if rec := do(http.MethodPost, "/api/connectors/conversations/nope/reply", `{"text":"x"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown conversation: %d", rec.Code)
	}

	// Test endpoint uses the (fake) Lark API.
	rec = do(http.MethodPost, "/api/connectors/"+created.ID+"/test", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test: %d %s", rec.Code, rec.Body.String())
	}

	// Disable, then delete (cascades conversations).
	rec = do(http.MethodPatch, "/api/connectors/"+created.ID, `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPost, "/api/connectors/conversations/"+conv.ID+"/reply", `{"text":"x"}`); rec.Code != http.StatusConflict {
		t.Fatalf("reply through disabled connector: %d", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/connectors/"+created.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if _, err := store.GetExternalConversation(ctx, conv.ID); err == nil {
		t.Fatal("conversation should be deleted with its connector")
	}
	if rec := do(http.MethodGet, "/api/connectors/"+created.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted: %d", rec.Code)
	}

	// GitHub: repos normalized, trigger defaulted.
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"github","botId":"`+bot.ID+`","github":{"repos":["https://github.com/acme/app.git"],"allowedLogins":["@octo"]}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create github: %d %s", rec.Code, rec.Body.String())
	}
	var ghc protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &ghc)
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), ghc.ID) })
	if ghc.GitHub == nil || ghc.GitHub.Repos[0] != "acme/app" || ghc.GitHub.TriggerWord != "@ton618" || ghc.GitHub.AllowedLogins[0] != "octo" || ghc.Name != "GitHub acme/app" {
		t.Fatalf("github connector %+v %+v", ghc, ghc.GitHub)
	}
	if rec := do(http.MethodPost, "/api/connectors", `{"kind":"github","botId":"`+bot.ID+`","github":{"repos":["not a repo"]}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid repo accepted: %d", rec.Code)
	}
}

// TestConnectorsAreCaptainOnly covers the captain-only rule on every way to bind a chat app:
// create, re-point (PATCH botId) and QR registration refuse plain, crew and other-workspace
// threads with a clear 4xx, and demoting a captain pauses its connectors.
func TestConnectorsAreCaptainOnly(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	srv := NewServer(Dependencies{Config: config.Load(), DB: store})
	router := srv.Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8618") // a person in the browser
		router.ServeHTTP(rec, req)
		return rec
	}
	mk := func(th protocol.Thread) protocol.Thread {
		th.WorkspaceID, th.TargetID, th.Harness = db.DefaultWorkspaceID, db.DefaultLocalTargetID, protocol.HarnessClaudeCode
		out, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), out.ID) })
		return out
	}
	regularCaptain := mk(protocol.Thread{Title: "Regular Captain", IsCaptain: true})
	connectorAgent := mk(protocol.Thread{Title: "Connector Agent", IsCaptain: true, CaptainKind: protocol.CaptainKindConnector})
	crew := mk(protocol.Thread{Title: "Crew", CaptainID: regularCaptain.ID})
	plain := mk(protocol.Thread{Title: "Plain"})

	body := func(botID string) string {
		return `{"kind":"lark","botId":"` + botID + `","lark":{"appId":"cli_cap","appSecret":"s"}}`
	}
	for name, id := range map[string]string{"plain": plain.ID, "crew": crew.ID} {
		rec := do(http.MethodPost, "/api/connectors", body(id))
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "only captains") {
			t.Fatalf("%s thread: create = %d %s, want 422 only captains", name, rec.Code, rec.Body.String())
		}
		rec = do(http.MethodPost, "/api/connectors/lark/register", `{"botId":"`+id+`"}`)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not_a_captain") {
			t.Fatalf("%s thread: QR register = %d %s, want 422", name, rec.Code, rec.Body.String())
		}
	}

	// TON-605: regular sidebar captains cannot bind connectors — only managed connector agents can.
	if rec := do(http.MethodPost, "/api/connectors", body(regularCaptain.ID)); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not_a_connector_agent") {
		t.Fatalf("regular captain create = %d %s, want 422 not_a_connector_agent", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPost, "/api/connectors/lark/register", `{"botId":"`+regularCaptain.ID+`"}`); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not_a_connector_agent") {
		t.Fatalf("regular captain QR register = %d %s, want 422 not_a_connector_agent", rec.Code, rec.Body.String())
	}

	rec := do(http.MethodPost, "/api/connectors", body(connectorAgent.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("connector agent create = %d %s", rec.Code, rec.Body.String())
	}
	var created protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), created.ID) })

	// Re-pointing the connector at a crew thread or regular captain is refused too.
	if rec := do(http.MethodPatch, "/api/connectors/"+created.ID, `{"botId":"`+crew.ID+`"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH to crew = %d %s, want 422", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPatch, "/api/connectors/"+created.ID, `{"botId":"`+regularCaptain.ID+`"}`); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not_a_connector_agent") {
		t.Fatalf("PATCH to regular captain = %d %s, want 422 not_a_connector_agent", rec.Code, rec.Body.String())
	}
	if got, _ := store.GetConnector(ctx, created.ID); got.BotID != connectorAgent.ID {
		t.Fatalf("connector moved to %s", got.BotID)
	}

	// Managed connector agents cannot be demoted to plain threads.
	if rec := do(http.MethodPatch, "/api/threads/"+connectorAgent.ID, `{"isCaptain":false}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("demote connector agent = %d %s, want 400", rec.Code, rec.Body.String())
	}
}

func TestConnectorBoundGroupValidationAndListGroups(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &apiFakeLark{
		groups: []connectors.ChatGroup{
			{ChatID: "oc_team_1", Name: "Payments Workstream"},
			{ChatID: "oc_team_2", Name: "Infra Ops"},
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

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Payments", Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindConnector,
	})
	if err != nil {
		t.Fatalf("create captain: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	// Create connector with invalid boundGroupId -> 400.
	rec := do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+bot.ID+`","lark":{"appId":"cli_bg","appSecret":"s","boundGroupId":"bad_id"}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "oc_") {
		t.Fatalf("invalid boundGroupId = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// Create valid connector with boundGroupId.
	rec = do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+bot.ID+`","lark":{"appId":"cli_bg","appSecret":"s","boundGroupId":"oc_team_1","boundGroupName":"Payments Workstream"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), created.ID) })
	if created.Lark == nil || created.Lark.BoundGroupID != "oc_team_1" || created.Lark.BoundGroupName != "Payments Workstream" {
		t.Fatalf("created lark config = %+v", created.Lark)
	}

	// GET /api/connectors/{id}/groups returns fake Lark groups.
	rec = do(http.MethodGet, "/api/connectors/"+created.ID+"/groups", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("groups = %d %s", rec.Code, rec.Body.String())
	}
	var groups []protocol.ChatGroup
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil || len(groups) != 2 || groups[0].ChatID != "oc_team_1" {
		t.Fatalf("groups body = %s (%v)", rec.Body.String(), err)
	}

	// Missing im:chat:readonly scope returns flat 409 missing_scope with top-level code/message/scopesUrl.
	lark.mu.Lock()
	lark.groupErr = connectors.ErrLarkChatScope
	lark.mu.Unlock()
	rec = do(http.MethodGet, "/api/connectors/"+created.ID+"/groups", "")
	var errBody struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		ScopesURL string `json:"scopesUrl"`
	}
	if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &errBody) != nil ||
		errBody.Code != "missing_scope" || errBody.Message == "" || !strings.Contains(errBody.ScopesURL, "im:chat:readonly") {
		t.Fatalf("missing scope = %d %s, want flat 409 missing_scope", rec.Code, rec.Body.String())
	}

	// Changing boundGroupId without boundGroupName clears the stale previous group name.
	rec = do(http.MethodPatch, "/api/connectors/"+created.ID, `{"lark":{"boundGroupId":"oc_team_2"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rebind group = %d %s", rec.Code, rec.Body.String())
	}
	var rebound protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &rebound)
	if rebound.Lark == nil || rebound.Lark.BoundGroupID != "oc_team_2" || rebound.Lark.BoundGroupName != "" {
		t.Fatalf("expected stale boundGroupName cleared on rebind, got %+v", rebound.Lark)
	}

	// Clearing boundGroupId clears boundGroupName too.
	rec = do(http.MethodPatch, "/api/connectors/"+created.ID, `{"lark":{"boundGroupId":""}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear bound group = %d %s", rec.Code, rec.Body.String())
	}
	var updated protocol.Connector
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.Lark == nil || updated.Lark.BoundGroupID != "" || updated.Lark.BoundGroupName != "" {
		t.Fatalf("expected cleared bound group, got %+v", updated.Lark)
	}
}

func TestConnectorAttachmentSaverPersistsAndServesInboundFiles(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("blobstore: %v", err)
	}
	saver := NewConnectorAttachmentSaver(store, blobs)
	if saver == nil {
		t.Fatal("expected non-nil attachment saver")
	}

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Payments Workstream", Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	rec, err := saver.SaveAttachment(ctx, db.DefaultWorkspaceID, db.DefaultUserID, "spec.pdf", "application/pdf", []byte("%PDF-1.7 test"))
	if err != nil {
		t.Fatalf("SaveAttachment: %v", err)
	}
	if err := saver.BindAttachmentToThread(ctx, rec.ID, bot.ID); err != nil {
		t.Fatalf("BindAttachmentToThread: %v", err)
	}

	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, BlobStore: blobs})
	req := httptest.NewRequest(http.MethodGet, "/api/attachments/"+rec.ID, nil)
	rr := httptest.NewRecorder()
	srv.Router().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Body.String() != "%PDF-1.7 test" {
		t.Fatalf("GET /api/attachments/%s = %d %q", rec.ID, rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected attachment Content-Disposition for PDF, got %q", rr.Header().Get("Content-Disposition"))
	}
}
