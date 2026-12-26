package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// handleRetryLastTurn runs a failed turn again, only while it is the thread's last (409 not_last_turn) and holds nothing but
// its message (409 turn_has_more). Otherwise nothing is changed. It is a route of its own, so an older server refuses it instead of taking it for an edit.
func (s *Server) handleRetryLastTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok || !s.enforceOutcomeThreadGate(w, r, thread) {
		return
	}
	_, callerUserID := s.machineWorkspace(r)
	rec, err := s.coordinator.RetryLastTurn(r.Context(), threadID, strings.TrimSpace(chi.URLParam(r, "turnId")), callerUserID, s.cause(r))
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, s.turnForViewer(r, &rec))
	case errors.Is(err, db.ErrNotLastTurn), errors.Is(err, turn.ErrTurnAlreadyActive): // something newer runs, or ran
		writeError(w, http.StatusConflict, "not_last_turn", db.ErrNotLastTurn.Error())
	case errors.Is(err, db.ErrTurnHasMore):
		writeError(w, http.StatusConflict, "turn_has_more", err.Error())
	case errors.Is(err, db.ErrTurnsHeld): // a person's Retry stores the message until the hold ends
		writeError(w, http.StatusConflict, "turns_held", err.Error())
	case errors.Is(err, turn.ErrWorkstreamHistoryShared):
		writeError(w, http.StatusForbidden, "workstream_history_shared", err.Error())
	case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound): // the thread was there a moment ago
		writeError(w, http.StatusNotFound, "not_found", "turn not found")
	default:
		writeSendTurnError(w, err)
	}
}
