package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Project locations (TON-161): one project can be checked out on several of a person's own
// machines. The server only relays to those machines and records where the checkout lives
// (project_checkouts, plus the project's own target_id/cwd); it never stores the code.

// locationTargets is the set of targets the caller may see a project location on: their
// workspace's device, SSH and local targets they can use (a teammate's personal device is
// never included). Cloud machines are left out: their checkouts are per-thread scratch space.
type locationTargets map[string]protocol.ExecutionTarget

func (s *Server) callerLocationTargets(ctx context.Context, p auth.Principal, workspaceID string) locationTargets {
	out := locationTargets{}
	if s.db == nil {
		return out
	}
	items, err := s.db.ListTargets(ctx, workspaceID)
	if err != nil {
		return out
	}
	// In local mode the built-in Local Machine target is the owner's own computer whatever
	// workspace it was seeded in (canAccessTarget's exemption).
	if s.cfg.AuthMode != "jwt" {
		if _, ok := findTarget(items, db.DefaultLocalTargetID); !ok {
			if t, err := s.db.GetTarget(ctx, db.DefaultLocalTargetID); err == nil {
				items = append(items, t)
			}
		}
	}
	for _, t := range s.visibleTargets(ctx, p, items) {
		if t.MachineID != "" {
			continue
		}
		if !s.canAccessTarget(ctx, p, t) {
			continue
		}
		out[t.ID] = t
	}
	return out
}

func findTarget(items []protocol.ExecutionTarget, id string) (protocol.ExecutionTarget, bool) {
	for _, t := range items {
		if t.ID == id {
			return t, true
		}
	}
	return protocol.ExecutionTarget{}, false
}

