package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// handleSendAfterCut: POST /api/threads/{id}/queue/send-after-cut {"turnId"}. A person who may write in the
// thread has looked at what its cut turn did, and lets the messages start that wait behind it (TON-374).
func (s *Server) handleSendAfterCut(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadWritableRunnableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if s.issueActor(r).Kind != protocol.IssueActorUser {
		writeError(w, http.StatusForbidden, "forbidden", "only a person can send messages that wait after an interrupted run")
		return
	}
	var in struct {
		TurnID string `json:"turnId"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.TurnID) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "turnId is required")
		return
	}
	if s.coordinator == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "turns are not available")
		return
	}
	sent, err := s.coordinator.SendAfterCut(r.Context(), th.ID, strings.TrimSpace(in.TurnID))
	if err != nil {
		handleDBError(w, err, "send waiting messages failed")
		return
	}
	if !sent {
		writeError(w, http.StatusConflict, "nothing_waits", "these messages were already sent or removed, or a newer run was interrupted")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
