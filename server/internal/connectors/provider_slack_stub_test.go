package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Stub "slack" ChatProvider (tests only, TON-229).
// Proves that Manager drives a completely non-Lark chat platform end-to-end through the
// ChatProvider interface: inbound message, mention detection, media in/out, identity mapping,
// typing indicator, commands, integration threads, and outbound replies.

const testConnectorKindSlack protocol.ConnectorKind = "slack"

var slackMentionRe = regexp.MustCompile(`<@(U[A-Z0-9_]+)(?:\|([^>]+))?>`)

type slackRawEvent struct {
	TS       string
	ThreadTS string
	Channel  string
	ChanType string // "im" | "channel"
	User     string
	IsBot    bool
	Text     string
	Media    []ChatMediaRef
}

type slackSentMessage struct {
	Channel  string
	ThreadTS string
	Text     string
	Files    []ReplyFile
	IsDM     bool
	IsNotice bool
}

type slackStubProvider struct {
	mu          sync.Mutex
	bot         ChatBotIdentity
	botErr      error
	users       map[string]ChatProfile
	channels    map[string]ChatProfile
	groups      []ChatGroup
	media       map[string]ChatMedia
	sent        []slackSentMessage
	typing      map[string]string // reactionID -> messageTS
	nextID      int
	allowGroups bool
	streamCh    chan func(context.Context, slackRawEvent) error
}

var (
	_ ChatProvider          = (*slackStubProvider)(nil)
	_ ChatProfileResolver   = (*slackStubProvider)(nil)
	_ ChatAccessChecker     = (*slackStubProvider)(nil)
	_ ChatTypingProvider    = (*slackStubProvider)(nil)
	_ ChatIDsFormatter      = (*slackStubProvider)(nil)
	_ ChatBindPathProvider  = (*slackStubProvider)(nil)
	_ ChatMediaKindInferrer = (*slackStubProvider)(nil)
	_ ChatGroupLister       = (*slackStubProvider)(nil)
)

func newSlackStubProvider() *slackStubProvider {
	return &slackStubProvider{
		bot:         ChatBotIdentity{ExternalID: "U_BOT", Name: "Ton Slack Bot"},
		users:       map[string]ChatProfile{},
		channels:    map[string]ChatProfile{},
		media:       map[string]ChatMedia{},
		typing:      map[string]string{},
		allowGroups: true,
		streamCh:    make(chan func(context.Context, slackRawEvent) error, 4),
	}
}

func (p *slackStubProvider) Kind() protocol.ConnectorKind    { return testConnectorKindSlack }
func (p *slackStubProvider) Label(protocol.Connector) string { return "Slack" }
func (p *slackStubProvider) BindPath() string                { return "/slack/bind" }

func (p *slackStubProvider) Capabilities() ChatProviderCapabilities {
	return ChatProviderCapabilities{
		SupportsMediaIn:            true,
		SupportsMediaOut:           true,
		SupportsTyping:             true,
		SupportsAccountBind:        true,
		SupportsDirectMessage:      true,
		SupportsIntegrationThreads: true,
		MaxImageBytes:              LarkMaxImageBytes,
	}
}

func (p *slackStubProvider) ValidateConfig(c protocol.Connector) error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("slack connector name is required")
	}
	return nil
}

func (p *slackStubProvider) BotIdentity(context.Context, protocol.Connector) (ChatBotIdentity, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bot, p.botErr
}

