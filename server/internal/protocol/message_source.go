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
	// MessageSourceRestart: a server restart cut the turn before, and the thread goes on (TON-374).
	MessageSourceRestart MessageSourceKind = "restart"
	// MessageSourcePullRequest: the server saw something on the thread's own pull request (TON-472). Title is
	// owner/name#number; the UpdateID of its items are the facts it tells.
	MessageSourcePullRequest MessageSourceKind = "pull_request"
)

// ServerText names a reminder whose whole text the server made: nothing in it was written by a person, by an agent or on
// another site. It is set only where that text is made, and the empty value is every other message.
type ServerText string

// ServerTextBudget: the budget of an outcome is used up. Its code and two amounts.
const ServerTextBudget ServerText = "outcome_budget"

// CrewReport says whether a crew message to its captain is news for the owner (TON-357).
type CrewReport string

const (
	// CrewReportDone: a job is finished (`ton threads tell --done`), a crew stopped because it failed, or
	// no crew works any more. The captain's final message may show in its chat.
	CrewReportDone CrewReport = "done"
	// CrewReportRoutine: everything else between a crew and its captain. It stays out of the chat.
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
	// UpdateID is the crew turn whose stored update (crew_updates) this item delivers.
	UpdateID string `json:"updateId,omitempty"`
	// TurnID is the crew turn that a question, an approval or a plan comes from: it still runs, so it has no update.
	TurnID string `json:"turnId,omitempty"`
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
	// TurnID (thread): the sender's turn that sent it. It leads a crew to what a person wrote there (TON-428).
	TurnID string `json:"turnId,omitempty"`
	// NoReply (thread): a one-way message (`ton threads tell --no-reply`). It never started a turn.
	NoReply bool `json:"noReply,omitempty"`
	// Report: set by the server on a message from the captain's own crew (thread, crew_update) and on a reminder
	// the captain set for itself (timer: routine). Empty means that it can't tell: a question or a plan, a
	// reminder of anybody else, an older message, any other sender.
	Report CrewReport `json:"report,omitempty"`

	// ServerText: see there.
	ServerText ServerText `json:"serverText,omitempty"`
	// NoOthers: the server has looked, and nobody but the person who caused the message can have chosen a name in it, of a
	// thread or a branch. Without it somebody may have (turn.noOthersNames).
	NoOthers bool `json:"noOthers,omitempty"`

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

	// crew_update: the crew threads. issue_comment: the issues, when one submission of a person
	// answered several (TON-387); IssueCode, IssueStatus and Title are then empty.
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
	// restart: the turn it goes on with.
	CutTurnID string `json:"cutTurnId,omitempty"`
}

// FromPerson: a person wrote the message, here or in a connected chat.
func (s *MessageSource) FromPerson() bool {
	return s == nil || s.Kind == "" || s.Kind == MessageSourceConnector
}
