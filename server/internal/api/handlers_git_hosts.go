package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// mountGitHostRoutes registers the git host compatibility prototype routes:
//   - /api/git-hosts/tokens* (human-only; sealed per-user OAuth/PAT credentials)
//   - /api/git-hosts/detect (human-only; URL host detection & optional GitLab API v4 probe)
//   - /api/git-hosts/pulls* (people and turn tokens; unified PR/MR create, merge & retarget)
func (s *Server) mountGitHostRoutes(api chi.Router) {
	api.Get("/git-hosts/tokens", s.handleListGitHostTokens)
	api.Post("/git-hosts/tokens", s.handleSaveGitHostToken)
	api.Delete("/git-hosts/tokens/{id}", s.handleDeleteGitHostToken)
	api.Patch("/git-hosts/tokens/{id}", s.handleUpdateGitHostToken)
	api.Post("/git-hosts/tokens/{id}/test", s.handleTestGitHostToken)
	api.Post("/git-hosts/detect", s.handleDetectGitHost)

	api.Post("/git-hosts/pulls", s.handleCreateChangeRequest)
	api.Post("/git-hosts/pulls/{number}/merge", s.handleMergeChangeRequest)
	api.Patch("/git-hosts/pulls/{number}", s.handleUpdateChangeRequest)
}

// wireCloneTokenSources gives the coordinator the turn's person's Git access and identity (TON-371).
func (s *Server) wireCloneTokenSources() {
	if s.coordinator == nil {
		return
	}
	s.coordinator.SetGitAccessSource(s.turnGitAccess)
	s.coordinator.SetAboutAddress(func(repoURL string) githost.Integration {
		about, _ := s.gitHostRegistry().AboutAddress(repoURL)
		return about
	})
	s.coordinator.SetPushIdentitySource(s.pushIdentityFor)
	s.coordinator.SetHostNeedsPerson(s.hostNeedsPerson)
	s.coordinator.SetSharedSaves(sharedSaves{s})
	s.coordinator.SetPushLeaveSource(s.pushLeave)
	s.coordinator.SetOnGitTurnEnded(func(ctx context.Context, turnID string) { s.gitHostRegistry().TurnEnded(ctx, turnID) })
}

// SetGitHosts replaces the Server's githost.Registry: a server with more hosts, or a test.
func (s *Server) SetGitHosts(reg *githost.Registry) {
	s.gitHostsMu.Lock()
	s.gitHosts = reg
	s.gitHostsMu.Unlock()
}

// gitHostRegistry is the one place that knows Git hosts apart. It works with the server's GitHub App.
func (s *Server) gitHostRegistry() *githost.Registry { return s.storedGitHosts().WithGitHub(s.github) }

// storedGitHosts returns the cached Registry, lazily constructing and storing one shared
// instance so underlying HTTP transports and connection pools are reused across requests.
func (s *Server) storedGitHosts() *githost.Registry {
	s.gitHostsMu.RLock()
	reg := s.gitHosts
	s.gitHostsMu.RUnlock()
	if reg != nil {
		return reg
	}
	s.gitHostsMu.Lock()
	defer s.gitHostsMu.Unlock()
	if s.gitHosts != nil {
		return s.gitHosts
	}
	var store githost.TokenStore
	if s.db != nil {
		store = s.db
	}
	s.gitHosts = githost.NewRegistry(githost.RegistryOptions{
		Provider: s.cfg.CodeProvider(),
		GitHub:   s.github,
		Hosts:    s.moreGitHosts,
		Store:    store,
		Policy: githost.DialPolicy{
			AllowPrivateHosts: githost.ParseAllowPrivateHosts(s.cfg.GitHostAllowPrivateHosts()),
		},
	})
	return s.gitHosts
}

// requireGitHostSession admits only an interactive human session (cookie/session bearer) or
// the local owner in local mode — never any API key (read-only or full-access), turn token, or
// node token.
func (s *Server) requireGitHostSession(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalLocalOwner {
		return p, true
	}
	if p.Kind == auth.PrincipalUser && p.APIKeyID == "" && p.UserID != "" {
		return p, true
	}
	writeError(w, http.StatusForbidden, "forbidden", "managing git host tokens requires a signed-in human session, not an API key or agent token")
	return auth.Principal{}, false
}

