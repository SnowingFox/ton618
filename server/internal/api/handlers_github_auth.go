package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// W14: the platform GitHub App (manifest registration, installations) and GitHub sign-in.

const (
	manifestStateTTL = time.Hour        // GitHub allows one hour for the manifest flow
	oauthStateTTL    = 10 * time.Minute // sign-in round trip
	kvManifestPrefix = "github_app:manifest:"
	kvOAuthPrefix    = "github_auth:state:"
)

// mountGitHubAppRoutes registers /api/github-app/*, /api/auth/github/*, /api/auth/logout and
// /api/admin/users (called from Router).
func (s *Server) mountGitHubAppRoutes(api chi.Router) {
	api.Post("/github-app/manifest", s.handleGitHubAppManifest)
	api.Post("/github-app/conversions", s.handleGitHubAppConversion)
	api.Get("/github-app", s.handleGetGitHubApp)
	api.Delete("/github-app", s.handleDeleteGitHubApp)
	api.Post("/github-app/installations/sync", s.handleSyncGitHubInstallations)
	api.Post("/github-app/installations/{id}/token-check", s.handleGitHubInstallationTokenCheck)
	api.Get("/github/installations", s.handleMyGitHubInstallations)

	api.Get("/auth/providers", s.handleAuthProviders)
	api.Get("/auth/github/login", s.handleGitHubLogin)
	api.Get("/auth/github/callback", s.handleGitHubCallback)
	api.Post("/auth/logout", s.handleLogout)
	api.Get("/auth/me", s.handleAuthMe)

	api.Get("/admin/users", s.handleAdminUsers)
	api.Patch("/admin/users/{id}", s.handleAdminSetUserRole)
}

func (s *Server) githubReady(w http.ResponseWriter) bool {
	if s.github == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "github_unavailable", "GitHub integration is not configured on this server")
		return false
	}
	return true
}

// requireGitHubAppAdmin gates the server-wide GitHub App (register, replace, delete, check
// installations): a workspace owner/admin in local mode; only the server operator in jwt mode,
// where every sign-up owns a personal workspace (TON-117).
func (s *Server) requireGitHubAppAdmin(w http.ResponseWriter, r *http.Request) bool {
	if s.cfg.AuthMode != "jwt" {
		return s.requireBillingAdmin(w, r)
	}
	if s.isBillingOperator(r) {
		return true
	}
	writeError(w, http.StatusForbidden, "operator_only", "Only the server operator can manage this server's GitHub App")
	return false
}

// kvValues is the short-lived value store for flow state (memory when no kv is wired).
// kvCounters is the store for fixed-window counters (rate limits): the shared kv when
// configured, else this process's flow-state memory.
func (s *Server) kvCounters() kv.Store {
	if s.kv != nil {
		return s.kv
	}
	return s.flowState
}

func (s *Server) kvValues() kv.ValueStore {
	if vs, ok := s.kv.(kv.ValueStore); ok {
		return vs
	}
	return s.flowState
}

// --- app registration ---

type manifestState struct {
	BaseURL   string `json:"baseUrl"`
	ActorKind string `json:"actorKind"`
	ActorID   string `json:"actorId"`
}

// POST /api/github-app/manifest (admin) → ManifestForm.
func (s *Server) handleGitHubAppManifest(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || !s.requireGitHubAppAdmin(w, r) {
		return
	}
	if s.github.EnvManaged() {
		writeError(w, http.StatusConflict, "env_managed", githubapp.ErrEnvManaged.Error())
		return
	}
	var in githubapp.ManifestInput
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
			return
		}
	}
	form, err := githubapp.BuildManifest(in, s.github.WebBaseURL(), githubapp.ShortSuffix())
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	kind, actor := s.requestActor(r)
	raw, _ := json.Marshal(manifestState{BaseURL: form.BaseURL, ActorKind: kind, ActorID: actor})
	if err := s.kvValues().SetValue(r.Context(), kvManifestPrefix+form.State, raw, manifestStateTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	s.github.Audit(s.requestWorkspaceID(r), kind, actor, "github_app.manifest", "allowed",
		map[string]any{"name": form.Parsed.Name, "org": in.Org, "baseUrl": form.BaseURL})
	writeJSON(w, http.StatusOK, form)
}

