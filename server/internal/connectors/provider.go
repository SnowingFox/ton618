package connectors

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Chat connector provider abstraction (TON-229).
//
// A ChatProvider adapts one external chat platform (Lark now, Slack later) to Manager. Each
// provider owns platform-specific transport, mention syntax, media transfer, profile lookups, and
// outbound message formatting. Manager (chat_runner.go) owns everything that is platform-agnostic:
// deduplication, identity mapping and one-time account binding, workspace membership checks,
// /help / /issue / /unlink commands, conversation persistence, integration-thread vs workstream
// routing, typing lifecycle, and delivery to turn.Coordinator.

// ChatKind identifies the shape of an external chat conversation.
type ChatKind string

const (
	ChatKindDM    ChatKind = "dm"    // direct 1:1 chat with the bot
	ChatKindGroup ChatKind = "group" // group chat or channel
	ChatKindTopic ChatKind = "topic" // thread or topic inside a group chat or channel
)

// ChatMediaKind classifies an inbound or outbound media item.
type ChatMediaKind string

const (
	ChatMediaImage ChatMediaKind = "image"
	ChatMediaFile  ChatMediaKind = "file"
)

// ChatMediaRef is an image or file attached to an inbound chat message.
type ChatMediaRef struct {
	Kind ChatMediaKind `json:"kind"` // "image" | "file"
	Key  string        `json:"key"`  // provider media key / file id
	Name string        `json:"name,omitempty"`
	Mime string        `json:"mime,omitempty"`
}

// ChatMedia is downloaded media bytes from a chat provider.
type ChatMedia struct {
	Data     []byte
	FileName string
	MimeType string
}

// ChatMention is one @-mention carried in an inbound chat message.
type ChatMention struct {
	Key        string // raw placeholder in text (e.g. Lark "@_user_1", Slack "<@U123>")
	ExternalID string // mentioned user/bot external id
	Name       string // display name when known
	IsBot      bool   // true when the mention targets this connector's bot
}

// ChatMessage is a provider-normalized inbound chat message.
type ChatMessage struct {
	Provider    protocol.ConnectorKind
	MessageID   string
	RootID      string // root message id for threaded/topic replies
	ThreadID    string // topic or thread identifier within a group/channel
	ChatID      string
	ChatKind    ChatKind
	ChatType    string // raw provider chat type (e.g. Lark "p2p"|"group", Slack "im"|"channel")
	SenderID    string // primary external sender id (e.g. Lark open_id, Slack user_id)
	SenderIDs   []string
	SenderName  string // optional display name already carried by the event
	SenderIsBot bool   // true for bots/apps (ignored as a loop guard)
	Text        string // normalized plain text (bot mention stripped, others spelled out)
	MsgType     string // provider message type ("text", "post", "image", "file", ...)
	Mentions    []ChatMention
	MentionsBot bool // true when the message @-mentions the bot
	Media       []ChatMediaRef
}

// ChatPendingMessage is the serialized inbound message held on a bind token until the sender
// links their ton618 account. Its JSON shape stays backward-compatible with LarkPending.
type ChatPendingMessage struct {
	Provider   protocol.ConnectorKind `json:"provider,omitempty"`
	MessageID  string                 `json:"messageId"`
	RootID     string                 `json:"rootId,omitempty"`
	ThreadID   string                 `json:"threadId,omitempty"`
	ChatID     string                 `json:"chatId"`
	ChatKind   ChatKind               `json:"chatKind,omitempty"`
	ChatType   string                 `json:"chatType,omitempty"`
	SenderID   string                 `json:"senderId,omitempty"`
	SenderOpen string                 `json:"senderOpenId,omitempty"`
	Text       string                 `json:"text"`
	MsgType    string                 `json:"msgType,omitempty"`
	Media      []ChatMediaRef         `json:"media,omitempty"`
}

