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
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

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
		// Writes never borrow another member's personal token; ActingUserID must own a token.
		AllowCreatorFallback: false,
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
		// Writes never borrow another member's personal token; ActingUserID must own a token.
		AllowCreatorFallback: false,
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
		// Writes never borrow another member's personal token; ActingUserID must own a token.
		AllowCreatorFallback: false,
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
	var apiErr *githost.APIError
	switch {
	case errors.As(err, &exists):
		writeJSON(w, http.StatusConflict, map[string]any{
			"code": "pr_exists", "error": exists.Error(), "message": exists.Error(),
			"pullRequest": exists.Existing,
		})
	case errors.Is(err, githost.ErrInvalidURL):
		writeError(w, http.StatusBadRequest, "validation_error", "invalid git repository URL")
	case errors.Is(err, githost.ErrBlockedHost):
		reason, eligible := githost.ClassifyBlockedError(err)
		msg := "This git host address is blocked by network policy."
		switch {
		case eligible:
			msg = "This git host resolves to a private network address and is blocked by network policy. Ask your server operator to allow it via TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS."
		case reason == "redirect":
			msg = "This git host redirected to a disallowed destination or downgraded from HTTPS and was refused by network policy."
		case reason == "permanent":
			msg = "This git host resolves to a loopback, link-local, or metadata address that is permanently blocked by network policy."
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":              "blocked_host",
			"error":             msg,
			"message":           msg,
			"reason":            reason,
			"allowlistEligible": eligible,
		})
	case errors.Is(err, githost.ErrSandboxTokenNotAllowed):
		writeError(w, http.StatusForbidden, "sandbox_token_disallowed", githost.ErrSandboxTokenNotAllowed.Error())
	case errors.Is(err, githost.ErrAuthRequired):
		writeError(w, http.StatusConflict, "git_host_auth_missing", "no saved git host token for this host; add your own token in Settings → Integrations → GitLab & Self-Hosted Git")
	case errors.Is(err, githost.ErrHostUnsupported):
		writeError(w, http.StatusUnprocessableEntity, "git_host_unsupported", "this git host does not support that operation")
	case errors.Is(err, githost.ErrNotConfigured):
		writeError(w, http.StatusConflict, "github_app_missing", "git host provider is not configured")
	case errors.Is(err, db.ErrSecretsUnavailable):
		writeError(w, http.StatusServiceUnavailable, "secrets_unavailable", "stored secrets are unavailable on this server")
	case errors.As(err, &apiErr):
		if apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden {
			writeError(w, http.StatusBadGateway, "git_host_unauthorized", fmt.Sprintf("%s rejected credentials (HTTP %d)", apiErr.Host, apiErr.StatusCode))
			return
		}
		writeError(w, http.StatusBadGateway, "git_host_error", fmt.Sprintf("%s returned HTTP %d: %s", apiErr.Host, apiErr.StatusCode, apiErr.Message))
	default:
		// Never forward raw transport or upstream error strings verbatim to HTTP clients.
		writeError(w, http.StatusBadGateway, "git_host_error", "git host request failed")
	}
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

func (s *Server) hostPRCacheKey(workspaceID, projectID, cacheOwner string, ref githost.RepoRef) string {
	return "host\x00" + workspaceID + "\x00" + projectID + "\x00" + cacheOwner + "\x00" + strings.ToLower(ref.NormalizedRemote())
}

func (s *Server) forgetHostPRCache(workspaceID string, ref githost.RepoRef) {
	prefix := "host\x00" + workspaceID + "\x00"
	suffix := "\x00" + strings.ToLower(ref.NormalizedRemote())
	s.prCacheMu.Lock()
	for k := range s.prCache {
		if strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
			delete(s.prCache, k)
		}
	}
	if ref.HostKind == githost.HostGitHub {
		delete(s.prCache, "app\x00"+workspaceID+"\x00"+strings.ToLower(ref.RepoPath))
	}
	s.prCacheMu.Unlock()
}

func (s *Server) forgetWorkspaceHostPRCache(workspaceID string) {
	prefix := "host\x00" + workspaceID + "\x00"
	s.prCacheMu.Lock()
	for k := range s.prCache {
		if strings.HasPrefix(k, prefix) {
			delete(s.prCache, k)
		}
	}
	s.prCacheMu.Unlock()
}

func (s *Server) forgetUserHostPRCache(userID string) {
	if strings.TrimSpace(userID) == "" {
		return
	}
	exact := "\x00user:" + userID + "\x00"
	versioned := "\x00user:" + userID + ":"
	s.prCacheMu.Lock()
	for k := range s.prCache {
		if strings.HasPrefix(k, "host\x00") && (strings.Contains(k, exact) || strings.Contains(k, versioned)) {
			delete(s.prCache, k)
		}
	}
	s.prCacheMu.Unlock()
}

