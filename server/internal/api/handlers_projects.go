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
	writeJSON(w, http.StatusOK, s.withProjectLocations(r, items))
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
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
		// ShareCreatorGitToken (TON-230): explicit creator opt-in to share their sealed non-GitHub
		// token for read-only clones/fetches/MR lists with workspace teammates. Default false.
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

	if !s.refuseOfficialOff(w, in.DefaultRouteID, in.DefaultModelKey) {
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

	folders := make([]string, 0, len(in.Folders))
	for _, f := range in.Folders {
		if f = strings.TrimSpace(f); f != "" {
			folders = append(folders, f)
		}
	}
	if len(folders) > protocol.MaxProjectFolders {
		writeTooManyFolders(w)
		return
	}
	if strings.TrimSpace(in.Cwd) == "" && len(folders) > 0 {
		in.Cwd = folders[0]
	}
	var extraFolders []string
	if len(folders) > 0 {
		if !sameDirPath(folders[0], in.Cwd) {
			// cwd given separately: it is the primary and every listed folder is an extra one.
			extraFolders = folders
		} else {
			extraFolders = folders[1:]
		}
		if len(extraFolders)+1 > protocol.MaxProjectFolders {
			writeTooManyFolders(w)
			return
		}
		if len(extraFolders) > 0 && !s.requireWorkspaceConfigAdmin(w, r) {
			return
		}
		for _, f := range folders {
			if err := target.ValidateProjectFolderPath(f); err != nil {
				writeProjectFolderPathError(w, "folders", err)
				return
			}
		}
		if in.Empty || strings.TrimSpace(in.RepoURL) != "" {
			if len(extraFolders) > 0 {
				writeError(w, http.StatusBadRequest, "validation_error", "several folders need existing folders on one machine")
				return
			}
		}
	}

	name := strings.TrimSpace(in.Name)
	cwd := strings.TrimSpace(in.Cwd)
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
			if s.appRepoReady(ctx, wsID, slug) {
				if info, err := s.github.RepoInfo(ctx, wsID, slug); err == nil {
					// Preserve explicit SSH URLs for device checkouts when clone:false (L1).
					if in.Clone || strings.HasPrefix(strings.ToLower(repoURL), "https://") {
						repoURL = "https://github.com/" + info.FullName + ".git"
					}
					if defaultBranch == "" {
						defaultBranch = info.DefaultBranch
					}
				}
			} else if in.Clone && s.github != nil && s.github.Configured(ctx) {
				writeError(w, http.StatusConflict, "github_app_missing",
					"The ton618 GitHub App doesn't cover "+slug+" yet. Connect GitHub, or add the repository to the installation.")
				return
			}
		} else {
			// TON-230 / TON-323: GitLab.com and self-hosted Git hosts work machine-free via native
			// git over HTTPS + sealed tokens, or on devices with the user's own credentials.
			authCtx := githost.AuthContext{
				WorkspaceID:          wsID,
				ProjectCreatorUserID: s.callerUserID(r),
				ActingUserID:         s.callerUserID(r),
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
				if prov != nil && ref.HostKind == githost.HostGitLab {
					if info, ierr := prov.RepoInfo(ctx, ref, authCtx); ierr == nil {
						if info.CloneURL != "" && (in.Clone || ref.Scheme == "https") {
							repoURL = info.CloneURL
						}
						if defaultBranch == "" && info.DefaultBranch != "" {
							defaultBranch = info.DefaultBranch
						}
					}
				}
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
	if !cloud {
		tgtCfg, err := s.db.GetTarget(ctx, targetID)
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
			// The App's one-shot token first (GitHub), then a user's sealed token (GitLab /
			// self-hosted HTTPS); repositories neither covers clone with the device's own credentials.
			clonedPath, viaToken, err := s.cloneWithHostToken(ctx, execTarget, wsID, s.callerUserID(r), repoURL, cwd, defaultBranch)
			if !viaToken {
				clonedPath, err = target.CloneRepo(ctx, execTarget, repoURL, cwd, defaultBranch)
			}
			if err != nil {
				writeError(w, http.StatusBadGateway, "clone_failed", err.Error())
				return
			}
			cwd = clonedPath
		}
	}

	// New existing-folder machine projects must verify every canonical path (primary + extras) as
	// a real Git repository root on the authorized target, failing closed if unavailable (M6).
	isNewExistingFolderProject := !cloud && !in.Empty && repoURL == ""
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

	created, err := s.db.CreateProject(ctx, protocol.Project{
		WorkspaceID:     wsID,
		TargetID:        targetID,
		Name:            name,
		Slug:            strings.TrimSpace(in.Slug),
		Description:     strings.TrimSpace(in.Description),
		Cwd:                  cwd,
		RepoURL:              repoURL,
		CreatedByUserID:      s.callerUserID(r),
		ShareCreatorGitToken: in.ShareCreatorGitToken,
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
	s.broadcastProjectsUpdated(wsID)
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
	existing, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	before := existing

	var in struct {
		Name            *string             `json:"name"`
		Description     *string             `json:"description"`
		TargetID        *string             `json:"targetId"`
		Cwd             *string             `json:"cwd"`
		DefaultBranch   *string             `json:"defaultBranch"`
		DefaultHarness  *protocol.HarnessID `json:"defaultHarness"`
		DefaultModelKey *string             `json:"defaultModelKey"`
		DefaultRouteID  *string             `json:"defaultRouteId"`
		SetupScript     *string             `json:"setupScript"`
		Instructions    *string             `json:"instructions"`
		Color           *string             `json:"color"`
		IssuePrefix     *string             `json:"issuePrefix"`
		Archived *bool `json:"archived"`
		// SortOrder moves the project to this 1-based sidebar position; the others are renumbered.
		SortOrder *int `json:"sortOrder"`
		// ShareCreatorGitToken (TON-230): only the project creator may toggle sharing their token.
		ShareCreatorGitToken *bool `json:"shareCreatorGitToken"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	if in.Name != nil {
		existing.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		existing.Description = strings.TrimSpace(*in.Description)
	}
	if in.TargetID != nil {
		next := strings.TrimSpace(*in.TargetID)
		if strings.EqualFold(next, "cloud") || next == "" {
			if strings.TrimSpace(existing.RepoURL) == "" {
				writeError(w, http.StatusBadRequest, "validation_error", "only a project with a repository can move to the cloud")
				return
			}
			next = ""
		}
		existing.TargetID = next
	}
	if in.Cwd != nil {
		existing.Cwd = strings.TrimSpace(*in.Cwd)
		if err := target.ValidateTargetPath(existing.Cwd); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "cwd: "+err.Error())
			return
		}
	}
	if in.DefaultBranch != nil {
		existing.DefaultBranch = strings.TrimSpace(*in.DefaultBranch)
		if existing.DefaultBranch != "" && target.ValidateBranchName(existing.DefaultBranch) != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "defaultBranch is not a valid branch name")
			return
		}
	}
	if in.DefaultHarness != nil {
		existing.DefaultHarness = *in.DefaultHarness
	}
	if in.DefaultModelKey != nil {
		existing.DefaultModelKey = strings.TrimSpace(*in.DefaultModelKey)
	}
	if in.DefaultRouteID != nil {
		existing.DefaultRouteID = strings.TrimSpace(*in.DefaultRouteID)
	}
	if (in.DefaultRouteID != nil || in.DefaultModelKey != nil) &&
		!s.refuseOfficialOff(w, existing.DefaultRouteID, existing.DefaultModelKey) {
		return
	}
	if in.SetupScript != nil {
		existing.SetupScript = *in.SetupScript
	}
	if in.Instructions != nil {
		existing.Instructions = *in.Instructions
	}
	if in.Color != nil {
		existing.Color = strings.TrimSpace(*in.Color)
	}
	if in.IssuePrefix != nil {
		raw := strings.TrimSpace(*in.IssuePrefix)
		if raw != "" {
			norm, vErr := db.ValidateIssuePrefix(raw)
			if vErr != nil {
				writeError(w, http.StatusBadRequest, "validation_error", vErr.Error())
				return
			}
			existing.IssuePrefix = norm
		}
	}
	if in.Archived != nil {
		existing.Archived = *in.Archived
	}
	if in.ShareCreatorGitToken != nil && *in.ShareCreatorGitToken != existing.ShareCreatorGitToken {
		callerUID := s.callerUserID(r)
		isCreator := existing.CreatedByUserID != "" && callerUID == existing.CreatedByUserID
		if s.cfg.AuthMode == "jwt" && !isCreator {
			writeError(w, http.StatusForbidden, "forbidden", "only the project creator can change creator git token sharing")
			return
		}
		existing.ShareCreatorGitToken = *in.ShareCreatorGitToken
		s.forgetWorkspaceHostPRCache(existing.WorkspaceID)
	}
	if projectSharedConfigChanged(before, existing) && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	// Where the project runs and reads files from: another workspace's target or a teammate's
	// personal device is 404 for everyone, admins included (only a device's owner binds to it).
	// Changing only the path re-checks the current target too (TON-126: cwd "~" on a device).
	if (existing.TargetID != before.TargetID || existing.Cwd != before.Cwd) && existing.TargetID != "" &&
		!s.callerMayAccessTarget(r, existing.TargetID) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}

	updated, err := s.db.UpdateProject(r.Context(), existing)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	if in.SortOrder != nil {
		if err := s.moveProjectTo(r.Context(), updated.WorkspaceID, updated.ID, *in.SortOrder); err != nil {
			handleDBError(w, err, "project not found")
			return
		}
		if refreshed, err := s.db.GetProject(r.Context(), updated.ID); err == nil {
			updated = refreshed
		}
	}
	s.broadcastProjectsUpdated(updated.WorkspaceID)
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, updated))
}

// projectSharedConfigChanged reports whether a project PATCH changes what runs in, or steers,
// every member's agents in that project (TON-126): instructions, setup script and the default
// harness, model and route. Name, description, color, default branch, issue prefix, archive and
// sidebar order stay open to members, and so do the target and path, which follow the device
// rule instead (any target the caller may use; a personal device only for its owner). Unchanged
// values pass, so a settings form that sends every field still saves for members.
func projectSharedConfigChanged(before, after protocol.Project) bool {
	return before.Instructions != after.Instructions ||
		before.SetupScript != after.SetupScript ||
		before.DefaultHarness != after.DefaultHarness ||
		before.DefaultModelKey != after.DefaultModelKey ||
		before.DefaultRouteID != after.DefaultRouteID
}

// moveProjectTo places projectID at 1-based position (clamped) among the workspace's active
// projects in stable order (what the sidebar shows); archived projects keep their order after them.
func (s *Server) moveProjectTo(ctx context.Context, workspaceID, projectID string, position int) error {
	all, err := s.db.ListProjects(ctx, workspaceID, false)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(all))
	for _, p := range all {
		if p.ID != projectID {
			ids = append(ids, p.ID)
		}
	}
	idx := position - 1
	if idx < 0 {
		idx = 0
	}
	if idx > len(ids) {
		idx = len(ids)
	}
	ids = append(ids[:idx], append([]string{projectID}, ids[idx:]...)...)
	return s.db.ReorderProjects(ctx, workspaceID, ids)
}

func (s *Server) broadcastProjectsUpdated(workspaceID string) {
	if s.realtimeHub == nil {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        "projects.updated",
	})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	// Deleting a project removes its issues, environment and project MCP servers for everyone.
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	id := existing.ID
	// The repository's cloud snapshots go with its last project (TON-212); the delete at the
	// service is tried now and retried by the reconciler.
	if err := s.db.DeleteProject(r.Context(), id); err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	if s.cloud != nil {
		s.cloud.DeleteReleasedSnapshots()
	}
	s.broadcastProjectsUpdated(existing.WorkspaceID)
	w.WriteHeader(http.StatusNoContent)
}
