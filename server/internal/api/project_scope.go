package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Who a new project is for (TON-408): its person alone, or everybody in the workspace. What an admin
// may know of other people's is at the end.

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

// sharedWithWorkspace reports whether tgt is a computer that everybody in the workspace may use, and that
// wasn't removed. A workspace project may live there without a Git address: they reach its folder anyway.
func (s *Server) sharedWithWorkspace(ctx context.Context, tgt protocol.ExecutionTarget) bool {
	if s.db == nil || tgt.NodeID == "" || tgt.MachineID != "" {
		return false
	}
	n, err := s.db.GetPairedDevice(ctx, tgt.NodeID)
	return err == nil && n.RevokedAt == nil && n.Kind != "pool" && n.Access == deviceAccessShared
}

// shareableAsItIs reports whether a personal project can become the workspace's although it has no Git
// address: everybody may use the computer it is on.
func (s *Server) shareableAsItIs(ctx context.Context, proj protocol.Project) bool {
	if s.db == nil || proj.OnlyUserID == "" || strings.TrimSpace(proj.RepoURL) != "" || proj.TargetID == "" {
		return false
	}
	tgt, err := s.db.GetTarget(ctx, proj.TargetID)
	return err == nil && s.sharedWithWorkspace(ctx, tgt)
}

// checkFoldersOn is checkFolders for a new project on tgt.
func (s *Server) checkFoldersOn(r *http.Request, workspaceID string, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, folders []folderToCheck) (addresses []string, out protocol.ProjectFolderCheck) {
	addresses, out = s.checkFolders(r, workspaceID, exec, folders)
	out.OnlyYou = out.OnlyYou && !s.sharedWithWorkspace(r.Context(), tgt)
	return addresses, out
}

// decideFolders checks the folders of a project that is being created. One that can't be a workspace
// project isn't made personal without asking: the request is answered with the reason (ok = false), and
// the dialog shows it.
func (s *Server) decideFolders(w http.ResponseWriter, r *http.Request, workspaceID string, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, folders []folderToCheck, scope string, notChecked bool) (addresses []string, check *protocol.ProjectGitCheck, ok bool) {
	if notChecked {
		return nil, &protocol.ProjectGitCheck{Status: protocol.GitCheckNoAnswer, Message: "The Git remote wasn't checked"}, true
	}
	addresses, out := s.checkFoldersOn(r, workspaceID, tgt, exec, folders)
	if scope != protocol.ProjectWorkspace || !out.OnlyYou {
		return addresses, &out.Check, true
	}
	if !s.sayRefused(w, r, workspaceID, &out) {
		return nil, nil, false
	}
	message := onlyPersonal(&out.Check)
	writeJSON(w, http.StatusConflict, map[string]any{"code": errCodeAccessChanged, "error": message, "message": message, "folderCheck": out})
	return nil, nil, false
}

func onlyPersonal(check *protocol.ProjectGitCheck) string {
	return check.Message + ". It can only be a personal project for now"
}

// newProjectAccess decides who sees a new project: the person alone when they chose that, or when its
// Git address can't be used and nobody else could reach its folder. It answers the request itself
// (ok = false) when that isn't possible, or isn't what they asked for.
func (s *Server) newProjectAccess(w http.ResponseWriter, r *http.Request, workspaceID, scope string, tgt protocol.ExecutionTarget, check *protocol.ProjectGitCheck) (onlyUserID string, ok bool) {
	usable := check == nil || check.OK
	if scope != protocol.ProjectPersonal && (usable || (scope == protocol.ProjectWorkspace && s.sharedWithWorkspace(r.Context(), tgt))) {
		return "", true
	}
	if scope == protocol.ProjectWorkspace {
		writeError(w, http.StatusConflict, errCodeOnlyYouProject, onlyPersonal(check))
		return "", false
	}
	person := s.callerUserID(r)
	if person == "" {
		writeError(w, http.StatusForbidden, "forbidden", "Only a signed-in person can add a personal project")
		return "", false
	}
	ws, err := s.db.GetWorkspace(r.Context(), workspaceID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return "", false
	}
	if !ws.AllowPrivateThreads {
		message := "This workspace doesn't allow private threads, so a project can't be personal. Make it a workspace project"
		if !usable {
			message = onlyYouRefused(check)
		}
		writeError(w, http.StatusConflict, "private_threads_disabled", message)
		return "", false
	}
	return person, true
}

func onlyYouRefused(check *protocol.ProjectGitCheck) string {
	return check.Message + ". It could only be added for you alone, and this workspace doesn't allow private threads"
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
