package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

const passwordAuthOpTimeout = 10 * time.Second

// Username + password sign-in (TON-189): a testing convenience behind TON618_PASSWORD_SIGNIN.
// Without the flag s.passwordSvc is nil, the routes are not mounted (404) and
// /api/auth/providers reports password:false.

func (s *Server) mountPasswordAuthRoutes(api chiRouter) {
	if s.passwordSvc == nil {
		return
	}
	api.Post("/auth/password/login", s.handlePasswordLogin)
	api.Post("/auth/password/change", s.handlePasswordChange)
}

func (s *Server) handlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	if s.passwordSvc == nil || s.authSvc == nil || s.db == nil || auth.OnUntrustedListener(r) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		return
	}
	// Public and sets the session cookie: refuse cross-site posts (login CSRF, TON-117).
	if !s.publicBrowserPostOK(w, r) {
		return
	}
	var in struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		DesktopNonce string `json:"desktopNonce"`
		Return       string `json:"return"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	authCtx, cancel := context.WithTimeout(r.Context(), passwordAuthOpTimeout)
	defer cancel()
	userID, err := s.passwordSvc.Authenticate(authCtx, in.Username, in.Password, s.clientIP(r))
	switch {
	case errors.Is(err, auth.ErrPasswordLockedOut):
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, "password_locked_out", err.Error())
		return
	case errors.Is(err, auth.ErrBadCredentials):
		s.auditDenied(r, auth.Principal{Kind: auth.PrincipalAnonymous}, "password sign-in failed")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
		return
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "sign-in is busy right now; try again")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "sign-in is unavailable right now")
		return
	}
	user, err := s.db.GetUser(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "sign-in is unavailable right now")
		return
	}
	activeWS := s.resolveActiveWorkspaceForUser(r.Context(), user)
	if nonce := strings.TrimSpace(in.DesktopNonce); nonce != "" {
		deepLink, err := s.mintDesktopAuthRedirect(r.Context(), "password", user.ID, activeWS, nonce)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "session_failed", "could not start a session")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "desktopUrl": deepLink, "user": user, "workspaceId": activeWS})
		return
	}
	cookieVal, sid, exp, err := s.authSvc.CreateSessionWithKind(r.Context(), activeWS, user.ID, r.UserAgent(), "web")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", "could not start a session")
		return
	}
	s.setSessionCookie(w, r, cookieVal, exp)
	s.auditSession(r, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: activeWS, UserID: user.ID}, "auth.password_signin", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"user":        user,
		"workspaceId": activeWS,
		"csrfToken":   s.authSvc.CSRFTokenForSession(sid),
		"return":      safeReturn(in.Return),
	})
}

// handlePasswordChange is POST /api/auth/password/change for the signed-in user: checks the
// current password, stores the new one and ends the user's other sessions.
func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	if s.passwordSvc == nil || auth.OnUntrustedListener(r) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		return
	}
	p, ok := s.requireInteractiveSession(w, r)
	if !ok {
		return
	}
	var in struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	authCtx, cancel := context.WithTimeout(r.Context(), passwordAuthOpTimeout)
	defer cancel()
	err := s.passwordSvc.ChangePassword(authCtx, p.UserID, in.Current, in.New)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "no_password_account", "this account does not sign in with a password")
		return
	case errors.Is(err, auth.ErrPasswordLockedOut):
		writeError(w, http.StatusTooManyRequests, "password_locked_out", err.Error())
		return
	case errors.Is(err, auth.ErrBadCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "the current password is incorrect")
		return
	case errors.Is(err, auth.ErrPasswordTooShort), errors.Is(err, auth.ErrPasswordTooLong):
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "password change is busy right now; try again")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "could not change the password")
		return
	}
	n, _ := s.authSvc.RevokeOtherSessions(r.Context(), p.UserID, p.SessionID)
	keepCred := realtime.SessionCredential(sessionChain(p.SessionSID, p.SessionID))
	if s.realtimeHub != nil {
		s.realtimeHub.DisconnectUserSessions(p.UserID, keepCred)
	}
	s.disconnectCloudWSUserSessions(p.UserID, keepCred)
	s.auditSession(r, p, "auth.password_changed", map[string]any{"revokedSessions": n, "at": time.Now().UTC().Format(time.RFC3339)})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revokedSessions": n})
}
