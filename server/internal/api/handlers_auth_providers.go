package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	kvGoogleOAuthPrefix = "google_auth:state:"
	kvDesktopCodePrefix = "desktop_auth:code:"
	kvCLICodePrefix     = "cli_auth:code:"
	desktopCodeTTL      = 90 * time.Second
	cliCodeTTL          = 2 * time.Minute
)

// mountProductAuthRoutes mounts multi-provider auth, desktop/CLI handoffs, onboarding,
// workspaces, invitations, and shared skills/MCP import endpoints.
func (s *Server) mountProductAuthRoutes(api chiRouter) {
	// Email OTP: mounted only when email sign-in is on (GALAXIA_EMAIL_SIGNIN); otherwise the
	// paths answer 404 like any unknown endpoint.
	if s.otpSvc != nil {
		api.Post("/auth/email/start", s.handleEmailOTPStart)
		api.Post("/auth/email/verify", s.handleEmailOTPVerify)
	}

	// Username + password (testing only): mounted only with GALAXIA_PASSWORD_SIGNIN (TON-189).
	s.mountPasswordAuthRoutes(api)

	// Google OAuth2 + PKCE
	api.Get("/auth/google/login", s.handleGoogleLogin)
	api.Get("/auth/google/callback", s.handleGoogleCallback)

	// Desktop (galaxia://) & CLI (galaxia login) secure code exchange
	api.Post("/auth/desktop/exchange", s.handleDesktopAuthExchange)
	api.Post("/auth/cli/approve", s.handleCLIAuthApprove)
	api.Post("/auth/cli/exchange", s.handleCLIAuthExchange)

	// Profile & Onboarding
	api.Post("/auth/onboarding/complete", s.handleCompleteOnboarding)

	// Your sessions: list, end one, end all others (TON-118)
	api.Get("/auth/sessions", s.handleListSessions)
	api.Delete("/auth/sessions/{id}", s.handleRevokeSession)
	api.Post("/auth/sessions/revoke-others", s.handleRevokeOtherSessions)

	// Workspaces, Members & Invitations
	api.Get("/workspaces", s.handleListWorkspaces)
	api.Post("/workspaces", s.handleCreateWorkspace)
	api.Patch("/workspaces/{id}", s.handleUpdateWorkspace)
	api.Post("/workspaces/switch", s.handleSwitchWorkspace)
	api.Get("/workspaces/{id}/members", s.handleListWorkspaceMembers)
	api.Patch("/workspaces/{id}/members/{userId}", s.handleUpdateWorkspaceMember)
	api.Delete("/workspaces/{id}/members/{userId}", s.handleRemoveWorkspaceMember)
	api.Get("/workspaces/{id}/invitations", s.handleListWorkspaceInvitations)
	api.Post("/workspaces/{id}/invitations", s.handleCreateWorkspaceInvitation)
	api.Delete("/workspaces/{id}/invitations/{invId}", s.handleRevokeWorkspaceInvitation)
	api.Get("/invitations/pending", s.handleListPendingInvitations)
	api.Post("/invitations/{id}/accept", s.handleAcceptInvitation)
	api.Post("/invitations/{id}/decline", s.handleDeclineInvitation)
	// Invite links (TON-197): the token only ever travels in POST bodies, never in a path.
	api.Get("/workspaces/{id}/invite-links", s.handleListWorkspaceInviteLinks)
	api.Post("/workspaces/{id}/invite-links", s.handleCreateWorkspaceInviteLink)
	api.Delete("/workspaces/{id}/invite-links/{linkId}", s.handleRevokeWorkspaceInviteLink)
	api.Post("/invite-links/lookup", s.handleLookupInviteLink)
	api.Post("/invite-links/accept", s.handleAcceptInviteLink)

	// Shared & personal Skills (importable from ~/.claude, ~/.codex, ~/.agents & synced to machines)
	api.Get("/skills", s.handleListWorkspaceSkills)
	api.Post("/skills/import", s.handleImportWorkspaceSkills)
	api.Post("/skills/discover-local", s.handleDiscoverLocalSkillsAndMCP)
	api.Patch("/skills/{id}", s.handleUpdateWorkspaceSkill)
	api.Delete("/skills/{id}", s.handleDeleteWorkspaceSkill)
	api.Post("/mcp-servers/import", s.handleImportMCPServers)

	// Authenticated Desktop auto-enrollment (no manual pairing code needed when signed in)
	api.Post("/devices/enroll", s.handleEnrollDesktopDevice)

	// Billing policy, Stripe-ready checkout/portal & webhook
	api.Patch("/billing/policy", s.handleUpdateBillingPolicy)
	api.Post("/billing/checkout/credits", s.handleBillingCheckoutCredits)
	api.Post("/billing/checkout/plan", s.handleBillingCheckoutPlan)
	api.Post("/billing/portal", s.handleBillingPortal)
	api.Post("/webhooks/stripe", s.handleStripeWebhook)
}

