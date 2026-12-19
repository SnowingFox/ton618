package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// SessionCookie is the browser session cookie set by sign-in.
// LegacySessionCookie is its pre-rename (TON-187) name: still read, so nobody is logged out.
const SessionCookie = "galaxia_session"
const LegacySessionCookie = "ton618_session"

// SessionPrefix marks session tokens (the cookie value or Desktop/CLI bearer token).
// LegacySessionPrefix is the pre-rename (TON-187) prefix: existing sessions keep working.
const SessionPrefix = "galaxia_ss_"
const LegacySessionPrefix = "ton_ss_"

// CSRFHeader is the header carrying the session-bound CSRF token on cookie mutations.
// LegacyCSRFHeader is its pre-rename (TON-187) name: still accepted on read.
const CSRFHeader = "X-Galaxia-CSRF"
const LegacyCSRFHeader = "X-Ton618-CSRF"

// SessionTTL is how long a session lasts (slid forward during active use).
const SessionTTL = 30 * 24 * time.Hour

// SessionMaxLifetime caps a session however actively it is used: it ends this long after the
// sign-in that created it (rotations keep the original created_at). TON-118.
const SessionMaxLifetime = 90 * 24 * time.Hour

// SessionRotateGrace is how long a rotated (superseded) session token keeps working, so
// requests already in flight and other tabs that have not seen the new cookie yet do not fail.
const SessionRotateGrace = 2 * time.Minute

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

// SessionAdminStore is optionally satisfied by *db.DB: listing, revoking and rotating sessions,
// and the workspace a session falls back to when its active one is no longer the user's.
type SessionAdminStore interface {
	ListUserSessions(ctx context.Context, userID string, now time.Time) ([]db.SessionRow, error)
	RevokeUserSession(ctx context.Context, userID, id string, at time.Time) (string, error)
	RevokeOtherUserSessions(ctx context.Context, userID, keepID string, at time.Time) (int64, error)
	RevokeUserSessionsForWorkspace(ctx context.Context, userID, workspaceID string, at time.Time) (int64, error)
	RotateSession(ctx context.Context, oldID, newID, newTokenHash, workspaceID string, at, graceUntil time.Time) (time.Time, error)
	MarkUserSessionsForRotation(ctx context.Context, userID string) error
	FallbackWorkspaceForUser(ctx context.Context, userID string) (string, string, error)
	UserHasMemberships(ctx context.Context, userID string) (bool, error)
	MarkSessionDelivered(ctx context.Context, id string) error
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
// refused unless GALAXIA_DEV_AUTH is enabled, and the session stops resolving the moment the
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
	if s.sessions == nil || !HasTokenPrefix(token, SessionPrefix) {
		return nil
	}
	return s.sessions.RevokeSession(ctx, HashSecret(token), s.now())
}

// SwitchSessionWorkspace updates the active workspace on a persisted session in place (bearer
// sessions of the desktop app and CLI, whose token cannot be replaced from the server).
func (s *Service) SwitchSessionWorkspace(ctx context.Context, sessionID, workspaceID string) error {
	if ext, ok := s.sessions.(ExtendedSessionStore); ok && sessionID != "" && workspaceID != "" {
		return ext.UpdateSessionActiveWorkspace(ctx, sessionID, workspaceID)
	}
	return nil
}

// ErrNoWorkspace rejects a session whose user belongs to no workspace any more (removed from
// their last one).
var ErrNoWorkspace = fmt.Errorf("%w: you are no longer a member of any workspace", ErrUnauthorized)

// ErrSessionsUnsupported means the session store cannot list, revoke or rotate sessions.
var ErrSessionsUnsupported = errors.New("session management is not available")

// RotateSession replaces a browser session with a fresh token pointed at workspaceID ("" keeps
// its stored active workspace; a workspace switch or role change, TON-118) and returns the new cookie value and expiry. The
// old token keeps working for SessionRotateGrace, keeps no renewal, and the new session keeps
// the sid (CSRF tokens of open tabs stay valid) and the original sign-in time (the absolute
// lifetime cap still applies). It returns the new token, the new session id and its expiry.
func (s *Service) RotateSession(ctx context.Context, sessionID, workspaceID string) (string, string, time.Time, error) {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok || sessionID == "" {
		return "", "", time.Time{}, ErrSessionsUnsupported
	}
	tok, err := NewSecret(SessionPrefix)
	if err != nil {
		return "", "", time.Time{}, err
	}
	now := s.now()
	newID := uuid.NewString()
	exp, err := adm.RotateSession(ctx, sessionID, newID, HashSecret(tok), workspaceID, now, now.Add(SessionRotateGrace))
	if err != nil {
		return "", "", time.Time{}, err
	}
	return tok, newID, exp, nil
}

