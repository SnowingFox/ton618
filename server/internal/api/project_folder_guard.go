package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// errProjectFolderMissing is returned by resolveFolderOnTarget when the path is not an existing
// directory on the target machine.
var errProjectFolderMissing = errors.New("project folder missing on target")

// errProjectFolderNotGitRepo is returned when a new machine-folder project points at a directory
// that is not a Git repository root (M6).
var errProjectFolderNotGitRepo = errors.New("folder is not a Git repository")

// writeProjectFolderPathError answers 422 for sensitive root/system/credential paths and 400 for
// malformed path syntax (TON-262).
func writeProjectFolderPathError(w http.ResponseWriter, field string, err error) {
	if errors.Is(err, target.ErrUnsafeFolderPath) {
		writeError(w, http.StatusUnprocessableEntity, "unsafe_path", err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "validation_error", field+": "+err.Error())
}

// dirAndHomeOnTarget checks whether path is a directory on execTarget and returns its physical
// absolute path (pwd -P) along with the target's physical $HOME when available, in one shell call.
func dirAndHomeOnTarget(ctx context.Context, execTarget target.ExecutionTarget, path string) (bool, string, string) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(cctx, target.ExecRequest{
		Command: `p=` + target.ShellPathExpr(path) + `; [ -d "$p" ] && (cd -- "$p" && pwd -P) && { [ -n "$HOME" ] && [ -d "$HOME" ] && (cd -- "$HOME" && pwd -P) || true; }`,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil || res == nil || res.ExitCode != 0 {
		return false, "", ""
	}
	lines := strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")
	physical := strings.TrimSpace(lines[0])
	targetHome := ""
	if len(lines) > 1 {
		targetHome = strings.TrimSpace(lines[1])
	}
	return true, physical, targetHome
}

// resolveFolderOnTarget checks one picked folder on the machine: it must exist there (the server
// never creates folders here) and its symlink-resolved physical path must not target a sensitive
// root, home, system, or credential directory (TON-262). It returns the path to record (what the
// person picked, a relative one pinned to its absolute form), the physical path, and the git origin
// URL if any.
func resolveFolderOnTarget(ctx context.Context, execTarget target.ExecutionTarget, path string) (string, string, string, error) {
	exists, physical, targetHome := dirAndHomeOnTarget(ctx, execTarget, path)
	if !exists {
		return "", "", "", errProjectFolderMissing
	}
	if physical != "" {
		if err := target.ValidateProjectFolderPathWithHome(physical, targetHome); err != nil {
			return "", "", "", err
		}
		if !strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "/") {
			path = physical
		}
	}
	return path, physical, folderRemote(ctx, execTarget, path), nil
}

// verifyGitRootOnTarget proves in one target shell call that path exists, resolves to a safe
// physical path (not a sensitive root, home, system, or credential directory), and is a real Git
// repository root (supporting normal repos, empty newly-git-init repos, and linked worktrees,
// while rejecting plain folders, repo subdirectories, and decoy `.git` files) (M6).
func verifyGitRootOnTarget(ctx context.Context, execTarget target.ExecutionTarget, path string) (string, string, error) {
	if execTarget == nil {
		return "", "", errors.New("Your device is offline")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	script := `p=` + target.ShellPathExpr(path) + `
[ -d "$p" ] || exit 2
phys=$(cd -- "$p" && pwd -P) || exit 2
home_phys=""
[ -n "$HOME" ] && [ -d "$HOME" ] && home_phys=$(cd -- "$HOME" && pwd -P) || true
is_git=0
if command -v git >/dev/null 2>&1; then
  top=$(git -C "$phys" rev-parse --show-toplevel 2>/dev/null || true)
  if [ -n "$top" ] && [ -d "$top" ] && git -C "$phys" rev-parse --git-dir >/dev/null 2>&1; then
    top_phys=$(cd -- "$top" && pwd -P 2>/dev/null || true)
    [ "$top_phys" = "$phys" ] && is_git=1
  fi
fi
printf 'TON618_GIT_ROOT=%s\t%s\t%s\n' "$is_git" "$phys" "$home_phys"`
	res, err := execTarget.ExecOnce(cctx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil || res == nil {
		return "", "", errors.New("Your device is offline")
	}
	if res.ExitCode == 2 {
		return "", "", errProjectFolderMissing
	}
	if res.ExitCode != 0 {
		return "", "", errProjectFolderMissing
	}
	var isGit, physical, targetHome string
	found := false
	for _, line := range strings.Split(strings.TrimSpace(res.Stdout), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "TON618_GIT_ROOT="); ok {
			parts := strings.Split(rest, "\t")
			if len(parts) >= 2 {
				isGit = strings.TrimSpace(parts[0])
				physical = strings.TrimSpace(parts[1])
				if len(parts) >= 3 {
					targetHome = strings.TrimSpace(parts[2])
				}
				found = true
				break
			}
		}
	}
	if !found || physical == "" {
		return "", "", errProjectFolderNotGitRepo
	}
	if err := target.ValidateProjectFolderPathWithHome(physical, targetHome); err != nil {
		return "", "", err
	}
	if isGit != "1" {
		return "", "", errProjectFolderNotGitRepo
	}
	recorded := path
	if !strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "/") {
		recorded = physical
	}
	return recorded, physical, nil
}

// verifyPrimaryGitFolderForCreate validates and resolves the primary folder of a new
// existing-folder project, writing the appropriate HTTP error on failure (M6).
func verifyPrimaryGitFolderForCreate(ctx context.Context, w http.ResponseWriter, execTarget target.ExecutionTarget, cwd string) (string, bool) {
	if err := target.ValidateProjectFolderPath(cwd); err != nil {
		writeProjectFolderPathError(w, "cwd", err)
		return "", false
	}
	if execTarget == nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline — reconnect it so ton618 can verify that this folder is a Git repository.")
		return "", false
	}
	resolvedCwd, _, gerr := verifyGitRootOnTarget(ctx, execTarget, cwd)
	if gerr == nil {
		return resolvedCwd, true
	}
	switch {
	case errors.Is(gerr, target.ErrUnsafeFolderPath):
		writeProjectFolderPathError(w, "cwd", gerr)
	case errors.Is(gerr, errProjectFolderMissing):
		writeError(w, http.StatusBadRequest, "path_missing", "No folder at "+cwd)
	case errors.Is(gerr, errProjectFolderNotGitRepo):
		writeError(w, http.StatusBadRequest, "not_a_git_repo", cwd+" is not a Git repository")
	default:
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", gerr.Error())
	}
	return "", false
}

