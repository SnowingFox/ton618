package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Settings → Integrations. GitHub works like Capy/Multica: the deployment owns one GitHub App
// (TON618_GITHUB_APP_*, or a manifest-registered app on self-hosted servers); each user
// connects their GitHub account (user OAuth with PKCE) and installs the app on the accounts and
// repositories they choose. An installation is linked to a workspace only through the user's
// own token (GET /user/installations) — never from an installation id in a URL.

const (
	kvIntegrationPrefix = "github_integration:state:"
	// IntegrationCallbackPath is the app's setup URL (and an accepted OAuth callback URL).
	IntegrationCallbackPath = "/api/integrations/github/callback"
	integrationHandoffPath  = "/api/integrations/github/handoff"
	integrationReturnPath   = "/settings/integrations/github"
	webhookGitHubPath       = "/api/webhooks/github"
)

// Integration statuses (GET /api/integrations).
const (
	integrationConnected      = "connected"
	integrationNotConnected   = "not_connected"
	integrationNeedsReconnect = "needs_reconnect"
	integrationUnavailable    = "unavailable"
)

// mountIntegrationRoutes registers /api/integrations/* and /api/webhooks/github.
func (s *Server) mountIntegrationRoutes(api chi.Router) {
	api.Get("/integrations", s.handleListIntegrations)
	api.Get("/integrations/github", s.handleGetGitHubIntegration)
	api.Post("/integrations/github/connect", s.handleConnectGitHubIntegration)
	api.Get("/integrations/github/handoff", s.handleGitHubIntegrationHandoff)
	api.Get("/integrations/github/callback", s.handleGitHubIntegrationCallback)
	api.Get("/integrations/github/repos", s.handleListGitHubIntegrationRepos)
	api.Post("/integrations/github/sync", s.handleSyncGitHubIntegration)
	api.Delete("/integrations/github/installations/{id}", s.handleUnlinkGitHubInstallation)
	api.Delete("/integrations/github/account", s.handleDisconnectGitHubAccount)
	api.Post("/webhooks/github", s.handleGitHubWebhook)
}

// IntegrationSummary is one row of GET /api/integrations.
type IntegrationSummary struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
}

// GET /api/integrations → the Integrations list with a status per integration.
func (s *Server) handleListIntegrations(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireHumanActor(w, r); !ok {
		return
	}
	ctx := r.Context()
	ws, uid := s.callerWorkspaceID(r), s.callerUserID(r)
	out := []IntegrationSummary{s.githubIntegrationSummary(ctx, ws, uid), s.gitHostsIntegrationSummary(ctx, uid)}

	lark := IntegrationSummary{ID: "lark", Status: integrationNotConnected}
	if s.db != nil {
		if list, err := s.db.ListConnectors(ctx, ws); err == nil {
			n, failing := 0, 0
			for _, c := range list {
				if c.Kind != protocol.ConnectorKindLark || !c.Enabled || !s.canAccessConnector(ctx, auth.FromContext(ctx), c) {
					continue
				}
				n++
				if c.Status == protocol.ConnectorStatusError {
					failing++
				}
			}
			switch {
			case n > 0 && failing == n:
				lark.Status, lark.Summary = integrationNeedsReconnect, plural(failing, "connector")+" failing"
			case n > 0:
				lark.Status, lark.Summary = integrationConnected, plural(n, "bot connection")
			}
		}
	}
	out = append(out, lark)

	mcp := IntegrationSummary{ID: "mcp", Status: integrationNotConnected}
	if s.db != nil {
		if list, err := s.db.ListMCPServersForUser(ctx, ws, uid, ""); err == nil && len(list) > 0 {
			mcp.Status, mcp.Summary = integrationConnected, plural(len(list), "server")
		}
	}
	out = append(out, mcp)
	writeJSON(w, http.StatusOK, out)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func (s *Server) githubIntegrationSummary(ctx context.Context, ws, uid string) IntegrationSummary {
	out := IntegrationSummary{ID: "github", Status: integrationUnavailable, Summary: "Not configured on this server"}
	if s.github == nil || s.db == nil || !s.github.Configured(ctx) {
		return out
	}
	out.Status, out.Summary = integrationNotConnected, ""
	conn, _ := s.github.UserConnectionStatus(ctx, ws, uid)
	rows, _ := s.db.ListGitHubInstallations(ctx, ws)
	live := 0
	for _, r := range rows {
		if r.SuspendedAt == nil {
			live++
		}
	}
	parts := []string{}
	if conn != nil {
		parts = append(parts, "@"+conn.Login)
	}
	if len(rows) > 0 {
		parts = append(parts, plural(len(rows), "account"))
	}
	out.Summary = strings.Join(parts, " · ")
	switch {
	case conn != nil && conn.Stale:
		out.Status = integrationNeedsReconnect
	case len(rows) > 0 && live == 0:
		out.Status = integrationNeedsReconnect
	case live > 0 || conn != nil:
		out.Status = integrationConnected
	}
	return out
}

// GitHubIntegrationAccount is the caller's connected GitHub account.
type GitHubIntegrationAccount struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	Connected bool   `json:"connected"`
}

