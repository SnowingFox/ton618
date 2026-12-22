package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A project only one person sees (TON-369, Project.OnlyUserID). It is made from a Git folder whose
// remote is missing or can't be reached with that person's account. canAccessProject hides it from
// everybody else, admins included, and everything about it asks canAccessProject. Its threads are
// private (a trigger on threads, 091). Until its address is saved it runs on its device only.

const (
	errCodeOnlyYouProject = "project_only_you"
	errCodeDeviceOnly     = "project_device_only"
)

// maySeeOnly reports whether p is the one person something belongs to ("" = it is everybody's).
func (s *Server) maySeeOnly(p auth.Principal, onlyUserID string) bool {
	return onlyUserID == "" || onlyUserID == s.principalUserID(p)
}

// visibleProjects keeps what p may see.
func (s *Server) visibleProjects(p auth.Principal, items []protocol.Project) []protocol.Project {
	out := make([]protocol.Project, 0, len(items))
	for _, proj := range items {
		if s.canAccessProject(p, proj) {
			out = append(out, proj)
		}
	}
	return out
}

// canDecideForProject: a project's Git address and its removal are for workspace admins, and in a
// project of one person for that person, because no admin sees it. Instructions, scripts and defaults
// stay with admins (TON-126) in both: sharing the project would put them into everybody's turns.
func (s *Server) canDecideForProject(p auth.Principal, proj protocol.Project) bool {
	if !s.canAccessProject(p, proj) {
		return false
	}
	return s.canChangeWorkspaceConfig(p) || (proj.OnlyUserID != "" && p.Kind == auth.PrincipalUser)
}

// onlyUserOf is the person a project belongs to. ok is false when it can't be read.
func (s *Server) onlyUserOf(ctx context.Context, projectID string) (onlyUserID string, ok bool) {
	if projectID = strings.TrimSpace(projectID); projectID == "" || s.db == nil {
		return "", true
	}
	proj, err := s.db.GetProject(ctx, projectID)
	return proj.OnlyUserID, err == nil
}

// scopeToProject narrows ev to the one person who sees the project. False: nobody may get it.
func (s *Server) scopeToProject(ctx context.Context, ev *protocol.WorkspaceEvent, projectID string) bool {
	only, ok := s.onlyUserOf(ctx, projectID)
	return ok && (only == "" || intersectDeviceAudience(ev, []string{only}))
}

// Places in the cloud that don't exist yet, for refuseCloudProject.
const (
	newSandbox      = "new-sandbox"
	newCloudMachine = "new-cloud-machine"
)

// refuseCloudProject answers 409 when the project can't run on targetID because that is in the cloud.
func (s *Server) refuseCloudProject(ctx context.Context, w http.ResponseWriter, projectID, targetID string) bool {
	if projectID = strings.TrimSpace(projectID); projectID == "" || s.db == nil {
		return false
	}
	place := protocol.ExecutionTarget{ID: targetID}
	switch {
	case targetID == newSandbox, isCloudTargetID(targetID):
		place.Kind = protocol.TargetKindCloud
	case targetID == newCloudMachine:
		place.MachineID = targetID
	default:
		tgt, err := s.db.GetTarget(ctx, targetID)
		if err != nil {
			return false // no such place: the caller says so
		}
		place = tgt
	}
	proj, err := s.db.GetProject(ctx, projectID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return true
	}
	if why := proj.CloudProblem(place); why != "" {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, why)
		return true
	}
	return false
}

// refuseSharedReader answers 409 when a project of one person would show up in a captain or thread
// that others can read: its chat names what its crew and its issues are about.
func (s *Server) refuseSharedReader(ctx context.Context, w http.ResponseWriter, projectID, threadID string) bool {
	only, ok := s.onlyUserOf(ctx, projectID)
	if threadID = strings.TrimSpace(threadID); threadID == "" || (ok && only == "") {
		return false
	}
	th, err := s.db.GetThread(ctx, threadID)
	alone := ok && err == nil && th.CreatedByUserID == only && len(th.EditorUserIDs) == 0
	if alone && th.Visibility != "private" {
		members, err := s.db.ListWorkspaceMembers(ctx, th.WorkspaceID)
		alone = err == nil
		for _, m := range members {
			alone = alone && m.UserID == only
		}
	}
	if alone {
		return false
	}
	writeError(w, http.StatusConflict, errCodeOnlyYouProject, "Only you see this project, and others can read "+firstNonEmpty(th.Title, "this thread")+". Make that one private first")
	return true
}

// checkProjectSharing answers the request itself (false) when PATCH {shared: true} can't be done.
// Showing a project to the workspace is the decision of the person it belongs to, never an agent's,
// and there is no way back: by then others may work in it.
func (s *Server) checkProjectSharing(w http.ResponseWriter, r *http.Request, proj protocol.Project, in projectPatch) bool {
	if _, agent := s.actingThread(r); agent || auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "Only the person a project belongs to can share it")
		return false
	}
	switch {
	case !*in.Shared && proj.OnlyUserID == "":
		writeError(w, http.StatusBadRequest, "validation_error", "a project the workspace sees can't be made private again")
		return false
	case !*in.Shared:
		writeError(w, http.StatusBadRequest, "validation_error", "shared can only be true")
		return false
	case proj.OnlyUserID != "" && in.addressAfter(proj) == "":
		writeError(w, http.StatusConflict, errCodeDeviceOnly, "Your account can't reach the project's Git remote yet, so it can't be shared. Check it again first")
		return false
	}
	return true
}

