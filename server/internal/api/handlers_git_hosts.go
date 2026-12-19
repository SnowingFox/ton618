package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// mountGitHostRoutes registers the git host compatibility prototype routes:
//   - /api/git-hosts/tokens* (human-only; sealed per-user OAuth/PAT credentials)
//   - /api/git-hosts/detect (human-only; URL host detection & optional GitLab API v4 probe)
//   - /api/git-hosts/pulls* (people and turn tokens; unified PR/MR create, merge & retarget)
func (s *Server) mountGitHostRoutes(api chi.Router) {
	api.Get("/git-hosts/tokens", s.handleListGitHostTokens)
	api.Post("/git-hosts/tokens", s.handleSaveGitHostToken)
	api.Delete("/git-hosts/tokens/{id}", s.handleDeleteGitHostToken)
	api.Post("/git-hosts/tokens/{id}/test", s.handleTestGitHostToken)
	api.Post("/git-hosts/detect", s.handleDetectGitHost)

	api.Post("/git-hosts/pulls", s.handleCreateGitHostPull)
	api.Post("/git-hosts/pulls/{number}/merge", s.handleMergeGitHostPull)
	api.Patch("/git-hosts/pulls/{number}", s.handleUpdateGitHostPull)
}

// SetGitHosts overrides the Server's githost.Registry (used by tests to inject mock upstreams).
func (s *Server) SetGitHosts(reg *githost.Registry) {
	s.gitHostsMu.Lock()
	s.gitHosts = reg
	s.gitHostsMu.Unlock()
}

// gitHostRegistry returns the cached Registry, lazily constructing and storing one shared
// instance so underlying HTTP transports and connection pools are reused across requests.
func (s *Server) gitHostRegistry() *githost.Registry {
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
		GitHub: s.github,
		Store:  store,
		Policy: githost.DialPolicy{
			AllowPrivateHosts: githost.ParseAllowPrivateHosts(s.cfg.GitHostAllowPrivateHosts),
		},
	})
	return s.gitHosts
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
		ExpiresAt:      r.ExpiresAt,
		LastVerifiedAt: r.LastVerifiedAt,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

