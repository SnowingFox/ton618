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
		Identities: NewLarkIdentityStore(store),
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
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_e2e", AppSecret: "s", Domain: "feishu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), conn.ID) })
	// Both senders linked their galaxia account (the local owner, a workspace member).
	for _, open := range []string{"ou_me", "ou_ann"} {
		if err := store.LinkConnectorIdentity(ctx, conn.ID, open, "", db.DefaultUserID); err != nil {
			t.Fatal(err)
		}
	}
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

	// Reply from galaxia: goes to Lark and shows in the log as the owner's.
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
	if !conversationUnread(protocol.ExternalConversation{ReadAt: now.Add(time.Second).Format(time.RFC3339Nano)}, in) {
		// expected
	} else {
		t.Fatal("read after the last line")
	}
}

func TestIntegrationNameNeverExposesRawOpenID(t *testing.T) {
	raw := protocol.ExternalConversation{
		Meta: protocol.ExternalConversationMeta{
			ChatType:     "p2p",
			Sender:       "ou_54f46a45bb8d2fecc7af1c5a0f7c1000",
			SenderOpenID: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000",
		},
	}
	if got := integrationName(raw, protocol.IntegrationKindDM, "Feishu"); got != "Feishu user" {
		t.Fatalf("raw open_id leaked into integrationName: got %q, want %q", got, "Feishu user")
	}
	withDisplay := raw
	withDisplay.DisplayName = "ou_54f46a45bb8d2fecc7af1c5a0f7c1000"
	if got := integrationName(withDisplay, protocol.IntegrationKindDM, "Lark"); got != "Lark user" {
		t.Fatalf("raw open_id DisplayName leaked: got %q, want %q", got, "Lark user")
	}
	named := raw
	named.Meta.Sender = "Snow (ou_54f46a45bb8d2fecc7af1c5a0f7c1000)"
	if got := integrationName(named, protocol.IntegrationKindDM, "Feishu"); got != "Snow" {
		t.Fatalf("expected stripped sender name, got %q", got)
	}
}

