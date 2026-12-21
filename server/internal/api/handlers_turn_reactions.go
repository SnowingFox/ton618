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

// captainMayReactOnTurn permits a captain's own turn token to react strictly within its own thread
// (`PUT /api/threads/{self}/turns/{turnId}/reactions`) (TON-317). Crew and cross-thread targets
// stay forbidden.
func captainMayReactOnTurn(method string, seg []string, sc TurnScope) bool {
	return method == http.MethodPut &&
		len(seg) == 5 &&
		seg[0] == "threads" &&
		seg[1] != "" &&
		seg[1] == sc.ThreadID &&
		seg[2] == "turns" &&
		seg[3] != "" &&
		seg[4] == "reactions" &&
		sc.captain()
}

func normalizeTurnReactionEmoji(raw string) string {
	emoji := strings.TrimSpace(raw)
	if emoji == "\u2764" {
		return "❤️"
	}
	return emoji
}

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

func reactionMatchesActor(item db.TurnReaction, viewer db.TurnReactionActor) bool {
	switch viewer.Kind {
	case protocol.ReactionActorBot:
		return viewer.BotID != "" && item.ActorKind == protocol.ReactionActorBot && item.BotID == viewer.BotID
	case protocol.ReactionActorUser:
		return viewer.UserID != "" && item.ActorKind != protocol.ReactionActorBot && item.UserID == viewer.UserID
	default:
		return false
	}
}

func buildTurnReactionsResponse(items []db.TurnReaction, viewer db.TurnReactionActor, filterMessageKey string) turnReactionsResponse {
	res := turnReactionsResponse{Reactions: items}
	for _, item := range items {
		if !reactionMatchesActor(item, viewer) {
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

func (s *Server) resolveReactionViewer(r *http.Request, thread protocol.Thread) db.TurnReactionActor {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		if p.ThreadID == thread.ID && thread.IsCaptain {
			return db.TurnReactionActor{Kind: protocol.ReactionActorBot, BotID: thread.ID}
		}
		return db.TurnReactionActor{}
	}
	if actingID := strings.TrimSpace(r.Header.Get(ActingThreadHeader)); actingID != "" {
		if actingID == thread.ID && thread.IsCaptain && s.mayActAsThread(r.Context(), p, thread) {
			return db.TurnReactionActor{Kind: protocol.ReactionActorBot, BotID: thread.ID}
		}
	}
	if uid := s.callerUserID(r); uid != "" {
		return db.TurnReactionActor{Kind: protocol.ReactionActorUser, UserID: uid}
	}
	return db.TurnReactionActor{}
}

func (s *Server) resolveReactionActor(w http.ResponseWriter, r *http.Request, thread protocol.Thread) (db.TurnReactionActor, bool) {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		if p.ThreadID != thread.ID || !thread.IsCaptain || thread.Archived {
			writeError(w, http.StatusForbidden, "forbidden", "only a captain can react to messages in its own thread")
			return db.TurnReactionActor{}, false
		}
		return db.TurnReactionActor{Kind: protocol.ReactionActorBot, BotID: thread.ID}, true
	}
	if !s.canWriteThread(r.Context(), writerPrincipal(r), thread) {
		writeReadOnly(w)
		return db.TurnReactionActor{}, false
	}
	if actingID := strings.TrimSpace(r.Header.Get(ActingThreadHeader)); actingID != "" {
		if actingID == thread.ID && thread.IsCaptain && !thread.Archived && s.mayActAsThread(r.Context(), p, thread) {
			return db.TurnReactionActor{Kind: protocol.ReactionActorBot, BotID: thread.ID}, true
		}
		writeError(w, http.StatusForbidden, "forbidden", "only people or a captain on its own thread can react to messages")
		return db.TurnReactionActor{}, false
	}
	userID := s.callerUserID(r)
	if userID == "" {
		writeError(w, http.StatusForbidden, "forbidden", "a signed-in user is required to react")
		return db.TurnReactionActor{}, false
	}
	return db.TurnReactionActor{Kind: protocol.ReactionActorUser, UserID: userID}, true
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
	writeJSON(w, http.StatusOK, buildTurnReactionsResponse(items, s.resolveReactionViewer(r, thread), filterKey))
}

func (s *Server) handleSetTurnReaction(w http.ResponseWriter, r *http.Request) {
	thread, turn, ok := s.loadReactionTurn(w, r)
	if !ok {
		return
	}
	actor, ok := s.resolveReactionActor(w, r, thread)
	if !ok {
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
	emoji := normalizeTurnReactionEmoji(input.Emoji)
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
		if _, err := s.db.ToggleTurnReactionByActor(r.Context(), thread.ID, turn.ID, messageKey, actor, emoji); err != nil {
			handleDBError(w, err, "save reaction failed")
			return
		}
	} else {
		if err := s.db.SetTurnReactionByActor(r.Context(), thread.ID, turn.ID, messageKey, actor, emoji); err != nil {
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
	resp := buildTurnReactionsResponse(items, actor, messageKey)
	if s.realtimeHub != nil {
		payload := map[string]any{
			"actorKind":  actor.Kind,
			"messageKey": messageKey,
			"emoji":      resp.ViewerEmoji,
		}
		if actor.Kind == protocol.ReactionActorBot {
			payload["botId"] = actor.BotID
		} else {
			payload["userId"] = actor.UserID
		}
		ev := protocol.WorkspaceEvent{
			WorkspaceID: thread.WorkspaceID,
			Type:        "turn.reaction",
			ThreadID:    thread.ID,
			TurnID:      turn.ID,
			Reaction:    payload,
		}
		if ev.ScopeToThread(thread) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
