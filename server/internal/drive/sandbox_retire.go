package drive

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// hasUnsavedSandboxDriveFiles reports whether scan contains any local file whose content differs
// from the last synced manifest hash (i.e. new or locally modified files not yet flushed to Drive).
func hasUnsavedSandboxDriveFiles(scan sandboxScan) bool {
	for rel, local := range scan.Files {
		if scan.Manifest.Files[rel] != local.SHA256 {
			return true
		}
	}
	return false
}

// RetireSandboxDrive flushes any unsaved local artifacts in driveDir to prevCaptainID (when set)
// and clears the mirror ONLY after the flush completes without error, so reassigning or detaching
// a thread can neither lose unsynced local files nor publish stale files to a different captain.
func (s *Service) RetireSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, prevCaptainID, threadID, authorName string) error {
	if execTarget == nil || strings.TrimSpace(driveDir) == "" {
		return nil
	}
	prevCaptainID = strings.TrimSpace(prevCaptainID)
	scan, err := scanSandboxDrive(ctx, execTarget, driveDir)
	if err != nil {
		return fmt.Errorf("scan sandbox drive before retire: %w", err)
	}
	if prevCaptainID != "" {
		if !s.Ready() {
			return errors.New("drive service is not ready to flush sandbox mirror")
		}
		if scan.Manifest.CaptainID != "" && scan.Manifest.CaptainID != prevCaptainID {
			if hasUnsavedSandboxDriveFiles(scan) {
				return fmt.Errorf("sandbox drive mirror is bound to captain %s with unsaved files, not %s", scan.Manifest.CaptainID, prevCaptainID)
			}
		} else {
			if _, err := s.SyncSandboxPush(ctx, execTarget, driveDir, workspaceID, prevCaptainID, threadID, authorName); err != nil {
				return fmt.Errorf("flush sandbox drive to captain %s: %w", prevCaptainID, err)
			}
		}
	} else if scan.Manifest.CaptainID != "" && hasUnsavedSandboxDriveFiles(scan) {
		return fmt.Errorf("sandbox drive mirror has unsaved files bound to captain %s; flush before retiring", scan.Manifest.CaptainID)
	}
	return clearSandboxDrive(ctx, execTarget, driveDir)
}