func (p *slackStubProvider) normalize(ev slackRawEvent, bot ChatBotIdentity) ChatMessage {
	kind := ChatKindGroup
	switch {
	case ev.ChanType == "im":
		kind = ChatKindDM
	case ev.ThreadTS != "" && ev.ThreadTS != ev.TS:
		kind = ChatKindTopic
	}
	var mentions []ChatMention
	mentionsBot := false
	cleaned := slackMentionRe.ReplaceAllStringFunc(ev.Text, func(match string) string {
		sub := slackMentionRe.FindStringSubmatch(match)
		uid := sub[1]
		label := sub[2]
		isBot := bot.ExternalID != "" && uid == bot.ExternalID
		mentions = append(mentions, ChatMention{
			Key:        match,
			ExternalID: uid,
			Name:       label,
			IsBot:      isBot,
		})
		if isBot {
			mentionsBot = true
			return ""
		}
		if label != "" {
			return "@" + label
		}
		return "@" + uid
	})
	return ChatMessage{
		Provider:    testConnectorKindSlack,
		MessageID:   ev.TS,
		RootID:      ev.ThreadTS,
		ThreadID:    ev.ThreadTS,
		ChatID:      ev.Channel,
		ChatKind:    kind,
		ChatType:    ev.ChanType,
		SenderID:    ev.User,
		SenderIDs:   []string{ev.User},
		SenderIsBot: ev.IsBot,
		Text:        strings.TrimSpace(collapseSpaces(cleaned)),
		MsgType:     "message",
		Mentions:    mentions,
		MentionsBot: mentionsBot,
		Media:       ev.Media,
	}
}

func (p *slackStubProvider) Run(ctx context.Context, _ protocol.Connector, bot ChatBotIdentity, onMessage func(context.Context, ChatMessage) error, hooks ChatStreamHooks) error {
	if hooks.OnReady != nil {
		hooks.OnReady()
	}
	p.streamCh <- func(evCtx context.Context, ev slackRawEvent) error {
		return onMessage(evCtx, p.normalize(ev, bot))
	}
	<-ctx.Done()
	return nil
}

func (p *slackStubProvider) MentionDetected(msg ChatMessage, bot ChatBotIdentity) bool {
	if msg.MentionsBot {
		return true
	}
	for _, m := range msg.Mentions {
		if m.IsBot || (bot.ExternalID != "" && m.ExternalID == bot.ExternalID) {
			return true
		}
	}
	return false
}

func (p *slackStubProvider) ConversationKey(msg ChatMessage) string {
	key := "slack:" + msg.ChatID
	if msg.ChatKind == ChatKindTopic && msg.ThreadID != "" {
		key += ":thread:" + msg.ThreadID
	}
	return key
}

func (p *slackStubProvider) ExternalMessageID(messageID string) string { return "slack:" + messageID }

func (p *slackStubProvider) ConversationKind(conv protocol.ExternalConversation) string {
	switch {
	case conv.Meta.ChatType == "im":
		return protocol.IntegrationKindDM
	case strings.Contains(conv.ExternalKey, ":thread:"):
		return protocol.IntegrationKindTopic
	default:
		return protocol.IntegrationKindGroup
	}
}

func (p *slackStubProvider) InferMediaKind(mediaKey string) ChatMediaKind {
	if strings.HasPrefix(mediaKey, "F_IMG_") {
		return ChatMediaImage
	}
	return ChatMediaFile
}

func (p *slackStubProvider) DownloadMedia(_ context.Context, _ protocol.Connector, _, mediaKey string, _ ChatMediaKind) (ChatMedia, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m, ok := p.media[mediaKey]
	if !ok {
		return ChatMedia{}, fmt.Errorf("slack file %s not found", mediaKey)
	}
	return m, nil
}

func (p *slackStubProvider) PlanReply(_ context.Context, _ protocol.Connector, req ChatReplyRequest) ([]string, error) {
	b, err := json.Marshal(slackSentMessage{
		Channel:  req.Target.ChatID,
		ThreadTS: firstNonEmpty(req.Target.ThreadID, req.Target.RootMessageID, req.Target.ReplyToMessageID),
		Text:     req.Text,
		Files:    req.Files,
	})
	return []string{string(b)}, err
}

func (p *slackStubProvider) PostMessage(_ context.Context, _ protocol.Connector, request, _ string) (string, error) {
	var msg slackSentMessage
	if err := json.Unmarshal([]byte(request), &msg); err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextID++
	p.sent = append(p.sent, msg)
	return fmt.Sprintf("1700000000.%06d", p.nextID), nil
}

