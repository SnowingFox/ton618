package api

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const maxDisplayNameRunes = 80

// PATCH /api/auth/me {name}: the name that a person chose stays when they sign in again (TON-622).
func (s *Server) handleUpdateOwnProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxDisplayNameRunes {
		writeError(w, http.StatusBadRequest, "validation_error", "a name has 1 to 80 characters")
		return
	}
	u, err := s.db.SetOwnProfile(r.Context(), p.UserID, &name, nil)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleSetOwnPicture(w http.ResponseWriter, r *http.Request) {
	s.changeOwnPicture(w, r, s.storePicture)
}

func (s *Server) handleRemoveOwnPicture(w http.ResponseWriter, r *http.Request) {
	s.changeOwnPicture(w, r, nil)
}

// changeOwnPicture: without store the picture is taken away.
func (s *Server) changeOwnPicture(w http.ResponseWriter, r *http.Request, store func(http.ResponseWriter, *http.Request) string) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	before, err := s.db.GetUser(r.Context(), p.UserID)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	address := ""
	if store != nil {
		if address = store(w, r); address == "" {
			return
		}
	}
	var u protocol.User
	if u, err = s.db.SetOwnProfile(r.Context(), p.UserID, nil, &address); err != nil {
		s.dropPicture(r.Context(), address)
		handleDBError(w, err, "user not found")
		return
	}
	s.dropPicture(r.Context(), before.AvatarURL)
	writeJSON(w, http.StatusOK, u)
}