// GitHubIntegrationInstallation is an installation linked to the caller's workspace.
type GitHubIntegrationInstallation struct {
	ID                  int64      `json:"id"`
	Account             string     `json:"account"`
	AccountType         string     `json:"accountType"`
	AvatarURL           string     `json:"avatarUrl,omitempty"`
	RepositorySelection string     `json:"repositorySelection"`
	RepositoryCount     int        `json:"repositoryCount"`
	Suspended           bool       `json:"suspended"`
	SuspendedAt         *time.Time `json:"suspendedAt,omitempty"`
	ManageURL           string     `json:"manageUrl"`
	Linked              bool       `json:"linked"`
	UpdatedAt           time.Time  `json:"updatedAt"`
}

// GitHubIntegration is GET /api/integrations/github.
type GitHubIntegration struct {
	AppConfigured bool                            `json:"appConfigured"`
	AppSource     string                          `json:"appSource,omitempty"` // env | manifest
	AppSlug       string                          `json:"appSlug,omitempty"`
	AppName       string                          `json:"appName,omitempty"`
	InstallURL    string                          `json:"installUrl,omitempty"`
	Account       *GitHubIntegrationAccount       `json:"account"`
	Installations []GitHubIntegrationInstallation `json:"installations"`
	NeedsUserAuth bool                            `json:"needsUserAuth"`
	// CanManage: the caller may unlink installations and (self-host) register the app.
	CanManage bool `json:"canManage"`
	// ConfigProblem explains a partly set TON618_GITHUB_APP_* (owners/admins only; no secrets).
	ConfigProblem string `json:"configProblem,omitempty"`
}

func (s *Server) canManageIntegrations(p auth.Principal) bool {
	return p.IsAdmin() || (p.Kind == auth.PrincipalAnonymous && s.cfg.AuthMode != "jwt")
}

// GET /api/integrations/github → app, the caller's account, the workspace's installations.
func (s *Server) handleGetGitHubIntegration(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	ws, uid := s.callerWorkspaceID(r), s.callerUserID(r)
	out := GitHubIntegration{Installations: []GitHubIntegrationInstallation{}, CanManage: s.canManageIntegrations(p)}
	if out.CanManage {
		out.ConfigProblem = s.cfg.GitHubApp.Problem
	}
	if s.github == nil || s.db == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	info, err := s.github.App(ctx)
	if errors.Is(err, githubapp.ErrNotConfigured) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		if out.CanManage {
			out.ConfigProblem = err.Error()
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.AppConfigured, out.AppSource, out.AppSlug, out.AppName, out.InstallURL = true, info.Source, info.Slug, info.Name, info.InstallURL
	conn, err := s.github.UserConnectionStatus(ctx, ws, uid)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not read the GitHub connection")
		return
	}
	if conn != nil {
		out.Account = &GitHubIntegrationAccount{Login: conn.Login, AvatarURL: githubAvatarURL(conn.GitHubID), Connected: !conn.Stale}
	}
	out.NeedsUserAuth = conn == nil || conn.Stale
	rows, err := s.db.ListGitHubInstallations(ctx, ws)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list GitHub installations")
		return
	}
	for _, row := range rows {
		out.Installations = append(out.Installations, s.integrationInstallation(row))
	}
	writeJSON(w, http.StatusOK, out)
}

