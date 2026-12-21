package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// recordCaptainCrewReply notes in the captain's live turn what it told one of its crew threads
// (TON-349): a `ton threads tell`, or an answer, approval or plan decision the captain made on
// the crew's behalf. Only when the calling agent thread is a captain and target is its crew;
// anyone else (a person, a crew thread, another captain) records nothing.
func (s *Server) recordCaptainCrewReply(r *http.Request, target protocol.Thread, via, text string) {
	if s.coordinator == nil || target.IsCaptain || strings.TrimSpace(target.CaptainID) == "" {
		return
	}
	sender, isAgent := s.steerAgentThread(r)
	if !isAgent || !sender.IsCaptain || sender.ID != target.CaptainID {
		return
	}
	s.coordinator.RecordCrewReply(r.Context(), sender.ID, turn.CrewReply{
		ThreadID:   target.ID,
		ThreadCode: target.Code,
		Title:      target.Title,
		Via:        via,
		Text:       text,
	})
}

// recordCaptainCrewDecision is recordCaptainCrewReply for the gate handlers: it loads the
// target thread (the handler already checked access) and words the decision.
func (s *Server) recordCaptainCrewDecision(r *http.Request, threadID, via, text string) {
	if s.db == nil {
		return
	}
	target, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		return
	}
	s.recordCaptainCrewReply(r, target, via, text)
}

// crewAnswerText words a captain's answer to a crew question for the captain chat:
// "Skipped", or each answer on its own line in question order.
func crewAnswerText(answers protocol.QuestionAnswers, skipped bool) string {
	if skipped {
		return "Skipped the question"
	}
	keys := make([]string, 0, len(answers))
	for k := range answers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if v := answerValueText(answers[k]); v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return "Answered the question"
	}
	return strings.Join(parts, "\n")
}

func answerValueText(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case []any:
		var out []string
		for _, item := range t {
			if s := answerValueText(item); s != "" {
				out = append(out, s)
			}
		}
		return strings.Join(out, ", ")
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// crewApprovalText words a captain's approval decision for the captain chat.
func crewApprovalText(decision protocol.ApprovalDecision) string {
	switch decision {
	case protocol.ApprovalDecisionApprove:
		return "Approved"
	case protocol.ApprovalDecisionApproveForSession:
		return "Approved for this session"
	case protocol.ApprovalDecisionDeny:
		return "Denied"
	}
	return string(decision)
}

// crewPlanText words a captain's plan decision for the captain chat (with its feedback).
func crewPlanText(decision protocol.PlanDecision, feedback string) string {
	head := "Decided the plan"
	switch decision {
	case protocol.PlanDecisionApprove:
		head = "Approved the plan"
	case protocol.PlanDecisionEditAndApprove:
		head = "Edited and approved the plan"
	case protocol.PlanDecisionRequestChanges:
		head = "Asked for changes to the plan"
	}
	if fb := strings.TrimSpace(feedback); fb != "" {
		return head + ": " + fb
	}
	return head
}

// briefSource is the sender of a new thread's first message when a captain's turn created it
// (its crew brief, TON-349): drawn in the new thread as the captain's chat message, never as the
// owner's. Nil for a person, and for other agents: their briefs stay full text, not a folded row.
func (s *Server) briefSource(r *http.Request) *protocol.MessageSource {
	agent, isAgent := s.steerAgentThread(r)
	if !isAgent || !agent.IsCaptain {
		return nil
	}
	return agentThreadSource(agent)
}
