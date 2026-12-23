package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// larkProvider is the built-in ChatProvider for Feishu / Lark.
type larkProvider struct {
	m *Manager
}

var (
	_ ChatProvider             = (*larkProvider)(nil)
	_ ChatProfileResolver      = (*larkProvider)(nil)
	_ ChatAccessChecker        = (*larkProvider)(nil)
	_ ChatGroupContextProvider = (*larkProvider)(nil)
	_ ChatTypingProvider       = (*larkProvider)(nil)
	_ ChatIDsFormatter         = (*larkProvider)(nil)
	_ ChatBindPathProvider     = (*larkProvider)(nil)
	_ ChatInstallerResolver    = (*larkProvider)(nil)
	_ ChatMediaKindInferrer    = (*larkProvider)(nil)
	_ ChatGroupLister          = (*larkProvider)(nil)
	_ ChatBoundGroupProvider   = (*larkProvider)(nil)
)

func (p *larkProvider) Kind() protocol.ConnectorKind { return protocol.ConnectorKindLark }

func (p *larkProvider) Label(c protocol.Connector) string {
	domain := ""
	if c.Lark != nil {
		domain = c.Lark.Domain
	}
	return larkCloud(domain)
}

func (p *larkProvider) Capabilities() ChatProviderCapabilities {
	return ChatProviderCapabilities{
		SupportsMediaIn:            true,
		SupportsMediaOut:           true,
		SupportsTyping:             true,
		SupportsGroupContext:       true,
		SupportsAccountBind:        true,
		SupportsDirectMessage:      true,
		SupportsIntegrationThreads: true,
		MaxImageBytes:              LarkMaxImageBytes,
	}
}

func (p *larkProvider) ValidateConfig(c protocol.Connector) error {
	if c.Lark == nil {
		return errors.New("lark config is missing")
	}
	if strings.TrimSpace(c.Lark.AppID) == "" || strings.TrimSpace(c.Lark.AppSecret) == "" {
		return errors.New("lark app id and app secret are required")
	}
	return nil
}

func (p *larkProvider) BotIdentity(ctx context.Context, c protocol.Connector) (ChatBotIdentity, error) {
	bot, err := p.m.larkAPI(c).BotInfo(ctx)
	if err != nil {
		return ChatBotIdentity{}, err
	}
	return ChatBotIdentity{ExternalID: bot.OpenID, Name: bot.Name}, nil
}

func (p *larkProvider) Run(ctx context.Context, c protocol.Connector, bot ChatBotIdentity, onMessage func(context.Context, ChatMessage) error, hooks ChatStreamHooks) error {
	if c.Lark == nil {
		return errors.New("lark config is missing")
	}
	stream := p.m.deps.NewLarkStream(*c.Lark, func(evCtx context.Context, ev *larkim.P2MessageReceiveV1) error {
		lmsg, ok := NormalizeLarkMessage(ev, bot.ExternalID)
		if !ok {
			return nil
		}
		return onMessage(evCtx, larkMessageToChat(lmsg, ev))
	}, LarkStreamHooks{
		OnReady:        hooks.OnReady,
		OnReconnecting: hooks.OnReconnecting,
		OnError:        hooks.OnError,
		OnMembershipChanged: func() {
			if p.m.deps.Broadcaster != nil {
				p.m.deps.Broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
					WorkspaceID: c.WorkspaceID,
					Type:        protocol.ConnectorsUpdatedEvent,
				})
			}
		},
	})
	return stream.Start(ctx)
}