func (p *slackStubProvider) SendNotice(_ context.Context, _ protocol.Connector, msg ChatMessage, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, slackSentMessage{
		Channel:  msg.ChatID,
		ThreadTS: firstNonEmpty(msg.ThreadID, msg.MessageID),
		Text:     text,
		IsNotice: true,
	})
	return nil
}

func (p *slackStubProvider) SendDirectMessage(_ context.Context, _ protocol.Connector, externalUserID, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, slackSentMessage{
		Channel: externalUserID,
		Text:    text,
		IsDM:    true,
	})
	return nil
}

func (p *slackStubProvider) Test(_ context.Context, c protocol.Connector, runnerStatus string) protocol.ConnectorTestResult {
	p.mu.Lock()
	bot, err := p.bot, p.botErr
	p.mu.Unlock()
	if err != nil {
		return protocol.ConnectorTestResult{Message: "Slack auth failed: " + err.Error()}
	}
	return protocol.ConnectorTestResult{
		OK:             true,
		BotName:        bot.Name,
		LongConnection: runnerStatus == protocol.ConnectorStatusRunning,
		Message:        fmt.Sprintf("Connected to Slack as %q.", bot.Name),
	}
}

func (p *slackStubProvider) ResolveUserProfile(_ context.Context, _ protocol.Connector, userID string) (ChatProfile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.users[userID], nil
}

func (p *slackStubProvider) ResolveChatProfile(_ context.Context, _ protocol.Connector, chatID string) (ChatProfile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.channels[chatID], nil
}

func (p *slackStubProvider) CleanDisplayName(name string) string { return strings.TrimSpace(name) }

func (p *slackStubProvider) AllowGroupChats(context.Context, protocol.Connector) (bool, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.allowGroups {
		return false, "Slack channels are disabled for this bot."
	}
	return true, ""
}

func (p *slackStubProvider) CheckAccess(context.Context, protocol.Connector, string, ChatMessage) (bool, string) {
	return true, ""
}

func (p *slackStubProvider) StartTyping(_ context.Context, _ protocol.Connector, msg ChatMessage) (ChatTypingHandle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextID++
	rid := fmt.Sprintf("eyes_%d", p.nextID)
	p.typing[rid] = msg.MessageID
	return ChatTypingHandle{MessageID: msg.MessageID, ReactionID: rid}, nil
}

func (p *slackStubProvider) ClearTyping(_ context.Context, _ protocol.Connector, handle ChatTypingHandle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.typing, handle.ReactionID)
	return nil
}

func (p *slackStubProvider) FormatIDsBlock(msg ChatMessage) string {
	return fmt.Sprintf("[slack ids: channel=%s ts=%s user=%s]", msg.ChatID, msg.MessageID, msg.SenderID)
}

func (p *slackStubProvider) ListGroups(context.Context, protocol.Connector) ([]ChatGroup, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]ChatGroup(nil), p.groups...), nil
}

func (p *slackStubProvider) sentCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sent)
}

func (p *slackStubProvider) lastSent() slackSentMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.sent) == 0 {
		return slackSentMessage{}
	}
	return p.sent[len(p.sent)-1]
}

func (p *slackStubProvider) liveTyping() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.typing)
}

type slackHarness struct {
	m      *Manager
	store  *integrationStore
	sender *fakeSender
	bc     *fakeBroadcaster
	ids    *unlinkingIdentities
	issues *fakeIssues
	slack  *slackStubProvider
	conn   protocol.Connector
}

