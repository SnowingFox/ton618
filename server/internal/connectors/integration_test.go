package connectors

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// integrationStore is a threadStore that can also create threads, link conversations to them and
// keep the message log: the full surface the manager uses to run Lark conversations in
// integration threads (as the real *db.DB does).
type integrationStore struct {
	*threadStore
	lmu      sync.Mutex
	messages []protocol.ConversationMessage
	origins  map[string]string // issue id -> conversation id
}

func (s *integrationStore) CreateThread(_ context.Context, t protocol.Thread) (protocol.Thread, error) {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	s.tmu.Lock()
	t.Code = fmt.Sprintf("TH-%d", 100+len(s.threads))
	s.threads[t.ID] = t
	s.tmu.Unlock()
	return t, nil
}

func (s *integrationStore) SetConversationThread(_ context.Context, convID, threadID, expected string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[convID]
	if !ok {
		return "", db.ErrNotFound
	}
	if c.ThreadID == "" || c.ThreadID == expected {
		c.ThreadID = threadID
		s.convs[convID] = c
	}
	return c.ThreadID, nil
}

func (s *integrationStore) AddConversationMessage(_ context.Context, m protocol.ConversationMessage) (protocol.ConversationMessage, error) {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	m.ID = uuid.NewString()
	m.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	s.messages = append(s.messages, m)
	return m, nil
}

func (s *integrationStore) ListConversationsNeedingThread(_ context.Context, connectorID string) ([]protocol.ExternalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []protocol.ExternalConversation
	for _, c := range s.convs {
		if c.ConnectorID == connectorID && c.ThreadID == "" {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *integrationStore) SetIssueOriginConversation(_ context.Context, issueID, convID string) error {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	if s.origins == nil {
		s.origins = map[string]string{}
	}
	s.origins[issueID] = convID
	return nil
}

func (s *integrationStore) setPaused(convID string, paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.convs[convID]
	c.Paused = paused
	s.convs[convID] = c
}

func (s *integrationStore) logFor(convID string) []protocol.ConversationMessage {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	var out []protocol.ConversationMessage
	for _, m := range s.messages {
		if m.ConversationID == convID {
			out = append(out, m)
		}
	}
	return out
}

func newIntegrationHarness(t *testing.T, extra func(*Deps)) (*larkHarness, *integrationStore, protocol.Connector) {
	t.Helper()
	var is *integrationStore
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli_test", AppSecret: "s3cret", Domain: "feishu", AllowedUsers: []string{"ou_me", "ou_ann"}}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is = &integrationStore{threadStore: ts}
		d.Store = is
		if extra != nil {
			extra(d)
		}
	})
	is.setThread(protocol.Thread{ID: c.BotID, IsCaptain: true, Title: "Atlas", WorkspaceID: "ws-1", TargetID: "tgt-1", BotHome: "/home/atlas", ModelKey: "claude-opus", CreatedByUserID: "user-owner"})
	return h, is, c
}

const botMentionJSON = `[{"key":"@_user_1","id":{"open_id":"ou_bot"},"name":"Ton Bot","tenant_key":"tk"}]`

func topicEvent(eventID, messageID, chatID, sender, text, threadID string) string {
	ev := larkEvent(eventID, messageID, chatID, "group", sender, "text", `{"text":"@_user_1 `+text+`"}`, botMentionJSON)
	return strings.Replace(ev, `"message_id": "`+messageID+`",`, `"message_id": "`+messageID+`", "thread_id": "`+threadID+`", "root_id": "om_root_`+threadID+`",`, 1)
}