// mayMoveProject: only the person who added a project, or an admin, points it to a computer or to another folder (TON-509).
// The new folder opens to everybody who sees the project. So on a computer that they may not change, the person needs what a
// new project needs: a Git repository there. Every member may move it to the cloud, as it names no folder.
func (s *Server) mayMoveProject(w http.ResponseWriter, r *http.Request, before, proj protocol.Project) bool {
	ctx, p := r.Context(), auth.FromContext(r.Context())
	sameFolder, inCloud := proj.Cwd == before.Cwd, proj.TargetID == "" || isCloudTargetID(proj.TargetID)
	if sameFolder && proj.TargetID == before.TargetID || inCloud && (sameFolder || proj.Cwd == "") {
		return true
	}
	if own := proj.CreatedByUserID != "" && proj.CreatedByUserID == s.principalUserID(p); !own && !s.canDecideForProject(p, proj) {
		s.auditDenied(r, p, "move of project "+proj.ID)
		writeError(w, http.StatusForbidden, "forbidden", "Only the person who added this project or an admin can move it")
		return false
	}
	if s.cfg.AuthMode != "jwt" {
		return true // one person has it all
	}
	if inCloud {
		writeError(w, http.StatusBadRequest, "validation_error", "a folder is on a device: name the device too")
		return false
	}
	if proj.Cwd == "" {
		return true
	}
	tgt, err := s.db.GetTarget(ctx, proj.TargetID)
	if err != nil {
		handleDBError(w, err, "target not found")
		return false
	}
	if s.targetOwnedBy(ctx, p, tgt) || s.canChangeWorkspaceConfig(p) {
		return true
	}
	var exec target.ExecutionTarget
	if rt, ok := s.resolveTargetNode(tgt); ok {
		exec, _ = rt.Target(tgt)
	}
	_, ok := verifyPrimaryGitFolderForCreate(ctx, w, exec, proj.Cwd)
	return ok
}

