package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

// cloudProjectRepo checks the repository of a new project without a computer, and puts its https address and its default
// branch into repoURL and branch. clone: threads clone it from there, else the project may also be for a device's own login.
// ok is false when the answer is written already.
func (s *Server) cloudProjectRepo(w http.ResponseWriter, r *http.Request, workspaceID string, clone bool, repoURL, branch *string) (ok bool) {
	ctx, reg := r.Context(), s.gitHostRegistry()
	ref, err := githost.ParseURL(githost.Address(*repoURL))
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid git repository URL")
		return false
	}
	if !reg.Knows(ref) {
		writeError(w, http.StatusBadRequest, "validation_error", cloudProjectNeeds(reg))
		return false
	}
	// An explicit ssh address stays for the checkouts of devices.
	https := clone || ref.Scheme == "https"
	auth := s.hostAuth(r, workspaceID, s.requestGitPerson(r), false)
	if !reg.Can(ref).CheckFirst {
		if https {
			*repoURL = ref.HTTPSURL
		}
		s.askAboutNewRepo(r, ref, auth, https, repoURL, branch)
		return true
	}
	access, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: workspaceID, PersonID: s.requestGitPerson(r), RepoURL: ref.HTTPSURL, API: true})
	about := reg.About(ref)
	if err == nil && access.Usable() {
		_, host, herr := reg.Resolve(ctx, ref.HTTPSURL, auth)
		if herr != nil {
			return true
		}
		if info, err := host.RepoInfo(ctx, ref, auth.As(access)); err == nil {
			if https {
				*repoURL = firstNonEmpty(info.CloneURL, ref.HTTPSURL)
			}
			*branch = firstNonEmpty(*branch, strings.TrimSpace(info.DefaultBranch))
		}
		return true
	}
	switch {
	case !clone:
	case errors.Is(err, githost.ErrInvalidURL):
		writeError(w, http.StatusBadRequest, "validation_error", "invalid git repository URL")
		return false
	case err != nil:
		writeError(w, http.StatusBadGateway, about.CodeFailed(), gitHostProblem(about.Name, err))
		return false
	case access.State != gitAccessNotConfigured:
		msg, _ := s.gitAccessAnswer(r, access)
		writeError(w, http.StatusConflict, about.CodeRefused(access.State), msg)
		return false
	}
	return true
}

// askAboutNewRepo takes the default branch, and how the host spells the address, from a host that is only asked (CheckFirst). It
// says nothing when the host doesn't: the project is made anyway, and its first thread says what is missing.
func (s *Server) askAboutNewRepo(r *http.Request, ref githost.RepoRef, auth githost.AuthContext, https bool, repoURL, branch *string) {
	release, _, _, ok := s.getProbeLimiter().acquire("user:" + s.callerUserID(r))
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), projectGitCheckTimeout)
	defer cancel()
	reg := s.gitHostRegistry()
	ref, host, err := reg.Resolve(ctx, ref.HTTPSURL, auth)
	if err != nil {
		return
	}
	info, err := host.RepoInfo(ctx, ref, auth)
	if err != nil {
		return
	}
	// The person's own login, so that nothing of it can come back in an answer.
	login, _, _ := reg.Login(ctx, auth, ref)
	if https && !githost.ContainsCredentialEncoding(info.CloneURL, login.Username, login.Secret) && githost.SameRepository(info.CloneURL, ref.HTTPSURL) {
		if spelled, err := githost.ParseURL(info.CloneURL); err == nil && spelled.Scheme == "https" {
			*repoURL = spelled.HTTPSURL
		}
	}
	*branch = firstNonEmpty(*branch, githost.SanitizeBranchRef(info.DefaultBranch, login.Username, login.Secret))
}
