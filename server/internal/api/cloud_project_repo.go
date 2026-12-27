package api

import (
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
		found, host, err := reg.Resolve(ctx, *repoURL, auth)
		switch {
		case err == nil:
			if https {
				*repoURL = found.HTTPSURL
			}
			s.enrichProjectMetadata(ctx, r, found, host, auth, https, repoURL, branch)
		case clone:
			writeError(w, http.StatusBadRequest, "validation_error", cloudProjectNeeds(reg))
			return false
		case ref.Scheme == "https":
			*repoURL = ref.HTTPSURL
		}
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
