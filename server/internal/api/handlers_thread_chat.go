package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	chatDefaultTurns = 20
	chatMaxTurns     = 100
	chatPreviewRunes = 300 // what a card of a handed-over message needs
)

// handleGetThreadChat is `ton threads chat`: the conversation of a thread, every message in full. Whoever may see
// the thread may read it, like the thread itself.
func (s *Server) handleGetThreadChat(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	q := r.URL.Query()
	number := func(name string, fallback, most int) int {
		if n, err := strconv.Atoi(strings.TrimSpace(q.Get(name))); err == nil && n > 0 {
			return min(n, most)
		}
		return fallback
	}
	ref := strings.TrimSpace(q.Get("ref"))
	turnID := strings.TrimSpace(q.Get("turn"))
	if ref != "" {
		turnID, _, _ = strings.Cut(ref, "/")
	}
	chat, err := s.db.ThreadChat(r.Context(), th, db.ChatQuery{
		Turns: number("turns", chatDefaultTurns, chatMaxTurns), Before: number("before", 0, 1<<30), TurnID: turnID,
	})
	if err == nil && ref != "" {
		chat.Messages = slices.DeleteFunc(chat.Messages, func(m protocol.ChatMessage) bool { return m.Ref != ref })
		if len(chat.Messages) == 0 {
			err = db.ErrNotFound
		}
	}
	if err != nil {
		handleDBError(w, err, "message not found")
		return
	}
	if parseBoolQuery(q, "preview") {
		for i, m := range chat.Messages {
			if text := []rune(m.Text); len(text) > chatPreviewRunes {
				chat.Messages[i].Text = string(text[:chatPreviewRunes]) + " …"
			}
		}
	}
	if from := strings.TrimSpace(q.Get("from")); from != "" {
		chat.Messages = slices.DeleteFunc(chat.Messages, func(m protocol.ChatMessage) bool { return m.From != from })
	}
	writeJSON(w, http.StatusOK, chat)
}