// ListSessions returns the user's live sessions, most recently used first.
func (s *Service) ListSessions(ctx context.Context, userID string) ([]db.SessionRow, error) {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return nil, ErrSessionsUnsupported
	}
	rows, err := adm.ListUserSessions(ctx, userID, s.now())
	if err != nil {
		return nil, err
	}
	// Sessions past the absolute cap are dead even if their sliding expiry is still ahead.
	out := rows[:0]
	for _, r := range rows {
		if s.now().Before(r.CreatedAt.Add(SessionMaxLifetime)) {
			out = append(out, r)
		}
	}
	return out, nil
}

// RevokeUserSession ends one of the user's sessions and returns its sid (db.ErrNotFound when it
// is not theirs).
func (s *Service) RevokeUserSession(ctx context.Context, userID, sessionID string) (string, error) {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return "", ErrSessionsUnsupported
	}
	return adm.RevokeUserSession(ctx, userID, sessionID, s.now())
}

// RevokeOtherSessions ends every session of the user except keepSessionID ("" ends all).
func (s *Service) RevokeOtherSessions(ctx context.Context, userID, keepSessionID string) (int64, error) {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return 0, ErrSessionsUnsupported
	}
	return adm.RevokeOtherUserSessions(ctx, userID, keepSessionID, s.now())
}

// RevokeSessionsForWorkspace ends the user's sessions whose active workspace is workspaceID
// (they were removed from it).
func (s *Service) RevokeSessionsForWorkspace(ctx context.Context, userID, workspaceID string) (int64, error) {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return 0, nil
	}
	return adm.RevokeUserSessionsForWorkspace(ctx, userID, workspaceID, s.now())
}

// MarkSessionsForRotation asks the user's browser sessions to rotate on their next request
// (their role changed).
func (s *Service) MarkSessionsForRotation(ctx context.Context, userID string) error {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return nil
	}
	return adm.MarkUserSessionsForRotation(ctx, userID)
}

// CSRFTokenForSession returns a deterministic HMAC-SHA256 token bound to the session's stable sid.
func (s *Service) CSRFTokenForSession(sid string) string {
	if sid == "" {
		return ""
	}
	mac := hmac.New(sha256.New, s.csrfKey())
	mac.Write([]byte("galaxia-csrf-v1:"))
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
	for _, name := range []string{SessionCookie, LegacySessionCookie} {
		if c, err := r.Cookie(name); err == nil && HasTokenPrefix(c.Value, SessionPrefix) {
			return c.Value
		}
	}
	return ""
}

// MockSessionCookie carries developer mock sign-in sessions (GALAXIA_DEV_AUTH). It is separate
// from SessionCookie because browsers share cookies across ports of one host: a mock sign-in
// on the dev-mock server (127.0.0.1:8628) must never reach the everyday server on :8618, which
// does not even read this cookie.
const MockSessionCookie = "galaxia_mock_session"

// LegacyMockSessionCookie is the pre-rename (TON-187) mock session cookie: still read.
const LegacyMockSessionCookie = "ton618_mock_session"

