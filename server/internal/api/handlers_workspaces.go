package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	list, err := s.db.ListUserWorkspaces(r.Context(), p.UserID)
	if err != nil {
		handleDBError(w, err, "list workspaces failed")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		Name                    string `json:"name"`
		Kind                    string `json:"kind"`
		DefaultThreadVisibility string `json:"defaultThreadVisibility"`
		AllowPrivateThreads     *bool  `json:"allowPrivateThreads"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "workspace name is required")
		return
	}
	kind := "team"
	if in.Kind == "personal" {
		kind = "personal"
	}
	vis := "workspace"
	if in.DefaultThreadVisibility == "private" {
		vis = "private"
	}
	allowPriv := true
	if in.AllowPrivateThreads != nil {
		allowPriv = *in.AllowPrivateThreads
	}
	ws, err := s.db.CreateWorkspaceWithOwner(r.Context(), protocol.Workspace{
		Name:                    name,
		Slug:                    db.MakeWorkspaceSlug(name),
		Kind:                    kind,
		DefaultThreadVisibility: vis,
		AllowPrivateThreads:     allowPriv,
		CreditsFallback:         "ask_before_credits",
	}, p.UserID)
	if err != nil {
		handleDBError(w, err, "create workspace failed")
		return
	}
	s.rotateSessionForWorkspace(w, r, p, ws.ID)
	_ = s.db.SetUserDefaultWorkspace(r.Context(), p.UserID, ws.ID)
	writeJSON(w, http.StatusCreated, ws)
}

func (s *Server) handleUpdateWorkspace(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	role, err := s.db.GetWorkspaceMemberRole(r.Context(), id, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	if err != nil {
		handleDBError(w, err, "workspace lookup failed")
		return
	}
	if p.Kind != auth.PrincipalLocalOwner && !auth.Role(role).AtLeast(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can update workspace settings")
		return
	}
	var in struct {
		Name                    *string `json:"name"`
		Kind                    *string `json:"kind"`
		DefaultThreadVisibility *string `json:"defaultThreadVisibility"`
		AllowPrivateThreads     *bool   `json:"allowPrivateThreads"`
		CreditsFallback         *string `json:"creditsFallback"`
		IssuePrefix             *string `json:"issuePrefix"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.CreditsFallback != nil && !s.requirePerson(w, r, changeCreditsPolicy) {
		return
	}
	patch := db.WorkspacePatch{
		AllowPrivateThreads: in.AllowPrivateThreads,
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		v := strings.TrimSpace(*in.Name)
		patch.Name = &v
	}
	if in.Kind != nil && (*in.Kind == "personal" || *in.Kind == "team") {
		patch.Kind = in.Kind
	}
	if in.DefaultThreadVisibility != nil && (*in.DefaultThreadVisibility == "workspace" || *in.DefaultThreadVisibility == "private") {
		patch.DefaultThreadVisibility = in.DefaultThreadVisibility
	}
	if in.CreditsFallback != nil && (*in.CreditsFallback == "ask_before_credits" || *in.CreditsFallback == "auto_credits" || *in.CreditsFallback == "block") {
		patch.CreditsFallback = in.CreditsFallback
	}
	if in.IssuePrefix != nil {
		if err := setIssuePrefix(&patch, *in.IssuePrefix); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
	}
	ws, err := s.db.UpdateWorkspace(r.Context(), id, patch)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return
	}
	ws.Role = role
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) handleSwitchWorkspace(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		WorkspaceID string `json:"workspaceId"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	wsID := strings.TrimSpace(in.WorkspaceID)
	if wsID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "workspaceId is required")
		return
	}
	role, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	if err != nil {
		handleDBError(w, err, "workspace membership check failed")
		return
	}
	// TON-118: a workspace switch is a privilege change; a browser session gets a new token.
	s.rotateSessionForWorkspace(w, r, p, wsID)
	_ = s.db.SetUserDefaultWorkspace(r.Context(), p.UserID, wsID)
	ws, err := s.db.GetWorkspace(r.Context(), wsID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return
	}
	ws.Role = role
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) handleListWorkspaceMembers(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID); err != nil {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	rows, err := s.db.ListWorkspaceMembers(r.Context(), wsID)
	if err != nil {
		handleDBError(w, err, "list members failed")
		return
	}
	type memberDTO struct {
		UserID      string `json:"userId"`
		Name        string `json:"name"`
		Email       string `json:"email"`
		Role        string `json:"role"`
		AvatarURL   string `json:"avatarUrl,omitempty"`
		GitHubLogin string `json:"githubLogin,omitempty"`
		JoinedAt    string `json:"joinedAt"`
	}
	out := make([]memberDTO, 0, len(rows))
	for _, m := range rows {
		out = append(out, memberDTO{
			UserID: m.UserID, Name: m.Name, Email: m.Email, Role: m.Role,
			AvatarURL: m.AvatarURL, GitHubLogin: m.GitHubLogin,
			JoinedAt: m.JoinedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	targetUserID := strings.TrimSpace(chi.URLParam(r, "userId"))
	callerRole, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	if p.Kind != auth.PrincipalLocalOwner && !auth.Role(callerRole).AtLeast(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "admin access required")
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	newRole := auth.Role(strings.TrimSpace(in.Role))
	if newRole != auth.RoleOwner && newRole != auth.RoleAdmin && newRole != auth.RoleMember {
		writeError(w, http.StatusBadRequest, "validation_error", "role must be owner, admin or member")
		return
	}
	curRole, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, targetUserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "member not found")
		return
	}
	if (newRole == auth.RoleOwner || curRole == string(auth.RoleOwner)) && p.Kind != auth.PrincipalLocalOwner && callerRole != string(auth.RoleOwner) {
		writeError(w, http.StatusForbidden, "forbidden", "only an owner can change owner roles")
		return
	}
	if curRole == string(auth.RoleOwner) && newRole != auth.RoleOwner {
		owners, _ := s.db.CountWorkspaceOwners(r.Context(), wsID)
		if owners <= 1 {
			writeError(w, http.StatusConflict, "last_owner", "the workspace needs at least one owner")
			return
		}
	}
	if err := s.db.SetWorkspaceMemberRole(r.Context(), wsID, targetUserID, string(newRole)); err != nil {
		handleDBError(w, err, "member not found")
		return
	}
	if curRole != string(newRole) && s.authSvc != nil {
		// TON-118: a role change rotates the member's browser sessions on their next request.
		_ = s.authSvc.MarkSessionsForRotation(r.Context(), targetUserID)
	}
	if newRole != auth.Role(curRole) {
		// TON-124: their open sockets were authorized with the old role; they reconnect.
		if s.realtimeHub != nil {
			s.realtimeHub.DisconnectUser(wsID, targetUserID)
		}
		s.disconnectCloudWSUser(wsID, targetUserID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"userId": targetUserID, "role": string(newRole)})
}

func (s *Server) handleRemoveWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	targetUserID := strings.TrimSpace(chi.URLParam(r, "userId"))
	callerRole, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	if targetUserID != p.UserID && p.Kind != auth.PrincipalLocalOwner && !auth.Role(callerRole).AtLeast(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "admin access required")
		return
	}
	curRole, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, targetUserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "member not found")
		return
	}
	if curRole == string(auth.RoleOwner) {
		owners, _ := s.db.CountWorkspaceOwners(r.Context(), wsID)
		if owners <= 1 {
			writeError(w, http.StatusConflict, "last_owner", "cannot remove the last owner")
			return
		}
	}
	if err := s.db.RemoveWorkspaceMember(r.Context(), wsID, targetUserID, p.UserID); err != nil {
		handleDBError(w, err, "member not found")
		return
	}
	s.afterMemberRemoved(r.Context(), wsID, targetUserID)
	// TON-118: end the removed member's sessions that are pointed at this workspace.
	s.revokeRemovedMemberSessions(r.Context(), wsID, targetUserID, targetUserID == p.UserID)
	w.WriteHeader(http.StatusNoContent)
}

type invitationDTO struct {
	ID            string `json:"id"`
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	WorkspaceSlug string `json:"workspaceSlug"`
	Email         string `json:"email"`
	Role          string `json:"role"`
	InvitedByName string `json:"invitedByName,omitempty"`
	ExpiresAt     string `json:"expiresAt"`
	CreatedAt     string `json:"createdAt"`
}

func toInvitationDTO(r db.WorkspaceInvitationRow) invitationDTO {
	return invitationDTO{
		ID: r.ID, WorkspaceID: r.WorkspaceID, WorkspaceName: r.WorkspaceName, WorkspaceSlug: r.WorkspaceSlug,
		Email: r.Email, Role: r.Role, InvitedByName: r.InvitedByName,
		ExpiresAt: r.ExpiresAt.Format(time.RFC3339), CreatedAt: r.CreatedAt.Format(time.RFC3339),
	}
}

func (s *Server) handleListWorkspaceInvitations(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID); err != nil {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	rows, err := s.db.ListWorkspaceInvitations(r.Context(), wsID)
	if err != nil {
		handleDBError(w, err, "list invitations failed")
		return
	}
	out := make([]invitationDTO, 0, len(rows))
	for _, inv := range rows {
		out = append(out, toInvitationDTO(inv))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateWorkspaceInvitation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	role, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	if p.Kind != auth.PrincipalLocalOwner && !auth.Role(role).AtLeast(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can invite members")
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	email, err := auth.NormalizeEmail(in.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_email", err.Error())
		return
	}
	invRole := "member"
	if in.Role == "admin" {
		invRole = "admin"
	}
	rawTok, err := secureRandomHex(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not create invitation")
		return
	}
	inv, err := s.db.CreateWorkspaceInvitation(r.Context(), db.WorkspaceInvitationRow{
		WorkspaceID:     wsID,
		Email:           email,
		Role:            invRole,
		InvitedByUserID: p.UserID,
		TokenHash:       auth.HashSecret(rawTok),
	})
	if err != nil {
		handleDBError(w, err, "create invitation failed")
		return
	}
	s.membersChanged(wsID)
	// Promote workspace to kind='team' automatically if it was personal.
	teamKind := "team"
	_, _ = s.db.UpdateWorkspace(r.Context(), wsID, db.WorkspacePatch{Kind: &teamKind})

	if s.mailer != nil {
		inviter, _ := s.db.GetUser(r.Context(), p.UserID)
		inviteURL := s.requestOrigin(r) + "/invitations?invite=" + url.QueryEscape(inv.ID)
		go func(to, fromName, wsName, link string) {
			c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = s.mailer.Send(c, auth.BuildWorkspaceInviteEmail(to, fromName, wsName, link))
		}(email, inviter.Name, inv.WorkspaceName, inviteURL)
	}
	writeJSON(w, http.StatusCreated, toInvitationDTO(inv))
}

func (s *Server) handleRevokeWorkspaceInvitation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	invID := strings.TrimSpace(chi.URLParam(r, "invId"))
	role, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	}
	if p.Kind != auth.PrincipalLocalOwner && !auth.Role(role).AtLeast(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "admin access required")
		return
	}
	if err := s.db.RevokeWorkspaceInvitation(r.Context(), wsID, invID); err != nil {
		handleDBError(w, err, "invitation not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListPendingInvitations(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	u, err := s.db.GetUser(r.Context(), p.UserID)
	if err != nil || u.EmailVerifiedAt == "" {
		writeJSON(w, http.StatusOK, []invitationDTO{})
		return
	}
	rows, err := s.db.ListPendingInvitationsForEmail(r.Context(), u.Email)
	if err != nil {
		handleDBError(w, err, "list pending invitations failed")
		return
	}
	out := make([]invitationDTO, 0, len(rows))
	for _, inv := range rows {
		out = append(out, toInvitationDTO(inv))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	invID := strings.TrimSpace(chi.URLParam(r, "id"))
	u, err := s.db.GetUser(r.Context(), p.UserID)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	if u.EmailVerifiedAt == "" {
		writeError(w, http.StatusForbidden, "email_not_verified", "verify your email address before accepting workspace invitations")
		return
	}
	inv, err := s.db.AcceptWorkspaceInvitation(r.Context(), invID, p.UserID, u.Email)
	if err != nil {
		if errors.Is(err, db.ErrEmailNotVerified) {
			writeError(w, http.StatusForbidden, "email_not_verified", "verify your email address before accepting workspace invitations")
			return
		}
		if errors.Is(err, db.ErrInvitationRemovedMember) {
			writeError(w, http.StatusForbidden, "invitation_removed",
				"You were removed from this workspace, so this invitation no longer works for you. Ask an admin for a new one.")
			return
		}
		handleDBError(w, err, "invitation not found or expired")
		return
	}
	s.membersChanged(inv.WorkspaceID)
	s.rotateSessionForWorkspace(w, r, p, inv.WorkspaceID)
	_ = s.db.SetUserDefaultWorkspace(r.Context(), p.UserID, inv.WorkspaceID)
	writeJSON(w, http.StatusOK, toInvitationDTO(inv))
}

func (s *Server) handleDeclineInvitation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	invID := strings.TrimSpace(chi.URLParam(r, "id"))
	u, err := s.db.GetUser(r.Context(), p.UserID)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	if u.EmailVerifiedAt == "" {
		writeError(w, http.StatusForbidden, "email_not_verified", "verify your email address before managing workspace invitations")
		return
	}
	inv, err := s.db.GetWorkspaceInvitation(r.Context(), invID)
	if err != nil || !strings.EqualFold(inv.Email, u.Email) {
		writeError(w, http.StatusNotFound, "not_found", "invitation not found")
		return
	}
	if err := s.db.RevokeWorkspaceInvitation(r.Context(), inv.WorkspaceID, invID); err != nil {
		handleDBError(w, err, "invitation not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
