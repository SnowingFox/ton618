package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// SessionCookie is the browser session cookie set by sign-in.
const SessionCookie = "ton618_session"

// SessionPrefix marks session tokens (the cookie value or Desktop/CLI bearer token).
const SessionPrefix = "ton_ss_"

// CSRFHeader is the header carrying the session-bound CSRF token on cookie mutations.
const CSRFHeader = "X-Ton618-CSRF"

// SessionTTL is how long a session lasts (slid forward during active use).
const SessionTTL = 30 * 24 * time.Hour

// ErrNoSession means the request carries no (usable) session cookie.
var ErrNoSession = errors.New("no session")

// SessionStore is the persistence sessions need (satisfied by *db.DB).
type SessionStore interface {
	CreateSession(ctx context.Context, s db.SessionRow) (db.SessionRow, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (db.SessionRow, error)
	TouchSession(ctx context.Context, id string, at time.Time) error
	RevokeSession(ctx context.Context, tokenHash string, at time.Time) error
	GetGitHubUser(ctx context.Context, userID string) (db.GitHubUserRow, error)
}

// ExtendedSessionStore is optionally satisfied by *db.DB for sliding renewal and workspace switching.
type ExtendedSessionStore interface {
	ExtendSession(ctx context.Context, id string, lastSeen, expiresAt time.Time) error
	UpdateSessionActiveWorkspace(ctx context.Context, id, workspaceID string) error
	GetWorkspaceMemberRole(ctx context.Context, workspaceID, userID string) (string, error)
}

// SetSessionStore enables browser/desktop sessions.
func (s *Service) SetSessionStore(st SessionStore) { s.sessions = st }

// CreateSession starts a web session for a user and returns the token (shown once).
func (s *Service) CreateSession(ctx context.Context, workspaceID, userID, userAgent string) (string, time.Time, error) {
	tok, _, exp, err := s.CreateSessionWithKind(ctx, workspaceID, userID, userAgent, "web")
	return tok, exp, err
}

// CreateSessionWithKind starts a session tagged with clientKind ("web"|"desktop"|"cli").
func (s *Service) CreateSessionWithKind(ctx context.Context, workspaceID, userID, userAgent, clientKind string) (string, string, time.Time, error) {
	return s.createSession(ctx, workspaceID, userID, userAgent, clientKind, false)
}

// CreateMockSession starts a developer mock sign-in web session (sessions.is_mock). It is
// refused unless TON618_DEV_AUTH is enabled, and the session stops resolving the moment the
// server runs without it.
func (s *Service) CreateMockSession(ctx context.Context, workspaceID, userID, userAgent string) (string, string, time.Time, error) {
	if !s.devAuth {
		return "", "", time.Time{}, ErrMockDisabled
	}
	return s.createSession(ctx, workspaceID, userID, userAgent, "web", true)
}

func (s *Service) createSession(ctx context.Context, workspaceID, userID, userAgent, clientKind string, mock bool) (string, string, time.Time, error) {
	if s.sessions == nil {
		return "", "", time.Time{}, errors.New("sessions are not configured")
	}
	tok, err := NewSecret(SessionPrefix)
	if err != nil {
		return "", "", time.Time{}, err
	}
	if clientKind == "" {
		clientKind = "web"
	}
	sid := uuid.NewString()
	exp := s.now().Add(SessionTTL)
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	row, err := s.sessions.CreateSession(ctx, db.SessionRow{
		SID:               sid,
		UserID:            userID,
		WorkspaceID:       workspaceID,
		ActiveWorkspaceID: workspaceID,
		ClientKind:        clientKind,
		TokenHash:         HashSecret(tok),
		UserAgent:         userAgent,
		ExpiresAt:         exp,
		IsMock:            mock,
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return tok, row.SID, exp, nil
}

// RevokeSessionToken ends the session behind a cookie or bearer value.
func (s *Service) RevokeSessionToken(ctx context.Context, token string) error {
	if s.sessions == nil || !strings.HasPrefix(token, SessionPrefix) {
		return nil
	}
	return s.sessions.RevokeSession(ctx, HashSecret(token), s.now())
}

// SwitchSessionWorkspace updates the active workspace on a persisted session.
func (s *Service) SwitchSessionWorkspace(ctx context.Context, sessionID, workspaceID string) error {
	if ext, ok := s.sessions.(ExtendedSessionStore); ok && sessionID != "" && workspaceID != "" {
		return ext.UpdateSessionActiveWorkspace(ctx, sessionID, workspaceID)
	}
	return nil
}

// CSRFTokenForSession returns a deterministic HMAC-SHA256 token bound to the session's stable sid.
func (s *Service) CSRFTokenForSession(sid string) string {
	if sid == "" {
		return ""
	}
	mac := hmac.New(sha256.New, s.csrfKey())
	mac.Write([]byte("ton618-csrf-v1:"))
	mac.Write([]byte(sid))
	return hex.EncodeToString(mac.Sum(nil))
}

// ValidCSRFToken checks token against sid in constant time.
func (s *Service) ValidCSRFToken(sid, token string) bool {
	if sid == "" || token == "" {
		return false
	}
	want := s.CSRFTokenForSession(sid)
	return subtle.ConstantTimeCompare([]byte(want), []byte(strings.TrimSpace(token))) == 1
}

// SessionToken returns the session cookie value of r ("" when none).
func SessionToken(r *http.Request) string {
	c, err := r.Cookie(SessionCookie)
	if err != nil || !strings.HasPrefix(c.Value, SessionPrefix) {
		return ""
	}
	return c.Value
}

// MockSessionCookie carries developer mock sign-in sessions (TON618_DEV_AUTH). It is separate
// from SessionCookie because browsers share cookies across ports of one host: a mock sign-in
// on the dev-mock server (127.0.0.1:8628) must never reach the everyday server on :8618, which
// does not even read this cookie.
const MockSessionCookie = "ton618_mock_session"

// MockSessionToken returns the mock session cookie value of r ("" when none).
func MockSessionToken(r *http.Request) string {
	c, err := r.Cookie(MockSessionCookie)
	if err != nil || !strings.HasPrefix(c.Value, SessionPrefix) {
		return ""
	}
	return c.Value
}

// resolveSession turns a session cookie into a user principal. The mock session cookie is
// only read while developer mock sign-in is enabled, and then wins over the real one (a real
// cookie left by another server on the same host must not hide the mock sign-in).
func (s *Service) resolveSession(r *http.Request) (Principal, error) {
	tok := ""
	if s.devAuth {
		tok = MockSessionToken(r)
	}
	if tok == "" {
		tok = SessionToken(r)
	}
	if tok == "" || s.sessions == nil {
		return Principal{}, ErrNoSession
	}
	return s.resolveSessionToken(r.Context(), tok)
}

// resolveSessionToken turns a raw ton_ss_ token (from cookie or Desktop/CLI Authorization Bearer)
// into a Principal with SessionID, SessionSID, ActiveWorkspaceID, and workspace member role.
func (s *Service) resolveSessionToken(ctx context.Context, tok string) (Principal, error) {
	if s.sessions == nil || !strings.HasPrefix(tok, SessionPrefix) {
		return Principal{}, ErrInvalidToken
	}
	row, err := s.sessions.GetSessionByTokenHash(ctx, HashSecret(tok))
	if errors.Is(err, db.ErrNotFound) {
		return Principal{}, ErrInvalidToken
	}
	if err != nil {
		return Principal{}, err
	}
	now := s.now()
	if row.RevokedAt != nil {
		return Principal{}, ErrRevoked
	}
	if !now.Before(row.ExpiresAt) {
		return Principal{}, ErrExpired
	}
	// Developer mock sign-in sessions (and any session of a mock user) only resolve while
	// TON618_DEV_AUTH is enabled; a real deployment never accepts them.
	isMock := row.IsMock || row.UserIsMock
	if isMock && !s.devAuth {
		return Principal{}, ErrMockDisabled
	}
	u, err := s.sessions.GetGitHubUser(ctx, row.UserID)
	if errors.Is(err, db.ErrNotFound) {
		return Principal{}, ErrInvalidToken
	}
	if err != nil {
		return Principal{}, err
	}

	// Sliding renewal when more than half the TTL has elapsed; otherwise throttled touch.
	if ext, ok := s.sessions.(ExtendedSessionStore); ok && row.ExpiresAt.Sub(now) < SessionTTL/2 {
		nextExp := now.Add(SessionTTL)
		s.touch("ss:"+row.ID, now, func(ctx context.Context) error { return ext.ExtendSession(ctx, row.ID, now, nextExp) })
	} else {
		s.touch("ss:"+row.ID, now, func(ctx context.Context) error { return s.sessions.TouchSession(ctx, row.ID, now) })
	}

	wsID := row.ActiveWorkspaceID
	if wsID == "" {
		wsID = row.WorkspaceID
	}
	role := Role(u.Role)
	if ext, ok := s.sessions.(ExtendedSessionStore); ok && wsID != "" {
		if mRole, err := ext.GetWorkspaceMemberRole(ctx, wsID, row.UserID); err == nil && mRole != "" {
			role = Role(mRole)
		}
	}
	if role != RoleOwner && role != RoleAdmin {
		role = RoleMember
	}
	sid := row.SID
	if sid == "" {
		sid = row.ID
	}
	return Principal{
		Kind:        PrincipalUser,
		WorkspaceID: wsID,
		UserID:      row.UserID,
		Role:        role,
		SessionID:   row.ID,
		SessionSID:  sid,
		ClientKind:  row.ClientKind,
		Scopes:      []Scope{ScopeAll},
		IsMock:      isMock,
	}, nil
}
