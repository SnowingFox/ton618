package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Developer mock sign-in (GALAXIA_DEV_AUTH=1, `make dev-mock`): preset personas and custom mock
// users that sign in without any provider, so the sign-in → invitations → onboarding flows can
// be exercised locally. Strictly separated from real auth:
//   - mounted only when config.DevAuthEnabled (jwt mode, loopback address and public URL, not
//     production, not the live `ton618` database); every /api/dev/* path is 404 otherwise and
//     on the machine listener;
//   - mock users live in the reserved @mock.galaxia.test domain with mock_* identities
//     (migration 020 enforces both), and real provider flows refuse that domain;
//   - mock sessions use their own cookie (MockSessionCookie) and are rejected by the auth
//     resolver whenever dev auth is off (auth.ErrMockDisabled);
//   - responses to mock principals carry X-Galaxia-Mock-Session: 1, and /api/auth/me isMock.

// MockSessionHeader marks responses served to a developer mock sign-in principal.
const MockSessionHeader = "X-Galaxia-Mock-Session"

// LegacyMockSessionHeader is the pre-rename (TON-187) name, still set on responses.
const LegacyMockSessionHeader = "X-Ton618-Mock-Session"

// Mock team workspace shared by the team-* and invited personas.
const (
	mockTeamWorkspaceID   = "ws-mock-team"
	mockTeamWorkspaceSlug = "mock-team"
	mockTeamWorkspaceName = "Mock Team (dev)"
)

var errMockEmailReserved = errors.New("email addresses in @" + config.MockEmailDomain + " are reserved for developer mock sign-in")

// devPersona is a preset mock user.
type devPersona struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Provider    string `json:"provider"` // github | google | email
	Name        string `json:"name"`
	Login       string `json:"login,omitempty"`
	Email       string `json:"email"`
	Onboarded   bool   `json:"onboarded"`
	TeamRole    string `json:"teamRole,omitempty"` // admin | member: joins the mock team workspace
	Invited     bool   `json:"invited,omitempty"`  // pending invitation to the mock team workspace
	PlanID      string `json:"planId"`
	// BalanceMicros is the personal workspace's purchased balance (1 USD = 1_000_000).
	BalanceMicros int64 `json:"balanceMicros"`
}

func mockEmail(local string) string { return local + "@" + config.MockEmailDomain }

// devPersonas is the preset list, in display order.
var devPersonas = []devPersona{
	{ID: "new-github", Label: "New GitHub user", Description: "First GitHub sign-in, not onboarded", Provider: "github",
		Name: "Nova Hale", Login: "nova-hale", Email: mockEmail("new-github"), PlanID: "free"},
	{ID: "new-google", Label: "New Google user", Description: "First Google sign-in, not onboarded", Provider: "google",
		Name: "Gale Moreno", Email: mockEmail("new-google"), PlanID: "free"},
	{ID: "new-email", Label: "New email user", Description: "First email code sign-in, not onboarded", Provider: "email",
		Name: "", Email: mockEmail("new-email"), PlanID: "free"},
	{ID: "onboarded-owner", Label: "Onboarded owner", Description: "Personal workspace on Free with $10 balance", Provider: "github",
		Name: "Orion Vale", Login: "orion-vale", Email: mockEmail("onboarded-owner"), Onboarded: true, PlanID: "free", BalanceMicros: 10_000_000},
	{ID: "team-admin", Label: "Team admin", Description: "Admin of the shared Mock Team workspace", Provider: "google",
		Name: "Ada Brandt", Email: mockEmail("team-admin"), Onboarded: true, TeamRole: "admin", PlanID: "free", BalanceMicros: 10_000_000},
	{ID: "team-member", Label: "Team member", Description: "Member of the shared Mock Team workspace", Provider: "email",
		Name: "Milo Reyes", Email: mockEmail("team-member"), Onboarded: true, TeamRole: "member", PlanID: "free", BalanceMicros: 10_000_000},
	{ID: "out-of-credits", Label: "Out of credits", Description: "Onboarded, Free plan, $0 balance", Provider: "github",
		Name: "Quinn Ash", Login: "quinn-ash", Email: mockEmail("out-of-credits"), Onboarded: true, PlanID: "free"},
	{ID: "invited", Label: "Invited user", Description: "Pending invitation to Mock Team, not onboarded", Provider: "email",
		Name: "Ivy Park", Email: mockEmail("invited"), Invited: true, PlanID: "free"},
}

