package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// handleRetryLastTurn runs a failed turn again with everything that was added to it, only while it is the thread's last (409
// not_last_turn). dropWork says that a person has clicked Retry; without it a turn in which the agent has worked stays (409
// turn_has_more). Whenever it refuses, nothing is changed. It is a route of its own, so an older server refuses it instead of
// taking it for an edit.
func (s *Server) handleRetryLastTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	var in struct {
		DropWork bool                 `json:"dropWork"`
		Harness  protocol.HarnessID   `json:"harness"`
		ModelKey string               `json:"modelKey"`
		RouteID  string               `json:"routeId"`
		Effort   protocol.EffortLevel `json:"effort"`
		FastMode *bool                `json:"fastMode"`
	}
	if err := decodeJSON(r, &in); err != nil { // no body: the thread's settings
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if !s.enforceOutcomeThreadGate(w, r, thread) {
		return
	}
	wsID, callerUserID := s.machineWorkspace(r)
	if in.RouteID != "" && in.RouteID != thread.RouteID && !s.refuseForeignPersonalRoute(w, r, wsID, in.RouteID) {
		return
	}
	rec, err := s.coordinator.RetryLastTurn(r.Context(), threadID, strings.TrimSpace(chi.URLParam(r, "turnId")), turn.StartTurnInput{
		UserID: callerUserID, Harness: in.Harness, ModelKey: strings.TrimSpace(in.ModelKey), RouteID: strings.TrimSpace(in.RouteID), Effort: in.Effort, FastMode: in.FastMode,
	}.CausedAs(s.cause(r)), in.DropWork)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, s.turnForViewer(r, &rec))
	case writeRetryRefused(w, err):
	case errors.Is(err, turn.ErrTurnAlreadyActive): // something newer runs
		writeError(w, http.StatusConflict, "not_last_turn", db.ErrNotLastTurn.Error())
	case errors.Is(err, turn.ErrWorkstreamHistoryShared):
		writeError(w, http.StatusForbidden, "workstream_history_shared", err.Error())
	case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound): // the thread was there a moment ago
		writeError(w, http.StatusNotFound, "not_found", "turn not found")
	default:
		writeSendTurnError(w, err)
	}
}

// writeRetryRefused answers a retry that has changed nothing, because the failed turn holds what it would have lost.
func writeRetryRefused(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, db.ErrNotLastTurn):
		writeError(w, http.StatusConflict, "not_last_turn", err.Error())
	case errors.Is(err, db.ErrTurnHasMore):
		writeError(w, http.StatusConflict, "turn_has_more", err.Error())
	case errors.Is(err, db.ErrTurnsHeld):
		writeError(w, http.StatusConflict, "turns_held", err.Error())
	case errors.Is(err, turn.ErrNeedsPerson):
		writeError(w, http.StatusConflict, "needs_person", err.Error())
	default:
		return false
	}
	return true
}
