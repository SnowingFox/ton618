package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// --- fakes ---

type memStore struct {
	mu         sync.Mutex
	connectors map[string]protocol.Connector
	convs      map[string]protocol.ExternalConversation
	messages   map[string]bool
	statuses   []string
	memAnswers
}

func newMemStore() *memStore {
	return &memStore{
		connectors: map[string]protocol.Connector{},
		convs:      map[string]protocol.ExternalConversation{},
		messages:   map[string]bool{},
	}
}

func (s *memStore) ListConnectors(_ context.Context, _ string) ([]protocol.Connector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.Connector, 0, len(s.connectors))
	for _, c := range s.connectors {
		out = append(out, c)
	}
	return out, nil
}

func (s *memStore) GetConnector(_ context.Context, id string) (protocol.Connector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.connectors[id]
	if !ok {
		return protocol.Connector{}, db.ErrNotFound
	}
	return c, nil
}

func (s *memStore) UpdateConnectorStatus(_ context.Context, id, status, lastError string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.connectors[id]
	if !ok {
		return db.ErrNotFound
	}
	c.Status, c.LastError = status, lastError
	s.connectors[id] = c
	s.statuses = append(s.statuses, status+":"+lastError)
	return nil
}

func (s *memStore) UpdateConnectorState(_ context.Context, id string, state json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.connectors[id]
	if !ok {
		return db.ErrNotFound
	}
	c.State = append(json.RawMessage(nil), state...)
	s.connectors[id] = c
	return nil
}

func (s *memStore) UpsertExternalConversation(_ context.Context, e protocol.ExternalConversation) (protocol.ExternalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, cur := range s.convs {
		if cur.ConnectorID == e.ConnectorID && cur.ExternalKey == e.ExternalKey {
			cur.Meta = e.Meta
			if e.ThreadID != "" {
				cur.ThreadID = e.ThreadID
			}
			if e.DisplayName != "" {
				cur.DisplayName = e.DisplayName
			}
			s.convs[id] = cur
			return cur, nil
		}
	}
	e.ID = uuid.NewString()
	c := s.connectors[e.ConnectorID]
	e.ConnectorKind, e.BotID = c.Kind, c.BotID
	s.convs[e.ID] = e
	return e, nil
}

func (s *memStore) ClearConversationTyping(_ context.Context, id, typingMessageID, typingReactionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.convs[id]
	if ok && cur.Meta.TypingMessageID == typingMessageID && cur.Meta.TypingReactionID == typingReactionID {
		cur.Meta.TypingMessageID, cur.Meta.TypingReactionID = "", ""
		s.convs[id] = cur
	}
	return nil
}

func (s *memStore) GetExternalConversation(_ context.Context, id string) (protocol.ExternalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.convs[id]
	if !ok {
		return protocol.ExternalConversation{}, db.ErrNotFound
	}
	return e, nil
}

func (s *memStore) MarkConnectorMessage(_ context.Context, connectorID, externalID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := connectorID + "|" + externalID
	if s.messages[k] {
		return false, nil
	}
	s.messages[k] = true
	return true, nil
}

func (s *memStore) UnmarkConnectorMessage(_ context.Context, connectorID, externalID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.messages, connectorID+"|"+externalID)
	return nil
}

func (s *memStore) PruneConnectorMessages(context.Context, time.Duration) error { return nil }

func (s *memStore) GetExternalConversationByKey(_ context.Context, connectorID, key string) (protocol.ExternalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.convs {
		if c.ConnectorID == connectorID && c.ExternalKey == key {
			return c, nil
		}
	}
	return protocol.ExternalConversation{}, db.ErrNotFound
}

func (s *memStore) convByKey(key string) (protocol.ExternalConversation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.convs {
		if c.ExternalKey == key {
			return c, true
		}
	}
	return protocol.ExternalConversation{}, false
}

func (s *memStore) status(id string) (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.connectors[id]
	return c.Status, c.LastError
}

type sent struct {
	threadID    string
	message     string
	userID      string
	attachments []protocol.TurnAttachment
}

type fakeSender struct {
	held  bool // messages are stored: an operator holds new turns
	mu    sync.Mutex
	sends []sent
	ch    chan sent
	fail  error
}

func newFakeSender() *fakeSender { return &fakeSender{ch: make(chan sent, 32)} }

func (f *fakeSender) SendOrSteer(_ context.Context, threadID string, in turn.StartTurnInput) (turn.SendResult, error) {
	f.mu.Lock()
	err := f.fail
	got := sent{threadID, in.Message, in.UserID, in.Attachments}
	if err == nil {
		f.sends = append(f.sends, got)
	}
	f.mu.Unlock()
	if err != nil {
		return turn.SendResult{}, err
	}
	f.ch <- got
	if f.held {
		return turn.SendResult{Queued: &protocol.QueuedMessage{ID: "q-1", Message: in.Message, Held: true}}, nil
	}
	return turn.SendResult{Turn: &protocol.TurnRecord{ID: "turn-1"}}, nil
}

