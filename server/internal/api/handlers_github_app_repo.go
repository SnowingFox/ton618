package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Cloud-first GitHub (TON-74): repositories, pull requests and issues are read and written on the
// server with the asking person's own GitHub account (TON-371), so neither a gh CLI nor an online
// device is needed. The gh CLI on the person's own computer stays an optional fallback.

// mountGitHubRepoRoutes registers the /api/github/* repository and pull request routes.
func (s *Server) mountGitHubRepoRoutes(api chi.Router) {
	api.Post("/github/pulls", s.handleCreateGitHubPull)
	api.Post("/github/pulls/{number}/merge", s.handleMergeGitHubPull)
	api.Patch("/github/pulls/{number}", s.handleUpdateGitHubPull)
	api.Get("/github/status", s.handleGitHubStatus)
	api.Get("/github/repos", s.handleListGitHubRepos)
	api.Get("/github/repos/{owner}/{repo}/branches", s.handleListGitHubRepoBranches)
}

// errNoRepoAccess: the person's GitHub account can't be used for the repository.
var errNoRepoAccess = errors.New("no access to the repository")

// repoAccessError is errNoRepoAccess with what is missing. gitAccessHelp's sentence is its text.
type repoAccessError struct {
	access  gitAccess
	message string
}

func (e *repoAccessError) Error() string { return e.message }
func (e *repoAccessError) Unwrap() error { return errNoRepoAccess }

// repoAccessMessage is err for the answer to r, worded for who reads it.
func (s *Server) repoAccessMessage(r *http.Request, err error) string {
	var no *repoAccessError
	if errors.As(err, &no) {
		message, _ := s.gitAccessAnswer(r, no.access)
		return message
	}
	return err.Error()
}

// repoReader is personID on GitHub, for reading ownerRepo (nobody when it is only public).
func (s *Server) repoReader(ctx context.Context, workspaceID, personID, ownerRepo string) (*githubapp.Person, error) {
	if s.github == nil || s.db == nil || ownerRepo == "" {
		return nil, errNoRepoAccess
	}
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: workspaceID, PersonID: personID, RepoURL: "https://github.com/" + ownerRepo + ".git", API: true})
	if err != nil {
		return nil, err
	}
	if a.GitHub == nil {
		msg, _ := s.gitAccessHelp(ctx, a)
		return nil, &repoAccessError{access: a, message: msg}
	}
	return a.GitHub, nil
}

// requestGitPerson is whose Git access a request uses: the person who made it, or for an agent
// the person its thread's turn works for.
func (s *Server) requestGitPerson(r *http.Request) string {
	if th, ok := s.actingThread(r); ok {
		return s.threadGitPerson(r.Context(), th)
	}
	return s.callerUserID(r)
}

// requestGitOwner is requestGitPerson also after they left the workspace: only for gitAccessFor.
func (s *Server) requestGitOwner(r *http.Request) string {
	if th, ok := s.actingThread(r); ok {
		return s.threadGitOwner(r.Context(), th)
	}
	return s.callerUserID(r)
}

// withGitPerson is the request's context, carrying whose Git access work it starts uses.
func (s *Server) withGitPerson(r *http.Request) context.Context {
	return gitperson.With(r.Context(), s.requestGitPerson(r))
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

// gitHubPRCacheKey keeps one person's list apart from everybody else's.
func gitHubPRCacheKey(workspaceID, personID, ownerRepo string) string {
	return "app\x00" + workspaceID + "\x00" + strings.ToLower(ownerRepo) + "\x00" + personID
}

// gitHubPRs lists ownerRepo's pull requests as personID (cached like the gh path).
func (s *Server) gitHubPRs(ctx context.Context, workspaceID, personID, ownerRepo string, refresh bool) ([]protocol.PullRequestInfo, error) {
	key := gitHubPRCacheKey(workspaceID, personID, ownerRepo)
	if !refresh {
		s.prCacheMu.RLock()
		if entry, ok := s.prCache[key]; ok && time.Now().Before(entry.expiresAt) {
			prs := append([]protocol.PullRequestInfo(nil), entry.prs...)
			s.prCacheMu.RUnlock()
			return prs, nil
		}
		s.prCacheMu.RUnlock()
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	who, err := s.repoReader(cctx, workspaceID, personID, ownerRepo)
	if err != nil {
		return nil, err
	}
	raw, err := who.RepoPulls(cctx, "all", 40)
	if err != nil {
		return nil, err
	}
	prs := appPRsToInfo(ownerRepo, raw)
	s.storePRCache(key, ownerRepo, prs, prCacheTTL)
	return prs, nil
}

// gitHubIssues lists ownerRepo's issues as personID.
func (s *Server) gitHubIssues(ctx context.Context, workspaceID, personID, ownerRepo, state string) ([]protocol.GitHubIssueSummary, error) {
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	who, err := s.repoReader(cctx, workspaceID, personID, ownerRepo)
	if err != nil {
		return nil, err
	}
	list, err := who.RepoIssues(cctx, state, 40)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.GitHubIssueSummary, 0, len(list))
	for _, it := range list {
		out = append(out, protocol.GitHubIssueSummary{Number: it.Number, Title: strings.TrimSpace(it.Title), URL: it.HTMLURL,
			State: it.State, Labels: it.Labels, Body: it.Body, UpdatedAt: it.UpdatedAt})
	}
	return out, nil
}

// --- pull request writes ---

// prWriter is personID on GitHub, for opening, merging or retargeting a pull request on ownerRepo.
func (s *Server) prWriter(ctx context.Context, workspaceID, personID, ownerRepo string) (gitAccess, error) {
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: workspaceID, PersonID: personID, RepoURL: "https://github.com/" + ownerRepo + ".git", Write: true, API: true})
	if err == nil && a.State != gitAccessOK {
		err = errNoRepoAccess
	}
	return a, err
}

