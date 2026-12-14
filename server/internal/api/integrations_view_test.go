package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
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

// threadRecordingSender records which thread each delivery went to.
type threadRecordingSender struct {
	mu      sync.Mutex
	threads []string
	ch      chan string
}

func (s *threadRecordingSender) SendOrSteer(_ context.Context, threadID string, _ turn.StartTurnInput) (turn.SendResult, error) {
	s.mu.Lock()
	s.threads = append(s.threads, threadID)
	s.mu.Unlock()
	s.ch <- threadID
	return turn.SendResult{}, nil
}

// pushStream hands the manager's onMessage to the test.
type pushStream struct {
	on    func(context.Context, *larkim.P2MessageReceiveV1) error
	ready chan struct{}
}

func (p *pushStream) Start(ctx context.Context) error { close(p.ready); <-ctx.Done(); return nil }

func larkTestEvent(t *testing.T, messageID, chatID, chatType, sender, text string, mention bool) *larkim.P2MessageReceiveV1 {
	t.Helper()
	mentions := "[]"
	if mention {
		mentions = `[{"key":"@_user_1","id":{"open_id":"ou_bot"},"name":"Bot","tenant_key":"tk"}]`
		text = "@_user_1 " + text
	}
	content, _ := json.Marshal(map[string]string{"text": text})
	contentJSON, _ := json.Marshal(string(content))
	raw := fmt.Sprintf(`{"schema":"2.0","header":{"event_id":"ev-%s","event_type":"im.message.receive_v1"},
		"event":{"sender":{"sender_id":{"open_id":%q},"sender_type":"user"},
		"message":{"message_id":%q,"chat_id":%q,"chat_type":%q,"message_type":"text","content":%s,"mentions":%s}}}`,
		messageID, sender, messageID, chatID, chatType, contentJSON, mentions)
	ev := &larkim.P2MessageReceiveV1{}
	if err := json.Unmarshal([]byte(raw), ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

// End to end against the database: a DM and a group message run in their own integration
// threads (never the captain's main thread), and the Integrations API lists, details, mutes and
// marks them read.
func TestIntegrationsViewEndToEnd(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &apiFakeLark{}
	sender := &threadRecordingSender{ch: make(chan string, 8)}
	streams := make(chan *pushStream, 2)
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     sender,
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		NewLarkStream: func(_ protocol.LarkConnectorConfig, on func(context.Context, *larkim.P2MessageReceiveV1) error, _ connectors.LarkStreamHooks) connectors.LarkStream {
			s := &pushStream{on: on, ready: make(chan struct{})}
			streams <- s
			return s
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
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Atlas",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	// No connector yet: empty, no providers (the Overview hides the section).
	rec := do(http.MethodGet, "/api/bots/"+bot.ID+"/integrations", "")
	var empty protocol.BotIntegrations
	_ = json.Unmarshal(rec.Body.Bytes(), &empty)
	if rec.Code != http.StatusOK || len(empty.Providers) != 0 || len(empty.Conversations) != 0 {
		t.Fatalf("no connector: %d %s", rec.Code, rec.Body.String())
	}

	conn, err := store.CreateConnector(ctx, protocol.Connector{
		Kind: protocol.ConnectorKindLark, Name: "Lark", BotID: bot.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_e2e", AppSecret: "s", Domain: "feishu", AllowedUsers: []string{"ou_me", "ou_ann"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), conn.ID) })
	mgr.Reload(ctx, conn.ID)
	var stream *pushStream
	select {
	case stream = <-streams:
		<-stream.ready
	case <-time.After(5 * time.Second):
		t.Fatal("stream never started")
	}

	push := func(ev *larkim.P2MessageReceiveV1) string {
		if err := stream.on(ctx, ev); err != nil {
			t.Fatal(err)
		}
		select {
		case id := <-sender.ch:
			return id
		case <-time.After(5 * time.Second):
			t.Fatal("message never delivered")
			return ""
		}
	}
	dmThread := push(larkTestEvent(t, "om_e2e_1", "oc_e2e_dm", "p2p", "ou_me", "hi there", false))
	grpThread := push(larkTestEvent(t, "om_e2e_2", "oc_e2e_grp", "group", "ou_ann", "deploy?", true))
	if dmThread == bot.ID || grpThread == bot.ID || dmThread == grpThread {
		t.Fatalf("dm=%s group=%s main=%s: each conversation needs its own thread, never the main one", dmThread, grpThread, bot.ID)
	}
	t.Cleanup(func() {
		_ = store.DeleteThread(context.Background(), dmThread)
		_ = store.DeleteThread(context.Background(), grpThread)
	})
	// Main chat untouched: no turn, no message on the captain's thread.
	if main, _ := store.GetThread(ctx, bot.ID); main.MessageCount != 0 || main.LastTurnID != "" {
		t.Fatalf("captain main thread was written to: %+v", main)
	}
	th, err := store.GetThread(ctx, dmThread)
	if err != nil || th.IntegrationBotID != bot.ID || th.IsCaptain || th.CaptainID != "" {
		t.Fatalf("dm thread: %+v %v", th, err)
	}

	rec = do(http.MethodGet, "/api/bots/"+bot.ID+"/integrations", "")
	var got protocol.BotIntegrations
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("integrations: %d %s", rec.Code, rec.Body.String())
	}
	if len(got.Providers) != 1 || got.Providers[0].DMs != 1 || got.Providers[0].Groups != 1 || got.Providers[0].Label != "Feishu" || got.Providers[0].Unread != 2 {
		t.Fatalf("provider summary: %+v", got.Providers)
	}
	if len(got.Conversations) != 2 {
		t.Fatalf("conversations: %+v", got.Conversations)
	}
	var dm protocol.IntegrationConversation
	for _, c := range got.Conversations {
		if c.Kind == protocol.IntegrationKindDM {
			dm = c
		}
	}
	if dm.ThreadID != dmThread || dm.LastMessage == nil || dm.LastMessage.Text != "hi there" || !dm.Unread || dm.Status != protocol.IntegrationStatusIdle {
		t.Fatalf("dm row: %+v last=%+v", dm, dm.LastMessage)
	}

	// Reply from ton618: goes to Lark and shows in the log as the owner's.
	if rec := do(http.MethodPost, "/api/connectors/conversations/"+dm.ID+"/reply", `{"text":"On it"}`); rec.Code != http.StatusOK {
		t.Fatalf("reply: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/connectors/conversations/"+dm.ID+"/detail", "")
	var detail protocol.IntegrationConversationDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body.String())
	}
	if detail.Thread == nil || detail.Thread.ID != dmThread || len(detail.Messages) != 2 {
		t.Fatalf("detail: thread=%v messages=%+v", detail.Thread, detail.Messages)
	}
	if last := detail.Messages[1]; last.Direction != "out" || last.SenderKind != "owner" || last.Text != "On it" {
		t.Fatalf("owner reply not logged: %+v", last)
	}

	// Mute + read.
	if rec := do(http.MethodPatch, "/api/connectors/conversations/"+dm.ID, `{"muted":true,"read":true}`); rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/bots/"+bot.ID+"/integrations", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	for _, c := range got.Conversations {
		if c.ID == dm.ID && (!c.Muted || c.Unread) {
			t.Fatalf("muted+read dm: %+v", c)
		}
	}
	if got.Providers[0].Unread != 1 {
		t.Fatalf("unread after mute: %+v", got.Providers[0])
	}
}

func TestIntegrationStatusAndUnread(t *testing.T) {
	now := time.Now().UTC()
	in := &protocol.ConversationMessage{Direction: "in", CreatedAt: now.Format(time.RFC3339Nano)}
	out := &protocol.ConversationMessage{Direction: "out", CreatedAt: now.Format(time.RFC3339Nano)}
	if integrationStatus(protocol.ExternalConversation{Paused: true}, protocol.ThreadStatusRunning, true) != protocol.IntegrationStatusPaused {
		t.Fatal("paused wins")
	}
	if integrationStatus(protocol.ExternalConversation{}, protocol.ThreadStatusAwaitingApproval, false) != protocol.IntegrationStatusNeedsYou {
		t.Fatal("awaiting approval is needs you")
	}
	if integrationStatus(protocol.ExternalConversation{}, protocol.ThreadStatusIdle, true) != protocol.IntegrationStatusNeedsYou {
		t.Fatal("crew waiting on the owner is needs you")
	}
	if integrationStatus(protocol.ExternalConversation{}, protocol.ThreadStatusRunning, false) != protocol.IntegrationStatusRunning {
		t.Fatal("running")
	}
	if !conversationUnread(protocol.ExternalConversation{}, in) || conversationUnread(protocol.ExternalConversation{}, out) {
		t.Fatal("unread follows the last inbound line")
	}
	if conversationUnread(protocol.ExternalConversation{Muted: true}, in) {
		t.Fatal("muted is never unread")
	}
	if conversationUnread(protocol.ExternalConversation{ReadAt: now.Add(time.Second).Format(time.RFC3339Nano)}, in) {
		t.Fatal("read after the last line")
	}
}
