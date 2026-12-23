package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

const (
	kvSSOOAuthPrefix      = "sso_auth:state:"
	ssoRateLimitWindow    = time.Minute
	ssoLoginLimitPerIP    = 20
	ssoCallbackLimitPerIP = 30
	ssoMaxConcurrentExch  = 32
)

type ssoOAuthState struct {
	Verifier     string `json:"verifier,omitempty"`
	Nonce        string `json:"nonce,omitempty"`
	Return       string `json:"return"`
	RedirectURI  string `json:"redirectUri"`
	DesktopNonce string `json:"desktopNonce,omitempty"`
	// BindHash: hash of the browser-binding cookie set by the login request (TON-117).
	BindHash string `json:"bindHash"`
}

func (s *Server) mountSSOAuthRoutes(api chiRouter) {
	api.Get("/auth/sso/login", s.handleSSOLogin)
	api.Get("/auth/sso/callback", s.handleSSOCallback)
}

// allowSSORateLimit enforces a per-IP fixed-window limit via the shared KV counter store.
// Fails closed with 503 + Retry-After if the counter store is unavailable or errors (L-4).
func (s *Server) allowSSORateLimit(w http.ResponseWriter, r *http.Request, action string, limit int64) bool {
	counters := s.kvCounters()
	if counters == nil {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "SSO sign-in is temporarily unavailable; please try again shortly.")
		return false
	}
	now := time.Now().Unix()
	win := int64(ssoRateLimitWindow / time.Second)
	window := strconv.FormatInt(now/win, 10)
	retry := int((now/win+1)*win - now)
	if retry < 1 {
		retry = 1
	}
	key := "ratelimit:sso:" + action + ":ip:" + s.clientIP(r) + ":" + window
	n, err := counters.Incr(r.Context(), key, ssoRateLimitWindow)
	if err != nil {
		log.Printf("[sso] rate limit counter error (%s): %s", action, errkind.Of(err))
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "SSO sign-in is temporarily unavailable; please try again shortly.")
		return false
	}
	if n > limit {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		s.auditDenied(r, auth.Principal{Kind: auth.PrincipalAnonymous}, "sso "+action+" rate limited")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many SSO sign-in requests. Please wait a moment and try again.")
		return false
	}
	return true
}

func (s *Server) tryAcquireSSOExchangeSlot() (func(), bool) {
	s.ssoExchSemOnce.Do(func() {
		if s.ssoExchSem == nil {
			s.ssoExchSem = make(chan struct{}, ssoMaxConcurrentExch)
		}
	})
	select {
	case s.ssoExchSem <- struct{}{}:
		return func() { <-s.ssoExchSem }, true
	default:
		return nil, false
	}
}

func (s *Server) auditSSODenied(r *http.Request, email, reason string) {
	if s.telemetry == nil {
		return
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time:        time.Now().UTC(),
		WorkspaceID: s.workspaceID,
		ActorKind:   string(auth.PrincipalAnonymous),
		ActorID:     "",
		Action:      "auth.sso_denied",
		Resource:    "sso:" + email,
		Outcome:     "denied",
		Detail:      map[string]any{"reason": reason, "peer": auth.PeerAddr(r)},
	})
}

