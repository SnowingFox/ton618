package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleListCaptains(w http.ResponseWriter, r *http.Request) {
	kindFilter, ok := parseListCaptainsKindFilter(r.URL.Query().Get("kind"))
	if !ok {
		writeError(w, http.StatusBadRequest, "validation_error", `kind must be "connector", "regular", "workstream", or "all"`)
		return
	}
	wsID := s.callerWorkspaceID(r)
	viewerID := s.callerUserID(r)

	var cards []protocol.CaptainCard
	switch kindFilter {
	case protocol.CaptainKindConnector:
		var err error
		cards, err = s.listConnectorAgentCards(r.Context(), wsID, viewerID)
		if err != nil {
			handleDBError(w, err, "list connector agents failed")
			return
		}
	default:
		summary, err := s.BuildFleetSummaryForViewer(r.Context(), wsID, viewerID)
		if err != nil {
			handleDBError(w, err, "list captains failed")
			return
		}
		switch kindFilter {
		case "regular":
			cards = make([]protocol.CaptainCard, 0, len(summary.Captains))
			for _, c := range summary.Captains {
				if c.CaptainKind == "" {
					cards = append(cards, c)
				}
			}
		case protocol.CaptainKindWorkstream:
			cards = make([]protocol.CaptainCard, 0, len(summary.Captains))
			for _, c := range summary.Captains {
				if protocol.IsWorkstream(c.Thread) {
					cards = append(cards, c)
				}
			}
		case "all":
			connCards, cErr := s.listConnectorAgentCards(r.Context(), wsID, viewerID)
			if cErr != nil {
				handleDBError(w, cErr, "list connector agents failed")
				return
			}
			cards = make([]protocol.CaptainCard, 0, len(summary.Captains)+len(connCards))
			cards = append(cards, summary.Captains...)
			cards = append(cards, connCards...)
		default:
			cards = summary.Captains
		}
	}

	// The sidebar's menu says "Mark as read" or "Mark as unread" for each row.
	marks := make([]*protocol.Thread, len(cards))
	for i := range cards {
		marks[i] = &cards[i].Thread
	}
	s.fillUnread(r, marks)
	writeJSON(w, http.StatusOK, cards)
}