type chiRouter interface {
	Get(pattern string, h http.HandlerFunc)
	Post(pattern string, h http.HandlerFunc)
	Patch(pattern string, h http.HandlerFunc)
	Delete(pattern string, h http.HandlerFunc)
}

// --- Email 6-digit OTP ---

func (s *Server) handleEmailOTPStart(w http.ResponseWriter, r *http.Request) {
	if s.otpSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "email_auth_unavailable", "email sign-in is not configured")
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if config.IsMockEmail(in.Email) {
		writeError(w, http.StatusBadRequest, "invalid_email", errMockEmailReserved.Error())
		return
	}
	cooldown, err := s.otpSvc.SendCode(r.Context(), in.Email, "signin")
	switch {
	case errors.Is(err, auth.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "invalid_email", err.Error())
		return
	case errors.Is(err, auth.ErrOTPCooldown):
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"code":            "otp_cooldown",
			"error":           err.Error(),
			"message":         err.Error(),
			"retryAfterSec":   cooldown,
		})
		return
	case errors.Is(err, auth.ErrOTPLockedOut):
		writeError(w, http.StatusTooManyRequests, "otp_locked_out", err.Error())
		return
	case errors.Is(err, auth.ErrEmailRateLimited):
		writeError(w, http.StatusTooManyRequests, "email_rate_limited", "too many emails sent; please wait a moment")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "email_send_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"cooldownSeconds": cooldown,
		"provider":        s.mailer.ProviderName(),
	})
}