// DM, group and topic each get their own integration thread; none reaches the captain's main
// thread; a second message in the same chat reuses its thread.
func TestIntegrationRoutingDMGroupTopic(t *testing.T) {
	h, is, c := newIntegrationHarness(t, nil)
	stream := h.start(t)

	stream.push(t, larkEvent("ev-dm1", "om_dm1", "oc_dm", "p2p", "ou_me", "text", `{"text":"hi"}`, ""))
	dm := h.sender.wait(t)
	stream.push(t, larkEvent("ev-g1", "om_g1", "oc_grp", "group", "ou_ann", "text", `{"text":"@_user_1 deploy?"}`, botMentionJSON))
	grp := h.sender.wait(t)
	stream.push(t, topicEvent("ev-t1", "om_t1", "oc_grp", "ou_me", "in the topic", "omt_1"))
	topic := h.sender.wait(t)
	stream.push(t, larkEvent("ev-dm2", "om_dm2", "oc_dm", "p2p", "ou_me", "text", `{"text":"still there?"}`, ""))
	dm2 := h.sender.wait(t)

	for name, got := range map[string]sent{"dm": dm, "group": grp, "topic": topic, "dm2": dm2} {
		if got.threadID == c.BotID {
			t.Fatalf("%s message went to the captain's main thread", name)
		}
		th, err := is.GetThread(context.Background(), got.threadID)
		if err != nil {
			t.Fatalf("%s: thread %s missing: %v", name, got.threadID, err)
		}
		if th.IntegrationBotID != c.BotID || th.IsCaptain || th.CaptainID != "" {
			t.Fatalf("%s: thread should be an integration thread of the captain: %+v", name, th)
		}
		if th.TargetID != "tgt-1" || th.Cwd != "/home/atlas" || th.ModelKey != "claude-opus" {
			t.Fatalf("%s: thread should run where and how the captain runs: %+v", name, th)
		}
	}
	if dm.threadID == grp.threadID || grp.threadID == topic.threadID || dm.threadID == topic.threadID {
		t.Fatalf("dm, group and topic must have distinct threads: %s %s %s", dm.threadID, grp.threadID, topic.threadID)
	}
	if dm2.threadID != dm.threadID {
		t.Fatalf("second DM should reuse the DM thread: %s vs %s", dm2.threadID, dm.threadID)
	}
	// TON-134: each message runs as the linked person who sent it, never the captain's owner.
	if dm.userID != "user-me" || grp.userID != "user-ann" || topic.userID != "user-me" {
		t.Fatalf("turns should run as their senders, got dm=%q group=%q topic=%q", dm.userID, grp.userID, topic.userID)
	}

	keys := map[string]string{"lark:oc_dm": dm.threadID, "lark:oc_grp": grp.threadID, "lark:oc_grp:topic:omt_1": topic.threadID}
	for key, threadID := range keys {
		conv, ok := h.store.convByKey(key)
		if !ok {
			t.Fatalf("conversation %s missing", key)
		}
		if conv.ThreadID != threadID {
			t.Fatalf("conversation %s linked to %q, want %q", key, conv.ThreadID, threadID)
		}
		if n := len(is.logFor(conv.ID)); n == 0 {
			t.Fatalf("conversation %s has no log lines", key)
		}
	}
	dmThread, _ := is.GetThread(context.Background(), dm.threadID)
	if dmThread.Title != "Feishu · Direct message" {
		t.Fatalf("dm thread title = %q", dmThread.Title)
	}
	if h.bc.count("thread.created") != 3 {
		t.Fatalf("expected 3 thread.created broadcasts, got %d", h.bc.count("thread.created"))
	}
}

// A reply from the captain (or the owner in galaxia) is logged on the conversation.
func TestIntegrationReplyIsLogged(t *testing.T) {
	h, is, _ := newIntegrationHarness(t, nil)
	stream := h.start(t)
	stream.push(t, larkEvent("ev-dm1", "om_dm1", "oc_dm", "p2p", "ou_me", "text", `{"text":"hi"}`, ""))
	h.sender.wait(t)
	conv, _ := h.store.convByKey("lark:oc_dm")
	if _, err := h.m.ReplyWith(context.Background(), conv.ID, ReplyInput{Text: "hello from galaxia", FromOwner: true, SenderName: "Owner"}); err != nil {
		t.Fatalf("reply: %v", err)
	}
	lines := is.logFor(conv.ID)
	last := lines[len(lines)-1]
	if last.Direction != "out" || last.SenderKind != "owner" || last.Text != "hello from galaxia" {
		t.Fatalf("reply not logged as the owner's: %+v", last)
	}
	if r := h.api.replies[len(h.api.replies)-1]; r.messageID != "om_dm1" {
		t.Fatalf("reply should go back to Lark through the connector: %+v", r)
	}
}