func githubAvatarURL(id int64) string {
	if id <= 0 {
		return ""
	}
	return fmt.Sprintf("https://avatars.githubusercontent.com/u/%d?v=4", id)
}

func (s *Server) integrationInstallation(row db.GitHubInstallationRow) GitHubIntegrationInstallation {
	count := len(row.Repositories)
	if row.RepositorySelection != "selected" {
		count = 0
	}
	return GitHubIntegrationInstallation{
		ID: row.InstallationID, Account: row.AccountLogin, AccountType: row.AccountType, AvatarURL: githubAvatarURL(row.AccountID),
		RepositorySelection: row.RepositorySelection, RepositoryCount: count, Suspended: row.SuspendedAt != nil,
		SuspendedAt: row.SuspendedAt, ManageURL: s.github.InstallationManageURL(row.AccountLogin, row.AccountType, row.InstallationID),
		Linked: true, UpdatedAt: row.UpdatedAt,
	}
}

// integrationState is what a connect/install round trip remembers (KV, single use).
type integrationState struct {
	WorkspaceID  string `json:"workspaceId"`
	UserID       string `json:"userId"`
	Verifier     string `json:"verifier,omitempty"`
	RedirectURI  string `json:"redirectUri,omitempty"`
	ReturnTo     string `json:"returnTo"`
	ReturnOrigin string `json:"returnOrigin,omitempty"`
	Desktop      bool   `json:"desktop,omitempty"`
	Intent       string `json:"intent"` // connect (OAuth) | install
	// Next is "install" when the user asked to install but had to authorize first: the
	// callback continues to the app's install page.
	Next string `json:"next,omitempty"`
	// BindHash is the hash of the browser-binding cookie set when the browser opened the
	// round trip (handoff); the callback requires that cookie (TON-117).
	BindHash string `json:"bindHash,omitempty"`
}

// requireIntegrationUser: a signed-in human (session or local owner, not an API key) with a
// workspace and a user.
func (s *Server) requireIntegrationUser(w http.ResponseWriter, r *http.Request) (auth.Principal, string, string, bool) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return p, "", "", false
	}
	if p.APIKeyID != "" {
		writeError(w, http.StatusForbidden, "forbidden", "connect GitHub from a signed-in session, not an API key")
		return p, "", "", false
	}
	ws, uid := s.callerWorkspaceID(r), s.callerUserID(r)
	if ws == "" || uid == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in first")
		return p, "", "", false
	}
	return p, ws, uid, true
}