// --- Per-user sealed git host token management (human-only) ---

type gitHostTokenDTO struct {
	ID             string     `json:"id"`
	Host           string     `json:"host"`
	HostKind       string     `json:"hostKind"`
	TokenKind      string     `json:"tokenKind"`
	AccountLogin   string     `json:"accountLogin,omitempty"`
	AccountEmail   string     `json:"accountEmail,omitempty"`
	GitUsername    string     `json:"gitUsername,omitempty"`
	TokenHint      string     `json:"tokenHint,omitempty"`
	Scopes         []string   `json:"scopes"`
	AllowSandbox   bool       `json:"allowSandbox"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
	LastVerifiedAt *time.Time `json:"lastVerifiedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

func toGitHostTokenDTO(r db.GitHostTokenRow) gitHostTokenDTO {
	scopes := r.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return gitHostTokenDTO{
		ID:             r.ID,
		Host:           r.Host,
		HostKind:       r.HostKind,
		TokenKind:      r.TokenKind,
		AccountLogin:   r.AccountLogin,
		AccountEmail:   r.AccountEmail,
		GitUsername:    r.GitUsername,
		TokenHint:      r.TokenHint,
		Scopes:         scopes,
		AllowSandbox:   r.AllowSandbox,
		ExpiresAt:      r.ExpiresAt,
		LastVerifiedAt: r.LastVerifiedAt,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

func (s *Server) handleListGitHostTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireGitHostSession(w, r); !ok {
		return
	}
	if s.db == nil {
		writeJSON(w, http.StatusOK, []gitHostTokenDTO{})
		return
	}
	uid := s.callerUserID(r)
	if uid == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to manage git host tokens")
		return
	}
	rows, err := s.db.ListUserGitHostTokens(r.Context(), uid)
	if err != nil {
		handleDBError(w, err, "list git host tokens failed")
		return
	}
	out := make([]gitHostTokenDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, toGitHostTokenDTO(row))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSaveGitHostToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireGitHostSession(w, r); !ok {
		return
	}
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database is not configured")
		return
	}
	uid := s.callerUserID(r)
	if uid == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to save a git host token")
		return
	}
	var in struct {
		Host         string `json:"host"`
		HostKind     string `json:"hostKind"`     // gitlab (default) | git
		TokenKind    string `json:"tokenKind"`    // pat (default) | oauth
		Token        string `json:"token"`        // write-only secret
		RefreshToken string `json:"refreshToken"`
		GitUsername  string `json:"gitUsername"`  // optional override for HTTPS basic-auth user
		AllowSandbox *bool  `json:"allowSandbox"` // opt-in for cloud sandboxes (auto-true for project-scoped bot tokens when omitted)
		Verify       *bool  `json:"verify"`       // default true for gitlab, or for generic when probeRepoUrl is given
		ProbeRepoURL string `json:"probeRepoUrl"` // optional repo URL on host to verify a generic HTTPS Git token before saving (M3)
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	host, err := githost.NormalizeHost(in.Host)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if !s.gitHostRegistry().TakesTokens() {
		writeError(w, http.StatusBadRequest, "git_host_no_token", "This server takes no tokens for Git hosts")
		return
	}
	if about := s.gitHostRegistry().AboutHost(host); !about.Tokens {
		writeError(w, http.StatusBadRequest, about.CodeNoToken(), about.Name+" takes no token here. Connect it in "+about.Page+".")
		return
	}
	token := strings.TrimSpace(in.Token)
	if token == "" || strings.ContainsAny(token, "\r\n") {
		writeError(w, http.StatusBadRequest, "validation_error", "a non-empty token without newlines is required")
		return
	}
	hostKind, known := githost.ParseTokenHost(in.HostKind)
	if !known {
		writeError(w, http.StatusBadRequest, "validation_error", `hostKind must be "gitlab" or "git"`)
		return
	}
	tokenKind := strings.ToLower(strings.TrimSpace(in.TokenKind))
	if tokenKind == "" {
		tokenKind = string(githost.TokenPAT)
	}
	if tokenKind != string(githost.TokenPAT) && tokenKind != string(githost.TokenOAuth) {
		writeError(w, http.StatusBadRequest, "validation_error", `tokenKind must be "pat" or "oauth"`)
		return
	}
	gitUser := strings.TrimSpace(in.GitUsername)
	if gitUser != "" {
		if err := target.ValidateGitUsername(gitUser); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "gitUsername must contain only letters, digits, and . _ @ + -")
			return
		}
	}

	probeRepoURL := strings.TrimSpace(in.ProbeRepoURL)
	shouldVerify := hostKind.HasAPI() || probeRepoURL != ""
	if in.Verify != nil {
		shouldVerify = *in.Verify
	}

	row := db.GitHostTokenRow{
		UserID:       uid,
		Host:         host,
		HostKind:     string(hostKind),
		TokenKind:    tokenKind,
		GitUsername:  gitUser,
		AllowSandbox: in.AllowSandbox != nil && *in.AllowSandbox,
		AccessToken:  token,
		RefreshToken: strings.TrimSpace(in.RefreshToken),
	}

	var version string
	if shouldVerify && !hostKind.HasAPI() && probeRepoURL != "" {
		ref, perr := githost.ParseURL(probeRepoURL)
		if perr != nil || ref.Scheme != "https" || ref.Host != host {
			writeError(w, http.StatusBadRequest, "validation_error", "probeRepoUrl must be an HTTPS repository URL on the same host")
			return
		}
		// M2a: share the exact same concurrency and rate budget as POST /api/projects/probe-git-url.
		principalKey := "local-owner"
		if uid != "" {
			principalKey = "user:" + uid
		}
		release, retryAfter, limitReason, ok := s.getProbeLimiter().acquire(principalKey)
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeError(w, http.StatusTooManyRequests, "rate_limited", limitReason)
			return
		}
		vctx, cancel := context.WithTimeout(r.Context(), gitURLProbeTimeout)
		verr := s.gitHostRegistry().Ask(vctx, ref, githost.GitUsernameFor(githost.TokenKind(tokenKind), gitUser), token)
		cancel()
		release()
		if verr != nil {
			s.writeGitHostError(w, verr)
			return
		}
		now := time.Now().UTC()
		row.LastVerifiedAt = &now
	}
	if shouldVerify && hostKind.HasAPI() {
		vctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		vr, verr := s.gitHostRegistry().GitLab().VerifyToken(vctx, host, token, githost.TokenKind(tokenKind))
		cancel()
		if verr != nil {
			s.writeGitHostError(w, verr)
			return
		}
		now := time.Now().UTC()
		rt := strings.TrimSpace(in.RefreshToken)
		scrub := func(v string) string {
			if rt != "" {
				v = strings.ReplaceAll(v, rt, "[REDACTED]")
			}
			return strings.ReplaceAll(v, token, "[REDACTED]")
		}
		row.AccountLogin = scrub(vr.Login)
		row.AccountEmail = scrub(vr.Email)
		scopes := make([]string, 0, len(vr.Scopes))
		for _, sc := range vr.Scopes {
			scopes = append(scopes, scrub(sc))
		}
		row.Scopes = scopes
		row.ExpiresAt = vr.ExpiresAt
		row.LastVerifiedAt = &now
		if in.AllowSandbox == nil && vr.ProjectScoped {
			// Single-project GitLab Project Access Tokens are safe for sandbox use by default.
			row.AllowSandbox = true
		}
		version = scrub(vr.Version)
	}

	saved, err := s.db.SaveUserGitHostToken(r.Context(), row)
	if err != nil {
		if errors.Is(err, db.ErrSecretsUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "secrets_unavailable",
				"Server secret sealing is not configured; refusing to store tokens without encryption.")
			return
		}
		handleDBError(w, err, "save git host token failed")
		return
	}

	// user_git_host_tokens is global per user across workspaces; invalidate every workspace cache entry owned by uid.
	s.forgetPullListsOf(uid)
	kind, actor := s.requestActor(r)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: s.callerWorkspaceID(r), ActorKind: kind, ActorID: actor,
		Action: "githost.token_save", Resource: "githost:" + host, Outcome: "allowed",
		Detail: map[string]any{"host": host, "hostKind": saved.HostKind, "tokenKind": saved.TokenKind, "verified": saved.LastVerifiedAt != nil},
	})
	resp := map[string]any{"token": toGitHostTokenDTO(saved)}
	if version != "" {
		resp["version"] = version
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleDeleteGitHostToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireGitHostSession(w, r); !ok {
		return
	}
	if s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	uid := s.callerUserID(r)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if uid == "" || id == "" {
		writeError(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	if err := s.db.DeleteUserGitHostToken(r.Context(), uid, id); err != nil {
		handleDBError(w, err, "token not found")
		return
	}
	// user_git_host_tokens is global per user across workspaces; invalidate every workspace cache entry owned by uid.
	s.forgetPullListsOf(uid)
	kind, actor := s.requestActor(r)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: s.callerWorkspaceID(r), ActorKind: kind, ActorID: actor,
		Action: "githost.token_delete", Resource: "githost_token:" + id, Outcome: "allowed",
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestGitHostToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireGitHostSession(w, r); !ok {
		return
	}
	if s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	uid := s.callerUserID(r)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	row, err := s.db.GetUserGitHostTokenByID(r.Context(), uid, id)
	if err != nil {
		handleDBError(w, err, "token not found")
		return
	}
	if !githost.HostKind(row.HostKind).HasAPI() {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"token":   toGitHostTokenDTO(row),
			"message": "Plain git host tokens are verified on clone/fetch/push.",
		})
		return
	}
	vctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	vr, err := s.gitHostRegistry().GitLab().VerifyToken(vctx, row.Host, row.AccessToken, githost.TokenKind(row.TokenKind))
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	scrub := func(v string) string {
		if row.RefreshToken != "" {
			v = strings.ReplaceAll(v, row.RefreshToken, "[REDACTED]")
		}
		return strings.ReplaceAll(v, row.AccessToken, "[REDACTED]")
	}
	scopes := make([]string, 0, len(vr.Scopes))
	for _, sc := range vr.Scopes {
		scopes = append(scopes, scrub(sc))
	}
	updated, err := s.db.UpdateUserGitHostTokenVerification(r.Context(), uid, row.ID, string(vr.HostKind), scrub(vr.Login), scrub(vr.Email), scopes, vr.ExpiresAt, time.Now().UTC())
	if err != nil {
		handleDBError(w, err, "update verification metadata failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"token":   toGitHostTokenDTO(updated),
		"version": scrub(vr.Version),
	})
}