func (s *Server) handleSSOLogin(w http.ResponseWriter, r *http.Request) {
	if auth.OnUntrustedListener(r) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	if s.ssoOAuth == nil || !s.ssoOAuth.Enabled() {
		writeError(w, http.StatusNotFound, "sso_not_configured", "SSO sign-in is not configured on this server")
		return
	}
	if !s.allowSSORateLimit(w, r, "login", ssoLoginLimitPerIP) {
		return
	}
	ctx := r.Context()
	state, err := secureRandomHex(16)
	if err != nil {
		log.Printf("[sso] failed to generate oauth state: %s", errkind.Of(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "SSO sign-in is temporarily unavailable")
		return
	}
	verifier := ""
	if s.ssoOAuth.Config.PKCE {
		verifier, err = secureRandomBase64URL(32)
		if err != nil {
			log.Printf("[sso] failed to generate PKCE verifier: %s", errkind.Of(err))
			writeError(w, http.StatusInternalServerError, "internal_error", "SSO sign-in is temporarily unavailable")
			return
		}
	}
	nonce := ""
	if s.ssoOAuth.HasOpenIDScope() {
		nonce, err = secureRandomHex(24)
		if err != nil {
			log.Printf("[sso] failed to generate OIDC nonce: %s", errkind.Of(err))
			writeError(w, http.StatusInternalServerError, "internal_error", "SSO sign-in is temporarily unavailable")
			return
		}
	}
	redirectURI := s.requestOrigin(r) + "/api/auth/sso/callback"
	authURL, err := s.ssoOAuth.AuthorizeURL(ctx, redirectURI, state, verifier, nonce)
	if err != nil {
		log.Printf("[sso] authorize URL setup failed: %s", errkind.Of(err))
		writeError(w, http.StatusBadGateway, "sso_unavailable", "SSO sign-in is temporarily unavailable")
		return
	}
	st := ssoOAuthState{
		Verifier:     verifier,
		Nonce:        nonce,
		Return:       safeReturn(r.URL.Query().Get("return")),
		RedirectURI:  redirectURI,
		DesktopNonce: strings.TrimSpace(r.URL.Query().Get("desktop_nonce")),
	}
	if err := s.bindAndStoreOAuthState(ctx, w, r, kvSSOOAuthPrefix+state, state, oauthStateTTL, func(bindHash string) []byte {
		st.BindHash = bindHash
		raw, _ := json.Marshal(st)
		return raw
	}); err != nil {
		log.Printf("[sso] failed to persist oauth flow state: %s", errkind.Of(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "SSO sign-in is temporarily unavailable")
		return
	}
	if r.URL.Query().Get("format") == "json" {
		writeJSON(w, http.StatusOK, map[string]string{"url": authURL})
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleSSOCallback(w http.ResponseWriter, r *http.Request) {
	if auth.OnUntrustedListener(r) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	if s.ssoOAuth == nil || !s.ssoOAuth.Enabled() || s.authSvc == nil || s.db == nil {
		loginFailed(w, r, "sso_not_configured")
		return
	}
	if !s.allowSSORateLimit(w, r, "callback", ssoCallbackLimitPerIP) {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		loginFailed(w, r, "sso_"+e)
		return
	}
	state, code := q.Get("state"), q.Get("code")
	if state == "" || code == "" {
		loginFailed(w, r, "invalid_state")
		return
	}
	raw, ok, err := s.takeFlowValue(ctx, kvSSOOAuthPrefix+state) // single use
	if err != nil || !ok {
		loginFailed(w, r, "invalid_state")
		return
	}
	var st ssoOAuthState
	if err := json.Unmarshal(raw, &st); err != nil {
		loginFailed(w, r, "invalid_state")
		return
	}
	// Only the browser that started this sign-in may finish it (login CSRF, TON-117).
	if !s.oauthBrowserMatches(w, r, state, st.BindHash) {
		s.auditDenied(r, auth.Principal{Kind: auth.PrincipalAnonymous}, "sso callback browser mismatch")
		loginFailed(w, r, "browser_mismatch")
		return
	}

	release, ok := s.tryAcquireSSOExchangeSlot()
	if !ok {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "sso_busy", "SSO sign-in is busy right now; try again in a moment")
		return
	}
	defer release()

	u, err := s.ssoOAuth.ExchangeAndFetchUser(ctx, code, st.RedirectURI, st.Verifier, st.Nonce)
	if err != nil {
		if errors.Is(err, auth.ErrSSOInvalidEmail) && s.ssoOAuth.HasAllowlist() {
			s.auditSSODenied(r, "(invalid-or-missing)", "missing or invalid email rejected by SSO allowlist")
			loginFailed(w, r, "sso_not_allowed")
			return
		}
		s.auditDenied(r, auth.Principal{Kind: auth.PrincipalAnonymous}, "sso exchange failed")
		loginFailed(w, r, "sso_exchange_failed")
		return
	}

	// Enforce TON618_SSO_ALLOWLIST before provisioning, linking, or issuing any session.
	if s.ssoOAuth.HasAllowlist() && (!u.EmailVerified || !s.ssoOAuth.EmailAllowed(u.Email)) {
		reason := "email not on SSO allowlist"
		if !u.EmailVerified {
			reason = "unverified email rejected by SSO allowlist"
		}
		s.auditSSODenied(r, u.Email, reason)
		loginFailed(w, r, "sso_not_allowed")
		return
	}

	ns := s.ssoOAuth.IdentityNamespace()
	scopedSub := s.ssoOAuth.ScopedProviderUserID(u)
	user, activeWS, err := s.findOrProvisionUserByScopedIdentity(
		ctx, "sso", ns, scopedSub, u.Sub, u.SubClaim, u.Email, u.Name, u.AvatarURL, u.EmailVerified, nil, "",
	)
	if errors.Is(err, errEmailInUse) {
		loginFailed(w, r, "email_in_use")
		return
	}
	if errors.Is(err, errMockEmailReserved) {
		loginFailed(w, r, "sso_exchange_failed")
		return
	}
	if err != nil {
		loginFailed(w, r, "provision_failed")
		return
	}
	if st.DesktopNonce != "" {
		deepLink, err := s.mintDesktopAuthRedirect(ctx, "sso", user.ID, activeWS, st.DesktopNonce)
		if err != nil {
			loginFailed(w, r, "session_failed")
			return
		}
		s.auditSession(r, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: activeWS, UserID: user.ID}, "auth.sso_signin", map[string]any{"clientKind": "desktop"})
		http.Redirect(w, r, deepLink, http.StatusFound)
		return
	}
	cookieVal, _, exp, err := s.authSvc.CreateSessionWithKind(ctx, activeWS, user.ID, r.UserAgent(), "web")
	if err != nil {
		loginFailed(w, r, "session_failed")
		return
	}
	s.setSessionCookie(w, r, cookieVal, exp)
	s.auditSession(r, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: activeWS, UserID: user.ID}, "auth.sso_signin", map[string]any{"clientKind": "web"})
	http.Redirect(w, r, safeReturn(st.Return), http.StatusFound)
}

func (s *Server) findOrProvisionUserByScopedIdentity(
	ctx context.Context,
	provider, providerNamespace, providerUserID, rawSub, subClaim, rawEmail, name, avatarURL string,
	emailVerified bool,
	githubID *int64,
	githubLogin string,
) (protocol.User, string, error) {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	// Real provider flows never sign into, create or link a developer mock user.
	if config.IsMockEmail(email) || strings.HasPrefix(provider, "mock_") {
		return protocol.User{}, "", errMockEmailReserved
	}
	if provider == "sso" && strings.TrimSpace(providerNamespace) == "" {
		return protocol.User{}, "", errors.New("sso identity requires a non-empty provider namespace")
	}
	// TON618_GITHUB_SIGNIN=off: no GitHub identity signs in, links or becomes a user (TON-351).
	if provider == "github" && !s.cfg.GitHubSignInEnabled() {
		return protocol.User{}, "", errGitHubSignInOff
	}

	// 1. Lookup by exact external identity (provider + providerNamespace + providerUserID).
	// Fall through only on ErrNotFound; real DB errors fail closed instead of provisioning duplicates (M-6).
	if u, wsID, found, err := s.resolveBoundIdentity(ctx, provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL, emailVerified, githubLogin); err != nil {
		return protocol.User{}, "", err
	} else if found {
		return u, wsID, nil
	}

	// 2. Lookup by verified email to unify GitHub / Google / SSO / Email into one account. Both
	// sides must be verified: an existing account whose address was never verified could be
	// a squatter's, and linking would hand them the real owner's sign-in.
	if u, wsID, found, err := s.linkExistingVerifiedEmail(ctx, provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL, emailVerified, githubID, githubLogin); errors.Is(err, errEmailInUse) {
		// L-8: a concurrent first login for this exact scoped identity may have committed between
		// Step 1's miss and Step 2's email lookup. Re-read the exact bound identity once before denying.
		if wu, wWS, wFound, wErr := s.resolveBoundIdentity(ctx, provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL, emailVerified, githubLogin); wErr != nil {
			return protocol.User{}, "", wErr
		} else if wFound {
			return wu, wWS, nil
		}
		return protocol.User{}, "", errEmailInUse
	} else if err != nil {
		return protocol.User{}, "", err
	} else if found {
		return u, wsID, nil
	}

	// 3. Provision a brand-new user with their own personal workspace & Free billing account.
	// M-8 & M-11: an unverified SSO account MUST NOT reserve users.email OR publish an unverified
	// claim into user_identities.email (keep both "" and record the unverified address strictly in
	// profile["pendingEmail"] until mailbox ownership is proven).
	userEmail := email
	identEmail := email
	pendingSSO := provider == "sso" && !emailVerified
	if pendingSSO {
		userEmail = ""
		identEmail = ""
	}
	profile := buildIdentityProfile(name, avatarURL, githubLogin, rawSub, subClaim, email, pendingSSO)
	u, ws, err := s.db.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email:             userEmail,
		IdentityEmail:     identEmail,
		Name:              name,
		AvatarURL:         avatarURL,
		EmailVerified:     emailVerified,
		Provider:          provider,
		ProviderNamespace: providerNamespace,
		ProviderUserID:    providerUserID,
		ProviderProfile:   profile,
		GitHubID:          githubID,
		GitHubLogin:       githubLogin,
	})
	if errors.Is(err, db.ErrIdentityConflict) || errors.Is(err, db.ErrEmailConflict) {
		// Another concurrent first login won either the identity or email unique constraint;
		// the lost transaction rolled back cleanly (M-6, L-8). Re-read exact scoped identity first.
		if wu, wsID, found, rErr := s.resolveBoundIdentity(ctx, provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL, emailVerified, githubLogin); rErr != nil {
			return protocol.User{}, "", rErr
		} else if found {
			return wu, wsID, nil
		}
		if errors.Is(err, db.ErrEmailConflict) {
			if lu, wsID, found, rErr := s.linkExistingVerifiedEmail(ctx, provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL, emailVerified, githubID, githubLogin); rErr != nil {
				return protocol.User{}, "", rErr
			} else if found {
				return lu, wsID, nil
			}
		}
		return protocol.User{}, "", err
	}
	if err != nil {
		return protocol.User{}, "", err
	}
	return u, ws.ID, nil
}

