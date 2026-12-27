package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Cloud-first GitHub (TON-74): repositories, pull requests and issues are read and written on the
// server with the asking person's own GitHub account (TON-371), so neither a gh CLI nor an online
// device is needed. The gh CLI on the person's own computer stays an optional fallback.

// mountGitHubRepoRoutes registers the /api/github/* repository and pull request routes.
func (s *Server) mountGitHubRepoRoutes(api chi.Router) {
	api.Post("/github/pulls", s.handleCreateChangeRequest)
	api.Post("/github/pulls/{number}/merge", s.handleMergeChangeRequest)
	api.Patch("/github/pulls/{number}", s.handleUpdateChangeRequest)
	api.Get("/github/status", s.withGitHub(s.handleGitHubStatus))
	api.Get("/github/repos", s.withGitHub(s.handleListGitHubRepos))
	api.Get("/github/repos/{owner}/{repo}/branches", s.withGitHub(s.handleListGitHubRepoBranches))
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
	if s.github == nil || s.db == nil || ownerRepo == "" || !s.hasGitHub() {
		return nil, errNoRepoAccess
	}
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: workspaceID, PersonID: personID, RepoURL: githost.Address(ownerRepo), API: true})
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

// projectRepoSlug is the project's GitHub "owner/name" from its repo URL ("" when none, or on a server without GitHub).
func (s *Server) projectRepoSlug(proj protocol.Project) string {
	if !s.hasGitHub() {
		return ""
	}
	return githubapp.RepoSlugFromURL(proj.RepoURL)
}

// isCloudProject: a project with no device target (its repo lives on cloud machines only).
func isCloudProject(proj protocol.Project) bool {
	return strings.TrimSpace(proj.TargetID) == ""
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