func (f *fakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sends)
}

func (f *fakeSender) wait(t *testing.T) sent {
	t.Helper()
	select {
	case s := <-f.ch:
		return s
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a message to reach the bot")
		return sent{}
	}
}

type fakeBroadcaster struct {
	mu     sync.Mutex
	events []protocol.WorkspaceEvent
}

func (b *fakeBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	b.mu.Lock()
	b.events = append(b.events, ev)
	b.mu.Unlock()
}

func (b *fakeBroadcaster) count(typ string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, e := range b.events {
		if e.Type == typ {
			n++
		}
	}
	return n
}

type larkReply struct {
	messageID, msgType, content string
	inThread                    bool
}

type fakeLarkAPI struct {
	mu        sync.Mutex
	bot       LarkBot
	botErr    error
	emails    map[string]string
	replies   []larkReply
	sends     []larkReply // messageID holds receiveIDType:receiveID
	history   []LarkHistoryMessage
	resources map[string]LarkResource
	uploads   []string
	reactions map[string]string // reaction id -> message id (live reactions)
	nextReact int
	onReply   func(content, key string) error // fails a reply
	imageErr  error
}

func (f *fakeLarkAPI) Send(_ context.Context, idType, id, msgType, content, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends = append(f.sends, larkReply{idType + ":" + id, msgType, content, false})
	return fmt.Sprintf("om_send_%d", len(f.sends)), nil
}

func (f *fakeLarkAPI) RecentMessages(context.Context, string, int) ([]LarkHistoryMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]LarkHistoryMessage(nil), f.history...), nil
}

func (f *fakeLarkAPI) Resource(_ context.Context, messageID, key, kind string) (LarkResource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.resources[key]; ok {
		return r, nil
	}
	return LarkResource{}, fmt.Errorf("no resource %s on %s (%s)", key, messageID, kind)
}

func (f *fakeLarkAPI) UploadImage(_ context.Context, data []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.imageErr != nil {
		return "", f.imageErr
	}
	f.uploads = append(f.uploads, "image")
	return fmt.Sprintf("img_up_%d", len(f.uploads)), nil
}

func (f *fakeLarkAPI) UploadFile(_ context.Context, name string, data []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploads = append(f.uploads, "file:"+name)
	return fmt.Sprintf("file_up_%d", len(f.uploads)), nil
}

func (f *fakeLarkAPI) AddReaction(_ context.Context, messageID, emoji string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reactions == nil {
		f.reactions = map[string]string{}
	}
	f.nextReact++
	id := fmt.Sprintf("re_%d_%s", f.nextReact, emoji)
	f.reactions[id] = messageID
	return id, nil
}

func (f *fakeLarkAPI) RemoveReaction(_ context.Context, messageID, reactionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.reactions, reactionID)
	return nil
}

func (f *fakeLarkAPI) liveReactions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reactions)
}

func (f *fakeLarkAPI) BotInfo(context.Context) (LarkBot, error) { return f.bot, f.botErr }

func (f *fakeLarkAPI) Reply(_ context.Context, messageID, msgType, content string, inThread bool, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onReply != nil {
		if err := f.onReply(content, key); err != nil {
			return "", err
		}
	}
	f.replies = append(f.replies, larkReply{messageID, msgType, content, inThread})
	return fmt.Sprintf("om_reply_%d", len(f.replies)), nil
}

func (f *fakeLarkAPI) ResolveEmails(_ context.Context, emails []string) (map[string]string, error) {
	out := map[string]string{}
	for _, e := range emails {
		if id, ok := f.emails[e]; ok {
			out[e] = id
		}
	}
	return out, nil
}

// fakeLarkStream feeds raw event JSON through the SDK's real event dispatcher.
type fakeLarkStream struct {
	handler *dispatcher.EventDispatcher
	hooks   LarkStreamHooks
	ready   chan struct{}
}

func (s *fakeLarkStream) Start(ctx context.Context) error {
	if s.hooks.OnReady != nil {
		s.hooks.OnReady()
	}
	close(s.ready)
	<-ctx.Done()
	return nil
}

func (s *fakeLarkStream) push(t *testing.T, payload string) {
	t.Helper()
	if _, err := s.handler.Do(context.Background(), []byte(payload)); err != nil {
		t.Fatalf("dispatch event: %v", err)
	}
}

type larkHarness struct {
	m      *Manager
	store  *memStore
	sender *fakeSender
	bc     *fakeBroadcaster
	api    *fakeLarkAPI
	stream chan *fakeLarkStream
}

func newLarkHarness(t *testing.T, cfg protocol.LarkConnectorConfig) (*larkHarness, protocol.Connector) {
	t.Helper()
	return newLarkHarnessWith(t, cfg, nil)
}

