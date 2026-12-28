package protocol

import "encoding/json"

// ConnectorKind matches @ton618/core/protocol ConnectorKind.
type ConnectorKind string

const (
	ConnectorKindLark   ConnectorKind = "lark"
	ConnectorKindGitHub ConnectorKind = "github"
)

// ConnectorScope classifies whether a connector serves a single personal captain ("bot") or all
// Workstreams in a workspace ("workstreams", TON-242).
type ConnectorScope string

const (
	ConnectorScopeBot         ConnectorScope = "bot"
	ConnectorScopeWorkstreams ConnectorScope = "workstreams"
)

// Connector runner states reported in Connector.Status.
const (
	ConnectorStatusDisabled = "disabled"
	ConnectorStatusStarting = "starting"
	ConnectorStatusRunning  = "running"
	ConnectorStatusError    = "error"
	ConnectorStatusStopped  = "stopped"
)

// ConnectorsUpdatedEvent is the WorkspaceEvent type broadcast when connectors or their status change.
const ConnectorsUpdatedEvent = "connectors.updated"

// LarkConnectorConfig matches @ton618/core/protocol LarkConnectorConfig.
// AppSecret is write-only: API responses never include it (AppSecretSet tells whether one is stored).
type LarkConnectorConfig struct {
	AppID        string   `json:"appId"`
	AppSecret    string   `json:"appSecret,omitempty"`
	AppSecretSet bool     `json:"appSecretSet,omitempty"`
	Domain       string   `json:"domain"` // "feishu" | "lark"
	AllowedUsers []string `json:"allowedUsers"`
	// Set by QR setup: the open_id of the person who created the bot, the bot's name in Lark,
	// and how the connector was made ("qr" | "manual").
	InstallerOpenID string `json:"installerOpenId,omitempty"`
	BotName         string `json:"botName,omitempty"`
	CreatedVia      string `json:"createdVia,omitempty"`
	// Access is who may use the bot (TON-90). Nil means the default: linked workspace members,
	// in direct messages and group chats.
	Access *LarkAccessPolicy `json:"access,omitempty"`
	// BoundGroupID, when set, binds this connector to exactly ONE Lark group chat (oc_...).
	// Used by Workstreams (TON-229): only @-mentions in this group are delivered, landing
	// directly in the bot/workstream's main chat thread with a Lark origin mark, and replies
	// go back to this group.
	BoundGroupID   string `json:"boundGroupId,omitempty"`
	BoundGroupName string `json:"boundGroupName,omitempty"`
}

// ChatGroup is one external group chat or channel that a connector's bot belongs to.
type ChatGroup struct {
	ChatID              string `json:"chatId"`
	Name                string `json:"name"`
	AvatarURL           string `json:"avatarUrl,omitempty"`
	Description         string `json:"description,omitempty"`
	Bound               bool   `json:"bound,omitempty"`
	BoundWorkstreamID   string `json:"boundWorkstreamId,omitempty"`
	BoundWorkstreamName string `json:"boundWorkstreamName,omitempty"`
}

// ChatBinding binds one Workstream thread to exactly one external chat group (TON-229).
type ChatBinding struct {
	ID               string        `json:"id"`
	WorkspaceID      string        `json:"workspaceId"`
	ThreadID         string        `json:"threadId"`
	ConnectorID      string        `json:"connectorId"`
	Provider         ConnectorKind `json:"provider"`
	ExternalChatID   string        `json:"externalChatId"`
	ExternalChatName string        `json:"externalChatName,omitempty"`
	CreatedAt        string        `json:"createdAt"`
	UpdatedAt        string        `json:"updatedAt"`
}

// Who may use a Lark bot (LarkAccessPolicy.Mode).
const (
	// LarkAccessMembers: any sender linked to a ton618 account that is a member of the bot's
	// workspace (the default).
	LarkAccessMembers = "members"
	// LarkAccessAllowlist: only linked workspace members who are also listed in People, plus
	// anyone writing from one of the listed Groups.
	LarkAccessAllowlist = "allowlist"
)