func chatPendingFrom(m ChatMessage) ChatPendingMessage {
	media := make([]ChatMediaRef, len(m.Media))
	copy(media, m.Media)
	return ChatPendingMessage{
		Provider:   m.Provider,
		MessageID:  m.MessageID,
		RootID:     m.RootID,
		ThreadID:   m.ThreadID,
		ChatID:     m.ChatID,
		ChatKind:   m.ChatKind,
		ChatType:   m.ChatType,
		SenderID:   m.SenderID,
		SenderOpen: m.SenderID,
		Text:       m.Text,
		MsgType:    m.MsgType,
		Media:      media,
	}
}

func (p ChatPendingMessage) chatMessage(kind protocol.ConnectorKind) ChatMessage {
	sender := firstNonEmpty(p.SenderID, p.SenderOpen)
	chatKind := p.ChatKind
	if chatKind == "" {
		switch {
		case p.ChatType == "p2p" || p.ChatType == "im":
			chatKind = ChatKindDM
		case strings.TrimSpace(p.ThreadID) != "":
			chatKind = ChatKindTopic
		default:
			chatKind = ChatKindGroup
		}
	}
	prov := p.Provider
	if prov == "" {
		prov = kind
	}
	media := make([]ChatMediaRef, len(p.Media))
	copy(media, p.Media)
	var senderIDs []string
	if sender != "" {
		senderIDs = []string{sender}
	}
	return ChatMessage{
		Provider:    prov,
		MessageID:   p.MessageID,
		RootID:      p.RootID,
		ThreadID:    p.ThreadID,
		ChatID:      p.ChatID,
		ChatKind:    chatKind,
		ChatType:    p.ChatType,
		SenderID:    sender,
		SenderIDs:   senderIDs,
		Text:        p.Text,
		MsgType:     p.MsgType,
		MentionsBot: true,
		Media:       media,
	}
}

// ChatProfile is a resolved display name and avatar URL for an external person or chat.
type ChatProfile struct {
	Name      string
	AvatarURL string
}

// ChatGroup is one group chat or channel that a bot belongs to.
type ChatGroup = protocol.ChatGroup

// ChatBotIdentity identifies the connector's bot on its external chat platform.
type ChatBotIdentity struct {
	ExternalID string
	Name       string
}

// ChatStreamHooks receives connection lifecycle callbacks from a ChatProvider's Run loop.
type ChatStreamHooks struct {
	OnReady        func()
	OnReconnecting func()
	OnError        func(error)
}

// ChatReplyTarget identifies where an outbound reply is delivered.
type ChatReplyTarget struct {
	ChatID           string
	ChatKind         ChatKind
	ChatType         string
	ReplyToMessageID string
	RootMessageID    string
	ThreadID         string
}

// ChatReplyRequest is an outbound message (text and/or media files) sent through a ChatProvider.
type ChatReplyRequest struct {
	Target ChatReplyTarget
	Text   string
	Files  []ReplyFile
}

// ChatTypingHandle identifies a transient typing/working indicator on an inbound message.
type ChatTypingHandle struct {
	MessageID  string
	ReactionID string
}

// ChatProviderCapabilities declares which optional chat features a provider supports.
type ChatProviderCapabilities struct {
	SupportsMediaIn            bool
	SupportsMediaOut           bool
	SupportsTyping             bool
	SupportsGroupContext       bool
	SupportsAccountBind        bool
	SupportsDirectMessage      bool
	SupportsIntegrationThreads bool
	// MaxImageBytes caps inbound/outbound inline images (0 uses the default 10 MB cap).
	MaxImageBytes int
}

