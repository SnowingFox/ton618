package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// PATCH /api/git-hosts/tokens/{id} {allowSandbox}: where the caller's saved token may be used. The
// token itself is write-only and stays as it is; replacing it is a new save for the same host.
func (s *Server) handleUpdateGitHostToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireGitHostSession(w, r); !ok {
		return
	}
	var in struct {
		AllowSandbox *bool `json:"allowSandbox"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.AllowSandbox == nil {
		writeError(w, http.StatusBadRequest, "validation_error", "allowSandbox is required")
		return
	}
	uid, id := s.callerUserID(r), strings.TrimSpace(chi.URLParam(r, "id"))
	if s.db == nil || uid == "" || id == "" {
		writeError(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	row, err := s.db.SetUserGitHostTokenAllowSandbox(r.Context(), uid, id, *in.AllowSandbox)
	if err != nil {
		handleDBError(w, err, "token not found")
		return
	}
	kind, actor := s.requestActor(r)
	s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: s.callerWorkspaceID(r), ActorKind: kind, ActorID: actor,
		Action: "githost.token_update", Resource: "githost_token:" + id, Outcome: "allowed", Detail: map[string]any{"allowSandbox": *in.AllowSandbox}})
	writeJSON(w, http.StatusOK, toGitHostTokenDTO(row))
}
