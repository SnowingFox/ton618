package protocol

import "strings"

// FlowState is a flow's lifecycle. Active flows show on the captain Overview; done and
// cancelled flows fold into its "finished" tail.
type FlowState string

const (
	FlowStateActive    FlowState = "active"
	FlowStateDone      FlowState = "done"
	FlowStateCancelled FlowState = "cancelled"
)

// NormalizeFlowState canonicalizes a flow state ("" means active).
func NormalizeFlowState(raw string) FlowState {
	switch s := strings.ToLower(strings.TrimSpace(raw)); s {
	case "", "active", "open":
		return FlowStateActive
	case "done", "closed", "complete", "completed":
		return FlowStateDone
	case "cancelled", "canceled":
		return FlowStateCancelled
	default:
		return FlowState(s)
	}
}

// IsValidFlowState reports whether s is a canonical FlowState.
func IsValidFlowState(s FlowState) bool {
	return s == FlowStateActive || s == FlowStateDone || s == FlowStateCancelled
}

// Step status reuses the issue statuses (needs_you, todo, in_progress, in_review, done,
// cancelled): the same words and glyphs as the issue tracker. A step with no override takes its
// linked issue's status, else its crew thread's state, else todo.

// NormalizeFlowStepStatus canonicalizes a step status override to an IssueStatus; "" and "auto"
// mean no override (derive). Aliases from the CLI and agents fold into the issue vocabulary
// (working → in_progress, review → in_review, blocked/failed → needs_you, skipped → cancelled).
// Unknown values come back lowercased for IsValidFlowStepOverride.
func NormalizeFlowStepStatus(raw string) IssueStatus {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	switch s {
	case "", "auto", "derive", "derived":
		return ""
	case "working", "running", "active", "doing":
		return IssueStatusInProgress
	case "review":
		return IssueStatusInReview
	case "failed", "error", "stuck":
		return IssueStatusNeedsYou
	case "skipped", "skip", "dropped":
		return IssueStatusCancelled
	case "complete", "completed", "finished":
		return IssueStatusDone
	case "pending", "ready", "waiting":
		return IssueStatusTodo
	default:
		return NormalizeIssueStatus(s)
	}
}

// IsValidFlowStepOverride reports whether s may be stored as a manual step status.
func IsValidFlowStepOverride(s IssueStatus) bool { return IsValidIssueStatus(s) }

// FlowStepIssueRef is the linked issue, as much as a step row shows.
type FlowStepIssueRef struct {
	ID                string      `json:"id"`
	Code              string      `json:"code"`
	Title             string      `json:"title"`
	Status            IssueStatus `json:"status"`
	NeedsYou          bool        `json:"needsYou,omitempty"`
	SubIssueCount     int         `json:"subIssueCount,omitempty"`
	SubIssueDoneCount int         `json:"subIssueDoneCount,omitempty"`
	PRCount           int         `json:"prCount,omitempty"`
	// Assignee is the thread the issue is assigned to (the crew on it), so a step's hover can
	// show who works on it even when no thread is linked to the step itself.
	Assignee *FlowStepThreadRef `json:"assignee,omitempty"`
}

// FlowStepThreadRef is the linked thread (usually a crew thread).
type FlowStepThreadRef struct {
	ID             string       `json:"id"`
	Code           string       `json:"code,omitempty"`
	Title          string       `json:"title,omitempty"`
	Status         ThreadStatus `json:"status"`
	ModelKey       string       `json:"modelKey,omitempty"`
	Archived       bool         `json:"archived,omitempty"`
	LastActivityAt string       `json:"lastActivityAt,omitempty"`
}

// FlowStepPR is a pull request reached through the step's issue links.
type FlowStepPR struct {
	Repo   string `json:"repo,omitempty"`
	Number int    `json:"number,omitempty"`
	URL    string `json:"url"`
}