// ChatProvider is the provider interface for chat connectors (Lark now, Slack later).
// It covers inbound message streaming, mention detection, media in/out, identity mapping support,
// and outbound replies.
type ChatProvider interface {
	// Kind returns the ConnectorKind this provider serves (e.g. "lark", "slack").
	Kind() protocol.ConnectorKind

	// Label returns the human-readable platform name for connector c (e.g. "Feishu", "Lark", "Slack").
	Label(c protocol.Connector) string

	// Capabilities reports the features this provider supports.
	Capabilities() ChatProviderCapabilities

	// ValidateConfig checks connector c's provider-specific config before starting a runner.
	ValidateConfig(c protocol.Connector) error

	// BotIdentity checks credentials and returns the bot's identity on the platform.
	BotIdentity(ctx context.Context, c protocol.Connector) (ChatBotIdentity, error)

	// Run keeps an inbound event stream or polling loop open for c, calling onMessage for each
	// normalized inbound message until ctx ends or the connection fails.
	Run(ctx context.Context, c protocol.Connector, bot ChatBotIdentity, onMessage func(context.Context, ChatMessage) error, hooks ChatStreamHooks) error

	// MentionDetected reports whether msg @-mentions bot. Providers detect platform-specific
	// mentions during normalization and confirm/evaluate them here.
	MentionDetected(msg ChatMessage, bot ChatBotIdentity) bool

	// ConversationKey returns the stable ExternalKey for msg's conversation (DM, group, or topic).
	ConversationKey(msg ChatMessage) string

	// ExternalMessageID returns the dedupe key stored for messageID (e.g. "lark:om_1").
	ExternalMessageID(messageID string) string

	// ConversationKind returns "dm", "group", or "topic" for a stored ExternalConversation.
	ConversationKind(conv protocol.ExternalConversation) string

	// DownloadMedia downloads an inbound image or file attached to a message (media in).
	DownloadMedia(ctx context.Context, c protocol.Connector, messageID, mediaKey string, kind ChatMediaKind) (ChatMedia, error)

	// PlanReply uploads the media files of a reply and returns its messages in order, each as a request for
	// PostMessage. It posts nothing. The requests are stored, so they hold all that posting needs.
	PlanReply(ctx context.Context, c protocol.Connector, req ChatReplyRequest) ([]string, error)

	// PostMessage posts one planned message and returns its id. A platform that can drop doubles gets key:
	// it is the same each time the same message is posted, and at most 50 characters long.
	PostMessage(ctx context.Context, c protocol.Connector, request, key string) (id string, err error)

	// SendNotice replies to an inbound message with a short plain-text connector notice.
	SendNotice(ctx context.Context, c protocol.Connector, msg ChatMessage, text string) error

	// SendDirectMessage sends a private plain-text message to an external user (e.g. bind links).
	SendDirectMessage(ctx context.Context, c protocol.Connector, externalUserID, text string) error

	// Test verifies credentials and connectivity without delivering messages.
	Test(ctx context.Context, c protocol.Connector, runnerStatus string) protocol.ConnectorTestResult
}

// --- Optional provider capability interfaces ---

// ChatProfileResolver resolves external user and chat display names + avatars.
type ChatProfileResolver interface {
	ResolveUserProfile(ctx context.Context, c protocol.Connector, externalUserID string) (ChatProfile, error)
	ResolveChatProfile(ctx context.Context, c protocol.Connector, chatID string) (ChatProfile, error)
	// CleanDisplayName strips raw opaque platform IDs that should not be shown as names.
	CleanDisplayName(name string) string
}

// ChatAccessChecker enforces provider-specific group-chat switches and allowlists.
type ChatAccessChecker interface {
	// AllowGroupChats reports whether group chats are enabled on c (checked before linking).
	// When false, refusal is sent back to the chat.
	AllowGroupChats(ctx context.Context, c protocol.Connector) (allowed bool, refusal string)
	// CheckAccess checks whether linked workspace member userID may talk to the bot in msg.
	CheckAccess(ctx context.Context, c protocol.Connector, userID string, msg ChatMessage) (allowed bool, refusal string)
}

// ChatGroupContextProvider fetches recent messages from a group/channel as read-only context.
type ChatGroupContextProvider interface {
	GroupContext(ctx context.Context, c protocol.Connector, msg ChatMessage) string
}

// ChatTypingProvider manages a transient typing/working indicator on an inbound message.
type ChatTypingProvider interface {
	StartTyping(ctx context.Context, c protocol.Connector, msg ChatMessage) (ChatTypingHandle, error)
	ClearTyping(ctx context.Context, c protocol.Connector, handle ChatTypingHandle) error
}

