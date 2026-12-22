package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A project's Git address (projects.repo_url) is what a cloud sandbox clones (TON-368). It is saved
// only when a person creates the project or changes the address, and only when the cloud could clone
// it with that person's own account (gitAccessFor).

// projectGitCheckTimeout bounds one check: creating a project waits for it.
var projectGitCheckTimeout = 10 * time.Second

// maxProbeQueueWait is the longest wait, in seconds, the limiter names for a check that only has to
// queue behind others. A longer one means that the person's checks for this minute are used up.
const maxProbeQueueWait = 2

// canEditProjectGitAddress is the one rule for changing a project's Git address. It decides what
// everybody's cloud threads clone, so it follows the project's other shared settings
// (projectSharedConfigChanged): workspace admins, or the one person who sees the project.
func (s *Server) canEditProjectGitAddress(p auth.Principal, proj protocol.Project) bool {
	return s.canDecideForProject(p, proj)
}

// checkProjectGitAddress reports whether the cloud could clone repoURL for the person who asks.
// address is the form to save, "" when it couldn't. It is always the https one: a sandbox has no
// SSH key, and the app keeps SSH addresses on devices.
func (s *Server) checkProjectGitAddress(r *http.Request, workspaceID, repoURL string) (address string, check protocol.ProjectGitCheck) {
	ref, err := githost.ParseURL(repoURL)
	if err != nil || target.ValidateRepoURL(repoURL) != nil {
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNotCloneable, Message: "The folder's Git remote is not an https or SSH address, so the cloud can't clone it"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), projectGitCheckTimeout)
	defer cancel()
	for {
		release, wait, _, ok := s.getProbeLimiter().acquire("user:" + s.callerUserID(r))
		if ok {
			defer release()
			break
		}
		// Another tab's check ends in a moment. A project must not lose its address to that.
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			wait = maxProbeQueueWait + 1
		}
		if wait > maxProbeQueueWait {
			return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: "Too many repository checks at once. Try again in a minute"}
		}
	}
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: workspaceID, PersonID: s.requestGitOwner(r), RepoURL: repoURL, Shared: true, API: true})
	switch {
	case err != nil:
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: gitHostProblem(ref.Host, err)}
	case !a.usable():
		message, fix := s.gitAccessHelp(r.Context(), a)
		if fix == protocol.CheckoutFixRetry {
			fix = ""
		}
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoAccess, Message: message, Fix: fix}
	}
	check = protocol.ProjectGitCheck{OK: true, Status: protocol.GitCheckOK, Message: "The cloud can clone it with your account"}
	if a.State == gitAccessPublic {
		check.Message = "It is public, so the cloud can clone it"
	}
	return ref.HTTPSURL, check
}

