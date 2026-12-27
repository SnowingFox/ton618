package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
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
	ctx, cancel := context.WithTimeout(r.Context(), projectGitCheckTimeout)
	defer cancel()
	release, busy := s.waitForGitCheck(ctx, r)
	if busy != nil {
		return "", *busy
	}
	defer release()
	return s.askAboutGitAddress(ctx, r, workspaceID, repoURL)
}

// waitForGitCheck waits for the person's turn to ask Git hosts something. One turn is for everything
// they asked with one click. busy says that it didn't come.
func (s *Server) waitForGitCheck(ctx context.Context, r *http.Request) (release func(), busy *protocol.ProjectGitCheck) {
	for {
		release, wait, _, ok := s.getProbeLimiter().acquire("user:" + s.callerUserID(r))
		if ok {
			return release, nil
		}
		// Another tab's check ends in a moment. A project must not lose its address to that.
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			wait = maxProbeQueueWait + 1
		}
		if wait > maxProbeQueueWait {
			return nil, &protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: "Too many repository checks at once. Try again in a minute"}
		}
	}
}

// askAboutGitAddress is checkProjectGitAddress when the person's turn has come.
func (s *Server) askAboutGitAddress(ctx context.Context, r *http.Request, workspaceID, repoURL string) (address string, check protocol.ProjectGitCheck) {
	ref, err := githost.ParseURL(repoURL)
	if err != nil || target.ValidateRepoURL(repoURL) != nil {
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNotCloneable, Message: "The folder's Git remote is not an https or SSH address, so the cloud can't clone it"}
	}
	if !s.onProvider(repoURL) {
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNotCloneable, Message: s.notOnProvider(ref)}
	}
	a, err := s.gitAccessFor(auth.WithCauseOf(ctx, s.cause(r)), gitAccessRequest{WorkspaceID: workspaceID, PersonID: s.requestGitOwner(r), RepoURL: repoURL, Shared: true, API: true})
	switch {
	case err != nil:
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: gitHostProblem(ref.Host, err)}
	case !a.Usable():
		message, fix := s.gitAccessAnswer(r, a)
		if fix == protocol.CheckoutFixRetry {
			fix = ""
		}
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoAccess, Message: message, Fix: fix, FixButton: a.ButtonFor(fix), Address: ref.HTTPSURL}
	}
	check = protocol.ProjectGitCheck{OK: true, Status: protocol.GitCheckOK, Message: "The cloud can clone it with your account"}
	if a.State == gitAccessPublic {
		check.Message = "It is public, so the cloud can clone it"
	}
	return ref.HTTPSURL, check
}

// folderOrigin reads the origin of the Git folder at path, without credentials ("" = it has none).
// It has to be the folder's own: Git also answers for a plain folder inside a repository, but that
// address belongs to the repository around it. An error means the device didn't answer.
func folderOrigin(ctx context.Context, exec target.ExecutionTarget, path string) (string, error) {
	if exec == nil {
		return "", errDeviceOffline
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := exec.ExecOnce(cctx, target.ExecRequest{
		Command: target.RemoteAddressShellFn + `p=` + target.ShellPathExpr(path) + `; [ -n "$(git -C "$p" rev-parse --show-prefix 2>/dev/null)" ] || remote_address "$p" origin`,
		Shell:   true,
		Timeout: 5 * time.Second,
	})
	if err == nil && (res == nil || res.ExitCode != 0) {
		err = errors.New("the device did not answer")
	}
	if err != nil {
		return "", err
	}
	return target.SanitizeRemoteURL(target.ParseRemoteAddress(res.Stdout)), nil
}

// folderToCheck is a folder on a device. address, when given, counts instead of its origin. name is
// how the reason names it when the project has several folders.
type folderToCheck struct{ path, address, name string }

// maxFolderChecks is how many folders of one project are asked about at the same time.
const maxFolderChecks = 4

// checkFolders is the one decision about the folders of a project, for the dialog and for creating it
// (TON-369): only when the cloud can clone every one of them with the person's account the project can
// be everybody's. addresses are the folders' own then, in their order, else nil.
func (s *Server) checkFolders(r *http.Request, workspaceID string, exec target.ExecutionTarget, folders []folderToCheck) (addresses []string, out protocol.ProjectFolderCheck) {
	type answer struct {
		address, origin string
		check           protocol.ProjectGitCheck
	}
	answers := make([]answer, len(folders))
	each := func(do func(i int, a *answer)) {
		var wg sync.WaitGroup
		slots := make(chan struct{}, maxFolderChecks)
		for i := range folders {
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				do(i, &answers[i])
			})
		}
		wg.Wait()
	}
	each(func(i int, a *answer) {
		if a.origin = folders[i].address; a.origin == "" {
			a.origin, a.check = originToCheck(r.Context(), exec, folders[i].path)
		}
	})
	if slices.ContainsFunc(answers, func(a answer) bool { return a.origin != "" }) {
		ctx, cancel := context.WithTimeout(r.Context(), projectGitCheckTimeout)
		defer cancel()
		release, busy := s.waitForGitCheck(ctx, r)
		if busy == nil {
			defer release()
		}
		each(func(_ int, a *answer) {
			switch {
			case a.origin == "":
			case busy != nil:
				a.check = *busy
			default:
				a.address, a.check = s.askAboutGitAddress(ctx, r, workspaceID, a.origin)
			}
		})
	}
	reason := max(slices.IndexFunc(answers, func(a answer) bool { return !a.check.OK }), 0)
	out.Detected, out.Check = httpsAddress(answers[reason].origin), answers[reason].check
	if out.OnlyYou = !out.Check.OK; !out.OnlyYou {
		for _, a := range answers {
			addresses = append(addresses, a.address)
		}
		return addresses, out
	}
	if folders[reason].name != "" {
		out.Folder = folders[reason].path
		out.Check.Message = folders[reason].name + ": " + out.Check.Message
	}
	return nil, out
}

