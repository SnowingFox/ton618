package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

const sandboxInspectManifestScript = sandboxPyOpenRootHelper + `
import json

drive_dir = sys.argv[1]
manifest_name = sys.argv[2]
max_manifest = 4 * 1024 * 1024

try:
    root_fd = open_drive_root(drive_dir, create=False)
except FileNotFoundError:
    sys.stdout.write(json.dumps({"dirExists": False, "manifestExists": False, "manifestRaw": ""}))
    sys.exit(0)

try:
    manifest_raw = ""
    try:
        mst = os.lstat(manifest_name, dir_fd=root_fd)
    except FileNotFoundError:
        mst = None
    if mst is not None:
        if not stat.S_ISREG(mst.st_mode):
            raise OSError("sync manifest is not a regular file")
        mfd = os.open(manifest_name, os.O_RDONLY | os.O_NOFOLLOW, dir_fd=root_fd)
        try:
            if not stat.S_ISREG(os.fstat(mfd).st_mode):
                raise OSError("sync manifest is not a regular file")
            chunks = []
            total = 0
            while total < max_manifest:
                b = os.read(mfd, min(65536, max_manifest - total))
                if not b:
                    break
                chunks.append(b)
                total += len(b)
            manifest_raw = b"".join(chunks).decode("utf-8", "replace")
        finally:
            os.close(mfd)
    sys.stdout.write(json.dumps({"dirExists": True, "manifestExists": mst is not None, "manifestRaw": manifest_raw}))
finally:
    os.close(root_fd)
`

func inspectSandboxManifest(ctx context.Context, execTarget target.ExecutionTarget, driveDir string) (dirExists, manifestExists bool, manifestRaw string, err error) {
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "python3",
		Args:    []string{"-I", "-c", sandboxInspectManifestScript, driveDir, syncManifestName},
		Timeout: 15 * time.Second,
	})
	if err != nil {
		return false, false, "", err
	}
	if res == nil || res.ExitCode != 0 {
		stderr := ""
		if res != nil {
			stderr = strings.TrimSpace(res.Stderr)
		}
		return false, false, "", fmt.Errorf("inspect sandbox drive manifest: %s", stderr)
	}
	var payload struct {
		DirExists      bool   `json:"dirExists"`
		ManifestExists bool   `json:"manifestExists"`
		ManifestRaw    string `json:"manifestRaw"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &payload); err != nil {
		return false, false, "", fmt.Errorf("decode sandbox drive manifest inspection: %w", err)
	}
	return payload.DirExists, payload.ManifestExists, payload.ManifestRaw, nil
}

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
// and clears the mirror ONLY after the flush completes without error, so reassigning, detaching,
// or demoting a thread can neither lose unsynced local files nor publish stale files to a different
// captain. When prevCaptainID is empty and unsaved local files exist (including standalone/detached
// threads with no captain manifest), RetireSandboxDrive refuses to clear so local work is preserved
// (TON-277).
func (s *Service) RetireSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, prevCaptainID, threadID, authorName string) error {
	if execTarget == nil || strings.TrimSpace(driveDir) == "" {
		return nil
	}
	prevCaptainID = strings.TrimSpace(prevCaptainID)
	scan, exists, err := scanSandboxDriveIfPresent(ctx, execTarget, driveDir)
	if err != nil {
		return fmt.Errorf("scan sandbox drive before retire: %w", err)
	}
	if !exists {
		return nil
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
	} else if len(scan.Files) > 0 {
		if scan.Manifest.CaptainID == "" {
			return fmt.Errorf("sandbox drive mirror has %d unsaved local file(s) with no captain binding; preserve local files before retiring", len(scan.Files))
		}
		if hasUnsavedSandboxDriveFiles(scan) {
			return fmt.Errorf("sandbox drive mirror has unsaved files bound to captain %s; flush before retiring", scan.Manifest.CaptainID)
		}
	}
	return clearSandboxDrive(ctx, execTarget, driveDir)
}

// ClearDisallowedSandboxDrive purges driveDir when its sync manifest binds a captain that the
// thread is no longer permitted to mirror (e.g. a private captain after visibility/editor tightening
// or demotion, TON-274). Standalone threads without a captain sync manifest are left untouched and
// an absent driveDir is never created.
func (s *Service) ClearDisallowedSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, threadHasDisallowedCaptain bool) (bool, error) {
	if execTarget == nil || strings.TrimSpace(driveDir) == "" {
		return false, nil
	}
	dirExists, manifestExists, manifestRaw, err := inspectSandboxManifest(ctx, execTarget, driveDir)
	if err != nil {
		return false, err
	}
	if !dirExists || !manifestExists {
		return false, nil
	}
	manifest, corrupt := parseSyncManifestChecked(manifestRaw)
	emptyManifest := strings.TrimSpace(manifestRaw) == ""
	if manifest.CaptainID == "" && len(manifest.Files) == 0 && !((corrupt || emptyManifest) && threadHasDisallowedCaptain) {
		return false, nil
	}
	if err := clearSandboxDrive(ctx, execTarget, driveDir); err != nil {
		return false, err
	}
	return true, nil
}
