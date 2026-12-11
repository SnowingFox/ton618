package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/kv"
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

// kvValues is the short-lived value store for flow state (memory when no kv is wired).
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
	if !s.githubReady(w) || !s.requireBillingAdmin(w, r) {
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
	if !s.githubReady(w) || !s.requireBillingAdmin(w, r) {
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
		writeError(w, http.StatusBadRequest, "invalid_state", "This GitHub App registration link expired or was already used; start again with `ton github-app create`.")
		return
	}
	_ = s.kvValues().DeleteValue(ctx, key) // single use
	var st manifestState
	_ = json.Unmarshal(raw, &st)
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
	if !s.githubReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	info, err := s.github.Delete(r.Context())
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
		"message": "Removed from ton618. Delete the app on GitHub too: " + info.SettingsURL + " → Advanced → Delete GitHub App."})
}

// POST /api/github-app/installations/sync (admin): re-list installations with the app JWT.
func (s *Server) handleSyncGitHubInstallations(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || !s.requireBillingAdmin(w, r) {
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
	if !s.githubReady(w) || !s.requireBillingAdmin(w, r) {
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
	Verifier    string `json:"verifier"`
	Return      string `json:"return"`
	RedirectURI string `json:"redirectUri"`
}

// AuthProviders is GET /api/auth/providers (public): what the sign-in page can offer.
type AuthProviders struct {
	GitHub     bool   `json:"github"`
	AppSlug    string `json:"appSlug,omitempty"`
	InstallURL string `json:"installUrl,omitempty"`
	LocalMode  bool   `json:"localMode"`
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	out := AuthProviders{LocalMode: s.cfg.AuthMode != "jwt"}
	if s.github != nil {
		if info, err := s.github.App(r.Context()); err == nil {
			out.GitHub, out.AppSlug, out.InstallURL = true, info.Slug, info.InstallURL
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// safeReturn keeps the post-login redirect on this site.
func safeReturn(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/\\") || strings.ContainsAny(raw, "\r\n") {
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

// GET /api/auth/github/login?return=/path → 302 to GitHub's authorize page.
func (s *Server) handleGitHubLogin(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	ctx := r.Context()
	state, verifier := githubapp.NewState(), githubapp.NewPKCEVerifier()
	// The redirect_uri must match the callback URL registered in the manifest exactly. The Vite
	// dev proxy rewrites Host (changeOrigin), so the app's stored base URL wins.
	redirectURI := s.requestOrigin(r) + githubapp.OAuthCallbackPath
	if info, err := s.github.App(ctx); err == nil && info.BaseURL != "" {
		redirectURI = info.BaseURL + githubapp.OAuthCallbackPath
	}
	authURL, err := s.github.AuthorizeURL(ctx, redirectURI, state, verifier)
	if errors.Is(err, githubapp.ErrNotConfigured) {
		writeError(w, http.StatusConflict, "not_configured", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	raw, _ := json.Marshal(oauthState{Verifier: verifier, Return: safeReturn(r.URL.Query().Get("return")), RedirectURI: redirectURI})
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
func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) || s.authSvc == nil {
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
	raw, ok, err := s.kvValues().GetValue(ctx, kvOAuthPrefix+state)
	if state == "" || code == "" || err != nil || !ok {
		loginFailed(w, r, "invalid_state")
		return
	}
	_ = s.kvValues().DeleteValue(ctx, kvOAuthPrefix+state)
	var st oauthState
	_ = json.Unmarshal(raw, &st)
	tok, err := s.github.ExchangeCode(ctx, code, st.RedirectURI, st.Verifier)
	if err != nil {
		s.github.Audit(s.workspaceID, "anonymous", "", "auth.github_login", "error", map[string]any{"error": err.Error()})
		loginFailed(w, r, "exchange_failed")
		return
	}
	gu, err := s.github.FetchUser(ctx, tok.AccessToken)
	if err != nil {
		loginFailed(w, r, "github_user_failed")
		return
	}
	if gu.Email == "" {
		gu.Email = s.github.PrimaryEmail(ctx, tok.AccessToken)
	}
	user, err := s.admitGitHubUser(ctx, gu, tok.AccessToken)
	if errors.Is(err, errNotInvited) {
		s.github.Audit(s.workspaceID, "github", gu.Login, "auth.github_login", "denied", map[string]any{"login": gu.Login, "reason": "not invited"})
		loginFailed(w, r, "not_invited")
		return
	}
	if err != nil {
		loginFailed(w, r, "link_failed")
		return
	}
	if err := s.github.SaveUserToken(ctx, user.WorkspaceID, user.UserID, gu, tok); err != nil {
		loginFailed(w, r, "token_store_failed")
		return
	}
	cookie, exp, err := s.authSvc.CreateSession(ctx, user.WorkspaceID, user.UserID, r.UserAgent())
	if err != nil {
		loginFailed(w, r, "session_failed")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: cookie, Path: "/", Expires: exp, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(st.RedirectURI, "https://")})
	s.github.Audit(user.WorkspaceID, "user", user.UserID, "auth.github_login", "allowed", map[string]any{"login": gu.Login, "role": user.Role})
	// Installations are polled (no webhooks locally): refresh what this user can see.
	go func(ws, uid string) {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.github.UserInstallations(c, ws, uid)
	}(user.WorkspaceID, user.UserID)
	http.Redirect(w, r, st.Return, http.StatusFound)
}

var errNotInvited = errors.New("not invited")

// admitGitHubUser applies the access policy and links or creates the ton618 user:
//   - an already linked GitHub account signs in as its user;
//   - TON618_GITHUB_ALLOWED (logins and org:<name>) admits others as members;
//   - with no allowlist, only the first GitHub user is admitted: they become the workspace
//     owner, linked to the local owner (local-owner).
func (s *Server) admitGitHubUser(ctx context.Context, gu githubapp.GitHubUser, token string) (db.GitHubUserRow, error) {
	ws := s.workspaceID
	if u, err := s.db.GetUserByGitHubID(ctx, gu.ID); err == nil {
		return s.db.LinkUserGitHub(ctx, u.UserID, gu.ID, gu.Login, gu.Name, "", gu.AvatarURL)
	} else if !errors.Is(err, db.ErrNotFound) {
		return db.GitHubUserRow{}, err
	}
	n, err := s.db.CountGitHubUsers(ctx, ws)
	if err != nil {
		return db.GitHubUserRow{}, err
	}
	if n == 0 && s.githubAllowed(ctx, gu.Login, token, true) {
		// The first sign-in claims the local owner.
		return s.db.LinkUserGitHub(ctx, s.userID, gu.ID, gu.Login, gu.Name, gu.Email, gu.AvatarURL)
	}
	if !s.githubAllowed(ctx, gu.Login, token, false) {
		return db.GitHubUserRow{}, errNotInvited
	}
	return s.db.CreateGitHubUser(ctx, ws, string(auth.RoleMember), gu.ID, gu.Login, gu.Name, gu.Email, gu.AvatarURL)
}

// githubAllowed checks TON618_GITHUB_ALLOWED. An empty list allows only the first user.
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

// POST /api/auth/logout: end the session (cookie) and clear it.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// /api/auth/logout is in publicAPIPaths so an expired session can still clear its cookie,
	// so run the browser CSRF check here for cookie-bearing requests.
	if auth.BearerToken(r) == "" && auth.SessionToken(r) != "" {
		if !s.checkCSRF(w, r, auth.Principal{Kind: auth.PrincipalUser}) {
			return
		}
	}
	if tok := auth.SessionToken(r); tok != "" && s.authSvc != nil {
		_ = s.authSvc.RevokeSessionToken(r.Context(), tok)
	}
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// AuthMe is GET /api/auth/me: the caller with their GitHub link.
type AuthMe struct {
	WhoAmI
	Name        string `json:"name,omitempty"`
	Email       string `json:"email,omitempty"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
	GitHubLogin string `json:"githubLogin,omitempty"`
	GitHubID    int64  `json:"githubId,omitempty"`
	SignedIn    bool   `json:"signedIn"` // a GitHub session (not the local owner fallback)
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	out := AuthMe{WhoAmI: WhoAmI{Kind: p.Kind, WorkspaceID: p.WorkspaceID, UserID: p.UserID, Role: p.Role, APIKeyID: p.APIKeyID, Scopes: p.Scopes},
		SignedIn: p.Kind == auth.PrincipalUser && p.APIKeyID == "" && auth.SessionToken(r) != ""}
	if p.UserID != "" && s.db != nil {
		if u, err := s.db.GetGitHubUser(r.Context(), p.UserID); err == nil {
			out.Name, out.Email, out.AvatarURL, out.GitHubLogin, out.GitHubID = u.Name, u.Email, u.AvatarURL, u.GitHubLogin, u.GitHubID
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
	kind, actor := s.requestActor(r)
	if s.github != nil {
		s.github.Audit(ws, kind, actor, "user.role_change", "allowed", map[string]any{"userId": id, "role": string(role), "from": target.Role})
	}
	writeJSON(w, http.StatusOK, adminUser(u))
}