func (s *Server) handleDetectGitHost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireGitHostSession(w, r); !ok {
		return
	}
	var in struct {
		RepoURL string `json:"repoUrl"`
		Probe   bool   `json:"probe"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	res, err := s.gitHostRegistry().Detect(ctx, s.hostAuth(r, s.callerWorkspaceID(r), s.callerUserID(r), false), in.RepoURL, in.Probe)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// gitHostsIntegrationSummary reports the caller's configured non-GitHub git host tokens for
// GET /api/integrations.
func (s *Server) gitHostsIntegrationSummary(ctx context.Context, uid string) IntegrationSummary {
	out := IntegrationSummary{ID: "git_hosts", Status: integrationNotConnected}
	if s.db == nil || uid == "" {
		return out
	}
	rows, err := s.db.ListUserGitHostTokens(ctx, uid)
	if err != nil || len(rows) == 0 {
		return out
	}
	out.Status = integrationConnected
	for _, row := range rows {
		if row.ExpiresAt != nil && !time.Now().Before(*row.ExpiresAt) {
			out.Status = integrationNeedsReconnect
		}
	}
	if len(rows) == 1 {
		if rows[0].AccountLogin != "" {
			out.Summary = rows[0].Host + " · @" + rows[0].AccountLogin
		} else {
			out.Summary = rows[0].Host
		}
		return out
	}
	out.Summary = plural(len(rows), "host")
	return out
}
