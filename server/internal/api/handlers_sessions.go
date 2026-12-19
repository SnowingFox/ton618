package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Sessions (TON-118): a signed-in person sees where they are signed in (browsers, the desktop
// app, the CLI) and can end any of those sessions, or all of them but the current one.
//
//	GET    /api/auth/sessions          → [{id, clientKind, userAgent, createdAt, lastSeenAt, expiresAt, current}]
//	DELETE /api/auth/sessions/{id}     → 204 (ends that session; 404 when it is not yours)
//	POST   /api/auth/sessions/revoke-others → {revoked: n} (sign out everywhere else)
//
// Only an interactive session (cookie or desktop/CLI session token) may use them, never an API
// key: a leaked key must not be able to sign its owner out or see their devices.

// SessionView is the wire shape of a session (packages/core/protocol/auth.ts AuthSession).
type SessionView struct {
	ID         string `json:"id"`
	ClientKind string `json:"clientKind"`
	UserAgent  string `json:"userAgent,omitempty"`
	CreatedAt  string `json:"createdAt"`
	LastSeenAt string `json:"lastSeenAt"`
	ExpiresAt  string `json:"expiresAt"`
	Current    bool   `json:"current"`
}

// requireInteractiveSession admits a signed-in person on a session (cookie or session bearer
// token), not an API key, turn token or local-owner fallback.
func (s *Server) requireInteractiveSession(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalUser || p.APIKeyID != "" || p.SessionID == "" || p.UserID == "" {
		writeError(w, http.StatusForbidden, "forbidden", "this needs a signed-in session, not an API key")
		return auth.Principal{}, false
	}
	if s.authSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable")
		return auth.Principal{}, false
	}
	return p, true
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveSession(w, r)
	if !ok {
		return
	}
	rows, err := s.authSvc.ListSessions(r.Context(), p.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list sessions")
		return
	}
	out := make([]SessionView, 0, len(rows))
	for _, row := range rows {
		if row.IsMock && !s.devAuth {
			continue
		}
		out = append(out, SessionView{
			ID: row.ID, ClientKind: row.ClientKind, UserAgent: row.UserAgent,
			CreatedAt:  row.CreatedAt.UTC().Format(time.RFC3339),
			LastSeenAt: row.LastSeenAt.UTC().Format(time.RFC3339),
			ExpiresAt:  row.ExpiresAt.UTC().Format(time.RFC3339),
			Current:    row.ID == p.SessionID || (p.SessionSID != "" && row.SID == p.SessionSID),
		})
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveSession(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "session id is required")
		return
	}
	chain, err := s.authSvc.RevokeUserSession(r.Context(), p.UserID, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "could not end the session")
		return
	}
	current := id == p.SessionID || (chain != "" && chain == p.SessionSID)
	s.auditSession(r, p, "auth.session_revoked", map[string]any{"sessionId": id, "current": current})
	s.closeSessionSockets(sessionChain(chain, id)) // TON-124: its open sockets end too
	if current && auth.BearerToken(r) == "" {
		// Ending the current browser session signs this tab out too.
		http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveSession(w, r)
	if !ok {
		return
	}
	n, err := s.authSvc.RevokeOtherSessions(r.Context(), p.UserID, p.SessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not end the other sessions")
		return
	}
	s.auditSession(r, p, "auth.sessions_revoked", map[string]any{"revoked": n})
	keepCred := realtime.SessionCredential(sessionChain(p.SessionSID, p.SessionID))
	if s.realtimeHub != nil {
		// TON-124: the ended sessions' open sockets close too; this one's stay.
		s.realtimeHub.DisconnectUserSessions(p.UserID, keepCred)
	}
	s.cloudWS.disconnectUserSessions(p.UserID, keepCred)
	writeJSON(w, http.StatusOK, map[string]any{"revoked": n})
}

// rotateSessionForWorkspace points the caller's session at workspaceID. A browser (cookie)
// session gets a fresh token and cookie (TON-118, review A7: rotate on a privilege change); a
// desktop or CLI bearer session cannot receive a new token from this response, so it is
// switched in place. It returns the principal's session id after the change.
func (s *Server) rotateSessionForWorkspace(w http.ResponseWriter, r *http.Request, p auth.Principal, workspaceID string) string {
	if p.SessionID == "" || s.authSvc == nil || workspaceID == "" {
		return p.SessionID
	}
	if auth.BearerToken(r) == "" && auth.SessionToken(r) != "" && !p.IsMock && !p.SessionSuperseded {
		if tok, newID, exp, err := s.authSvc.RotateSession(r.Context(), p.SessionID, workspaceID); err == nil {
			s.setSessionCookie(w, r, tok, exp)
			return newID
		}
	}
	_ = s.authSvc.SwitchSessionWorkspace(r.Context(), p.SessionID, workspaceID)
	return p.SessionID
}

// rotatePendingSession gives a browser session whose user had a role change a new token on
// this request (auth.Principal.SessionRotate). Called by the auth middleware.
func (s *Server) rotatePendingSession(w http.ResponseWriter, r *http.Request, p auth.Principal) auth.Principal {
	if !p.SessionRotate || p.SessionID == "" || s.authSvc == nil || auth.BearerToken(r) != "" || auth.SessionToken(r) == "" || p.IsMock {
		return p
	}
	// "" keeps the session's stored active workspace: this request's X-Workspace-ID header
	// must not move the session.
	if tok, newID, exp, err := s.authSvc.RotateSession(r.Context(), p.SessionID, ""); err == nil {
		s.setSessionCookie(w, r, tok, exp)
		p.SessionID, p.SessionSuperseded = newID, false
	}
	p.SessionRotate = false
	return p
}

// revokeRemovedMemberSessions ends the sessions a removed member has pointed at the workspace
// (TON-118). Their sessions in other workspaces stay; those never reach this workspace again
// because every request re-checks membership. A member who leaves on their own is not signed
// out: their sessions move to their own workspace on their next request (resolveSessionToken).
func (s *Server) revokeRemovedMemberSessions(ctx context.Context, workspaceID, userID string, selfRemoval bool) int64 {
	if s.authSvc == nil || selfRemoval {
		return 0
	}
	n, _ := s.authSvc.RevokeSessionsForWorkspace(ctx, userID, workspaceID)
	return n
}

func (s *Server) auditSession(r *http.Request, p auth.Principal, action string, detail map[string]any) {
	if s.telemetry == nil {
		return
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: p.WorkspaceID, ActorKind: string(p.Kind), ActorID: p.UserID,
		Action: action, Resource: "user:" + p.UserID, Outcome: "allowed", Detail: detail,
	})
}