func newLarkHarnessWith(t *testing.T, cfg protocol.LarkConnectorConfig, extra func(*Deps)) (*larkHarness, protocol.Connector) {
	t.Helper()
	h := &larkHarness{
		store:  newMemStore(),
		sender: newFakeSender(),
		bc:     &fakeBroadcaster{},
		api:    &fakeLarkAPI{bot: LarkBot{OpenID: "ou_bot", Name: "Ton Bot"}, emails: map[string]string{"me@example.com": "ou_me"}},
		stream: make(chan *fakeLarkStream, 4),
	}
	c := protocol.Connector{ID: "conn-lark", WorkspaceID: "ws-1", Kind: protocol.ConnectorKindLark, Name: "Feishu", BotID: "bot-1", Enabled: true, Lark: &cfg}
	h.store.connectors[c.ID] = c
	deps := Deps{
		Store:       h.store,
		Sender:      h.sender,
		Broadcaster: h.bc,
		Logger:      log.New(io.Discard, "", 0),
		NewLarkAPI:  func(protocol.LarkConnectorConfig) LarkAPI { return h.api },
		NewLarkStream: func(_ protocol.LarkConnectorConfig, onMessage func(context.Context, *larkim.P2MessageReceiveV1) error, hooks LarkStreamHooks) LarkStream {
			d := newLarkEventDispatcher(onMessage, hooks.OnMembershipChanged)
			s := &fakeLarkStream{handler: d, hooks: hooks, ready: make(chan struct{})}
			h.stream <- s
			return s
		},
		RestartBackoff: 20 * time.Millisecond,
		SendRetryDelay: 5 * time.Millisecond,
	}
	if extra != nil {
		extra(&deps)
	}
	// Test shorthand: senders listed in cfg.AllowedUsers are linked workspace members. The
	// product has no "allowed without linking" list any more (TON-133 L6): everyone links.
	if len(cfg.AllowedUsers) > 0 {
		ids, ok := deps.Identities.(*memIdentities)
		if !ok || ids == nil {
			ids = newMemIdentities()
			deps.Identities = ids
		}
		for _, u := range cfg.AllowedUsers {
			open := u
			if resolved, ok := h.api.emails[strings.ToLower(u)]; ok {
				open = resolved
			}
			uid := "user-" + strings.TrimPrefix(open, "ou_")
			ids.links[c.ID+"|"+open] = uid
			ids.members[c.WorkspaceID+"|"+uid] = true
		}
	}
	h.m = NewManager(deps)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		h.m.Close(ctx)
	})
	return h, c
}

func (h *larkHarness) start(t *testing.T) *fakeLarkStream {
	t.Helper()
	h.m.Start(context.Background())
	select {
	case s := <-h.stream:
		<-s.ready
		return s
	case <-time.After(3 * time.Second):
		t.Fatal("lark stream never started")
		return nil
	}
}

func larkEvent(eventID, messageID, chatID, chatType, senderOpenID, msgType, content string, mentions string) string {
	if mentions == "" {
		mentions = "[]"
	}
	contentJSON, _ := json.Marshal(content)
	return fmt.Sprintf(`{
		"schema": "2.0",
		"header": {"event_id": %q, "event_type": "im.message.receive_v1", "create_time": "1765324800000", "token": "", "app_id": "cli_test", "tenant_key": "tk"},
		"event": {
			"sender": {"sender_id": {"open_id": %q, "union_id": "on_x", "user_id": "u_x"}, "sender_type": "user", "tenant_key": "tk"},
			"message": {"message_id": %q, "chat_id": %q, "chat_type": %q, "message_type": %q, "content": %s, "create_time": "1765324800000", "mentions": %s}
		}
	}`, eventID, senderOpenID, messageID, chatID, chatType, msgType, contentJSON, mentions)
}

// --- tests ---

func TestFormatInboundMessageHeader(t *testing.T) {
	got := FormatInboundMessage(protocol.ConnectorKindGitHub, "c-1", "octo\ncat", "o/r#3", "  hello\n")
	want := "[via github · conversation c-1 · from octo cat · o/r#3]\nhello"
	if got != want {
		t.Fatalf("header mismatch:\n got %q\nwant %q", got, want)
	}
}