func (s *Server) handleEmailOTPVerify(w http.ResponseWriter, r *http.Request) {
	if s.otpSvc == nil || s.authSvc == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "email sign-in is not available")
		return
	}
	// Public, and it sets the session cookie: refuse cross-site form posts, which would sign
	// the visitor into the attacker's account (login CSRF, TON-117).
	if !s.publicBrowserPostOK(w, r) {
		return
	}
	var in struct {
		Email        string `json:"email"`
		Code         string `json:"code"`
		DesktopNonce string `json:"desktopNonce"`
		Return       string `json:"return"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if config.IsMockEmail(in.Email) {
		writeError(w, http.StatusBadRequest, "invalid_email", errMockEmailReserved.Error())
		return
	}
	email, err := s.otpSvc.VerifyCode(r.Context(), in.Email, "signin", in.Code)
	switch {
	case errors.Is(err, auth.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "invalid_email", err.Error())
		return
	case errors.Is(err, auth.ErrOTPLockedOut):
		writeError(w, http.StatusTooManyRequests, "otp_locked_out", err.Error())
		return
	case errors.Is(err, auth.ErrOTPInvalid):
		writeError(w, http.StatusUnauthorized, "invalid_code", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	user, activeWS, err := s.findOrProvisionUserByIdentity(r.Context(), "email", email, email, "", "", true, nil, "")
	if errors.Is(err, errEmailInUse) {
		writeError(w, http.StatusConflict, "email_in_use", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	if strings.TrimSpace(in.DesktopNonce) != "" {
		deepLink, err := s.mintDesktopAuthRedirect(r.Context(), user.ID, activeWS, strings.TrimSpace(in.DesktopNonce))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"desktopUrl":  deepLink,
			"user":        user,
			"workspaceId": activeWS,
		})
		return
	}

	cookieVal, sid, exp, err := s.authSvc.CreateSessionWithKind(r.Context(), activeWS, user.ID, r.UserAgent(), "web")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	s.setSessionCookie(w, r, cookieVal, exp)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"user":        user,
		"workspaceId": activeWS,
		"csrfToken":   s.authSvc.CSRFTokenForSession(sid),
		"return":      safeReturn(in.Return),
	})
}

// --- Google OAuth2 + PKCE ---

type googleOAuthState struct {
	Verifier     string `json:"verifier"`
	Return       string `json:"return"`
	RedirectURI  string `json:"redirectUri"`
	DesktopNonce string `json:"desktopNonce,omitempty"`
	// BindHash: hash of the browser-binding cookie set by the login request (TON-117).
	BindHash string `json:"bindHash"`
}

func (s *Server) handleGoogleLogin(w http.ResponseWriter, r *http.Request) {
	if s.googleOAuth == nil || !s.googleOAuth.Enabled() {
		writeError(w, http.StatusNotFound, "google_not_configured", "Google sign-in is not configured on this server")
		return
	}
	ctx := r.Context()
	state, verifier := githubapp.NewState(), githubapp.NewPKCEVerifier()
	redirectURI := s.requestOrigin(r) + "/api/auth/google/callback"
	authURL := s.googleOAuth.AuthorizeURL(redirectURI, state, verifier)
	st := googleOAuthState{
		Verifier:     verifier,
		Return:       safeReturn(r.URL.Query().Get("return")),
		RedirectURI:  redirectURI,
		DesktopNonce: strings.TrimSpace(r.URL.Query().Get("desktop_nonce")),
		BindHash:     s.bindOAuthBrowser(w, r, state, oauthStateTTL),
	}
	raw, _ := json.Marshal(st)
	if err := s.kvValues().SetValue(ctx, kvGoogleOAuthPrefix+state, raw, oauthStateTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if r.URL.Query().Get("format") == "json" {
		writeJSON(w, http.StatusOK, map[string]string{"url": authURL})
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	if s.googleOAuth == nil || !s.googleOAuth.Enabled() || s.authSvc == nil || s.db == nil {
		loginFailed(w, r, "google_not_configured")
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		loginFailed(w, r, "google_"+e)
		return
	}
	state, code := q.Get("state"), q.Get("code")
	if state == "" || code == "" {
		loginFailed(w, r, "invalid_state")
		return
	}
	raw, ok, err := s.takeFlowValue(ctx, kvGoogleOAuthPrefix+state) // single use
	if err != nil || !ok {
		loginFailed(w, r, "invalid_state")
		return
	}
	var st googleOAuthState
	_ = json.Unmarshal(raw, &st)
	// Only the browser that started this sign-in may finish it (login CSRF, TON-117).
	if !s.oauthBrowserMatches(w, r, state, st.BindHash) {
		loginFailed(w, r, "browser_mismatch")
		return
	}

	gu, err := s.googleOAuth.ExchangeAndFetchUser(ctx, code, st.RedirectURI, st.Verifier)
	if err != nil {
		loginFailed(w, r, "google_exchange_failed")
		return
	}
	user, activeWS, err := s.findOrProvisionUserByIdentity(ctx, "google", gu.Sub, gu.Email, gu.Name, gu.Picture, gu.EmailVerified, nil, "")
	if errors.Is(err, errEmailInUse) {
		loginFailed(w, r, "email_in_use")
		return
	}
	if err != nil {
		loginFailed(w, r, "provision_failed")
		return
	}
	if st.DesktopNonce != "" {
		deepLink, err := s.mintDesktopAuthRedirect(ctx, user.ID, activeWS, st.DesktopNonce)
		if err != nil {
			loginFailed(w, r, "session_failed")
			return
		}
		http.Redirect(w, r, deepLink, http.StatusFound)
		return
	}
	cookieVal, _, exp, err := s.authSvc.CreateSessionWithKind(ctx, activeWS, user.ID, r.UserAgent(), "web")
	if err != nil {
		loginFailed(w, r, "session_failed")
		return
	}
	s.setSessionCookie(w, r, cookieVal, exp)
	http.Redirect(w, r, st.Return, http.StatusFound)
}

// --- Standalone GitHub OAuth App fallback (when platform GitHub App manifest isn't registered) ---

func (s *Server) standaloneGitHubEnabled() bool {
	return strings.TrimSpace(s.cfg.GitHubClientID) != "" && strings.TrimSpace(s.cfg.GitHubClientSecret) != ""
}

func (s *Server) standaloneGitHubAuthorizeURL(redirectURI, state, verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{}
	q.Set("client_id", s.cfg.GitHubClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "read:user user:email")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return "https://github.com/login/oauth/authorize?" + q.Encode()
}

func (s *Server) standaloneGitHubExchange(ctx context.Context, code, redirectURI, verifier string) (githubapp.UserToken, error) {
	form := url.Values{}
	form.Set("client_id", s.cfg.GitHubClientID)
	form.Set("client_secret", s.cfg.GitHubClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return githubapp.UserToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return githubapp.UserToken{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var parsed struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.AccessToken == "" {
		return githubapp.UserToken{}, fmt.Errorf("github oauth exchange failed: %s", parsed.Error)
	}
	return githubapp.UserToken{AccessToken: parsed.AccessToken}, nil
}

// --- Shared User Resolution & Provisioning ---

// errEmailInUse: a sign-in with a verified email matched an account whose own address was
// never verified, so it is neither linked nor duplicated (users.email is unique).
var errEmailInUse = errors.New("this email belongs to another account that has not verified it")

func (s *Server) findOrProvisionUserByIdentity(
	ctx context.Context,
	provider, providerUserID, rawEmail, name, avatarURL string,
	emailVerified bool,
	githubID *int64,
	githubLogin string,
) (protocol.User, string, error) {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	// Real provider flows never sign into, create or link a developer mock user.
	if config.IsMockEmail(email) || strings.HasPrefix(provider, "mock_") {
		return protocol.User{}, "", errMockEmailReserved
	}

	// 1. Lookup by exact external identity (provider + providerUserID).
	if ident, err := s.db.GetUserIdentity(ctx, provider, providerUserID); err == nil {
		u, err := s.db.GetUser(ctx, ident.UserID)
		if err == nil && config.IsMockEmail(u.Email) {
			return protocol.User{}, "", errMockEmailReserved
		}
		if err == nil {
			_, _ = s.db.UpsertUserIdentity(ctx, db.UserIdentityRow{
				UserID: u.ID, Provider: provider, ProviderUserID: providerUserID, Email: email,
				Profile: map[string]any{"name": name, "avatarUrl": avatarURL, "login": githubLogin},
			})
			return u, s.resolveActiveWorkspaceForUser(ctx, u), nil
		}
	}

	// 2. Lookup by verified email to unify GitHub / Google / Email into one account. Both
	// sides must be verified: an existing account whose address was never verified could be
	// a squatter's, and linking would hand them the real owner's sign-in.
	if email != "" && emailVerified {
		if u, err := s.db.GetUserByEmailGlobal(ctx, email); err == nil {
			if u.EmailVerifiedAt == "" {
				return protocol.User{}, "", errEmailInUse
			}
			_, _ = s.db.UpsertUserIdentity(ctx, db.UserIdentityRow{
				UserID: u.ID, Provider: provider, ProviderUserID: providerUserID, Email: email,
				Profile: map[string]any{"name": name, "avatarUrl": avatarURL, "login": githubLogin},
			})
			if githubID != nil && *githubID != 0 {
				_, _ = s.db.LinkUserGitHub(ctx, u.ID, *githubID, githubLogin, name, email, avatarURL)
			}
			return u, s.resolveActiveWorkspaceForUser(ctx, u), nil
		}
	}

	// 3. Provision a brand-new user with their own personal workspace & Free billing account.
	u, ws, err := s.db.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email:           email,
		Name:            name,
		AvatarURL:       avatarURL,
		EmailVerified:   emailVerified,
		Provider:        provider,
		ProviderUserID:  providerUserID,
		ProviderProfile: map[string]any{"name": name, "avatarUrl": avatarURL, "login": githubLogin},
		GitHubID:        githubID,
		GitHubLogin:     githubLogin,
	})
	if err != nil {
		return protocol.User{}, "", err
	}
	return u, ws.ID, nil
}

func (s *Server) resolveActiveWorkspaceForUser(ctx context.Context, u protocol.User) string {
	if u.DefaultWorkspaceID != "" {
		if _, err := s.db.GetWorkspaceMemberRole(ctx, u.DefaultWorkspaceID, u.ID); err == nil {
			return u.DefaultWorkspaceID
		}
	}
	if list, err := s.db.ListUserWorkspaces(ctx, u.ID); err == nil && len(list) > 0 {
		return list[0].ID
	}
	return u.WorkspaceID
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, value string, exp time.Time) {
	secure := r.TLS != nil || strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://") ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

// --- Desktop (galaxia://) & CLI (galaxia login) Handoffs ---

type desktopAuthCodeRecord struct {
	UserID      string `json:"userId"`
	WorkspaceID string `json:"workspaceId"`
	Nonce       string `json:"nonce"`
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) mintDesktopAuthRedirect(ctx context.Context, userID, workspaceID, nonce string) (string, error) {
	code := randomHex(24)
	raw, _ := json.Marshal(desktopAuthCodeRecord{UserID: userID, WorkspaceID: workspaceID, Nonce: nonce})
	if err := s.kvValues().SetValue(ctx, kvDesktopCodePrefix+code, raw, desktopCodeTTL); err != nil {
		return "", err
	}
	return "galaxia://auth/callback?code=" + url.QueryEscape(code) + "&nonce=" + url.QueryEscape(nonce), nil
}

// POST /api/auth/desktop/exchange { code, nonce } -> { sessionToken, expiresAt, user, workspaces, activeWorkspaceId }
func (s *Server) handleDesktopAuthExchange(w http.ResponseWriter, r *http.Request) {
	if s.authSvc == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable")
		return
	}
	var in struct {
		Code  string `json:"code"`
		Nonce string `json:"nonce"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	code := strings.TrimSpace(in.Code)
	nonce := strings.TrimSpace(in.Nonce)
	if code == "" || nonce == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "code and nonce are required")
		return
	}
	key := kvDesktopCodePrefix + code
	raw, ok, err := s.kvValues().GetValue(r.Context(), key)
	if err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code", "desktop sign-in code is invalid or expired")
		return
	}
	var rec desktopAuthCodeRecord
	if json.Unmarshal(raw, &rec) != nil || subtle.ConstantTimeCompare([]byte(rec.Nonce), []byte(nonce)) != 1 {
		writeError(w, http.StatusUnauthorized, "invalid_nonce", "desktop sign-in nonce mismatch")
		return
	}
	// Redeem atomically: of concurrent exchanges with the right nonce, only one gets a session.
	if _, ok, err := s.takeFlowValue(r.Context(), key); err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code", "desktop sign-in code is invalid or expired")
		return
	}

	tok, _, exp, err := s.authSvc.CreateSessionWithKind(r.Context(), rec.WorkspaceID, rec.UserID, "galaxia-desktop", "desktop")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	user, _ := s.db.GetUser(r.Context(), rec.UserID)
	workspaces, _ := s.db.ListUserWorkspaces(r.Context(), rec.UserID)
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionToken":      tok,
		"expiresAt":         exp.UTC().Format(time.RFC3339),
		"user":              user,
		"workspaces":        workspaces,
		"activeWorkspaceId": rec.WorkspaceID,
	})
}