func findDevPersona(id string) (devPersona, bool) {
	for _, p := range devPersonas {
		if p.ID == id {
			return p, true
		}
	}
	return devPersona{}, false
}

// devAuthPublicPaths need no principal when dev auth is on (the dev server only binds loopback).
var devAuthPublicPaths = map[string]bool{
	"/api/dev/auth/personas":        true,
	"/api/dev/auth/login":           true,
	"/api/dev/auth/logout-all-mock": true,
	"/api/dev/auth/mock-data":       true,
}

func isDevAPIPath(p string) bool { return p == "/api/dev" || strings.HasPrefix(p, "/api/dev/") }

// mountDevAuthRoutes registers /api/dev/auth/* (only called when dev auth is enabled).
func (s *Server) mountDevAuthRoutes(api chiRouter) {
	api.Get("/dev/auth/personas", s.handleDevAuthPersonas)
	api.Post("/dev/auth/login", s.handleDevAuthLogin)
	api.Post("/dev/auth/reset-onboarding", s.handleDevAuthResetOnboarding)
	api.Post("/dev/auth/logout-all-mock", s.handleDevAuthLogoutAllMock)
	api.Delete("/dev/auth/mock-data", s.handleDevAuthDeleteMockData)
}

// devAuthReady is the common guard of every dev auth handler: enabled, wired, called from this
// computer (defence in depth: the dev server only binds loopback), and for mutations the same
// browser CSRF rules as cookie sessions (no cross-site pages, JSON only).
func (s *Server) devAuthReady(w http.ResponseWriter, r *http.Request) bool {
	if !s.devAuth || s.authSvc == nil || s.db == nil || auth.OnUntrustedListener(r) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		return false
	}
	if !auth.IsLoopback(r) {
		writeError(w, http.StatusForbidden, "forbidden", "developer mock sign-in only answers callers on this computer")
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !s.checkCSRF(w, r, auth.Principal{Kind: auth.PrincipalUser}) {
			return false
		}
	}
	return true
}

func (s *Server) setMockSessionCookie(w http.ResponseWriter, value string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.MockSessionCookie, Value: value, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func clearMockSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: auth.MockSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: auth.LegacyMockSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// GET /api/dev/auth/personas
func (s *Server) handleDevAuthPersonas(w http.ResponseWriter, r *http.Request) {
	if !s.devAuthReady(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"personas":    devPersonas,
		"emailDomain": config.MockEmailDomain,
		"providers":   []string{"github", "google", "email"},
	})
}

type devAuthLoginInput struct {
	Persona   string `json:"persona"`
	Provider  string `json:"provider"` // github | google | email
	Email     string `json:"email"`
	Name      string `json:"name"`
	Login     string `json:"login"`
	Onboarded *bool  `json:"onboarded"`
	Fresh     bool   `json:"fresh"`
	Return    string `json:"return"`
}

var mockLocalPartRe = regexp.MustCompile(`[^a-z0-9._+-]+`)

// ForceMockEmail maps any requested address or name to the reserved mock domain: the local part
// (before any @) is kept, lowercased and stripped to [a-z0-9._+-]; the domain is always
// @mock.galaxia.test.
func ForceMockEmail(raw, fallback string) string {
	local := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.IndexByte(local, '@'); i >= 0 {
		local = local[:i]
	}
	local = strings.Trim(mockLocalPartRe.ReplaceAllString(local, "-"), "-.+")
	if local == "" {
		local = strings.Trim(mockLocalPartRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(fallback)), "-"), "-.+")
	}
	if local == "" {
		local = "mock-user"
	}
	if len(local) > 48 {
		local = strings.TrimRight(local[:48], "-.+")
	}
	return mockEmail(local)
}

func mockProvider(provider string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "github":
		return "mock_github", true
	case "google":
		return "mock_google", true
	case "email":
		return "mock_email", true
	}
	return "", false
}

