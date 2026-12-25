package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// previewLinkNote answers an agent that asked for a port preview for everybody with the link.
const previewLinkNote = "People who can open this thread can open this preview. The thread's owner can open it to anyone with the link, in the preview's ⋯ menu."

// agentPreviewVisibility is who can open a preview that an agent makes. A port for everybody with the link is a person's
// choice (handleSetPreviewVisibility): an agent that asks for it gets the thread's people, and a note that says so.
func agentPreviewVisibility(kind protocol.SandboxPreviewKind, raw string) (vis protocol.SandboxPreviewVisibility, note string, err error) {
	if strings.TrimSpace(raw) == "" {
		return protocol.DefaultSandboxPreviewVisibility(kind), "", nil
	}
	vis, err = ValidatePreviewVisibility(raw)
	if err == nil && kind == protocol.SandboxPreviewKindPort && vis == protocol.SandboxPreviewVisibilityLink {
		return protocol.SandboxPreviewVisibilityWorkspace, previewLinkNote, nil
	}
	return vis, "", err
}

// PATCH /api/previews/{id} {"visibility": "workspace"|"link"}: a person who may revoke a port preview decides who can open
// it, in the app. Never an agent, an API key or the sign-in of the `ton` CLI, which agents on that computer use too.
func (s *Server) handleSetPreviewVisibility(w http.ResponseWriter, r *http.Request) {
	if s.isAgentRequest(r) || strings.TrimSpace(r.Header.Get(ActingThreadHeader)) != "" {
		s.auditDenied(r, auth.FromContext(r.Context()), "agent attempted PATCH /api/previews/{id}")
		writeError(w, http.StatusForbidden, "person_only", "only a person can change who can open a preview")
		return
	}
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok {
		return
	}
	if p.ClientKind == "cli" {
		writeError(w, http.StatusForbidden, "person_only", "change who can open a preview in the app")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !ValidatePreviewToken(id) || s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	preview, err := s.db.GetSandboxPreview(r.Context(), id)
	if err != nil || preview.RevokedAt != nil || !s.canViewRestrictedPreview(r.Context(), p, preview) {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	th, err := s.db.GetThread(r.Context(), preview.ThreadID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	if !s.isPreviewOwner(r.Context(), p, preview) && !s.canWriteThread(r.Context(), p, th) {
		writeError(w, http.StatusForbidden, "forbidden", "you don't have permission to change this preview")
		return
	}
	var in struct {
		Visibility protocol.SandboxPreviewVisibility `json:"visibility"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON request body")
		return
	}
	if in.Visibility != protocol.SandboxPreviewVisibilityWorkspace && in.Visibility != protocol.SandboxPreviewVisibilityLink {
		writeError(w, http.StatusBadRequest, "invalid_visibility", "visibility must be workspace or link")
		return
	}
	if preview.Kind != protocol.SandboxPreviewKindPort {
		writeError(w, http.StatusBadRequest, "not_a_port_preview", "only a port preview can be changed")
		return
	}
	if in.Visibility == protocol.SandboxPreviewVisibilityLink {
		if row := s.resolvePreviewSandbox(r.Context(), preview); row != nil {
			// seesPortPreview would refuse everybody else anyway.
			shared, err := s.diskIsShared(r.Context(), row.ID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "db_error", "failed to change the preview")
				return
			}
			if shared {
				writeError(w, http.StatusConflict, "sandbox_shared", "Other threads work in this sandbox too, so its previews can't be opened to anyone with the link")
				return
			}
		}
	}
	changed, err := s.db.SetSandboxPreviewVisibility(r.Context(), id, in.Visibility)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", "failed to change the preview")
		return
	}
	s.audit(r, "preview.visibility", "thread:"+preview.ThreadID, "allowed", map[string]any{"from": preview.Visibility, "to": changed.Visibility, "port": preview.Port})
	s.broadcastPreviewUpdated(r.Context(), th)
	writeJSON(w, http.StatusOK, s.sandboxPreviewView(r.Context(), p, changed))
}
