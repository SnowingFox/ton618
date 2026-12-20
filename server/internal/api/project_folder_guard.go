package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// errProjectFolderMissing is returned by resolveFolderOnTarget when the path is not an existing
// directory on the target machine.
var errProjectFolderMissing = errors.New("project folder missing on target")

// writeProjectFolderPathError answers 422 for sensitive root/system/credential paths and 400 for
// malformed path syntax (TON-262).
func writeProjectFolderPathError(w http.ResponseWriter, field string, err error) {
	if errors.Is(err, target.ErrUnsafeFolderPath) {
		writeError(w, http.StatusUnprocessableEntity, "unsafe_path", err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "validation_error", field+": "+err.Error())
}

// dirAndHomeOnTarget checks whether path is a directory on execTarget and returns its physical
// absolute path (pwd -P) along with the target's physical $HOME when available, in one shell call.
func dirAndHomeOnTarget(ctx context.Context, execTarget target.ExecutionTarget, path string) (bool, string, string) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(cctx, target.ExecRequest{
		Command: `p=` + target.ShellPathExpr(path) + `; [ -d "$p" ] && (cd -- "$p" && pwd -P) && { [ -n "$HOME" ] && [ -d "$HOME" ] && (cd -- "$HOME" && pwd -P) || true; }`,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil || res == nil || res.ExitCode != 0 {
		return false, "", ""
	}
	lines := strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")
	physical := strings.TrimSpace(lines[0])
	targetHome := ""
	if len(lines) > 1 {
		targetHome = strings.TrimSpace(lines[1])
	}
	return true, physical, targetHome
}

// resolveFolderOnTarget checks one picked folder on the machine: it must exist there (the server
// never creates folders here) and its symlink-resolved physical path must not target a sensitive
// root, home, system, or credential directory (TON-262). It returns the path to record (what the
// person picked, a relative one pinned to its absolute form), the physical path, and the git origin
// URL if any.
func resolveFolderOnTarget(ctx context.Context, execTarget target.ExecutionTarget, path string) (string, string, string, error) {
	exists, physical, targetHome := dirAndHomeOnTarget(ctx, execTarget, path)
	if !exists {
		return "", "", "", errProjectFolderMissing
	}
	if physical != "" {
		if err := target.ValidateProjectFolderPathWithHome(physical, targetHome); err != nil {
			return "", "", "", err
		}
		if !strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "/") {
			path = physical
		}
	}
	return path, physical, folderRemote(ctx, execTarget, path), nil
}

// authorizeProjectFolderTarget checks that targetID belongs to the caller's workspace and that
// the caller may mutate project folder paths on it (TON-262):
//   - missing or foreign-workspace target -> 404
//   - another member's personal device or revoked device -> 403 (admins included)
//   - shared workspace target -> target owner or workspace admin (callerMayChangeTarget -> 403)
//   - caller's own personal device -> allowed
func (s *Server) authorizeProjectFolderTarget(w http.ResponseWriter, r *http.Request, targetID string) (protocol.ExecutionTarget, bool) {
	ctx := r.Context()
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "targetId is required")
		return protocol.ExecutionTarget{}, false
	}
	p := auth.FromContext(ctx)
	tgtCfg, err := s.db.GetTarget(ctx, targetID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return protocol.ExecutionTarget{}, false
	}
	if !s.inCallerWorkspace(p, tgtCfg.WorkspaceID) &&
		!(s.cfg.AuthMode != "jwt" && (tgtCfg.ID == db.DefaultLocalTargetID || strings.TrimSpace(tgtCfg.WorkspaceID) == "")) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return protocol.ExecutionTarget{}, false
	}
	if s.cfg.AuthMode == "jwt" && strings.TrimSpace(tgtCfg.NodeID) != "" {
		if n, nErr := s.db.GetNode(ctx, tgtCfg.NodeID); nErr != nil || strings.TrimSpace(n.WorkspaceID) == "" || !s.inCallerWorkspace(p, n.WorkspaceID) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return protocol.ExecutionTarget{}, false
		}
	}
	if !s.targetUsableBy(ctx, p, tgtCfg) {
		s.auditDenied(r, p, "project folder path change on non-owned personal device")
		writeError(w, http.StatusForbidden, "forbidden", "Only the device owner can change paths on a personal device")
		return protocol.ExecutionTarget{}, false
	}
	if !s.callerMayChangeTarget(w, r, tgtCfg) {
		return protocol.ExecutionTarget{}, false
	}
	return tgtCfg, true
}

// projectFolderExecAuthorized resolves the live runtime for an already-authorized target.
func (s *Server) projectFolderExecAuthorized(w http.ResponseWriter, tgtCfg protocol.ExecutionTarget) (target.ExecutionTarget, bool) {
	if tgtCfg.MachineID != "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cloud machines check projects out per thread; pick one of your devices")
		return nil, false
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return nil, false
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return nil, false
	}
	return execTarget, true
}