// POST /api/dev/auth/login → same shape as POST /api/auth/email/verify, plus persona/isMock.
func (s *Server) handleDevAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !s.devAuthReady(w, r) {
		return
	}
	var in devAuthLoginInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()

	var persona *devPersona
	if id := strings.TrimSpace(in.Persona); id != "" {
		p, ok := findDevPersona(id)
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown_persona", "unknown persona "+id)
			return
		}
		persona = &p
	}

	providerName := strings.TrimSpace(in.Provider)
	if providerName == "" && persona != nil {
		providerName = persona.Provider
	}
	if providerName == "" {
		providerName = "email"
	}
	provider, ok := mockProvider(providerName)
	if !ok {
		writeError(w, http.StatusBadRequest, "validation_error", "provider must be github, google or email")
		return
	}

	name, login, email := strings.TrimSpace(in.Name), strings.TrimSpace(in.Login), strings.TrimSpace(in.Email)
	onboarded := false
	key := ""
	if persona != nil {
		if name == "" {
			name = persona.Name
		}
		if login == "" {
			login = persona.Login
		}
		if email == "" {
			email = persona.Email
		}
		onboarded = persona.Onboarded
		key = "persona:" + persona.ID
	}
	email = ForceMockEmail(email, firstNonEmptyString(login, name))
	if in.Onboarded != nil {
		onboarded = *in.Onboarded
	}
	if in.Fresh {
		suffix := randomHex(3)
		local := strings.TrimSuffix(email, "@"+config.MockEmailDomain)
		email = ForceMockEmail(local+"+"+suffix, "")
		if key != "" {
			key += ":" + suffix
		}
	}
	if key == "" {
		key = "custom:" + email
	}

	user, activeWS, created, err := s.findOrProvisionMockUser(ctx, provider, key, email, name, login)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	if created || in.Onboarded != nil {
		if err := s.db.SetMockUserOnboarded(ctx, user.ID, onboarded); err != nil {
			writeError(w, http.StatusInternalServerError, "seed_failed", err.Error())
			return
		}
	}
	if created && persona != nil {
		if activeWS, err = s.seedDevPersona(ctx, *persona, user, activeWS); err != nil {
			writeError(w, http.StatusInternalServerError, "seed_failed", err.Error())
			return
		}
	}
	if user, err = s.db.GetUser(ctx, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	// The mock cookie wins over a real session cookie on this server (auth.resolveSession), so
	// a real cookie is left alone: it may belong to another server on the same host.
	if tok := auth.MockSessionToken(r); tok != "" {
		_ = s.authSvc.RevokeSessionToken(ctx, tok)
	}
	cookieVal, sid, exp, err := s.authSvc.CreateMockSession(ctx, activeWS, user.ID, r.UserAgent())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	s.setMockSessionCookie(w, cookieVal, exp)
	setMockSessionHeader(w)
	personaID := ""
	if persona != nil {
		personaID = persona.ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"isMock":      true,
		"persona":     personaID,
		"provider":    provider,
		"user":        user,
		"workspaceId": activeWS,
		"csrfToken":   s.authSvc.CSRFTokenForSession(sid),
		"return":      safeReturn(in.Return),
	})
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// findOrProvisionMockUser returns the mock user behind (provider, key), else the mock user with
// this email (adding the identity), else a new mock user with a personal workspace. It never
// returns or links a real user.
func (s *Server) findOrProvisionMockUser(ctx context.Context, provider, key, email, name, login string) (protocol.User, string, bool, error) {
	if !config.IsMockEmail(email) || !strings.HasPrefix(provider, "mock_") {
		return protocol.User{}, "", false, errors.New("mock users need a mock provider and an @" + config.MockEmailDomain + " email")
	}
	profile := map[string]any{"name": name, "login": login, "mock": true}
	if ident, err := s.db.GetUserIdentity(ctx, provider, key); err == nil {
		if mock, _ := s.db.IsMockUser(ctx, ident.UserID); mock {
			if u, err := s.db.GetUser(ctx, ident.UserID); err == nil {
				return u, s.resolveActiveWorkspaceForUser(ctx, u), false, nil
			}
		}
	}
	if u, err := s.db.GetUserByEmailGlobal(ctx, email); err == nil {
		mock, err := s.db.IsMockUser(ctx, u.ID)
		if err != nil {
			return protocol.User{}, "", false, err
		}
		if !mock {
			return protocol.User{}, "", false, fmt.Errorf("%s belongs to a real user", email)
		}
		if _, err := s.db.UpsertUserIdentity(ctx, db.UserIdentityRow{
			UserID: u.ID, Provider: provider, ProviderUserID: key, Email: email, Profile: profile,
		}); err != nil {
			return protocol.User{}, "", false, err
		}
		return u, s.resolveActiveWorkspaceForUser(ctx, u), false, nil
	}
	u, ws, err := s.db.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: email, Name: name, EmailVerified: true, Provider: provider, ProviderUserID: key,
		ProviderProfile: profile, IsMock: true,
	})
	if err != nil {
		return protocol.User{}, "", false, err
	}
	return u, ws.ID, true, nil
}

