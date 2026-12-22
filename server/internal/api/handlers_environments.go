package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Environments & prebuilds (W3): per-project dev environment recipes, versions with rollback,
// .ton618/setup.json sync and prebuild snapshots.

func (s *Server) mountEnvironmentRoutes(api chi.Router) {
	api.Get("/projects/{id}/environment", s.handleGetProjectEnvironment)
	api.Put("/projects/{id}/environment", s.handleUpdateProjectEnvironment)
	api.Get("/environments/{id}/versions", s.handleListEnvironmentVersions)
	api.Post("/environments/{id}/rollback", s.handleRollbackEnvironment)
	api.Post("/environments/{id}/sync-repo", s.handleSyncEnvironmentRepo)
	api.Get("/environments/{id}/prebuilds", s.handleListPrebuilds)
	api.Post("/environments/{id}/prebuilds", s.handleStartPrebuild)
	api.Get("/prebuilds/{id}", s.handleGetPrebuild)
}

func (s *Server) requireEnvs(w http.ResponseWriter) bool {
	if s.envs == nil {
		writeError(w, http.StatusServiceUnavailable, "environments_unavailable", "dev environments are not configured on this server")
		return false
	}
	return true
}

// requireAccessibleEnvironment 404s unless environment {envID} belongs to the caller's
// workspace (TON-104: environment routes looked rows up by id alone) and its project is one they see.
func (s *Server) requireAccessibleEnvironment(w http.ResponseWriter, r *http.Request, envID string) bool {
	env, err := s.envs.Get(r.Context(), strings.TrimSpace(envID))
	if err != nil {
		writeEnvError(w, err, "environment not found")
		return false
	}
	if !s.inCallerWorkspace(auth.FromContext(r.Context()), env.WorkspaceID) || !s.projectAccessibleBy(r, env.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "environment not found")
		return false
	}
	return true
}

// envAuthor attributes a version to the caller.
func envAuthor(r *http.Request, fallback string) string {
	p := auth.FromContext(r.Context())
	switch {
	case p.Kind == auth.PrincipalTurn:
		return "agent"
	case p.UserID != "":
		return p.UserID
	}
	return fallback
}

func writeEnvError(w http.ResponseWriter, err error, notFound string) {
	var ve *envs.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code": "invalid_environment", "error": ve.Error(), "message": ve.Error(), "problems": ve.Problems,
		})
	case errors.Is(err, envs.ErrInvalidSpec):
		writeError(w, http.StatusBadRequest, "invalid_environment", err.Error())
	case errors.Is(err, envs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", notFound)
	case errors.Is(err, envs.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, envs.ErrRepoUnreadable):
		writeError(w, http.StatusBadGateway, "repo_unreadable", err.Error())
	case errors.Is(err, envs.ErrPrebuildUnavailable):
		writeError(w, http.StatusServiceUnavailable, "prebuilds_unavailable", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func (s *Server) handleGetProjectEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	if _, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id")); !ok {
		return
	}
	env, err := s.envs.GetForProject(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeEnvError(w, err, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, env)
}

func (s *Server) handleUpdateProjectEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	var in struct {
		Spec *machines.EnvironmentSpec `json:"spec"`
		Note string                    `json:"note"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Spec == nil {
		writeError(w, http.StatusBadRequest, "invalid_environment", "spec is required")
		return
	}
	if _, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id")); !ok {
		return
	}
	// TON-126: env vars and setup/startup scripts run in every member's machines and prebuilds.
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	cur, err := s.envs.GetForProject(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeEnvError(w, err, "project not found")
		return
	}
	env, err := s.envs.Update(r.Context(), cur.ID, *in.Spec, envAuthor(r, s.userID), strings.TrimSpace(in.Note))
	if err != nil {
		writeEnvError(w, err, "environment not found")
		return
	}
	writeJSON(w, http.StatusOK, env)
}

func (s *Server) handleListEnvironmentVersions(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	if !s.requireAccessibleEnvironment(w, r, chi.URLParam(r, "id")) {
		return
	}
	vs, err := s.envs.Versions(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeEnvError(w, err, "environment not found")
		return
	}
	writeJSON(w, http.StatusOK, vs)
}

func (s *Server) handleRollbackEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	if !s.requireAccessibleEnvironment(w, r, chi.URLParam(r, "id")) {
		return
	}
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Version <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_version", "version must be a positive integer")
		return
	}
	env, err := s.envs.Rollback(r.Context(), chi.URLParam(r, "id"), in.Version, envAuthor(r, s.userID))
	if err != nil {
		writeEnvError(w, err, "environment or version not found")
		return
	}
	writeJSON(w, http.StatusOK, env)
}

func (s *Server) handleSyncEnvironmentRepo(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	if !s.requireAccessibleEnvironment(w, r, chi.URLParam(r, "id")) {
		return
	}
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	// Returns the (possibly new) Environment like the other environment writes (the TS client
	// types it as Environment); whether a version was saved is in X-Ton618-Sync-Changed.
	res, err := s.envs.SyncRepo(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeEnvError(w, err, "environment not found")
		return
	}
	w.Header().Set("X-Ton618-Sync-Changed", strconv.FormatBool(res.Changed))
	writeJSON(w, http.StatusOK, res.Environment)
}

func (s *Server) handleListPrebuilds(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	if !s.requireAccessibleEnvironment(w, r, chi.URLParam(r, "id")) {
		return
	}
	list, err := s.envs.ListPrebuilds(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeEnvError(w, err, "environment not found")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleStartPrebuild(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	if !s.requireAccessibleEnvironment(w, r, chi.URLParam(r, "id")) {
		return
	}
	var in struct {
		Test bool `json:"test"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if env, err := s.envs.Get(r.Context(), chi.URLParam(r, "id")); err == nil && s.refuseCloudProject(r.Context(), w, env.ProjectID, newCloudMachine) {
		return
	}
	p, err := s.envs.StartPrebuild(r.Context(), chi.URLParam(r, "id"), in.Test, machines.PrebuildTriggerManual)
	if err != nil {
		writeEnvError(w, err, "environment not found")
		return
	}
	writeJSON(w, http.StatusAccepted, p)
}

func (s *Server) handleGetPrebuild(w http.ResponseWriter, r *http.Request) {
	if !s.requireEnvs(w) {
		return
	}
	p, err := s.envs.GetPrebuild(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeEnvError(w, err, "prebuild not found")
		return
	}
	if env, eErr := s.envs.Get(r.Context(), p.EnvironmentID); eErr != nil || !s.inCallerWorkspace(auth.FromContext(r.Context()), env.WorkspaceID) || !s.projectAccessibleBy(r, env.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "prebuild not found")
		return
	}
	writeJSON(w, http.StatusOK, p)
}
