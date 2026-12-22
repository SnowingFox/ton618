package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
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
	errCodeAccessChanged  = "project_access_changed"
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

// Places in the cloud that don't exist yet, for refusePlace.
const (
	newSandbox      = "new-sandbox"
	newCloudMachine = "new-cloud-machine"
)

// refusePlace answers 409 when the project can't run on targetID, or be moved there (PlaceProblem).
func (s *Server) refusePlace(ctx context.Context, w http.ResponseWriter, projectID, targetID string) bool {
	if projectID = strings.TrimSpace(projectID); projectID == "" || s.db == nil {
		return false
	}
	proj, err := s.db.GetProject(ctx, projectID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return true
	}
	return s.refuseProjectPlace(ctx, w, proj, targetID)
}

// refuseProjectPlace is refusePlace for a project as it is now, or as a request leaves it.
func (s *Server) refuseProjectPlace(ctx context.Context, w http.ResponseWriter, proj protocol.Project, targetID string) bool {
	place := protocol.ExecutionTarget{ID: targetID}
	switch {
	case targetID == "", targetID == newSandbox, isCloudTargetID(targetID):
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
	if why := proj.PlaceProblem(place); why != "" {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, why)
		return true
	}
	return false
}

// refuseCrewPlace is refusePlace for the computer that a captain's crew is set to run on. An override
// that doesn't fit the project would refuse every new crew thread, so it has to be changed first: it is
// never kept or dropped without saying so.
func (s *Server) refuseCrewPlace(ctx context.Context, w http.ResponseWriter, projectID string, cfg *protocol.BotConfig) bool {
	if projectID = strings.TrimSpace(projectID); projectID == "" || cfg == nil {
		return false
	}
	place := protocol.ExecutionTarget{ID: strings.TrimSpace(cfg.CrewTargetID), MachineID: strings.TrimSpace(cfg.CrewMachineID)}
	if place.ID == "" && place.MachineID == "" {
		return false // the captain's own
	}
	proj, err := s.db.GetProject(ctx, projectID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return true
	}
	if isCloudTargetID(place.ID) {
		place.Kind = protocol.TargetKindCloud
	} else if tgt, err := s.db.GetTarget(ctx, place.ID); err == nil && place.MachineID == "" {
		place = tgt
	}
	if why := proj.PlaceProblem(place); why != "" {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, "The crew is set to run somewhere else. "+why)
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
	writeError(w, http.StatusConflict, errCodeOnlyYouProject, "Others can read "+firstNonEmpty(th.Title, "this thread")+", so nothing from a project that only you see can go there")
	return true
}

// checkProjectSharing answers the request itself (false) when PATCH {shared: true} can't be done.
// Showing a project to the workspace is the decision of the person it belongs to, never an agent's,
// and there is no way back: by then others may work in it. checked: checkOtherFolders.
func (s *Server) checkProjectSharing(w http.ResponseWriter, r *http.Request, proj protocol.Project, in projectPatch) (checked *db.CheckedFolders, ok bool) {
	if in.Shared == nil {
		return nil, true
	}
	if _, agent := s.actingThread(r); agent || auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "Only the person a project belongs to can share it")
		return nil, false
	}
	switch {
	case !*in.Shared && proj.OnlyUserID == "":
		writeError(w, http.StatusBadRequest, "validation_error", "a project the workspace sees can't be made private again")
		return nil, false
	case !*in.Shared:
		writeError(w, http.StatusBadRequest, "validation_error", "shared can only be true")
		return nil, false
	case proj.OnlyUserID != "" && in.addressAfter(proj) == "":
		writeError(w, http.StatusConflict, errCodeDeviceOnly, "Your account can't reach the project's Git remote yet, so it can't be shared. Check it again first")
		return nil, false
	case proj.OnlyUserID == "":
		return nil, true
	}
	checked, problem := s.checkOtherFolders(r, proj)
	if problem != nil {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, "The project can't be shared with this folder in it. "+problem.Message)
		return nil, false
	}
	return checked, true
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

// scopeGitChange keeps git.changed, which names a folder and the threads that work there, from people
// who don't see the project: threads of somebody's own project reach that person in an event of their
// own.
func (s *Server) scopeGitChange(ctx context.Context, ev *protocol.WorkspaceEvent) bool {
	threads, err := s.db.ListThreadsByIDs(ctx, ev.ThreadIDs)
	if err != nil {
		return false
	}
	owners, own, shared := map[string]string{}, map[string][]string{}, []string{}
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
			own[only] = append(own[only], th.ID)
		}
	}
	if len(own) == 0 {
		return true
	}
	if len(own) == 1 && len(shared) == 0 {
		return intersectDeviceAudience(ev, slices.Collect(maps.Keys(own)))
	}
	for person, ids := range own {
		mine := *ev // comes back here with one person's threads
		mine.ThreadIDs, mine.OnlyUserIDs = ids, slices.Clone(ev.OnlyUserIDs)
		if intersectDeviceAudience(&mine, []string{person}) {
			s.realtimeHub.BroadcastWorkspaceEvent(mine)
		}
	}
	ev.ThreadIDs = shared
	return len(shared) > 0
}