// browserOrigin is the http(s) app origin the request came from ("" when none or not ours).
func (s *Server) browserOrigin(r *http.Request) string {
	origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
	if origin == "" {
		if ref, err := url.Parse(r.Header.Get("Referer")); err == nil && ref.Scheme != "" && ref.Host != "" {
			origin = ref.Scheme + "://" + ref.Host
		}
	}
	if origin == "" || !config.AllowedAppOrigin(origin, s.cfg.PublicURL, s.cfg.AllowedOrigins) {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// POST /api/integrations/github/connect {returnTo?, intent?} → {url, intent}: the GitHub page
// to open. Without a usable user token that's the OAuth authorize page (PKCE); with one it's
// the app's install page. intent "connect" forces OAuth (Reconnect).
func (s *Server) handleConnectGitHubIntegration(w http.ResponseWriter, r *http.Request) {
	p, ws, uid, ok := s.requireIntegrationUser(w, r)
	if !ok || !s.githubReady(w) {
		return
	}
	var in struct {
		ReturnTo string `json:"returnTo"`
		Intent   string `json:"intent"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body")
			return
		}
	}
	ctx := r.Context()
	info, err := s.github.App(ctx)
	if errors.Is(err, githubapp.ErrNotConfigured) {
		writeError(w, http.StatusConflict, "not_configured", "GitHub App isn't configured on this server")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "the GitHub App can't be loaded")
		return
	}
	returnTo := integrationReturnPath
	if strings.TrimSpace(in.ReturnTo) != "" {
		returnTo = safeReturn(in.ReturnTo)
	}
	origin := s.browserOrigin(r)
	st := integrationState{WorkspaceID: ws, UserID: uid, ReturnTo: returnTo, ReturnOrigin: origin,
		Desktop: p.ClientKind == "desktop" || isDesktopOrigin(r.Header.Get("Origin"))}
	state := githubapp.NewState()
	conn, _ := s.github.UserConnectionStatus(ctx, ws, uid)
	// The browser-facing ton618 origin GitHub returns to: the handoff and the callback share
	// it, so the binding cookie set by one reaches the other.
	base := info.BaseURL
	if base == "" {
		base = origin
	}
	if base == "" {
		base = s.requestOrigin(r)
	}
	base = strings.TrimRight(base, "/")
	if in.Intent != "connect" && conn != nil && !conn.Stale {
		st.Intent = "install"
	} else {
		st.Intent = "connect"
		if in.Intent == "install" {
			st.Next = "install"
		}
		st.RedirectURI = base + githubapp.OAuthCallbackPath
		st.Verifier = githubapp.NewPKCEVerifier()
	}
	raw, _ := json.Marshal(st)
	if err := s.kvValues().SetValue(ctx, kvIntegrationPrefix+state, raw, oauthStateTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not start the GitHub connection")
		return
	}
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "integrations.github_connect", "allowed", map[string]any{"intent": st.Intent})
	// Not GitHub's page itself: the handoff first checks that the browser opening it is signed
	// in as this user and binds the round trip to that browser (TON-117), then continues to
	// GitHub. A link that reaches anyone else's browser connects nothing.
	target := base + integrationHandoffPath + "?state=" + url.QueryEscape(state)
	writeJSON(w, http.StatusOK, map[string]string{"url": target, "intent": st.Intent})
}

// integrationGitHubURL is the GitHub page a connect/install round trip continues to.
func (s *Server) integrationGitHubURL(ctx context.Context, state string, st integrationState) (string, error) {
	info, err := s.github.App(ctx)
	if err != nil {
		return "", err
	}
	if st.Intent == "install" {
		return info.InstallURL + "?state=" + url.QueryEscape(state), nil
	}
	return s.github.AuthorizeURL(ctx, st.RedirectURI, state, st.Verifier)
}

// GET /api/integrations/github/handoff?state= (public): the browser leg of a connect/install
// round trip started by POST /api/integrations/github/connect. The browser must be signed in
// to ton618 as the user who started it (otherwise: sign in first, or refuse when it's someone
// else). It then gets the short-lived binding cookie the callback requires, and goes on to
// GitHub. This is how a desktop-started connection reaches the system browser too.
func (s *Server) handleGitHubIntegrationHandoff(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	ctx := r.Context()
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	key := kvIntegrationPrefix + state
	raw, ok, err := s.kvValues().GetValue(ctx, key)
	var st integrationState
	if state == "" || err != nil || !ok || json.Unmarshal(raw, &st) != nil || st.WorkspaceID == "" || st.UserID == "" {
		writeCalmPage(w, http.StatusBadRequest, "This GitHub link expired",
			"Links to connect GitHub work once, for a few minutes. Start again from Settings → Integrations → GitHub in TON 618.")
		return
	}
	uid := s.browserUserID(r)
	if uid == "" {
		if s.cfg.AuthMode == "jwt" {
			// Sign in here first (the desktop app's system browser often has no session), then
			// come back to this link.
			http.Redirect(w, r, "/signin?return="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		writeCalmPage(w, http.StatusUnauthorized, "Sign in to TON 618 in this browser",
			"Connecting GitHub needs this browser to be signed in to TON 618 as you. Open TON 618 here, then start again from Settings → Integrations → GitHub.")
		return
	}
	if uid != st.UserID {
		s.github.Audit(st.WorkspaceID, "user", st.UserID, "integrations.github_handoff", "denied", map[string]any{"reason": "different user", "browserUser": uid})
		writeCalmPage(w, http.StatusForbidden, "This GitHub link belongs to someone else",
			"It was started by a different TON 618 account than the one signed in here, so nothing was connected. To connect your own GitHub account, start from Settings → Integrations → GitHub while signed in as yourself.")
		return
	}
	target, err := s.integrationGitHubURL(ctx, state, st)
	if err != nil {
		writeCalmPage(w, http.StatusServiceUnavailable, "GitHub isn't available right now",
			"The GitHub App couldn't be loaded. Try again in a moment.")
		return
	}
	st.BindHash = s.bindOAuthBrowser(w, r, state, oauthStateTTL)
	raw, _ = json.Marshal(st)
	if err := s.kvValues().SetValue(ctx, key, raw, oauthStateTTL); err != nil {
		writeCalmPage(w, http.StatusServiceUnavailable, "GitHub couldn't be opened", "Try again in a moment.")
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func isDesktopOrigin(origin string) bool {
	o := strings.ToLower(strings.TrimSpace(origin))
	return strings.HasPrefix(o, "app://") || strings.HasPrefix(o, "file://")
}

// isIntegrationState reports whether state belongs to a connect/install round trip (the
// sign-in callback hands those over).
func (s *Server) isIntegrationState(ctx context.Context, state string) bool {
	if state == "" {
		return false
	}
	_, ok, err := s.kvValues().GetValue(ctx, kvIntegrationPrefix+state)
	return err == nil && ok
}

// GET /api/integrations/github/callback: GitHub's return from the OAuth authorize page
// (code, state) and from the install page (installation_id, setup_action, state, and code when
// the app requests user authorization during installation). Public, but the single-use state
// only counts in the browser that opened the round trip (its binding cookie) and while that
// browser is signed in as the user who started it (TON-117). Anything else stores nothing.
func (s *Server) handleGitHubIntegrationCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := strings.TrimSpace(q.Get("state"))
	if state == "" {
		// Installed or updated from GitHub directly (no round trip of ours): the page re-lists
		// installations with the signed-in user's own token.
		v := url.Values{}
		if q.Get("installation_id") != "" || q.Get("setup_action") != "" {
			v.Set("installed", "1")
		} else {
			v.Set("error", "invalid_state")
		}
		http.Redirect(w, r, integrationReturnPath+"?"+v.Encode(), http.StatusFound)
		return
	}
	if !s.githubReady(w) {
		return
	}
	ctx := r.Context()
	raw, ok, err := s.takeFlowValue(ctx, kvIntegrationPrefix+state) // single use
	if err != nil || !ok {
		http.Redirect(w, r, integrationReturnPath+"?error=invalid_state", http.StatusFound)
		return
	}
	var st integrationState
	if err := json.Unmarshal(raw, &st); err != nil || st.WorkspaceID == "" || st.UserID == "" {
		http.Redirect(w, r, integrationReturnPath+"?error=invalid_state", http.StatusFound)
		return
	}
	fail := func(code string) {
		s.github.Audit(st.WorkspaceID, "user", st.UserID, "integrations.github_callback", "error", map[string]any{"error": code})
		s.finishIntegration(w, r, st, url.Values{"error": {sanitizeErrorCode(code)}})
	}
	// Before anything is exchanged or stored: this must be the browser that opened the round
	// trip, signed in as the user who started it. A link forwarded to someone else (who may
	// have authorized the app before, so GitHub skips its consent page) ends here.
	if !s.oauthBrowserMatches(w, r, state, st.BindHash) {
		fail("browser_mismatch")
		return
	}
	if uid := s.browserUserID(r); uid != st.UserID {
		s.github.Audit(st.WorkspaceID, "user", st.UserID, "integrations.github_callback", "denied", map[string]any{"reason": "different user", "browserUser": uid})
		s.finishIntegration(w, r, st, url.Values{"error": {"session_mismatch"}})
		return
	}
	if e := q.Get("error"); e != "" {
		fail("github_" + e)
		return
	}
	if s.cfg.AuthMode == "jwt" {
		if _, err := s.db.GetWorkspaceMemberRole(ctx, st.WorkspaceID, st.UserID); err != nil {
			fail("not_a_member")
			return
		}
	}
	if code := q.Get("code"); code != "" {
		redirectURI := st.RedirectURI
		if redirectURI == "" { // install with "request user authorization": GitHub used the first callback URL
			if info, err := s.github.App(ctx); err == nil && info.BaseURL != "" {
				redirectURI = info.BaseURL + githubapp.OAuthCallbackPath
			}
		}
		tok, err := s.github.ExchangeCode(ctx, code, redirectURI, st.Verifier)
		if err != nil {
			fail("exchange_failed")
			return
		}
		gu, err := s.github.FetchUser(ctx, tok.AccessToken)
		if err != nil {
			fail("github_user_failed")
			return
		}
		if err := s.github.SaveUserToken(ctx, st.WorkspaceID, st.UserID, gu, tok); err != nil {
			fail("token_store_failed")
			return
		}
	} else if q.Get("setup_action") == "request" {
		// An organization member asked an owner to approve the installation: nothing to link yet.
		s.finishIntegration(w, r, st, url.Values{"requested": {"1"}})
		return
	}
	// Link what this user can see on GitHub (their token), nothing else: a raw installation_id
	// in the query is never trusted on its own.
	list, err := s.github.UserInstallations(ctx, st.WorkspaceID, st.UserID)
	switch {
	case errors.Is(err, githubapp.ErrNoUserToken), errors.Is(err, githubapp.ErrReauthorize):
		fail("github_signin_required")
		return
	case err != nil:
		fail("installations_failed")
		return
	}
	result := url.Values{"connected": {"1"}}
	if raw := q.Get("installation_id"); raw != "" {
		id, _ := strconv.ParseInt(raw, 10, 64)
		visible := false
		for _, in := range list {
			if in.ID == id {
				visible = true
			}
		}
		if !visible {
			result = url.Values{"error": {"installation_not_visible"}}
		} else {
			result.Set("installed", "1")
		}
	}
	s.github.Audit(st.WorkspaceID, "user", st.UserID, "integrations.github_callback", "allowed",
		map[string]any{"intent": st.Intent, "installations": len(list)})
	if st.Next == "install" && result.Get("error") == "" {
		// Authorized on the way to installing: continue to the install page with a fresh state.
		if info, err := s.github.App(ctx); err == nil {
			next := st
			next.Intent, next.Next, next.Verifier, next.RedirectURI = "install", "", "", ""
			nextState := githubapp.NewState()
			// Same (verified) browser: bind the install leg to it as well.
			next.BindHash = s.bindOAuthBrowser(w, r, nextState, oauthStateTTL)
			raw, _ := json.Marshal(next)
			if err := s.kvValues().SetValue(ctx, kvIntegrationPrefix+nextState, raw, oauthStateTTL); err == nil {
				http.Redirect(w, r, info.InstallURL+"?state="+url.QueryEscape(nextState), http.StatusFound)
				return
			}
		}
	}
	s.finishIntegration(w, r, st, result)
}

// finishIntegration sends the browser back to where the flow started (an allowed app origin),
// or shows a short page when it started in the desktop app (the system browser can't return
// to app://).
func (s *Server) finishIntegration(w http.ResponseWriter, r *http.Request, st integrationState, params url.Values) {
	target := withQuery(safeReturn(st.ReturnTo), params)
	if st.Desktop {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		msg := "GitHub is connected. You can close this tab and return to TON 618."
		if params.Get("error") != "" {
			msg = "GitHub couldn't be connected (" + params.Get("error") + "). Close this tab and try again in TON 618."
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>TON 618</title><body style="font:14px system-ui;margin:4rem auto;max-width:32rem;color:#222">%s</body>`, html.EscapeString(msg))
		return
	}
	if st.ReturnOrigin != "" && config.AllowedAppOrigin(st.ReturnOrigin, s.cfg.PublicURL, s.cfg.AllowedOrigins) {
		target = st.ReturnOrigin + target
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// withQuery adds params to a site-relative path that may carry a query already.
func withQuery(path string, params url.Values) string {
	u, err := url.Parse(path)
	if err != nil {
		return integrationReturnPath + "?" + params.Encode()
	}
	q := u.Query()
	for k, vs := range params {
		q.Del(k)
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// IntegrationRepo is a repository the caller's workspace reaches through the GitHub App.
type IntegrationRepo struct {
	protocol.GitHubRepo
	InstallationID int64 `json:"installationId"`
}

// GET /api/integrations/github/repos?q=&installationId=&limit= → repositories of the
// workspace's installations (installation tokens). An installation not linked to the caller's
// workspace is 404.
func (s *Server) handleListGitHubIntegrationRepos(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireHumanActor(w, r); !ok || !s.githubReady(w) {
		return
	}
	ctx := r.Context()
	if !s.github.Configured(ctx) {
		writeError(w, http.StatusConflict, "not_configured", "GitHub App isn't configured on this server")
		return
	}
	var installationID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("installationId")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "validation_error", "installationId must be a number")
			return
		}
		installationID = id
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = min(n, 1000)
		}
	}
	repos, err := s.github.WorkspaceRepos(ctx, s.callerWorkspaceID(r), installationID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "installation not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
		return
	}
	writeJSON(w, http.StatusOK, filterIntegrationRepos(repos, r.URL.Query().Get("q"), limit))
}

func filterIntegrationRepos(repos []githubapp.Repo, query string, limit int) []IntegrationRepo {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]IntegrationRepo, 0, min(len(repos), limit))
	for _, repo := range repos {
		if q != "" && !strings.Contains(strings.ToLower(repo.FullName), q) && !strings.Contains(strings.ToLower(repo.Description), q) {
			continue
		}
		out = append(out, IntegrationRepo{GitHubRepo: protocolRepo(repo), InstallationID: repo.InstallationID})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func protocolRepo(repo githubapp.Repo) protocol.GitHubRepo {
	updated := repo.PushedAt
	if updated == "" {
		updated = repo.UpdatedAt
	}
	return protocol.GitHubRepo{
		NameWithOwner: repo.FullName, FullName: repo.FullName, Name: repo.Name, Owner: repo.Owner,
		Description: repo.Description, DefaultBranch: repo.DefaultBranch, IsPrivate: repo.Private, Private: repo.Private,
		URL: repo.HTMLURL, CloneURL: repo.CloneURL, HTMLURL: repo.HTMLURL, SSHURL: repo.SSHURL, UpdatedAt: updated,
	}
}

// githubErrorMessage is GitHub's own message (never a credential) or a generic one.
func githubErrorMessage(err error) string {
	var ae *githubapp.APIError
	if errors.As(err, &ae) {
		return ae.Error()
	}
	return "GitHub request failed"
}

// POST /api/integrations/github/sync: refresh the workspace's installations from GitHub, and
// link the ones the caller's own token can see.
func (s *Server) handleSyncGitHubIntegration(w http.ResponseWriter, r *http.Request) {
	_, ws, uid, ok := s.requireIntegrationUser(w, r)
	if !ok || !s.githubReady(w) {
		return
	}
	ctx := r.Context()
	if !s.github.Configured(ctx) {
		writeError(w, http.StatusConflict, "not_configured", "GitHub App isn't configured on this server")
		return
	}
	needsUserAuth := false
	if _, err := s.github.UserInstallations(ctx, ws, uid); err != nil {
		switch {
		case errors.Is(err, githubapp.ErrNoUserToken), errors.Is(err, githubapp.ErrReauthorize):
			needsUserAuth = true
		default:
			writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
			return
		}
	}
	if _, err := s.github.RefreshLinkedInstallations(ctx, ws); err != nil {
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
		return
	}
	rows, err := s.db.ListGitHubInstallations(ctx, ws)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list GitHub installations")
		return
	}
	list := make([]GitHubIntegrationInstallation, 0, len(rows))
	for _, row := range rows {
		list = append(list, s.integrationInstallation(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"installations": list, "needsUserAuth": needsUserAuth})
}

// DELETE /api/integrations/github/installations/{id} (owner/admin): unlink an installation
// from this workspace. It stays installed on GitHub.
func (s *Server) handleUnlinkGitHubInstallation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || !s.githubReady(w) {
		return
	}
	if !s.canManageIntegrations(p) {
		writeError(w, http.StatusForbidden, "forbidden", "Only workspace owners and admins can unlink GitHub installations")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "installation id must be a number")
		return
	}
	ws := s.callerWorkspaceID(r)
	if err := s.github.UnlinkInstallation(r.Context(), ws, id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "installation not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not unlink the installation")
		return
	}
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "integrations.github_unlink", "allowed", map[string]any{"installationId": id})
	writeJSON(w, http.StatusOK, map[string]any{"unlinked": true, "id": id})
}