// LarkAccessPolicy matches @ton618/core/protocol LarkAccessPolicy. Every message is checked
// against it on the server, after the sender's account link and workspace membership.
type LarkAccessPolicy struct {
	Mode string `json:"mode"` // "members" (default) | "allowlist"
	// People are ton618 user ids (workspace members) who may use the bot in allowlist mode.
	People []string `json:"people"`
	// Groups are Lark chat ids (oc_…) whose members may use the bot in allowlist mode.
	Groups []string `json:"groups"`
	// GroupChats: whether the bot answers @-mentions in group chats at all. Nil means yes.
	GroupChats *bool `json:"groupChats,omitempty"`
}

// EffectiveLarkAccess returns the connector's policy with defaults filled in.
func (c LarkConnectorConfig) EffectiveLarkAccess() LarkAccessPolicy {
	p := LarkAccessPolicy{Mode: LarkAccessMembers, People: []string{}, Groups: []string{}}
	if c.Access != nil {
		if c.Access.Mode == LarkAccessAllowlist {
			p.Mode = LarkAccessAllowlist
		}
		if c.Access.People != nil {
			p.People = c.Access.People
		}
		if c.Access.Groups != nil {
			p.Groups = c.Access.Groups
		}
		p.GroupChats = c.Access.GroupChats
	}
	if p.GroupChats == nil {
		yes := true
		p.GroupChats = &yes
	}
	return p
}

// GitHubConnectorConfig matches @ton618/core/protocol GitHubConnectorConfig.
type GitHubConnectorConfig struct {
	Repos           []string `json:"repos"`
	TriggerWord     string   `json:"triggerWord"`
	AllowedLogins   []string `json:"allowedLogins"`
	PollIntervalSec int      `json:"pollIntervalSec,omitempty"`
}

// Connector matches @ton618/core/protocol Connector: one Lark app or GitHub repo set routed into a
// bot thread, or one workspace-level Lark bot serving all Workstreams in the workspace (TON-242).
type Connector struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId,omitempty"`
	Kind        ConnectorKind  `json:"kind"`
	Scope       ConnectorScope `json:"scope,omitempty"` // "bot" (default) | "workstreams"
	Name        string         `json:"name"`
	BotID       string         `json:"botId"`
	BotName     string         `json:"botName,omitempty"`
	Enabled     bool          `json:"enabled"`
	Status      string        `json:"status"`
	LastError   string        `json:"lastError,omitempty"`
	Notice      string        `json:"notice,omitempty"`
	// FirstMessageAt is when a person's message first reached this connector (RFC 3339); empty
	// while the connector is still waiting for its first message.
	FirstMessageAt string `json:"firstMessageAt,omitempty"`
	// CanManage tells the caller whether they may change, pause or disconnect this connector:
	// workspace owners and admins, and the owner of its captain (set per request; never stored).
	CanManage bool `json:"canManage"`
	// Bound managed connector agent summary metadata (set per request; never stored).
	AgentTitle        string                 `json:"agentTitle,omitempty"`
	AgentAvatar       *CaptainAvatar         `json:"agentAvatar,omitempty"`
	AgentRunOn        string                 `json:"agentRunOn,omitempty"`
	AgentTargetName   string                 `json:"agentTargetName,omitempty"`
	AgentModelKey     string                 `json:"agentModelKey,omitempty"`
	AgentHarness      HarnessID              `json:"agentHarness,omitempty"`
	AgentStatus       ThreadStatus           `json:"agentStatus,omitempty"`
	ConversationCount int                    `json:"conversationCount,omitempty"`
	Lark              *LarkConnectorConfig   `json:"lark,omitempty"`
	GitHub    *GitHubConnectorConfig `json:"github,omitempty"`
	State     json.RawMessage        `json:"-"`
	CreatedAt string                 `json:"createdAt"`
	UpdatedAt string                 `json:"updatedAt"`
}

// IsWorkstreamsScope reports whether c is the workspace-level Lark bot shared by all Workstreams.
func (c Connector) IsWorkstreamsScope() bool {
	return c.Scope == ConnectorScopeWorkstreams
}

// Masked returns a copy safe to send to clients: the Lark app secret is dropped.
func (c Connector) Masked() Connector {
	if c.Lark != nil {
		cp := *c.Lark
		cp.AppSecretSet = cp.AppSecret != ""
		cp.AppSecret = ""
		c.Lark = &cp
	}
	c.State = nil
	return c
}

