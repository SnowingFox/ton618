package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A folder that a request names must belong to its thread, or to a project that the caller sees (TON-504). Every endpoint
// that takes a folder asks here.

// askedFolder finds the folder that a request names on tgt, "" = the default one. A folder that the caller may not use gets
// the same answer as one that isn't there.
func (s *Server) askedFolder(w http.ResponseWriter, r *http.Request, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, cwd string) (target.Place, bool) {
	if cwd = firstNonEmptyString(strings.TrimSpace(cwd), strings.TrimSpace(tgt.DefaultCwd)); cwd == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
		return target.Place{}, false
	}
	allowed, err := s.usableFolders(r, tgt, cwd)
	if err != nil {
		handleDBError(w, err, "folder not found")
		return target.Place{}, false
	}
	return foundFolder(w, r, exec, cwd, allowed)
}

// targetToRead resolves {id} for a request that looks at files: the running sandbox of the thread, or the computer.
func (s *Server) targetToRead(w http.ResponseWriter, r *http.Request) (protocol.ExecutionTarget, target.ExecutionTarget, bool) {
	tgt, err := s.db.GetTarget(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		handleDBError(w, err, "target not found")
		return tgt, nil, false
	}
	rt, tgt, ok := s.targetRuntimeFor(r, tgt)
	switch {
	case ok:
	case tgt.Kind == protocol.TargetKindCloud:
		writeSandboxNotRunning(w)
		return tgt, nil, false
	case tgt.MachineID != "" && s.machineAsleep(r.Context(), tgt.ID):
		writeMachineAsleep(w)
		return tgt, nil, false
	default:
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return tgt, nil, false
	}
	exec, err := rt.Target(tgt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return tgt, nil, false
	}
	return tgt, exec, true
}

// folderForBranches: on a computer the branches of every folder can be listed, names only, because it may be one that is
// being picked for a new project. In a sandbox the folder is the thread's.
func (s *Server) folderForBranches(w http.ResponseWriter, r *http.Request, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, cwd string) (target.Place, bool) {
	if isCloudTargetID(tgt.ID) {
		return s.askedFolder(w, r, tgt, exec, cwd)
	}
	return foundFolder(w, r, exec, cwd, target.AllowedFolders{Anywhere: true})
}

func foundFolder(w http.ResponseWriter, r *http.Request, exec target.ExecutionTarget, cwd string, allowed target.AllowedFolders) (target.Place, bool) {
	place, err := target.FindFolder(r.Context(), exec.ExecOnce, cwd, allowed)
	if err != nil {
		writePlaceError(w, err, "cwd_not_found", "folder not found")
	}
	return place, err == nil
}

// folderIfThere is askedFolder for what also works without a folder: "" when there is none for the caller. anywhere: they
// use every folder of the computer.
func (s *Server) folderIfThere(w http.ResponseWriter, r *http.Request, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, cwd string) (folder string, anywhere, ok bool) {
	if cwd = firstNonEmptyString(strings.TrimSpace(cwd), strings.TrimSpace(tgt.DefaultCwd)); cwd == "" {
		return "", false, true
	}
	allowed, err := s.usableFolders(r, tgt, cwd)
	if err != nil {
		handleDBError(w, err, "folder not found")
		return "", false, false
	}
	place, err := target.FindFolder(r.Context(), exec.ExecOnce, cwd, allowed)
	if err != nil && !errors.Is(err, target.ErrNoSuchPlace) {
		writePlaceError(w, err, "", "")
		return "", false, false
	}
	return place.Path, allowed.Anywhere, true
}

func writePlaceError(w http.ResponseWriter, err error, code, missing string) {
	switch {
	case errors.Is(err, target.ErrNoSuchPlace):
		writeError(w, http.StatusNotFound, code, missing)
	case errors.Is(err, errNodeOffline):
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
	default:
		writeError(w, http.StatusInternalServerError, "folder_lookup_failed", "couldn't look up the folder on the device")
	}
}

