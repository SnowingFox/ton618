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
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A project only one person sees (Project.OnlyUserID): because they chose Personal (TON-408), or
// because it is a folder on their computer (Project.LocalFolder, TON-534). canAccessProject
// hides it from everybody else, admins included, and everything about it asks canAccessProject. That it
// exists is all an admin learns, from one list (mayKnowOfProject). Its threads are private (a trigger
// on threads, 091).

const (
	errCodeOnlyYouProject = "project_only_you"
	errCodeDeviceOnly     = protocol.ErrCodeProjectPlace
	errCodeOwnComputer    = "project_own_computer"
)

// maySeeOnly reports whether p is the one person something belongs to ("" = it is everybody's).
func (s *Server) maySeeOnly(p auth.Principal, onlyUserID string) bool {
	return onlyUserID == "" || onlyUserID == s.principalUserID(p)
}

// mayKnowOfProject reports whether p may learn that somebody else's personal project exists: workspace
// admins, themselves and not their agents (canChangeWorkspaceConfig). It opens nothing: what they get is
// protocol.MemberProject, and by id the project stays 404 for them (canAccessProject).
func (s *Server) mayKnowOfProject(p auth.Principal, workspaceID string) bool {
	return s.inCallerWorkspace(p, workspaceID) && s.canChangeWorkspaceConfig(p)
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

// refuseMove is refusePlace for a thread that exists. One that was started without its project's code belongs in the cloud, on a
// device it would open the project's folder (TON-372).
func (s *Server) refuseMove(ctx context.Context, w http.ResponseWriter, thread protocol.Thread, targetID string) bool {
	if s.coordinator != nil {
		switch why, err := s.coordinator.StaysWithoutCode(ctx, thread); {
		case err != nil:
			handleDBError(w, err, "couldn't look up how the thread was started")
			return true
		case why != "" && isCloudTargetID(targetID):
			return false // back to where it belongs, also when its project is a folder: it has nothing of it
		case why != "":
			writeError(w, http.StatusConflict, "thread_without_code", why)
			return true
		}
	}
	return s.refusePlace(ctx, w, thread.ProjectID, targetID)
}

// refuseSandboxOf is refusePlace for the sandbox of a thread that exists: one that is there goes on (Coordinator.PlaceProblem).
func (s *Server) refuseSandboxOf(ctx context.Context, w http.ResponseWriter, thread protocol.Thread) bool {
	if thread.ProjectID == "" || s.db == nil {
		return false
	}
	proj, err := s.db.GetProject(ctx, thread.ProjectID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return true
	}
	why := s.folderRules().PlaceProblem(ctx, thread, proj, protocol.ExecutionTarget{ID: thread.TargetID, Kind: protocol.TargetKindCloud})
	if why != "" {
		writeError(w, http.StatusConflict, errCodeDeviceOnly, why)
	}
	return why != ""
}

// refuseNoneKept answers a wake that found no sandbox the thread may go on in, and may not start one (sandbox.ErrNoneKept): it
// went away in between, or it is one that the thread may no longer share (TON-578). The reason is the project's.
func (s *Server) refuseNoneKept(ctx context.Context, w http.ResponseWriter, thread protocol.Thread, err error) bool {
	if !errors.Is(err, sandbox.ErrNoneKept) {
		return false
	}
	proj, gerr := s.db.GetProject(ctx, thread.ProjectID)
	if gerr != nil {
		handleDBError(w, gerr, "project not found")
		return true
	}
	why := proj.PlaceProblem(protocol.ExecutionTarget{ID: thread.TargetID, Kind: protocol.TargetKindCloud})
	writeError(w, http.StatusConflict, errCodeDeviceOnly, firstNonEmpty(why, err.Error()))
	return true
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
	writeError(w, http.StatusConflict, errCodeOnlyYouProject, "Others can read "+firstNonEmpty(th.Title, "this thread")+", so nothing from your personal project can go there")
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
		writeError(w, http.StatusBadRequest, "validation_error", "a workspace project can't be made personal")
		return nil, false
	case !*in.Shared:
		writeError(w, http.StatusBadRequest, "validation_error", "shared can only be true")
		return nil, false
	case proj.OnlyUserID != "" && !s.onProvider(in.addressAfter(proj)):
		writeError(w, http.StatusConflict, errCodeOnlyYouProject, "A folder on your computer is only for you. It can be shared once it has a Git address that works")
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
const onlyYouSharing = "Only you can open this thread's project. Share the project first"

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
func (s *Server) sayRefused(w http.ResponseWriter, r *http.Request, workspaceID string, tgt protocol.ExecutionTarget, out *protocol.ProjectFolderCheck) bool {
	if !out.OnlyYou {
		return true
	}
	if !s.personsOwnComputer(r.Context(), tgt, s.callerUserID(r)) {
		out.Refused = notYourComputer
		return true
	}
	ws, err := s.db.GetWorkspace(r.Context(), workspaceID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return false
	}
	if !ws.AllowPrivateThreads {
		out.Refused = out.Check.Message + ". " + privateRefused
	}
	return true
}

// mayAddFolders: a project that others see, or that can run in the cloud, takes no Git folder that the
// person's account can't reach, or that isn't on the code provider (TON-369). It isn't made private for that: they add the
// folder as a project of its own. A plain folder in a project everybody sees stays allowed, as before. The address
// that was checked is the one to save, so it is set on add.
func (s *Server) mayAddFolders(w http.ResponseWriter, r *http.Request, proj protocol.Project, exec target.ExecutionTarget, add []db.ProjectFolderInput) bool {
	if proj.LocalFolder && proj.OnlyUserID != "" {
		if tgt, err := s.db.GetTarget(r.Context(), proj.TargetID); err == nil && s.personsOwnComputer(r.Context(), tgt, proj.OnlyUserID) {
			return true // it stays with its person, on their computer
		}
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
	if !s.sayRefused(w, r, wsID, tgt, &out) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