// A paused conversation is logged but never reaches the captain.
func TestIntegrationPausedConversationIsNotDelivered(t *testing.T) {
	h, is, _ := newIntegrationHarness(t, nil)
	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"first"}`, ""))
	h.sender.wait(t)
	conv, _ := h.store.convByKey("lark:oc_dm")
	is.setPaused(conv.ID, true)

	stream.push(t, larkEvent("ev-2", "om_2", "oc_dm", "p2p", "ou_me", "text", `{"text":"while paused"}`, ""))
	waitFor(t, "paused message logged", func() bool {
		for _, m := range is.logFor(conv.ID) {
			if m.Text == "while paused" {
				return true
			}
		}
		return false
	})
	time.Sleep(30 * time.Millisecond)
	if n := h.sender.count(); n != 1 {
		t.Fatalf("paused conversation delivered %d messages, want only the first", n)
	}
	r := h.api.lastReply(t)
	if !strings.Contains(r.content, "paused") {
		t.Fatalf("expected a paused notice in the chat, got %+v", r)
	}
}

// Conversations that ran in the captain's main thread (migration 031 detached them) get an
// integration thread at start, and its first turn is told where the earlier history is.
func TestIntegrationMigratesLegacyConversation(t *testing.T) {
	h, is, c := newIntegrationHarness(t, nil)
	is.setThread(protocol.Thread{ID: c.BotID, IsCaptain: true, Title: "Atlas", WorkspaceID: "ws-1", TargetID: "tgt-1", Code: "TH-74"})
	legacy, err := is.UpsertExternalConversation(context.Background(), protocol.ExternalConversation{
		ConnectorID: c.ID, ExternalKey: "lark:oc_dm",
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_dm", ChatType: "p2p", ReplyToMessageID: "om_old"},
	})
	if err != nil {
		t.Fatal(err)
	}
	is.mu.Lock()
	cur := is.convs[legacy.ID]
	cur.LegacyThreadID = c.BotID
	is.convs[legacy.ID] = cur
	is.mu.Unlock()

	stream := h.start(t)
	waitFor(t, "legacy conversation gets a thread", func() bool {
		conv, _ := is.GetExternalConversation(context.Background(), legacy.ID)
		return conv.ThreadID != "" && conv.ThreadID != c.BotID
	})
	conv, _ := is.GetExternalConversation(context.Background(), legacy.ID)

	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"back again"}`, ""))
	got := h.sender.wait(t)
	if got.threadID != conv.ThreadID {
		t.Fatalf("message went to %s, want the migrated thread %s", got.threadID, conv.ThreadID)
	}
	if !strings.Contains(got.message, "used to run in your main thread (TH-74)") {
		t.Fatalf("first turn should point at the earlier history: %q", got.message)
	}
	after, _ := h.store.convByKey("lark:oc_dm")
	if after.ID != legacy.ID {
		t.Fatalf("the migrated conversation must keep its id (%s), got %s", legacy.ID, after.ID)
	}
}

