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
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Project folders (TON-194): one project, up to protocol.MaxProjectFolders local folders. The
// primary is the thread's working directory (the project's own TargetID + Cwd and Locations);
// the others are extra roots the agent reads and edits in place. Like locations, the server only
// records paths; the code stays on the machines.

// projectFoldersFor builds Project.Folders for the caller (pure; unit-tested): the primary first,
// its paths = the project's locations, then every extra folder in order with its paths on the
// machines the caller may use. A project without folder rows (made by an older build) gets its
// one implicit primary.
func projectFoldersFor(p protocol.Project, rows []db.ProjectFolderRow, usable locationTargets) []protocol.ProjectFolder {
	primaryPaths := make([]protocol.ProjectFolderPath, 0, len(p.Locations))
	for _, l := range p.Locations {
		primaryPaths = append(primaryPaths, protocol.ProjectFolderPath{TargetID: l.TargetID, Path: l.Path})
	}
	out := make([]protocol.ProjectFolder, 0, len(rows)+1)
	havePrimary := false
	for _, r := range rows {
		if r.Primary {
			havePrimary = true
			out = append(out, protocol.ProjectFolder{ID: r.ID, Name: r.Name, Primary: true, Paths: primaryPaths})
			break
		}
	}
	if !havePrimary {
		if strings.TrimSpace(p.Cwd) == "" && len(rows) == 0 {
			// A cloud project with no extra folders has no local folder at all.
			return nil
		}
		out = append(out, protocol.ProjectFolder{
			ID:      "pf-" + p.ID,
			Name:    db.FolderNameFromPath(p.Cwd, p.Name),
			Primary: true,
			Paths:   primaryPaths,
		})
	}
	for _, r := range rows {
		if r.Primary {
			continue
		}
		paths := make([]protocol.ProjectFolderPath, 0, len(r.Paths))
		for _, fp := range r.Paths {
			if _, ok := usable[fp.TargetID]; ok {
				paths = append(paths, fp)
			}
		}
		out = append(out, protocol.ProjectFolder{ID: r.ID, Name: r.Name, RepoURL: r.RepoURL, Paths: paths})
	}
	return out
}

// withProjectFolders fills Folders (after Locations) on every project, one query for all.
func (s *Server) withProjectFolders(ctx context.Context, projects []protocol.Project, usable locationTargets) {
	ids := make([]string, 0, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	byProject, err := s.db.ListProjectFolders(ctx, ids)
	if err != nil {
		byProject = nil
	}
	for i := range projects {
		projects[i].Folders = projectFoldersFor(projects[i], byProject[projects[i].ID], usable)
	}
}

// folderCount is how many folders a project has (the implicit primary counts).
func (s *Server) folderCount(ctx context.Context, proj protocol.Project) (int, []db.ProjectFolderRow, error) {
	rows, err := s.db.ProjectFolders(ctx, proj.ID)
	if err != nil {
		return 0, nil, err
	}
	n := len(rows)
	hasPrimary := false
	for _, r := range rows {
		if r.Primary {
			hasPrimary = true
		}
	}
	if !hasPrimary {
		n++
	}
	return n, rows, nil
}

func writeTooManyFolders(w http.ResponseWriter) {
	writeError(w, http.StatusUnprocessableEntity, "too_many_folders",
		fmt.Sprintf("A project has at most %d folders.", protocol.MaxProjectFolders))
}

// samePathOnTarget reports whether a and b are the same folder on one machine as written
// (trailing slashes aside). resolveDirs answers the "~/x" vs "/Users/me/x" and symlink cases.
func samePathOnTarget(a, b string) bool {
	return sameDirPath(a, b)
}

// resolveDirs returns, per path, its physical absolute path on the machine (`pwd -P`, "~"
// expanded there), "" for a path that is not a directory. One shell call for all of them.
func resolveDirs(ctx context.Context, execTarget target.ExecutionTarget, paths []string) []string {
	out := make([]string, len(paths))
	if execTarget == nil || len(paths) == 0 {
		return out
	}
	var script strings.Builder
	idx := []int{}
	for i, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" || target.ValidateTargetPath(p) != nil {
			continue
		}
		idx = append(idx, i)
		script.WriteString(`p=` + target.ShellPathExpr(p) + `; if [ -d "$p" ]; then (cd -- "$p" && pwd -P) || echo; else echo; fi` + "\n")
	}
	if len(idx) == 0 {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(cctx, target.ExecRequest{Command: script.String(), Shell: true, Timeout: 8 * time.Second})
	if err != nil || res == nil || res.ExitCode != 0 {
		return out
	}
	lines := strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")
	for n, i := range idx {
		if n < len(lines) {
			if p := strings.TrimSpace(lines[n]); strings.HasPrefix(p, "/") {
				out[i] = p
			}
		}
	}
	return out
}