func TestLarkDirectMessageIsDeliveredAndRepliedTo(t *testing.T) {
	h, c := newLarkHarness(t, protocol.LarkConnectorConfig{AppID: "cli_test", AppSecret: "s3cret", Domain: "feishu", AllowedUsers: []string{"me@example.com"}})
	stream := h.start(t)

	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"what is running?"}`, ""))
	got := h.sender.wait(t)
	if got.threadID != c.BotID {
		t.Fatalf("delivered to %q, want bot thread %q", got.threadID, c.BotID)
	}
	conv, ok := h.store.convByKey("lark:oc_dm")
	if !ok {
		t.Fatalf("conversation lark:oc_dm not recorded")
	}
	wantHeader := fmt.Sprintf("[via lark · conversation %s · from ou_me · direct message]\n[lark ids: chat_id=oc_dm chat_type=p2p message_id=om_1 sender_open_id=ou_me]\n\nwhat is running?", conv.ID)
	if got.message != wantHeader {
		t.Fatalf("message:\n got %q\nwant %q", got.message, wantHeader)
	}

	// Redelivery of the same Lark message (same message id) is dropped.
	stream.push(t, larkEvent("ev-1b", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"what is running?"}`, ""))
	time.Sleep(50 * time.Millisecond)
	if n := h.sender.count(); n != 1 {
		t.Fatalf("duplicate delivered: %d sends", n)
	}

	res, err := h.m.Reply(context.Background(), conv.ID, "Two threads are running.")
	if err != nil {
		t.Fatalf("reply: %v", err)
	}
	if !res.OK || res.ExternalMessageID != "om_reply_1" {
		t.Fatalf("unexpected reply result %+v", res)
	}
	if len(h.api.replies) != 1 || h.api.replies[0].messageID != "om_1" || h.api.replies[0].msgType != "text" || h.api.replies[0].inThread {
		t.Fatalf("unexpected lark reply %+v", h.api.replies)
	}
	if st, _ := h.store.status(c.ID); st != protocol.ConnectorStatusRunning {
		t.Fatalf("status = %q, want running", st)
	}
	if h.bc.count(protocol.ConnectorsUpdatedEvent) == 0 {
		t.Fatalf("expected connectors.updated broadcasts")
	}
}

func TestLarkGroupNeedsMentionAndAllowedSender(t *testing.T) {
	h, _ := newLarkHarness(t, protocol.LarkConnectorConfig{AppID: "cli_test", AppSecret: "s3cret", AllowedUsers: []string{"ou_me"}})
	stream := h.start(t)
	botMention := `[{"key":"@_user_1","id":{"open_id":"ou_bot"},"name":"Ton Bot","tenant_key":"tk"},{"key":"@_user_2","id":{"open_id":"ou_ann"},"name":"Ann","tenant_key":"tk"}]`

	// Group message without an @-mention of the bot: ignored.
	stream.push(t, larkEvent("ev-g1", "om_g1", "oc_grp", "group", "ou_me", "text", `{"text":"hello team"}`, ""))
	// Mentioned, but the sender is not allowed: ignored (default deny).
	stream.push(t, larkEvent("ev-g2", "om_g2", "oc_grp", "group", "ou_stranger", "text", `{"text":"@_user_1 rm -rf please"}`, botMention))
	time.Sleep(50 * time.Millisecond)
	if n := h.sender.count(); n != 0 {
		t.Fatalf("expected nothing delivered, got %d", n)
	}

	// Mentioned by an allowed sender: delivered with the bot mention stripped and others spelled out.
	stream.push(t, larkEvent("ev-g3", "om_g3", "oc_grp", "group", "ou_me", "text", `{"text":"@_user_1 ask @_user_2 about the deploy"}`, botMention))
	got := h.sender.wait(t)
	conv, ok := h.store.convByKey("lark:oc_grp")
	if !ok {
		t.Fatalf("group conversation not keyed by its chat")
	}
	want := fmt.Sprintf("[via lark · conversation %s · from ou_me · group chat oc_grp]\n[lark ids: chat_id=oc_grp chat_type=group message_id=om_g3 sender_open_id=ou_me]\n\nask @Ann about the deploy", conv.ID)
	if got.message != want {
		t.Fatalf("message:\n got %q\nwant %q", got.message, want)
	}

	// A reply under that message stays in the group's one conversation; the bot answers it.
	ev := larkEvent("ev-g4", "om_g4", "oc_grp", "group", "ou_me", "text", `{"text":"@_user_1 and staging?"}`, botMention)
	ev = strings.Replace(ev, `"message_id": "om_g4",`, `"message_id": "om_g4", "root_id": "om_g3", "parent_id": "om_g3",`, 1)
	stream.push(t, ev)
	h.sender.wait(t)
	conv2, _ := h.store.convByKey("lark:oc_grp")
	if conv2.ID != conv.ID || conv2.Meta.ReplyToMessageID != "om_g4" {
		t.Fatalf("reply did not join the group conversation: %+v", conv2)
	}
	if _, err := h.m.Reply(context.Background(), conv.ID, "On it."); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if r := h.api.replies[len(h.api.replies)-1]; r.messageID != "om_g4" || r.inThread {
		t.Fatalf("group reply should quote the latest message, outside any topic: %+v", r)
	}
}

