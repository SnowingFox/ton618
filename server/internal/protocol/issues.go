package protocol

import (
	"encoding/json"
	"strings"
)

// IssueStatus represents the workflow state of a native issue.
type IssueStatus string

const (
	// IssueStatusNeedsYou marks an issue that is waiting on its owner (a decision, an
	// approval or access). Issues also read as needing you while their assigned crew
	// thread waits on the owner; see Issue.NeedsYou.
	IssueStatusNeedsYou   IssueStatus = "needs_you"
	IssueStatusTodo       IssueStatus = "todo"
	IssueStatusInProgress IssueStatus = "in_progress"
	IssueStatusInReview   IssueStatus = "in_review"
	IssueStatusDone       IssueStatus = "done"
	IssueStatusCancelled  IssueStatus = "cancelled"
)

// NormalizeIssueStatus canonicalizes raw issue status strings (whitespace, casing,
// hyphens/spaces, and common spelling variants). Empty input defaults to IssueStatusTodo;
// unknown non-empty values are returned lowercased so callers can validate with IsValidIssueStatus.
func NormalizeIssueStatus(raw string) IssueStatus {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	switch s {
	case "needs_you", "needsyou", "needs_user", "blocked":
		return IssueStatusNeedsYou
	case "", "todo":
		return IssueStatusTodo
	case "in_progress", "inprogress":
		return IssueStatusInProgress
	case "in_review", "inreview":
		return IssueStatusInReview
	case "done":
		return IssueStatusDone
	case "cancelled", "canceled":
		return IssueStatusCancelled
	default:
		return IssueStatus(s)
	}
}

// IsValidIssueStatus reports whether s is one of the canonical IssueStatus values.
func IsValidIssueStatus(s IssueStatus) bool {
	switch s {
	case IssueStatusNeedsYou, IssueStatusTodo, IssueStatusInProgress, IssueStatusInReview, IssueStatusDone, IssueStatusCancelled:
		return true
	default:
		return false
	}
}

// IssuePriority represents the urgency/priority level of a native issue.
type IssuePriority string

const (
	IssuePriorityUrgent IssuePriority = "urgent"
	IssuePriorityHigh   IssuePriority = "high"
	IssuePriorityNormal IssuePriority = "normal"
	IssuePriorityLow    IssuePriority = "low"
)

// NormalizeIssuePriority canonicalizes raw priority strings. Empty input and the legacy
// "none"/"medium" values fold into IssuePriorityNormal; unknown non-empty values are
// returned lowercased for validation.
func NormalizeIssuePriority(raw string) IssuePriority {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "none", "normal", "medium", "med":
		return IssuePriorityNormal
	case "low":
		return IssuePriorityLow
	case "high":
		return IssuePriorityHigh
	case "urgent":
		return IssuePriorityUrgent
	default:
		return IssuePriority(s)
	}
}

// IsValidIssuePriority reports whether p is one of the canonical IssuePriority values.
func IsValidIssuePriority(p IssuePriority) bool {
	switch p {
	case IssuePriorityUrgent, IssuePriorityHigh, IssuePriorityNormal, IssuePriorityLow:
		return true
	default:
		return false
	}
}

// IssueLinkKind identifies what an IssueLink attaches to an issue.
type IssueLinkKind string

const (
	IssueLinkThread IssueLinkKind = "thread"
	IssueLinkPR     IssueLinkKind = "pr"
)

