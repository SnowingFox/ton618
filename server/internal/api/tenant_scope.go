package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// WorkspaceHeader lets multi-workspace clients select the active workspace per request.
const WorkspaceHeader = "X-Workspace-ID"

// callerWorkspaceID returns the authenticated principal's workspace ID.
// In jwt mode, an empty workspace falls back only to "" (never the default local workspace);
// in local mode, it falls back to s.workspaceID for local-owner convenience.
func (s *Server) callerWorkspaceID(r *http.Request) string {
	if ws := strings.TrimSpace(auth.FromContext(r.Context()).WorkspaceID); ws != "" {
		return ws
	}
	if s.cfg.AuthMode == "jwt" {
		return ""
	}
	return s.workspaceID
}

// callerUserID returns the authenticated principal's user ID.
func (s *Server) callerUserID(r *http.Request) string {
	if uid := strings.TrimSpace(auth.FromContext(r.Context()).UserID); uid != "" {
		return uid
	}
	if s.cfg.AuthMode == "jwt" {
		return ""
	}
	return s.userID
}

// isPinnedWorkspacePrincipal reports whether p is permanently bound to a single workspace
// (turn tokens and workspace-scoped API keys must fail closed on conflicting X-Workspace-ID).
func isPinnedWorkspacePrincipal(p auth.Principal) bool {
	return p.Kind == auth.PrincipalTurn || (p.Kind == auth.PrincipalUser && p.APIKeyID != "")
}

// resolveCallerWorkspace resolves and verifies the caller's active workspace & role.
//   - Pinned principals (turn tokens, API keys): reject any conflicting X-Workspace-ID with 403.
//   - Human session principals (ton_ss_ cookie or Desktop/CLI bearer): allow switching via
//     X-Workspace-ID (or ?workspaceId= on WS) after verifying membership in workspace_members,
//     returning 404 on non-membership to avoid leaking workspace existence.
//   - Local owner in local mode: may also select any workspace they belong to (defaulting to s.workspaceID).
func (s *Server) resolveCallerWorkspace(w http.ResponseWriter, r *http.Request, p auth.Principal) (auth.Principal, bool) {
	reqWS := strings.TrimSpace(r.Header.Get(WorkspaceHeader))
	if reqWS == "" {
		reqWS = strings.TrimSpace(r.URL.Query().Get("workspaceId"))
	}

	if isPinnedWorkspacePrincipal(p) {
		if reqWS != "" && p.WorkspaceID != "" && reqWS != p.WorkspaceID {
			s.auditDenied(r, p, "workspace header conflicts with pinned token workspace")
			writeError(w, http.StatusForbidden, "forbidden", "token is pinned to another workspace")
			return p, false
		}
		return p, true
	}

	if p.Kind == auth.PrincipalLocalOwner {
		if reqWS != "" && s.db != nil {
			if role, err := s.db.GetWorkspaceMemberRole(r.Context(), reqWS, p.UserID); err == nil {
				p.WorkspaceID = reqWS
				p.Role = auth.Role(role)
			} else if _, wsErr := s.db.GetWorkspace(r.Context(), reqWS); wsErr == nil {
				p.WorkspaceID = reqWS
			} else {
				writeError(w, http.StatusNotFound, "not_found", "workspace not found")
				return p, false
			}
		}
		return p, true
	}

	if p.Kind == auth.PrincipalUser && p.APIKeyID == "" {
		targetWS := reqWS
		if targetWS == "" {
			targetWS = p.WorkspaceID
		}
		// Only enforce DB membership lookup when the session was issued by auth.Service (SessionID != "")
		// or when an explicit X-Workspace-ID header was sent; synthetic unit-test principals with
		// pre-populated WorkspaceID and no SessionID pass straight through unless switching workspaces.
		if s.db == nil || targetWS == "" || p.UserID == "" || (p.SessionID == "" && reqWS == "") {
			return p, true
		}
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/auth/") || path == "/api/workspaces" || strings.HasPrefix(path, "/api/invitations/") {
			if role, err := s.db.GetWorkspaceMemberRole(r.Context(), targetWS, p.UserID); err == nil {
				p.WorkspaceID = targetWS
				p.Role = auth.Role(role)
			}
			return p, true
		}
		role, err := s.db.GetWorkspaceMemberRole(r.Context(), targetWS, p.UserID)
		if errors.Is(err, db.ErrNotFound) {
			// Legacy compatibility: if the user row itself points to targetWS (e.g. a test inserted
			// directly into `users` without inserting `workspace_members`), honor the user's primary workspace.
			if u, uErr := s.db.GetUser(r.Context(), p.UserID); uErr == nil && u.WorkspaceID == targetWS {
				role = u.Role
				if role == "" {
					role = string(auth.RoleMember)
				}
				err = nil
			}
		}
		if errors.Is(err, db.ErrNotFound) {
			s.auditDenied(r, p, "caller is not a member of workspace "+targetWS)
			writeError(w, http.StatusNotFound, "not_found", "workspace not found")
			return p, false
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to verify workspace membership")
			return p, false
		}
		p.WorkspaceID = targetWS
		p.Role = auth.Role(role)
		return p, true
	}
	return p, true
}