// onlyYouSharing is why a thread can't be shared: its project is only one person's.
const onlyYouSharing = "Only you see this thread's project. Share the project first"

// refuseOnlyYouSharing answers 409 when a thread would be shared (shares) although its project is
// only one person's. The database keeps such a thread private anyway; this says why.
func (s *Server) refuseOnlyYouSharing(ctx context.Context, w http.ResponseWriter, projectID string, shares bool) bool {
	if !shares {
		return false
	}
	if only, ok := s.onlyUserOf(ctx, projectID); ok && only == "" {
		return false
	}
	writeError(w, http.StatusConflict, errCodeOnlyYouProject, onlyYouSharing)
	return true
}

// sandboxView is a sandbox as p may see it. An admin sees that one of somebody's own project runs
// and can stop it, but not which project or thread it is.
func (s *Server) sandboxView(p auth.Principal, row db.CloudSandboxRow, full bool) protocol.CloudSandbox {
	v := s.cloud.View(row)
	if !full {
		v = stateOnly(v)
	}
	if !s.maySeeOnly(p, row.ProjectOnlyUserID) {
		hideSandboxProject(&v)
	}
	return v
}

func hideSandboxProject(v *protocol.CloudSandbox) {
	v.ProjectID, v.ProjectName = "", ""
	if v.Thread != nil {
		v.Thread = &protocol.CloudThreadRef{ID: v.Thread.ID}
	}
}

// scopeGitChange keeps git.changed, which names a folder and the threads that work there, from people
// who don't see the project: threads of somebody's own project only reach that person.
func (s *Server) scopeGitChange(ctx context.Context, ev *protocol.WorkspaceEvent) bool {
	threads, err := s.db.ListThreadsByIDs(ctx, ev.ThreadIDs)
	if err != nil {
		return false
	}
	owners, people, shared := map[string]string{}, []string{}, []string{}
	for _, th := range threads {
		only, known := owners[th.ProjectID]
		if !known {
			var ok bool
			if only, ok = s.onlyUserOf(ctx, th.ProjectID); !ok {
				return false
			}
			owners[th.ProjectID] = only
		}
		if only == "" {
			shared = append(shared, th.ID)
		} else {
			people = append(people, only)
		}
	}
	if len(people) == 0 {
		return true
	}
	if len(shared) > 0 {
		ev.ThreadIDs = shared
		return true
	}
	return intersectDeviceAudience(ev, people)
}

// newProjectAccess decides who sees a new project: only the person who adds it when its Git address
// can't be used, or when they were told so before. It answers the request itself (ok = false) when
// the workspace has no private threads, because a project like that has nothing else.
func (s *Server) newProjectAccess(w http.ResponseWriter, r *http.Request, workspaceID string, check *protocol.ProjectGitCheck, onlyYou bool) (onlyUserID string, ok bool) {
	if !onlyYou && (check == nil || check.OK) {
		return "", true
	}
	person := s.callerUserID(r)
	if person == "" {
		writeError(w, http.StatusForbidden, "forbidden", "Only a signed-in person can add a project whose Git address can't be used")
		return "", false
	}
	ws, err := s.db.GetWorkspace(r.Context(), workspaceID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return "", false
	}
	if !ws.AllowPrivateThreads {
		writeError(w, http.StatusConflict, "private_threads_disabled", onlyYouRefused(check))
		return "", false
	}
	return person, true
}

func onlyYouRefused(check *protocol.ProjectGitCheck) string {
	why := ""
	if check != nil && !check.OK {
		why = check.Message + ". "
	}
	return why + "It could only be added for you alone, and this workspace doesn't allow private threads"
}

// POST /api/projects/check-folder {targetId, cwd}: what adding this folder would make, before it is
// added. It changes nothing.
func (s *Server) handleCheckProjectFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TargetID string `json:"targetId"`
		Cwd      string `json:"cwd"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := target.ValidateProjectFolderPath(strings.TrimSpace(in.Cwd)); err != nil {
		writeProjectFolderPathError(w, "cwd", err)
		return
	}
	ctx := r.Context()
	tgt, err := s.db.GetTarget(ctx, strings.TrimSpace(in.TargetID))
	if err != nil || !s.canAccessTarget(ctx, auth.FromContext(ctx), tgt) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	var exec target.ExecutionTarget
	if rt, ok := s.resolveTargetNode(tgt); ok {
		exec, _ = rt.Target(tgt)
	}
	wsID := s.callerWorkspaceID(r)
	var out protocol.ProjectFolderCheck
	_, out.Detected, out.Check = s.checkFolderOrigin(r, wsID, exec, strings.TrimSpace(in.Cwd))
	if out.OnlyYou = !out.Check.OK; out.OnlyYou {
		ws, err := s.db.GetWorkspace(ctx, wsID)
		if err != nil {
			handleDBError(w, err, "workspace not found")
			return
		}
		if !ws.AllowPrivateThreads {
			out.Refused = onlyYouRefused(&out.Check)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
