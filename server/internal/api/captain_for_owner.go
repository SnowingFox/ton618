package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// captainMayMarkTurn lets a captain's own turn token mark its own running turn (TON-357).
func captainMayMarkTurn(method string, seg []string, sc TurnScope) bool {
	return method == http.MethodPost && len(seg) == 3 && seg[0] == "threads" && seg[2] == "for-owner" &&
		seg[1] != "" && seg[1] == sc.ThreadID && sc.captain()
}

// callingTurn is the turn of the agent that made the call: a turn token names it, else the CLI does.
func callingTurn(r *http.Request) string {
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn {
		return strings.TrimSpace(p.TurnID)
	}
	return strings.TrimSpace(r.Header.Get(ActingTurnHeader))
}

// handleMarkTurnForOwner is `ton threads for-owner`: a captain says that its running turn holds something its
// owner must know or decide, so its last message shows in the chat whoever opened the turn. Only the captain
// itself can say that, and only of the turn it calls from: a call that arrives after its turn marks nothing.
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
	switch err := s.coordinator.MarkTurnForOwner(r.Context(), thread.ID, callingTurn(r), turn.ForOwnerMarked); {
	case errors.Is(err, turn.ErrNoActiveTurn):
		writeError(w, http.StatusConflict, "no_active_turn", "the turn this call came from is not running")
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
		_ = s.coordinator.MarkTurnForOwner(r.Context(), sender.ID, callingTurn(r), turn.ForOwnerAsked)
	}
}
