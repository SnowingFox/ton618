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
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Cloud-first GitHub (TON-74): repositories, pull requests and issues go through the platform
// GitHub App on the server (installation tokens scoped to one repository, the user's own
// sign-in for writes), so neither a gh CLI nor an online device is needed. The gh CLI on a
// target stays an optional fallback for repositories no installation covers.

// mountGitHubRepoRoutes registers the /api/github/* repository and pull request routes.
func (s *Server) mountGitHubRepoRoutes(api chi.Router) {
	api.Post("/github/pulls", s.handleCreateGitHubPull)
	api.Post("/github/pulls/{number}/merge", s.handleMergeGitHubPull)
	api.Patch("/github/pulls/{number}", s.handleUpdateGitHubPull)
	api.Get("/github/status", s.handleGitHubStatus)
	api.Get("/github/repos", s.handleListGitHubRepos)
	api.Get("/github/repos/{owner}/{repo}/branches", s.handleListGitHubRepoBranches)
}

// errNoAppRepo means the App path doesn't apply (no app, no installation covers the repo).
var errNoAppRepo = errors.New("no GitHub App installation covers this repository")

// appRepoReady reports whether the App can serve ownerRepo for the workspace.
func (s *Server) appRepoReady(ctx context.Context, workspaceID, ownerRepo string) bool {
	if s.github == nil || s.db == nil || ownerRepo == "" || !s.github.HasLiveInstallations(ctx, workspaceID) {
		return false
	}
	_, err := s.github.InstallationForRepo(ctx, workspaceID, ownerRepo)
	return err == nil
}

// appErr maps App "nothing applies" errors to errNoAppRepo.
func appErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, githubapp.ErrNotConfigured) || errors.Is(err, db.ErrNotFound) ||
		githubapp.IsStatus(err, http.StatusNotFound, http.StatusUnprocessableEntity) {
		return fmt.Errorf("%w: %v", errNoAppRepo, err)
	}
	return err
}

// projectRepoSlug is the project's GitHub "owner/name" from its repo URL ("" when none).
func projectRepoSlug(proj protocol.Project) string {
	return githubapp.RepoSlugFromURL(proj.RepoURL)
}

// isCloudProject: a project with no device target (its repo lives on cloud machines only).
func isCloudProject(proj protocol.Project) bool {
	return strings.TrimSpace(proj.TargetID) == ""
}