func (s *Server) resolveBoundIdentity(
	ctx context.Context,
	provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL string,
	emailVerified bool,
	githubLogin string,
) (protocol.User, string, bool, error) {
	ident, err := s.db.GetUserIdentityScoped(ctx, provider, providerNamespace, providerUserID)
	if errors.Is(err, db.ErrNotFound) {
		return protocol.User{}, "", false, nil
	}
	if err != nil {
		return protocol.User{}, "", false, err
	}
	u, err := s.db.GetUser(ctx, ident.UserID)
	if err != nil {
		return protocol.User{}, "", false, err
	}
	if config.IsMockEmail(u.Email) {
		return protocol.User{}, "", false, errMockEmailReserved
	}
	// M-8, M-11 & L-12: attempt verified email claim BEFORE writing user_identities.email so a
	// conflicting or failed claim NEVER publishes an unowned email onto user_identities.email.
	if emailVerified && u.EmailVerifiedAt == "" && email != "" &&
		(u.Email == "" || strings.EqualFold(strings.TrimSpace(u.Email), email)) {
		promoted, pErr := s.db.ClaimVerifiedUserEmail(ctx, u.ID, email)
		switch {
		case pErr == nil:
			u = promoted
		case errors.Is(pErr, db.ErrEmailConflict):
			return protocol.User{}, "", false, errEmailInUse
		case errors.Is(pErr, db.ErrNotFound):
			// Conditional WHERE did not match (concurrent email change or already verified):
			// re-read fresh state and never promote a changed stored address from stale evidence.
			fresh, rErr := s.db.GetUser(ctx, u.ID)
			if rErr != nil {
				return protocol.User{}, "", false, rErr
			}
			u = fresh
		default:
			return protocol.User{}, "", false, pErr
		}
	}
	// M-11: for SSO, publish owned email into user_identities.email ONLY when verified ownership
	// is established (emailVerified && u.EmailVerifiedAt != ""); otherwise keep user_identities.email
	// empty and store the unverified claim solely in profile["pendingEmail"].
	pendingSSO := provider == "sso" && (!emailVerified || u.EmailVerifiedAt == "")
	ownedIdentEmail := email
	if pendingSSO {
		ownedIdentEmail = ""
	}
	u, err = s.upsertIdentityAndSyncProfile(ctx, u, provider, providerNamespace, providerUserID, rawSub, subClaim, ownedIdentEmail, email, name, avatarURL, pendingSSO, githubLogin)
	if err != nil {
		return protocol.User{}, "", false, err
	}
	return u, s.resolveActiveWorkspaceForUser(ctx, u), true, nil
}