func newSlackHarness(t *testing.T, bot protocol.Thread) *slackHarness {
	t.Helper()
	ms := newMemStore()
	ts := &threadStore{memStore: ms, threads: map[string]protocol.Thread{}}
	is := &integrationStore{threadStore: ts}
	sender := newFakeSender()
	bc := &fakeBroadcaster{}
	ids := &unlinkingIdentities{memIdentities: newMemIdentities()}
	issues := &fakeIssues{}
	slack := newSlackStubProvider()

	c := protocol.Connector{
		ID:          "conn-slack",
		WorkspaceID: "ws-1",
		Kind:        testConnectorKindSlack,
		Name:        "Slack",
		BotID:       "bot-slack",
		Enabled:     true,
	}
	ms.connectors[c.ID] = c
	bot.ID = c.BotID
	if bot.WorkspaceID == "" {
		bot.WorkspaceID = "ws-1"
	}
	is.setThread(bot)

	m := NewManager(Deps{
		Store:          is,
		Sender:         sender,
		Broadcaster:    bc,
		Identities:     ids,
		Issues:         issues,
		PublicURL:      "https://ton.example",
		Logger:         log.New(io.Discard, "", 0),
		Providers:      []ChatProvider{slack},
		RestartBackoff: 20 * time.Millisecond,
		SendRetryDelay: 5 * time.Millisecond,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		m.Close(ctx)
	})
	return &slackHarness{m: m, store: is, sender: sender, bc: bc, ids: ids, issues: issues, slack: slack, conn: c}
}

func (h *slackHarness) start(t *testing.T) func(context.Context, slackRawEvent) error {
	t.Helper()
	h.m.Start(context.Background())
	select {
	case push := <-h.slack.streamCh:
		return push
	case <-time.After(3 * time.Second):
		t.Fatal("slack stub stream never started")
		return nil
	}
}