// takenSet is the folders a project already has on one machine, by written and physical path.
type takenSet struct{ written, physical []string }

func (t *takenSet) has(written, physical string) bool {
	for _, w := range t.written {
		if samePathOnTarget(w, written) {
			return true
		}
	}
	if physical != "" {
		for _, p := range t.physical {
			if p != "" && p == physical {
				return true
			}
		}
	}
	return false
}

func (t *takenSet) add(written, physical string) {
	t.written = append(t.written, written)
	t.physical = append(t.physical, physical)
}

func newTakenSet(ctx context.Context, execTarget target.ExecutionTarget, paths []string) *takenSet {
	return &takenSet{written: paths, physical: resolveDirs(ctx, execTarget, paths)}
}

type folderInput struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// folderRemote is the folder's origin URL with credentials stripped, "" for a plain folder.
func folderRemote(ctx context.Context, execTarget target.ExecutionTarget, path string) string {
	remote, err := folderOrigin(ctx, execTarget, path)
	if err != nil || target.ValidateRepoURL(remote) != nil {
		return "" // a local path or file:// remote is no repository to clone elsewhere
	}
	return remote
}

// projectFolderExec resolves the caller's machine for folder operations: a device or SSH host
// they may use (never a cloud machine, whose checkouts are per thread), online.
func (s *Server) projectFolderExec(w http.ResponseWriter, r *http.Request, targetID string) (protocol.ExecutionTarget, target.ExecutionTarget, bool) {
	ctx := r.Context()
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "targetId is required")
		return protocol.ExecutionTarget{}, nil, false
	}
	tgtCfg, err := s.db.GetTarget(ctx, targetID)
	if err != nil || !s.canAccessTarget(ctx, auth.FromContext(ctx), tgtCfg) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return protocol.ExecutionTarget{}, nil, false
	}
	if tgtCfg.MachineID != "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cloud machines check projects out per thread; pick one of your devices")
		return protocol.ExecutionTarget{}, nil, false
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return protocol.ExecutionTarget{}, nil, false
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return protocol.ExecutionTarget{}, nil, false
	}
	return tgtCfg, execTarget, true
}

// writeProject answers with the fresh project for the caller and tells every client.
func (s *Server) writeProject(w http.ResponseWriter, r *http.Request, projectID string, status int) {
	fresh, err := s.db.GetProject(r.Context(), projectID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	s.broadcastProjectsUpdated(fresh)
	writeJSON(w, status, s.withProjectLocationsOne(r, fresh))
}

// GET /api/projects/{id}/folders: the project's folders for the caller.
func (s *Server) handleListProjectFolders(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, proj).Folders)
}

