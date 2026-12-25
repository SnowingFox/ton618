package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// handleRetryCheckout re-runs a thread whose project checkout failed (the Retry fix action).
func (s *Server) handleRetryCheckout(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	if s.coordinator.IsTurnActive(threadID) {
		writeError(w, http.StatusConflict, "turn_already_active", "the thread is already running")
		return
	}
	if !s.startWithout(w, r, threadID) {
		return
	}
	rec, err := s.coordinator.RetryCheckout(r.Context(), threadID, turn.StartTurnInput{UserID: s.callerUserID(r), CausedBy: s.causedBy(r)})
	if err != nil {
		if errors.Is(err, turn.ErrRetryNotYours) || errors.Is(err, turn.ErrWorkstreamHistoryShared) || errors.Is(err, turn.ErrWorkstreamNotMember) {
			writeError(w, http.StatusConflict, "workstream_retry_refused", err.Error())
			return
		}
		if errors.Is(err, turn.ErrNothingToRetry) {
			writeError(w, http.StatusConflict, "nothing_to_retry", err.Error())
			return
		}
		if errors.Is(err, turn.ErrSenderNotDeviceOwner) {
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			return
		}
		if errors.Is(err, turn.ErrParentThreadUnavailable) {
			writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "retry_failed", err.Error())
		return
	}
	if rec.ID == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusAccepted, s.turnForViewer(r, &rec))
}

// startWithout reads the optional body of a retry, {"without": "code" | "local_work"}: the person starts the thread without
// what is missing (TON-372). Only a person decides that. It answers the request when it returns false.
func (s *Server) startWithout(w http.ResponseWriter, r *http.Request, threadID string) bool {
	var in struct {
		Without string `json:"without"`
	}
	if err := decodeJSON(r, &in); err != nil { // an empty body is a plain Retry
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false
	}
	if in.Without == "" {
		return true
	}
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "a person decides to start without the code")
		return false
	}
	if err := s.coordinator.MayRetry(r.Context(), threadID, s.callerUserID(r)); errors.Is(err, turn.ErrRetryNotYours) {
		writeError(w, http.StatusConflict, "workstream_retry_refused", err.Error())
		return false
	} else if err != nil {
		handleDBError(w, err, "couldn't look up the message")
		return false
	}
	if err := s.coordinator.StartWithout(r.Context(), threadID, in.Without); errors.Is(err, turn.ErrNothingToRetry) {
		writeError(w, http.StatusConflict, "nothing_to_retry", "the thread doesn't wait for this any more")
		return false
	} else if err != nil {
		handleDBError(w, err, "couldn't keep the choice")
		return false
	}
	return true
}
