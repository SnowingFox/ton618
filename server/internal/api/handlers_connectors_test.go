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

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type apiFakeLark struct {
	mu      sync.Mutex
	replies []string
}

func (f *apiFakeLark) BotInfo(context.Context) (connectors.LarkBot, error) {
	return connectors.LarkBot{OpenID: "ou_bot", Name: "Bot"}, nil
}

func (f *apiFakeLark) Reply(_ context.Context, messageID, msgType, content string, _ bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, messageID+"|"+msgType+"|"+content)
	return "om_reply", nil
}

func (f *apiFakeLark) ResolveEmails(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *apiFakeLark) Send(_ context.Context, idType, id, msgType, content string) (string, error) {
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
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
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
	if rec := do(http.MethodPost, "/api/connectors", `{"kind":"lark","botId":"`+plain.ID+`","lark":{"appId":"cli_x","appSecret":"s"}}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a bot") {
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
	if created.Name != "Lark" || created.BotName != "Conn Bot" || created.Lark == nil || !created.Lark.AppSecretSet || len(created.Lark.AllowedUsers) != 1 {
		t.Fatalf("unexpected created connector %+v lark=%+v", created, created.Lark)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), created.ID) })

	// PATCH without a secret keeps the stored one.
	rec = do(http.MethodPatch, "/api/connectors/"+created.ID, `{"name":"Team Lark","lark":{"appSecret":"","allowedUsers":["ou_me","ou_you"]}}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "super-secret") {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	full, _ := store.GetConnector(ctx, created.ID)
	if full.Lark.AppSecret != "super-secret" || full.Name != "Team Lark" || len(full.Lark.AllowedUsers) != 2 {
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
