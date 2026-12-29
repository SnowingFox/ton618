package protocol

import "strings"

// Workstreams (TON-228): a workstream is a team captain. It is a captain thread (IsCaptain) with
// CaptainKind "workstream": its creator and editors are its members, all of them chat with it,
// every human message makes it answer, and it (and its crew) run on whichever Cloud or device
// runtime is configured.

// CaptainKindWorkstream marks a team captain.
const CaptainKindWorkstream = "workstream"

// CaptainKindConnector marks a managed connector agent (TON-605): dedicated to handling external
// chat connectors (Lark/Feishu, etc.) and excluded from the regular sidebar Captains list.
const CaptainKindConnector = "connector"

// IsWorkstream reports whether th is a workstream (a team captain).
func IsWorkstream(th Thread) bool {
	return th.IsCaptain && strings.TrimSpace(th.CaptainKind) == CaptainKindWorkstream
}

// IsConnectorAgent reports whether th is a managed connector agent (TON-605).
func IsConnectorAgent(th Thread) bool {
	return th.IsCaptain && strings.TrimSpace(th.CaptainKind) == CaptainKindConnector
}

// IsOwnerlessPrivateWorkstream identifies rooms whose editor list can outlive a deleted owner.
func IsOwnerlessPrivateWorkstream(th Thread) bool {
	return IsWorkstream(th) && th.Visibility == "private" && strings.TrimSpace(th.CreatedByUserID) == ""
}

// WorkstreamMemberIDs are th's members: its creator first, then its editors (deduplicated).
func WorkstreamMemberIDs(th Thread) []string {
	if IsOwnerlessPrivateWorkstream(th) {
		return nil
	}
	out := make([]string, 0, 1+len(th.EditorUserIDs))
	seen := make(map[string]bool, 1+len(th.EditorUserIDs))
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	add(th.CreatedByUserID)
	for _, id := range th.EditorUserIDs {
		add(id)
	}
	return out
}

// IsWorkstreamMember reports whether userID is one of th's members.
func IsWorkstreamMember(th Thread, userID string) bool {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false
	}
	for _, id := range WorkstreamMemberIDs(th) {
		if id == userID {
			return true
		}
	}
	return false
}

// WorkstreamConfig is a workstream's own settings, kept in BotConfig.Workstream.
type WorkstreamConfig struct {
	// Goal is what the workstream is for: a requirement, a migration, ongoing ownership. It is
	// also the first message the creator sends it.
	Goal string `json:"goal,omitempty"`
	// Template is the template it was created from ("custom" for now).
	Template string `json:"template,omitempty"`
}

// ChatLayout values for BotConfig.ChatLayout: how a captain's conversation is drawn.
const (
	// ChatLayoutTranscript is today's transcript (the default for personal captains).
	ChatLayoutTranscript = ""
	// ChatLayoutChat draws a chat: avatars and names on every message, tool steps shown live and
	// folded once the answer is in (the default for workstreams).
	ChatLayoutChat = "chat"
)

// QueuedMessage is a message a member sent to a workstream while another member's turn was
// running. It waits on the server, visible to every member, and is sent when the turn ends.
type QueuedMessage struct {
	ID           string `json:"id"`
	ThreadID     string `json:"threadId"`
	SenderUserID string `json:"senderUserId"`
	CausedBy     string `json:"-"` // TurnRecord.CausedBy of the turn it becomes
	// CausedVia and CausedDirectly: TurnRecord.
	CausedVia      SignIn           `json:"-"`
	CausedDirectly bool             `json:"-"`
	Message        string           `json:"message"`
	Attachments    []TurnAttachment `json:"attachments,omitempty"`
	Source         *MessageSource   `json:"source,omitempty"`
	Intent         TurnIntent       `json:"intent,omitempty"`
	ReplyTo        *TurnReplyRef    `json:"replyTo,omitempty"`
	CreatedAt      string           `json:"createdAt"`
	// Held: it waits because an operator holds new turns (TON-386), not for another turn.
	Held bool `json:"held,omitempty"`
	// StartError is why it could not start after the hold. It stays until its sender withdraws it.
	StartError string `json:"startError,omitempty"`
	// AfterCut is the turn it waited behind when a server stop or crash cut that turn, and nobody knows
	// whether its agent has ended (TON-374). It starts when a person sends it.
	AfterCut string `json:"afterCut,omitempty"`
	// Waits says what a message in thread_notes waits for (TON-471). Only in the answer to its sender.
	Waits QueuedWaits `json:"waits,omitempty"`
	// Paused: no credits are left, or a spending cap is reached (TON-621). Read live, never stored.
	Paused *WorkPause `json:"paused,omitempty"`
	// PlanMode: it asks for a plan, and is one when its turn starts (TON-535).
	PlanMode bool `json:"planMode,omitempty"`
	// Options are the settings a waiting message was sent with. Server only.
	Options *QueuedTurnOptions `json:"-"`
	// Replaces: TurnRecord.Replaces, of a person's Retry that waits. It is not stored: the turn goes when the message comes.
	Replaces string `json:"-"`
}

// QueuedWaits is what a message waits for that is neither held nor behind a running turn.
type QueuedWaits string