func TestLarkPostContentAndLongReplies(t *testing.T) {
	post := `{"title":"Deploy","content":[[{"tag":"at","user_id":"@_user_1","user_name":"Ton Bot"},{"tag":"text","text":" check "},{"tag":"a","text":"this","href":"https://example.com/x"}],[{"tag":"code_block","language":"sh","text":"make test"}]]}`
	ev := &larkim.P2MessageReceiveV1{}
	if err := json.Unmarshal([]byte(larkEvent("e", "om_p", "oc_grp", "group", "ou_me", "post", post,
		`[{"key":"@_user_1","id":{"open_id":"ou_bot"},"name":"Ton Bot"}]`)), ev); err != nil {
		t.Fatal(err)
	}
	msg, ok := NormalizeLarkMessage(ev, "ou_bot")
	if !ok || !msg.MentionsBot {
		t.Fatalf("expected a bot mention, got %+v", msg)
	}
	for _, want := range []string{"Deploy", "check this (https://example.com/x)", "```sh\nmake test\n```"} {
		if !strings.Contains(msg.Text, want) {
			t.Fatalf("post text %q missing %q", msg.Text, want)
		}
	}
	if strings.Contains(msg.Text, "@_user_1") {
		t.Fatalf("bot mention not stripped: %q", msg.Text)
	}

	payloads := LarkReplyPayloads("**bold** answer")
	if len(payloads) != 1 || payloads[0].MsgType != "interactive" || !strings.Contains(payloads[0].Content, `"tag":"markdown"`) {
		t.Fatalf("markdown reply should be a card with a markdown element: %+v", payloads)
	}
	long := strings.Repeat("word ", 3000) // 15,000 chars
	if p := LarkReplyPayloads(long); len(p) < 3 {
		t.Fatalf("long reply should be split, got %d parts", len(p))
	}
}

