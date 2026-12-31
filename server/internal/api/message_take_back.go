package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// handleTakeBackMessage gives a message that was stopped before the agent read it back to the person who wrote it (TON-635).
// It answers once: the page that asked puts it in its composer, and every other one gets 409.
func (s *Server) handleTakeBackMessage(w http.ResponseWriter, r *http.Request) {
	thread, ok := s.loadWritableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if s.coordinator == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "turns are not available")
		return
	}
	if !s.cause(r).Directly { // an agent that calls for a person has no composer to put it in
		writeError(w, http.StatusForbidden, "person_only", "only the person who wrote a message takes it back")
		return
	}
	res, err := s.coordinator.TakeBack(r.Context(), thread.ID, strings.TrimSpace(chi.URLParam(r, "turnId")), s.callerUserID(r))
	switch {
	case errors.Is(err, turn.ErrMessageRead):
		writeError(w, http.StatusConflict, "message_read", err.Error())
	case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "take_back_failed", err.Error())
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
