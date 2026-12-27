package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// errCodeProjectFolder is the error code when a thread's project has no folder to work in on the
// thread's device (TON-367). The message says which computer has it and how to connect it.
const errCodeProjectFolder = "project_folder_unavailable"

// writeProjectFolderError answers 409 when err is a *turn.ProjectFolderError and reports whether
// it did.
func writeProjectFolderError(w http.ResponseWriter, err error) bool {
	var folder *turn.ProjectFolderError
	if !errors.As(err, &folder) {
		return false
	}
	writeError(w, http.StatusConflict, errCodeProjectFolder, folder.Message)
	return true
}

// folderRules is the coordinator, which owns the one rule for where a thread works. A server
// without one (some tests) uses the same rule over its store.
func (s *Server) folderRules() *turn.Coordinator {
	if s.coordinator != nil {
		return s.coordinator
	}
	return turn.NewCoordinator(s.db, nil, nil, nil, nil)
}

// threadFolderFunc is Coordinator.ThreadFolder or, for work that starts there, CheckedThreadFolder.
type threadFolderFunc func(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget) (turn.ThreadFolder, error)

// projectNotHere reports that err says the project has no folder on the thread's device.
func projectNotHere(err error) bool {
	var folder *turn.ProjectFolderError
	return errors.As(err, &folder) && (folder.NotHere || folder.Fix == protocol.CheckoutFixAddMachine)
}

// projectFolderFor is the project's folder when it is a place for th on its computer, by the rule its turns use, else "".
func (s *Server) projectFolderFor(ctx context.Context, th protocol.Thread, proj protocol.Project) string {
	folder, here, err := s.folderRules().ProjectFolderFor(ctx, th, proj)
	if err != nil || !here {
		return ""
	}
	return folder
}

// storedProjectFolder is the folder to store on a thread created in, or moved to, its project.
func (s *Server) storedProjectFolder(ctx context.Context, thread protocol.Thread) string {
	if strings.TrimSpace(thread.ProjectID) == "" || s.db == nil {
		return strings.TrimSpace(thread.Cwd)
	}
	return s.folderRules().StoredProjectFolder(ctx, thread)
}

// threadGitContext resolves a thread's target and the folder it works in, by the rule its turns
// use (*turn.ProjectFolderError when its project has none there).
func (s *Server) threadGitContext(ctx context.Context, threadID string) (protocol.Thread, protocol.ExecutionTarget, target.GitTarget, string, error) {
	return s.threadGitFolder(ctx, threadID, s.folderRules().ThreadFolder)
}

// threadGitFolder is threadGitContext with the folder resolved by resolve. A thread that names the
// device's default folder comes back naming its project's.
func (s *Server) threadGitFolder(ctx context.Context, threadID string, resolve threadFolderFunc) (protocol.Thread, protocol.ExecutionTarget, target.GitTarget, string, error) {
	thread, err := s.db.GetThread(ctx, threadID)
	if err != nil {
		return protocol.Thread{}, protocol.ExecutionTarget{}, nil, "", err
	}
	tgtCfg, execTarget, err := s.execTargetForThread(ctx, thread)
	if err != nil {
		return thread, tgtCfg, nil, "", err
	}
	if isCloudTargetID(thread.TargetID) {
		cwd := firstNonEmptyString(strings.TrimSpace(thread.WorktreePath), strings.TrimSpace(thread.Cwd))
		if strings.TrimSpace(thread.ParentThreadID) != "" {
			if parent, ok := s.sideThreadParent(ctx, thread); ok {
				cwd = firstNonEmptyString(strings.TrimSpace(parent.WorktreePath), strings.TrimSpace(parent.Cwd), cwd)
			}
		}
		if cwd == "" {
			cwd = protocol.MachineWorkspaceRoot
		}
		return thread, tgtCfg, target.Git(execTarget), cwd, nil
	}
	folder, err := resolve(ctx, thread, tgtCfg, execTarget)
	if folder.Moved {
		thread.Cwd, thread.WorktreePath = folder.Cwd, ""
	}
	return thread, tgtCfg, target.Git(execTarget), folder.Cwd, err
}