// FlowStep is one node of a flow.
type FlowStep struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Title string `json:"title"`
	// Position keeps a stable order among steps the graph does not order.
	Position int `json:"position"`
	// Status is the effective issue status (override, else derived). Override is the stored value.
	Status   IssueStatus `json:"status"`
	Override IssueStatus `json:"override,omitempty"`
	// Waiting: a todo step whose predecessors are not finished yet (drawn dimmed, like a queued job).
	Waiting bool `json:"waiting,omitempty"`
	// Ready: a gate step (no issue or thread linked, no manual status) whose predecessors are all
	// finished in an active flow, so nothing is left but to start it (TON-350). Never auto-completed.
	Ready bool   `json:"ready,omitempty"`
	Note  string `json:"note,omitempty"`
	// After lists the keys of the steps this one waits on.
	After      []string           `json:"after"`
	Issue      *FlowStepIssueRef  `json:"issue,omitempty"`
	Thread     *FlowStepThreadRef `json:"thread,omitempty"`
	PRs        []FlowStepPR       `json:"prs,omitempty"`
	StartedAt  string             `json:"startedAt,omitempty"`
	FinishedAt string             `json:"finishedAt,omitempty"`
	UpdatedAt  string             `json:"updatedAt"`
	// Idle is set when the step says work is going on (in_progress or needs_you) in an active
	// flow but nothing moved on it, its issue or its crew thread for a while (TON-205). The
	// captain is nudged once per idle window; the UI shows a quiet "idle 14h".
	Idle *FlowStepIdle `json:"idle,omitempty"`
}

// FlowStepIdle says since when a step has been sitting still.
type FlowStepIdle struct {
	// Since is the step's last activity (RFC3339): the step itself, its issue or its crew thread.
	Since string `json:"since"`
	// Released: its crew thread was released (archived) while its issue is still open, so the
	// step counts as idle at once: the work's owner is gone.
	Released bool `json:"released,omitempty"`
	// Quiet: its crew finished its turn and nothing runs, so the shorter window applied (TON-350).
	Quiet bool `json:"quiet,omitempty"`
	// Nudged: ton618 delivered a [flow stale] wake about this idle window to the captain.
	Nudged bool `json:"nudged,omitempty"`
}

// FlowProgress counts steps by issue status (the Flows tab and `ton flows list` show it).
type FlowProgress struct {
	Total      int `json:"total"`
	Done       int `json:"done"`
	Cancelled  int `json:"cancelled,omitempty"`
	InProgress int `json:"inProgress"`
	InReview   int `json:"inReview,omitempty"`
	NeedsYou   int `json:"needsYou"`
	Todo       int `json:"todo"`
}

// FlowRequest is the owner's message a flow answers.
type FlowRequest struct {
	Text       string `json:"text,omitempty"`
	ThreadID   string `json:"threadId,omitempty"`
	ThreadCode string `json:"threadCode,omitempty"`
	// ThreadTitle is set when the request came from an integration conversation thread.
	ThreadTitle string `json:"threadTitle,omitempty"`
	Integration bool   `json:"integration,omitempty"`
	TurnID      string `json:"turnId,omitempty"`
	TurnIndex   int    `json:"turnIndex"`
	At          string `json:"at,omitempty"`
}

// Flow is a captain's plan for one request: steps, the edges between them and their
// live status.
type Flow struct {
	ID          string      `json:"id"`
	WorkspaceID string      `json:"workspaceId,omitempty"`
	CaptainID   string      `json:"captainId"`
	Code        string      `json:"code"`
	Number      int         `json:"number"`
	Title       string      `json:"title"`
	Summary     string      `json:"summary,omitempty"`
	Request     FlowRequest `json:"request"`
	State       FlowState   `json:"state"`
	// Complete is true once every step is done or skipped. ton618 then closes an active flow by
	// itself (TON-350) unless it is an outcome's plan, has pending proposals or was reopened.
	Complete bool `json:"complete,omitempty"`
	// AwaitingClose: every step is finished but a person reopened this flow once, so ton618 never
	// closes it again; only a person (or the captain's `ton flows close`) does. The captain is
	// nudged after the ready window (TON-350 review v5). AwaitingCloseSince is the flow's last
	// step activity (RFC3339).
	AwaitingClose      bool         `json:"awaitingClose,omitempty"`
	AwaitingCloseSince string       `json:"awaitingCloseSince,omitempty"`
	Progress           FlowProgress `json:"progress"`
	Steps              []FlowStep   `json:"steps"`
	// Proposals waiting for the captain (crew and the owner propose; the captain applies).
	Proposals     []FlowProposal `json:"proposals,omitempty"`
	CreatedByKind IssueActorKind `json:"createdByKind,omitempty"`
	CreatedByID   string         `json:"createdById,omitempty"`
	CreatedByName string         `json:"createdByName,omitempty"`
	CreatedAt     string         `json:"createdAt"`
	UpdatedAt     string         `json:"updatedAt"`
	ClosedAt      string         `json:"closedAt,omitempty"`
	// LastActivityAt is the newest of the flow's own update and its linked threads' activity.
	LastActivityAt string `json:"lastActivityAt"`
	// OutcomeCode: this flow is the task plan of that outcome (TON-182). The captain Overview
	// shows its progress on the Outcome row instead of a second Flows entry.
	OutcomeCode string `json:"outcomeCode,omitempty"`
}