func (s *Server) linkExistingVerifiedEmail(
	ctx context.Context,
	provider, providerNamespace, providerUserID, rawSub, subClaim, email, name, avatarURL string,
	emailVerified bool,
	githubID *int64,
	githubLogin string,
) (protocol.User, string, bool, error) {
	if email == "" {
		return protocol.User{}, "", false, nil
	}
	u, err := s.db.GetUserByEmailGlobal(ctx, email)
	if errors.Is(err, db.ErrNotFound) {
		return protocol.User{}, "", false, nil
	}
	if err != nil {
		return protocol.User{}, "", false, err
	}
	if !emailVerified || u.EmailVerifiedAt == "" {
		return protocol.User{}, "", false, errEmailInUse
	}
	u, err = s.upsertIdentityAndSyncProfile(ctx, u, provider, providerNamespace, providerUserID, rawSub, subClaim, email, email, name, avatarURL, false, githubLogin)
	if err != nil {
		return protocol.User{}, "", false, err
	}
	if githubID != nil && *githubID != 0 {
		_, _ = s.db.LinkUserGitHub(ctx, u.ID, *githubID, githubLogin, name, email, avatarURL)
	}
	return u, s.resolveActiveWorkspaceForUser(ctx, u), true, nil
}

func buildIdentityProfile(name, avatarURL, githubLogin, rawSub, subClaim, email string, pendingEmail bool) map[string]any {
	prof := map[string]any{"name": name, "avatarUrl": avatarURL, "login": githubLogin}
	if rawSub != "" {
		prof["sub"] = rawSub
	}
	if subClaim != "" {
		prof["subClaim"] = subClaim
	}
	if pendingEmail && email != "" {
		prof["pendingEmail"] = email
	}
	return prof
}