// DELETE /api/integrations/github/account: forget the caller's GitHub token.
func (s *Server) handleDisconnectGitHubAccount(w http.ResponseWriter, r *http.Request) {
	_, ws, uid, ok := s.requireIntegrationUser(w, r)
	if !ok || !s.githubReady(w) {
		return
	}
	if err := s.github.ForgetUser(r.Context(), ws, uid); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not disconnect GitHub")
		return
	}
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "integrations.github_disconnect", "allowed", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"disconnected": true})
}

// POST /api/webhooks/github (public; X-Hub-Signature-256 with the app's webhook secret):
// installation deleted/suspended/unsuspended and repository selection changes.
func (s *Server) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	if s.github == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "github_unavailable", "GitHub webhooks are not configured")
		return
	}
	ctx := r.Context()
	secret, err := s.github.WebhookSecret(ctx)
	if err != nil || secret == "" {
		writeError(w, http.StatusServiceUnavailable, "github_unavailable", "GitHub webhooks are not configured")
		return
	}
	payload, err := readLimitedBody(r, 5<<20)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "could not read the body")
		return
	}
	if !validGitHubSignature(secret, payload, r.Header.Get("X-Hub-Signature-256")) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "signature mismatch")
		return
	}
	var ev struct {
		Action       string `json:"action"`
		Installation struct {
			ID int64 `json:"id"`
		} `json:"installation"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid JSON")
		return
	}
	event := r.Header.Get("X-GitHub-Event")
	id := ev.Installation.ID
	if id <= 0 {
		writeJSON(w, http.StatusOK, map[string]bool{"received": true})
		return
	}
	switch {
	case event == "installation" && ev.Action == "deleted":
		err = s.github.RemoveInstallationEverywhere(ctx, id)
	case event == "installation" && ev.Action == "suspend":
		err = s.github.SetInstallationSuspended(ctx, id, true)
	case event == "installation" && ev.Action == "unsuspend":
		err = s.github.SetInstallationSuspended(ctx, id, false)
	case event == "installation" && ev.Action == "new_permissions_accepted",
		event == "installation_repositories":
		err = s.github.RefreshInstallationEverywhere(ctx, id)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"received": true})
}

// validGitHubSignature checks X-Hub-Signature-256 (sha256=<hex HMAC of the body>).
func validGitHubSignature(secret string, body []byte, header string) bool {
	sig, ok := strings.CutPrefix(strings.TrimSpace(header), "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// integrationRepos lists the caller workspace's repositories through the GitHub App when it is
// configured and the workspace linked a live installation (ok=false: use the gh CLI instead).
func (s *Server) integrationRepos(r *http.Request) ([]githubapp.Repo, bool, error) {
	if s.github == nil || s.db == nil {
		return nil, false, nil
	}
	ws := s.callerWorkspaceID(r)
	if !s.github.HasLiveInstallations(r.Context(), ws) {
		return nil, false, nil
	}
	repos, err := s.github.WorkspaceRepos(r.Context(), ws, 0)
	return repos, true, err
}

// sortedInstallationAccounts is the workspace's installation accounts, for status messages.
func sortedInstallationAccounts(rows []db.GitHubInstallationRow) []string {
	out := []string{}
	for _, r := range rows {
		if r.SuspendedAt == nil {
			out = append(out, r.AccountLogin)
		}
	}
	sort.Strings(out)
	return out
}