// Issue represents a native tracked issue inside a workspace/project.
type Issue struct {
	WorkstreamID      string        `json:"workstreamId,omitempty"` // Only on a Workstream's primary tracking issue.
	ID                string        `json:"id"`
	WorkspaceID       string        `json:"workspaceId,omitempty"`
	ProjectID         string        `json:"projectId,omitempty"`
	ProjectOnlyUserID string        `json:"-"` // Project.OnlyUserID of ProjectID, read with the issue.
	CaptainID         string        `json:"captainId,omitempty"`
	Code              string        `json:"code"`
	Number            int           `json:"number"`
	Title             string        `json:"title"`
	Description       string        `json:"description,omitempty"`
	Status            IssueStatus   `json:"status"`
	Priority          IssuePriority `json:"priority"`
	ParentIssueID     string        `json:"parentIssueId,omitempty"`
	AssignedThreadID  string        `json:"assignedThreadId,omitempty"`
	Labels            []string      `json:"labels,omitempty"`
	GitHubIssueURL    string        `json:"githubIssueUrl,omitempty"`
	GitHubIssueNumber int           `json:"githubIssueNumber,omitempty"`
	// DueAt is the RFC3339 due time ("" when unset).
	DueAt             string `json:"dueAt,omitempty"`
	SubIssueCount     int    `json:"subIssueCount,omitempty"`
	SubIssueDoneCount int    `json:"subIssueDoneCount,omitempty"`
	// NeedsYou is derived: the status is needs_you, or the issue is open and its assigned
	// thread is waiting on the owner (awaiting approval, a question or a plan decision).
	NeedsYou bool `json:"needsYou,omitempty"`
	// ActiveAsk is the pending structured "Needs you" question on this issue (or a fallback
	// synthesized from the latest captain/crew comment for legacy needs_you issues).
	ActiveAsk *IssueAsk `json:"activeAsk,omitempty"`
	// PRCount is the number of pull request links on the issue.
	PRCount   int         `json:"prCount,omitempty"`
	Links     []IssueLink `json:"links,omitempty"`
	CreatedAt string      `json:"createdAt"`
	UpdatedAt string      `json:"updatedAt"`
}

// IssueAskOption is one selectable choice on an IssueAsk (mirrors QuestionOption).
type IssueAskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// UnmarshalJSON accepts either a bare label string ("Cloudflare R2") or an object
// ({"label":"Cloudflare R2","description":"..."}).
func (o *IssueAskOption) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, `"`) {
		var label string
		if err := json.Unmarshal(data, &label); err != nil {
			return err
		}
		o.Label = label
		o.Description = ""
		return nil
	}
	type alias IssueAskOption
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*o = IssueAskOption(raw)
	return nil
}

// IssueAskStatus is the lifecycle state of an IssueAsk.
type IssueAskStatus string

const (
	IssueAskPending    IssueAskStatus = "pending"
	IssueAskAnswered   IssueAskStatus = "answered"
	IssueAskSuperseded IssueAskStatus = "superseded"
	IssueAskDismissed  IssueAskStatus = "dismissed"
)

