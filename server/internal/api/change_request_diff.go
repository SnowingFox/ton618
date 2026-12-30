package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A pull request with its diff and its checks, read on the server (TON-631): a captain reviews what its crew made without a
// checkout and without the host's own program. Two things have to be true. The repository belongs to a project of the asking
// captain and its crew (for a person: to a project they see), and the person behind the request can read it with their own account.

const (
	changeRequestReadTime = 30 * time.Second
	// maxDiffBytes is for the text of all files in one answer. A file asked for by its name comes whole.
	maxDiffBytes = 2 << 20
	// noPatchLeftOut is githost.ChangedFile.NoPatch for a file past maxDiffBytes.
	noPatchLeftOut = "left_out"
)

// diffRepoError says why no repository was chosen, for the caller.
type diffRepoError struct {
	status        int
	code, message string
}

func (e *diffRepoError) Error() string { return e.message }

// notInProjects is the answer for every repository outside the caller's projects, whether there is one or not. No host is asked.
var notInProjects = &diffRepoError{http.StatusNotFound, "not_found", "that repository isn't one of the projects you work with here"}

// diffProjects are the projects whose pull requests the caller may read. agent is the thread that asks, nil for a person.
func (s *Server) diffProjects(r *http.Request) (projects []protocol.Project, agent *protocol.Thread, err error) {
	ctx, p := r.Context(), auth.FromContext(r.Context())
	if !s.isAgentRequest(r) {
		all, err := s.db.ListProjects(ctx, s.callerWorkspaceID(r), true)
		return s.visibleProjects(p, all), nil, err
	}
	th, ok := s.steerAgentThread(r)
	if !ok || !s.inCallerWorkspace(p, th.WorkspaceID) {
		return nil, nil, &diffRepoError{http.StatusNotFound, "not_found", "thread not found"}
	}
	ids, err := s.db.TeamProjectIDs(ctx, th.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		proj, err := s.db.GetProject(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		projects = append(projects, proj)
	}
	return s.visibleProjects(p, projects), &th, nil
}

// diffRepository chooses the repository: the one that is named, by address or by project, or the only one it can be. A captain
// whose crew works on several has to say which: the same number is another pull request in each.
func diffRepository(projects []protocol.Project, agent *protocol.Thread, named, projectID string) (string, error) {
	if named = strings.TrimSpace(named); named != "" || projectID != "" {
		byName := ""
		for _, p := range projects {
			ref, err := githost.ParseURL(p.RepoURL)
			if err != nil || projectID != "" && p.ID != projectID {
				continue
			}
			if named == "" || githost.SameRepository(githost.Address(named), p.RepoURL) {
				return p.RepoURL, nil
			}
			if byName == "" && strings.EqualFold(named, ref.RepoPath) { // owner/name on another host than GitHub
				byName = p.RepoURL
			}
		}
		if byName != "" {
			return byName, nil
		}
		return "", notInProjects
	}
	for _, p := range projects { // its own first: another project of the team can have the same repository
		if _, err := githost.ParseURL(p.RepoURL); err == nil && agent != nil && !agent.IsCaptain && p.ID == agent.ProjectID {
			return p.RepoURL, nil
		}
	}
	var addresses, names []string
	for _, p := range oncePerRepository(projects) {
		ref, err := githost.ParseURL(p.RepoURL)
		if err != nil { // a folder on a computer
			continue
		}
		addresses, names = append(addresses, p.RepoURL), append(names, ref.RepoPath)
	}
	switch {
	case len(addresses) == 1:
		return addresses[0], nil
	case len(addresses) == 0:
		return "", &diffRepoError{http.StatusBadRequest, "validation_error", "no project here has a Git address"}
	case agent == nil:
		return "", &diffRepoError{http.StatusBadRequest, "validation_error", "say which repository: the address of the pull request, or a project"}
	}
	return "", &diffRepoError{http.StatusBadRequest, "which_repository", "say which repository: the address of the pull request, or <owner>/<name>#<number>. Yours are " + strings.Join(names, ", ")}
}

// grantsLetRead: grants can forbid an agent a repository that its person can read.
func (s *Server) grantsLetRead(ctx context.Context, th protocol.Thread, ref githost.RepoRef) error {
	if s.grants == nil || !s.gitHostRegistry().Can(ref).AppGrants {
		return nil
	}
	err := s.grants.Check(ctx, grants.Request{WorkspaceID: th.WorkspaceID, Connector: grants.ConnectorGitHub, Resource: "repo:" + ref.RepoPath,
		Action: grants.ActionRead, Purpose: grants.PurposeGitCredential,
		Principals: []grants.PrincipalRef{{Type: grants.PrincipalThread, ID: th.ID}, {Type: grants.PrincipalWorkspace, ID: th.WorkspaceID}}})
	if errors.Is(err, grants.ErrDenied) {
		return &diffRepoError{http.StatusForbidden, "grant_denied", "this workspace doesn't let the thread read " + ref.RepoPath}
	}
	if errors.Is(err, grants.ErrNoAccount) { // the person's own account is used, not one of the workspace
		return nil
	}
	return err
}

// readChangeRequest reads one pull request for whoever asks.
func (s *Server) readChangeRequest(ctx context.Context, r *http.Request, number int) (ref githost.RepoRef, out githost.ChangeRequestDiff, err error) {
	projects, agent, err := s.diffProjects(r)
	if err != nil {
		return ref, out, err
	}
	q := r.URL.Query()
	address, err := diffRepository(projects, agent, q.Get("repo"), strings.TrimSpace(q.Get("projectId")))
	if err != nil {
		return ref, out, err
	}
	ws, person := s.callerWorkspaceID(r), s.requestGitPerson(r)
	as := s.hostAuth(r, ws, person, false)
	ref, provider, err := s.gitHostRegistry().Resolve(ctx, address, as)
	if err != nil {
		return ref, out, err
	}
	host, ok := provider.(githost.DiffProvider)
	if !ok {
		return ref, out, githost.ErrHostUnsupported
	}
	if agent != nil {
		if err := s.grantsLetRead(ctx, *agent, ref); err != nil {
			return ref, out, err
		}
	}
	access, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: ws, PersonID: s.requestGitOwner(r), RepoURL: address, API: true})
	if err != nil {
		return ref, out, err
	}
	if person == "" && access.State == gitAccessOK { // nobody's request never uses somebody's account
		access.State = gitAccessNotConnected
	}
	if !access.Usable() {
		return ref, out, &githost.AccessError{Access: access}
	}
	out, err = host.ReadChangeRequest(ctx, ref, as.As(access), number)
	return ref, out, err
}