// usableFolders are the folders on tgt that the request may use. cwd is the one it names.
//   - In a sandbox: those of its thread, which withCloudThread checks.
//   - On a computer: every folder for its owner. For others who may use it, those of the thread that is named or works in cwd,
//     and those of the projects they see.
func (s *Server) usableFolders(r *http.Request, tgt protocol.ExecutionTarget, cwd string) (target.AllowedFolders, error) {
	ctx, p := r.Context(), auth.FromContext(r.Context())
	threadID := strings.TrimSpace(r.URL.Query().Get("threadId"))
	if isCloudTargetID(tgt.ID) {
		if threadID = cloudThreadOf(s.withCloudThread(r)); threadID == "" {
			return target.AllowedFolders{}, nil
		}
	} else if s.usesWholeComputer(r, tgt) {
		return target.AllowedFolders{Anywhere: true}, nil
	}
	var out []string
	var threads []protocol.Thread
	if threadID != "" {
		th, err := s.db.GetThread(ctx, threadID)
		if err != nil {
			return target.AllowedFolders{}, err
		}
		threads = append(threads, th)
	} else {
		var err error
		if threads, err = s.db.ThreadsAtCwd(ctx, tgt.WorkspaceID, tgt.ID, cwd); err != nil {
			return target.AllowedFolders{}, err
		}
		if p.Kind == auth.PrincipalTurn { // an agent's own thread always counts
			if own, err := s.db.GetThread(ctx, p.ThreadID); err == nil {
				threads = append(threads, own)
			}
		}
		projects, err := s.db.ListProjects(ctx, tgt.WorkspaceID, false)
		if err != nil {
			return target.AllowedFolders{}, err
		}
		if out, err = s.foldersOfProjects(ctx, s.visibleProjects(p, projects), tgt.ID); err != nil {
			return target.AllowedFolders{}, err
		}
		if tgt.MachineID == "" && path.Clean(cwd) == path.Clean(tgt.DefaultCwd) { // where a thread without a project starts
			out = append(out, cwd)
		}
	}
	for _, th := range threads {
		if !isCloudTargetID(tgt.ID) && !s.mayUseThreadFolder(r, p, th, tgt.ID) {
			continue
		}
		own, err := s.foldersOfThread(ctx, th, tgt)
		if err != nil {
			return target.AllowedFolders{}, err
		}
		out = append(out, own...)
	}
	allowed := target.AllowedFolders{Folders: out}
	if isCloudTargetID(tgt.ID) && len(threads) == 1 {
		// The captain's Drive in the sandbox is for those who may read it, as for pictures.
		if id := s.driveCaptainIDForImageThread(ctx, threads[0]); id != "" && !s.canReadCaptainDriveForImage(r, tgt.WorkspaceID, id) {
			allowed.Without = drive.SandboxDriveDirName
		}
	}
	return allowed, nil
}

// usesWholeComputer: tgt is the caller's own computer.
func (s *Server) usesWholeComputer(r *http.Request, tgt protocol.ExecutionTarget) bool {
	return !isCloudTargetID(tgt.ID) && (s.cfg.AuthMode != "jwt" || s.targetOwnedBy(r.Context(), auth.FromContext(r.Context()), tgt))
}

// mayUseThreadFolder: looking needs the right to open the thread, everything else the right to write in it.
func (s *Server) mayUseThreadFolder(r *http.Request, p auth.Principal, th protocol.Thread, targetID string) bool {
	if firstNonEmptyString(th.TargetID, db.DefaultLocalTargetID) != targetID || !s.canAccessThread(p, th) {
		return false
	}
	return r.Method == http.MethodGet || r.Method == http.MethodHead || s.canWriteThread(r.Context(), writerPrincipal(r), th)
}

