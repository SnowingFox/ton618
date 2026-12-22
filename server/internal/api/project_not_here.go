package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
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

// requireProjectOnTarget refuses work in a thread's project folder (a new worktree) when the
// project is not on the thread's device, before any other folder could stand in for it.
func (s *Server) requireProjectOnTarget(w http.ResponseWriter, r *http.Request, thread protocol.Thread) bool {
	if s.coordinator == nil {
		return true
	}
	return !writeProjectFolderError(w, s.coordinator.CheckProjectOnTarget(r.Context(), thread))
}

// threadFolderFallback is where a thread without a folder of its own works on tgtCfg: its
// project's folder there ("" when the project has none), else the device's default folder.
func (s *Server) threadFolderFallback(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget) string {
	if strings.TrimSpace(thread.ProjectID) != "" {
		proj, err := s.db.GetProject(ctx, thread.ProjectID)
		if err != nil {
			return ""
		}
		if strings.TrimSpace(proj.TargetID) == "" {
			return strings.TrimSpace(proj.Cwd)
		}
		return s.projectCwdOnTarget(ctx, proj, thread.TargetID)
	}
	return strings.TrimSpace(tgtCfg.DefaultCwd)
}