// limitPatches keeps what was asked for: no text at all, one file, or all files up to maxDiffBytes.
func limitPatches(files []githost.ChangedFile, statOnly bool, file string) {
	left := maxDiffBytes
	for i := range files {
		f := &files[i]
		switch {
		case statOnly, file != "" && f.Path != file && f.OldPath != file:
			f.Patch = ""
		case file != "" || f.Patch == "":
		case len(f.Patch) > left:
			f.Patch, f.NoPatch = "", noPatchLeftOut
		default:
			left -= len(f.Patch)
		}
	}
}

// GET /api/git-hosts/pulls/{number}?repo=&projectId=&stat=1&file=: a pull request with the files it changes, their diffs and its
// checks. It writes nothing, and works for closed and merged ones too. A diff is code, so an API key gets the answer that it gets
// for the files of a project. Agents ask with the token of their turn, people with their sign-in.
func (s *Server) handleReadChangeRequest(w http.ResponseWriter, r *http.Request) {
	if auth.FromContext(r.Context()).APIKeyID != "" {
		writeError(w, http.StatusForbidden, "forbidden", appOnlyMessage)
		return
	}
	number, ok := changeRequestNumber(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), changeRequestReadTime)
	defer cancel()
	ref, out, err := s.readChangeRequest(ctx, r, number)
	var no *diffRepoError
	switch {
	case errors.As(err, &no):
		writeError(w, no.status, no.code, no.message)
		return
	case errors.Is(err, githost.ErrNoSuchChangeRequest):
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("%s has no pull request #%d", ref.RepoPath, number))
		return
	case err != nil && ref.Host == "": // before any host was asked
		handleDBError(w, err, "not found")
		return
	case err != nil:
		s.writeHostError(w, r, ref, err)
		return
	}
	q := r.URL.Query()
	limitPatches(out.Files, q.Get("stat") == "1", strings.TrimSpace(q.Get("file")))
	if out.Files == nil {
		out.Files = []githost.ChangedFile{}
	}
	if out.Checks == nil {
		out.Checks = []githost.Check{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pullRequest": out.ChangeRequest, "repo": ref.RepoPath, "host": ref.Host, "hostKind": ref.HostKind,
		"files": out.Files, "fileCount": out.FileCount, "checks": out.Checks, "checksUnknown": out.ChecksUnknown})
}
