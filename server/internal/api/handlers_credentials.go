package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/grants"
)

func (s *Server) grantsReady(w http.ResponseWriter) bool {
	if s.grantStore == nil {
		writeError(w, http.StatusServiceUnavailable, "grants_unavailable", "Permissions are not configured on this server")
		return false
	}
	return true
}

// handleListPermissionConnectors lists connectors with their connected accounts.
func (s *Server) handleListPermissionConnectors(w http.ResponseWriter, r *http.Request) {
	if !s.grantsReady(w) {
		return
	}
	infos, err := s.grantStore.Connectors(r.Context(), s.requestWorkspaceID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, infos)
}

// handleDiscoverPermissionConnector finds the connector's accounts without user input (GitHub:
// the host's `gh` logins) and returns the connector's accounts (admin).
func (s *Server) handleDiscoverPermissionConnector(w http.ResponseWriter, r *http.Request) {
	if !s.grantsReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	id := grants.ConnectorID(strings.TrimSpace(chi.URLParam(r, "id")))
	accounts, err := s.grantStore.Discover(r.Context(), s.requestWorkspaceID(r), id)
	switch {
	case errors.Is(err, grants.ErrUnknownConnector):
		writeError(w, http.StatusNotFound, "unknown_connector", err.Error())
		return
	case errors.Is(err, grants.ErrNoAccount):
		writeError(w, http.StatusConflict, "no_account", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "discover_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, accounts)
}

func (s *Server) handleListGrants(w http.ResponseWriter, r *http.Request) {
	if !s.grantsReady(w) {
		return
	}
	list, err := s.grantStore.Grants(r.Context(), s.requestWorkspaceID(r), grants.ConnectorID(strings.TrimSpace(r.URL.Query().Get("connector"))))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateGrant(w http.ResponseWriter, r *http.Request) {
	if !s.grantsReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	var in grants.CreateGrantInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	kind, actor := s.requestActor(r)
	g, err := s.grantStore.CreateGrant(r.Context(), s.requestWorkspaceID(r), in, kind, actor)
	if errors.Is(err, grants.ErrInvalidGrant) {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) handleDeleteGrant(w http.ResponseWriter, r *http.Request) {
	if !s.grantsReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	kind, actor := s.requestActor(r)
	err := s.grantStore.DeleteGrant(r.Context(), s.requestWorkspaceID(r), strings.TrimSpace(chi.URLParam(r, "id")), kind, actor)
	if errors.Is(err, grants.ErrGrantNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "grant not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCheckGrant answers whether a principal may act on a resource, with the reason. It
// decides exactly as the credential broker does but mints nothing.
func (s *Server) handleCheckGrant(w http.ResponseWriter, r *http.Request) {
	if !s.grantsReady(w) {
		return
	}
	var in struct {
		Connector     grants.ConnectorID `json:"connector"`
		Resource      string             `json:"resource"`
		Action        grants.Action      `json:"action"`
		PrincipalType string             `json:"principalType"`
		PrincipalID   string             `json:"principalId"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(string(in.Connector)) == "" || strings.TrimSpace(in.Resource) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "connector and resource are required")
		return
	}
	if in.Action == "" {
		in.Action = grants.ActionRead
	}
	if !grants.ValidAction(in.Action) {
		writeError(w, http.StatusBadRequest, "validation_error", "action must be read, write or admin")
		return
	}
	wsID := s.requestWorkspaceID(r)
	if in.PrincipalType == "" {
		in.PrincipalType = grants.PrincipalWorkspace
	}
	if !grants.ValidPrincipalType(in.PrincipalType) {
		writeError(w, http.StatusBadRequest, "validation_error", "principalType must be one of workspace, user, project, machine, thread, api_key")
		return
	}
	if in.PrincipalID == "" {
		if in.PrincipalType != grants.PrincipalWorkspace {
			writeError(w, http.StatusBadRequest, "validation_error", "principalId is required")
			return
		}
		in.PrincipalID = wsID
	}
	d, _, _, err := s.grantStore.Decide(r.Context(), grants.Request{
		WorkspaceID: wsID,
		Connector:   in.Connector,
		Resource:    in.Resource,
		Action:      in.Action,
		Principals:  []grants.PrincipalRef{{Type: in.PrincipalType, ID: in.PrincipalID}},
		Purpose:     "check",
	})
	if err != nil && !errors.Is(err, grants.ErrDenied) && !errors.Is(err, grants.ErrNoAccount) && !errors.Is(err, grants.ErrUnknownConnector) {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d)
}
