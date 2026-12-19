package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func threadEffectiveDriveCaptain(t protocol.Thread) string {
	switch {
	case t.IsCaptain:
		return t.ID
	case strings.TrimSpace(t.IntegrationBotID) != "":
		return strings.TrimSpace(t.IntegrationBotID)
	case strings.TrimSpace(t.CaptainID) != "":
		return strings.TrimSpace(t.CaptainID)
	default:
		return ""
	}
}

// requireRetireThreadDriveMirror flushes and retires a running cloud sandbox's `/workspace/.drive`
// mirror before changing a thread's captain binding. If the flush fails, it writes 502
// `drive_flush_failed` and returns false so the caller aborts the reassignment/detachment while
// keeping `/workspace/.drive` and the previous captain binding intact.
func (s *Server) requireRetireThreadDriveMirror(w http.ResponseWriter, ctx context.Context, before protocol.Thread, nextCaptainID string) bool {
	if err := s.flushAndRetireThreadDriveMirror(ctx, before, nextCaptainID); err != nil {
		writeError(w, http.StatusBadGateway, "drive_flush_failed", "couldn't flush unsaved Drive files from the running cloud sandbox; local files were preserved, please retry")
		return false
	}
	return true
}

// flushAndRetireThreadDriveMirror flushes `/workspace/.drive` in a running cloud sandbox to the
// thread's PREVIOUS captain (when permitted) and clears the mirror ONLY after a complete flush.
func (s *Server) flushAndRetireThreadDriveMirror(ctx context.Context, before protocol.Thread, nextCaptainID string) error {
	prevCap := threadEffectiveDriveCaptain(before)
	nextCap := strings.TrimSpace(nextCaptainID)
	if prevCap == nextCap {
		return nil
	}
	if s.drive == nil || s.db == nil || !isCloudTargetID(before.TargetID) {
		return nil
	}
	tgtCfg, err := s.db.GetTarget(ctx, before.TargetID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	_, execTarget, err := s.cloudExecTarget(ctx, tgtCfg, before.ID)
	if err != nil {
		if errors.Is(err, errSandboxNotRunning) {
			return nil
		}
		return err
	}
	if execTarget == nil {
		return nil
	}
	flushCap := ""
	if prevCap != "" {
		prevBot, bErr := s.db.GetThread(ctx, prevCap)
		if bErr != nil && !errors.Is(bErr, db.ErrNotFound) {
			return bErr
		}
		if bErr == nil && prevBot.IsCaptain && drive.CanShareCaptainDrive(before, prevBot) {
			flushCap = prevCap
		}
	}
	driveDir := s.resolveLiveCloudDriveDir(ctx, execTarget, before)
	authorLabel := strings.TrimSpace(before.Code)
	if authorLabel == "" {
		authorLabel = strings.TrimSpace(before.Title)
	}
	if authorLabel == "" {
		authorLabel = before.ID
	}
	flushCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.drive.RetireSandboxDrive(flushCtx, execTarget, driveDir, before.WorkspaceID, flushCap, before.ID, authorLabel); err != nil {
		log.Printf("drive: retire sandbox mirror for thread %s (prev=%s next=%s): %v", before.ID, prevCap, nextCap, err)
		return err
	}
	return nil
}

func (s *Server) resolveLiveCloudDriveDir(ctx context.Context, execTarget target.ExecutionTarget, t protocol.Thread) string {
	qRoot := target.ShellQuote(protocol.MachineWorkspaceRoot)
	cwdHint := strings.TrimSpace(t.WorktreePath)
	if cwdHint == "" {
		cwdHint = strings.TrimSpace(t.Cwd)
	}
	qCwd := target.ShellQuote(cwdHint)
	script := `if [ -d ` + qRoot + ` ] && [ -w ` + qRoot + ` ]; then cd ` + qRoot + ` && pwd -P; elif [ -n ` + qCwd + ` ] && [ -d ` + qCwd + ` ]; then cd ` + qCwd + ` && pwd -P; else cd "$HOME" && pwd -P; fi`
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	root := protocol.MachineWorkspaceRoot
	if err == nil && res != nil && res.ExitCode == 0 {
		if out := strings.TrimSpace(res.Stdout); out != "" {
			root = out
		}
	}
	return path.Join(root, drive.SandboxDriveDirName)
}