// foldersOfThread are the folder a thread works in, its project's, and a captain's home for the captain itself.
func (s *Server) foldersOfThread(ctx context.Context, th protocol.Thread, tgt protocol.ExecutionTarget) ([]string, error) {
	if parent, ok := s.sideThreadParent(ctx, th); ok {
		th = parent
	}
	var out []string
	inCloud := isCloudTargetID(tgt.ID) || tgt.MachineID != ""
	if inCloud {
		out = append(out, th.WorktreePath, th.Cwd)
		if isCloudTargetID(tgt.ID) && firstNonEmptyString(out...) == "" { // a cloud machine can have other people's work there
			out = append(out, protocol.MachineWorkspaceRoot)
		}
	} else if folder, err := s.folderRules().ThreadFolder(ctx, th, tgt, nil); err == nil {
		out = append(out, folder.Cwd)
		if !folder.Moved {
			out = append(out, th.Cwd)
		}
	}
	if th.IsCaptain {
		out = append(out, th.BotHome)
	}
	// In the cloud the thread names its folder itself. What a project stores is about computers.
	if inCloud || strings.TrimSpace(th.ProjectID) == "" {
		return out, nil
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if errors.Is(err, db.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	folders, err := s.foldersOfProjects(ctx, []protocol.Project{proj}, tgt.ID)
	return append(out, folders...), err
}

// foldersOfProjects are all folders of the projects on one computer.
func (s *Server) foldersOfProjects(ctx context.Context, projects []protocol.Project, targetID string) ([]string, error) {
	var out, ids []string
	for _, p := range projects {
		ids = append(ids, p.ID)
		if p.TargetID == targetID {
			out = append(out, p.Cwd)
		}
	}
	checkouts, err := s.db.ListProjectCheckouts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, c := range checkouts {
		if c.TargetID == targetID {
			out = append(out, c.Path)
		}
	}
	byProject, err := s.db.ListProjectFolders(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, folders := range byProject {
		for _, f := range folders {
			for _, p := range f.Paths {
				if p.TargetID == targetID {
					out = append(out, p.Path)
				}
			}
		}
	}
	return out, nil
}

// foldersToPick lists folders by name for a new project, which can be anywhere on a computer. In a sandbox there is
// nothing to pick.
func foldersToPick(ctx context.Context, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, query string, limit int) ([]protocol.DirEntry, error) {
	if isCloudTargetID(tgt.ID) {
		return []protocol.DirEntry{}, nil
	}
	parent, q := "~", strings.TrimSpace(query)
	byPath := q == "~" || strings.HasPrefix(q, "~/") || strings.HasPrefix(q, "/")
	if byPath {
		switch parent = q; { // the same folder that ListDirs looks in
		case q != "~" && !strings.HasSuffix(q, "/"):
			parent = path.Dir(path.Clean(q))
		case strings.HasPrefix(q, "/"):
			parent = path.Clean(q)
		}
	}
	place, err := target.FindFolder(ctx, exec.ExecOnce, parent, target.AllowedFolders{Anywhere: true})
	if errors.Is(err, target.ErrNoSuchPlace) {
		return []protocol.DirEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	dirs, err := exec.ListDirs(ctx, query, limit)
	return slices.DeleteFunc(dirs, func(d protocol.DirEntry) bool {
		if byPath { // these are in parent, which can be a link
			return !place.Shows(path.Base(d.Path))
		}
		return !place.Shows(d.Path)
	}), err
}

// shownFiles are the files of a folder without those in places that nobody reads.
func shownFiles(folder target.Place, paths []string) []protocol.TargetFileEntry {
	out := make([]protocol.TargetFileEntry, 0, len(paths))
	for _, p := range paths {
		if folder.Shows(p) {
			out = append(out, protocol.TargetFileEntry{Path: p, Name: path.Base(strings.ReplaceAll(p, "\\", "/"))})
		}
	}
	return out
}

// hidePrivateChanges leaves out what a repository around a home folder says about the places in it that nobody reads.
func hidePrivateChanges(place target.Place, st *protocol.GitStatusAndDiff) {
	shows := func(p, old string) bool {
		return place.Shows(st.Root+"/"+p) && (old == "" || place.Shows(st.Root+"/"+old))
	}
	st.Files = slices.DeleteFunc(st.Files, func(f protocol.GitFileChange) bool { return !shows(f.Path, f.OldPath) })
	st.Diffs = slices.DeleteFunc(st.Diffs, func(d protocol.DiffFileSummary) bool { return !shows(d.Path, d.OldPath) })
}