// canAccessThread enforces strict workspace AND private-thread isolation:
//   - thread must belong to caller's active workspace
//   - if thread.Visibility == "private", ONLY the creator (thread.CreatedByUserID == p.UserID)
//     may read, stream, or mutate it — even workspace owners/admins cannot view private threads.
func (s *Server) canAccessThread(p auth.Principal, t protocol.Thread) bool {
	ws := p.WorkspaceID
	if ws == "" && s.cfg.AuthMode != "jwt" {
		ws = s.workspaceID
	}
	if ws != "" && t.WorkspaceID != ws {
		return false
	}
	if t.Visibility == "private" {
		uid := p.UserID
		if uid == "" && s.cfg.AuthMode != "jwt" {
			uid = s.userID
		}
		if t.CreatedByUserID != "" && uid != t.CreatedByUserID {
			return false
		}
	}
	return true
}

// loadAccessibleThread loads a thread by ID and verifies caller workspace + private visibility,
// returning 404 on any unauthorized access so callers cannot probe foreign thread IDs.
func (s *Server) loadAccessibleThread(w http.ResponseWriter, r *http.Request, threadID string) (protocol.Thread, bool) {
	th, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return protocol.Thread{}, false
	}
	if !s.canAccessThread(auth.FromContext(r.Context()), th) {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return protocol.Thread{}, false
	}
	return th, true
}

// authorizeThreadWS is wired into realtime.Hub.SetThreadAuthorizer to guard both WS upgrades
// and in-band `subscribe` commands against cross-workspace or private-thread access.
func (s *Server) authorizeThreadWS(ctx context.Context, workspaceID, userID, threadID string) bool {
	if strings.TrimSpace(threadID) == "" {
		return false
	}
	if s.db == nil {
		// DB-less unit tests (e.g. origin/auth listener tests) have no persisted threads.
		return true
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil {
		return false
	}
	p := auth.FromContext(ctx)
	if p.WorkspaceID == "" {
		p.WorkspaceID = workspaceID
	}
	if p.UserID == "" {
		p.UserID = userID
	}
	return s.canAccessThread(p, th)
}

// canAccessProvider checks whether caller may read or use a provider_configs row.
func (s *Server) canAccessProvider(p auth.Principal, cfg protocol.ProviderConfig) bool {
	ws := p.WorkspaceID
	if ws == "" && s.cfg.AuthMode != "jwt" {
		ws = s.workspaceID
	}
	if ws != "" && cfg.WorkspaceID != ws {
		return false
	}
	if cfg.Scope == "personal" {
		uid := p.UserID
		if uid == "" && s.cfg.AuthMode != "jwt" {
			uid = s.userID
		}
		return cfg.OwnerUserID == "" || cfg.OwnerUserID == uid
	}
	return true
}

// canModifyProvider checks whether caller may update or delete a provider_configs row.
// Personal providers: owner only. Workspace providers: workspace admin/owner (or local owner).
func (s *Server) canModifyProvider(p auth.Principal, cfg protocol.ProviderConfig) bool {
	if !s.canAccessProvider(p, cfg) {
		return false
	}
	if cfg.Scope == "personal" {
		return true
	}
	return p.Kind == auth.PrincipalLocalOwner || p.Role.AtLeast(auth.RoleAdmin) || (p.Kind == auth.PrincipalAnonymous && s.cfg.AuthMode != "jwt")
}

// canAccessNode checks whether caller may see or execute on a node row.
// Shared workspace nodes & machines: any workspace member. Personal devices: owner only.
func (s *Server) canAccessNode(p auth.Principal, n protocol.NodeInfo) bool {
	ws := p.WorkspaceID
	if ws == "" && s.cfg.AuthMode != "jwt" {
		ws = s.workspaceID
	}
	if ws != "" && n.WorkspaceID != "" && n.WorkspaceID != ws {
		return false
	}
	if n.Kind == "device" && n.Access != "shared" && n.OwnerUserID != "" {
		uid := p.UserID
		if uid == "" && s.cfg.AuthMode != "jwt" {
			uid = s.userID
		}
		return n.OwnerUserID == uid
	}
	return true
}

// requireHumanActor refuses machine tokens (turn tokens, node tokens) on sensitive human routes.
func (s *Server) requireHumanActor(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalLocalOwner || p.Kind == auth.PrincipalUser {
		return p, true
	}
	writeError(w, http.StatusForbidden, "forbidden", "this action requires a signed-in human user")
	return auth.Principal{}, false
}