// appPRsToInfo maps App pull requests to the UI's PullRequestInfo (stacks computed).
func appPRsToInfo(ownerRepo string, prs []githubapp.PullRequest) []protocol.PullRequestInfo {
	_, short, _ := strings.Cut(ownerRepo, "/")
	out := make([]protocol.PullRequestInfo, 0, len(prs))
	for _, p := range prs {
		state := "OPEN"
		switch {
		case p.Merged:
			state = "MERGED"
		case p.State == "closed":
			state = "CLOSED"
		}
		checks := p.ChecksState
		if checks == "" {
			checks = "none"
		}
		out = append(out, protocol.PullRequestInfo{
			Number: p.Number, Repo: short, FullRepo: ownerRepo, HostKind: "github", Host: "github.com", Kind: "pr",
			Title: strings.TrimSpace(p.Title), URL: p.HTMLURL,
			State: normalizePullRequestState(state, p.Draft), IsDraft: p.Draft,
			HeadBranch: p.HeadRef, BaseBranch: p.BaseRef, UpdatedAt: p.UpdatedAt, ChecksState: checks,
			MergedAt: p.MergedAt, ClosedAt: p.ClosedAt,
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

// appRepoPRs lists ownerRepo's pull requests through the App (cached like the gh path).
func (s *Server) appRepoPRs(ctx context.Context, workspaceID, ownerRepo string, refresh bool) ([]protocol.PullRequestInfo, error) {
	key := "app\x00" + workspaceID + "\x00" + strings.ToLower(ownerRepo)
	if !refresh {
		s.prCacheMu.RLock()
		if entry, ok := s.prCache[key]; ok && time.Now().Before(entry.expiresAt) {
			prs := append([]protocol.PullRequestInfo(nil), entry.prs...)
			s.prCacheMu.RUnlock()
			return prs, nil
		}
		s.prCacheMu.RUnlock()
	}
	if !s.appRepoReady(ctx, workspaceID, ownerRepo) {
		return nil, errNoAppRepo
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw, err := s.github.RepoPulls(cctx, workspaceID, ownerRepo, "all", 40)
	if err != nil {
		return nil, appErr(err)
	}
	prs := appPRsToInfo(ownerRepo, raw)
	s.storePRCache(key, ownerRepo, prs, prCacheTTL)
	return prs, nil
}

// appRepoIssues lists ownerRepo's issues through the App.
func (s *Server) appRepoIssues(ctx context.Context, workspaceID, ownerRepo, state string) ([]protocol.GitHubIssueSummary, error) {
	if !s.appRepoReady(ctx, workspaceID, ownerRepo) {
		return nil, errNoAppRepo
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	list, err := s.github.RepoIssues(cctx, workspaceID, ownerRepo, state, 40)
	if err != nil {
		return nil, appErr(err)
	}
	out := make([]protocol.GitHubIssueSummary, 0, len(list))
	for _, it := range list {
		out = append(out, protocol.GitHubIssueSummary{Number: it.Number, Title: strings.TrimSpace(it.Title), URL: it.HTMLURL,
			State: it.State, Labels: it.Labels, Body: it.Body, UpdatedAt: it.UpdatedAt})
	}
	return out, nil
}

// --- pull request writes ---

// writeTokenFor picks the token a pull request write uses: the caller's own GitHub sign-in
// (so the PR is theirs), else a write installation token for the one repository. The source
// is "user:<login>" or "app:<installation>" (never the token).
func (s *Server) writeTokenFor(ctx context.Context, workspaceID, userID, ownerRepo string) (string, string, error) {
	if !s.appRepoReady(ctx, workspaceID, ownerRepo) {
		return "", "", errNoAppRepo
	}
	if userID != "" {
		if t, who, err := s.github.UserAccessToken(ctx, workspaceID, userID); err == nil && t.Value != "" {
			return t.Value, "user:" + who.Login, nil
		}
	}
	t, inst, err := s.github.RepoToken(ctx, workspaceID, ownerRepo, true)
	if err != nil {
		return "", "", appErr(err)
	}
	return t.Value, "app:" + strconv.FormatInt(inst, 10), nil
}

// prActor resolves who a PR write is for: the signed-in user, or (agent turn) the thread's
// creator. The thread's workspace must match.
func (s *Server) prActor(r *http.Request, threadID string) (workspaceID, userID string, thread *protocol.Thread, err error) {
	workspaceID, userID = s.callerWorkspaceID(r), s.callerUserID(r)
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn {
		// An agent acts for its own thread (or a crew thread it controls), never a free repo.
		if strings.TrimSpace(threadID) == "" {
			threadID = p.ThreadID
		}
		if threadID != p.ThreadID && !s.turnScope(r.Context(), p).controls(threadID) {
			return "", "", nil, db.ErrNotFound
		}
	}
	if strings.TrimSpace(threadID) != "" {
		th, gerr := s.db.GetThread(r.Context(), threadID)
		if gerr != nil || (th.WorkspaceID != "" && th.WorkspaceID != workspaceID) ||
			(auth.FromContext(r.Context()).Kind != auth.PrincipalTurn && !s.canAccessThread(auth.FromContext(r.Context()), th)) {
			return "", "", nil, db.ErrNotFound
		}
		// Opening, merging or retargeting a thread's PR is a change to that thread (TON-116).
		if !s.canWriteThread(r.Context(), writerPrincipal(r), th) {
			return "", "", nil, errThreadReadOnly
		}
		thread = &th
		if userID == "" {
			userID = th.CreatedByUserID
		}
	}
	return workspaceID, userID, thread, nil
}

// errThreadReadOnly: the caller may see the thread but not change it (403 read_only).
var errThreadReadOnly = errors.New("thread is read-only for this caller")

type prWriteInput struct {
	Repo     string `json:"repo"` // owner/name; default: the thread's / project's repo
	ThreadID string `json:"threadId"`
	Project  string `json:"projectId"`
}

func (s *Server) resolvePRRepo(ctx context.Context, in prWriteInput, thread *protocol.Thread) string {
	if auth.FromContext(ctx).Kind == auth.PrincipalTurn && thread != nil {
		// Agents: only their thread's project repository (or the repo they name when it is
		// that same repository, case-insensitively).
		in.Project = thread.ProjectID
		own := s.resolvePRRepo(ctx, prWriteInput{Project: thread.ProjectID}, nil)
		if named := githubapp.RepoSlugFromURL(in.Repo); named != "" && !strings.EqualFold(named, own) {
			return ""
		}
		return own
	}
	if slug := githubapp.RepoSlugFromURL(in.Repo); slug != "" {
		return slug
	}
	pid := strings.TrimSpace(in.Project)
	if pid == "" && thread != nil {
		pid = thread.ProjectID
	}
	if pid != "" {
		// TON-104: only a project in the caller's workspace names the repository.
		if p, err := s.db.GetProject(ctx, pid); err == nil && s.canAccessProject(auth.FromContext(ctx), p) {
			return projectRepoSlug(p)
		}
	}
	return ""
}

func (s *Server) writeAppError(w http.ResponseWriter, err error) {
	var exists *githubapp.ErrPullExists
	switch {
	case errors.As(err, &exists):
		writeJSON(w, http.StatusConflict, map[string]any{"code": "pr_exists", "error": exists.Error(), "message": exists.Error(),
			"pullRequest": exists.Existing})
	case errors.Is(err, errNoAppRepo):
		writeError(w, http.StatusConflict, "github_app_missing",
			"The ton618 GitHub App doesn't cover this repository. Connect GitHub or add the repository to the installation in Settings → Integrations → GitHub.")
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
	case errors.Is(err, errThreadReadOnly):
		writeReadOnly(w)
	default:
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
	}
}

// POST /api/github/pulls {repo|threadId|projectId, head, base, title, body, draft}: open a pull
// request server-side (no gh). Uses the user's sign-in when they connected GitHub, else the
// App installation.
func (s *Server) handleCreateGitHubPull(w http.ResponseWriter, r *http.Request) {
	var in struct {
		prWriteInput
		githubapp.CreatePullInput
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
	repo := s.resolvePRRepo(r.Context(), in.prWriteInput, thread)
	if repo == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repo (owner/name) is required")
		return
	}
	if in.Head == "" && thread != nil {
		in.Head = thread.Branch
	}
	token, source, err := s.prWriteToken(r, ws, uid, repo)
	if err != nil {
		s.writePRIdentityError(w, r, ws, repo, err)
		return
	}
	pr, err := s.github.CreatePull(r.Context(), token, repo, in.CreatePullInput)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	s.forgetAppPRCache(ws, repo)
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "github.pull_create", "allowed", map[string]any{"repo": repo, "number": pr.Number, "via": source})
	writeJSON(w, http.StatusCreated, map[string]any{"pullRequest": pr, "repo": repo, "via": strings.SplitN(source, ":", 2)[0]})
}

// POST /api/github/pulls/{number}/merge {repo|threadId|projectId, method}.
func (s *Server) handleMergeGitHubPull(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "pull request number must be positive")
		return
	}
	var in struct {
		prWriteInput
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
	repo := s.resolvePRRepo(r.Context(), in.prWriteInput, thread)
	if repo == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repo (owner/name) is required")
		return
	}
	token, source, err := s.prWriteToken(r, ws, uid, repo)
	if err != nil {
		s.writePRIdentityError(w, r, ws, repo, err)
		return
	}
	sha, err := s.github.MergePull(r.Context(), token, repo, number, in.Method)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	s.forgetAppPRCache(ws, repo)
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "github.pull_merge", "allowed", map[string]any{"repo": repo, "number": number, "via": source})
	writeJSON(w, http.StatusOK, map[string]any{"merged": true, "sha": sha, "repo": repo, "number": number})
}

// PATCH /api/github/pulls/{number} {repo|threadId|projectId, base}: retarget (restack).
func (s *Server) handleUpdateGitHubPull(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "pull request number must be positive")
		return
	}
	var in struct {
		prWriteInput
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
	repo := s.resolvePRRepo(r.Context(), in.prWriteInput, thread)
	if repo == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repo (owner/name) is required")
		return
	}
	token, _, err := s.prWriteToken(r, ws, uid, repo)
	if err != nil {
		s.writePRIdentityError(w, r, ws, repo, err)
		return
	}
	pr, err := s.github.UpdatePullBase(r.Context(), token, repo, number, strings.TrimSpace(in.Base))
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	s.forgetAppPRCache(ws, repo)
	writeJSON(w, http.StatusOK, map[string]any{"pullRequest": pr, "repo": repo})
}