func (s *Server) handleListGitHostTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireHumanActor(w, r); !ok {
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
	if _, ok := s.requireHumanActor(w, r); !ok {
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
		HostKind     string `json:"hostKind"`    // gitlab (default) | git
		TokenKind    string `json:"tokenKind"`   // pat (default) | oauth
		Token        string `json:"token"`       // write-only secret
		RefreshToken string `json:"refreshToken"`
		GitUsername  string `json:"gitUsername"` // optional override for HTTPS basic-auth user
		Verify       *bool  `json:"verify"`      // default true for gitlab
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
	if githost.DetectHostKind(host) == githost.HostGitHub {
		writeError(w, http.StatusBadRequest, "github_first_class",
			"GitHub uses the first-class GitHub App integration. Connect it in Settings → Integrations → GitHub.")
		return
	}
	token := strings.TrimSpace(in.Token)
	if token == "" || strings.ContainsAny(token, "\r\n") {
		writeError(w, http.StatusBadRequest, "validation_error", "a non-empty token without newlines is required")
		return
	}
	hostKind := strings.ToLower(strings.TrimSpace(in.HostKind))
	if hostKind == "" {
		hostKind = string(githost.HostGitLab)
	}
	if hostKind != string(githost.HostGitLab) && hostKind != string(githost.HostGeneric) {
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

	shouldVerify := hostKind == string(githost.HostGitLab)
	if in.Verify != nil {
		shouldVerify = *in.Verify
	}

	row := db.GitHostTokenRow{
		UserID:       uid,
		Host:         host,
		HostKind:     hostKind,
		TokenKind:    tokenKind,
		GitUsername:  gitUser,
		AccessToken:  token,
		RefreshToken: strings.TrimSpace(in.RefreshToken),
	}

	var version string
	if shouldVerify && hostKind == string(githost.HostGitLab) {
		vctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		vr, verr := s.gitHostRegistry().GitLab().VerifyToken(vctx, host, token, githost.TokenKind(tokenKind))
		cancel()
		if verr != nil {
			s.writeGitHostError(w, verr)
			return
		}
		now := time.Now().UTC()
		row.AccountLogin = vr.Login
		row.AccountEmail = vr.Email
		row.Scopes = vr.Scopes
		row.ExpiresAt = vr.ExpiresAt
		row.LastVerifiedAt = &now
		version = vr.Version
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
	if _, ok := s.requireHumanActor(w, r); !ok {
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
	kind, actor := s.requestActor(r)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: s.callerWorkspaceID(r), ActorKind: kind, ActorID: actor,
		Action: "githost.token_delete", Resource: "githost_token:" + id, Outcome: "allowed",
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestGitHostToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireHumanActor(w, r); !ok {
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
	if row.HostKind != string(githost.HostGitLab) {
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
	updated, err := s.db.UpdateUserGitHostTokenVerification(r.Context(), uid, row.ID, string(vr.HostKind), vr.Login, vr.Email, vr.Scopes, vr.ExpiresAt, time.Now().UTC())
	if err != nil {
		handleDBError(w, err, "update verification metadata failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"token":   toGitHostTokenDTO(updated),
		"version": vr.Version,
	})
}

func (s *Server) handleDetectGitHost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireHumanActor(w, r); !ok {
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
	res, err := s.gitHostRegistry().Detect(ctx, s.callerWorkspaceID(r), s.callerUserID(r), in.RepoURL, in.Probe)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Unified change requests (PRs on GitHub, MRs on GitLab / self-hosted) ---

type gitHostPRWriteInput struct {
	RepoURL  string `json:"repoUrl"`
	Repo     string `json:"repo"` // optional GitHub owner/name or full URL
	ThreadID string `json:"threadId"`
	Project  string `json:"projectId"`
}

func (s *Server) resolveGitHostTarget(ctx context.Context, in gitHostPRWriteInput, thread *protocol.Thread) (repoURL string, creatorUserID string, proj *protocol.Project) {
	p := auth.FromContext(ctx)
	pid := strings.TrimSpace(in.Project)
	if p.Kind == auth.PrincipalTurn && thread != nil {
		// Agents are pinned strictly to their thread's project repository.
		pid = thread.ProjectID
	} else if pid == "" && thread != nil {
		pid = thread.ProjectID
	}
	if pid != "" && s.db != nil {
		if got, err := s.db.GetProject(ctx, pid); err == nil && s.canAccessProject(p, got) {
			proj = &got
			creatorUserID = strings.TrimSpace(got.CreatedByUserID)
			repoURL = strings.TrimSpace(got.RepoURL)
		}
	}
	if p.Kind == auth.PrincipalTurn && thread != nil {
		// If the turn also named a repoUrl/repo, ensure it refers to the same repository.
		if named := strings.TrimSpace(firstNonEmpty(in.RepoURL, in.Repo)); named != "" && repoURL != "" {
			if a, ea := githost.ParseURL(named); ea == nil {
				if b, eb := githost.ParseURL(repoURL); eb == nil && !strings.EqualFold(a.NormalizedRemote(), b.NormalizedRemote()) {
					return "", "", nil
				}
			}
		}
		return repoURL, creatorUserID, proj
	}
	var explicitURL string
	if e := strings.TrimSpace(in.RepoURL); e != "" {
		explicitURL = e
	} else if e := strings.TrimSpace(in.Repo); e != "" {
		if strings.Contains(e, "://") || strings.Contains(e, ":") {
			explicitURL = e
		} else {
			// Bare "owner/name" defaults to GitHub for compatibility with existing callers.
			explicitURL = "https://github.com/" + strings.Trim(e, "/") + ".git"
		}
	}
	if explicitURL != "" {
		// Security boundary: a caller passing an explicit repoUrl/repo that does NOT match the
		// referenced project's remote must never borrow that project creator's sealed token.
		if repoURL == "" {
			return explicitURL, "", nil
		}
		a, ea := githost.ParseURL(explicitURL)
		b, eb := githost.ParseURL(repoURL)
		if ea != nil || eb != nil || !strings.EqualFold(a.NormalizedRemote(), b.NormalizedRemote()) {
			return explicitURL, "", nil
		}
		return explicitURL, creatorUserID, proj
	}
	return repoURL, creatorUserID, proj
}

func (s *Server) handleCreateGitHostPull(w http.ResponseWriter, r *http.Request) {
	var in struct {
		gitHostPRWriteInput
		githost.CreateCRInput
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ws, uid, thread, err := s.prActor(r, in.ThreadID)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	repoURL, creatorID, _ := s.resolveGitHostTarget(r.Context(), in.gitHostPRWriteInput, thread)
	if repoURL == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repoUrl (or a thread/project with a git remote) is required")
		return
	}
	if in.Head == "" && thread != nil {
		in.Head = thread.Branch
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          ws,
		ActingUserID:         uid,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(r.Context(), ws, creatorID),
		Write:                true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(r.Context(), repoURL, authCtx)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	cr, err := prov.CreateChangeRequest(r.Context(), ref, authCtx, in.CreateCRInput)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	s.forgetHostPRCache(ws, ref)
	kind, actor := s.requestActor(r)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: ws, ActorKind: kind, ActorID: actor,
		Action: "githost.change_request_create", Resource: string(ref.HostKind) + ":" + ref.NormalizedRemote(), Outcome: "allowed",
		Detail: map[string]any{"host": ref.Host, "repo": ref.RepoPath, "number": cr.Number, "kind": cr.Kind},
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"pullRequest": cr,
		"repo":        ref.RepoPath,
		"host":        ref.Host,
		"hostKind":    ref.HostKind,
		"via":         string(ref.HostKind),
	})
}

func (s *Server) handleMergeGitHostPull(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "change request number must be positive")
		return
	}
	var in struct {
		gitHostPRWriteInput
		Method string `json:"method"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ws, uid, thread, err := s.prActor(r, in.ThreadID)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	repoURL, creatorID, _ := s.resolveGitHostTarget(r.Context(), in.gitHostPRWriteInput, thread)
	if repoURL == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repoUrl is required")
		return
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          ws,
		ActingUserID:         uid,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(r.Context(), ws, creatorID),
		Write:                true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(r.Context(), repoURL, authCtx)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	sha, err := prov.MergeChangeRequest(r.Context(), ref, authCtx, number, in.Method)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	s.forgetHostPRCache(ws, ref)
	writeJSON(w, http.StatusOK, map[string]any{"merged": true, "sha": sha, "repo": ref.RepoPath, "host": ref.Host, "number": number})
}

func (s *Server) handleUpdateGitHostPull(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "change request number must be positive")
		return
	}
	var in struct {
		gitHostPRWriteInput
		Base string `json:"base"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.Base) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "base is required")
		return
	}
	ws, uid, thread, err := s.prActor(r, in.ThreadID)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	repoURL, creatorID, _ := s.resolveGitHostTarget(r.Context(), in.gitHostPRWriteInput, thread)
	if repoURL == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repoUrl is required")
		return
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          ws,
		ActingUserID:         uid,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(r.Context(), ws, creatorID),
		Write:                true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(r.Context(), repoURL, authCtx)
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	cr, err := prov.UpdateChangeRequestBase(r.Context(), ref, authCtx, number, strings.TrimSpace(in.Base))
	if err != nil {
		s.writeGitHostError(w, err)
		return
	}
	s.forgetHostPRCache(ws, ref)
	writeJSON(w, http.StatusOK, map[string]any{"pullRequest": cr, "repo": ref.RepoPath, "host": ref.Host})
}

func (s *Server) writeGitHostError(w http.ResponseWriter, err error) {
	var exists *githost.ErrChangeRequestExists
	switch {
	case errors.As(err, &exists):
		writeJSON(w, http.StatusConflict, map[string]any{
			"code": "pr_exists", "error": exists.Error(), "message": exists.Error(),
			"pullRequest": exists.Existing,
		})
	case errors.Is(err, githost.ErrInvalidURL):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, githost.ErrBlockedHost):
		writeError(w, http.StatusBadRequest, "blocked_host", err.Error())
	case errors.Is(err, githost.ErrAuthRequired):
		writeError(w, http.StatusConflict, "git_host_auth_missing", err.Error())
	case errors.Is(err, githost.ErrHostUnsupported):
		writeError(w, http.StatusUnprocessableEntity, "git_host_unsupported", err.Error())
	case errors.Is(err, githost.ErrNotConfigured):
		writeError(w, http.StatusConflict, "github_app_missing", err.Error())
	case errors.Is(err, db.ErrSecretsUnavailable):
		writeError(w, http.StatusServiceUnavailable, "secrets_unavailable", err.Error())
	case githost.IsAPIStatus(err, http.StatusUnauthorized, http.StatusForbidden):
		writeError(w, http.StatusBadGateway, "git_host_unauthorized", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "git_host_error", err.Error())
	}
}

// --- Host-aware helpers for Projects, PRs, Clones & Sandbox Credentials ---

// verifiedWorkspaceUser returns userID only when userID is non-empty and belongs to workspaceID
// (so a project creator's sealed token can never be borrowed across workspace boundaries after
// they leave the workspace).
func (s *Server) verifiedWorkspaceUser(ctx context.Context, workspaceID, userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ""
	}
	if s.cfg.AuthMode != "jwt" || s.db == nil || workspaceID == "" {
		return userID
	}
	if ok, err := s.db.IsWorkspaceMember(ctx, workspaceID, userID); err == nil && ok {
		return userID
	}
	return ""
}