// sayRefused sets why a folder can't be added at all. False: the request is answered.
func (s *Server) sayRefused(w http.ResponseWriter, r *http.Request, workspaceID string, out *protocol.ProjectFolderCheck) bool {
	if !out.OnlyYou {
		return true
	}
	ws, err := s.db.GetWorkspace(r.Context(), workspaceID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return false
	}
	if !ws.AllowPrivateThreads {
		out.Refused = onlyYouRefused(&out.Check)
	}
	return true
}

// decideFolders checks the folders of a project that is being created. shown is what the person read
// before: only they will see it, or everybody (nil: nothing). Not known is never shared: when the
// dialog couldn't check, the project is theirs alone and nothing is asked. When the answer is another
// one by now, the request is answered with it (ok = false), so that they decide on what is true.
func (s *Server) decideFolders(w http.ResponseWriter, r *http.Request, workspaceID string, exec target.ExecutionTarget, folders []folderToCheck, shown *bool, notChecked bool) (addresses []string, check *protocol.ProjectGitCheck, ok bool) {
	if notChecked {
		return nil, &protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: "The Git remote wasn't checked"}, true
	}
	addresses, out := s.checkFolders(r, workspaceID, exec, folders)
	if shown == nil || out.OnlyYou == *shown {
		return addresses, &out.Check, true
	}
	if !s.sayRefused(w, r, workspaceID, &out) {
		return nil, nil, false
	}
	message := "This changed since you looked: only you would see the project now. Look again, then create it"
	if !out.OnlyYou {
		message = "This changed since you looked: everyone in the workspace would see the project now. Look again, then create it"
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": errCodeAccessChanged, "error": message, "message": message, "folderCheck": out})
	return nil, nil, false
}

// mayAddFolders: a project that others see, or that can run in the cloud, takes no Git folder that the
// person's account can't reach (TON-369). It isn't made private for that: they add the folder as a
// project of its own. A plain folder in a project everybody sees stays allowed, as before. The address
// that was checked is the one to save, so it is set on add.
func (s *Server) mayAddFolders(w http.ResponseWriter, r *http.Request, proj protocol.Project, exec target.ExecutionTarget, add []db.ProjectFolderInput) bool {
	if proj.OnlyUserID != "" && strings.TrimSpace(proj.RepoURL) == "" {
		return true // it stays on its device anyway
	}
	var folders []folderToCheck
	var at []int
	for i, f := range add {
		if proj.OnlyUserID == "" {
			if _, _, err := verifyGitRootOnTarget(r.Context(), exec, f.Path); errors.Is(err, errProjectFolderNotGitRepo) {
				continue
			}
		}
		folders, at = append(folders, folderToCheck{path: f.Path, name: f.Name}), append(at, i)
	}
	if len(folders) == 0 {
		return true
	}
	addresses, out := s.checkFolders(r, proj.WorkspaceID, exec, folders)
	if !out.OnlyYou {
		for i, address := range addresses {
			add[at[i]].RepoURL = address
		}
		return true
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": errCodeOnlyYouProject, "folderCheck": out,
		"message": out.Check.Message + ". Add it as a project of its own: only you will see it", "error": out.Check.Message})
	return false
}

// newProjectAccess decides who sees a new project: only the person who adds it when its Git address
// can't be used. It answers the request itself (ok = false) when the workspace has no private threads,
// because a project like that has nothing else.
func (s *Server) newProjectAccess(w http.ResponseWriter, r *http.Request, workspaceID string, check *protocol.ProjectGitCheck) (onlyUserID string, ok bool) {
	if check == nil || check.OK {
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

// POST /api/projects/check-folder {targetId, cwd, folders}: what adding this folder, or these
// together, would make, before it is added. It changes nothing.
func (s *Server) handleCheckProjectFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TargetID string   `json:"targetId"`
		Cwd      string   `json:"cwd"`
		Folders  []string `json:"folders"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	primary, extra, ok := pickFolders(w, in.Cwd, in.Folders)
	if !ok {
		return
	}
	if err := target.ValidateProjectFolderPath(primary); err != nil {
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
	_, out := s.checkFolders(r, wsID, exec, selectedFolders(append([]string{primary}, extra...)...))
	if !s.sayRefused(w, r, wsID, &out) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