func TestChatProviderStubSlackEndToEnd(t *testing.T) {
	h := newSlackHarness(t, protocol.Thread{
		IsCaptain: true, Title: "Atlas", TargetID: "tgt-1", BotHome: "/home/atlas", ModelKey: "claude-opus",
	})
	h.ids.links["conn-slack|U_ADA"] = "user-ada"
	h.ids.members["ws-1|user-ada"] = true
	h.slack.users["U_ADA"] = ChatProfile{Name: "Ada Lovelace", AvatarURL: "https://slack.example/ada.png"}
	h.slack.channels["C_ENG"] = ChatProfile{Name: "#engineering"}
	h.slack.groups = []ChatGroup{{ChatID: "C_ENG", Name: "#engineering"}}

	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	h.slack.media["F_IMG_1"] = ChatMedia{Data: png, FileName: "diagram.png", MimeType: "image/png"}
	h.slack.media["F_DOC_1"] = ChatMedia{Data: []byte("pdf-bytes"), FileName: "design.pdf", MimeType: "application/pdf"}

	push := h.start(t)
	ctx := context.Background()

	// 1. Mention detection + loop guard in channels.
	_ = push(ctx, slackRawEvent{TS: "1.1", Channel: "C_ENG", ChanType: "channel", User: "U_ADA", Text: "no mention here"})
	_ = push(ctx, slackRawEvent{TS: "1.2", Channel: "C_ENG", ChanType: "channel", User: "U_OTHER_BOT", IsBot: true, Text: "<@U_BOT> loop"})
	time.Sleep(40 * time.Millisecond)
	if h.sender.count() != 0 {
		t.Fatalf("unmentioned or bot messages reached the captain (%d)", h.sender.count())
	}

	// 2. Mentioned channel message with image + file media in.
	_ = push(ctx, slackRawEvent{
		TS: "1.3", Channel: "C_ENG", ChanType: "channel", User: "U_ADA",
		Text: "<@U_BOT> review <@U_BOB|bob> diagram",
		Media: []ChatMediaRef{
			{Kind: ChatMediaImage, Key: "F_IMG_1", Name: "diagram.png"},
			{Kind: ChatMediaFile, Key: "F_DOC_1", Name: "design.pdf"},
		},
	})
	got := h.sender.wait(t)
	if got.userID != "user-ada" {
		t.Fatalf("expected user-ada, got %q", got.userID)
	}
	if !strings.Contains(got.message, "[via slack · conversation ") || !strings.Contains(got.message, "[slack ids: channel=C_ENG ts=1.3 user=U_ADA]") {
		t.Fatalf("unexpected inbound message: %q", got.message)
	}
	if strings.Contains(got.message, "<@U_BOT>") || !strings.Contains(got.message, "review @bob diagram") {
		t.Fatalf("mention normalization failed: %q", got.message)
	}
	if len(got.attachments) != 1 || got.attachments[0].Kind != "image" || !strings.HasPrefix(got.attachments[0].DataURL, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png)[:8]) {
		t.Fatalf("inbound image attachment: %+v", got.attachments)
	}
	if !strings.Contains(got.message, `[file "design.pdf" key=F_DOC_1`) {
		t.Fatalf("inbound file ref missing: %q", got.message)
	}
	if h.slack.liveTyping() != 1 {
		t.Fatalf("expected live typing reaction, got %d", h.slack.liveTyping())
	}

	// Integration thread created with Slack title & channel profile.
	th, err := h.store.GetThread(ctx, got.threadID)
	if err != nil || th.IntegrationBotID != h.conn.BotID || th.Title != "Slack · #engineering" {
		t.Fatalf("integration thread: %+v (%v)", th, err)
	}

	// 3. On-demand file download through provider-agnostic ConversationFile.
	conv, ok := h.store.convByKey("slack:C_ENG")
	if !ok {
		t.Fatal("conversation slack:C_ENG missing")
	}
	doc, err := h.m.ConversationFile(ctx, conv.ID, "F_DOC_1", "1.3")
	if err != nil || string(doc.Data) != "pdf-bytes" || doc.FileName != "design.pdf" {
		t.Fatalf("ConversationFile: %+v %v", doc, err)
	}

	// 4. Outbound reply with media out + clears typing + marks sent message id for dedupe.
	res, err := h.m.ReplyWith(ctx, conv.ID, ReplyInput{
		Text:  "Looks great!",
		Files: []ReplyFile{{Name: "out.png", Data: png}},
	})
	if err != nil || !res.OK || res.ExternalMessageID == "" {
		t.Fatalf("ReplyWith: %+v %v", res, err)
	}
	if h.slack.liveTyping() != 0 {
		t.Fatalf("typing indicator not cleared after reply (%d)", h.slack.liveTyping())
	}
	last := h.slack.lastSent()
	if last.Channel != "C_ENG" || last.Text != "Looks great!" || len(last.Files) != 1 || last.Files[0].Name != "out.png" {
		t.Fatalf("outbound slack reply: %+v", last)
	}

	// 5. Test() and ListGroups() work through the provider interface.
	tr, err := h.m.Test(ctx, h.conn.ID)
	if err != nil || !tr.OK || !tr.LongConnection || tr.BotName != "Ton Slack Bot" {
		t.Fatalf("Test: %+v %v", tr, err)
	}
	groups, err := h.m.ListGroups(ctx, h.conn.ID)
	if err != nil || len(groups) != 1 || groups[0].ChatID != "C_ENG" {
		t.Fatalf("ListGroups: %+v %v", groups, err)
	}

	// 6. A turn that did not start is told generically through ChatProvider.
	before := h.slack.sentCount()
	h.m.turnNotStarted(th, protocol.TurnRecord{
		ID: "turn-fail", ThreadID: th.ID, UserID: "user-ada",
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "slack", Author: "Ada Lovelace", ConversationID: conv.ID},
	}, "model_error", errors.New("secret error"))
	waitFor(t, "slack launch failure notice", func() bool { return h.slack.sentCount() == before+1 })
	if msg := h.slack.lastSent(); msg.Text != chatTurnFailedText || strings.Contains(msg.Text, "secret") {
		t.Fatalf("launch failure message: %+v", msg)
	}
}