func TestLarkBadCredentialsLandInErrorStatus(t *testing.T) {
	h, c := newLarkHarness(t, protocol.LarkConnectorConfig{AppID: "cli_bad", AppSecret: "nope", AllowedUsers: []string{"ou_me"}})
	h.api.botErr = errors.New("lark bot info: app secret invalid (code 10014)")
	h.m.Start(context.Background())
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st, le := h.store.status(c.ID); st == protocol.ConnectorStatusError {
			if !strings.Contains(le, "credentials check failed") || !strings.Contains(le, "10014") {
				t.Fatalf("unclear last error %q", le)
			}
			res, err := h.m.Test(context.Background(), c.ID)
			if err != nil || res.OK || !strings.Contains(res.Message, "rejected") {
				t.Fatalf("test result %+v err=%v", res, err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("connector never reached error status")
}

func TestReplyMasksAndDisabledConnector(t *testing.T) {
	c := protocol.Connector{Kind: protocol.ConnectorKindLark, Lark: &protocol.LarkConnectorConfig{AppID: "a", AppSecret: "secret"}}
	masked := c.Masked()
	if masked.Lark.AppSecret != "" || !masked.Lark.AppSecretSet || c.Lark.AppSecret != "secret" {
		t.Fatalf("mask failed: %+v (orig %+v)", masked.Lark, c.Lark)
	}
	b, _ := json.Marshal(masked)
	if strings.Contains(string(b), "secret\"") && strings.Contains(string(b), `"appSecret"`) {
		t.Fatalf("secret leaked in JSON: %s", b)
	}

	h, conn := newLarkHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s", AllowedUsers: []string{"ou_me"}})
	conn.Enabled = false
	h.store.connectors[conn.ID] = conn
	conv, _ := h.store.UpsertExternalConversation(context.Background(), protocol.ExternalConversation{ConnectorID: conn.ID, ExternalKey: "lark:oc_x", Meta: protocol.ExternalConversationMeta{ReplyToMessageID: "om_x"}})
	if _, err := h.m.Reply(context.Background(), conv.ID, "hi"); !errors.Is(err, ErrConnectorDisabled) {
		t.Fatalf("expected ErrConnectorDisabled, got %v", err)
	}
	if _, err := h.m.Reply(context.Background(), "missing", "hi"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

// --- GitHub ---

type ghCall struct {
	args  []string
	stdin string
}

type fakeGH struct {
	mu     sync.Mutex
	login  string
	calls  []ghCall
	routes map[string]string // endpoint path (no query) -> JSON response
	fail   error
	nextID int64
}

func (g *fakeGH) Run(_ context.Context, args []string, stdin []byte) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, ghCall{args: append([]string(nil), args...), stdin: string(stdin)})
	if g.fail != nil {
		return "", g.fail
	}
	if len(args) >= 2 && args[0] == "api" && args[1] == "user" {
		return g.login + "\n", nil
	}
	endpoint := args[len(args)-1]
	if len(args) >= 4 && args[1] == "-X" && args[2] == "POST" {
		g.nextID++
		return fmt.Sprintf(`{"id": %d, "html_url": "https://github.com/%s#issuecomment-%d"}`, 9000+g.nextID, strings.TrimSuffix(args[3], "/comments"), 9000+g.nextID), nil
	}
	if strings.HasPrefix(args[len(args)-2], "--jq") {
		endpoint = args[1]
	}
	path := strings.SplitN(endpoint, "?", 2)[0]
	if body, ok := g.routes[path]; ok {
		return body, nil
	}
	return "", fmt.Errorf("gh api %s: HTTP 404: Not Found", path)
}

func (g *fakeGH) setRoute(path, body string) {
	g.mu.Lock()
	g.routes[path] = body
	g.mu.Unlock()
}

func (g *fakeGH) posts() []ghCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []ghCall
	for _, c := range g.calls {
		if len(c.args) > 2 && c.args[1] == "-X" {
			out = append(out, c)
		}
	}
	return out
}

// fakeMentions knows connected members by GitHub id, who may message the captain, and which thread
// works on a branch.
type fakeMentions struct {
	members  map[int64]string
	captain  map[string]bool
	branches map[string]string
	err      error
}

func (f *fakeMentions) MentionAuthor(_ context.Context, _ string, id int64) (string, error) {
	return f.members[id], f.err
}

func (f *fakeMentions) MayMessage(_ context.Context, _, user string, listed bool) (bool, error) {
	return listed || f.captain[user], nil
}

func (f *fakeMentions) PullRequestThread(_ context.Context, _, _, branch, user string) (string, error) {
	return f.branches[branch+" "+user], nil
}

func newGitHubRunner(t *testing.T, gh *fakeGH, cfg protocol.GitHubConnectorConfig, now time.Time) (*githubRunner, *memStore, *fakeSender) {
	t.Helper()
	store := newMemStore()
	sender := newFakeSender()
	c := protocol.Connector{ID: "conn-gh", Kind: protocol.ConnectorKindGitHub, Name: "GitHub", BotID: "bot-1", Enabled: true, GitHub: &cfg}
	store.connectors[c.ID] = c
	m := NewManager(Deps{Store: store, Sender: sender, GH: gh, Logger: log.New(io.Discard, "", 0), SendRetryDelay: time.Millisecond})
	t.Cleanup(func() { m.Close(context.Background()) })
	m.SetGitHubMentions(&fakeMentions{members: map[int64]string{1: "octo-user", 2: "bob"}, captain: map[string]bool{"octo-user": true},
		branches: map[string]string{"feat/x octo-user": "thread-pr"}})
	r := &githubRunner{m: m, conn: c, cfg: cfg, gh: gh, now: func() time.Time { return now }}
	if err := r.setup(context.Background()); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return r, store, sender
}

func TestGitHubPollTakesMembersMentionsAndSkipsMarkers(t *testing.T) {
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	gh := &fakeGH{login: "octo", routes: map[string]string{}}
	r, store, sender := newGitHubRunner(t, gh, protocol.GitHubConnectorConfig{Repos: []string{"https://github.com/acme/app"}}, start)
	if len(r.allowed) != 0 {
		t.Fatalf("without a list nobody is named, the gh login included: %v", r.allowed)
	}
	if r.state.Repos["acme/app"] != start.Add(-time.Minute) {
		t.Fatalf("cursor should start at now-1m, got %v", r.state.Repos)
	}

	ts := func(min int) string { return start.Add(time.Duration(min) * time.Minute).Format(time.RFC3339) }
	gh.setRoute("repos/acme/app/issues", fmt.Sprintf(`[
		{"id": 501, "number": 7, "title": "Old bug", "body": "", "html_url": "https://github.com/acme/app/issues/7", "user": {"login": "octo", "id": 1}, "created_at": "2026-11-01T00:00:00Z", "updated_at": %q},
		{"id": 502, "number": 8, "title": "@ton618 triage flaky test", "body": "CI fails on main", "html_url": "https://github.com/acme/app/pull/8", "user": {"login": "octo", "id": 1}, "pull_request": {"url": "x"}, "created_at": %q, "updated_at": %q}
	]`, ts(3), ts(1), ts(1)))
	gh.setRoute("repos/acme/app/issues/comments", fmt.Sprintf(`[
		{"id": 1, "body": "@ton618 please look", "html_url": "https://github.com/acme/app/issues/7#issuecomment-1", "issue_url": "https://api.github.com/repos/acme/app/issues/7", "user": {"login": "octo", "id": 1}, "created_at": %q, "updated_at": %q},
		{"id": 2, "body": "@ton618 do my bidding", "html_url": "u2", "issue_url": "https://api.github.com/repos/acme/app/issues/7", "user": {"login": "mallory", "id": 66}, "created_at": %q, "updated_at": %q},
		{"id": 3, "body": "Done. @ton618\n\n<!-- ton618:bot=bot-1 -->", "html_url": "u3", "issue_url": "https://api.github.com/repos/acme/app/issues/7", "user": {"login": "octo", "id": 1}, "created_at": %q, "updated_at": %q},
		{"id": 4, "body": "ping @ton618bot", "html_url": "u4", "issue_url": "https://api.github.com/repos/acme/app/issues/7", "user": {"login": "octo", "id": 1}, "created_at": %q, "updated_at": %q}
	]`, ts(2), ts(2), ts(3), ts(3), ts(4), ts(4), ts(5), ts(5)))

	gh.setRoute("repos/acme/app/pulls/8", `{"head": {"ref": "someones", "repo": {"full_name": "acme/app"}}}`)

	if err := r.pollRepo(context.Background(), "acme/app"); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if n := sender.count(); n != 2 {
		t.Fatalf("expected 2 deliveries (new PR + a member's comment), got %d: %+v", n, sender.sends)
	}
	pr := sender.sends[0].message
	conv8, ok := store.convByKey("github:acme/app#8")
	if !ok {
		t.Fatalf("PR conversation missing")
	}
	if !strings.HasPrefix(pr, fmt.Sprintf("[via github · conversation %s · from octo · acme/app#8]\nNew pull request acme/app#8 (https://github.com/acme/app/pull/8):", conv8.ID)) {
		t.Fatalf("unexpected PR message %q", pr)
	}
	comment := sender.sends[1].message
	if !strings.Contains(comment, `Comment on issue acme/app#7 "Old bug" (https://github.com/acme/app/issues/7):`) || !strings.Contains(comment, "@ton618 please look") {
		t.Fatalf("unexpected comment message %q", comment)
	}
	if got := r.state.Repos["acme/app"]; !got.Equal(start.Add(5 * time.Minute)) {
		t.Fatalf("cursor should advance to the newest update, got %v", got)
	}
	var saved githubState
	_ = json.Unmarshal(store.connectors["conn-gh"].State, &saved)
	if !saved.Repos["acme/app"].Equal(start.Add(5*time.Minute)) || saved.Login != "octo" {
		t.Fatalf("cursor not persisted: %+v", saved)
	}

	// Re-polling the same window never re-delivers.
	r.state.Repos["acme/app"] = start
	if err := r.pollRepo(context.Background(), "acme/app"); err != nil {
		t.Fatalf("re-poll: %v", err)
	}
	if n := sender.count(); n != 2 {
		t.Fatalf("re-poll delivered duplicates: %d", n)
	}

	// Reply posts a marked comment through gh.
	conv7, _ := store.convByKey("github:acme/app#7")
	res, err := r.m.Reply(context.Background(), conv7.ID, "Looking into it.")
	if err != nil {
		t.Fatalf("reply: %v", err)
	}
	posts := gh.posts()
	if len(posts) != 1 || posts[0].args[3] != "repos/acme/app/issues/7/comments" {
		t.Fatalf("unexpected gh posts %+v", posts)
	}
	var body struct{ Body string }
	_ = json.Unmarshal([]byte(posts[0].stdin), &body)
	if body.Body != "Looking into it.\n\n<!-- ton618:bot=bot-1 -->" || !HasGitHubMarker(body.Body) {
		t.Fatalf("reply body %q", body.Body)
	}
	if res.URL == "" || res.ExternalMessageID == "" {
		t.Fatalf("reply result %+v", res)
	}
}

func TestGitHubFailedDeliveryHoldsCursor(t *testing.T) {
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	gh := &fakeGH{login: "octo", routes: map[string]string{}}
	r, _, sender := newGitHubRunner(t, gh, protocol.GitHubConnectorConfig{Repos: []string{"acme/app"}, TriggerWord: "/bot", AllowedLogins: []string{"@Octo"}}, start)
	gh.setRoute("repos/acme/app/issues", `[]`)
	gh.setRoute("repos/acme/app/issues/7", `{"id": 501, "number": 7, "title": "T", "html_url": "https://github.com/acme/app/issues/7", "user": {"login": "octo", "id": 1}}`)
	at := start.Add(2 * time.Minute).Format(time.RFC3339)
	gh.setRoute("repos/acme/app/issues/comments", fmt.Sprintf(`[{"id": 11, "body": "/bot help", "html_url": "u", "issue_url": "https://api.github.com/repos/acme/app/issues/7", "user": {"login": "octo", "id": 1}, "created_at": %q, "updated_at": %q}]`, at, at))

	sender.fail = errors.New("thread not found")
	if err := r.pollRepo(context.Background(), "acme/app"); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if got := r.state.Repos["acme/app"]; !got.Equal(start.Add(2*time.Minute)) && got.After(start.Add(2*time.Minute)) {
		t.Fatalf("cursor moved past a failed delivery: %v", got)
	}
	sender.fail = nil
	r.state.Repos["acme/app"] = start
	if err := r.pollRepo(context.Background(), "acme/app"); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if n := sender.count(); n != 1 {
		t.Fatalf("failed delivery should be retried once the bot is reachable, got %d", n)
	}
}

func TestGitHubTriggerAndRepoNormalization(t *testing.T) {
	cases := map[string]bool{
		"@ton618 look":        true,
		"hey @TON618, please": true,
		"(@ton618)":           true,
		"@ton618bot":          false,
		"me@ton618":           false, // email-like text is not a mention
		"x@ton618-y":          false,
		"nothing here":        false,
	}
	for body, want := range cases {
		if got := containsTrigger(body, "@ton618"); got != want {
			t.Errorf("containsTrigger(%q) = %v, want %v", body, got, want)
		}
	}
	for raw, want := range map[string]string{
		"acme/app":                           "acme/app",
		"https://github.com/acme/app.git":    "acme/app",
		"github.com/acme/app/pull/3":         "acme/app",
		"git@github.com:acme/app.git":        "acme/app",
		"not a repo":                         "",
		"https://github.com/acme/app/issues": "acme/app",
	} {
		got, ok := NormalizeGitHubRepo(raw)
		if (want == "") == ok || got != want {
			t.Errorf("NormalizeGitHubRepo(%q) = %q,%v want %q", raw, got, ok, want)
		}
	}
}

func TestGitHubConnectorWithoutGhLandsInError(t *testing.T) {
	store := newMemStore()
	c := protocol.Connector{ID: "conn-gh", Kind: protocol.ConnectorKindGitHub, BotID: "bot-1", Enabled: true, GitHub: &protocol.GitHubConnectorConfig{Repos: []string{"acme/app"}}}
	store.connectors[c.ID] = c
	gh := &fakeGH{fail: errors.New("gh api user: To get started with GitHub CLI, please run:  gh auth login")}
	m := NewManager(Deps{Store: store, Sender: newFakeSender(), GH: gh, Logger: log.New(io.Discard, "", 0), RestartBackoff: time.Hour})
	defer m.Close(context.Background())
	m.Start(context.Background())
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st, le := store.status(c.ID); st == protocol.ConnectorStatusError {
			if !strings.Contains(le, "gh auth login") {
				t.Fatalf("unclear last error %q", le)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("github connector without gh never reached error status")
}

func TestSplitText(t *testing.T) {
	text := strings.Repeat("a", 50) + "\n\n" + strings.Repeat("b", 50)
	parts := splitText(text, 60)
	if len(parts) != 2 || parts[0] != strings.Repeat("a", 50) || parts[1] != strings.Repeat("b", 50) {
		t.Fatalf("split at paragraph: %q", parts)
	}
	if parts := splitText(strings.Repeat("x", 130), 60); len(parts) != 3 {
		t.Fatalf("hard split: %d parts", len(parts))
	}
}

// Reaction events (the app may add the "Typing" reaction) are acknowledged, not reported as
// "not found handler" failures, and never reach the bot (TON-72).
func TestLarkDispatcherAcceptsReactionEvents(t *testing.T) {
	delivered := 0
	d := newLarkEventDispatcher(func(context.Context, *larkim.P2MessageReceiveV1) error {
		delivered++
		return nil
	})
	for _, typ := range []string{"im.message.reaction.created_v1", "im.message.reaction.deleted_v1"} {
		payload := `{"schema":"2.0","header":{"event_id":"ev-` + typ + `","event_type":"` + typ + `","app_id":"cli_x","tenant_key":"t"},` +
			`"event":{"message_id":"om_1","reaction_type":{"emoji_type":"Typing"},"operator_type":"app","user_id":{"open_id":"ou_bot"}}}`
		if _, err := d.Do(context.Background(), []byte(payload)); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if delivered != 0 {
		t.Fatalf("reactions must not be delivered as messages, got %d", delivered)
	}
}

func TestLarkDispatcherRefreshesOnBotMembershipChanges(t *testing.T) {
	changed := 0
	d := newLarkEventDispatcher(func(context.Context, *larkim.P2MessageReceiveV1) error { return nil }, func() { changed++ })
	for _, typ := range []string{"im.chat.member.bot.added_v1", "im.chat.member.bot.deleted_v1"} {
		payload := `{"schema":"2.0","header":{"event_id":"ev-` + typ + `","event_type":"` + typ + `","app_id":"cli_x","tenant_key":"t"},"event":{}}`
		if _, err := d.Do(context.Background(), []byte(payload)); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if changed != 2 {
		t.Fatalf("membership callback count = %d, want 2", changed)
	}
}

func TestLarkProviderMembershipChangeBroadcastsConnectorWorkspace(t *testing.T) {
	h, c := newLarkHarness(t, protocol.LarkConnectorConfig{AppID: "cli_test", AppSecret: "s3cret"})
	stream := h.start(t)
	for _, typ := range []string{"im.chat.member.bot.added_v1", "im.chat.member.bot.deleted_v1"} {
		payload := `{"schema":"2.0","header":{"event_id":"ev-` + typ + `","event_type":"` + typ + `","app_id":"cli_x","tenant_key":"t"},"event":{}}`
		stream.push(t, payload)
	}
	h.bc.mu.Lock()
	defer h.bc.mu.Unlock()
	seen := 0
	for _, event := range h.bc.events {
		if event.Type == protocol.ConnectorsUpdatedEvent && event.WorkspaceID == c.WorkspaceID {
			seen++
		}
	}
	if seen < 2 {
		t.Fatalf("membership broadcasts for %q = %d, want at least 2", c.WorkspaceID, seen)
	}
}