// nonGitHubProjectMRs lists Merge Requests for a GitLab / self-hosted GitLab-compatible project
// through the githost registry. Authorization and credential ownership are resolved BEFORE
// consulting the cache so one user's private MRs are never served to another member without
// a valid credential or explicit ShareCreatorGitToken opt-in.
func (s *Server) nonGitHubProjectMRs(ctx context.Context, proj protocol.Project, actingUserID string, refresh bool) ([]protocol.PullRequestInfo, string, bool) {
	if strings.TrimSpace(proj.RepoURL) == "" {
		return nil, "", false
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          proj.WorkspaceID,
		ActingUserID:         actingUserID,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(ctx, proj.WorkspaceID, proj.CreatedByUserID),
		AllowCreatorFallback: proj.ShareCreatorGitToken || (actingUserID == "" && s.cfg.AuthMode != "jwt"),
		AllowAnonymous:       true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, proj.RepoURL, authCtx)
	if err != nil || ref.HostKind != githost.HostGitLab {
		return nil, "", false
	}
	// Resolve the effective credential owner + version BEFORE reading the cache to partition
	// entries strictly by authorized credential state across all workspaces.
	cacheOwner := "anon"
	if cred, cerr := prov.GitCredentials(ctx, ref, authCtx); cerr == nil && cred.UserID != "" {
		if cred.TokenVersion != "" {
			cacheOwner = "user:" + cred.UserID + ":" + cred.TokenVersion
		} else {
			cacheOwner = "user:" + cred.UserID
		}
	}
	cacheKey := s.hostPRCacheKey(proj.WorkspaceID, proj.ID, cacheOwner, ref)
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

// botPRLinkKeys returns the match keys of a PR/MR link: its normalized URL and, when known, the
// lowercased owner/repo#number (supporting both GitHub PR and GitLab MR URLs).
func botPRLinkKeys(link db.BotLinkedPR) []string {
	keys := make([]string, 0, 3)
	if u := normalizePRURLKey(link.PRURL); u != "" {
		keys = append(keys, u)
	}
	if repo := strings.TrimSpace(link.Repo); strings.Contains(repo, "/") && link.PRNumber > 0 {
		keys = append(keys, prRepoNumberKey(repo, link.PRNumber))
	}
	if m := ghPRURLRe.FindStringSubmatch(strings.TrimSpace(link.PRURL)); len(m) >= 4 {
		if n, err := strconv.Atoi(m[3]); err == nil && n > 0 {
			keys = append(keys, prRepoNumberKey(m[1]+"/"+m[2], n))
		}
	} else if ref, ok := githost.ParseChangeRequestURL(link.PRURL); ok {
		keys = append(keys, prRepoNumberKey(ref.RepoPath, ref.Number))
	}
	return keys
}

func normalizePRURLKey(u string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(u), "/"))
}

func prRepoNumberKey(fullRepo string, number int) string {
	return strings.ToLower(strings.TrimSpace(fullRepo)) + "#" + strconv.Itoa(number)
}

// prDedupKey identifies a PR/MR uniquely across hosts ("github.com/acme/api#1" vs "gitlab.com/acme/api#1").
func prDedupKey(pr protocol.PullRequestInfo) string {
	if strings.TrimSpace(pr.FullRepo) == "" {
		return strings.TrimSpace(pr.URL)
	}
	host := strings.ToLower(strings.TrimSpace(pr.Host))
	if host == "" {
		host = "github.com"
	}
	return host + "/" + strings.ToLower(strings.TrimSpace(pr.FullRepo)) + "#" + strconv.Itoa(pr.Number)
}

// repoPathFromRemoteURL extracts the repository path from either a GitHub or non-GitHub remote URL.
func repoPathFromRemoteURL(raw string) string {
	if repo, _ := parseGitHubRepoFromURL(raw); repo != "" {
		return repo
	}
	if ref, err := githost.ParseURL(raw); err == nil {
		return ref.RepoPath
	}
	return ""
}

// appendBotHostMRs appends deduplicated GitLab / self-hosted MRs for the bot's and crew's projects.
func (s *Server) appendBotHostMRs(
	ctx context.Context,
	actingUserID string,
	projectIDs []string,
	getProject func(string) (protocol.Project, bool),
	refresh bool,
	seenPRs map[string]bool,
	combined []protocol.PullRequestInfo,
) []protocol.PullRequestInfo {
	seen := make(map[string]bool, len(projectIDs))
	for _, pid := range projectIDs {
		if pid == "" || seen[pid] {
			continue
		}
		seen[pid] = true
		proj, ok := getProject(pid)
		if !ok {
			continue
		}
		prs, _, handled := s.nonGitHubProjectMRs(ctx, proj, actingUserID, refresh)
		if !handled {
			continue
		}
		for _, pr := range prs {
			key := prDedupKey(pr)
			if !seenPRs[key] {
				seenPRs[key] = true
				combined = append(combined, pr)
			}
		}
	}
	return combined
}