// POST /api/projects/{id}/folders {targetId, folders:[{path, name?}]}: adds extra folders that
// exist on one of the caller's machines, in order. 422 past MaxProjectFolders (nothing added);
// 409 for a folder the project already has there. Workspace admins only (TON-262).
func (s *Server) handleAddProjectFolders(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	var in struct {
		TargetID string        `json:"targetId"`
		Folders  []folderInput `json:"folders"`
		// Path/Name: one folder, the short form.
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Path) != "" {
		in.Folders = append(in.Folders, folderInput{Path: in.Path, Name: in.Name})
	}
	if len(in.Folders) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "folders is required")
		return
	}
	ctx := r.Context()
	count, rows, err := s.folderCount(ctx, proj)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	if count+len(in.Folders) > protocol.MaxProjectFolders {
		writeTooManyFolders(w)
		return
	}
	for _, f := range in.Folders {
		if f.Name != "" {
			if err := target.ValidateProjectFolderName(f.Name); err != nil {
				writeError(w, http.StatusBadRequest, "validation_error", err.Error())
				return
			}
		}
		if err := target.ValidateProjectFolderPath(f.Path); err != nil {
			writeProjectFolderPathError(w, "path", err)
			return
		}
	}
	tgtCfg, execTarget, ok := s.projectFolderExec(w, r, in.TargetID)
	if !ok || s.refuseProjectPlace(ctx, w, proj, tgtCfg.ID) {
		return
	}
	// What the project already has on this machine (primary + extras), for duplicates: compared
	// as written and as the physical path there ("~/x" and "/Users/me/x" are the same folder).
	written := []string{}
	if p := s.projectCwdOnTarget(ctx, proj, tgtCfg.ID); p != "" {
		written = append(written, p)
	}
	for _, row := range rows {
		for _, fp := range row.Paths {
			if fp.TargetID == tgtCfg.ID {
				written = append(written, fp.Path)
			}
		}
	}
	taken := newTakenSet(ctx, execTarget, written)
	add := make([]db.ProjectFolderInput, 0, len(in.Folders))
	for _, f := range in.Folders {
		path := strings.TrimSpace(f.Path)
		if taken.has(path, "") {
			writeError(w, http.StatusConflict, "folder_exists", "The project already has "+path)
			return
		}
		resolved, physical, remote, rerr := resolveFolderOnTarget(ctx, execTarget, path)
		if errors.Is(rerr, errProjectFolderMissing) {
			writeError(w, http.StatusBadRequest, "path_missing", "No folder at "+path+" on "+tgtCfg.Name)
			return
		}
		if rerr != nil {
			writeProjectFolderPathError(w, "path", rerr)
			return
		}
		if taken.has(resolved, physical) {
			writeError(w, http.StatusConflict, "folder_exists", "The project already has "+path)
			return
		}
		taken.add(resolved, physical)
		name := strings.TrimSpace(f.Name)
		if name == "" {
			name = db.FolderNameFromPath(resolved, path)
		}
		add = append(add, db.ProjectFolderInput{Name: name, TargetID: tgtCfg.ID, Path: resolved, RepoURL: remote})
	}
	if !s.mayAddFolders(w, r, proj, execTarget, add) {
		return
	}
	if _, err := s.db.AddProjectFolders(ctx, proj, add); err != nil {
		if errors.Is(err, db.ErrTooManyFolders) {
			writeTooManyFolders(w)
			return
		}
		handleDBError(w, err, "project not found")
		return
	}
	s.writeProject(w, r, proj.ID, http.StatusOK)
}

// DELETE /api/projects/{id}/folders/{folderId}: removes an extra folder from the project (files
// stay). The primary can't be removed: make another folder primary first. Workspace admins only (TON-262).
func (s *Server) handleRemoveProjectFolder(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	folderID := strings.TrimSpace(chi.URLParam(r, "folderId"))
	_, rows, err := s.folderCount(r.Context(), proj)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	for _, row := range rows {
		if row.ID == folderID && row.Primary {
			writeError(w, http.StatusConflict, "primary_folder", "This is the primary folder. Make another folder primary first.")
			return
		}
	}
	if folderID == "pf-"+proj.ID {
		writeError(w, http.StatusConflict, "primary_folder", "This is the primary folder. Make another folder primary first.")
		return
	}
	if err := s.db.RemoveProjectFolder(r.Context(), proj.ID, folderID); err != nil {
		handleDBError(w, err, "folder not found")
		return
	}
	s.writeProject(w, r, proj.ID, http.StatusOK)
}