// githostCRsToInfo maps host-agnostic ChangeRequests to protocol.PullRequestInfo (stacks computed).
func githostCRsToInfo(ref githost.RepoRef, crs []githost.ChangeRequest) []protocol.PullRequestInfo {
	out := make([]protocol.PullRequestInfo, 0, len(crs))
	for _, cr := range crs {
		state := "OPEN"
		switch {
		case cr.Merged || cr.State == "merged":
			state = "MERGED"
		case cr.State == "closed":
			state = "CLOSED"
		}
		checks := cr.ChecksState
		if checks == "" {
			checks = "none"
		}
		out = append(out, protocol.PullRequestInfo{
			Number:      cr.Number,
			Repo:        ref.Name,
			FullRepo:    ref.RepoPath,
			HostKind:    string(cr.HostKind),
			Host:        cr.Host,
			Kind:        cr.Kind,
			Title:       strings.TrimSpace(cr.Title),
			URL:         cr.HTMLURL,
			State:       normalizePullRequestState(state, cr.Draft),
			IsDraft:     cr.Draft,
			HeadBranch:  cr.HeadRef,
			BaseBranch:  cr.BaseRef,
			UpdatedAt:   cr.UpdatedAt,
			ChecksState: checks,
			MergedAt:    cr.MergedAt,
			ClosedAt:    cr.ClosedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := prStateRank(out[i].State), prStateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].Number > out[j].Number
	})
	computePRStacks(out)
	return out
}

