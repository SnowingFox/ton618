package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	errCodeProjectInUse = "project_in_use"
	projectInUseMessage = "Other people may have work or settings in this project, so only an admin can delete it"
)

// projectDeleter is the person p deletes a project as when they are no admin (db.DeleteProjectAs). "" = p is no person, for
// example the token of a turn.
func (s *Server) projectDeleter(p auth.Principal) string {
	if p.Kind != auth.PrincipalUser {
		return ""
	}
	return s.principalUserID(p)
}

// GET /api/projects/{id}/deletion: whether the caller may delete the project now, and what goes with it.
func (s *Server) handleGetProjectDeletion(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	p, out := auth.FromContext(r.Context()), protocol.ProjectDeletion{}
	var person *string
	if !s.canChangeWorkspaceConfig(p) {
		id := s.projectDeleter(p)
		person = &id
	}
	switch c, err := s.db.LookAtProjectDeletion(r.Context(), proj.ID, person); { // only who may delete it learns how much is in it
	case err == nil:
		out.Allowed, out.Issues, out.Automations = true, c.Issues, c.Automations
	case errors.Is(err, db.ErrProjectInUse):
		out.Reason = projectInUseMessage
	case person != nil && errors.Is(err, db.ErrNotFound):
		out.Reason = adminOnlyMessage
	default:
		handleDBError(w, err, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// DELETE /api/projects/{id}: its issues, automations, environment and project MCP servers go with it, for everyone. So it is
// for admins, for the person of a personal project, and for whoever made it while nobody else uses it (TON-526).
func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	id, p := existing.ID, auth.FromContext(r.Context())
	mayTry := func(p auth.Principal, proj protocol.Project) bool {
		person := s.projectDeleter(p)
		return s.canDecideForProject(p, proj) || (person != "" && proj.CreatedByUserID == person && s.canAccessProject(p, proj))
	}
	if !mayTry(p, existing) && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	if !s.requirePerson(w, r, appAction{"delete a project", "Delete it", "/projects/" + url.PathEscape(existing.ID) + "?tab=settings"}) {
		return
	}
	// The repository's cloud snapshots go with its last project (TON-212); the delete at the
	// service is tried now and retried by the reconciler.
	problem, err := s.deleteAfterSaving(r, func(ctx context.Context, now auth.Principal) (bool, error) {
		p = now // the role they have after the save decides which rule the deletion asks
		proj, err := s.db.GetProject(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			return false, nil
		}
		return err == nil && mayTry(now, proj), err
	}, func(proofs []db.CloudSaveProof) error {
		if s.canChangeWorkspaceConfig(p) {
			return s.db.DeleteProject(r.Context(), id, proofs...)
		}
		return s.db.DeleteProjectAs(r.Context(), id, s.projectDeleter(p), proofs...)
	})
	switch {
	case s.refusedForSharedWork(w, r, problem, err):
		return
	case errors.Is(err, db.ErrProjectInUse):
		s.auditDenied(r, p, "deletion of project "+id+", which others use")
		writeError(w, http.StatusConflict, errCodeProjectInUse, projectInUseMessage)
		return
	case err != nil:
		handleDBError(w, err, "project not found")
		return
	}
	if s.cloud != nil {
		s.cloud.DeleteReleasedSnapshots()
		go s.cloud.KeepProjectSandboxes(context.WithoutCancel(r.Context()), id)
		go s.cloud.CopiesDeleted(context.WithoutCancel(r.Context()))
	}
	s.broadcastProjectsUpdated(existing)
	w.WriteHeader(http.StatusNoContent)
}