// FlowEventKind names an entry of a flow's timeline.
type FlowEventKind string

const (
	FlowEventCreated      FlowEventKind = "created"
	FlowEventRenamed      FlowEventKind = "renamed"
	FlowEventSummary      FlowEventKind = "summary"
	FlowEventStateChanged FlowEventKind = "state_changed"
	FlowEventStepAdded    FlowEventKind = "step_added"
	FlowEventStepRemoved  FlowEventKind = "step_removed"
	FlowEventStepRenamed  FlowEventKind = "step_renamed"
	FlowEventStepStatus   FlowEventKind = "step_status"
	FlowEventStepNote     FlowEventKind = "step_note"
	FlowEventStepLinked   FlowEventKind = "step_linked"
	FlowEventStepDeps     FlowEventKind = "step_deps"
	FlowEventProposed     FlowEventKind = "proposal_created"
	FlowEventAccepted     FlowEventKind = "proposal_accepted"
	FlowEventDeclined     FlowEventKind = "proposal_declined"
)

// FlowEventStepIdle: ton618 nudged the captain about an idle step (one per idle window, TON-205).
const FlowEventStepIdle FlowEventKind = "step_idle"

// TON-350: ton618 keeps a flow current when its work lands.
const (
	// FlowEventStepUnpinned: the step's linked issue closed, so ton618 dropped its open manual
	// status (From) and the step follows its links again; To names the issue ("TON-9 done").
	FlowEventStepUnpinned FlowEventKind = "step_unpinned"
	// FlowEventAutoClosed: every step was done or cancelled, so ton618 closed the flow.
	FlowEventAutoClosed FlowEventKind = "auto_closed"
	// FlowEventCloseNudge: ton618 asked the captain to close a finished flow a person reopened
	// (one per idle window; From is "claimed" until the wake is out, then "delivered").
	FlowEventCloseNudge FlowEventKind = "close_nudge"
)

// FlowProposalState is a proposal's lifecycle.
type FlowProposalState string

const (
	FlowProposalPending  FlowProposalState = "pending"
	FlowProposalAccepted FlowProposalState = "accepted"
	FlowProposalDeclined FlowProposalState = "declined"
)

// FlowProposal is a change to a flow that crew (or the owner) asked for. Only the captain (or
// the owner) applies it: accepting applies Spec when present, then marks it accepted.
type FlowProposal struct {
	ID      string `json:"id"`
	FlowID  string `json:"flowId"`
	Kind    string `json:"kind"` // add_step | split_step | reorder | drop_step | other
	Summary string `json:"summary"`
	Detail  string `json:"detail,omitempty"`
	// StepKey is the step the proposal is about, when it is about one.
	StepKey        string                `json:"stepKey,omitempty"`
	Spec           *ApplyFlowSpecRequest `json:"spec,omitempty"`
	State          FlowProposalState     `json:"state"`
	FromKind       IssueActorKind        `json:"fromKind"`
	FromID         string                `json:"fromId,omitempty"`
	FromName       string                `json:"fromName,omitempty"`
	FromThreadCode string                `json:"fromThreadCode,omitempty"`
	DecidedByName  string                `json:"decidedByName,omitempty"`
	CreatedAt      string                `json:"createdAt"`
	DecidedAt      string                `json:"decidedAt,omitempty"`
}