// upsertIdentityAndSyncProfile records the external identity row, verifies ownership matches u.ID
// (so a conflicting identity owner can never be overwritten or bound to another session, M-6 / L-9),
// and keeps the user's profile avatar (and previously empty display name) in sync on returning logins.
// ownedEmail is written to user_identities.email ("" for pending/unverified SSO claims, M-11);
// assertedEmail is stored under profile["pendingEmail"] only when pendingEmail is true.
func (s *Server) upsertIdentityAndSyncProfile(
	ctx context.Context,
	u protocol.User,
	provider, providerNamespace, providerUserID, rawSub, subClaim, ownedEmail, assertedEmail, name, avatarURL string,
	pendingEmail bool,
	githubLogin string,
) (protocol.User, error) {
	saved, err := s.db.UpsertUserIdentity(ctx, db.UserIdentityRow{
		UserID: u.ID, Provider: provider, ProviderNamespace: providerNamespace, ProviderUserID: providerUserID, Email: ownedEmail,
		Profile: buildIdentityProfile(name, avatarURL, githubLogin, rawSub, subClaim, assertedEmail, pendingEmail),
	})
	if err != nil {
		return protocol.User{}, err
	}
	if saved.UserID != u.ID {
		return protocol.User{}, db.ErrIdentityConflict
	}
	name = strings.TrimSpace(name)
	avatarURL = strings.TrimSpace(avatarURL)
	var namePtr, avatarPtr *string
	if name != "" && strings.TrimSpace(u.Name) == "" {
		namePtr = &name
	}
	if avatarURL != "" && avatarURL != u.AvatarURL {
		avatarPtr = &avatarURL
	}
	if namePtr != nil || avatarPtr != nil {
		if updated, err := s.db.UpdateUserProfile(ctx, u.ID, namePtr, avatarPtr); err == nil {
			u = updated
		}
	}
	return u, nil
}
