package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleListCaptains(w http.ResponseWriter, r *http.Request) {
	summary, err := s.BuildFleetSummaryForViewer(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "list captains failed")
		return
	}
	// The sidebar's menu says "Mark as read" or "Mark as unread" for each row.
	marks := make([]*protocol.Thread, len(summary.Captains))
	for i := range summary.Captains {
		marks[i] = &summary.Captains[i].Thread
	}
	s.fillUnread(r, marks)
	writeJSON(w, http.StatusOK, summary.Captains)
}