// CreateFlowProposalRequest is POST /api/flows/{id}/proposals.
type CreateFlowProposalRequest struct {
	Kind    string                `json:"kind,omitempty"`
	Summary string                `json:"summary"`
	Detail  string                `json:"detail,omitempty"`
	StepKey string                `json:"stepKey,omitempty"`
	Spec    *ApplyFlowSpecRequest `json:"spec,omitempty"`
}

// FlowEvent is one entry of a flow's timeline.
type FlowEvent struct {
	ID        string         `json:"id"`
	FlowID    string         `json:"flowId"`
	Kind      FlowEventKind  `json:"kind"`
	ActorKind IssueActorKind `json:"actorKind"`
	ActorID   string         `json:"actorId,omitempty"`
	ActorName string         `json:"actorName,omitempty"`
	StepKey   string         `json:"stepKey,omitempty"`
	From      string         `json:"from,omitempty"`
	To        string         `json:"to,omitempty"`
	CreatedAt string         `json:"createdAt"`
}

// FlowDetail is GET /api/flows/{id}: the flow and its timeline (oldest first).
type FlowDetail struct {
	Flow   Flow        `json:"flow"`
	Events []FlowEvent `json:"events"`
}

// FlowStepSpec declares one step in a create or apply request. Issue and Thread take an id or
// code; "" leaves an existing link alone and "-" clears it (apply only).
type FlowStepSpec struct {
	Key    string   `json:"key"`
	Title  string   `json:"title,omitempty"`
	After  []string `json:"after,omitempty"`
	Status string   `json:"status,omitempty"`
	Note   string   `json:"note,omitempty"`
	Issue  string   `json:"issue,omitempty"`
	Thread string   `json:"thread,omitempty"`
}

// CreateFlowRequest is POST /api/flows. Request text, thread and turn default to the
// captain's latest owner message when the caller is the captain (or its crew).
type CreateFlowRequest struct {
	CaptainID     string         `json:"captainId,omitempty"`
	Title         string         `json:"title"`
	Summary       string         `json:"summary,omitempty"`
	Request       string         `json:"request,omitempty"`
	RequestThread string         `json:"requestThread,omitempty"`
	Steps         []FlowStepSpec `json:"steps,omitempty"`
}

// ApplyFlowSpecRequest is PUT /api/flows/{id}/spec: steps are upserted by key; with Prune,
// steps missing from the spec are removed. Edges of every listed step are replaced by its
// After list (an omitted After keeps that step's edges).
type ApplyFlowSpecRequest struct {
	Title   *string        `json:"title,omitempty"`
	Summary *string        `json:"summary,omitempty"`
	Steps   []FlowStepSpec `json:"steps"`
	Prune   bool           `json:"prune,omitempty"`
}

// UpdateFlowRequest is PATCH /api/flows/{id}.
type UpdateFlowRequest struct {
	Title   *string `json:"title,omitempty"`
	Summary *string `json:"summary,omitempty"`
	State   *string `json:"state,omitempty"`
}

// UpdateFlowStepRequest is PATCH /api/flows/{id}/steps/{key}. Issue/Thread take an id or code;
// "" clears the link. Status "" or "auto" clears the override. After replaces predecessors.
type UpdateFlowStepRequest struct {
	Title  *string   `json:"title,omitempty"`
	Status *string   `json:"status,omitempty"`
	Note   *string   `json:"note,omitempty"`
	Issue  *string   `json:"issue,omitempty"`
	Thread *string   `json:"thread,omitempty"`
	After  *[]string `json:"after,omitempty"`
	// Before lists steps that should now wait on this one (insert into an existing chain).
	Before []string `json:"before,omitempty"`
}

// AddFlowStepRequest is POST /api/flows/{id}/steps.
type AddFlowStepRequest struct {
	FlowStepSpec
	Before []string `json:"before,omitempty"`
}
