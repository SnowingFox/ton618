package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// handleReleaseCaptainCrew takes a thread out of a captain's crew. Its answer: see undeliveredMessages.
func (s *Server) handleReleaseCaptainCrew(w http.ResponseWriter, r *http.Request) {
	captainID := strings.TrimSpace(chi.URLParam(r, "id"))
	threadID := strings.TrimSpace(chi.URLParam(r, "threadId"))

	existing, ok := s.loadWritableThread(w, r, threadID)
	if !ok {
		return
	}
	if existing.CaptainID != captainID {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// If the caller is an agent (the Captain itself or its crew running `ton bots release` to
	// retire finished work), archive the crew thread while keeping its captainId instead of
	// detaching it into the owner's personal sidebar. Only an explicit human owner action
	// (e.g. "Remove from crew" in the UI) detaches a thread back into the user's thread list.
	var updated protocol.Thread
	var err error
	if bot, bErr := s.db.GetThread(r.Context(), captainID); bErr == nil && s.isAgentRequestFor(r, bot) {
		existing.Archived = true
		updated, err = s.db.UpdateThread(r.Context(), existing)
	} else {
		releaseRetire := s.requireRetireThreadDriveMirror(w, r.Context(), existing, "")
		if releaseRetire == nil {
			return
		}
		defer releaseRetire()
		updated, err = s.db.SetThreadCaptain(r.Context(), threadID, "")
	}
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	if s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: updated.WorkspaceID,
			Type:        "thread.updated",
			ThreadID:    updated.ID,
			Thread:      &cp,
		})
	}
	undelivered := 0
	if updated.Archived {
		undelivered = s.settleArchived(r.Context(), updated.ID)
	}
	writeUndelivered(w, undelivered)
}