// POST /api/github-app/conversions (admin) {code, state} → AppInfo.
func (s *Server) handleGitHubAppConversion(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || !s.requireGitHubAppAdmin(w, r) {
		return
	}
	var in struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.Code) == "" || strings.TrimSpace(in.State) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "code and state are required")
		return
	}
	ctx := r.Context()
	key := kvManifestPrefix + strings.TrimSpace(in.State)
	raw, ok, err := s.kvValues().GetValue(ctx, key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	kind, actor := s.requestActor(r)
	ws := s.requestWorkspaceID(r)
	if !ok {
		s.github.Audit(ws, kind, actor, "github_app.created", "denied", map[string]any{"reason": "unknown or expired state"})
		writeError(w, http.StatusBadRequest, "invalid_state", "This GitHub App registration link expired or was already used; start again with `galaxia github-app create`.")
		return
	}
	_ = s.kvValues().DeleteValue(ctx, key) // single use
	var st manifestState
	_ = json.Unmarshal(raw, &st)
	if st.ActorID != "" && st.ActorID != actor {
		// Only the admin who started the registration may finish it.
		s.github.Audit(ws, kind, actor, "github_app.created", "denied", map[string]any{"reason": "different actor"})
		writeError(w, http.StatusBadRequest, "invalid_state", "This GitHub App registration was started by someone else; start again with `galaxia github-app create`.")
		return
	}
	info, err := s.github.CompleteManifest(ctx, in.Code, actor, st.BaseURL)
	if err != nil {
		s.github.Audit(ws, kind, actor, "github_app.created", "error", map[string]any{"error": err.Error()})
		writeError(w, http.StatusBadGateway, "github_error", err.Error())
		return
	}
	s.github.Audit(ws, kind, actor, "github_app.created", "allowed",
		map[string]any{"appId": info.AppID, "slug": info.Slug, "owner": info.Owner, "baseUrl": st.BaseURL})
	writeJSON(w, http.StatusOK, info)
}

// GitHubAppStatus is GET /api/github-app.
type GitHubAppStatus struct {
	Configured    bool                     `json:"configured"`
	App           *githubapp.AppInfo       `json:"app,omitempty"`
	Installations []githubapp.Installation `json:"installations"`
	// InstallationsError reports why GitHub couldn't be asked (the stored list is shown).
	InstallationsError string `json:"installationsError,omitempty"`
}