// seedDevPersona applies a new persona's state: personal billing, mock team membership, a
// pending invitation. Returns the workspace the session should start in.
func (s *Server) seedDevPersona(ctx context.Context, p devPersona, u protocol.User, personalWS string) (string, error) {
	if err := s.db.SetMockWorkspaceBilling(ctx, personalWS, firstNonEmptyString(p.PlanID, "free"), p.BalanceMicros); err != nil {
		return "", fmt.Errorf("seed billing: %w", err)
	}
	active := personalWS
	if p.TeamRole != "" || p.Invited {
		team, err := s.db.EnsureMockTeamWorkspace(ctx, mockTeamWorkspaceID, mockTeamWorkspaceSlug, mockTeamWorkspaceName)
		if err != nil {
			return "", err
		}
		if p.TeamRole != "" {
			if err := s.db.AddWorkspaceMember(ctx, team.ID, u.ID, p.TeamRole); err != nil {
				return "", err
			}
			if err := s.db.SetMockWorkspaceBilling(ctx, team.ID, "free", 25_000_000); err != nil {
				return "", err
			}
			_ = s.db.SetUserDefaultWorkspace(ctx, u.ID, team.ID)
			active = team.ID
		}
		if p.Invited {
			inviter, err := s.ensureMockTeamAdmin(ctx, team.ID)
			if err != nil {
				return "", err
			}
			if _, err := s.db.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
				WorkspaceID: team.ID, Email: u.Email, Role: "member", InvitedByUserID: inviter,
				TokenHash: auth.HashSecret(randomHex(24)),
			}); err != nil {
				return "", fmt.Errorf("seed invitation: %w", err)
			}
		}
	}
	return active, nil
}

// ensureMockTeamAdmin returns the team-admin persona's user id, provisioning it when needed.
func (s *Server) ensureMockTeamAdmin(ctx context.Context, teamID string) (string, error) {
	admin, _ := findDevPersona("team-admin")
	provider, _ := mockProvider(admin.Provider)
	u, ws, created, err := s.findOrProvisionMockUser(ctx, provider, "persona:"+admin.ID, admin.Email, admin.Name, admin.Login)
	if err != nil {
		return "", err
	}
	if created {
		if err := s.db.SetMockUserOnboarded(ctx, u.ID, true); err != nil {
			return "", err
		}
		if _, err := s.seedDevPersona(ctx, admin, u, ws); err != nil {
			return "", err
		}
	} else if _, err := s.db.GetWorkspaceMemberRole(ctx, teamID, u.ID); errors.Is(err, db.ErrNotFound) {
		if err := s.db.AddWorkspaceMember(ctx, teamID, u.ID, admin.TeamRole); err != nil {
			return "", err
		}
	}
	return u.ID, nil
}

// POST /api/dev/auth/reset-onboarding (current mock user only): clears onboarded_at.
func (s *Server) handleDevAuthResetOnboarding(w http.ResponseWriter, r *http.Request) {
	if !s.devAuthReady(w, r) {
		return
	}
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalUser || !p.IsMock || p.UserID == "" {
		writeError(w, http.StatusForbidden, "forbidden", "only a developer mock user can reset its onboarding")
		return
	}
	if err := s.db.SetMockUserOnboarded(r.Context(), p.UserID, false); err != nil {
		handleDBError(w, err, "mock user not found")
		return
	}
	u, err := s.db.GetUser(r.Context(), p.UserID)
	if err != nil {
		handleDBError(w, err, "mock user not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

// POST /api/dev/auth/logout-all-mock: ends every mock session.
func (s *Server) handleDevAuthLogoutAllMock(w http.ResponseWriter, r *http.Request) {
	if !s.devAuthReady(w, r) {
		return
	}
	n, err := s.db.RevokeMockSessions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	clearMockSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked": n})
}

// DELETE /api/dev/auth/mock-data: deletes every mock user and mock workspace.
func (s *Server) handleDevAuthDeleteMockData(w http.ResponseWriter, r *http.Request) {
	if !s.devAuthReady(w, r) {
		return
	}
	users, workspaces, err := s.db.DeleteMockData(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	clearMockSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "users": users, "workspaces": workspaces})
}
