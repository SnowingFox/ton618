package db

import "github.com/SnowingFox/ton618/server/internal/protocol"

// Workstream tracking issue status lifecycle (TON-342). The tracking issue used to take its
// status once, at creation, and never follow the room. NextWorkstreamIssueStatus is the one
// rule that moves it; SyncWorkstreamIssueStatus applies it idempotently from current state.
//
// Automation only moves forward and never overrides a person:
//   - todo → in_progress once work has started (a turn, a message, a waiting state); a person
//     who chose todo keeps it until a turn starts after their choice;
//   - in_progress → in_review when a PR is linked to review and the room and its crew are idle,
//     unless a person chose in_progress;
//   - archive moves an open status to cancelled; restore returns the status from before;
//   - done, cancelled and needs_you are never changed by automation (asks own needs_you).
//
// A person's choice is their latest explicit status pick (not an ask answer, which only
// restores from needs_you). It survives asks and archive cycles until someone picks again.

// Reasons recorded on automatic status_changed events (data.reason).
const (
	WorkstreamStatusReasonStarted  = "started"
	WorkstreamStatusReasonReview   = "review"
	WorkstreamStatusReasonArchived = "archived"
	WorkstreamStatusReasonRestored = "restored"
)

// WorkstreamIssueFacts is the state the status rule reads.
type WorkstreamIssueFacts struct {
	Status   protocol.IssueStatus
	Archived bool
	// Started: the room has run a turn, has messages, or it or its crew is running/waiting.
	Started bool
	// Busy: the room or any of its live crew is running or waiting on a person.
	Busy bool
	// HasReview: a PR is linked to the tracking issue or to an open issue the room owns.
	HasReview bool
	// HeldTodo: a person's latest choice is todo and no turn has started since.
	HeldTodo bool
	// HeldInProgress: a person's latest choice is in_progress. Automation leaves it there.
	HeldInProgress bool
	// ArchivedFrom is the status before the automatic archive when the current cancelled
	// came from archiving (empty otherwise).
	ArchivedFrom protocol.IssueStatus
}

// NextWorkstreamIssueStatus returns the status the tracking issue should have and the reason,
// or ("", "") when it should stay as it is.
func NextWorkstreamIssueStatus(f WorkstreamIssueFacts) (protocol.IssueStatus, string) {
	cur := f.Status
	if f.Archived {
		if isClosedIssueStatus(cur) {
			return "", ""
		}
		return protocol.IssueStatusCancelled, WorkstreamStatusReasonArchived
	}
	if cur == protocol.IssueStatusCancelled && f.ArchivedFrom != "" {
		restored := f.ArchivedFrom
		if restored == protocol.IssueStatusNeedsYou || !protocol.IsValidIssueStatus(restored) || isClosedIssueStatus(restored) {
			// The archive dismissed the ask, so there is nothing left to wait on.
			restored = protocol.IssueStatusTodo
		}
		if next, _ := advanceWorkstreamIssueStatus(restored, f); next != "" {
			restored = next
		}
		return restored, WorkstreamStatusReasonRestored
	}
	return advanceWorkstreamIssueStatus(cur, f)
}

func advanceWorkstreamIssueStatus(cur protocol.IssueStatus, f WorkstreamIssueFacts) (protocol.IssueStatus, string) {
	switch cur {
	case protocol.IssueStatusTodo:
		if !f.Started || f.HeldTodo {
			return "", ""
		}
		if f.HasReview && !f.Busy && !f.HeldInProgress {
			return protocol.IssueStatusInReview, WorkstreamStatusReasonReview
		}
		return protocol.IssueStatusInProgress, WorkstreamStatusReasonStarted
	case protocol.IssueStatusInProgress:
		if f.HasReview && !f.Busy && !f.HeldInProgress {
			return protocol.IssueStatusInReview, WorkstreamStatusReasonReview
		}
	}
	return "", ""
}

// workstreamReviewDecides reports whether the PR check can change the outcome: only an
// unheld todo/in_progress with work started and nobody busy can move to review.
func workstreamReviewDecides(f WorkstreamIssueFacts) bool {
	if f.Archived || f.Busy || f.HeldInProgress {
		return false
	}
	switch f.Status {
	case protocol.IssueStatusTodo:
		return f.Started && !f.HeldTodo
	case protocol.IssueStatusInProgress:
		return true
	case protocol.IssueStatusCancelled:
		return f.ArchivedFrom != "" && f.Started
	}
	return false
}