// ExternalConversationMeta carries where an external conversation lives and how to reply to it.
type ExternalConversationMeta struct {
	Where  string `json:"where,omitempty"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	Sender string `json:"sender,omitempty"`
	// Lark
	ChatID           string `json:"chatId,omitempty"`
	ChatType         string `json:"chatType,omitempty"`
	RootMessageID    string `json:"rootMessageId,omitempty"`
	ReplyToMessageID string `json:"replyToMessageId,omitempty"`
	ThreadID         string `json:"threadId,omitempty"`
	SenderOpenID     string `json:"senderOpenId,omitempty"`
	// The "Typing" reaction put on the sender's message while the bot works; removed on reply.
	TypingMessageID  string `json:"typingMessageId,omitempty"`
	TypingReactionID string `json:"typingReactionId,omitempty"`
	// GitHub
	Repo          string `json:"repo,omitempty"`
	Number        int    `json:"number,omitempty"`
	IsPullRequest bool   `json:"isPullRequest,omitempty"`
	// Last inbound message
	LastMessageID   string `json:"lastMessageId,omitempty"`
	LastMessageText string `json:"lastMessageText,omitempty"`
	LastMessageAt   string `json:"lastMessageAt,omitempty"`
}

// ExternalConversation matches @ton618/core/protocol ExternalConversation.
type ExternalConversation struct {
	ID            string                   `json:"id"`
	ConnectorID   string                   `json:"connectorId"`
	ConnectorKind ConnectorKind            `json:"connectorKind,omitempty"`
	ConnectorName string                   `json:"connectorName,omitempty"`
	BotID         string                   `json:"botId,omitempty"`
	ExternalKey   string                   `json:"externalKey"`
	ThreadID      string                   `json:"threadId,omitempty"`
	Meta          ExternalConversationMeta `json:"meta"`
	// DisplayName is the person (DM) or chat (group) name shown in the Integrations view.
	DisplayName string `json:"displayName,omitempty"`
	// AvatarURL is the cached person (DM) or group chat avatar URL.
	AvatarURL string `json:"avatarUrl,omitempty"`
	// Muted: no unread dot and no needs-you notice in the captain's main chat. Paused: messages
	// are logged but the captain does not answer them.
	Muted  bool   `json:"muted,omitempty"`
	Paused bool   `json:"paused,omitempty"`
	ReadAt string `json:"readAt,omitempty"`
	// LegacyThreadID is where the conversation's earlier history lives (the captain's main
	// thread for conversations that predate integration threads).
	LegacyThreadID string `json:"legacyThreadId,omitempty"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

// Integration conversation kinds (IntegrationConversation.Kind).
const (
	IntegrationKindDM    = "dm"
	IntegrationKindGroup = "group"
	IntegrationKindTopic = "topic"
)

// Integration conversation states (IntegrationConversation.Status).
const (
	IntegrationStatusRunning  = "running"
	IntegrationStatusNeedsYou = "needs_you"
	IntegrationStatusIdle     = "idle"
	IntegrationStatusPaused   = "paused"
)

// ConversationMessage is one line of an external conversation's log (in: from the chat, out: a
// reply sent to it).
type ConversationMessage struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	Direction      string `json:"direction"` // "in" | "out"
	// SenderKind: external (a person in the chat) | bot (the captain) | owner (sent from ton618) |
	// connector (a notice from the connector itself, e.g. the /issue confirmation).
	SenderKind string `json:"senderKind"`
	SenderID   string `json:"senderId,omitempty"`
	SenderName string `json:"senderName,omitempty"`
	Text       string `json:"text"`
	ExternalID string `json:"externalId,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// IntegrationConversation is one row of a captain's Integrations view.
type IntegrationConversation struct {
	ExternalConversation
	Kind   string `json:"kind"`   // dm | group | topic
	Name   string `json:"name"`   // person or chat name
	Status string `json:"status"` // running | needs_you | idle | paused
	Unread bool   `json:"unread"`
	// The integration thread.
	ThreadCode   string       `json:"threadCode,omitempty"`
	ThreadStatus ThreadStatus `json:"threadStatus,omitempty"`
	// Last line of the conversation (either direction).
	LastMessage *ConversationMessage `json:"lastMessage,omitempty"`
	// Crew threads the conversation started, issues it opened.
	CrewCount          int      `json:"crewCount"`
	ActiveCrewCount    int      `json:"activeCrewCount"`
	WorkingThreadCount int      `json:"workingThreadCount"`
	CompletedCrewCount int      `json:"completedCrewCount"`
	IssueCount         int      `json:"issueCount"`
	OpenIssueCount     int      `json:"openIssueCount"`
	DoneIssueCount     int      `json:"doneIssueCount"`
	IssuesToday        int      `json:"issuesToday"`
	CrewThreadIDs      []string `json:"crewThreadIds,omitempty"`
	IssueCodes         []string `json:"issueCodes,omitempty"`
	// LinkedUserName is the ton618 account a DM's sender is linked to: a secondary hint next to
	// their Lark name, never the conversation's name (TON-90).
	LinkedUserName string `json:"linkedUserName,omitempty"`
	// OpenURL opens the chat in the Feishu/Lark client (AppLink).
	OpenURL string `json:"openUrl,omitempty"`
}

// IntegrationProviderSummary counts one integration's conversations (the Overview line).
type IntegrationProviderSummary struct {
	Kind             ConnectorKind `json:"kind"`
	Label            string        `json:"label"` // "Lark" | "Feishu" | "GitHub"
	BotName          string        `json:"botName,omitempty"`
	ConnectorID      string        `json:"connectorId"`
	Status           string        `json:"status"`
	DMs              int           `json:"dms"`
	Groups           int           `json:"groups"`
	Active           int           `json:"active"`
	WorkingThreads   int           `json:"workingThreads"`
	CompletedThreads int           `json:"completedThreads"`
	NeedsYou         int           `json:"needsYou"`
	Unread           int           `json:"unread"`
	OpenIssues       int           `json:"openIssues"`
	DoneIssues       int           `json:"doneIssues"`
	IssuesToday      int           `json:"issuesToday"`
	// MissingScopes lists the name/avatar scopes the bot's app was last seen lacking; empty when
	// names resolve. ScopesURL opens the developer console with them pre-selected (TON-90).
	MissingScopes []string `json:"missingScopes,omitempty"`
	ScopesURL     string   `json:"scopesUrl,omitempty"`
}

// IntegrationActiveThread is a running or needs-you thread tied to an integration conversation.
type IntegrationActiveThread struct {
	ID                    string       `json:"id"`
	Code                  string       `json:"code,omitempty"`
	Title                 string       `json:"title"`
	Status                ThreadStatus `json:"status"`
	ModelKey              string       `json:"modelKey,omitempty"`
	LastActivityAt        string       `json:"lastActivityAt,omitempty"`
	ConversationID        string       `json:"conversationId"`
	ConversationName      string       `json:"conversationName"`
	ConversationAvatarURL string       `json:"conversationAvatarUrl,omitempty"`
	ConversationKind      string       `json:"conversationKind"`
	IsIntegrationThread   bool         `json:"isIntegrationThread,omitempty"`
}

// BotIntegrations is GET /api/bots/{id}/integrations.
type BotIntegrations struct {
	BotID         string                       `json:"botId"`
	Providers     []IntegrationProviderSummary `json:"providers"`
	Conversations []IntegrationConversation    `json:"conversations"`
	ActiveThreads []IntegrationActiveThread    `json:"activeThreads,omitempty"`
	// FinishedThreads are crew threads the conversations started whose last turn completed,
	// most recently active first (the Finished view).
	FinishedThreads []IntegrationActiveThread `json:"finishedThreads,omitempty"`
	// CanManage: the caller may mute or pause conversations (workspace owners/admins and the
	// captain's owner, TON-133).
	CanManage bool `json:"canManage,omitempty"`
}

// IntegrationConversationDetail is GET /api/connectors/conversations/{id}/detail.
type IntegrationConversationDetail struct {
	Conversation  IntegrationConversation `json:"conversation"`
	Messages      []ConversationMessage   `json:"messages"`
	Thread        *Thread                 `json:"thread,omitempty"`
	ThreadPreview string                  `json:"threadPreview,omitempty"`
	Crew          []Thread                `json:"crew"`
	Issues        []Issue                 `json:"issues"`
}

// ConnectorTestResult matches @ton618/core/protocol ConnectorTestResult (POST /api/connectors/{id}/test).
type ConnectorTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	// Lark: the bot's name, and whether the long connection is up right now.
	BotName        string `json:"botName,omitempty"`
	LongConnection bool   `json:"longConnection,omitempty"`
}

// LarkRegistrationInput is the body of POST /api/connectors/lark/register.
type LarkRegistrationInput struct {
	Region string         `json:"region"` // "feishu" (default) | "lark"
	BotID  string         `json:"botId,omitempty"`
	Scope  ConnectorScope `json:"scope,omitempty"` // "bot" (default) | "workstreams"
	Name   string         `json:"name,omitempty"`
}

// LarkRegistrationSession matches @ton618/core/protocol LarkRegistrationSession: a QR device-flow
// setup of a new Feishu/Lark bot (POST and GET /api/connectors/lark/register[/{id}]).
type LarkRegistrationSession struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"` // "pending" | "success" | "error"
	// Error reason: expired | access_denied | cancelled | protocol_error | bot_info_failed | create_failed.
	Reason  string         `json:"reason,omitempty"`
	Message string         `json:"message,omitempty"`
	Region  string         `json:"region"`
	BotID   string         `json:"botId"`
	Scope   ConnectorScope `json:"scope,omitempty"`
	QRURL   string `json:"qrUrl"`
	// ExpiresAt is RFC 3339; Interval is the polling interval in seconds.
	ExpiresAt string `json:"expiresAt"`
	Interval  int    `json:"interval"`
	// Filled once Feishu has handed over the new app.
	AppID           string     `json:"appId,omitempty"`
	BotName         string     `json:"botName,omitempty"`
	InstallerOpenID string     `json:"installerOpenId,omitempty"`
	ConsoleURL      string     `json:"consoleUrl,omitempty"`
	Connector       *Connector `json:"connector,omitempty"`
}

