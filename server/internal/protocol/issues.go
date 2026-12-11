package protocol

import "strings"

// IssueStatus represents the workflow state of a native issue.
type IssueStatus string

const (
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
	case IssueStatusTodo, IssueStatusInProgress, IssueStatusInReview, IssueStatusDone, IssueStatusCancelled:
		return true
	default:
		return false
	}
}

// IssuePriority represents the urgency/priority level of a native issue.
type IssuePriority string

const (
	IssuePriorityNone   IssuePriority = "none"
	IssuePriorityLow    IssuePriority = "low"
	IssuePriorityMedium IssuePriority = "medium"
	IssuePriorityHigh   IssuePriority = "high"
	IssuePriorityUrgent IssuePriority = "urgent"
)

// NormalizeIssuePriority canonicalizes raw priority strings. Empty input defaults to
// IssuePriorityNone; unknown non-empty values are returned lowercased for validation.
func NormalizeIssuePriority(raw string) IssuePriority {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "none":
		return IssuePriorityNone
	case "low":
		return IssuePriorityLow
	case "medium", "med":
		return IssuePriorityMedium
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
	case IssuePriorityNone, IssuePriorityLow, IssuePriorityMedium, IssuePriorityHigh, IssuePriorityUrgent:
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
	ID                string        `json:"id"`
	WorkspaceID       string        `json:"workspaceId,omitempty"`
	ProjectID         string        `json:"projectId,omitempty"`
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
	SubIssueCount     int           `json:"subIssueCount,omitempty"`
	SubIssueDoneCount int           `json:"subIssueDoneCount,omitempty"`
	Links             []IssueLink   `json:"links,omitempty"`
	CreatedAt         string        `json:"createdAt"`
	UpdatedAt         string        `json:"updatedAt"`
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

// IssueDetail returns an issue alongside its links, comments, and direct sub-issues.
type IssueDetail struct {
	Issue     Issue          `json:"issue"`
	Links     []IssueLink    `json:"links"`
	Comments  []IssueComment `json:"comments"`
	SubIssues []Issue        `json:"subIssues"`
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