// pickFolders reads how a request names the folders of a new project, the same way for the check and
// for the creation (TON-194): the primary one is cwd, or the first listed when there is no cwd. Every
// other one listed is an extra folder, once. ok is false when it answered the request itself.
func pickFolders(w http.ResponseWriter, cwd string, listed []string) (primary string, extra []string, ok bool) {
	primary = strings.TrimSpace(cwd)
	for _, f := range listed {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if err := target.ValidateProjectFolderPath(f); err != nil {
			writeProjectFolderPathError(w, "folders", err)
			return "", nil, false
		}
		if primary == "" {
			primary = f
		}
		if !sameDirPath(f, primary) && !slices.ContainsFunc(extra, func(e string) bool { return sameDirPath(e, f) }) {
			extra = append(extra, f)
		}
	}
	if len(extra)+1 > protocol.MaxProjectFolders {
		writeTooManyFolders(w)
		return "", nil, false
	}
	return primary, extra, true
}

// selectedFolders are the folders a person picked for a new project, the first one first.
func selectedFolders(paths ...string) []folderToCheck {
	out := make([]folderToCheck, 0, len(paths))
	for _, path := range paths {
		f := folderToCheck{path: strings.TrimSpace(path)}
		if len(paths) > 1 {
			f.name = db.FolderNameFromPath(f.path, f.path)
		}
		out = append(out, f)
	}
	return out
}

// checkOtherFolders is checkFolders for the folders of a project beside its first one. problem is nil
// when it has none, or the cloud can clone them all: checked is what was found then, to save with the
// change that it allows (EditCheckedProject).
func (s *Server) checkOtherFolders(r *http.Request, proj protocol.Project) (checked *db.CheckedFolders, problem *protocol.ProjectGitCheck) {
	rows, err := s.db.ProjectFolders(r.Context(), proj.ID)
	if err != nil {
		return nil, &protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: "The project's folders couldn't be read. Try again"}
	}
	// The project as it is, not as the request leaves it: that is where its folders are.
	now, exec, _ := s.resolveProjectTarget(r.Context(), proj.ID)
	checked = &db.CheckedFolders{TargetID: now.TargetID}
	var others []folderToCheck
	for _, row := range rows {
		if row.Primary {
			continue
		}
		f := folderToCheck{name: row.Name, address: row.RepoURL}
		for _, p := range row.Paths {
			if p.TargetID == now.TargetID {
				f.path, f.address = p.Path, "" // its origin now, not when it was added
			}
		}
		others = append(others, f)
		checked.Folders = append(checked.Folders, db.CheckedFolder{ID: row.ID, Path: f.path})
	}
	if len(others) == 0 {
		return checked, nil
	}
	addresses, out := s.checkFolders(r, proj.WorkspaceID, exec, others)
	if out.OnlyYou {
		return nil, &out.Check
	}
	for i, address := range addresses {
		checked.Folders[i].RepoURL = address
	}
	return checked, nil
}

// originToCheck is folderOrigin, or why there is none to check.
func originToCheck(ctx context.Context, exec target.ExecutionTarget, path string) (origin string, check protocol.ProjectGitCheck) {
	if path == "" {
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoRemote, Message: "The folder isn't on the project's device, so its Git remote is unknown"}
	}
	origin, err := folderOrigin(ctx, exec, path)
	switch {
	case err != nil:
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckDeviceOffline, Message: "The folder's device didn't answer, so its Git remote is unknown"}
	case origin == "":
		return "", protocol.ProjectGitCheck{Status: protocol.GitCheckNoRemote, Message: "The folder has no Git remote of its own, so the cloud has nothing to clone"}
	}
	return origin, check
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
	others  *db.CheckedFolders // the project's other folders, when they had to be checked too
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
		if !s.mayBecomeFolder(w, r, proj) {
			return change, false
		}
		return gitAddressChange{set: true}, true
	}
	if err := target.ValidateRepoURL(next); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return change, false
	}
	address, check := s.checkProjectGitAddress(r, proj.WorkspaceID, next)
	var others *db.CheckedFolders
	if check.OK && proj.LocalFolder {
		// The address opens the project for the cloud, with everything in it.
		var problem *protocol.ProjectGitCheck
		if others, problem = s.checkOtherFolders(r, proj); problem != nil {
			check = *problem
		}
	}
	if !check.OK {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"code": "git_address_unusable", "error": check.Message, "message": check.Message, "gitCheck": check})
		return change, false
	}
	return gitAddressChange{set: true, address: address, check: &check, others: others}, true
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
		_, folder := s.checkFolders(r, proj.WorkspaceID, exec, selectedFolders(proj.Cwd))
		out.Detected, out.Check = folder.Detected, folder.Check
		if proj.OnlyUserID != "" && out.Check.OK {
			if _, problem := s.checkOtherFolders(r, proj); problem != nil {
				out.Check = *problem
			}
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	_, out.Check = s.checkProjectGitAddress(r, proj.WorkspaceID, out.Address)
	if origin, err := folderOrigin(r.Context(), exec, proj.Cwd); err == nil && !strings.EqualFold(httpsAddress(origin), httpsAddress(out.Address)) {
		out.Detected = httpsAddress(origin)
	}
	writeJSON(w, http.StatusOK, out)
}