// POST /api/projects/{id}/folders/{folderId}/primary {targetId?}: makes the folder the primary
// (the thread working directory). The project's home moves to a machine where the folder is: the
// current home machine when it is there, else targetId, else the first one the caller may use.
// Workspace admins only (TON-262).
func (s *Server) handleSetPrimaryProjectFolder(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	var in struct {
		TargetID string `json:"targetId"`
	}
	_ = decodeJSON(r, &in)
	ctx := r.Context()
	folderID := strings.TrimSpace(chi.URLParam(r, "folderId"))
	withFolders := s.withProjectLocationsOne(r, proj)
	var folder *protocol.ProjectFolder
	for i := range withFolders.Folders {
		if withFolders.Folders[i].ID == folderID {
			folder = &withFolders.Folders[i]
		}
	}
	if folder == nil {
		writeError(w, http.StatusNotFound, "not_found", "folder not found")
		return
	}
	if folder.Primary {
		s.writeProject(w, r, proj.ID, http.StatusOK)
		return
	}
	home := ""
	for _, want := range []string{strings.TrimSpace(proj.TargetID), strings.TrimSpace(in.TargetID)} {
		if want == "" {
			continue
		}
		for _, p := range folder.Paths {
			if p.TargetID == want {
				home = want
				break
			}
		}
		if home != "" {
			break
		}
	}
	if home == "" && len(folder.Paths) > 0 {
		home = folder.Paths[0].TargetID
	}
	if home == "" {
		writeError(w, http.StatusConflict, "folder_not_here", "That folder isn't on any of your machines yet. Locate it first.")
		return
	}
	after := proj
	if proj.RepoURL != "" {
		after = s.withAddress(proj, folder.RepoURL) // the address goes with its folder (SwapPrimaryFolder)
	}
	if after.LocalFolder && !s.mayBecomeFolder(w, r, proj) {
		return
	}
	if s.refuseProjectPlace(ctx, w, after, home) {
		return
	}
	if err := s.db.SwapPrimaryFolder(ctx, proj, folderID, home); err != nil {
		handleDBError(w, err, "folder not found")
		return
	}
	if s.cloud != nil {
		s.cloud.DeleteReleasedSnapshots() // the old repository's snapshots, when it was the last user (TON-212)
	}
	s.detectDefaultBranch(ctx, proj.ID)
	s.writeProject(w, r, proj.ID, http.StatusOK)
}

// PUT /api/projects/{id}/folders/{folderId}/paths/{targetId} {path}: records where the folder is
// on one of the caller's machines (Locate on a "Not on <machine>" row). The primary's paths are
// the project's locations (POST /locations); this sets extra folders only. Gated by personal-device
// ownership and callerMayChangeTarget (TON-262).
func (s *Server) handlePutProjectFolderPath(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	tgtCfg, ok := s.authorizeProjectFolderTarget(w, r, chi.URLParam(r, "targetId"))
	if !ok {
		return
	}
	var in struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()
	folderID := strings.TrimSpace(chi.URLParam(r, "folderId"))
	_, rows, err := s.folderCount(ctx, proj)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	var row *db.ProjectFolderRow
	for i := range rows {
		if rows[i].ID == folderID {
			row = &rows[i]
		}
	}
	if row == nil {
		writeError(w, http.StatusNotFound, "not_found", "folder not found")
		return
	}
	if row.Primary {
		writeError(w, http.StatusConflict, "primary_folder", "The primary folder's machines are the project's locations.")
		return
	}
	path := strings.TrimSpace(in.Path)
	if err := target.ValidateProjectFolderPath(path); err != nil {
		writeProjectFolderPathError(w, "path", err)
		return
	}
	execTarget, ok := s.projectFolderExecAuthorized(w, tgtCfg)
	if !ok || s.refuseProjectPlace(ctx, w, proj, tgtCfg.ID) {
		return
	}
	resolved, _, remote, rerr := resolveFolderOnTarget(ctx, execTarget, path)
	if errors.Is(rerr, errProjectFolderMissing) {
		writeError(w, http.StatusBadRequest, "path_missing", "No folder at "+path+" on "+tgtCfg.Name)
		return
	}
	if rerr != nil {
		writeProjectFolderPathError(w, "path", rerr)
		return
	}
	var address *string
	if tgtCfg.ID == proj.TargetID && (remote == "" || !strings.EqualFold(httpsAddress(remote), httpsAddress(row.RepoURL))) {
		// On the project's own machine this is another repository: the rule for adding one.
		moved := []db.ProjectFolderInput{{Name: row.Name, TargetID: tgtCfg.ID, Path: resolved, RepoURL: remote}}
		if !s.mayAddFolders(w, r, proj, execTarget, moved) {
			return
		}
		address = &moved[0].RepoURL
		if p := auth.FromContext(ctx); !strings.EqualFold(httpsAddress(*address), httpsAddress(row.RepoURL)) && !s.canEditProjectGitAddress(p, proj) {
			s.auditDenied(r, p, "git address of a folder in project "+proj.ID)
			writeError(w, http.StatusForbidden, "admin_only", adminOnlyMessage)
			return
		}
	}
	if err := s.db.PutProjectFolderPath(ctx, proj, folderID, tgtCfg.ID, resolved, address); err != nil {
		handleDBError(w, err, "folder not found")
		return
	}
	s.writeProject(w, r, proj.ID, http.StatusOK)
}

