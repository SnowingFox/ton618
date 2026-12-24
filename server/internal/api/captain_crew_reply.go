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
	if res != nil && res.Queued != nil {
		reply.QueuedID = res.Queued.ID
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

// Reply delivery states (TON-349 review v3 M8/M10). Only "delivered" is an answer; "pending" is
// worth re-reading; "cancelled" (the steer was withdrawn, or its turn ended without taking it)
// and "private" are final.
const (
	crewReplyDelivered = "delivered"
	crewReplyPending   = "pending"
	crewReplyCancelled = "cancelled"
	crewReplyPrivate   = "private"
)

// crewReplyView is what GET /api/threads/{id}/crew-replies/{callId} answers: the reply's status,
// and its text and attachments only when delivered and the caller may read the crew thread now.
type crewReplyView struct {
	ThreadID    string                    `json:"threadId"`
	Via         string                    `json:"via"`
	Status      string                    `json:"status"`
	Private     bool                      `json:"private,omitempty"`
	Pending     bool                      `json:"pending,omitempty"`
	Text        string                    `json:"text,omitempty"`
	Attachments []protocol.TurnAttachment `json:"attachments,omitempty"`
}

// handleGetCrewReply resolves one ton618_crew_reply record of a captain's turn to the message it
// sent, read from the crew thread with the caller's current access to that crew (TON-349 H1). A
// caller who can see the captain but not the crew gets status "private" and no text.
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
		view.Status, view.Private = crewReplyPrivate, true
		writeJSON(w, http.StatusOK, view)
		return
	}
	turnID, steerID := str("turnId"), str("steerId")
	queuedID := str("queuedId")
	if queuedID != "" {
		// A message that waited for the crew's next turn is a message inside that turn (TON-471).
		note, waiting, readBy, err := s.db.FindNote(r.Context(), crew.ID, queuedID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if waiting {
			view.Status, view.Pending = crewReplyPending, true
			writeJSON(w, http.StatusOK, view)
			return
		}
		if note {
			turnID, steerID, queuedID = readBy, queuedID, ""
		}
	}
	if queuedID != "" {
		// It waited for an update (TON-386): delivered once its turn has started, cancelled when it was
		// taken back or could not start.
		waiting, started, err := s.db.FindQueuedMessage(r.Context(), crew.ID, queuedID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if started == "" {
			view.Status = crewReplyCancelled
			if waiting {
				view.Status, view.Pending = crewReplyPending, true
			}
			writeJSON(w, http.StatusOK, view)
			return
		}
		turnID = started
	}
	view.Status, view.Text, view.Attachments = s.crewReplyMessage(r, crew.ID, turnID, steerID)
	view.Pending = view.Status == crewReplyPending
	writeJSON(w, http.StatusOK, view)
}

// crewReplyMessage is what a captain's tell became in the crew thread: the steer it sent into a
// live turn, else the turn it started. The agent-facing `[message from …]` envelope is left for
// the client to strip, exactly as on the crew thread's own page. A gate decision (no turn id) is
// delivered by definition. A steer is pending until its turn_steered event, cancelled once it
// was withdrawn (steer_cancelled) or its turn ended without taking it.
func (s *Server) crewReplyMessage(r *http.Request, crewID, turnID, steerID string) (string, string, []protocol.TurnAttachment) {
	if turnID == "" {
		return crewReplyDelivered, "", nil
	}
	if steerID != "" {
		if text, atts, ok := s.db.FindSteerMessage(r.Context(), crewID, turnID, steerID); ok {
			return crewReplyDelivered, text, atts
		}
		if s.db.SteerWasCancelled(r.Context(), crewID, turnID, steerID) {
			return crewReplyCancelled, "", nil
		}
		if tr, err := s.db.GetTurn(r.Context(), turnID); err == nil && tr.ThreadID == crewID && tr.Status != protocol.TurnStatusRunning && tr.Status != protocol.TurnStatusQueued {
			return crewReplyCancelled, "", nil
		}
		return crewReplyPending, "", nil
	}
	tr, err := s.db.GetTurn(r.Context(), turnID)
	if err != nil || tr.ThreadID != crewID {
		return crewReplyCancelled, "", nil
	}
	db.CompactAttachmentRefs(crewID, tr.Attachments)
	return crewReplyDelivered, tr.UserMessage, tr.Attachments
}

// threadMessageSource is the structured sender of a thread-to-thread message. Relation names
// the receiving crew's own captain, so the crew thread can draw it as the captain's message
// (TON-349) and never does for another captain or an unrelated thread. Report says to a captain whether its
// own crew is done with a job (TON-357).
func threadMessageSource(sender, target protocol.Thread, done bool) *protocol.MessageSource {
	src := agentThreadSource(sender)
	if target.IsCaptain && !sender.IsCaptain && sender.CaptainID == target.ID {
		src.Report = protocol.CrewReportRoutine
		if done {
			src.Report = protocol.CrewReportDone
		}
	}
	if sender.IsCaptain && !target.IsCaptain && target.CaptainID == sender.ID {
		src.Relation = "captain"
	}
	return src
}

// captainBrief is a new crew thread's first message when its own captain's turn created it
// (TON-349): the brief behind the same `[message from …]` envelope a later tell gets, with the
// captain as its source. Anyone else's brief is stored exactly as written, with no source.
func (s *Server) captainBrief(r *http.Request, crew protocol.Thread, brief string, shares bool) (string, *protocol.MessageSource) {
	agent, isAgent := s.steerAgentThread(r)
	if !isAgent || !agent.IsCaptain || crew.CaptainID != agent.ID || (strings.TrimSpace(brief) == "" && !shares) {
		return brief, nil
	}
	source := threadMessageSource(agent, crew, false)
	source.TurnID = s.sendingTurn(r, agent)
	return threadMessageHeader(agent) + "\n" + brief, source
}
