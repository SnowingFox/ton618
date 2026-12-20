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

func driveThreadAuthorLabel(t protocol.Thread) string {
	if code := strings.TrimSpace(t.Code); code != "" {
		return code
	}
	if title := strings.TrimSpace(t.Title); title != "" {
		return title
	}
	return t.ID
}

// requireRetireThreadDriveMirror verifies the thread is idle and flushes/retires a running cloud
// sandbox's `/workspace/.drive` mirror before changing a thread's captain binding (TON-277).
//   - If the thread (or any side thread / live cloud sandbox) has an active turn, writes 409
//     `thread_running` and returns false so mirror retirement never races an active turn.
//   - If the flush fails, writes 502 `drive_flush_failed` and returns false so the caller aborts
//     the reassignment/detachment/demotion while preserving `/workspace/.drive` and the prior binding.
func (s *Server) requireRetireThreadDriveMirror(w http.ResponseWriter, ctx context.Context, before protocol.Thread, nextCaptainID string) bool {
	prevCap := threadEffectiveDriveCaptain(before)
	nextCap := strings.TrimSpace(nextCaptainID)
	if prevCap == nextCap {
		return true
	}
	if s.hasActiveTurnOrSideTurn(ctx, before) {
		writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before changing this thread's captain binding")
		return false
	}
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
	flushCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.drive.RetireSandboxDrive(flushCtx, execTarget, driveDir, before.WorkspaceID, flushCap, before.ID, driveThreadAuthorLabel(before)); err != nil {
		log.Printf("drive: retire sandbox mirror for thread %s (prev=%s next=%s): %v", before.ID, prevCap, nextCap, err)
		return err
	}
	return nil
}

// retireDisallowedCrewDriveMirrors purges `/workspace/.drive` on running cloud crew/integration
// sandboxes that are no longer allowed to mirror afterCap's Drive after a captain visibility or
// editor tightening (TON-274). Idle sandboxes that were previously allowed flush unsaved local
// work to afterCap before clearing; on active turns or flush failure, mirrored private files are
// still purged via ClearDisallowedSandboxDrive so wider-visibility threads never retain private
// captain Drive files.
func (s *Server) retireDisallowedCrewDriveMirrors(ctx context.Context, beforeCap, afterCap protocol.Thread) {
	if s.drive == nil || s.db == nil || !afterCap.IsCaptain || afterCap.Visibility != "private" {
		return
	}
	bound := s.listCaptainBoundThreads(ctx, afterCap.WorkspaceID, afterCap.ID)
	for _, crew := range bound {
		if !isCloudTargetID(crew.TargetID) || drive.CanShareCaptainDrive(crew, afterCap) {
			continue
		}
		s.retireOneDisallowedCrewDriveMirror(ctx, beforeCap, afterCap, crew)
	}
}

func (s *Server) retireOneDisallowedCrewDriveMirror(ctx context.Context, beforeCap, afterCap, crew protocol.Thread) {
	retireCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	tgtCfg, err := s.db.GetTarget(retireCtx, crew.TargetID)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("drive: visibility tighten lookup target for crew %s: %v", crew.ID, err)
		}
		return
	}
	_, execTarget, err := s.cloudExecTarget(retireCtx, tgtCfg, crew.ID)
	if err != nil {
		if !errors.Is(err, errSandboxNotRunning) {
			log.Printf("drive: visibility tighten exec target for crew %s: %v", crew.ID, err)
		}
		return
	}
	if execTarget == nil {
		return
	}
	driveDir := s.resolveLiveCloudDriveDir(retireCtx, execTarget, crew)
	if !s.hasActiveTurnOrSideTurn(retireCtx, crew) && drive.CanShareCaptainDrive(crew, beforeCap) {
		if err := s.drive.RetireSandboxDrive(retireCtx, execTarget, driveDir, crew.WorkspaceID, afterCap.ID, crew.ID, driveThreadAuthorLabel(crew)); err == nil {
			return
		} else {
			log.Printf("drive: visibility tighten flush+retire crew %s (captain %s) failed, falling back to purge: %v", crew.ID, afterCap.ID, err)
		}
	}
	if _, err := s.drive.ClearDisallowedSandboxDrive(retireCtx, execTarget, driveDir, true); err != nil {
		log.Printf("drive: visibility tighten purge crew %s (captain %s): %v", crew.ID, afterCap.ID, err)
	}
}

func (s *Server) listCaptainBoundThreads(ctx context.Context, workspaceID, captainID string) []protocol.Thread {
	const pageSize = 500
	seen := make(map[string]struct{})
	var out []protocol.Thread
	collect := func(filter db.ThreadFilter) {
		for offset := 0; ; offset += pageSize {
			f := filter
			f.WorkspaceID = workspaceID
			f.AllVisibility = true
			f.IncludeArchived = true
			f.Limit = pageSize
			f.Offset = offset
			batch, err := s.db.ListThreads(ctx, f)
			if err != nil {
				log.Printf("drive: list threads bound to captain %s: %v", captainID, err)
				return
			}
			for _, th := range batch {
				if _, ok := seen[th.ID]; ok {
					continue
				}
				seen[th.ID] = struct{}{}
				out = append(out, th)
			}
			if len(batch) < pageSize {
				return
			}
		}
	}
	collect(db.ThreadFilter{CaptainID: captainID})
	collect(db.ThreadFilter{IntegrationBotID: captainID})
	return out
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
