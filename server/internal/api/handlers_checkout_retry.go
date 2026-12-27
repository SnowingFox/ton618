package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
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
	if done, ok := s.startWithout(w, r, threadID); !ok || done {
		return
	}
	rec, err := s.coordinator.RetryCheckout(r.Context(), threadID, turn.StartTurnInput{UserID: s.callerUserID(r)}.CausedAs(s.cause(r)))
	if err != nil {
		if writeRetryRefused(w, err) {
			return
		}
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
// what is missing (TON-372). Only a person decides that, about the code sometimes only one (turn.ErrNotTheirChoice). It answers
// the request when it returns done, or not ok.
func (s *Server) startWithout(w http.ResponseWriter, r *http.Request, threadID string) (done, ok bool) {
	var in struct {
		Without string `json:"without"`
	}
	if err := decodeJSON(r, &in); err != nil { // an empty body is a plain Retry
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false, false
	}
	if in.Without == "" {
		return false, true
	}
	if s.isAgentRequest(r) || namesItsThread(r) {
		writeError(w, http.StatusForbidden, "forbidden", "a person decides to start without the code")
		return false, false
	}
	person := s.callerUserID(r)
	mayRetry := s.coordinator.MayRetry(r.Context(), threadID, person)
	notTheirs := errors.Is(mayRetry, turn.ErrRetryNotYours)
	switch {
	case mayRetry != nil && !notTheirs:
		handleDBError(w, mayRetry, "couldn't look up the message")
		return false, false
	case notTheirs && in.Without != protocol.CheckoutWithoutCode:
		writeError(w, http.StatusConflict, "workstream_retry_refused", mayRetry.Error())
		return false, false
	}
	switch err := s.coordinator.StartWithout(r.Context(), threadID, in.Without, person); {
	case errors.Is(err, turn.ErrNotTheirChoice):
		writeError(w, http.StatusForbidden, "owner_only", "Only its owner can start this without the code")
		return false, false
	case errors.Is(err, turn.ErrNothingToRetry):
		writeError(w, http.StatusConflict, "nothing_to_retry", "the thread doesn't wait for this any more")
		return false, false
	case err != nil:
		handleDBError(w, err, "couldn't keep the choice")
		return false, false
	}
	if !notTheirs {
		return false, true
	}
	// The owner decided about the message of somebody else, who alone may send it again.
	if err := s.coordinator.StartsWithoutNow(r.Context(), threadID); err != nil {
		handleDBError(w, err, "couldn't show the choice")
		return false, false
	}
	w.WriteHeader(http.StatusAccepted)
	return true, true
}

// POST /api/threads/{id}/checkout/code: a cloud thread that was started without its project's code gets it with its next turn
// (TON-545). Whoever may write in the thread and has access to the repository can ask for it. The turn uses the account that the
// thread's rules name, and checks it again.
func (s *Server) handleGetThreadCode(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadWritableRunnableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if s.isAgentRequest(r) || namesItsThread(r) {
		writeError(w, http.StatusForbidden, "forbidden", "a person decides to get the code")
		return
	}
	nothing := func(err error) {
		if errors.Is(err, turn.ErrNoCodeToGet) {
			writeError(w, http.StatusConflict, "no_code_to_get", "This thread has its code already, or there is none for it")
			return
		}
		handleDBError(w, err, "project not found")
	}
	proj, err := s.coordinator.CodeToGet(r.Context(), th)
	if err != nil {
		nothing(err)
		return
	}
	if ref, err := githost.ParseURL(proj.RepoURL); err == nil {
		access, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: th.WorkspaceID, PersonID: s.callerUserID(r), RepoURL: ref.HTTPSURL, API: true})
		about := s.gitHostRegistry().About(ref)
		if err != nil {
			writeError(w, http.StatusBadGateway, about.CodeFailed(), gitHostProblem(about.Name, err))
			return
		}
		if !access.Usable() {
			msg, _ := s.gitAccessAnswer(r, access)
			writeError(w, http.StatusConflict, about.CodeRefused(access.State), msg)
			return
		}
	}
	st, err := s.coordinator.GetCode(r.Context(), th)
	if err != nil {
		nothing(err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checkoutStatus": st})
}
