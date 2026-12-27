package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who a new project is for (TON-408): its person alone, or everybody in the workspace. A folder on a computer is always its
// person's alone (TON-534). What an admin may know of other people's is at the end.

// POST /api/projects: clients from before the scope. Without one it is the workspace's when it can be.
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	s.createProject(w, r, false)
}

// POST /api/projects/scoped: the same with a scope, which is required. It is a route of its own because an
// older server would leave an unknown field out and show a personal project to the whole workspace, and
// there is no way back. It answers this one with 405, and nothing is created.
func (s *Server) handleCreateScopedProject(w http.ResponseWriter, r *http.Request) {
	s.createProject(w, r, true)
}

// newProjectScope is the scope a request asks for. "" is a client that says nothing: the workspace when
// it can be, as before. Not known is never shared, so folders that couldn't be checked are personal.
func newProjectScope(w http.ResponseWriter, scoped bool, asked string, shownOnlyYou *bool, notChecked bool) (scope string, ok bool) {
	switch asked = strings.TrimSpace(asked); {
	case (scoped || asked != "") && asked != protocol.ProjectPersonal && asked != protocol.ProjectWorkspace:
		writeError(w, http.StatusBadRequest, "validation_error", "scope must be personal or workspace")
		return "", false
	case notChecked, asked == "" && shownOnlyYou != nil && *shownOnlyYou:
		return protocol.ProjectPersonal, true
	case asked == "" && shownOnlyYou != nil:
		return protocol.ProjectWorkspace, true
	}
	return asked, true
}

const (
	notYourComputer = "A folder can only be added on your own computer"
	folderIsPrivate = "A folder on your computer is only for you"
	folderGone      = "The computer with this folder was removed"
)

// newProjectAccess decides who sees a new project: the person alone when they chose that, or when it is a folder on their
// computer (local, TON-534). It answers the request itself (ok = false) when that isn't possible, or isn't what they asked for.
func (s *Server) newProjectAccess(w http.ResponseWriter, r *http.Request, workspaceID, scope string, tgt protocol.ExecutionTarget, local bool, found *protocol.ProjectFolderCheck) (onlyUserID string, ok bool) {
	person := s.callerUserID(r)
	refuse := func(code, message string) (string, bool) {
		answer := map[string]any{"code": code}
		if found != nil && found.Check.Message != "" {
			message, answer["folderCheck"] = found.Check.Message+". "+message, found // the dialog shows it
		}
		answer["error"], answer["message"] = message, message
		writeJSON(w, http.StatusConflict, answer)
		return "", false
	}
	switch {
	case !local && scope != protocol.ProjectPersonal:
		return "", true
	case local && scope == protocol.ProjectWorkspace:
		return refuse(errCodeOnlyYouProject, folderIsPrivate)
	case person == "":
		writeError(w, http.StatusForbidden, "forbidden", "Only a signed-in person can add a personal project")
		return "", false
	case local && !s.personsOwnComputer(r.Context(), tgt, person):
		return refuse(errCodeOwnComputer, notYourComputer)
	}
	ws, err := s.db.GetWorkspace(r.Context(), workspaceID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return "", false
	}
	switch {
	case ws.AllowPrivateThreads:
		return person, true
	case local:
		return refuse("private_threads_disabled", privateRefused)
	}
	return refuse("private_threads_disabled", "This workspace doesn't allow private threads, so a project can't be personal. Make it a workspace project")
}

const privateRefused = "A folder on your computer is only for you, and this workspace doesn't allow private threads"

// mayBecomeFolder: without its Git address a project is a folder on one computer, and that is only for the person who owns it.
func (s *Server) mayBecomeFolder(w http.ResponseWriter, r *http.Request, proj protocol.Project) bool {
	if proj.LocalFolder {
		return true
	}
	if proj.OnlyUserID == "" {
		writeError(w, http.StatusConflict, errCodeOnlyYouProject, "A workspace project needs a Git address that works. "+folderIsPrivate)
		return false
	}
	if tgt, err := s.db.GetTarget(r.Context(), proj.TargetID); err != nil || !s.personsOwnComputer(r.Context(), tgt, proj.OnlyUserID) {
		writeError(w, http.StatusConflict, errCodeOwnComputer, "The project needs its Git address. "+notYourComputer)
		return false
	}
	return true
}

// GET /api/projects/members: that other members' personal projects exist, for workspace admins.
func (s *Server) handleListMemberProjects(w http.ResponseWriter, r *http.Request) {
	p, wsID := auth.FromContext(r.Context()), s.callerWorkspaceID(r)
	if _, agent := s.actingThread(r); agent || !s.mayKnowOfProject(p, wsID) {
		s.auditDenied(r, p, "list of members' projects")
		writeError(w, http.StatusForbidden, "admin_only", "Only admins see that members have personal projects")
		return
	}
	items, err := s.db.ListMemberProjects(r.Context(), wsID, s.principalUserID(p))
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return
	}
	writeJSON(w, http.StatusOK, items)
}
