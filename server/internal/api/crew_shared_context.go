package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// sendingTurn is the turn an agent thread makes this request from.
func (s *Server) sendingTurn(r *http.Request, agent protocol.Thread) string {
	if id := callingTurn(r); id != "" {
		if t, err := s.db.GetTurn(r.Context(), id); err == nil && t.ThreadID == agent.ID {
			return id
		}
	}
	if s.coordinator == nil {
		return ""
	}
	return s.coordinator.ActiveTurnID(agent.ID)
}

// sharedContextForCrew finds what a crew may read of its captain (TON-428), by the rule of the captain's Drive: a crew
// that more people can see than the captain gets nothing. People's words come from the captain's turn that sent source,
// else from the one that started the crew. userID is the person the turn acts for: a brief can lead to a message, it
// gives nobody the right to read it. When nobody wrote in that turn (a reminder, a crew update), from the last
// turn before it in which somebody did.
func (s *Server) sharedContextForCrew(ctx context.Context, crew protocol.Thread, userID string, source *protocol.MessageSource) (turn.SharedContext, bool) {
	captain, err := s.db.GetThread(ctx, crew.CaptainID)
	if err != nil || !captain.IsCaptain || !canShareChat(crew, captain) ||
		!s.canAccessThread(auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: crew.WorkspaceID, UserID: userID, ThreadID: crew.ID}, captain) {
		return turn.SharedContext{}, false
	}
	shared := turn.SharedContext{Captain: captain}
	from := captainTurnOf(source, captain.ID)
	if from == "" {
		from, _ = s.db.CaptainTurnBehindCrew(ctx, crew.ID, captain.ID)
	}
	if from != "" {
		shared.Asked, _ = s.db.PeopleWrote(ctx, captain, from)
	}
	return shared, true
}

// canShareChat reports whether what was said in from may stand in to. It is the rule of the Drive, and stricter for a
// private thread that has no owner on record: that never goes to a thread everybody can see.
func canShareChat(to, from protocol.Thread) bool {
	if from.Visibility == "private" && to.Visibility != "private" && to.ID != from.ID {
		return false
	}
	return drive.CanShareCaptainDrive(to, from)
}

func captainTurnOf(source *protocol.MessageSource, captainID string) string {
	if source == nil || source.Kind != protocol.MessageSourceThread || source.ThreadID != captainID {
		return ""
	}
	return strings.TrimSpace(source.TurnID)
}
