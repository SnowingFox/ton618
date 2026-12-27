package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// handleGetToolOutput is GET /api/threads/{id}/turns/{turnId}/blocks/{blockId}/output: all that a tool call printed, for a
// step whose output came shortened (shortOutput=1).
func (s *Server) handleGetToolOutput(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, id); !ok {
		return
	}
	blockID, err := url.PathUnescape(chi.URLParam(r, "blockId")) // It holds an id of the agent program, with any characters.
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "the id of this step can't be read")
		return
	}
	out, err := s.db.ToolOutput(r.Context(), id, chi.URLParam(r, "turnId"), blockID)
	if errors.Is(err, db.ErrNotFound) { // Its own code: a page that is refused the thread itself drops all of it.
		writeError(w, http.StatusNotFound, "step_not_found", "the output of this step was not found")
		return
	}
	if err != nil {
		handleDBError(w, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}
