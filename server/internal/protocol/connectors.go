package protocol

import "encoding/json"

// ConnectorKind matches @ton618/core/protocol ConnectorKind.
type ConnectorKind string

const (
	ConnectorKindLark   ConnectorKind = "lark"
	ConnectorKindGitHub ConnectorKind = "github"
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
}

// GitHubConnectorConfig matches @ton618/core/protocol GitHubConnectorConfig.
type GitHubConnectorConfig struct {
	Repos           []string `json:"repos"`
	TriggerWord     string   `json:"triggerWord"`
	AllowedLogins   []string `json:"allowedLogins"`
	PollIntervalSec int      `json:"pollIntervalSec,omitempty"`
}

// Connector matches @ton618/core/protocol Connector: one Lark app or GitHub repo set routed into a bot thread.
type Connector struct {
	ID          string                 `json:"id"`
	WorkspaceID string                 `json:"workspaceId,omitempty"`
	Kind        ConnectorKind          `json:"kind"`
	Name        string                 `json:"name"`
	BotID       string                 `json:"botId"`
	BotName     string                 `json:"botName,omitempty"`
	Enabled     bool                   `json:"enabled"`
	Status      string                 `json:"status"`
	LastError   string                 `json:"lastError,omitempty"`
	Notice      string                 `json:"notice,omitempty"`
	Lark        *LarkConnectorConfig   `json:"lark,omitempty"`
	GitHub      *GitHubConnectorConfig `json:"github,omitempty"`
	State       json.RawMessage        `json:"-"`
	CreatedAt   string                 `json:"createdAt"`
	UpdatedAt   string                 `json:"updatedAt"`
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
	CreatedAt     string                   `json:"createdAt"`
	UpdatedAt     string                   `json:"updatedAt"`
}

// ConnectorTestResult matches @ton618/core/protocol ConnectorTestResult (POST /api/connectors/{id}/test).
type ConnectorTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// ConnectorReplyResult matches @ton618/core/protocol ConnectorReplyResult
// (POST /api/connectors/conversations/{id}/reply).
type ConnectorReplyResult struct {
	OK                bool     `json:"ok"`
	ConversationID    string   `json:"conversationId"`
	ExternalMessageID string   `json:"externalMessageId,omitempty"`
	ExternalIDs       []string `json:"externalIds,omitempty"`
	URL               string   `json:"url,omitempty"`
}
