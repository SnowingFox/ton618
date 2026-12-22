package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/turn"
)

// captainMayMarkTurn lets a captain's own turn token mark its own running turn (TON-357).
func captainMayMarkTurn(method string, seg []string, sc TurnScope) bool {
	return method == http.MethodPost && len(seg) == 3 && seg[0] == "threads" && seg[2] == "for-owner" &&
		seg[1] != "" && seg[1] == sc.ThreadID && sc.captain()
}

// handleMarkTurnForOwner is `ton threads for-owner`: a captain says that its running turn holds something its
// owner must know or decide, so its last message shows in the chat whoever opened the turn. Only the captain
// itself can say that.
func (s *Server) handleMarkTurnForOwner(w http.ResponseWriter, r *http.Request) {
	thread, ok := s.loadWritableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	sender, isAgent := s.steerAgentThread(r)
	if !isAgent || sender.ID != thread.ID || !thread.IsCaptain {
		writeError(w, http.StatusForbidden, "forbidden", "only a captain can mark its own turn for its owner")
		return
	}
	switch err := s.coordinator.MarkTurnForOwner(r.Context(), thread.ID, turn.ForOwnerMarked); {
	case errors.Is(err, turn.ErrNoActiveTurn):
		writeError(w, http.StatusConflict, "no_active_turn", "no turn is running")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "mark_failed", err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// markAskingCaptainTurn: a captain that asks a question on an issue writes for its owner. The question itself
// shows anyway, so a mark that fails changes nothing for the caller.
func (s *Server) markAskingCaptainTurn(r *http.Request) {
	if s.coordinator == nil {
		return
	}
	if sender, isAgent := s.steerAgentThread(r); isAgent && sender.IsCaptain {
		_ = s.coordinator.MarkTurnForOwner(r.Context(), sender.ID, turn.ForOwnerAsked)
	}
}