type cliAuthCodeRecord struct {
	UserID      string `json:"userId"`
	WorkspaceID string `json:"workspaceId"`
	State       string `json:"state"`
}

// POST /api/auth/cli/approve { state, callbackUrl } -> { redirectUrl }. Only an interactive
// signed-in session (or the local owner) may approve a `galaxia login`: an API key, whatever its
// scopes, never turns itself into a full session that would outlive the key (TON-18, TON-117). The new CLI session is pinned to a
// workspace the person is still a member of: the active one, else their own default (TON-118,
// review A8: a removed member's stale session must not mint a session for the old team).
func (s *Server) handleCLIAuthApprove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok {
		return
	}
	wsID, ok := s.memberWorkspaceOrFallback(w, r, p)
	if !ok {
		return
	}
	var in struct {
		State       string `json:"state"`
		CallbackURL string `json:"callbackUrl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	cb, err := validateLoopbackCallback(in.CallbackURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_callback", err.Error())
		return
	}
	state := strings.TrimSpace(in.State)
	if state == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "state is required")
		return
	}
	code := randomHex(24)
	raw, _ := json.Marshal(cliAuthCodeRecord{UserID: p.UserID, WorkspaceID: wsID, State: state})
	if err := s.kvValues().SetValue(r.Context(), kvCLICodePrefix+code, raw, cliCodeTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	q := cb.Query()
	q.Set("code", code)
	q.Set("state", state)
	cb.RawQuery = q.Encode()
	writeJSON(w, http.StatusOK, map[string]any{"redirectUrl": cb.String()})
}

// POST /api/auth/cli/exchange { code, state } -> { token, workspaceId, user }
func (s *Server) handleCLIAuthExchange(w http.ResponseWriter, r *http.Request) {
	if s.authSvc == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable")
		return
	}
	var in struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	key := kvCLICodePrefix + strings.TrimSpace(in.Code)
	raw, ok, err := s.kvValues().GetValue(r.Context(), key)
	if err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code", "CLI sign-in code is invalid or expired")
		return
	}
	var rec cliAuthCodeRecord
	if json.Unmarshal(raw, &rec) != nil || rec.State == "" || subtle.ConstantTimeCompare([]byte(rec.State), []byte(strings.TrimSpace(in.State))) != 1 {
		writeError(w, http.StatusUnauthorized, "invalid_state", "CLI state mismatch")
		return
	}
	// Redeem atomically: of concurrent exchanges, only one gets a session.
	if _, ok, err := s.takeFlowValue(r.Context(), key); err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code", "CLI sign-in code is invalid or expired")
		return
	}

	tok, _, exp, err := s.authSvc.CreateSessionWithKind(r.Context(), rec.WorkspaceID, rec.UserID, "galaxia-cli", "cli")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	user, _ := s.db.GetUser(r.Context(), rec.UserID)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":       tok,
		"expiresAt":   exp.UTC().Format(time.RFC3339),
		"workspaceId": rec.WorkspaceID,
		"user":        user,
	})
}

func validateLoopbackCallback(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil {
		return nil, errors.New("CLI callback must be a plain http:// loopback URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return nil, errors.New("CLI callback host must be localhost or 127.0.0.1")
	}
	return u, nil
}

// --- Onboarding Completion ---

// POST /api/auth/onboarding/complete: the signed-in person finishes onboarding. Their profile
// and preferences always apply. The workspace settings and invitations in the payload apply
// only to a workspace the caller is still an owner or admin of (TON-18; TON-118 review A3: a
// removed member's session used to rename the team and invite itself back). API keys are
// refused.
func (s *Server) handleCompleteOnboarding(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		WorkspaceKind           string   `json:"workspaceKind"`           // "personal" | "team"
		WorkspaceName           string   `json:"workspaceName"`
		DefaultThreadVisibility string   `json:"defaultThreadVisibility"` // "workspace" | "private"
		AllowPrivateThreads     *bool    `json:"allowPrivateThreads"`
		DisplayName             string   `json:"displayName"`
		AvatarURL               string   `json:"avatarUrl"`
		ThemeMode               string   `json:"themeMode"`
		BgEffect                string   `json:"bgEffect"`
		InviteEmails            []string `json:"inviteEmails"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()
	activeWS, ok := s.memberWorkspaceOrFallback(w, r, p)
	if !ok {
		return
	}
	wsID := activeWS
	uid := p.UserID
	if p.Kind != auth.PrincipalLocalOwner {
		// The role is re-read from workspace_members here, not taken from the principal: a
		// member finishing onboarding inside someone else's team changes only their own profile
		// and preferences, never the workspace or its invitations (TON-105, TON-18). Onboarding
		// sets up your own workspace, so only its owner's answers apply: an admin who just joined
		// a team (by invite link or email, TON-197) doesn't rename it or turn it personal.
		role, err := s.memberRole(ctx, activeWS, uid)
		if err != nil || auth.Role(role) != auth.RoleOwner {
			wsID = ""
		}
	}

	if name := strings.TrimSpace(in.DisplayName); name != "" || in.AvatarURL != "" {
		var namePtr, avatarPtr *string
		if name != "" {
			namePtr = &name
		}
		if in.AvatarURL != "" {
			av := strings.TrimSpace(in.AvatarURL)
			avatarPtr = &av
		}
		_, _ = s.db.UpdateUserProfile(ctx, uid, namePtr, avatarPtr)
	}

	if wsID != "" {
		patch := db.WorkspacePatch{}
		if in.WorkspaceKind == "personal" || in.WorkspaceKind == "team" {
			k := in.WorkspaceKind
			patch.Kind = &k
		}
		if wn := strings.TrimSpace(in.WorkspaceName); wn != "" {
			patch.Name = &wn
		}
		if in.DefaultThreadVisibility == "workspace" || in.DefaultThreadVisibility == "private" {
			v := in.DefaultThreadVisibility
			patch.DefaultThreadVisibility = &v
		}
		if in.AllowPrivateThreads != nil {
			patch.AllowPrivateThreads = in.AllowPrivateThreads
		}
		_, _ = s.db.UpdateWorkspace(ctx, wsID, patch)
	}

	if in.ThemeMode != "" || in.BgEffect != "" {
		prefPatch := db.UserPreferencesPatch{}
		if in.ThemeMode != "" {
			tm := in.ThemeMode
			prefPatch.ThemeMode = &tm
		}
		if in.BgEffect != "" {
			bg := in.BgEffect
			prefPatch.BgEffect = &bg
		}
		_, _ = s.db.PatchUserPreferences(ctx, uid, prefPatch)
	}

	// Send any team invitations requested during onboarding.
	if wsID != "" && len(in.InviteEmails) > 0 {
		inviter, _ := s.db.GetUser(ctx, uid)
		ws, _ := s.db.GetWorkspace(ctx, wsID)
		for _, rawEmail := range in.InviteEmails {
			email, err := auth.NormalizeEmail(rawEmail)
			if err != nil {
				continue
			}
			rawTok := randomHex(24)
			inv, err := s.db.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
				WorkspaceID:     wsID,
				Email:           email,
				Role:            "member",
				InvitedByUserID: uid,
				TokenHash:       auth.HashSecret(rawTok),
			})
			if err == nil && s.mailer != nil {
				inviteURL := s.requestOrigin(r) + "/invitations?invite=" + url.QueryEscape(inv.ID)
				go func(to, fromName, wsName, link string) {
					c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					_ = s.mailer.Send(c, auth.BuildWorkspaceInviteEmail(to, fromName, wsName, link))
				}(email, inviter.Name, ws.Name, inviteURL)
			}
		}
	}

	user, err := s.db.MarkUserOnboarded(ctx, uid)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	ws, _ := s.db.GetWorkspace(ctx, activeWS)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"user":      user,
		"workspace": ws,
	})
}