// /issue records the conversation it came from and logs the confirmation there.
func TestIntegrationIssueCommandRecordsOrigin(t *testing.T) {
	issues := &fakeIssues{}
	h, is, _ := newIntegrationHarness(t, func(d *Deps) { d.Issues = issues })
	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"/issue Fix login"}`, ""))
	waitFor(t, "issue created", func() bool {
		issues.mu.Lock()
		defer issues.mu.Unlock()
		return len(issues.calls) == 1
	})
	conv, ok := h.store.convByKey("lark:oc_dm")
	if !ok {
		t.Fatal("conversation not recorded for /issue")
	}
	waitFor(t, "issue confirmation logged", func() bool {
		for _, m := range is.logFor(conv.ID) {
			if m.SenderKind == "connector" && strings.Contains(m.Text, "Created TON-9") {
				return true
			}
		}
		return false
	})
	if h.sender.count() != 0 {
		t.Fatalf("/issue must not wake the captain")
	}
}

func TestLarkConversationKeyAndKind(t *testing.T) {
	cases := []struct {
		chatType, threadID, key, kind string
	}{
		{"p2p", "", "lark:oc_1", protocol.IntegrationKindDM},
		{"p2p", "omt_ignored", "lark:oc_1", protocol.IntegrationKindDM},
		{"group", "", "lark:oc_1", protocol.IntegrationKindGroup},
		{"group", "omt_9", "lark:oc_1:topic:omt_9", protocol.IntegrationKindTopic},
	}
	for _, c := range cases {
		key := LarkConversationKey("oc_1", c.chatType, c.threadID)
		if key != c.key {
			t.Fatalf("key(%s,%s) = %s, want %s", c.chatType, c.threadID, key, c.key)
		}
		if kind := LarkConversationKind(protocol.ExternalConversationMeta{ChatType: c.chatType}, key); kind != c.kind {
			t.Fatalf("kind(%s) = %s, want %s", key, kind, c.kind)
		}
	}
}

func TestCleanLarkDisplayNameRejectsRawIDs(t *testing.T) {
	if !LooksLikeLarkRawID("ou_54f46a45bb8d2fecc7af1c5a0f7c1000") {
		t.Fatal("expected ou_ open_id to be recognized as raw Lark ID")
	}
	if !LooksLikeLarkRawID("oc_abcdef12345678") {
		t.Fatal("expected oc_ chat_id to be recognized as raw Lark ID")
	}
	if LooksLikeLarkRawID("Alice Chen") {
		t.Fatal("expected real name not to be flagged as raw Lark ID")
	}
	if got := CleanLarkDisplayName("ou_54f46a45bb8d2fecc7af1c5a0f7c1000"); got != "" {
		t.Fatalf("expected raw open_id to clean to empty, got %q", got)
	}
	if got := CleanLarkDisplayName("Alice Chen (ou_54f46a45bb8d2fecc7af1c5a0f7c1000)"); got != "Alice Chen" {
		t.Fatalf("expected trailing open_id stripped, got %q", got)
	}
	if got := CleanLarkDisplayName("Engineering Ops"); got != "Engineering Ops" {
		t.Fatalf("expected normal name preserved, got %q", got)
	}
}

type fakeProfilerLark struct {
	*fakeLarkAPI
	users map[string]LarkProfile
	chats map[string]LarkProfile
}

func (f *fakeProfilerLark) UserProfile(_ context.Context, openID string) (LarkProfile, error) {
	if p, ok := f.users[openID]; ok {
		return p, nil
	}
	return LarkProfile{}, fmt.Errorf("no contact scope")
}

func (f *fakeProfilerLark) ChatProfile(_ context.Context, chatID string) (LarkProfile, error) {
	if p, ok := f.chats[chatID]; ok {
		return p, nil
	}
	return LarkProfile{}, fmt.Errorf("chat not found")
}

func TestLarkProfileResolutionStoresNameAndAvatar(t *testing.T) {
	profAPI := &fakeProfilerLark{
		fakeLarkAPI: &fakeLarkAPI{bot: LarkBot{OpenID: "ou_bot", Name: "Ton Bot"}},
		users: map[string]LarkProfile{
			"ou_me": {Name: "Lin Wei", AvatarURL: "https://cdn.example/lin.png"},
		},
		chats: map[string]LarkProfile{
			"oc_eng": {Name: "Core Infra", AvatarURL: "https://cdn.example/eng.png"},
		},
	}
	h, _, _ := newIntegrationHarness(t, func(d *Deps) {
		d.NewLarkAPI = func(protocol.LarkConnectorConfig) LarkAPI { return profAPI }
	})
	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm_lin", "p2p", "ou_me", "text", `{"text":"hello"}`, ""))
	h.sender.wait(t)
	dm, ok := h.store.convByKey("lark:oc_dm_lin")
	if !ok || dm.DisplayName != "Lin Wei" || dm.AvatarURL != "https://cdn.example/lin.png" {
		t.Fatalf("DM profile not stored: %+v", dm)
	}

	stream.push(t, larkEvent("ev-2", "om_2", "oc_eng", "group", "ou_ann", "text", `{"text":"@_user_1 status?"}`, botMentionJSON))
	h.sender.wait(t)
	grp, ok := h.store.convByKey("lark:oc_eng")
	if !ok || grp.DisplayName != "Core Infra" || grp.AvatarURL != "https://cdn.example/eng.png" {
		t.Fatalf("group profile not stored: %+v", grp)
	}
}