// ChatIDsFormatter formats the platform IDs line attached to inbound turns (e.g. "[lark ids: ...]").
type ChatIDsFormatter interface {
	FormatIDsBlock(msg ChatMessage) string
}

// ChatBindPathProvider returns the browser URL path for one-time account binding links
// (default "/lark/bind" for Lark, or "/connectors/<kind>/bind" for other providers).
type ChatBindPathProvider interface {
	BindPath() string
}

// ChatInstallerResolver reports the external user ID of the person who created/installed the bot,
// used only as a fallback hint for linked-account display names.
type ChatInstallerResolver interface {
	InstallerExternalID(c protocol.Connector) string
}

// ChatMediaKindInferrer infers whether mediaKey is an image or file when the caller doesn't say.
type ChatMediaKindInferrer interface {
	InferMediaKind(mediaKey string) ChatMediaKind
}

// ChatGroupLister lists group chats / channels that the bot belongs to (used for binding a
// workstream to a group chat).
type ChatGroupLister interface {
	ListGroups(ctx context.Context, c protocol.Connector) ([]ChatGroup, error)
}

// ChatBoundGroupProvider reports whether connector c is bound to a single external group/channel.
// When chatID is non-empty, only @-mentions in that group are accepted, messages land directly in
// the bot/workstream's main chat thread (c.BotID), and replies go back to the group.
type ChatBoundGroupProvider interface {
	BoundGroup(ctx context.Context, c protocol.Connector) (chatID, groupName string)
}

// AttachmentSaver persists inbound chat media (images and files) into blobstore and
// uploaded_attachments so they render as attachments in chat and materialize onto targets.
type AttachmentSaver interface {
	SaveAttachment(ctx context.Context, workspaceID, userID, filename, mimeType string, data []byte) (protocol.UploadedAttachment, error)
	BindAttachmentToThread(ctx context.Context, blobID, threadID string) error
}

// --- Identity mapping store interfaces (provider-agnostic) ---

// IdentityStore maps external chat senders to ton618 users and persists one-time binding links
// (satisfied by *db.DB via api.NewLarkIdentityStore).
type IdentityStore interface {
	// LinkedUser returns the ton618 user linked to externalID on connectorID ("" when none).
	LinkedUser(ctx context.Context, connectorID, externalID string) (string, error)
	// IsWorkspaceMember reports whether userID belongs to workspaceID.
	IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error)
	// IssueBindToken stores the hash of a new one-time link for externalID with the pending
	// message and revokes the sender's older open links, unless one was issued since `since`
	// (then it refreshes that link's pending message and reports false).
	IssueBindToken(ctx context.Context, connectorID, externalID, externalName, tokenHash string, pending json.RawMessage, expires, since time.Time) (bool, error)
	// MarkFirstMessage records the connector's first message from a person; true only the first time.
	MarkFirstMessage(ctx context.Context, connectorID string) (bool, error)
	// RevokeBindToken deletes an unused link, used when it could not be sent so that the next
	// message issues a fresh one instead of waiting out the resend interval.
	RevokeBindToken(ctx context.Context, connectorID, tokenHash string) error
}

// IdentityUnlinker removes a sender's link for /unlink, returning the ton618 user it pointed at
// ("" when the sender was not linked).
type IdentityUnlinker interface {
	UnlinkSender(ctx context.Context, connectorID, externalID string) (string, error)
}

// ParseChatCommand splits a chat command ("/issue Fix login\nmore") into its name and arguments.
// ok=false when the text is not a slash command.
func ParseChatCommand(text string) (name, args string, ok bool) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "/") {
		return "", "", false
	}
	first, rest, _ := strings.Cut(t, "\n")
	fields := strings.Fields(first)
	if len(fields) == 0 {
		return "", "", false
	}
	name = strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	if name == "" {
		return "", "", false
	}
	args = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(first), fields[0]))
	if rest = strings.TrimSpace(rest); rest != "" {
		if args != "" {
			args += "\n" + rest
		} else {
			args = "\n" + rest
		}
	}
	return name, args, true
}
