package api

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var allowedTurnReactions = map[string]struct{}{
	"👍": {}, "❤️": {}, "🎉": {}, "👀": {}, "✅": {}, "😂": {},
}

var reactionMessageKeyRe = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)

type turnReactionsResponse struct {
	Reactions    []db.TurnReaction `json:"reactions"`
	ViewerEmoji  string            `json:"viewerEmoji,omitempty"`
	ViewerEmojis []string          `json:"viewerEmojis,omitempty"`
}

func parseReactionMessageKey(raw string) (string, bool) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return db.DefaultReactionMessageKey, true
	}
	if !reactionMessageKeyRe.MatchString(key) {
		return "", false
	}
	return key, true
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

func buildTurnReactionsResponse(items []db.TurnReaction, viewer, filterMessageKey string) turnReactionsResponse {
	res := turnReactionsResponse{Reactions: items}
	for _, item := range items {
		if item.UserID != viewer {
			continue
		}
		if filterMessageKey != "" && item.MessageKey != filterMessageKey {
			continue
		}
		if res.ViewerEmoji == "" {
			res.ViewerEmoji = item.Emoji
		}
		res.ViewerEmojis = append(res.ViewerEmojis, item.Emoji)
	}
	return res
}

func (s *Server) handleListTurnReactions(w http.ResponseWriter, r *http.Request) {
	thread, turn, ok := s.loadReactionTurn(w, r)
	if !ok {
		return
	}
	filterKey := strings.TrimSpace(r.URL.Query().Get("messageKey"))
	if filterKey != "" && !reactionMessageKeyRe.MatchString(filterKey) {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid messageKey")
		return
	}
	items, err := s.db.ListTurnReactions(r.Context(), thread.ID, turn.ID, filterKey)
	if err != nil {
		handleDBError(w, err, "list reactions failed")
		return
	}
	writeJSON(w, http.StatusOK, buildTurnReactionsResponse(items, s.callerUserID(r), filterKey))
}

func (s *Server) handleSetTurnReaction(w http.ResponseWriter, r *http.Request) {
	thread, turn, ok := s.loadReactionTurn(w, r)
	if !ok {
		return
	}
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "only people can react to messages")
		return
	}
	if !s.canWriteThread(r.Context(), writerPrincipal(r), thread) {
		writeReadOnly(w)
		return
	}
	var input struct {
		Emoji      string `json:"emoji"`
		MessageKey string `json:"messageKey"`
		Toggle     bool   `json:"toggle"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	messageKey, validKey := parseReactionMessageKey(input.MessageKey)
	if !validKey {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid messageKey")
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
	}
	if input.Toggle {
		if emoji == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "emoji is required to toggle")
			return
		}
		if _, err := s.db.ToggleTurnReaction(r.Context(), thread.ID, turn.ID, messageKey, userID, emoji); err != nil {
			handleDBError(w, err, "save reaction failed")
			return
		}
	} else {
		if err := s.db.SetTurnReaction(r.Context(), thread.ID, turn.ID, messageKey, userID, emoji); err != nil {
			handleDBError(w, err, "save reaction failed")
			return
		}
	}
	filterKey := strings.TrimSpace(r.URL.Query().Get("messageKey"))
	items, err := s.db.ListTurnReactions(r.Context(), thread.ID, turn.ID, filterKey)
	if err != nil {
		handleDBError(w, err, "list reactions failed")
		return
	}
	resp := buildTurnReactionsResponse(items, userID, messageKey)
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: thread.WorkspaceID,
			Type:        "turn.reaction",
			ThreadID:    thread.ID,
			TurnID:      turn.ID,
			Reaction:    map[string]any{"userId": userID, "messageKey": messageKey, "emoji": resp.ViewerEmoji},
		}
		if ev.ScopeToThread(thread) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