// ConnectorReplyResult matches @ton618/core/protocol ConnectorReplyResult
// (POST /api/connectors/conversations/{id}/reply).
type ConnectorReplyResult struct {
	OK                bool     `json:"ok"`
	ConversationID    string   `json:"conversationId"`
	ExternalMessageID string   `json:"externalMessageId,omitempty"`
	ExternalIDs       []string `json:"externalIds,omitempty"`
	URL               string   `json:"url,omitempty"`
	// ReplyID names an agent's reply for a retry.
	ReplyID string `json:"replyId,omitempty"`
}

// Account-link notices (TON-131), sent only to the ton618 user the chat account was linked to
// or unlinked from (WorkspaceEvent.OnlyUserID), with the account in WorkspaceEvent.Linked.
const (
	ConnectorAccountLinkedEvent   = "connector.account_linked"
	ConnectorAccountUnlinkedEvent = "connector.account_unlinked"
)

// ConnectorLinkedAccount is a chat account (a Lark open_id on one bot) linked to the caller,
// listed under Settings › Integrations › Lark / Feishu so they can see and remove their links.
type ConnectorLinkedAccount struct {
	ID            string `json:"id"`
	ConnectorID   string `json:"connectorId"`
	ConnectorName string `json:"connectorName"`
	BotID         string `json:"botId"`
	BotName       string `json:"botName"`
	Cloud         string `json:"cloud"` // "Feishu" | "Lark"
	// ExternalName is the person's name in Lark as seen when they linked ("" when unknown).
	ExternalName string `json:"externalName,omitempty"`
	CreatedAt    string `json:"createdAt"`
	// Via is how the link ended, on unlink notices: "chat" (/unlink) or "settings".
	Via string `json:"via,omitempty"`
}

// LarkCloudName is the product name for a Lark connector domain ("lark" → "Lark", else "Feishu").
func LarkCloudName(domain string) string {
	if domain == "lark" || domain == "Lark" || domain == "LARK" {
		return "Lark"
	}
	return "Feishu"
}
