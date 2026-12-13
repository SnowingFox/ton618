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

	// issue_comment
	IssueCode   string `json:"issueCode,omitempty"`
	IssueStatus string `json:"issueStatus,omitempty"`
	Author      string `json:"author,omitempty"`
	AuthorKind  string `json:"authorKind,omitempty"`

	// connector
	Via string `json:"via,omitempty"`

	// crew_update
	Items []MessageSourceItem `json:"items,omitempty"`
}
