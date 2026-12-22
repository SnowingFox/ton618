package protocol

// MessageSourceKind says where a turn's prompt or a steer came from when it was not typed by
// the owner. The agent still receives a plain-text header; the UI uses Source to draw the
// message as coming from that origin instead of as the owner's own bubble.
type MessageSourceKind string

const (
	// MessageSourceThread: another agent thread sent it (`ton threads tell`).
	MessageSourceThread MessageSourceKind = "thread"
	// MessageSourceCrewUpdate: the server woke a Captain because crew threads finished.
	MessageSourceCrewUpdate MessageSourceKind = "crew_update"
	// MessageSourceIssueComment: a comment on an issue woke the assigned thread.
	MessageSourceIssueComment MessageSourceKind = "issue_comment"
	// MessageSourceConnector: an inbound Lark or GitHub message delivered to a bot.
	MessageSourceConnector MessageSourceKind = "connector"
	// MessageSourceAutomation: a scheduled (or Run now) automation woke the thread (TON-168).
	MessageSourceAutomation MessageSourceKind = "automation"
	// MessageSourceTimer: a wake-up the agent set for itself with `ton wake` (TON-168).
	MessageSourceTimer MessageSourceKind = "timer"
	// MessageSourceOutcome: a scheduled outcome check woke the captain, or the owner decided on an
	// outcome card (Track goal, budget, complete) (TON-169).
	MessageSourceOutcome MessageSourceKind = "outcome"
	// MessageSourceFlow: flow steps sat idle and ton618 nudged their captain (TON-205). Title
	// holds the flow codes.
	MessageSourceFlow MessageSourceKind = "flow"
	// MessageSourceFlowProposal: a crew thread (ThreadID) proposed a flow change; the captain or the
	// owner decides on it, so it is never routine crew traffic (TON-357).
	MessageSourceFlowProposal MessageSourceKind = "flow_proposal"
)

// CrewReport says whether a crew message to its captain is news for the owner (TON-357).
type CrewReport string

const (
	// CrewReportDone: the crew's work is finished (`ton threads tell --done`), a crew failed, or
	// the captain's last working crew finished. The captain's final message shows in its chat.
	CrewReportDone CrewReport = "done"
	// CrewReportRoutine: questions, progress, review rounds. The captain's turn stays out of its chat.
	CrewReportRoutine CrewReport = "routine"
)

// MessageSourceItem is one crew thread inside a crew_update source.
type MessageSourceItem struct {
	ThreadID    string `json:"threadId"`
	ThreadCode  string `json:"threadCode,omitempty"`
	Title       string `json:"title,omitempty"`
	Status      string `json:"status,omitempty"`
	IssueCode   string `json:"issueCode,omitempty"`
	IssueStatus string `json:"issueStatus,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Summary     string `json:"summary,omitempty"`
	// StackParent / StackBehind: the crew branch is a stacked layer on StackParent and is
	// StackBehind commits behind it (the parent moved; it needs a restack).
	StackParent string `json:"stackParent,omitempty"`
	StackBehind int    `json:"stackBehind,omitempty"`
	// RestackChildren are branches stacked on this crew's branch that are now behind it.
	RestackChildren []string `json:"restackChildren,omitempty"`
}

// MessageSource describes a non-owner origin of a turn prompt or steer. Nil means the owner.
type MessageSource struct {
	Kind MessageSourceKind `json:"kind"`

	// thread: the sending thread. issue_comment / connector reuse Title for the issue title
	// or the conversation location.
	ThreadID   string `json:"threadId,omitempty"`
	ThreadCode string `json:"threadCode,omitempty"`
	Title      string `json:"title,omitempty"`
	IsBot      bool   `json:"isBot,omitempty"`
	// Relation (thread): how the sender relates to the receiving thread, set by the server when
	// it delivers the message. "captain" = the receiving crew's own captain (TON-349: drawn as
	// the captain's chat message there). Empty for anyone else and for messages stored before.
	Relation string `json:"relation,omitempty"`
	// Report (thread from the captain's own crew, crew_update): whether the owner should hear the
	// captain's answer (TON-357). Only the server sets it; empty on anything older and on every
	// other sender.
	Report CrewReport `json:"report,omitempty"`
	// BatchID (with Report done): the crew batch this reports on. The captain's answer is the
	// summary of that batch and of no other.
	BatchID string `json:"batchId,omitempty"`

	// issue_comment
	IssueCode   string `json:"issueCode,omitempty"`
	IssueStatus string `json:"issueStatus,omitempty"`
	Author      string `json:"author,omitempty"`
	AuthorKind  string `json:"authorKind,omitempty"`

	// connector
	Via               string   `json:"via,omitempty"`
	ConversationID    string   `json:"conversationId,omitempty"`
	ExternalMessageID string   `json:"externalMessageId,omitempty"`
	MergedMessageIDs  []string `json:"mergedMessageIds,omitempty"`

	// crew_update
	Items []MessageSourceItem `json:"items,omitempty"`

	// automation / outcome: the automation that fired (outcome checks run through one too).
	AutomationID   string `json:"automationId,omitempty"`
	AutomationName string `json:"automationName,omitempty"`
	RunID          string `json:"runId,omitempty"`
	// TriggerKind: schedule | once | manual | test (automation).
	TriggerKind string `json:"triggerKind,omitempty"`
	// outcome
	OutcomeID string `json:"outcomeId,omitempty"`
	Metric    string `json:"metric,omitempty"`
	// timer / automation / outcome: the wake-up row, when it set it (RFC3339) and the time it
	// was due (RFC3339).
	WakeupID     string `json:"wakeupId,omitempty"`
	SetAt        string `json:"setAt,omitempty"`
	ScheduledFor string `json:"scheduledFor,omitempty"`
}