// DELETE /api/projects/{id}/folders/{folderId}/paths/{targetId}: forgets where an extra folder
// is on one machine (files stay); the folder shows "Not on <machine>" there. Gated by
// personal-device ownership and callerMayChangeTarget (TON-262).
func (s *Server) handleDeleteProjectFolderPath(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	tgtCfg, ok := s.authorizeProjectFolderTarget(w, r, chi.URLParam(r, "targetId"))
	if !ok {
		return
	}
	ctx := r.Context()
	folderID := strings.TrimSpace(chi.URLParam(r, "folderId"))
	_, rows, err := s.folderCount(ctx, proj)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	found := false
	for _, row := range rows {
		if row.ID == folderID && !row.Primary {
			found = true
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "folder not found")
		return
	}
	if err := s.db.DeleteProjectFolderPath(ctx, folderID, tgtCfg.ID); err != nil {
		handleDBError(w, err, "folder not found")
		return
	}
	s.writeProject(w, r, proj.ID, http.StatusOK)
}

// resolveExtraFolders checks the extra folders given at create time (POST /api/projects
// folders[1:]) on the project's machine before the project exists, so a missing one creates
// nothing. Duplicates of the primary or of each other are dropped. When requireGitRoot is true,
// every folder must be verified as a real Git repository root (M6).
func resolveExtraFolders(ctx context.Context, execTarget target.ExecutionTarget, targetID, primary string, extra []string, requireGitRoot bool) ([]db.ProjectFolderInput, error) {
	if len(extra) == 0 {
		return nil, nil
	}
	if execTarget == nil {
		return nil, errors.New("Your device is offline")
	}
	taken := newTakenSet(ctx, execTarget, []string{primary})
	add := make([]db.ProjectFolderInput, 0, len(extra))
	for _, raw := range extra {
		path := strings.TrimSpace(raw)
		if path == "" || taken.has(path, "") {
			continue
		}
		var (
			resolved, physical, remote string
			rerr                       error
		)
		if requireGitRoot {
			resolved, physical, rerr = verifyGitRootOnTarget(ctx, execTarget, path)
			if rerr == nil {
				remote = folderRemote(ctx, execTarget, resolved)
			}
		} else {
			resolved, physical, remote, rerr = resolveFolderOnTarget(ctx, execTarget, path)
		}
		if errors.Is(rerr, errProjectFolderMissing) {
			return nil, fmt.Errorf("No folder at %s", path)
		}
		if errors.Is(rerr, errProjectFolderNotGitRepo) {
			return nil, fmt.Errorf("%w: %s", errProjectFolderNotGitRepo, path)
		}
		if rerr != nil {
			return nil, rerr
		}
		if taken.has(resolved, physical) {
			continue
		}
		taken.add(resolved, physical)
		add = append(add, db.ProjectFolderInput{Name: db.FolderNameFromPath(resolved, path), TargetID: targetID, Path: resolved, RepoURL: remote})
	}
	return add, nil
}

// detectDefaultBranch sets the project's default branch to the primary folder's current branch
// (after Make primary): best effort, left empty for a plain folder or an offline machine.
func (s *Server) detectDefaultBranch(ctx context.Context, projectID string) {
	proj, err := s.db.GetProject(ctx, projectID)
	if err != nil || strings.TrimSpace(proj.TargetID) == "" || strings.TrimSpace(proj.Cwd) == "" {
		return
	}
	tgtCfg, err := s.db.GetTarget(ctx, proj.TargetID)
	if err != nil {
		return
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return
	}
	bctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := execTarget.ListBranches(bctx, proj.Cwd)
	if err != nil || list == nil {
		return
	}
	branch := strings.TrimSpace(list.Current)
	if branch == "" || branch == "HEAD" {
		branch = strings.TrimSpace(list.DefaultBranch)
	}
	if branch == "" || target.ValidateBranchName(branch) != nil {
		return
	}
	proj.DefaultBranch = branch
	_, _ = s.db.UpdateProject(ctx, proj)
}