func (s *Server) forgetAppPRCache(workspaceID, ownerRepo string) {
	s.prCacheMu.Lock()
	delete(s.prCache, "app\x00"+workspaceID+"\x00"+strings.ToLower(ownerRepo))
	s.prCacheMu.Unlock()
}

// --- clone with a one-shot installation token ---

// cloneWithAppToken clones repoURL on a device/devbox target with a short-lived read token for
// the one repository. The token reaches git through a credential helper that reads it from the
// process environment (never argv, the remote URL or a credential store), and the helper chain
// is reset so the target's own helpers neither store nor see it. The clone's origin stays the
// plain https URL. ok=false when the App doesn't cover the repository (plain clone instead).
func (s *Server) cloneWithAppToken(ctx context.Context, execTarget target.ExecutionTarget, workspaceID, repoURL, dest, branch string) (string, bool, error) {
	slug := githubapp.RepoSlugFromURL(repoURL)
	if slug == "" || !s.appRepoReady(ctx, workspaceID, slug) {
		return "", false, nil
	}
	tok, _, err := s.github.RepoToken(ctx, workspaceID, slug, false)
	if err != nil {
		return "", false, nil
	}
	plain := "https://github.com/" + slug + ".git"
	path, err := target.CloneRepoWithToken(ctx, execTarget, plain, dest, branch, tok.Value)
	return path, true, err
}

// cloneAuthFor is the coordinator's CloneTokenSource: a read token for the repository when the
// App covers it, else why not ("not_connected" / "no_access"), so a failed clone offers the
// right fix. Non-GitHub remotes get nothing (the device's own credentials apply).
func (s *Server) cloneAuthFor(ctx context.Context, workspaceID, repoURL string) turn.CloneAuth {
	slug := githubapp.RepoSlugFromURL(repoURL)
	if slug == "" || s.github == nil || s.db == nil || !s.github.Configured(ctx) {
		return turn.CloneAuth{}
	}
	if !s.github.HasLiveInstallations(ctx, workspaceID) {
		return turn.CloneAuth{State: "not_connected"}
	}
	if !s.appRepoReady(ctx, workspaceID, slug) {
		return turn.CloneAuth{State: "no_access"}
	}
	tok, _, err := s.github.RepoToken(ctx, workspaceID, slug, false)
	if err != nil || strings.TrimSpace(tok.Value) == "" {
		return turn.CloneAuth{State: "no_access"}
	}
	return turn.CloneAuth{State: "ok", Token: tok.Value}
}
