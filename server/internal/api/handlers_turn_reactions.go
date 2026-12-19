package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var allowedTurnReactions = map[string]struct{}{
	"👍": {}, "❤️": {}, "🎉": {}, "👀": {}, "✅": {}, "😂": {},
}

type turnReactionsResponse struct {
	Reactions   []db.TurnReaction `json:"reactions"`
	ViewerEmoji string            `json:"viewerEmoji,omitempty"`
}

func (s *Server) loadReactionTurn(w http.ResponseWriter, r *http.Request) (protocol.Thread, protocol.TurnRecord, bool) {
	thread, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return protocol.Thread{}, protocol.TurnRecord{}, false
	}
	turn, err := s.db.GetTurn(r.Context(), strings.TrimSpace(chi.URLParam(r, "turnId")))
	if err != nil || turn.ThreadID != thread.ID {
		writeError(w, http.StatusNotFound, "not_found", "turn not found")
		return protocol.Thread{}, protocol.TurnRecord{}, false
	}
	return thread, turn, true
}

func (s *Server) listTurnReactions(w http.ResponseWriter, r *http.Request, threadID, turnID string) {
	items, err := s.db.ListTurnReactions(r.Context(), threadID, turnID)
	if err != nil {
		handleDBError(w, err, "list reactions failed")
		return
	}
	viewer := s.callerUserID(r)
	response := turnReactionsResponse{Reactions: items}
	for _, item := range items {
		if item.UserID == viewer {
			response.ViewerEmoji = item.Emoji
			break
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleListTurnReactions(w http.ResponseWriter, r *http.Request) {
	thread, turn, ok := s.loadReactionTurn(w, r)
	if !ok {
		return
	}
	s.listTurnReactions(w, r, thread.ID, turn.ID)
}

func (s *Server) handleSetTurnReaction(w http.ResponseWriter, r *http.Request) {
	thread, turn, ok := s.loadReactionTurn(w, r)
	if !ok {
		return
	}
	if !s.canWriteThread(r.Context(), writerPrincipal(r), thread) {
		writeReadOnly(w)
		return
	}
	var input struct {
		Emoji string `json:"emoji"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	emoji := strings.TrimSpace(input.Emoji)
	userID := s.callerUserID(r)
	if userID == "" {
		writeError(w, http.StatusForbidden, "forbidden", "a signed-in user is required to react")
		return
	}
	if emoji != "" {
		if _, allowed := allowedTurnReactions[emoji]; !allowed {
			writeError(w, http.StatusBadRequest, "validation_error", "unsupported reaction")
			return
		}
		if _, err := s.db.UpsertTurnReaction(r.Context(), thread.ID, turn.ID, userID, emoji); err != nil {
			handleDBError(w, err, "save reaction failed")
			return
		}
	} else if err := s.db.DeleteTurnReaction(r.Context(), thread.ID, turn.ID, userID); err != nil {
		handleDBError(w, err, "remove reaction failed")
		return
	}
	items, err := s.db.ListTurnReactions(r.Context(), thread.ID, turn.ID)
	if err != nil {
		handleDBError(w, err, "list reactions failed")
		return
	}
	var viewerEmoji string
	for _, item := range items {
		if item.UserID == userID {
			viewerEmoji = item.Emoji
			break
		}
	}
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: thread.WorkspaceID,
			Type:        "turn.reaction",
			ThreadID:    thread.ID,
			TurnID:      turn.ID,
			Reaction:    map[string]any{"userId": userID, "emoji": viewerEmoji},
		}
		if ev.ScopeToThread(thread) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	writeJSON(w, http.StatusOK, turnReactionsResponse{Reactions: items, ViewerEmoji: viewerEmoji})
}