// folderOrigin reads the origin of the Git folder at path, without credentials ("" = it has none).
// An error means the device didn't answer.
func folderOrigin(ctx context.Context, exec target.ExecutionTarget, path string) (string, error) {
	if exec == nil {
		return "", errDeviceOffline
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := exec.ExecOnce(cctx, target.ExecRequest{
		Command: `p=` + target.ShellPathExpr(path) + `; git -C "$p" remote get-url origin 2>/dev/null || true`,
		Shell:   true,
		Timeout: 5 * time.Second,
	})
	if err == nil && (res == nil || res.ExitCode != 0) {
		err = errors.New("the device did not answer")
	}
	if err != nil {
		return "", err
	}
	return target.SanitizeRemoteURL(strings.TrimSpace(res.Stdout)), nil
}

// checkFolderOrigin is checkProjectGitAddress for the origin of a folder. origin is what to show.
func (s *Server) checkFolderOrigin(r *http.Request, workspaceID string, exec target.ExecutionTarget, path string) (address, origin string, check protocol.ProjectGitCheck) {
	origin, err := folderOrigin(r.Context(), exec, path)
	switch {
	case err != nil:
		return "", "", protocol.ProjectGitCheck{Status: protocol.GitCheckDeviceOffline, Message: "The folder's device didn't answer, so its Git remote is unknown"}
	case origin == "":
		return "", "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoRemote, Message: "The folder has no Git remote, so the cloud has nothing to clone"}
	}
	address, check = s.checkProjectGitAddress(r, workspaceID, origin)
	return address, httpsAddress(origin), check
}

// httpsAddress is the https form of a Git address, "" when it has none.
func httpsAddress(address string) string {
	ref, err := githost.ParseURL(address)
	if err != nil {
		return ""
	}
	return ref.HTTPSURL
}

// gitAddressChange is a checked change of a project's address; set is false when there is none.
type gitAddressChange struct {
	set     bool
	address string
	check   *protocol.ProjectGitCheck
}

// checkGitAddressChange checks what PATCH /api/projects/{id} {repoUrl} asks for (nil = nothing), and
// answers the request itself (ok = false) when it can't be done. It writes nothing.
func (s *Server) checkGitAddressChange(w http.ResponseWriter, r *http.Request, proj protocol.Project, requested *string) (change gitAddressChange, ok bool) {
	if requested == nil || strings.TrimSpace(*requested) == strings.TrimSpace(proj.RepoURL) {
		return change, true
	}
	next, p := strings.TrimSpace(*requested), auth.FromContext(r.Context())
	if !s.canEditProjectGitAddress(p, proj) {
		s.auditDenied(r, p, "git address of project "+proj.ID)
		writeError(w, http.StatusForbidden, "admin_only", adminOnlyMessage)
		return change, false
	}
	if next == "" {
		if isCloudProject(proj) {
			writeError(w, http.StatusBadRequest, "validation_error", "this project has no folder on a device, so it needs its Git address")
			return change, false
		}
		return gitAddressChange{set: true}, true
	}
	if err := target.ValidateRepoURL(next); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return change, false
	}
	address, check := s.checkProjectGitAddress(r, proj.WorkspaceID, next)
	if !check.OK {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"code": "git_address_unusable", "error": check.Message, "message": check.Message, "gitCheck": check})
		return change, false
	}
	return gitAddressChange{set: true, address: address, check: &check}, true
}

// finishGitAddressChange is what follows once a change is saved. The old repository's cloud snapshots
// go when this was its last project (TON-212). Its setup scripts stay with it, and the check says so.
func (s *Server) finishGitAddressChange(ctx context.Context, proj *protocol.Project, old string, change gitAddressChange) {
	if !change.set {
		return
	}
	if s.cloud != nil {
		s.cloud.DeleteReleasedSnapshots()
	}
	proj.GitCheck = change.check
	if old == "" || envs.RepoKey(old) == envs.RepoKey(change.address) {
		return
	}
	env, err := s.db.GetEnvironmentByProject(ctx, proj.ID)
	if err != nil {
		return // nobody opened its environment, so there is no script
	}
	for _, repo := range env.Spec.Repositories {
		if envs.RepoKey(repo.URL) != envs.RepoKey(old) || (repo.Scripts.Initialize == "" && repo.Scripts.Refresh == "") {
			continue
		}
		name := firstNonEmpty(protocol.RepoFullPath(old), old)
		if change.address != "" {
			proj.GitCheck.Note = fmt.Sprintf("The setup script stays with %s. Add one for the new address under Dev environment", name)
			return
		}
		proj.GitCheck = &protocol.ProjectGitCheck{Status: protocol.GitCheckNoRemote, Message: "The project has no Git address, so the cloud has nothing to clone",
			Note: fmt.Sprintf("The setup script is kept for %s. It runs only where that repository is checked out", name)}
		return
	}
}

// GET /api/projects/{id}/git-address: the saved address, whether the cloud can clone it for the
// caller, and the folder's origin when that is another repository. Reading changes nothing.
func (s *Server) handleGetProjectGitAddress(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	out := protocol.ProjectGitAddress{Address: strings.TrimSpace(proj.RepoURL), CanEdit: s.canEditProjectGitAddress(auth.FromContext(r.Context()), proj)}
	_, exec, _ := s.resolveProjectTarget(r.Context(), proj.ID) // nil: offline, or not the caller's to use
	if out.Address == "" {
		_, out.Detected, out.Check = s.checkFolderOrigin(r, proj.WorkspaceID, exec, proj.Cwd)
		writeJSON(w, http.StatusOK, out)
		return
	}
	_, out.Check = s.checkProjectGitAddress(r, proj.WorkspaceID, out.Address)
	if origin, err := folderOrigin(r.Context(), exec, proj.Cwd); err == nil && !strings.EqualFold(httpsAddress(origin), httpsAddress(out.Address)) {
		out.Detected = httpsAddress(origin)
	}
	writeJSON(w, http.StatusOK, out)
}