// MockSessionToken returns the mock session cookie value of r ("" when none).
func MockSessionToken(r *http.Request) string {
	for _, name := range []string{MockSessionCookie, LegacyMockSessionCookie} {
		if c, err := r.Cookie(name); err == nil && HasTokenPrefix(c.Value, SessionPrefix) {
			return c.Value
		}
	}
	return ""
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

// resolveSessionToken turns a raw galaxia_ss_ token (from cookie or Desktop/CLI Authorization Bearer)
// into a Principal with SessionID, SessionSID, ActiveWorkspaceID, and workspace member role.
func (s *Service) resolveSessionToken(ctx context.Context, tok string) (Principal, error) {
	if s.sessions == nil || !HasTokenPrefix(tok, SessionPrefix) {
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
	// Absolute lifetime (TON-118): however actively a session is used, it ends
	// SessionMaxLifetime after the sign-in that created it.
	if !row.CreatedAt.IsZero() && !now.Before(row.CreatedAt.Add(SessionMaxLifetime)) {
		return Principal{}, ErrExpired
	}
	// Developer mock sign-in sessions (and any session of a mock user) only resolve while
	// GALAXIA_DEV_AUTH is enabled; a real deployment never accepts them.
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
	if !row.Delivered {
		// First use of a rotated token: its client has it, so the token it replaced may no
		// longer rotate again (synchronous, once per rotation).
		if adm, ok := s.sessions.(SessionAdminStore); ok {
			if err := adm.MarkSessionDelivered(ctx, row.ID); err != nil {
				return Principal{}, err
			}
		}
	}

	// Sliding renewal when more than half the TTL has elapsed, never past the absolute cap and
	// never for a superseded (rotated) token; otherwise a throttled touch.
	ext, hasExt := s.sessions.(ExtendedSessionStore)
	if hasExt && row.SupersededAt == nil && row.ExpiresAt.Sub(now) < SessionTTL/2 {
		nextExp := now.Add(SessionTTL)
		if hardEnd := row.CreatedAt.Add(SessionMaxLifetime); !row.CreatedAt.IsZero() && nextExp.After(hardEnd) {
			nextExp = hardEnd
		}
		if nextExp.After(row.ExpiresAt) {
			s.touch("ss:"+row.ID, now, func(ctx context.Context) error { return ext.ExtendSession(ctx, row.ID, now, nextExp) })
		} else {
			s.touch("ss:"+row.ID, now, func(ctx context.Context) error { return s.sessions.TouchSession(ctx, row.ID, now) })
		}
	} else {
		s.touch("ss:"+row.ID, now, func(ctx context.Context) error { return s.sessions.TouchSession(ctx, row.ID, now) })
	}

	wsID := row.ActiveWorkspaceID
	if wsID == "" {
		wsID = row.WorkspaceID
	}
	if row.SuccessorUnused && row.SuccessorWorkspaceID != "" {
		// The browser lost the cookie of a workspace switch: act where the switch went (the
		// session rotates to it on this request).
		wsID = row.SuccessorWorkspaceID
	}
	// The role is the user's workspace_members role in the active workspace, never users.role
	// (every sign-up is "owner" of their own workspace). A session whose active workspace is no
	// longer one of the user's (they were removed) falls back to their own default workspace,
	// and the session is moved there, so nothing (/api/auth/*, the model gateway) keeps acting
	// in the old team. TON-118.
	role := RoleMember
	if hasExt && wsID != "" {
		mRole, err := ext.GetWorkspaceMemberRole(ctx, wsID, row.UserID)
		switch {
		case err == nil && mRole != "":
			role = Role(mRole)
		case errors.Is(err, db.ErrNotFound):
			if fbWS, fbRole, ok := s.fallbackWorkspace(ctx, row.UserID); ok {
				if fbWS != wsID {
					_ = ext.UpdateSessionActiveWorkspace(ctx, row.ID, fbWS)
				}
				wsID, role = fbWS, Role(fbRole)
			} else if row.UserID == s.userID && wsID == u.WorkspaceID && !s.hasMemberships(ctx, row.UserID) {
				// The server's own local owner on an old database with no membership rows acts
				// with users.role in its home workspace. Nobody else gets this: a member created in
				// local mode and then removed also has no membership left, and users.workspace_id
				// still names the team.
				role = Role(u.Role)
			} else {
				return Principal{}, ErrNoWorkspace
			}
		case err != nil:
			return Principal{}, err
		}
	} else if !hasExt {
		role = Role(u.Role)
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
		// A browser session rotates on its next request after a role change (TON-118).
		// A superseded token whose successor was never used lost its Set-Cookie: rotate again.
		SessionRotate:     (row.RotatePending && row.SupersededAt == nil) || row.SuccessorUnused,
		SessionSuperseded: row.SupersededAt != nil,
	}, nil
}

func (s *Service) hasMemberships(ctx context.Context, userID string) bool {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return false
	}
	has, err := adm.UserHasMemberships(ctx, userID)
	return err != nil || has
}

// fallbackWorkspace is the workspace a session falls back to when its active workspace is not
// the user's anymore (their default, else the first they joined).
func (s *Service) fallbackWorkspace(ctx context.Context, userID string) (string, string, bool) {
	adm, ok := s.sessions.(SessionAdminStore)
	if !ok {
		return "", "", false
	}
	ws, role, err := adm.FallbackWorkspaceForUser(ctx, userID)
	if err != nil || ws == "" {
		return "", "", false
	}
	return ws, role, true
}