func (s *Server) hostPRCacheKey(workspaceID string, ref githost.RepoRef) string {
	return "host\x00" + workspaceID + "\x00" + strings.ToLower(ref.NormalizedRemote())
}

func (s *Server) forgetHostPRCache(workspaceID string, ref githost.RepoRef) {
	s.prCacheMu.Lock()
	delete(s.prCache, s.hostPRCacheKey(workspaceID, ref))
	if ref.HostKind == githost.HostGitHub {
		delete(s.prCache, "app\x00"+workspaceID+"\x00"+strings.ToLower(ref.RepoPath))
	}
	s.prCacheMu.Unlock()
}

// nonGitHubProjectMRs lists Merge Requests for a GitLab / self-hosted GitLab-compatible project
// through the githost registry using the project creator's (or caller's) sealed token, or
// anonymously for public gitlab.com repositories. ok=false when the project is not a GitLab-compatible repo.
func (s *Server) nonGitHubProjectMRs(ctx context.Context, proj protocol.Project, actingUserID string, refresh bool) ([]protocol.PullRequestInfo, string, bool) {
	if strings.TrimSpace(proj.RepoURL) == "" {
		return nil, "", false
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          proj.WorkspaceID,
		ActingUserID:         actingUserID,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(ctx, proj.WorkspaceID, proj.CreatedByUserID),
		AllowAnonymous:       true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, proj.RepoURL, authCtx)
	if err != nil || ref.HostKind != githost.HostGitLab {
		return nil, "", false
	}
	cacheKey := s.hostPRCacheKey(proj.WorkspaceID, ref)
	if !refresh {
		s.prCacheMu.RLock()
		if entry, ok := s.prCache[cacheKey]; ok && time.Now().Before(entry.expiresAt) {
			prs := append([]protocol.PullRequestInfo(nil), entry.prs...)
			s.prCacheMu.RUnlock()
			return prs, ref.RepoPath, true
		}
		s.prCacheMu.RUnlock()
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	crs, err := prov.ListChangeRequests(cctx, ref, authCtx, githost.ListCROptions{State: "all", Limit: 40})
	if err != nil {
		return []protocol.PullRequestInfo{}, ref.RepoPath, true
	}
	prs := githostCRsToInfo(ref, crs)
	s.storePRCache(cacheKey, ref.RepoPath, prs, prCacheTTL)
	return prs, ref.RepoPath, true
}

// cloneWithHostToken clones repoURL on a device target using either the GitHub App (for github.com,
// keeping GitHub first-class) or the user's sealed token (for GitLab / self-hosted HTTPS hosts).
// ok=false when no server-managed credential applies (caller falls back to plain target.CloneRepo).
func (s *Server) cloneWithHostToken(ctx context.Context, execTarget target.ExecutionTarget, workspaceID, userID, repoURL, dest, branch string) (string, bool, error) {
	if path, ok, err := s.cloneWithAppToken(ctx, execTarget, workspaceID, repoURL, dest, branch); ok {
		return path, true, err
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: userID,
		ActingUserID:         userID,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, repoURL, authCtx)
	if err != nil || ref.HostKind == githost.HostGitHub {
		return "", false, nil
	}
	cred, err := prov.GitCredentials(ctx, ref, authCtx)
	if err != nil || strings.TrimSpace(cred.Secret) == "" {
		return "", false, nil
	}
	path, err := target.CloneRepoWithCredential(ctx, execTarget, ref.HTTPSURL, dest, branch, cred.Username, cred.Secret)
	return path, true, err
}

// cloneAuthForProject resolves HTTPS git read credentials for any project repository (GitHub App
// for github.com; project creator's sealed token for GitLab / self-hosted GitLab-compatible hosts).
func (s *Server) cloneAuthForProject(ctx context.Context, workspaceID string, proj protocol.Project) turn.CloneAuth {
	if a := s.cloneAuthFor(ctx, workspaceID, proj.RepoURL); a.State != "" || a.Token != "" {
		if a.Token != "" {
			if a.Username == "" {
				a.Username = "x-access-token"
			}
			if slug := githubapp.RepoSlugFromURL(proj.RepoURL); slug != "" {
				a.CloneURL = "https://github.com/" + slug + ".git"
			}
		}
		return a
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(ctx, workspaceID, proj.CreatedByUserID),
	}
	if authCtx.ProjectCreatorUserID == "" && s.cfg.AuthMode != "jwt" {
		authCtx.ProjectCreatorUserID = s.userID
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, proj.RepoURL, authCtx)
	if err != nil || ref.HostKind == githost.HostGitHub {
		return turn.CloneAuth{}
	}
	cred, err := prov.GitCredentials(ctx, ref, authCtx)
	if err != nil || strings.TrimSpace(cred.Secret) == "" {
		return turn.CloneAuth{State: "not_connected"}
	}
	return turn.CloneAuth{State: "ok", Username: cred.Username, Token: cred.Secret, CloneURL: ref.HTTPSURL}
}

// brokerNonGitHubCredential serves git-over-HTTPS credentials for GitLab.com and self-hosted
// GitLab-compatible hosts to cloud sandboxes/machines via `ton618-daemon credential`.
//
// Security boundary:
//   - Only a live thread running on the requesting sandbox/machine may mint a credential.
//   - The requested (host, repo path) MUST exactly match that thread's project RepoURL so an
//     agent cannot pivot a user's token to arbitrary repositories on the same host.
//   - Resolves the project creator's (or thread creator's) sealed token, verifies workspace
//     membership, and audits every mint decision without the secret.
func (s *Server) brokerNonGitHubCredential(id node.NodeIdentity, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
	if p := strings.TrimSpace(req.Protocol); p != "" && p != "https" {
		return node.CredentialResultPayload{}, fmt.Errorf("unsupported protocol %q", req.Protocol)
	}
	reqHost, err := githost.NormalizeHost(req.Host)
	if err != nil {
		return node.CredentialResultPayload{}, fmt.Errorf("invalid host %q", req.Host)
	}
	reqPath := node.FullRepoPathFromCredentialPath(req.Path)
	if reqPath == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("git credential request for %s has no repository path (set credential.useHttpPath)", reqHost)
	}
	workspaceID := id.WorkspaceID
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	threadID := s.credentialThread(ctx, id, workspaceID, req.ThreadID)
	// Cloud sandboxes map 1:1 to a single thread: server-initiated fetches (e.g. fetchCheckout on
	// sandbox resume) invoke git without TON618_THREAD_ID in the environment, so fall back to the
	// live sandbox row's bound thread when id.Kind == "sandbox" and req.ThreadID is empty.
	if threadID == "" && s.db != nil && id.Kind == "sandbox" && strings.TrimSpace(id.MachineID) != "" && strings.TrimSpace(req.ThreadID) == "" {
		if sb, serr := s.db.GetCloudSandbox(ctx, id.MachineID); serr == nil &&
			sb.WorkspaceID == workspaceID && !sb.State.Terminal() && strings.TrimSpace(sb.ThreadID) != "" {
			threadID = sb.ThreadID
		}
	}
	if threadID == "" || s.db == nil {
		return node.CredentialResultPayload{}, fmt.Errorf("no active thread authorized to request credentials for %s", reqHost)
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil || strings.TrimSpace(th.ProjectID) == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("thread has no project repository for %s", reqHost)
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if err != nil || proj.WorkspaceID != workspaceID || strings.TrimSpace(proj.RepoURL) == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("project has no repository URL for %s", reqHost)
	}
	projRef, err := githost.ParseURL(proj.RepoURL)
	if err != nil {
		return node.CredentialResultPayload{}, fmt.Errorf("project repository URL is not valid")
	}
	if !strings.EqualFold(reqHost, projRef.Host) || !strings.EqualFold(reqPath, projRef.RepoPath) {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
			Action: "credential.mint", Resource: "githost:" + reqHost + "/" + reqPath, Outcome: "denied",
			Detail: map[string]any{"reason": "repo_mismatch", "threadId": threadID, "projectRepo": projRef.NormalizedRemote()},
		})
		return node.CredentialResultPayload{}, fmt.Errorf("credential request for %s/%s does not match this thread's project repository", reqHost, reqPath)
	}

	write := strings.TrimSpace(req.Action) != "read"
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(ctx, workspaceID, proj.CreatedByUserID),
		ActingUserID:         s.verifiedWorkspaceUser(ctx, workspaceID, th.CreatedByUserID),
		Write:                write,
	}
	if authCtx.ProjectCreatorUserID == "" && authCtx.ActingUserID == "" && s.cfg.AuthMode != "jwt" {
		authCtx.ProjectCreatorUserID = s.userID
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, proj.RepoURL, authCtx)
	if err != nil {
		return node.CredentialResultPayload{}, err
	}
	cred, err := prov.GitCredentials(ctx, ref, authCtx)
	if err != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
			Action: "credential.mint", Resource: string(ref.HostKind) + ":" + ref.NormalizedRemote(), Outcome: "denied",
			Detail: map[string]any{"threadId": threadID, "action": req.Action, "error": err.Error()},
		})
		return node.CredentialResultPayload{}, err
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
		Action: "credential.mint", Resource: string(ref.HostKind) + ":" + ref.NormalizedRemote(), Outcome: "allowed",
		Detail: map[string]any{"threadId": threadID, "action": req.Action, "source": cred.Source},
	})
	out := node.CredentialResultPayload{
		Username: cred.Username,
		Password: cred.Secret,
	}
	if cred.ExpiresAt != nil {
		out.ExpiresAt = cred.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out, nil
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

