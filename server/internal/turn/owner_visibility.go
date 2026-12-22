package turn

import (
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// HiddenRoutineCrew is the reason of a captain turn that only handled routine crew traffic.
const HiddenRoutineCrew = "routine_crew"

// deliverableText matches an image, or a fenced block the chat draws as one: a file list, a chart, a
// diagram. Keep it at least as wide as DELIVERABLE_RE in packages/views/thread/transcript-segments.ts.
var deliverableText = regexp.MustCompile("(?im)!\\[|^ {0,3}(?:`{3,}|~{3,})[ \\t]*(?:files|tree|svg|chart|viz|mermaid)\\b")

// hiddenReason decides once, when a captain's turn ends, whether it stays out of the owner's chat
// (TON-357). It returns "" to show the turn. Hiding needs positive evidence for the whole turn: every
// message in it is routine traffic of the captain's own crew, and nothing in it is for the owner.
// Whatever this function doesn't know, it shows.
func hiddenReason(turn protocol.TurnRecord, blocks []protocol.ChatBlock, askedOwner bool) string {
	if turn.Status != protocol.TurnStatusCompleted || turn.ErrorCode != "" || turn.ErrorMessage != "" || askedOwner {
		return ""
	}
	if !isRoutineCrewSource(turn.Source) || len(turn.Attachments) > 0 || turn.Intent != "" || turn.ReplyTo != nil {
		return ""
	}
	for _, b := range blocks {
		switch b.Kind {
		case protocol.BlockKindThinking, protocol.BlockKindTask, protocol.BlockKindDiff:
		case protocol.BlockKindText:
			if deliverableText.MatchString(b.Content) {
				return ""
			}
		case protocol.BlockKindToolCall:
			if b.ToolName == protocol.ActionCardToolName {
				return ""
			}
		case protocol.BlockKindSteer:
			if !isRoutineCrewSource(b.Source) || b.FromPerson || len(b.Attachments) > 0 || len(b.MergedSteerIDs) > 1 || b.Intent != "" || b.ReplyTo != nil {
				return ""
			}
		default: // A question, a plan, an approval, an error, or a kind added later.
			return ""
		}
	}
	return HiddenRoutineCrew
}

// isRoutineCrewSource is true for a message the server itself marked as routine crew traffic, with a
// stored sender. An older server drops the mark, and then the turn shows.
func isRoutineCrewSource(src *protocol.MessageSource) bool {
	if src == nil || src.Report != protocol.CrewReportRoutine {
		return false
	}
	switch src.Kind {
	case protocol.MessageSourceThread:
		return !src.IsBot && strings.TrimSpace(src.ThreadID) != ""
	case protocol.MessageSourceCrewUpdate:
		for _, it := range src.Items {
			if strings.TrimSpace(it.ThreadID) == "" || it.Status == "failed" {
				return false
			}
		}
		return len(src.Items) > 0
	}
	return false
}