const (
	// QueuedWaitsWindow: a routine message to an idle captain waits a moment for others.
	QueuedWaitsWindow QueuedWaits = "window"
	// QueuedWaitsNextTurn: it is read with the thread's next turn and never starts one.
	QueuedWaitsNextTurn QueuedWaits = "next_turn"
)

// QueuedTurnOptions are the per-send settings of a message that waits.
type QueuedTurnOptions struct {
	Harness      HarnessID   `json:"harness,omitempty"`
	ModelKey     string      `json:"modelKey,omitempty"`
	RouteID      string      `json:"routeId,omitempty"`
	Effort       EffortLevel `json:"effort,omitempty"`
	FastMode     *bool       `json:"fastMode,omitempty"`
	PlanMode     *bool       `json:"planMode,omitempty"`
	PromptPrefix string      `json:"promptPrefix,omitempty"`
	AutoWake     bool        `json:"autoWake,omitempty"`
	// CountsAsWake: the turn it becomes takes one of the captain's automatic wakes, when it starts and not before.
	CountsAsWake bool `json:"countsAsWake,omitempty"`
}

// AsksForPlan reports whether the message was sent as a plan request.
func (o *QueuedTurnOptions) AsksForPlan() bool { return o != nil && o.PlanMode != nil && *o.PlanMode }

// WorkstreamMember is one person in a workstream, for its Members card.
type WorkstreamMember struct {
	UserID    string `json:"userId"`
	Name      string `json:"name"`
	Email     string `json:"email,omitempty"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	// Owner is the workstream's creator.
	Owner bool `json:"owner,omitempty"`
	// LastMessageAt is when they last sent the workstream a message (RFC 3339), if ever.
	LastMessageAt string `json:"lastMessageAt,omitempty"`
}

type WorkstreamTrackingIssue struct {
	ID             string                    `json:"id"`
	Code           string                    `json:"code"`
	Status         IssueStatus               `json:"status"`
	Priority       IssuePriority             `json:"priority"`
	SubIssueCounts *WorkstreamSubIssueCounts `json:"subIssueCounts,omitempty"`
	AssigneeUserID string                    `json:"assigneeUserId,omitempty"`
	CreatorUserID  string                    `json:"creatorUserId,omitempty"`
	ActiveAsk      *IssueAsk                 `json:"activeAsk,omitempty"`
	NeedsYou       bool                      `json:"needsYou,omitempty"`
	PRCount        int                       `json:"prCount,omitempty"`
	UpdatedAt      string                    `json:"updatedAt"`
}

type WorkstreamSubIssueCounts struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// WorkstreamCard is a workstream in lists: its captain card plus who is in it.
type WorkstreamCard struct {
	Issue         *WorkstreamTrackingIssue `json:"issue,omitempty"`
	OutcomesCount int                      `json:"outcomesCount,omitempty"`
	CaptainCard
	Members []WorkstreamMember `json:"members"`
	// Chat is the bound chat group (TON-229 / TON-242); nil when chat connectors are unavailable.
	Chat *WorkstreamChatBinding `json:"chat,omitempty"`
}

// WorkstreamDetail is GET /api/workstreams/{id}.
type WorkstreamDetail struct {
	WorkstreamCard
	Goal string `json:"goal,omitempty"`
	// CanManageMembers: the caller may invite and remove members (the creator, workspace
	// owners and admins).
	CanManageMembers bool `json:"canManageMembers,omitempty"`
	// CloudAvailable: whether Cloud sandboxes are enabled on this server.
	CloudAvailable bool `json:"cloudAvailable"`
}

// WorkstreamChatBinding is the one chat group (Lark now) bound to a workstream (TON-229 seam).
type WorkstreamChatBinding struct {
	// Available: this server can bind a chat group (a chat connector is configured).
	Available bool `json:"available"`
	// Provider is "lark" (later "slack"); empty when nothing is bound.
	Provider string `json:"provider,omitempty"`
	// Name is the bound group's name.
	Name string `json:"name,omitempty"`
	// ConnectorID is the workstream's chat connector id when connected.
	ConnectorID string `json:"connectorId,omitempty"`
	// ExternalChatID is the bound group's platform chat id (e.g. Lark "oc_...").
	ExternalChatID string `json:"externalChatId,omitempty"`
	// BotName is the connected bot's display name on the chat platform.
	BotName string `json:"botName,omitempty"`
	// Status is the connector's status (running | starting | error | disabled | stopped).
	Status string `json:"status,omitempty"`
}

// Error codes of the workstream rules.
const (
	// ErrCodeWorkstreamCloudOnly is retained for legacy callers from when workstreams were Cloud-only.
	ErrCodeWorkstreamCloudOnly = "workstream_cloud_only"
	// ErrCodeWorkstreamNotMember: the caller is not a member of the workstream.
	ErrCodeWorkstreamNotMember = "workstream_not_member"
)

// WorkstreamCloudOnlyMessage is retained for legacy error mapping (ErrWorkstreamCloudOnly).
const WorkstreamCloudOnlyMessage = "This workstream is configured for Cloud and cannot use a device target."

// UsesChatLayout reports whether th is drawn as a chat (avatars, senders): every captain
// (both personal captains and workstreams) uses chat presentation; non-captain threads keep
// the transcript layout.
func UsesChatLayout(th Thread) bool {
	return th.IsCaptain
}
