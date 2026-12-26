package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Pull requests and merge requests are written in one way for every Git host (TON-505), as the person they are for.
// /api/github/pulls and /api/git-hosts/pulls are two names for it: clients know both.

// changeRequestTarget names the repository, in the order in which it counts: an address, a project, a thread's project.
type changeRequestTarget struct {
	RepoURL  string `json:"repoUrl"`
	Repo     string `json:"repo"` // owner/name on GitHub, or a full address
	ThreadID string `json:"threadId"`
	Project  string `json:"projectId"`
}

// repoOfRequest is the address of the repository, "" when there is none for the caller. An agent gets only the one of its
// thread's project, whatever it names.
func (s *Server) repoOfRequest(ctx context.Context, in changeRequestTarget, thread *protocol.Thread) string {
	p := auth.FromContext(ctx)
	agent, named := p.Kind == auth.PrincipalTurn && thread != nil, githost.Address(firstNonEmpty(in.RepoURL, in.Repo))
	if named != "" && !agent {
		return named
	}
	pid := strings.TrimSpace(in.Project)
	if thread != nil && (agent || pid == "") {
		pid = thread.ProjectID
	}
	own := ""
	if pid != "" && s.db != nil {
		// TON-104: only a project in the caller's workspace names the repository.
		if got, err := s.db.GetProject(ctx, pid); err == nil && s.canAccessProject(p, got) {
			own = strings.TrimSpace(got.RepoURL)
		}
	}
	if named != "" && !githost.SameRepository(named, own) {
		return ""
	}
	return own
}

// changeRequestWrite is one write, with everything that is known about it.
type changeRequestWrite struct {
	workspaceID string
	thread      *protocol.Thread
	auth        githost.AuthContext
	ref         githost.RepoRef
	host        githost.Provider
	access      gitAccess
}

// openChangeRequestWrite finds the repository and the person's access to it. ok is false when the answer is written already.
func (s *Server) openChangeRequestWrite(w http.ResponseWriter, r *http.Request, in changeRequestTarget) (out changeRequestWrite, ok bool) {
	ctx := r.Context()
	ws, person, thread, err := s.prActor(r, in.ThreadID)
	switch {
	case errors.Is(err, errThreadReadOnly):
		writeReadOnly(w)
		return out, false
	case err != nil:
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return out, false
	}
	repoURL := s.repoOfRequest(ctx, in, thread)
	if repoURL == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repoUrl, or a thread or project with a Git address, is required")
		return out, false
	}
	owner := s.requestGitOwner(r)
	out = changeRequestWrite{workspaceID: ws, thread: thread, auth: s.hostAuth(r, ws, person, true)}
	if out.ref, out.host, err = s.gitHostRegistry().Resolve(ctx, repoURL, out.auth); err != nil {
		s.writeHostError(w, r, out.ref, err)
		return out, false
	}
	out.access, err = s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: ws, PersonID: owner, RepoURL: repoURL, Write: true, API: true})
	if left := person == "" && owner != ""; err == nil && (left || out.access.State != gitAccessOK) {
		if left {
			out.access.State, out.access.PersonID = gitAccessPersonLeft, owner
		}
		err = &githost.AccessError{Access: out.access}
	}
	if err != nil {
		s.writeHostError(w, r, out.ref, err)
		return out, false
	}
	out.auth = out.auth.As(out.access)
	return out, true
}

// hostAuth names the person of a request to a Git host.
func (s *Server) hostAuth(r *http.Request, workspaceID, person string, write bool) githost.AuthContext {
	return githost.AuthContext{WorkspaceID: workspaceID, ActingUserID: person, Confirmed: person != "" && person == s.causedBy(r), Write: write, AllowAnonymous: !write}
}

// changeRequestWritten records a write that worked.
func (s *Server) changeRequestWritten(r *http.Request, x changeRequestWrite, what string, number int) {
	s.forgetPullLists(x.workspaceID, x.ref)
	if what == "" {
		return
	}
	kind, actor := s.requestActor(r)
	s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: x.workspaceID, ActorKind: kind, ActorID: actor,
		Action: firstNonEmpty(x.access.About.Audit, "githost.change_request") + "_" + what, Resource: string(x.ref.HostKind) + ":" + x.ref.NormalizedRemote(), Outcome: "allowed",
		Detail: map[string]any{"host": x.ref.Host, "repo": x.ref.RepoPath, "number": number, "via": "user:" + x.access.Login}})
}

// POST /api/github/pulls, /api/git-hosts/pulls {repo|repoUrl|threadId|projectId, head, base, title, body, draft}: open a
// pull request or merge request on the server, as the person.
func (s *Server) handleCreateChangeRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		changeRequestTarget
		githost.CreateCRInput
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	x, ok := s.openChangeRequestWrite(w, r, in.changeRequestTarget)
	if !ok {
		return
	}
	if in.Head == "" && x.thread != nil {
		in.Head = x.thread.Branch
	}
	cr, err := x.host.CreateChangeRequest(r.Context(), x.ref, x.auth, in.CreateCRInput)
	if err != nil {
		s.writeHostError(w, r, x.ref, err)
		return
	}
	if x.thread != nil && s.gitHostRegistry().Can(x.ref).WatchPulls {
		if err := s.db.TrackPullRequest(r.Context(), x.workspaceID, x.ref.RepoPath, cr.Number, cr.HTMLURL, x.thread.ID); err != nil {
			log.Printf("pull requests: %s", errkind.Of(err)) // its issue link still leads there
		}
	}
	s.changeRequestWritten(r, x, "create", cr.Number)
	via := "user"
	if x.access.About.Tokens {
		via = string(x.ref.HostKind)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"pullRequest": cr, "repo": x.ref.RepoPath, "host": x.ref.Host, "hostKind": x.ref.HostKind, "via": via, "login": x.access.Login})
}

func changeRequestNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "pull request number must be positive")
		return 0, false
	}
	return number, true
}

// POST …/pulls/{number}/merge {repo|repoUrl|threadId|projectId, method}.
func (s *Server) handleMergeChangeRequest(w http.ResponseWriter, r *http.Request) {
	number, ok := changeRequestNumber(w, r)
	if !ok {
		return
	}
	var in struct {
		changeRequestTarget
		Method string `json:"method"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	x, ok := s.openChangeRequestWrite(w, r, in.changeRequestTarget)
	if !ok {
		return
	}
	sha, err := x.host.MergeChangeRequest(r.Context(), x.ref, x.auth, number, in.Method)
	if err != nil {
		s.writeHostError(w, r, x.ref, err)
		return
	}
	s.changeRequestWritten(r, x, "merge", number)
	writeJSON(w, http.StatusOK, map[string]any{"merged": true, "sha": sha, "repo": x.ref.RepoPath, "host": x.ref.Host, "number": number})
}

// PATCH …/pulls/{number} {repo|repoUrl|threadId|projectId, base}: retarget (restack).
func (s *Server) handleUpdateChangeRequest(w http.ResponseWriter, r *http.Request) {
	number, ok := changeRequestNumber(w, r)
	if !ok {
		return
	}
	var in struct {
		changeRequestTarget
		Base string `json:"base"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.Base) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "base is required")
		return
	}
	x, ok := s.openChangeRequestWrite(w, r, in.changeRequestTarget)
	if !ok {
		return
	}
	cr, err := x.host.UpdateChangeRequestBase(r.Context(), x.ref, x.auth, number, strings.TrimSpace(in.Base))
	if err != nil {
		s.writeHostError(w, r, x.ref, err)
		return
	}
	s.changeRequestWritten(r, x, "", number)
	writeJSON(w, http.StatusOK, map[string]any{"pullRequest": cr, "repo": x.ref.RepoPath, "host": x.ref.Host})
}

// writeAccessRefused answers a request that a person's access doesn't allow: who has to do what, and whether the host's own
// program may be used instead, which only the person's own computer allows (it is their login).
func (s *Server) writeAccessRefused(w http.ResponseWriter, r *http.Request, a gitAccess) {
	if a.About.Name == "" {
		a.About = s.gitHostRegistry().About(a.Ref)
	}
	own := s.gitHostRegistry().Can(a.Ref).LocalCLI
	if th, ok := s.actingThread(r); ok && own {
		tgt, err := s.db.GetTarget(r.Context(), th.TargetID)
		own = err == nil && s.personsOwnComputer(r.Context(), tgt, a.PersonID)
	}
	msg, _ := s.gitAccessAnswer(r, a)
	writeJSON(w, http.StatusConflict, map[string]any{"code": a.About.CodeRefused(a.State), "error": msg, "message": msg, "hostFallback": own, "state": string(a.State)})
}

// writeHostError answers a request to the host of ref that failed.
func (s *Server) writeHostError(w http.ResponseWriter, r *http.Request, ref githost.RepoRef, err error) {
	var denied *githost.AccessError
	if errors.As(err, &denied) {
		s.writeAccessRefused(w, r, denied.Access)
		return
	}
	writeHostFailure(w, s.gitHostRegistry().About(ref), err)
}

// writeGitHostError is writeHostError for a host that people save a token for.
func (s *Server) writeGitHostError(w http.ResponseWriter, err error) {
	about, _ := githost.AboutAddress("")
	writeHostFailure(w, about, err)
}

func writeHostFailure(w http.ResponseWriter, about githost.Integration, err error) {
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
		writeBlockedHost(w, err)
	case errors.Is(err, githost.ErrSandboxTokenNotAllowed):
		writeError(w, http.StatusForbidden, "sandbox_token_disallowed", githost.ErrSandboxTokenNotAllowed.Error())
	case errors.Is(err, githost.ErrAuthRequired):
		writeError(w, http.StatusConflict, about.Code(gitAccessNotConnected), "no saved git host token for this host; connect your own account in "+about.Page)
	case errors.Is(err, githost.ErrHostUnsupported):
		writeError(w, http.StatusUnprocessableEntity, "git_host_unsupported", "this git host does not support that operation")
	case errors.Is(err, githost.ErrNotConfigured):
		writeError(w, http.StatusConflict, about.Code(gitAccessNotConfigured), about.Name+" isn't set up on this server")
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
		message := "the request to " + about.Name + " failed"
		if githubapp.IsGitHubError(err) || errors.Is(err, errNoGitHubToken) {
			message = githubErrorMessage(err)
		}
		writeError(w, http.StatusBadGateway, about.CodeFailed(), message)
	}
}

func writeBlockedHost(w http.ResponseWriter, err error) {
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
	writeJSON(w, http.StatusBadRequest, map[string]any{"code": "blocked_host", "error": msg, "message": msg, "reason": reason, "allowlistEligible": eligible})
}