func TestIntegrationsBackfillResolvesLinkedUserAndCounts(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	mgr := connectors.NewManager(connectors.Deps{Store: store, Identities: NewLarkIdentityStore(store), NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return &apiFakeLark{} }})
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr})
	router := srv.Router()

	user, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: db.DefaultWorkspaceID,
		Email:       fmt.Sprintf("snow-ton82-%d@example.com", time.Now().UnixNano()),
		Name:        "Snow Fox",
		Role:        "owner",
		AvatarURL:   "https://avatars.example/snow.png",
	})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "galaxia",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CreatedByUserID: user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	conn, err := store.CreateConnector(ctx, protocol.Connector{
		Kind: protocol.ConnectorKindLark, Name: "galaxia · Galaxia", BotID: bot.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{
			AppID: "cli_backfill", AppSecret: "s", Domain: "feishu",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), conn.ID) })
	if err := store.LinkConnectorIdentity(ctx, conn.ID, "ou_54f46a45bb8d2fecc7af1c5a0f7c1000", "", user.ID); err != nil {
		t.Fatal(err)
	}

	intThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Feishu · Direct message",
		TitleSource: "auto", Harness: protocol.HarnessClaudeCode, IntegrationBotID: bot.ID, Status: protocol.ThreadStatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), intThread.ID) })

	crewRunning, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Fix avatar resolution",
		Harness: protocol.HarnessClaudeCode, CaptainID: bot.ID, OriginThreadID: intThread.ID, Status: protocol.ThreadStatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crewRunning.ID) })

	crewDone, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Add backfill test",
		Harness: protocol.HarnessClaudeCode, CaptainID: bot.ID, OriginThreadID: intThread.ID, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crewDone.ID) })
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crewDone.ID, Status: protocol.TurnStatusCompleted, Harness: protocol.HarnessClaudeCode}); err != nil {
		t.Fatal(err)
	}

	conv, err := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: conn.ID, ExternalKey: "lark:oc_raw_dm", ThreadID: intThread.ID,
		Meta: protocol.ExternalConversationMeta{
			ChatID: "oc_raw_dm", ChatType: "p2p",
			Sender: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000", SenderOpenID: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000",
			LastMessageText: "hi",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// TON-90: a DM is named after the person in Lark, never after the linked galaxia account.
	paused := conn
	paused.Enabled = false
	if profile := mgr.ResolveLarkConversationProfile(ctx, paused, conv); profile.Name != "" || profile.AvatarURL != "" {
		t.Fatalf("a paused connector must not name the DM after the linked account: %+v", profile)
	}
	_, _ = store.AddConversationMessage(ctx, protocol.ConversationMessage{
		ConversationID: conv.ID, Direction: "in", SenderKind: "external",
		SenderID: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000", SenderName: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000", Text: "hi",
	})

	issOpen, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: bot.ID, Title: "Open task", Status: protocol.IssueStatusInProgress,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, issOpen.ID) })
	_ = store.SetIssueOriginConversation(ctx, issOpen.ID, conv.ID)

	issDone, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: bot.ID, Title: "Done task", Status: protocol.IssueStatusDone,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, issDone.ID) })
	_ = store.SetIssueOriginConversation(ctx, issDone.ID, conv.ID)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/bots/"+bot.ID+"/integrations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET integrations: %d %s", rec.Code, rec.Body.String())
	}
	var got protocol.BotIntegrations
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Conversations) != 1 {
		t.Fatalf("expected 1 conversation, got %d", len(got.Conversations))
	}
	c0 := got.Conversations[0]
	// The fake Lark app has no contact scope: the row is "Feishu user" and the linked account is
	// only a hint; the open-in-Feishu link targets the chat.
	if c0.Name != "Feishu user" || c0.AvatarURL != "" || c0.LinkedUserName != "Snow Fox" {
		t.Fatalf("expected the Lark fallback name with a linked hint, got name=%q avatar=%q linked=%q", c0.Name, c0.AvatarURL, c0.LinkedUserName)
	}
	if c0.OpenURL != "https://applink.feishu.cn/client/chat/open?openChatId=oc_raw_dm" {
		t.Fatalf("open url = %q", c0.OpenURL)
	}
	if c0.LastMessage == nil || c0.LastMessage.SenderName != "Feishu user" {
		t.Fatalf("expected sanitized message senderName, got %+v", c0.LastMessage)
	}
	if c0.WorkingThreadCount != 2 || c0.CompletedCrewCount != 1 || c0.OpenIssueCount != 1 || c0.DoneIssueCount != 1 {
		t.Fatalf("unexpected counts: %+v", c0)
	}
	if len(got.ActiveThreads) != 2 {
		t.Fatalf("expected 2 active threads (integration + running crew), got %d: %+v", len(got.ActiveThreads), got.ActiveThreads)
	}
	// The Finished view lists the crew whose last turn completed, tied to its conversation.
	if len(got.FinishedThreads) != 1 || got.FinishedThreads[0].ID != crewDone.ID ||
		got.FinishedThreads[0].ConversationID != conv.ID || got.FinishedThreads[0].Title != "Add backfill test" {
		t.Fatalf("finished threads: %+v", got.FinishedThreads)
	}
	if got.Providers[0].WorkingThreads != 2 || got.Providers[0].CompletedThreads != 1 || got.Providers[0].OpenIssues != 1 || got.Providers[0].DoneIssues != 1 {
		t.Fatalf("unexpected provider totals: %+v", got.Providers[0])
	}
	// Nothing from the linked account is written into the conversation.
	persisted, err := store.GetExternalConversation(ctx, conv.ID)
	if err != nil || persisted.DisplayName != "" || persisted.AvatarURL != "" {
		t.Fatalf("DB got the linked account's profile: %+v err=%v", persisted, err)
	}
}
