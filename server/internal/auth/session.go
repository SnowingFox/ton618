package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// SessionCookie is the browser session cookie set by GitHub sign-in.
const SessionCookie = "ton618_session"

// SessionPrefix marks session tokens (the cookie value).
const SessionPrefix = "ton_ss_"

// SessionTTL is how long a browser session lasts.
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

// SetSessionStore enables browser sessions (GitHub sign-in).
func (s *Service) SetSessionStore(st SessionStore) { s.sessions = st }

// CreateSession starts a session for a user and returns the cookie value (shown once).
func (s *Service) CreateSession(ctx context.Context, workspaceID, userID, userAgent string) (string, time.Time, error) {
	if s.sessions == nil {
		return "", time.Time{}, errors.New("sessions are not configured")
	}
	tok, err := NewSecret(SessionPrefix)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := s.now().Add(SessionTTL)
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	if _, err := s.sessions.CreateSession(ctx, db.SessionRow{UserID: userID, WorkspaceID: workspaceID, TokenHash: HashSecret(tok), UserAgent: userAgent, ExpiresAt: exp}); err != nil {
		return "", time.Time{}, err
	}
	return tok, exp, nil
}

// RevokeSessionToken ends the session behind a cookie value.
func (s *Service) RevokeSessionToken(ctx context.Context, token string) error {
	if s.sessions == nil || !strings.HasPrefix(token, SessionPrefix) {
		return nil
	}
	return s.sessions.RevokeSession(ctx, HashSecret(token), s.now())
}

// SessionToken returns the session cookie value of r ("" when none).
func SessionToken(r *http.Request) string {
	c, err := r.Cookie(SessionCookie)
	if err != nil || !strings.HasPrefix(c.Value, SessionPrefix) {
		return ""
	}
	return c.Value
}

// resolveSession turns a session cookie into a user principal. ErrNoSession when r has no
// session cookie or sessions are off; an unknown, revoked or expired session is ErrExpired /
// ErrInvalidToken (the caller then falls back to the local owner rules, never to the user).
func (s *Service) resolveSession(r *http.Request) (Principal, error) {
	tok := SessionToken(r)
	if tok == "" || s.sessions == nil {
		return Principal{}, ErrNoSession
	}
	ctx := r.Context()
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
	u, err := s.sessions.GetGitHubUser(ctx, row.UserID)
	if errors.Is(err, db.ErrNotFound) {
		return Principal{}, ErrInvalidToken
	}
	if err != nil {
		return Principal{}, err
	}
	s.touch("ss:"+row.ID, now, func(ctx context.Context) error { return s.sessions.TouchSession(ctx, row.ID, now) })
	role := Role(u.Role)
	if role != RoleOwner && role != RoleAdmin {
		role = RoleMember
	}
	return Principal{Kind: PrincipalUser, WorkspaceID: row.WorkspaceID, UserID: row.UserID, Role: role, Scopes: []Scope{ScopeAll}}, nil
}