// writePRError answers a pull request write that failed. What the person can fix gets the same answer,
// whether it is known before GitHub is asked for the write or GitHub refuses the write itself.
func (s *Server) writePRError(w http.ResponseWriter, r *http.Request, a gitAccess, err error) {
	switch {
	case errors.Is(err, errNoRepoAccess):
	case errors.Is(err, githubapp.ErrReauthorize):
		a.State = gitAccessReconnect
	case errors.Is(err, githubapp.ErrRepoUnreachable), githubapp.IsStatus(err, http.StatusForbidden):
		a.State = gitAccessReadOnly
	default:
		s.writeAppError(w, err)
		return
	}
	s.writePRAccessError(w, r, a)
}

// writePRAccessError answers a refused pull request write: who has to do what, and whether
// `ton prs create` may use gh instead, which only the person's own computer allows (it is their
// login). The code is github_app_missing in every case, since that is what older CLIs know.
func (s *Server) writePRAccessError(w http.ResponseWriter, r *http.Request, a gitAccess) {
	own := true // a person at their own CLI or browser
	if th, ok := s.actingThread(r); ok {
		tgt, terr := s.db.GetTarget(r.Context(), th.TargetID)
		own = terr == nil && s.personsOwnComputer(r.Context(), tgt, a.PersonID)
	}
	msg, _ := s.gitAccessAnswer(r, a)
	writeJSON(w, http.StatusConflict, map[string]any{"code": "github_app_missing", "error": msg, "message": msg, "hostFallback": own, "state": string(a.State)})
}

// prActor resolves who a PR write is for: the signed-in person, or for an agent the person its
// turn works for. The thread's workspace must match.
func (s *Server) prActor(r *http.Request, threadID string) (workspaceID, userID string, thread *protocol.Thread, err error) {
	workspaceID, userID = s.callerWorkspaceID(r), s.requestGitPerson(r)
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
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
	case errors.Is(err, errThreadReadOnly):
		writeReadOnly(w)
	default:
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
	}
}

// POST /api/github/pulls {repo|threadId|projectId, head, base, title, body, draft}: open a pull
// request server-side (no gh), as the person.
func (s *Server) handleCreateGitHubPull(w http.ResponseWriter, r *http.Request) {
	var in struct {
		prWriteInput
		githubapp.CreatePullInput
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ws, _, thread, err := s.prActor(r, in.ThreadID)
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
	access, err := s.prWriter(r.Context(), ws, s.requestGitOwner(r), repo)
	if err != nil {
		s.writePRError(w, r, access, err)
		return
	}
	pr, err := access.GitHub.CreatePull(r.Context(), in.CreatePullInput)
	if err != nil {
		s.writePRError(w, r, access, err)
		return
	}
	s.forgetAppPRCache(ws, repo)
	if thread != nil {
		if err := s.db.TrackPullRequest(r.Context(), ws, repo, pr.Number, pr.HTMLURL, thread.ID); err != nil {
			log.Printf("pull requests: %s", errkind.Of(err)) // its issue link still leads there
		}
	}
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "github.pull_create", "allowed", map[string]any{"repo": repo, "number": pr.Number, "via": "user:" + access.Login})
	writeJSON(w, http.StatusCreated, map[string]any{"pullRequest": pr, "repo": repo, "via": "user", "login": access.Login})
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
	ws, _, thread, err := s.prActor(r, in.ThreadID)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	repo := s.resolvePRRepo(r.Context(), in.prWriteInput, thread)
	if repo == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repo (owner/name) is required")
		return
	}
	access, err := s.prWriter(r.Context(), ws, s.requestGitOwner(r), repo)
	if err != nil {
		s.writePRError(w, r, access, err)
		return
	}
	sha, err := access.GitHub.MergePull(r.Context(), number, in.Method)
	if err != nil {
		s.writePRError(w, r, access, err)
		return
	}
	s.forgetAppPRCache(ws, repo)
	kind, actor := s.requestActor(r)
	s.github.Audit(ws, kind, actor, "github.pull_merge", "allowed", map[string]any{"repo": repo, "number": number, "via": "user:" + access.Login})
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
	ws, _, thread, err := s.prActor(r, in.ThreadID)
	if err != nil {
		s.writeAppError(w, err)
		return
	}
	repo := s.resolvePRRepo(r.Context(), in.prWriteInput, thread)
	if repo == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repo (owner/name) is required")
		return
	}
	access, err := s.prWriter(r.Context(), ws, s.requestGitOwner(r), repo)
	if err != nil {
		s.writePRError(w, r, access, err)
		return
	}
	pr, err := access.GitHub.UpdatePullBase(r.Context(), number, strings.TrimSpace(in.Base))
	if err != nil {
		s.writePRError(w, r, access, err)
		return
	}
	s.forgetAppPRCache(ws, repo)
	writeJSON(w, http.StatusOK, map[string]any{"pullRequest": pr, "repo": repo})
}

func (s *Server) forgetAppPRCache(workspaceID, ownerRepo string) {
	prefix := gitHubPRCacheKey(workspaceID, "", ownerRepo)
	s.prCacheMu.Lock()
	for k := range s.prCache {
		if strings.HasPrefix(k, prefix) {
			delete(s.prCache, k)
		}
	}
	s.prCacheMu.Unlock()
}