// cloudProjectOverviewError returns provider-appropriate preview guidance for targetless repo projects (L1).
func (s *Server) cloudProjectOverviewError(proj protocol.Project) string {
	if proj.LocalFolder {
		return folderGone
	}
	if s.projectRepoSlug(proj) == "" {
		return "Repository preview isn't available without a checkout for this Git host; threads check it out on Cloud or a device on demand."
	}
	return "Connect GitHub to preview this repository; threads check it out on a cloud machine."
}

// writeCloudProjectFilesUnavailable writes provider-appropriate 409 guidance for /file and /files (L1).
func (s *Server) writeCloudProjectFilesUnavailable(w http.ResponseWriter, proj protocol.Project, verb string) {
	if proj.LocalFolder {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, folderGone)
		return
	}
	if s.projectRepoSlug(proj) == "" {
		writeError(w, http.StatusConflict, "checkout_required", "Files for this Git host can be "+verb+" from a thread or a local device checkout.")
		return
	}
	writeError(w, http.StatusConflict, "github_app_missing", "Connect GitHub to "+verb+" this repository's files.")
}

// authorizeProjectFolderTarget checks that targetID belongs to the caller's workspace and that
// the caller may mutate project folder paths on it (TON-262):
//   - missing or foreign-workspace target -> 404
//   - another member's personal device or revoked device -> 403 (admins included)
//   - shared workspace target -> target owner or workspace admin (callerMayChangeTarget -> 403)
//   - caller's own personal device -> allowed
func (s *Server) authorizeProjectFolderTarget(w http.ResponseWriter, r *http.Request, targetID string) (protocol.ExecutionTarget, bool) {
	ctx := r.Context()
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "targetId is required")
		return protocol.ExecutionTarget{}, false
	}
	p := auth.FromContext(ctx)
	tgtCfg, err := s.db.GetTarget(ctx, targetID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return protocol.ExecutionTarget{}, false
	}
	if !s.inCallerWorkspace(p, tgtCfg.WorkspaceID) &&
		!(s.cfg.AuthMode != "jwt" && (tgtCfg.ID == db.DefaultLocalTargetID || strings.TrimSpace(tgtCfg.WorkspaceID) == "")) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return protocol.ExecutionTarget{}, false
	}
	if s.cfg.AuthMode == "jwt" && strings.TrimSpace(tgtCfg.NodeID) != "" {
		if n, nErr := s.db.GetNode(ctx, tgtCfg.NodeID); nErr != nil || strings.TrimSpace(n.WorkspaceID) == "" || !s.inCallerWorkspace(p, n.WorkspaceID) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return protocol.ExecutionTarget{}, false
		}
	}
	if !s.targetUsableBy(ctx, p, tgtCfg) {
		s.auditDenied(r, p, "project folder path change on non-owned personal device")
		writeError(w, http.StatusForbidden, "forbidden", "Only the device owner can change paths on a personal device")
		return protocol.ExecutionTarget{}, false
	}
	if !s.callerMayChangeTarget(w, r, tgtCfg) {
		return protocol.ExecutionTarget{}, false
	}
	return tgtCfg, true
}

// projectFolderExecAuthorized resolves the live runtime for an already-authorized target.
func (s *Server) projectFolderExecAuthorized(w http.ResponseWriter, tgtCfg protocol.ExecutionTarget) (target.ExecutionTarget, bool) {
	if tgtCfg.MachineID != "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cloud machines check projects out per thread; pick one of your devices")
		return nil, false
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return nil, false
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return nil, false
	}
	return execTarget, true
}