// withProjectLocations fills Locations on every project for the caller: the project's own
// target first (when the caller may use it), then each recorded checkout on a target they may
// use, oldest first. One query for all projects.
func (s *Server) withProjectLocations(r *http.Request, projects []protocol.Project) []protocol.Project {
	if len(projects) == 0 || s.db == nil {
		return projects
	}
	ctx := r.Context()
	usable := s.callerLocationTargets(ctx, auth.FromContext(ctx), s.callerWorkspaceID(r))
	projects = append([]protocol.Project(nil), projects...)
	ids := make([]string, 0, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	rows, err := s.db.ListProjectCheckouts(ctx, ids)
	if err != nil {
		rows = nil
	}
	byProject := map[string][]db.ProjectCheckoutRow{}
	for _, row := range rows {
		byProject[row.ProjectID] = append(byProject[row.ProjectID], row)
	}
	for i := range projects {
		projects[i].Locations = projectLocationsFor(projects[i], byProject[projects[i].ID], usable)
	}
	s.withProjectFolders(ctx, projects, usable)
	for i := range projects {
		p := &projects[i]
		id := strings.TrimSpace(p.TargetID)
		if _, ok := usable[id]; ok || id == "" || isCloudTargetID(id) {
			continue
		}
		// Both persisted and implicit primary folders default to the last
		// segment of Cwd. Keep custom labels and authorized secondary paths.
		for j, folder := range p.Folders {
			if folder.Primary && folder.Name == db.FolderNameFromPath(p.Cwd, p.Name) {
				p.Folders[j].Name = p.Name
			}
		}
		p.TargetID, p.Cwd = "", ""
	}
	return projects
}

func (s *Server) withProjectLocationsOne(r *http.Request, p protocol.Project) protocol.Project {
	return s.withProjectLocations(r, []protocol.Project{p})[0]
}

// projectLocationsFor is the pure part of withProjectLocations (unit-tested).
func projectLocationsFor(p protocol.Project, rows []db.ProjectCheckoutRow, usable locationTargets) []protocol.ProjectLocation {
	out := make([]protocol.ProjectLocation, 0, len(rows)+1)
	primary := strings.TrimSpace(p.TargetID)
	if primary != "" && strings.TrimSpace(p.Cwd) != "" {
		if _, ok := usable[primary]; ok {
			out = append(out, protocol.ProjectLocation{TargetID: primary, Path: p.Cwd, Primary: true})
		}
	}
	for _, row := range rows {
		if row.TargetID == primary {
			continue // the project's own target: its cwd is the location
		}
		if _, ok := usable[row.TargetID]; !ok {
			continue
		}
		out = append(out, protocol.ProjectLocation{
			TargetID:  row.TargetID,
			Path:      row.Path,
			Legacy:    row.Legacy,
			UpdatedAt: row.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// projectCwdOnTarget is where the project lives on targetID: its own path on its own target,
// else the recorded checkout there, else "" (the turn clones a repository project on demand).
func (s *Server) projectCwdOnTarget(ctx context.Context, proj protocol.Project, targetID string) string {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return ""
	}
	if strings.TrimSpace(proj.TargetID) == targetID {
		return strings.TrimSpace(proj.Cwd)
	}
	if s.db == nil {
		return ""
	}
	if p, _, err := s.db.GetProjectCheckoutPath(ctx, proj.ID, targetID); err == nil {
		return strings.TrimSpace(p)
	}
	return ""
}

// POST /api/projects/{id}/locations {targetId, path?, clone?}: records that the project lives
// on one more of the caller's machines. An existing folder is recorded as is; a missing one is
// cloned from the project's repository (a project without one needs an existing folder).
func (s *Server) handleAddProjectLocation(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	var in struct {
		TargetID string `json:"targetId"`
		Path     string `json:"path"`
		Clone    bool   `json:"clone"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()
	targetID := strings.TrimSpace(in.TargetID)
	if targetID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "targetId is required")
		return
	}
	tgtCfg, err := s.db.GetTarget(ctx, targetID)
	if err != nil || !s.canAccessTarget(ctx, auth.FromContext(ctx), tgtCfg) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	if !s.callerMayChangeTarget(w, r, tgtCfg) {
		return
	}
	if tgtCfg.MachineID != "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cloud machines check projects out per thread; pick one of your devices")
		return
	}
	if targetID == strings.TrimSpace(proj.TargetID) {
		writeError(w, http.StatusConflict, "already_primary", "the project already lives on "+tgtCfg.Name)
		return
	}
	path := strings.TrimSpace(in.Path)
	repoURL := strings.TrimSpace(proj.RepoURL)
	if path == "" && repoURL != "" {
		path = protocol.WorkbenchCheckoutPath(proj)
	}
	if path == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "path is required")
		return
	}
	if err := target.ValidateTargetPath(path); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "path: "+err.Error())
		return
	}

	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}

	exists, resolved := dirExistsOnTarget(ctx, execTarget, path)
	switch {
	case exists:
		// Keep what the person chose ("~/dev/web" reads better than its /Users/… form, and
		// "~" expands on the device every time); only a relative path is pinned to its
		// absolute form.
		if resolved != "" && !strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "/") {
			path = resolved
		}
	case repoURL != "":
		wsID := s.callerWorkspaceID(r)
		uid := s.callerUserID(r)
		var candUIDs []string
		if uid != "" {
			candUIDs = append(candUIDs, uid)
		}
		if proj.ShareCreatorGitToken {
			if creatorID := s.verifiedWorkspaceUser(ctx, wsID, proj.CreatedByUserID); creatorID != "" && creatorID != uid {
				candUIDs = append(candUIDs, creatorID)
			}
		}
		// Try the caller's own token first; only fall back to the verified project creator's token
		// when the creator explicitly enabled ShareCreatorGitToken on this project.
		var cloned string
		var cerr error
		clonedOK := false
		for _, candUID := range candUIDs {
			p, viaToken, err := s.cloneWithHostToken(ctx, execTarget, wsID, candUID, repoURL, path, proj.DefaultBranch)
			if !viaToken {
				continue
			}
			if err == nil {
				cloned, cerr, clonedOK = p, nil, true
				break
			}
			cerr = err
		}
		if !clonedOK {
			if cerr == nil {
				cloned, cerr = target.CloneRepo(ctx, execTarget, repoURL, path, proj.DefaultBranch)
			}
		}
		if cerr != nil {
			writeError(w, http.StatusBadGateway, "clone_failed", cerr.Error())
			return
		}
		path = cloned
	default:
		writeError(w, http.StatusBadRequest, "path_missing", "No folder at "+path+" on "+tgtCfg.Name)
		return
	}

	if err := s.db.PutProjectCheckoutPath(ctx, proj.ID, targetID, path, false); err != nil {
		handleDBError(w, err, "record location failed")
		return
	}
	s.broadcastProjectsUpdated(proj.WorkspaceID)
	fresh, err := s.db.GetProject(ctx, proj.ID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, fresh))
}

// DELETE /api/projects/{id}/locations/{targetId}: forgets where the project lives on that
// machine (files are never touched). Forgetting the project's own target moves its home to
// another location the caller can use; the last one can't be forgotten.
func (s *Server) handleRemoveProjectLocation(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	ctx := r.Context()
	targetID := strings.TrimSpace(chi.URLParam(r, "targetId"))
	tgtCfg, err := s.db.GetTarget(ctx, targetID)
	if err != nil || !s.canAccessTarget(ctx, auth.FromContext(ctx), tgtCfg) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	if !s.callerMayChangeTarget(w, r, tgtCfg) {
		return
	}

	if targetID != strings.TrimSpace(proj.TargetID) {
		if _, _, err := s.db.GetProjectCheckoutPath(ctx, proj.ID, targetID); err != nil {
			writeError(w, http.StatusNotFound, "not_found", "location not found")
			return
		}
		if err := s.db.DeleteProjectCheckout(ctx, proj.ID, targetID); err != nil {
			handleDBError(w, err, "forget location failed")
			return
		}
	} else {
		// Removing or replacing a project's home target on a shared target affects every teammate
		// in the workspace: require a workspace admin even when the caller added that shared device
		// (TON-298).
		isPersonal := s.isPersonalDeviceTarget(ctx, tgtCfg)
		if !isPersonal && !s.requireWorkspaceConfigAdmin(w, r) {
			return
		}
		// The project's home: promote another location the caller may use. When replacing a shared
		// home target, prefer another shared target if one exists so teammates keep shared access.
		withLocs := s.withProjectLocationsOne(r, proj)
		var next *protocol.ProjectLocation
		if !isPersonal {
			for i := range withLocs.Locations {
				if withLocs.Locations[i].Primary {
					continue
				}
				if cand, cErr := s.db.GetTarget(ctx, withLocs.Locations[i].TargetID); cErr == nil && !s.isPersonalDeviceTarget(ctx, cand) {
					next = &withLocs.Locations[i]
					break
				}
			}
		}
		if next == nil {
			for i := range withLocs.Locations {
				if !withLocs.Locations[i].Primary {
					next = &withLocs.Locations[i]
					break
				}
			}
		}
		if next == nil {
			writeError(w, http.StatusConflict, "last_location", "This is the only place the project lives. Delete the project instead.")
			return
		}
		proj.TargetID = next.TargetID
		proj.Cwd = next.Path
		if _, err := s.db.UpdateProject(ctx, proj); err != nil {
			handleDBError(w, err, "project not found")
			return
		}
		if err := s.db.DeleteProjectCheckout(ctx, proj.ID, next.TargetID); err != nil {
			handleDBError(w, err, "forget location failed")
			return
		}
	}
	s.broadcastProjectsUpdated(proj.WorkspaceID)
	fresh, err := s.db.GetProject(ctx, proj.ID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, fresh))
}

// dirExistsOnTarget reports whether path is a directory on the target and, when it is, its
// absolute path there ("~" expanded on the target).
func dirExistsOnTarget(ctx context.Context, execTarget target.ExecutionTarget, path string) (bool, string) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(cctx, target.ExecRequest{
		Command: `p=` + target.ShellPathExpr(path) + `; [ -d "$p" ] && cd -- "$p" && pwd -P`,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil || res == nil || res.ExitCode != 0 {
		return false, ""
	}
	return true, strings.TrimSpace(res.Stdout)
}

// sameDirPath compares two target paths ignoring surrounding space and trailing slashes.
func sameDirPath(a, b string) bool {
	a = strings.TrimRight(strings.TrimSpace(a), "/")
	b = strings.TrimRight(strings.TrimSpace(b), "/")
	return a != "" && a == b
}
