package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// WhoAmI is GET /api/auth/whoami (packages/core/protocol/auth.ts WhoAmI).
type WhoAmI struct {
	Kind                 auth.PrincipalKind `json:"kind"`
	WorkspaceID          string             `json:"workspaceId"`
	UserID               string             `json:"userId,omitempty"`
	Role                 auth.Role          `json:"role,omitempty"`
	Operator             bool               `json:"operator"`
	WorkspaceKind        string             `json:"workspaceKind,omitempty"`
	WorkspaceMemberCount int                `json:"workspaceMemberCount,omitempty"`
	APIKeyID             string             `json:"apiKeyId,omitempty"`
	Scopes               []auth.Scope       `json:"scopes,omitempty"`
	NodeID               string             `json:"nodeId,omitempty"`
	MachineID            string             `json:"machineId,omitempty"`
	ThreadID             string             `json:"threadId,omitempty"`
	TurnID               string             `json:"turnId,omitempty"`
}

// GET /api/auth/whoami
func (s *Server) handleWhoAmI(w http.ResponseWriter, r *http.Request) {
	p, err := s.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, auth.UnauthorizedCode(err), err.Error())
		return
	}
	out := WhoAmI{
		Kind: p.Kind, WorkspaceID: p.WorkspaceID, UserID: p.UserID, Role: p.Role,
		Operator: s.isBillingOperatorPrincipal(p),
		APIKeyID: p.APIKeyID, Scopes: p.Scopes, NodeID: p.NodeID, MachineID: p.MachineID,
		ThreadID: p.ThreadID, TurnID: p.TurnID,
	}
	if s.db != nil && p.Kind != auth.PrincipalNode && p.Kind != auth.PrincipalTurn {
		wsID := p.WorkspaceID
		if wsID == "" {
			wsID = s.workspaceID
		}
		if kind, members, err := s.db.WorkspaceKindAndMemberCount(r.Context(), wsID); err == nil {
			out.WorkspaceKind = kind
			out.WorkspaceMemberCount = members
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// apiKeysCaller returns the caller allowed to manage API keys (users only) or writes 403.
func (s *Server) apiKeysCaller(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	if s.authSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "API keys need the auth service")
		return auth.Principal{}, false
	}
	return s.requireUser(w, r)
}

// GET /api/api-keys
func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiKeysCaller(w, r)
	if !ok {
		return
	}
	keys, err := s.authSvc.ListAPIKeys(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

// POST /api/api-keys → CreatedApiKey (the secret is returned once).
func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiKeysCaller(w, r)
	if !ok {
		return
	}
	var in auth.CreateAPIKeyInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	created, err := s.authSvc.CreateAPIKey(r.Context(), p, in)
	switch {
	case errors.Is(err, auth.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	case errors.Is(err, auth.ErrForbidden):
		s.auditAPIKey(r, p, "api_key.create", "", "denied", map[string]any{"reason": err.Error(), "scopes": in.Scopes})
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	s.auditAPIKey(r, p, "api_key.create", created.Key.ID, "allowed", map[string]any{
		"name": created.Key.Name, "prefix": created.Key.Prefix, "scopes": created.Key.Scopes, "kind": created.Key.Kind,
	})
	writeJSON(w, http.StatusCreated, created)
}

// DELETE /api/api-keys/{id}
func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiKeysCaller(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	revoked, err := s.authSvc.RevokeAPIKey(r.Context(), p, id)
	if err != nil {
		handleDBError(w, err, "API key not found")
		return
	}
	s.auditAPIKey(r, p, "api_key.revoke", revoked.ID, "allowed", map[string]any{"name": revoked.Name, "prefix": revoked.Prefix})
	// TON-124: sockets opened with the key stop streaming now, not when they reconnect.
	s.closeCredentialSockets(realtime.APIKeyCredential(revoked.ID))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditAPIKey(r *http.Request, p auth.Principal, action, keyID, outcome string, detail map[string]any) {
	actorKind, actorID := s.requestActor(r)
	ws := p.WorkspaceID
	if ws == "" {
		ws = s.workspaceID
	}
	resource := "api_key"
	if keyID != "" {
		resource += ":" + keyID
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: ws, ActorKind: actorKind, ActorID: actorID,
		Action: action, Resource: resource, Outcome: outcome, Detail: detail,
	})
}