// IssueAsk is a structured "Needs you" question on an issue (TON-244).
type IssueAsk struct {
	ID             string           `json:"id,omitempty"`
	IssueID        string           `json:"issueId"`
	Question       string           `json:"question"`
	Context        string           `json:"context,omitempty"`
	Options        []IssueAskOption `json:"options,omitempty"`
	AllowOther     bool             `json:"allowOther"`
	For            string           `json:"for,omitempty"`
	Status         IssueAskStatus   `json:"status"`
	PreviousStatus IssueStatus      `json:"previousStatus,omitempty"`
	AskedByKind    IssueActorKind   `json:"askedByKind,omitempty"`
	AskedByID      string           `json:"askedById,omitempty"`
	AskedByName    string           `json:"askedByName,omitempty"`
	Answer         string           `json:"answer,omitempty"`
	AnsweredByID   string           `json:"answeredById,omitempty"`
	AnsweredByName string           `json:"answeredByName,omitempty"`
	AnsweredAt     string           `json:"answeredAt,omitempty"`
	// Legacy is true when synthesized from the newest captain/crew comment on a needs_you
	// issue that has no structured ask row, posted since it last left needs_you.
	Legacy    bool   `json:"legacy,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// IssueLink connects an issue to a thread or pull request.
type IssueLink struct {
	ID           string        `json:"id"`
	IssueID      string        `json:"issueId"`
	Kind         IssueLinkKind `json:"kind"`
	ThreadID     string        `json:"threadId,omitempty"`
	ThreadCode   string        `json:"threadCode,omitempty"`
	ThreadTitle  string        `json:"threadTitle,omitempty"`
	ThreadStatus string        `json:"threadStatus,omitempty"`
	Repo         string        `json:"repo,omitempty"`
	PRNumber     int           `json:"prNumber,omitempty"`
	PRURL        string        `json:"prUrl,omitempty"`
	CreatedAt    string        `json:"createdAt"`
}

// IssueComment is a comment posted on an issue by a user, thread, or bot.
type IssueComment struct {
	ID         string `json:"id"`
	IssueID    string `json:"issueId"`
	AuthorKind string `json:"authorKind"` // "user" | "thread" | "bot"
	AuthorID   string `json:"authorId,omitempty"`
	AuthorName string `json:"authorName,omitempty"`
	Body       string `json:"body"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// IssueDetail returns an issue alongside its links, comments, direct sub-issues and
// activity timeline (newest 200 events, oldest first).
type IssueDetail struct {
	Issue     Issue          `json:"issue"`
	Links     []IssueLink    `json:"links"`
	Comments  []IssueComment `json:"comments"`
	SubIssues []Issue        `json:"subIssues"`
	Events    []IssueEvent   `json:"events"`
	// CanAnswer reports whether the caller may answer a pending ask on this issue.
	CanAnswer *bool `json:"canAnswer,omitempty"`
}

// IssueEventKind names one entry in an issue's activity timeline.
type IssueEventKind string

const (
	IssueEventCreated           IssueEventKind = "created"
	IssueEventStatusChanged     IssueEventKind = "status_changed"
	IssueEventPriorityChanged   IssueEventKind = "priority_changed"
	IssueEventAssigneeChanged   IssueEventKind = "assignee_changed"
	IssueEventTitleChanged      IssueEventKind = "title_changed"
	IssueEventDescriptionEdited IssueEventKind = "description_edited"
	IssueEventDueChanged        IssueEventKind = "due_changed"
	IssueEventLabelsChanged     IssueEventKind = "labels_changed"
	IssueEventParentSet         IssueEventKind = "parent_set"
	IssueEventSubIssueAdded     IssueEventKind = "sub_issue_added"
	IssueEventSubIssueRemoved   IssueEventKind = "sub_issue_removed"
	IssueEventLinked            IssueEventKind = "linked"
	IssueEventUnlinked          IssueEventKind = "unlinked"
	IssueEventCommented         IssueEventKind = "commented"
	IssueEventAsked             IssueEventKind = "asked"
	IssueEventAnswered          IssueEventKind = "answered"
	IssueEventSkipped           IssueEventKind = "skipped" // a person gave up on the pending ask
)

// IssueActorKind identifies who made an issue change.
type IssueActorKind string

const (
	IssueActorUser   IssueActorKind = "user"
	IssueActorThread IssueActorKind = "thread"
	IssueActorBot    IssueActorKind = "bot"
	IssueActorSystem IssueActorKind = "system"
)

// IssueEvent is one entry in an issue's activity timeline. From/To carry the old and new
// value for field changes (status, priority, title, due date, assignee thread id, parent
// issue code); Data carries display context such as thread code/title or the linked PR.
type IssueEvent struct {
	ID        string         `json:"id"`
	IssueID   string         `json:"issueId"`
	Kind      IssueEventKind `json:"kind"`
	ActorKind IssueActorKind `json:"actorKind"`
	ActorID   string         `json:"actorId,omitempty"`
	ActorName string         `json:"actorName,omitempty"`
	From      string         `json:"from,omitempty"`
	To        string         `json:"to,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	CommentID string         `json:"commentId,omitempty"`
	CreatedAt string         `json:"createdAt"`
}

// GitHubIssueSummary describes an upstream GitHub issue fetched for import/sync.
type GitHubIssueSummary struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	State     string   `json:"state"`
	Labels    []string `json:"labels,omitempty"`
	Body      string   `json:"body,omitempty"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}
