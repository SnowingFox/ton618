package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// recordCaptainCrewReply notes in the captain's live turn that it answered one of its crew
// threads (TON-349). Only when the calling agent thread is a captain and target is its own crew;
// anyone else (a person, a crew thread, another captain) records nothing. The record holds ids
// only (turn.CrewReply): the text stays in the crew thread.
func (s *Server) recordCaptainCrewReply(r *http.Request, target protocol.Thread, via string, res *turn.SendResult) {
	if s.coordinator == nil || target.IsCaptain || strings.TrimSpace(target.CaptainID) == "" {
		return
	}
	sender, isAgent := s.steerAgentThread(r)
	if !isAgent || !sender.IsCaptain || sender.ID != target.CaptainID {
		return
	}
	reply := turn.CrewReply{ThreadID: target.ID, Via: via}
	if res != nil && res.Turn != nil {
		reply.TurnID = res.Turn.ID
	}
	if res != nil && res.Steer != nil {
		reply.TurnID, reply.SteerID = res.Steer.TurnID, res.Steer.SteerID
	}
	s.coordinator.RecordCrewReply(r.Context(), sender.ID, reply)
}

// recordCaptainCrewDecision is recordCaptainCrewReply for the gate handlers (answer, approve,
// plan): it loads the target thread (the handler already checked access).
func (s *Server) recordCaptainCrewDecision(r *http.Request, threadID, via string) {
	if s.db == nil {
		return
	}
	target, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		return
	}
	s.recordCaptainCrewReply(r, target, via, nil)
}

// crewReplyView is what GET /api/threads/{id}/crew-replies/{callId} answers: the reply's text and
// attachments when the caller may read the crew thread now, else only `private: true`.
type crewReplyView struct {
	ThreadID string `json:"threadId"`
	Via      string `json:"via"`
	Private  bool   `json:"private,omitempty"`
	// Pending: a steer the crew has not taken yet (queued). Its text appears once delivered;
	// until then it does not count as an answer (TON-349 review v2 M8).
	Pending     bool                      `json:"pending,omitempty"`
	Text        string                    `json:"text,omitempty"`
	Attachments []protocol.TurnAttachment `json:"attachments,omitempty"`
}

// handleGetCrewReply resolves one ton618_crew_reply record of a captain's turn to the message it
// sent, read from the crew thread with the caller's current access to that crew (TON-349 H1). A
// caller who can see the captain but not the crew gets `private: true` and no text.
func (s *Server) handleGetCrewReply(w http.ResponseWriter, r *http.Request) {
	captain, ok := s.loadAccessibleThread(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	callID := strings.TrimSpace(chi.URLParam(r, "callId"))
	rec, found, err := s.db.FindToolCallBlock(r.Context(), captain.ID, callID, protocol.CrewReplyToolName)
	if err != nil || !found {
		writeError(w, http.StatusNotFound, "not_found", "reply not found")
		return
	}
	str := func(k string) string { v, _ := rec.Input[k].(string); return strings.TrimSpace(v) }
	view := crewReplyView{ThreadID: str("threadId"), Via: str("via")}
	crew, err := s.db.GetThread(r.Context(), view.ThreadID)
	if err != nil || crew.CaptainID != captain.ID || !s.canAccessThread(auth.FromContext(r.Context()), crew) {
		view.Private = true
		writeJSON(w, http.StatusOK, view)
		return
	}
	var delivered bool
	view.Text, view.Attachments, delivered = s.crewReplyMessage(r, crew.ID, str("turnId"), str("steerId"))
	view.Pending = !delivered
	writeJSON(w, http.StatusOK, view)
}

// crewReplyMessage is the message a captain's tell became in the crew thread: the steer it sent
// into a live turn, else the turn it started. The agent-facing `[message from …]` envelope is left
// for the client to strip, exactly as on the crew thread's own page.
// delivered is false while a steer still waits for the crew to take it, or when nothing was
// recorded yet (a gate decision has no message and counts as delivered).
func (s *Server) crewReplyMessage(r *http.Request, crewID, turnID, steerID string) (string, []protocol.TurnAttachment, bool) {
	if turnID == "" {
		return "", nil, true
	}
	if steerID != "" {
		if text, atts, ok := s.db.FindSteerMessage(r.Context(), crewID, turnID, steerID); ok {
			return text, atts, true
		}
		return "", nil, false
	}
	tr, err := s.db.GetTurn(r.Context(), turnID)
	if err != nil || tr.ThreadID != crewID {
		return "", nil, false
	}
	db.CompactAttachmentRefs(crewID, tr.Attachments)
	return tr.UserMessage, tr.Attachments, true
}

// threadMessageSource is the structured sender of a thread-to-thread message. Relation names
// the receiving crew's own captain, so the crew thread can draw it as the captain's message
// (TON-349) and never does for another captain or an unrelated thread.
func threadMessageSource(sender, target protocol.Thread) *protocol.MessageSource {
	src := agentThreadSource(sender)
	if sender.IsCaptain && !target.IsCaptain && target.CaptainID == sender.ID {
		src.Relation = "captain"
	}
	return src
}

// captainBrief is a new crew thread's first message when its own captain's turn created it
// (TON-349): the brief behind the same `[message from …]` envelope a later tell gets, with the
// captain as its source. Anyone else's brief is stored exactly as written, with no source.
func (s *Server) captainBrief(r *http.Request, crew protocol.Thread, brief string) (string, *protocol.MessageSource) {
	agent, isAgent := s.steerAgentThread(r)
	if !isAgent || !agent.IsCaptain || crew.CaptainID != agent.ID || strings.TrimSpace(brief) == "" {
		return brief, nil
	}
	return threadMessageHeader(agent) + "\n" + brief, threadMessageSource(agent, crew)
}
