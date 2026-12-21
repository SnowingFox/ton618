package db

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestNextWorkstreamIssueStatus(t *testing.T) {
	const (
		todo      = protocol.IssueStatusTodo
		progress  = protocol.IssueStatusInProgress
		review    = protocol.IssueStatusInReview
		needsYou  = protocol.IssueStatusNeedsYou
		done      = protocol.IssueStatusDone
		cancelled = protocol.IssueStatusCancelled
	)
	cases := []struct {
		name   string
		facts  WorkstreamIssueFacts
		want   protocol.IssueStatus
		reason string
	}{
		{"new room stays todo", WorkstreamIssueFacts{Status: todo}, "", ""},
		{"first turn starts work", WorkstreamIssueFacts{Status: todo, Started: true, Busy: true}, progress, WorkstreamStatusReasonStarted},
		{"started idle without PR", WorkstreamIssueFacts{Status: todo, Started: true}, progress, WorkstreamStatusReasonStarted},
		{"legacy room with PR goes to review", WorkstreamIssueFacts{Status: todo, Started: true, HasReview: true}, review, WorkstreamStatusReasonReview},
		{"person's todo holds until next turn", WorkstreamIssueFacts{Status: todo, Started: true, HeldTodo: true}, "", ""},
		{"busy room stays in progress", WorkstreamIssueFacts{Status: progress, Started: true, Busy: true, HasReview: true}, "", ""},
		{"idle with PR moves to review", WorkstreamIssueFacts{Status: progress, Started: true, HasReview: true}, review, WorkstreamStatusReasonReview},
		{"idle without PR stays", WorkstreamIssueFacts{Status: progress, Started: true}, "", ""},
		{"person's in progress holds", WorkstreamIssueFacts{Status: progress, Started: true, HasReview: true, HeldInProgress: true}, "", ""},
		{"review never moves back", WorkstreamIssueFacts{Status: review, Started: true, Busy: true}, "", ""},
		{"needs you stays", WorkstreamIssueFacts{Status: needsYou, Started: true, HasReview: true}, "", ""},
		{"done stays", WorkstreamIssueFacts{Status: done, Started: true, Busy: true}, "", ""},
		{"human cancel stays", WorkstreamIssueFacts{Status: cancelled, Started: true, Busy: true}, "", ""},
		{"archive cancels open", WorkstreamIssueFacts{Status: progress, Archived: true}, cancelled, WorkstreamStatusReasonArchived},
		{"archive cancels needs you", WorkstreamIssueFacts{Status: needsYou, Archived: true}, cancelled, WorkstreamStatusReasonArchived},
		{"archive keeps done", WorkstreamIssueFacts{Status: done, Archived: true}, "", ""},
		{"archive keeps cancelled", WorkstreamIssueFacts{Status: cancelled, Archived: true}, "", ""},
		{"restore returns review", WorkstreamIssueFacts{Status: cancelled, ArchivedFrom: review, Started: true}, review, WorkstreamStatusReasonRestored},
		{"restore returns todo", WorkstreamIssueFacts{Status: cancelled, ArchivedFrom: todo}, todo, WorkstreamStatusReasonRestored},
		{"restore of needs you resumes work", WorkstreamIssueFacts{Status: cancelled, ArchivedFrom: needsYou, Started: true}, progress, WorkstreamStatusReasonRestored},
		{"restore advances with PR", WorkstreamIssueFacts{Status: cancelled, ArchivedFrom: progress, Started: true, HasReview: true}, review, WorkstreamStatusReasonRestored},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := NextWorkstreamIssueStatus(tc.facts)
			if got != tc.want || reason != tc.reason {
				t.Fatalf("got (%q, %q), want (%q, %q)", got, reason, tc.want, tc.reason)
			}
		})
	}
}