// GET /api/github-app → app (no secrets) + installations (?refresh=1 re-lists from GitHub).
func (s *Server) handleGetGitHubApp(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	ctx := r.Context()
	info, err := s.github.App(ctx)
	if errors.Is(err, githubapp.ErrNotConfigured) {
		writeJSON(w, http.StatusOK, GitHubAppStatus{Installations: []githubapp.Installation{}})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := GitHubAppStatus{Configured: true, App: &info}
	ws := s.requestWorkspaceID(r)
	if r.URL.Query().Get("refresh") == "1" {
		if _, err := s.github.SyncInstallations(ctx, ws); err != nil {
			out.InstallationsError = err.Error()
		}
	}
	if out.Installations, err = s.github.Installations(ctx, ws); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// DELETE /api/github-app (admin): forget the app locally; it stays on GitHub.
func (s *Server) handleDeleteGitHubApp(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || !s.requireGitHubAppAdmin(w, r) {
		return
	}
	info, err := s.github.Delete(r.Context())
	if errors.Is(err, githubapp.ErrEnvManaged) {
		writeError(w, http.StatusConflict, "env_managed", err.Error())
		return
	}
	if errors.Is(err, githubapp.ErrNotConfigured) {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	kind, actor := s.requestActor(r)
	s.github.Audit(s.requestWorkspaceID(r), kind, actor, "github_app.deleted", "allowed", map[string]any{"appId": info.AppID, "slug": info.Slug})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "slug": info.Slug, "settingsUrl": info.SettingsURL,
		"message": "Removed from galaxia. Delete the app on GitHub too: " + info.SettingsURL + " → Advanced → Delete GitHub App."})
}

// POST /api/github-app/installations/sync (admin): re-list installations with the app JWT.
func (s *Server) handleSyncGitHubInstallations(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || !s.requireGitHubAppAdmin(w, r) {
		return
	}
	list, err := s.github.SyncInstallations(r.Context(), s.requestWorkspaceID(r))
	if errors.Is(err, githubapp.ErrNotConfigured) {
		writeError(w, http.StatusConflict, "not_configured", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// POST /api/github-app/installations/{id}/token-check (admin): mint an installation token and
// report its expiry, never the token.
func (s *Server) handleGitHubInstallationTokenCheck(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || !s.requireGitHubAppAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "installation id must be a number")
		return
	}
	tok, err := s.github.InstallationToken(r.Context(), id, nil, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installationId": id, "expiresAt": tok.ExpiresAt.UTC().Format(time.RFC3339)})
}

// GET /api/github/installations: the installations the signed-in user can see (their token).
func (s *Server) handleMyGitHubInstallations(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	p := auth.FromContext(r.Context())
	list, err := s.github.UserInstallations(r.Context(), s.requestWorkspaceID(r), p.UserID)
	switch {
	case errors.Is(err, githubapp.ErrNoUserToken), errors.Is(err, githubapp.ErrReauthorize):
		writeError(w, http.StatusConflict, "github_signin_required", err.Error())
		return
	case errors.Is(err, githubapp.ErrNotConfigured):
		writeError(w, http.StatusConflict, "not_configured", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "github_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// --- sign-in ---

type oauthState struct {
	Verifier     string `json:"verifier"`
	Return       string `json:"return"`
	RedirectURI  string `json:"redirectUri"`
	DesktopNonce string `json:"desktopNonce,omitempty"`
	Standalone   bool   `json:"standalone,omitempty"`
	// BindHash: hash of the browser-binding cookie set by the login request (TON-117).
	BindHash string `json:"bindHash"`
}

// AuthProviders is GET /api/auth/providers (public): what the sign-in page can offer.
type AuthProviders struct {
	GitHub        bool   `json:"github"`
	Google        bool   `json:"google"`
	Email         bool   `json:"email"`
	EmailProvider string `json:"emailProvider,omitempty"`
	// InviteEmails: this server sends email (a real mail provider), so an email invitation
	// reaches the person; otherwise they find it when they sign in with that address (TON-197).
	InviteEmails bool `json:"inviteEmails"`
	// Password: username + password sign-in is on (GALAXIA_PASSWORD_SIGNIN, testing only).
	Password      bool `json:"password"`
	StripeEnabled bool `json:"stripeEnabled"`
	// BillingCheckout is how self-serve checkout works here: stripe | instant (dev only) |
	// unavailable (no payment provider; checkout is 503 billing_unavailable).
	BillingCheckout string `json:"billingCheckout"`
	AppSlug         string `json:"appSlug,omitempty"`
	InstallURL      string `json:"installUrl,omitempty"`
	LocalMode       bool   `json:"localMode"`
	// DevAuth: developer mock sign-in (/api/dev/auth/*) is enabled on this server.
	DevAuth bool `json:"devAuth"`
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	out := AuthProviders{
		LocalMode:       s.cfg.AuthMode != "jwt",
		Google:          s.googleOAuth != nil && s.googleOAuth.Enabled(),
		Email:           s.otpSvc != nil,
		Password:        s.passwordSvc != nil,
		StripeEnabled:   s.stripe != nil && s.stripe.Enabled(),
		BillingCheckout: s.checkoutMode(),
		DevAuth:         s.devAuth,
	}
	out.InviteEmails = s.mailer != nil && s.mailer.ProviderName() != "dev_log"
	// The mail provider is only worth naming when email sign-in is offered.
	if out.Email && s.mailer != nil {
		out.EmailProvider = s.mailer.ProviderName()
	}
	if s.github != nil {
		if info, err := s.github.App(r.Context()); err == nil {
			out.GitHub, out.AppSlug, out.InstallURL = true, info.Slug, info.InstallURL
		}
	}
	if !out.GitHub && s.standaloneGitHubEnabled() {
		out.GitHub = true
	}
	writeJSON(w, http.StatusOK, out)
}

// safeReturn keeps the post-login redirect on this site: a path that starts with exactly one
// "/". Any control character or whitespace is refused, not only CR/LF: browsers strip tab and
// newlines from URLs (WHATWG), so "/\t/evil.example" would become "//evil.example", another
// site (TON-118, review A4). Backslashes are refused too ("/\\evil.example" is "//evil.example"
// to a browser).
func safeReturn(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsRune(raw, '\\') ||
		strings.ContainsFunc(raw, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) {
		return "/"
	}
	if u, err := url.Parse(raw); err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return raw
}

// requestOrigin is the browser-facing origin of r: configured PublicURL when set, else r.Host
// (client-controlled X-Forwarded-Host headers are not trusted).
func (s *Server) requestOrigin(r *http.Request) string {
	if pub := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/"); pub != "" {
		return pub
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// GET /api/auth/github/login?return=/path[&desktop_nonce=...] → 302 to GitHub's authorize page.
func (s *Server) handleGitHubLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	state, verifier := githubapp.NewState(), githubapp.NewPKCEVerifier()
	desktopNonce := strings.TrimSpace(r.URL.Query().Get("desktop_nonce"))
	// The redirect_uri must match the callback URL registered in the manifest exactly. The Vite
	// dev proxy rewrites Host (changeOrigin), so the app's stored base URL wins when using the platform app.
	redirectURI := s.requestOrigin(r) + githubapp.OAuthCallbackPath
	var authURL string
	standalone := false
	if s.github != nil {
		if info, err := s.github.App(ctx); err == nil && info.BaseURL != "" {
			redirectURI = info.BaseURL + githubapp.OAuthCallbackPath
		}
		var err error
		authURL, err = s.github.AuthorizeURL(ctx, redirectURI, state, verifier)
		if errors.Is(err, githubapp.ErrNotConfigured) {
			if s.standaloneGitHubEnabled() {
				standalone = true
				authURL = s.standaloneGitHubAuthorizeURL(redirectURI, state, verifier)
			} else {
				writeError(w, http.StatusConflict, "not_configured", err.Error())
				return
			}
		} else if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
	} else if s.standaloneGitHubEnabled() {
		standalone = true
		authURL = s.standaloneGitHubAuthorizeURL(redirectURI, state, verifier)
	} else {
		writeError(w, http.StatusServiceUnavailable, "github_unavailable", "GitHub sign-in is not configured on this server")
		return
	}
	raw, _ := json.Marshal(oauthState{
		Verifier:     verifier,
		Return:       safeReturn(r.URL.Query().Get("return")),
		RedirectURI:  redirectURI,
		DesktopNonce: desktopNonce,
		Standalone:   standalone,
		BindHash:     s.bindOAuthBrowser(w, r, state, oauthStateTTL),
	})
	if err := s.kvValues().SetValue(ctx, kvOAuthPrefix+state, raw, oauthStateTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if r.URL.Query().Get("format") == "json" {
		writeJSON(w, http.StatusOK, map[string]string{"url": authURL})
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

// loginFailed sends the browser back to the sign-in page with a safely encoded error code.
func loginFailed(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/signin?error="+url.QueryEscape(sanitizeErrorCode(code)), http.StatusFound)
}

func sanitizeErrorCode(raw string) string {
	var b strings.Builder
	for _, ch := range raw {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteRune(ch)
		} else if ch == ' ' {
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	if b.Len() == 0 {
		return "oauth_error"
	}
	return b.String()
}

// GET /api/auth/github/callback?code&state: exchange, admit, link the user, start a session.
// A connect round trip started from Settings → Integrations shares this callback URL (the one
// registered on the app) and is handed over to the integration callback.
func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if s.isIntegrationState(r.Context(), r.URL.Query().Get("state")) {
		s.handleGitHubIntegrationCallback(w, r)
		return
	}
	if s.authSvc == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "sign-in needs the auth service")
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		loginFailed(w, r, "github_"+strings.ReplaceAll(e, " ", "_"))
		return
	}
	state, code := q.Get("state"), q.Get("code")
	if state == "" || code == "" {
		loginFailed(w, r, "invalid_state")
		return
	}
	raw, ok, err := s.takeFlowValue(ctx, kvOAuthPrefix+state) // single use
	if err != nil || !ok {
		loginFailed(w, r, "invalid_state")
		return
	}
	var st oauthState
	_ = json.Unmarshal(raw, &st)
	// Only the browser that started this sign-in may finish it: a callback URL carried to
	// another browser would sign that browser into someone else's account (login CSRF).
	if !s.oauthBrowserMatches(w, r, state, st.BindHash) {
		if s.github != nil {
			s.github.Audit(s.workspaceID, "anonymous", "", "auth.github_login", "denied", map[string]any{"reason": "browser mismatch"})
		}
		loginFailed(w, r, "browser_mismatch")
		return
	}
	var tok githubapp.UserToken
	if st.Standalone {
		tok, err = s.standaloneGitHubExchange(ctx, code, st.RedirectURI, st.Verifier)
	} else if s.github != nil {
		tok, err = s.github.ExchangeCode(ctx, code, st.RedirectURI, st.Verifier)
	} else {
		err = errors.New("github oauth unavailable")
	}
	if err != nil {
		if s.github != nil {
			s.github.Audit(s.workspaceID, "anonymous", "", "auth.github_login", "error", map[string]any{"error": err.Error()})
		}
		loginFailed(w, r, "exchange_failed")
		return
	}
	var gu githubapp.GitHubUser
	var verifiedEmail string
	if s.github != nil {
		gu, err = s.github.FetchUser(ctx, tok.AccessToken)
		if err == nil {
			verifiedEmail = s.github.PrimaryEmail(ctx, tok.AccessToken)
		}
	} else {
		gu, err = fetchGitHubUserDirect(ctx, tok.AccessToken)
		if err == nil {
			verifiedEmail = fetchGitHubPrimaryEmailDirect(ctx, tok.AccessToken)
		}
	}
	if err != nil {
		loginFailed(w, r, "github_user_failed")
		return
	}
	// Only the primary, verified address from /user/emails identifies the person across
	// providers. The public profile email (/user) is display data and never links accounts.
	emailVerified := verifiedEmail != ""
	if emailVerified {
		gu.Email = verifiedEmail
	}
	user, err := s.admitGitHubUser(ctx, gu, tok.AccessToken, emailVerified)
	if errors.Is(err, errEmailInUse) {
		loginFailed(w, r, "email_in_use")
		return
	}
	if errors.Is(err, errNotInvited) {
		if s.github != nil {
			s.github.Audit(s.workspaceID, "github", gu.Login, "auth.github_login", "denied", map[string]any{"login": gu.Login, "reason": "not invited"})
		}
		loginFailed(w, r, "not_invited")
		return
	}
	if err != nil {
		loginFailed(w, r, "link_failed")
		return
	}
	if s.github != nil && !st.Standalone {
		if err := s.github.SaveUserToken(ctx, user.WorkspaceID, user.UserID, gu, tok); err != nil {
			loginFailed(w, r, "token_store_failed")
			return
		}
	}
	if st.DesktopNonce != "" {
		deepLink, err := s.mintDesktopAuthRedirect(ctx, user.UserID, user.WorkspaceID, st.DesktopNonce)
		if err != nil {
			loginFailed(w, r, "session_failed")
			return
		}
		http.Redirect(w, r, deepLink, http.StatusFound)
		return
	}
	cookie, _, exp, err := s.authSvc.CreateSessionWithKind(ctx, user.WorkspaceID, user.UserID, r.UserAgent(), "web")
	if err != nil {
		loginFailed(w, r, "session_failed")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: cookie, Path: "/", Expires: exp, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(st.RedirectURI, "https://")})
	if s.github != nil {
		s.github.Audit(user.WorkspaceID, "user", user.UserID, "auth.github_login", "allowed", map[string]any{"login": gu.Login, "role": user.Role})
		if !st.Standalone {
			// Installations are polled (no webhooks locally): refresh what this user can see.
			go func(ws, uid string) {
				c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_, _ = s.github.UserInstallations(c, ws, uid)
			}(user.WorkspaceID, user.UserID)
		}
	}
	http.Redirect(w, r, st.Return, http.StatusFound)
}

func fetchGitHubUserDirect(ctx context.Context, accessToken string) (githubapp.GitHubUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return githubapp.GitHubUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return githubapp.GitHubUser{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return githubapp.GitHubUser{}, errors.New("github user fetch failed")
	}
	var gu githubapp.GitHubUser
	if err := json.NewDecoder(resp.Body).Decode(&gu); err != nil {
		return githubapp.GitHubUser{}, err
	}
	return gu, nil
}

// fetchGitHubPrimaryEmailDirect is githubapp.Platform.PrimaryEmail for the standalone OAuth
// app (scope user:email): the primary verified address, "" when there is none.
func fetchGitHubPrimaryEmailDirect(ctx context.Context, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user/emails", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&emails) != nil {
		return ""
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return e.Email
		}
	}
	return ""
}

var errNotInvited = errors.New("not invited")

// admitGitHubUser applies the access policy and links or provisions the galaxia user:
//   - an already linked GitHub account signs in as its user (active/default workspace);
//   - when GALAXIA_GITHUB_ALLOWED is set, only listed logins/orgs are admitted;
//   - in multi-tenant jwt mode with no allowlist, new GitHub users self-signup into their own
//     personal workspace (or unify with an existing verified email account);
//   - in local mode with no allowlist, the first GitHub sign-in claims local-owner.
//
// emailVerified says gu.Email is the account's primary verified address (GitHub /user/emails);
// only then may it link to an existing account with the same address.
func (s *Server) admitGitHubUser(ctx context.Context, gu githubapp.GitHubUser, token string, emailVerified bool) (db.GitHubUserRow, error) {
	// A GitHub account whose email sits in the developer mock domain never signs in.
	if config.IsMockEmail(gu.Email) {
		return db.GitHubUserRow{}, errMockEmailReserved
	}
	if u, err := s.db.GetUserByGitHubID(ctx, gu.ID); err == nil {
		linked, err := s.db.LinkUserGitHub(ctx, u.UserID, gu.ID, gu.Login, gu.Name, "", gu.AvatarURL)
		if err != nil {
			return db.GitHubUserRow{}, err
		}
		if full, err := s.db.GetUser(ctx, linked.UserID); err == nil {
			linked.WorkspaceID = s.resolveActiveWorkspaceForUser(ctx, full)
		}
		return linked, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return db.GitHubUserRow{}, err
	}

	// Respect explicit GALAXIA_GITHUB_ALLOWED allowlist whenever configured.
	hasAllowlist := strings.TrimSpace(s.cfg.GitHubAllowed) != ""
	if hasAllowlist && !s.githubAllowed(ctx, gu.Login, token, false) {
		return db.GitHubUserRow{}, errNotInvited
	}

	// Local mode without allowlist: first GitHub sign-in claims local-owner. Only a verified
	// address is stored ("" keeps the owner's email; a new member gets the noreply address).
	if s.cfg.AuthMode != "jwt" {
		ws := s.workspaceID
		email := ""
		if emailVerified {
			email = gu.Email
		}
		n, err := s.db.CountGitHubUsers(ctx, ws)
		if err != nil {
			return db.GitHubUserRow{}, err
		}
		if n == 0 {
			return s.db.LinkUserGitHub(ctx, s.userID, gu.ID, gu.Login, gu.Name, email, gu.AvatarURL)
		}
		if !hasAllowlist {
			return db.GitHubUserRow{}, errNotInvited
		}
		created, err := s.db.CreateGitHubUser(ctx, ws, string(auth.RoleMember), gu.ID, gu.Login, gu.Name, email, gu.AvatarURL)
		if err == nil {
			_ = s.db.AddWorkspaceMember(ctx, ws, created.UserID, string(auth.RoleMember))
		}
		return created, err
	}

	// Multi-tenant jwt mode: provision a dedicated personal workspace (or unify by verified email).
	// Without a verified address the account gets GitHub's noreply address, so an unverified
	// email can neither link to nor collide with someone else's account.
	ghID := gu.ID
	email := gu.Email
	if !emailVerified {
		email = gu.NoReplyEmail()
	}
	u, activeWS, err := s.findOrProvisionUserByIdentity(ctx, "github", strconv.FormatInt(gu.ID, 10), email, gu.Name, gu.AvatarURL, emailVerified, &ghID, gu.Login)
	if err != nil {
		return db.GitHubUserRow{}, err
	}
	return db.GitHubUserRow{
		UserID:      u.ID,
		WorkspaceID: activeWS,
		Role:        string(auth.RoleOwner),
		Name:        u.Name,
		Email:       u.Email,
		AvatarURL:   u.AvatarURL,
		GitHubID:    gu.ID,
		GitHubLogin: gu.Login,
	}, nil
}

// githubAllowed checks GALAXIA_GITHUB_ALLOWED. An empty list allows only the first user.
func (s *Server) githubAllowed(ctx context.Context, login, token string, first bool) bool {
	list := strings.TrimSpace(s.cfg.GitHubAllowed)
	if list == "" {
		return first
	}
	for _, entry := range strings.Split(list, ",") {
		entry = strings.TrimSpace(entry)
		switch {
		case entry == "":
		case strings.HasPrefix(strings.ToLower(entry), "org:"):
			if s.github.OrgMember(ctx, token, strings.TrimSpace(entry[4:])) {
				return true
			}
		case strings.EqualFold(entry, login):
			return true
		}
	}
	return false
}

// POST /api/auth/logout: end the caller's session and clear the cookie. The session is the
// cookie (web) or a `Authorization: Bearer galaxia_ss_…` token (desktop app, `galaxia logout`); both
// are revoked (TON-118: bearer logout used to answer 200 and leave the token alive). The JSON
// says whether a session was actually ended: {"ok":true,"revoked":true}.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// /api/auth/logout is in publicAPIPaths so an expired session can still clear its cookie,
	// so run the browser CSRF check here for cookie-bearing requests. A bearer token is not an
	// ambient credential and needs no CSRF check.
	bearer := auth.BearerToken(r)
	if bearer == "" && (auth.SessionToken(r) != "" || auth.MockSessionToken(r) != "") {
		if !s.checkCSRF(w, r, auth.Principal{Kind: auth.PrincipalUser}) {
			return
		}
	}
	revoked, failed := false, false
	revoke := func(tok string) {
		if tok == "" || s.authSvc == nil {
			return
		}
		if err := s.authSvc.RevokeSessionToken(r.Context(), tok); err != nil {
			failed = true
			return
		}
		revoked = true
	}
	if strings.HasPrefix(bearer, auth.SessionPrefix) {
		revoke(bearer)
	}
	revoke(auth.SessionToken(r))
	if tok := auth.MockSessionToken(r); tok != "" {
		revoke(tok)
		clearMockSessionCookie(w)
	}
	// TON-124: the signed-out session's open sockets (browser tabs, desktop) close now; only
	// sessions that are actually revoked by now are closed, whoever revoked them.
	s.closeRevokedSessionSockets(r.Context(), auth.BearerToken(r), auth.SessionToken(r), auth.MockSessionToken(r))
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	// Attachments and images are kept in the browser for a year (TON-93, private immutable);
	// signing out drops this origin's HTTP cache so they never outlive the session on a shared
	// computer.
	w.Header().Set("Clear-Site-Data", `"cache"`)
	w.Header().Set("Cache-Control", cacheNoStore)
	if failed {
		// The client must not tell the user the session is gone when it is not.
		writeError(w, http.StatusServiceUnavailable, "logout_failed", "could not end the session; try again")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "revoked": revoked})
}

// AuthMe is GET /api/auth/me: the caller with their profile, workspaces, CSRF token & invitations.
type AuthMe struct {
	WhoAmI
	Name                    string               `json:"name,omitempty"`
	Email                   string               `json:"email,omitempty"`
	AvatarURL               string               `json:"avatarUrl,omitempty"`
	GitHubLogin             string               `json:"githubLogin,omitempty"`
	GitHubID                int64                `json:"githubId,omitempty"`
	SignedIn                bool                 `json:"signedIn"` // an authenticated user session (not local owner fallback)
	OnboardedAt             string               `json:"onboardedAt,omitempty"`
	CSRFToken               string               `json:"csrfToken,omitempty"`
	ActiveWorkspaceID       string               `json:"activeWorkspaceId,omitempty"`
	Workspaces              []protocol.Workspace `json:"workspaces,omitempty"`
	PendingInvitationsCount int                  `json:"pendingInvitationsCount"`
	Identities              []string             `json:"identities,omitempty"`
	// IsMock: the caller is a developer mock sign-in user (GALAXIA_DEV_AUTH servers only).
	IsMock bool `json:"isMock,omitempty"`
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	out := AuthMe{
		WhoAmI:            WhoAmI{Kind: p.Kind, WorkspaceID: p.WorkspaceID, UserID: p.UserID, Role: p.Role, APIKeyID: p.APIKeyID, Scopes: p.Scopes},
		SignedIn:          p.Kind == auth.PrincipalUser && p.APIKeyID == "",
		ActiveWorkspaceID: p.WorkspaceID,
		IsMock:            p.IsMock,
	}
	if p.SessionSID != "" && s.authSvc != nil {
		out.CSRFToken = s.authSvc.CSRFTokenForSession(p.SessionSID)
	}
	if p.UserID != "" && s.db != nil {
		ctx := r.Context()
		if u, err := s.db.GetUser(ctx, p.UserID); err == nil {
			out.Name, out.Email, out.AvatarURL, out.OnboardedAt = u.Name, u.Email, u.AvatarURL, u.OnboardedAt
			if invs, err := s.db.ListPendingInvitationsForEmail(ctx, u.Email); err == nil {
				out.PendingInvitationsCount = len(invs)
			}
		}
		if gu, err := s.db.GetGitHubUser(ctx, p.UserID); err == nil {
			out.GitHubLogin, out.GitHubID = gu.GitHubLogin, gu.GitHubID
		}
		if wsList, err := s.db.ListUserWorkspaces(ctx, p.UserID); err == nil {
			out.Workspaces = wsList
		}
		if idents, err := s.db.ListUserIdentities(ctx, p.UserID); err == nil {
			for _, id := range idents {
				out.Identities = append(out.Identities, id.Provider)
			}
		}
		// Password sign-in (TON-189): only reported while the server offers it.
		if s.passwordSvc != nil {
			if _, err := s.db.GetPasswordAccount(ctx, p.UserID); err == nil {
				out.Identities = append(out.Identities, "password")
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- users (admin) ---

// AdminUser is a workspace user for /api/admin/users.
type AdminUser struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	Role        string `json:"role"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
	GitHubLogin string `json:"githubLogin,omitempty"`
	GitHubID    int64  `json:"githubId,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

func adminUser(u db.GitHubUserRow) AdminUser {
	return AdminUser{ID: u.UserID, Name: u.Name, Email: u.Email, Role: u.Role, AvatarURL: u.AvatarURL,
		GitHubLogin: u.GitHubLogin, GitHubID: u.GitHubID, CreatedAt: u.CreatedAt.Format(time.RFC3339)}
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	if s.db == nil || !s.requireBillingAdmin(w, r) {
		return
	}
	rows, err := s.db.ListWorkspaceUsers(r.Context(), s.requestWorkspaceID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]AdminUser, 0, len(rows))
	for _, u := range rows {
		out = append(out, adminUser(u))
	}
	writeJSON(w, http.StatusOK, out)
}

// PATCH /api/admin/users/{id} {role}: owners and admins change roles; only an owner makes
// or unmakes owners, and the last owner stays an owner.
func (s *Server) handleAdminSetUserRole(w http.ResponseWriter, r *http.Request) {
	if s.db == nil || !s.requireBillingAdmin(w, r) {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body")
		return
	}
	role := auth.Role(strings.TrimSpace(in.Role))
	if role != auth.RoleOwner && role != auth.RoleAdmin && role != auth.RoleMember {
		writeError(w, http.StatusBadRequest, "validation_error", "role must be owner, admin or member")
		return
	}
	ctx := r.Context()
	ws := s.requestWorkspaceID(r)
	id := chi.URLParam(r, "id")
	target, err := s.db.GetGitHubUser(ctx, id)
	if errors.Is(err, db.ErrNotFound) || (err == nil && target.WorkspaceID != ws) {
		writeError(w, http.StatusNotFound, "not_found", "user not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	caller := auth.FromContext(ctx)
	callerOwner := caller.Kind == auth.PrincipalLocalOwner || caller.Kind == auth.PrincipalAnonymous || caller.Role == auth.RoleOwner
	if (role == auth.RoleOwner || target.Role == string(auth.RoleOwner)) && !callerOwner {
		writeError(w, http.StatusForbidden, "forbidden", "only an owner can change owners")
		return
	}
	if target.Role == string(auth.RoleOwner) && role != auth.RoleOwner {
		rows, err := s.db.ListWorkspaceUsers(ctx, ws)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		owners := 0
		for _, u := range rows {
			if u.Role == string(auth.RoleOwner) {
				owners++
			}
		}
		if owners <= 1 {
			writeError(w, http.StatusConflict, "last_owner", "the workspace needs at least one owner")
			return
		}
	}
	u, err := s.db.SetUserRole(ctx, ws, id, string(role))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if target.Role != string(role) && s.authSvc != nil {
		// TON-118: a role change rotates the user's browser sessions on their next request.
		_ = s.authSvc.MarkSessionsForRotation(ctx, id)
	}
	kind, actor := s.requestActor(r)
	if s.github != nil {
		s.github.Audit(ws, kind, actor, "user.role_change", "allowed", map[string]any{"userId": id, "role": string(role), "from": target.Role})
	}
	writeJSON(w, http.StatusOK, adminUser(u))
}