func TestChatProviderStubSlackIdentityMappingAndCommands(t *testing.T) {
	h := newSlackHarness(t, protocol.Thread{IsCaptain: true, Title: "Atlas"})
	h.ids.members["ws-1|user-bob"] = true
	push := h.start(t)
	ctx := context.Background()

	// Unlinked user in channel -> private DM bind link + generic channel notice.
	_ = push(ctx, slackRawEvent{TS: "2.1", Channel: "C_TEAM", ChanType: "channel", User: "U_BOB", Text: "<@U_BOT> deploy?"})
	waitFor(t, "slack bind DM + channel notice", func() bool { return h.slack.sentCount() == 2 })
	h.slack.mu.Lock()
	sent := append([]slackSentMessage(nil), h.slack.sent...)
	h.slack.mu.Unlock()
	if !sent[0].IsDM || sent[0].Channel != "U_BOB" || !strings.Contains(sent[0].Text, "https://ton.example/slack/bind?token=") {
		t.Fatalf("expected private DM bind link, got %+v", sent[0])
	}
	if !sent[1].IsNotice || strings.Contains(sent[1].Text, "token=") {
		t.Fatalf("expected generic channel notice, got %+v", sent[1])
	}
	if h.sender.count() != 0 {
		t.Fatal("unlinked Slack user reached the bot")
	}

	// Simulate user completing binding -> DeliverLinkedChat delivers held message.
	h.ids.mu.Lock()
	h.ids.links["conn-slack|U_BOB"] = "user-bob"
	h.ids.mu.Unlock()
	held := ChatMessage{
		Provider: testConnectorKindSlack, MessageID: "2.1", ChatID: "C_TEAM",
		ChatKind: ChatKindGroup, ChatType: "channel", SenderID: "U_BOB",
		Text: "deploy?", MentionsBot: true,
	}
	if err := h.m.DeliverLinkedChat(ctx, h.conn.ID, held, "user-bob"); err != nil {
		t.Fatalf("DeliverLinkedChat: %v", err)
	}
	got := h.sender.wait(t)
	if got.userID != "user-bob" || !strings.Contains(got.message, "deploy?") {
		t.Fatalf("delivered held message: %+v", got)
	}

	// /issue command handled by chatRunner without waking the bot.
	_ = push(ctx, slackRawEvent{TS: "2.2", Channel: "D_BOB", ChanType: "im", User: "U_BOB", Text: "/issue Fix webhook retry"})
	waitFor(t, "issue created", func() bool {
		h.issues.mu.Lock()
		defer h.issues.mu.Unlock()
		return len(h.issues.calls) == 1
	})
	h.issues.mu.Lock()
	call := h.issues.calls[0]
	h.issues.mu.Unlock()
	if call != "user-bob|Fix webhook retry|" {
		t.Fatalf("issue call: %v", call)
	}

	// /unlink removes link and broadcasts event with Cloud = "Slack".
	_ = push(ctx, slackRawEvent{TS: "2.3", Channel: "D_BOB", ChanType: "im", User: "U_BOB", Text: "/unlink"})
	waitFor(t, "slack unlink event", func() bool { return h.bc.count(protocol.ConnectorAccountUnlinkedEvent) == 1 })
	if uid, _ := h.ids.LinkedUser(ctx, h.conn.ID, "U_BOB"); uid != "" {
		t.Fatalf("U_BOB still linked to %q", uid)
	}
	h.bc.mu.Lock()
	var ev protocol.WorkspaceEvent
	for _, e := range h.bc.events {
		if e.Type == protocol.ConnectorAccountUnlinkedEvent {
			ev = e
		}
	}
	h.bc.mu.Unlock()
	if ev.Linked == nil || ev.Linked.Cloud != "Slack" || ev.OnlyUserID != "user-bob" {
		t.Fatalf("unlink event: %+v %+v", ev, ev.Linked)
	}
}

func TestChatProviderStubSlackCaptainOnlyEnforced(t *testing.T) {
	// Non-captain thread must never start a Slack provider runner.
	h := newSlackHarness(t, protocol.Thread{IsCaptain: false, CaptainID: "cap-1", CrewOfCaptain: true})
	h.m.Start(context.Background())
	select {
	case <-h.slack.streamCh:
		t.Fatal("slack provider started on a non-captain thread")
	case <-time.After(120 * time.Millisecond):
	}
	st, lastErr := h.store.status(h.conn.ID)
	if st != protocol.ConnectorStatusError || !strings.Contains(lastErr, "only captains") {
		t.Fatalf("status = %q %q, want captain-only error", st, lastErr)
	}
}