func (p *larkProvider) MentionDetected(msg ChatMessage, bot ChatBotIdentity) bool {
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

func (p *larkProvider) ConversationKey(msg ChatMessage) string {
	return LarkConversationKey(msg.ChatID, msg.ChatType, msg.ThreadID)
}

func (p *larkProvider) ExternalMessageID(messageID string) string {
	return "lark:" + messageID
}

func (p *larkProvider) ConversationKind(conv protocol.ExternalConversation) string {
	return LarkConversationKind(conv.Meta, conv.ExternalKey)
}

func (p *larkProvider) InferMediaKind(mediaKey string) ChatMediaKind {
	if strings.HasPrefix(mediaKey, "img_") {
		return ChatMediaImage
	}
	return ChatMediaFile
}

func (p *larkProvider) DownloadMedia(ctx context.Context, c protocol.Connector, messageID, mediaKey string, kind ChatMediaKind) (ChatMedia, error) {
	larkKind := "file"
	if kind == ChatMediaImage {
		larkKind = "image"
	}
	return p.m.larkAPI(c).Resource(ctx, messageID, mediaKey, larkKind)
}

// larkRequest is a message as Lark is asked to post it.
type larkRequest struct {
	ReplyTo  string `json:"replyTo,omitempty"` // a message, else ChatID
	ChatID   string `json:"chatId,omitempty"`
	InThread bool   `json:"inThread,omitempty"`
	Type     string `json:"type"`
	Content  string `json:"content"`
}

func (p *larkProvider) PlanReply(ctx context.Context, c protocol.Connector, req ChatReplyRequest) ([]string, error) {
	to := larkRequest{
		ReplyTo:  firstNonEmpty(req.Target.ReplyToMessageID, req.Target.RootMessageID),
		ChatID:   strings.TrimSpace(req.Target.ChatID),
		InThread: req.Target.ChatType != "p2p" && req.Target.RootMessageID != "" && req.Target.RootMessageID != req.Target.ReplyToMessageID,
	}
	if to.ReplyTo == "" && to.ChatID == "" {
		return nil, errors.New("conversation has no Lark message or chat to reply to")
	}
	api := p.m.larkAPI(c)

	// Upload media first: images go inline, everything else (or an image Lark refuses) as files.
	var imageKeys, fileKeys []string
	for _, f := range req.Files {
		if isReplyImage(f) {
			if key, err := api.UploadImage(ctx, f.Data); err == nil {
				imageKeys = append(imageKeys, key)
				continue
			} else {
				p.m.log.Printf("connector %s: upload an image of %d bytes: %s (sending as a file)", c.ID, len(f.Data), errkind.Of(err))
			}
		}
		if len(f.Data) > LarkMaxFileBytes {
			return nil, fmt.Errorf("%s is larger than the 30 MB Lark file limit", f.Name)
		}
		key, err := api.UploadFile(ctx, firstNonEmpty(f.Name, "file"), f.Data)
		if err != nil {
			return nil, fmt.Errorf("upload %s: %w", f.Name, err)
		}
		fileKeys = append(fileKeys, key)
	}
	payloads := LarkReplyPayloads(req.Text, imageKeys...)
	for _, k := range fileKeys {
		b, _ := json.Marshal(map[string]string{"file_key": k})
		payloads = append(payloads, LarkPayload{"file", string(b)})
	}
	out := make([]string, len(payloads))
	for i, pl := range payloads {
		to.Type, to.Content = pl.MsgType, pl.Content
		b, err := json.Marshal(to)
		if err != nil {
			return nil, err
		}
		out[i] = string(b)
	}
	return out, nil
}

func (p *larkProvider) PostMessage(ctx context.Context, c protocol.Connector, request, key string) (string, error) {
	var r larkRequest
	if err := json.Unmarshal([]byte(request), &r); err != nil {
		return "", fmt.Errorf("read a stored message: %w", err)
	}
	if r.ReplyTo != "" {
		return p.m.larkAPI(c).Reply(ctx, r.ReplyTo, r.Type, r.Content, r.InThread, key)
	}
	return p.m.larkAPI(c).Send(ctx, "chat_id", r.ChatID, r.Type, r.Content, key)
}

func (p *larkProvider) SendNotice(ctx context.Context, c protocol.Connector, msg ChatMessage, text string) error {
	body, _ := json.Marshal(map[string]string{"text": text})
	inThread := msg.ChatType != "p2p" && (msg.ThreadID != "" || msg.RootID != "")
	_, err := p.m.larkAPI(c).Reply(ctx, msg.MessageID, "text", string(body), inThread, "")
	return err
}

func (p *larkProvider) SendDirectMessage(ctx context.Context, c protocol.Connector, externalUserID, text string) error {
	body, _ := json.Marshal(map[string]string{"text": text})
	_, err := p.m.larkAPI(c).Send(ctx, "open_id", externalUserID, "text", string(body), "")
	return err
}

func (p *larkProvider) Test(ctx context.Context, c protocol.Connector, runnerStatus string) protocol.ConnectorTestResult {
	if c.Lark == nil || strings.TrimSpace(c.Lark.AppID) == "" || strings.TrimSpace(c.Lark.AppSecret) == "" {
		return protocol.ConnectorTestResult{Message: "App ID and App Secret are required."}
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	bot, err := p.m.larkAPI(c).BotInfo(callCtx)
	if err != nil {
		return protocol.ConnectorTestResult{Message: "Lark rejected the credentials: " + err.Error()}
	}
	name := firstNonEmpty(bot.Name, "unnamed")
	msg := fmt.Sprintf("Connected as bot %q (%s).", name, bot.OpenID)
	res := protocol.ConnectorTestResult{OK: true, BotName: bot.Name}
	switch runnerStatus {
	case protocol.ConnectorStatusRunning:
		res.LongConnection = true
		msg = fmt.Sprintf("Connected as bot %q · long connection ready.", name)
	case protocol.ConnectorStatusStarting:
		msg += " The long connection is still opening."
	case protocol.ConnectorStatusError:
		msg += " Credentials work, but the long connection is failing: subscribe im.message.receive_v1 in long-connection mode and publish a version."
	default:
		if !c.Enabled {
			msg += " The connector is disabled, so no long connection is open."
		}
	}
	if c.FirstMessageAt == "" && res.LongConnection {
		msg += " Waiting for the first message: send the bot a message in " + larkCloud(c.Lark.Domain) + "."
	}
	res.Message = msg
	return res
}

// --- Optional capability interfaces on larkProvider ---

func (p *larkProvider) CleanDisplayName(name string) string { return CleanLarkDisplayName(name) }

func (p *larkProvider) ResolveUserProfile(ctx context.Context, c protocol.Connector, openID string) (ChatProfile, error) {
	if openID == "" {
		return ChatProfile{}, nil
	}
	api := p.m.larkAPI(c)
	if api == nil {
		return ChatProfile{}, nil
	}
	if prof, ok := api.(LarkProfiler); ok {
		v, err := prof.UserProfile(ctx, openID)
		p.m.noteProfileScope(c.ID, err, v.Name != "")
		return v, err
	}
	if namer, ok := api.(LarkNamer); ok {
		name, err := namer.UserName(ctx, openID)
		return ChatProfile{Name: name}, err
	}
	return ChatProfile{}, nil
}

func (p *larkProvider) ResolveChatProfile(ctx context.Context, c protocol.Connector, chatID string) (ChatProfile, error) {
	if chatID == "" {
		return ChatProfile{}, nil
	}
	api := p.m.larkAPI(c)
	if api == nil {
		return ChatProfile{}, nil
	}
	if prof, ok := api.(LarkProfiler); ok {
		v, err := prof.ChatProfile(ctx, chatID)
		p.m.noteProfileScope(c.ID, err, v.Name != "")
		return v, err
	}
	if namer, ok := api.(LarkNamer); ok {
		name, err := namer.ChatName(ctx, chatID)
		return ChatProfile{Name: name}, err
	}
	return ChatProfile{}, nil
}

func (p *larkProvider) BoundGroup(ctx context.Context, c protocol.Connector) (string, string) {
	if fresh, err := p.m.deps.Store.GetConnector(ctx, c.ID); err == nil && fresh.Lark != nil {
		return strings.TrimSpace(fresh.Lark.BoundGroupID), strings.TrimSpace(fresh.Lark.BoundGroupName)
	}
	if c.Lark != nil {
		return strings.TrimSpace(c.Lark.BoundGroupID), strings.TrimSpace(c.Lark.BoundGroupName)
	}
	return "", ""
}

func (p *larkProvider) AllowGroupChats(ctx context.Context, c protocol.Connector) (bool, string) {
	if c.IsWorkstreamsScope() {
		return true, ""
	}
	if boundID, _ := p.m.boundGroup(ctx, c); boundID != "" {
		return true, ""
	}
	cfg := protocol.LarkConnectorConfig{}
	if c.Lark != nil {
		cfg = *c.Lark
	}
	policy := p.m.currentLarkAccess(ctx, c.ID, cfg)
	if policy.GroupChats != nil && !*policy.GroupChats {
		return false, "I only answer direct messages here. Message me directly instead."
	}
	return true, ""
}

func (p *larkProvider) CheckAccess(ctx context.Context, c protocol.Connector, userID string, msg ChatMessage) (bool, string) {
	if c.IsWorkstreamsScope() {
		// Workspace Workstreams bots enforce 1:1 group binding + IsWorkstreamMember in chatRunner.
		return true, ""
	}
	if boundID, _ := p.m.boundGroup(ctx, c); boundID != "" {
		if msg.ChatKind == ChatKindDM || msg.ChatID != boundID {
			return false, "This bot is bound to a single group and only answers @-mentions there."
		}
		// Workstreams enforce IsWorkstreamMember in chatRunner.identify/DeliverLinkedChat;
		// non-Workstream captains still apply their configured LarkAccessPolicy below.
		if _, isWS, err := p.m.isWorkstreamBot(ctx, c.BotID); err == nil && isWS {
			return true, ""
		}
	}
	cfg := protocol.LarkConnectorConfig{}
	if c.Lark != nil {
		cfg = *c.Lark
	}
	policy := p.m.currentLarkAccess(ctx, c.ID, cfg)
	if !LarkAccessAllows(policy, userID, chatMessageToLark(msg)) {
		return false, "Sorry, this bot is limited to specific people and groups, and you're not on the list. Ask whoever manages it in ton618 to add you."
	}
	return true, ""
}

func (p *larkProvider) GroupContext(ctx context.Context, c protocol.Connector, msg ChatMessage) string {
	return p.m.larkGroupContext(ctx, p.m.larkAPI(c), c, chatMessageToLark(msg))
}

func (p *larkProvider) StartTyping(ctx context.Context, c protocol.Connector, msg ChatMessage) (ChatTypingHandle, error) {
	id, err := p.m.larkAPI(c).AddReaction(ctx, msg.MessageID, larkTypingEmoji)
	if err != nil {
		return ChatTypingHandle{}, err
	}
	return ChatTypingHandle{MessageID: msg.MessageID, ReactionID: id}, nil
}

func (p *larkProvider) ClearTyping(ctx context.Context, c protocol.Connector, handle ChatTypingHandle) error {
	if handle.MessageID == "" || handle.ReactionID == "" {
		return nil
	}
	return p.m.larkAPI(c).RemoveReaction(ctx, handle.MessageID, handle.ReactionID)
}

func (p *larkProvider) FormatIDsBlock(msg ChatMessage) string {
	return LarkIDsBlock(chatMessageToLark(msg))
}

func (p *larkProvider) BindPath() string { return "/lark/bind" }

func (p *larkProvider) InstallerExternalID(c protocol.Connector) string {
	if c.Lark != nil {
		return c.Lark.InstallerOpenID
	}
	return ""
}

// LarkGroupLister is optionally implemented by a LarkAPI to list group chats the bot belongs to
// (GET /open-apis/im/v1/chats; requires im:chat:readonly).
type LarkGroupLister interface {
	ListChats(ctx context.Context) ([]ChatGroup, error)
}

func (p *larkProvider) ListGroups(ctx context.Context, c protocol.Connector) ([]ChatGroup, error) {
	api := p.m.larkAPI(c)
	lister, ok := api.(LarkGroupLister)
	if !ok {
		return nil, errors.New("lark client does not support listing groups")
	}
	groups, err := lister.ListChats(ctx)
	p.m.noteProfileScope(c.ID, err, len(groups) > 0)
	if err != nil {
		return nil, err
	}
	return groups, nil
}

// --- Conversions between LarkMessage and ChatMessage ---

func larkMessageToChat(m LarkMessage, ev *larkim.P2MessageReceiveV1) ChatMessage {
	chatKind := ChatKindGroup
	switch {
	case m.ChatType == "p2p":
		chatKind = ChatKindDM
	case strings.TrimSpace(m.ThreadID) != "":
		chatKind = ChatKindTopic
	}
	media := make([]ChatMediaRef, 0, len(m.Media))
	for _, md := range m.Media {
		kind := ChatMediaFile
		if md.Kind == "image" {
			kind = ChatMediaImage
		}
		media = append(media, ChatMediaRef{
			Kind: kind,
			Key:  md.Key,
			Name: md.Name,
		})
	}
	var mentions []ChatMention
	if ev != nil && ev.Event != nil && ev.Event.Message != nil {
		for _, mn := range ev.Event.Message.Mentions {
			if mn == nil {
				continue
			}
			extID := ""
			if mn.Id != nil {
				extID = deref(mn.Id.OpenId)
			}
			mentions = append(mentions, ChatMention{
				Key:        deref(mn.Key),
				ExternalID: extID,
				Name:       strings.TrimSpace(deref(mn.Name)),
			})
		}
	}
	return ChatMessage{
		Provider:    protocol.ConnectorKindLark,
		MessageID:   m.MessageID,
		RootID:      m.RootID,
		ThreadID:    m.ThreadID,
		ChatID:      m.ChatID,
		ChatKind:    chatKind,
		ChatType:    m.ChatType,
		SenderID:    m.SenderOpen,
		SenderIDs:   m.SenderIDs,
		SenderIsBot: m.SenderType != "" && m.SenderType != "user",
		Text:        m.Text,
		MsgType:     m.MsgType,
		Mentions:    mentions,
		MentionsBot: m.MentionsBot,
		Media:       media,
	}
}

func chatMessageToLark(m ChatMessage) LarkMessage {
	chatType := m.ChatType
	if chatType == "" {
		if m.ChatKind == ChatKindDM {
			chatType = "p2p"
		} else {
			chatType = "group"
		}
	}
	media := make([]LarkMedia, 0, len(m.Media))
	for _, md := range m.Media {
		media = append(media, LarkMedia{
			Kind: string(md.Kind),
			Key:  md.Key,
			Name: md.Name,
		})
	}
	senderType := "user"
	if m.SenderIsBot {
		senderType = "app"
	}
	return LarkMessage{
		MessageID:   m.MessageID,
		RootID:      m.RootID,
		ThreadID:    m.ThreadID,
		ChatID:      m.ChatID,
		ChatType:    chatType,
		SenderIDs:   m.SenderIDs,
		SenderOpen:  m.SenderID,
		SenderType:  senderType,
		Text:        m.Text,
		MentionsBot: m.MentionsBot,
		MsgType:     m.MsgType,
		Media:       media,
	}
}
