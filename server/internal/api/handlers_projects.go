package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	includeArchived := strings.EqualFold(r.URL.Query().Get("archived"), "true")
	items, err := s.db.ListProjects(r.Context(), s.callerWorkspaceID(r), includeArchived)
	if err != nil {
		handleDBError(w, err, "list projects failed")
		return
	}
	writeJSON(w, http.StatusOK, s.withProjectLocations(r, s.visibleProjects(auth.FromContext(r.Context()), items)))
}

// createProject answers both ways to create one; scoped is the one that has to say who it is for.
func (s *Server) createProject(w http.ResponseWriter, r *http.Request, scoped bool) {
	var in struct {
		Name            string             `json:"name"`
		Slug            string             `json:"slug"`
		Description     string             `json:"description"`
		TargetID        string             `json:"targetId"`
		Cwd             string             `json:"cwd"`
		RepoURL         string             `json:"repoUrl"`
		Clone           bool               `json:"clone"`
		DefaultBranch   string             `json:"defaultBranch"`
		DefaultHarness  protocol.HarnessID `json:"defaultHarness"`
		DefaultModelKey string             `json:"defaultModelKey"`
		DefaultRouteID  string             `json:"defaultRouteId"`
		SetupScript     string             `json:"setupScript"`
		Instructions    string             `json:"instructions"`
		Color           string             `json:"color"`
		IssuePrefix     string             `json:"issuePrefix"`
		// Empty (TON-161): a new, empty folder on one of the caller's devices (git-initialized),
		// at ~/.ton618/workbench/<name> unless cwd says otherwise.
		Empty bool `json:"empty"`
		// Folders (TON-194): several existing folders on the target, in order. The first is the
		// primary (cwd when cwd is empty); the rest are extra folders. At most MaxProjectFolders.
		Folders []string `json:"folders"`
		// Scope is who it is for, "personal" or "workspace" (TON-408). OnlyYou is how an older dialog
		// said it. NotChecked: the dialog couldn't check the folders. See newProjectScope.
		Scope      string `json:"scope"`
		OnlyYou    *bool  `json:"onlyYou"`
		NotChecked bool   `json:"notChecked"`
		// ShareCreatorGitToken is accepted from older clients and ignored (TON-371).
		ShareCreatorGitToken bool `json:"shareCreatorGitToken"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// TON-126: instructions, a setup script and the default harness/model/route steer and run in
	// every member's turns in this project, so only admins set them (as on PATCH). Members can
	// still add projects without them.
	in.DefaultHarness = protocol.HarnessID(strings.TrimSpace(string(in.DefaultHarness)))
	if (strings.TrimSpace(in.Instructions) != "" || strings.TrimSpace(in.SetupScript) != "" ||
		in.DefaultHarness != "" ||
		strings.TrimSpace(in.DefaultModelKey) != "" || strings.TrimSpace(in.DefaultRouteID) != "") &&
		!s.requireWorkspaceConfigAdmin(w, r) {
		return
	}

	if !s.refuseForeignPersonalRoute(w, r, s.callerWorkspaceID(r), in.DefaultRouteID) || !s.refuseOfficialOff(w, in.DefaultRouteID, in.DefaultModelKey) {
		return
	}

	var issuePrefix string
	if strings.TrimSpace(in.IssuePrefix) != "" {
		var err error
		issuePrefix, err = db.ValidateIssuePrefix(in.IssuePrefix)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
	}

	scope, ok := newProjectScope(w, scoped, in.Scope, in.OnlyYou, in.NotChecked)
	if !ok {
		return
	}
	cwd, extraFolders, ok := pickFolders(w, in.Cwd, in.Folders)
	if !ok {
		return
	}
	if len(extraFolders) > 0 {
		if !s.requireWorkspaceConfigAdmin(w, r) {
			return
		}
		if in.Empty || strings.TrimSpace(in.RepoURL) != "" {
			writeError(w, http.StatusBadRequest, "validation_error", "several folders need existing folders on one machine")
			return
		}
	}

	name := strings.TrimSpace(in.Name)
	repoURL := strings.TrimSpace(in.RepoURL)
	defaultBranch := strings.TrimSpace(in.DefaultBranch)
	targetID := strings.TrimSpace(in.TargetID)
	// TON-127: these reach `git clone`, `git worktree add` and the target shell later.
	if err := validateProjectGitInput(repoURL, defaultBranch, cwd); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	// Cloud-first / machine-free repo projects (TON-74, TON-323, M12):
	//   - targetId == "cloud", or legacy omitted targetId with repoUrl + clone:true -> Cloud project
	//     (preserves the legacy Cloud contract even when a caller supplies cwd).
	//   - omitted targetId + empty cwd + repoUrl + !empty -> machine-free repository project.
	//   - omitted targetId + non-empty cwd + repoUrl + clone:false -> ambiguous; reject explicitly
	//     rather than silently falling through to the default local machine.
	if targetID == "" && repoURL != "" && cwd != "" && !in.Clone && !in.Empty {
		writeError(w, http.StatusBadRequest, "validation_error", "targetId is required when specifying a local folder path")
		return
	}
	explicitCloud := strings.EqualFold(targetID, "cloud") || (targetID == "" && repoURL != "" && in.Clone)
	repoOnly := targetID == "" && cwd == "" && repoURL != "" && !in.Empty
	cloud := explicitCloud || repoOnly
	if in.Empty {
		if cloud || targetID == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "an empty project needs one of your devices")
			return
		}
		if repoURL != "" {
			writeError(w, http.StatusBadRequest, "validation_error", "an empty project has no repository")
			return
		}
		if name == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "name is required")
			return
		}
		if cwd == "" {
			slug := protocol.MachineCheckoutName(protocol.Project{Name: name})
			cwd = protocol.WorkbenchRoot + "/" + slug
		}
		if err := target.ValidateTargetPath(cwd); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "cwd: "+err.Error())
			return
		}
	}
	if cloud {
		targetID = ""
	} else if targetID == "" {
		targetID = db.DefaultLocalTargetID
	}

	if name == "" && repoURL != "" {
		name = target.RepoNameFromURL(repoURL)
	}
	if name == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}

	if cloud {
		if repoURL == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "a cloud project needs a Git repository URL")
			return
		}
		if slug := githubapp.RepoSlugFromURL(repoURL); slug != "" {
			access, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: wsID, PersonID: s.requestGitPerson(r), RepoURL: repoURL, API: true})
			switch {
			case err == nil && access.GitHub != nil:
				if info, err := access.GitHub.RepoInfo(ctx); err == nil {
					// Preserve explicit SSH URLs for device checkouts when clone:false (L1).
					if in.Clone || strings.HasPrefix(strings.ToLower(repoURL), "https://") {
						repoURL = "https://github.com/" + info.FullName + ".git"
					}
					if defaultBranch == "" {
						defaultBranch = info.DefaultBranch
					}
				}
			case err != nil && in.Clone:
				writeError(w, http.StatusBadGateway, "github_error", gitHostProblem("GitHub", err))
				return
			case in.Clone && access.State != gitAccessNotConfigured:
				msg, _ := s.gitAccessAnswer(r, access)
				writeError(w, http.StatusConflict, "github_app_missing", msg)
				return
			}
		} else {
			// TON-230 / TON-323: GitLab.com and self-hosted Git hosts work machine-free via native
			// git over HTTPS + sealed tokens, or on devices with the user's own credentials.
			authCtx := githost.AuthContext{
				WorkspaceID:          wsID,
				ActingUserID:         s.requestGitPerson(r),
				AllowAnonymous:       true,
			}
			ref, prov, rerr := s.gitHostRegistry().Resolve(ctx, repoURL, authCtx)
			if rerr != nil {
				if in.Clone {
					writeError(w, http.StatusBadRequest, "validation_error",
						"a cloud project needs a github.com repository, a gitlab.com repository, or a self-hosted git host with a saved token")
					return
				}
				parsed, perr := githost.ParseURL(repoURL)
				if perr != nil {
					writeError(w, http.StatusBadRequest, "validation_error", "invalid git repository URL")
					return
				}
				// Preserve explicit SSH URLs for device-side SSH checkouts; canonicalize HTTPS URLs.
				if parsed.Scheme == "https" {
					repoURL = parsed.HTTPSURL
				}
			} else {
				// Canonicalize to HTTPS unless the user explicitly created a machine-free SSH project.
				if in.Clone || ref.Scheme == "https" {
					repoURL = ref.HTTPSURL
				}
				s.enrichGitLabProjectMetadata(ctx, r, ref, prov, authCtx, in.Clone || ref.Scheme == "https", &repoURL, &defaultBranch)
			}
		}
		cwd = ""
	} else {
		if cwd == "" && repoURL != "" {
			// TON-77: ton618's own clones on a device live under ~/.ton618/workbench/<owner>/<repo>.
			cwd = protocol.WorkbenchPathForRepo(repoURL, name)
		}
		if cwd == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
			return
		}
	}

	var execTarget target.ExecutionTarget
	var tgtForClone protocol.ExecutionTarget
	if !cloud {
		tgtCfg, err := s.db.GetTarget(ctx, targetID)
		tgtForClone = tgtCfg
		// TON-114: canAccessTarget keeps the Local Machine exemption in local mode only; in jwt
		// mode it is the server host and belongs to the server's own workspace.
		if err != nil || !s.canAccessTarget(ctx, auth.FromContext(ctx), tgtCfg) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return
		}
		if rt, ok := s.resolveTargetNode(tgtCfg); ok {
			if built, buildErr := rt.Target(tgtCfg); buildErr == nil {
				execTarget = built
			}
		}
	}

	if in.Empty {
		if execTarget == nil {
			writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
			return
		}
		made, err := makeEmptyProjectDir(ctx, execTarget, cwd)
		if err != nil {
			writeError(w, http.StatusBadGateway, "create_failed", err.Error())
			return
		}
		cwd = made
	}

	// gitCheck: whether the cloud can clone the project of a folder on a device.
	var gitCheck *protocol.ProjectGitCheck
	clonedFresh := false
	if !cloud && repoURL != "" {
		shouldClone := in.Clone
		if !shouldClone && execTarget != nil {
			checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			existsRes, checkErr := execTarget.ExecOnce(checkCtx, target.ExecRequest{
				Command: `p=` + shellExpandHomeExpr(cwd) + `; [ -d "$p" ]`,
				Shell:   true,
				Timeout: 5 * time.Second,
			})
			cancel()
			if checkErr == nil && existsRes != nil && existsRes.ExitCode != 0 {
				shouldClone = true
			}
		}
		if shouldClone {
			if execTarget == nil {
				writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline. Add the project on a cloud machine instead, or reconnect the device.")
				return
			}
			// Decided before anything is cloned: a clone that only the device's own Git login can make
			// is the person's alone (TON-369).
			_, check := s.checkProjectGitAddress(r, wsID, repoURL)
			gitCheck = &check
			if _, ok := s.newProjectAccess(w, r, wsID, scope, tgtForClone, gitCheck); !ok {
				return
			}
			// As the person who asks: their account, and on their own computer its git login.
			clonedPath, err := s.cloneAsPerson(ctx, execTarget, tgtForClone, wsID, s.requestGitPerson(r), repoURL, cwd, defaultBranch)
			if err != nil {
				writeError(w, http.StatusBadGateway, "clone_failed", err.Error())
				return
			}
			cwd = clonedPath
			clonedFresh = true
		}
	}

	// New existing-folder machine projects must verify every canonical path (primary + extras) as
	// a real Git repository root on the authorized target, independent of repoUrl, failing closed
	// if unavailable (M6).
	isNewExistingFolderProject := !cloud && !in.Empty && !clonedFresh
	if isNewExistingFolderProject {
		resolvedCwd, ok := verifyPrimaryGitFolderForCreate(ctx, w, execTarget, cwd)
		if !ok {
			return
		}
		cwd = resolvedCwd
	}

	// Auto-detect defaultBranch from git repository when omitted.
	if defaultBranch == "" && execTarget != nil && cwd != "" {
		branchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if branchList, err := execTarget.ListBranches(branchCtx, cwd); err == nil && branchList != nil {
			if branchList.Current != "" && branchList.Current != "HEAD" {
				defaultBranch = branchList.Current
			} else if len(branchList.Branches) > 0 {
				defaultBranch = branchList.Branches[0]
			}
		}
		cancel()
	}

	// Extra folders must exist on the machine before anything is created.
	var extraAdd []db.ProjectFolderInput
	if len(extraFolders) > 0 {
		if cloud {
			writeError(w, http.StatusBadRequest, "validation_error", "a cloud project has no local folders")
			return
		}
		add, ferr := resolveExtraFolders(ctx, execTarget, targetID, cwd, extraFolders, isNewExistingFolderProject)
		if ferr != nil {
			switch {
			case errors.Is(ferr, target.ErrUnsafeFolderPath):
				writeProjectFolderPathError(w, "folders", ferr)
			case errors.Is(ferr, errProjectFolderNotGitRepo):
				writeError(w, http.StatusBadRequest, "not_a_git_repo", ferr.Error())
			case execTarget == nil:
				writeError(w, http.StatusServiceUnavailable, "node_unavailable", ferr.Error())
			default:
				writeError(w, http.StatusBadRequest, "path_missing", ferr.Error())
			}
			return
		}
		extraAdd = add
	}

	// A project made from a folder keeps the folder's origin, or the address it was given, when the
	// cloud can clone it (TON-368). Otherwise only the person who adds it sees it (TON-369).
	if isNewExistingFolderProject {
		paths := []string{cwd}
		for _, f := range extraAdd {
			paths = append(paths, f.Path)
		}
		picked := selectedFolders(paths...)
		picked[0].address = repoURL
		addresses, check, decided := s.decideFolders(w, r, wsID, tgtForClone, execTarget, picked, scope, in.NotChecked)
		if !decided {
			return
		}
		repoURL, gitCheck = "", check
		if len(addresses) > 0 {
			repoURL = addresses[0]
			for i := range extraAdd {
				extraAdd[i].RepoURL = addresses[i+1]
			}
		}
	} else if gitCheck != nil && !gitCheck.OK {
		repoURL = ""
	}
	onlyUserID, ok := s.newProjectAccess(w, r, wsID, scope, tgtForClone, gitCheck)
	if !ok {
		return
	}
	if why := (protocol.Project{Name: name, TargetID: targetID, RepoURL: repoURL, OnlyUserID: onlyUserID}).PlaceProblem(tgtForClone); why != "" {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, why)
		return
	}

	created, err := s.db.CreateProject(ctx, protocol.Project{
		WorkspaceID:     wsID,
		TargetID:        targetID,
		Name:            name,
		Slug:            strings.TrimSpace(in.Slug),
		Description:     strings.TrimSpace(in.Description),
		Cwd:                  cwd,
		RepoURL:              repoURL,
		CreatedByUserID:      s.callerUserID(r),
		OnlyUserID:           onlyUserID,
		DefaultBranch:        defaultBranch,
		DefaultHarness:  in.DefaultHarness,
		DefaultModelKey: strings.TrimSpace(in.DefaultModelKey),
		DefaultRouteID:  strings.TrimSpace(in.DefaultRouteID),
		SetupScript:     in.SetupScript,
		Instructions:    in.Instructions,
		Color:           strings.TrimSpace(in.Color),
		IssuePrefix:     issuePrefix,
	})
	if err != nil {
		handleDBError(w, err, "create project failed")
		return
	}
	if len(extraAdd) > 0 {
		if _, err := s.db.AddProjectFolders(ctx, created.ID, extraAdd); err != nil {
			_ = s.db.DeleteProject(ctx, created.ID)
			if errors.Is(err, db.ErrTooManyFolders) {
				writeTooManyFolders(w)
				return
			}
			handleDBError(w, err, "create project failed")
			return
		}
	}
	s.broadcastProjectsUpdated(created)
	created.GitCheck = gitCheck
	writeJSON(w, http.StatusCreated, s.withProjectLocationsOne(r, created))
}

// makeEmptyProjectDir creates dir on the device (an existing folder is reused as is), starts a git
// repository in it when it has none, and returns its absolute path there.
func makeEmptyProjectDir(ctx context.Context, execTarget target.ExecutionTarget, dir string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(cctx, target.ExecRequest{
		Command: `p=` + target.ShellPathExpr(dir) + `
if [ -e "$p" ] && [ ! -d "$p" ]; then echo "$p exists and is not a folder" >&2; exit 2; fi
mkdir -p -- "$p" && cd -- "$p" || exit 1
if [ ! -e .git ]; then git init -q 2>/dev/null || true; fi
pwd -P`,
		Shell:   true,
		Timeout: 15 * time.Second,
	})
	if err != nil {
		return "", fmt.Errorf("create folder: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		msg := "could not create the folder"
		if res != nil && strings.TrimSpace(res.Stderr) != "" {
			msg = strings.TrimSpace(res.Stderr)
		}
		return "", errors.New(msg)
	}
	out := strings.TrimSpace(res.Stdout)
	if out == "" {
		return dir, nil
	}
	return out, nil
}

// shellExpandHomeExpr is target.ShellPathExpr: one safe sh word, "~/" expanded on the target.
func shellExpandHomeExpr(p string) string { return target.ShellPathExpr(p) }

// validateProjectGitInput checks a project's repository URL (https://, ssh:// or git@host:path
// only), default branch (git ref rules) and directory (absolute or ~/) before anything is stored
// or cloned.
func validateProjectGitInput(repoURL, defaultBranch, cwd string) error {
	if repoURL != "" {
		if err := target.ValidateRepoURL(repoURL); err != nil {
			return err
		}
	}
	if defaultBranch != "" && target.ValidateBranchName(defaultBranch) != nil {
		return errors.New("defaultBranch is not a valid branch name")
	}
	if err := target.ValidateTargetPath(cwd); err != nil {
		return fmt.Errorf("cwd: %w", err)
	}
	return nil
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	before, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	var in projectPatch
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	// Everything is checked on the project as it is now. Asking the Git host takes a while, so the
	// fields are applied again below, to the project as it is then.
	wanted := before
	if err := in.apply(&wanted); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if in.toCloud() && in.addressAfter(before) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "only a project with a repository can move to the cloud")
		return
	}
	if (in.DefaultRouteID != nil || in.DefaultModelKey != nil) &&
		(!s.refuseForeignPersonalRoute(w, r, wanted.WorkspaceID, wanted.DefaultRouteID) || !s.refuseOfficialOff(w, wanted.DefaultRouteID, wanted.DefaultModelKey)) {
		return
	}
	if projectSharedConfigChanged(before, wanted) && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	others, ok := s.checkProjectSharing(w, r, before, in)
	if !ok {
		return
	}
	// Where the project runs and reads files from: another workspace's target or a teammate's
	// personal device is 404 for everyone, admins included (only a device's owner binds to it).
	// Changing only the path re-checks the current target too (TON-126: cwd "~" on a device).
	if (wanted.TargetID != before.TargetID || wanted.Cwd != before.Cwd) && wanted.TargetID != "" &&
		!s.callerMayAccessTarget(r, wanted.TargetID) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	if (wanted.TargetID != before.TargetID || wanted.Cwd != before.Cwd) && !s.mayMoveProjectTo(w, r, wanted) {
		return
	}
	address, ok := s.checkGitAddressChange(w, r, wanted, in.RepoURL)
	if !ok {
		return
	}
	if address.others != nil {
		others = address.others
	}
	// An address that works opens other devices and the cloud, also in the same request.
	stays := before
	if address.set {
		stays.RepoURL = address.address
	}
	if wanted.TargetID != before.TargetID && s.refuseProjectPlace(r.Context(), w, stays, wanted.TargetID) {
		return
	}

	asItIs, oldAddress := s.shareableAsItIs(r.Context(), before), ""
	updated, err := s.db.EditCheckedProject(r.Context(), before.ID, others, func(now *protocol.Project) error {
		saved := *now
		oldAddress = saved.RepoURL
		if err := in.apply(now); err != nil {
			return err
		}
		if address.set {
			now.RepoURL = address.address
		}
		switch {
		case in.moves() && (saved.TargetID != before.TargetID || saved.Cwd != before.Cwd),
			(in.toCloud() || address.set) && isCloudProject(*now) && now.RepoURL == "",
			projectSharedConfigChanged(saved, *now) && !s.canChangeWorkspaceConfig(auth.FromContext(r.Context())),
			!s.canAccessProject(auth.FromContext(r.Context()), saved),
			in.Shared != nil && asItIs && saved.TargetID != before.TargetID,
			saved.OnlyUserID != "" && now.RepoURL == "" && ((in.Shared != nil && !asItIs) || now.TargetID != saved.TargetID):
			return db.ErrConflict // what was checked above isn't true any more
		}
		if in.Shared != nil {
			now.OnlyUserID = ""
		}
		return nil
	})
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	if in.SortOrder != nil {
		if err := s.moveProjectTo(r.Context(), updated, *in.SortOrder); err != nil {
			handleDBError(w, err, "project not found")
			return
		}
		if refreshed, err := s.db.GetProject(r.Context(), updated.ID); err == nil {
			updated = refreshed
		}
	}
	s.finishGitAddressChange(r.Context(), &updated, oldAddress, address)
	s.broadcastProjectsUpdated(updated)
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, updated))
}

// projectSharedConfigChanged reports whether a project PATCH changes what runs in, or steers,
// every member's agents in that project (TON-126): instructions, setup script and the default
// harness, model and route. Name, description, color, default branch, issue prefix, archive and
// sidebar order stay open to members. The target and path follow the device rule and
// mayMoveProjectTo instead. Unchanged
// values pass, so a settings form that sends every field still saves for members.
func projectSharedConfigChanged(before, after protocol.Project) bool {
	return before.Instructions != after.Instructions ||
		before.SetupScript != after.SetupScript ||
		before.DefaultHarness != after.DefaultHarness ||
		before.DefaultModelKey != after.DefaultModelKey ||
		before.DefaultRouteID != after.DefaultRouteID
}

// moveProjectTo places moved at 1-based position (clamped) among the active projects the caller
// sees, in stable order (what the sidebar shows). Projects of other people keep their place, and
// archived projects keep their order after them.
func (s *Server) moveProjectTo(ctx context.Context, moved protocol.Project, position int) error {
	all, err := s.db.ListProjects(ctx, moved.WorkspaceID, false)
	if err != nil {
		return err
	}
	ids, idx, seen := make([]string, 0, len(all)), -1, 0
	for _, p := range all {
		if p.ID == moved.ID {
			continue
		}
		if s.canAccessProject(auth.FromContext(ctx), p) {
			if seen++; idx < 0 && seen >= position {
				idx = len(ids)
			}
		}
		ids = append(ids, p.ID)
	}
	if idx < 0 {
		idx = len(ids)
	}
	return s.db.ReorderProjects(ctx, moved.WorkspaceID, slices.Insert(ids, idx, moved.ID))
}

// broadcastProjectsUpdated tells everybody who sees proj to read the projects again.
func (s *Server) broadcastProjectsUpdated(proj protocol.Project) {
	if s.realtimeHub == nil {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: proj.WorkspaceID,
		OnlyUserID:  proj.OnlyUserID,
		Type:        "projects.updated",
	})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	// Deleting a project removes its issues, environment and project MCP servers for everyone.
	if !s.canDecideForProject(auth.FromContext(r.Context()), existing) && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	id := existing.ID
	// The repository's cloud snapshots go with its last project (TON-212); the delete at the
	// service is tried now and retried by the reconciler.
	problem, err := s.deleteAfterSaving(r, func(ctx context.Context, p auth.Principal) (bool, error) {
		now, err := s.db.GetProject(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			return false, nil
		}
		return err == nil && s.canDecideForProject(p, now), err
	}, func(proofs []db.CloudSaveProof) error { return s.db.DeleteProject(r.Context(), id, proofs...) })
	if s.refusedForSharedWork(w, r, problem, err) {
		return
	} else if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	if s.cloud != nil {
		s.cloud.DeleteReleasedSnapshots()
		go s.cloud.KeepProjectSandboxes(context.WithoutCancel(r.Context()), id)
		go s.cloud.CopiesDeleted(context.WithoutCancel(r.Context()))
	}
	s.broadcastProjectsUpdated(existing)
	w.WriteHeader(http.StatusNoContent)
}
