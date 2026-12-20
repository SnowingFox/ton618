package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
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

const sandboxQuarantineScript = sandboxPyOpenRootHelper + `
import json, secrets, time

drive_dir = os.path.normpath(sys.argv[1])
rel_paths = json.loads(sys.argv[2])
if not rel_paths:
    sys.stdout.write(json.dumps({"quarantineDir": "", "moved": []}))
    sys.exit(0)

parent, base = os.path.split(drive_dir)
if not parent or not base or base in (".", ".."):
    raise OSError("invalid drive directory")

pfd = os.open(parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
try:
    try:
        src_root_fd = os.open(base, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=pfd)
    except FileNotFoundError:
        sys.stdout.write(json.dumps({"quarantineDir": "", "moved": []}))
        sys.exit(0)
    try:
        stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
        qname = ""
        for _ in range(16):
            cand = f".drive-unsaved-{stamp}-{secrets.token_hex(4)}"
            try:
                os.mkdir(cand, 0o700, dir_fd=pfd)
                qname = cand
                break
            except FileExistsError:
                continue
        if not qname:
            raise OSError("failed to allocate quarantine directory")

        dst_root_fd = os.open(qname, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=pfd)
        moved = []
        try:
            for rel in rel_paths:
                parts = split_rel(rel)
                src_cur = src_root_fd
                src_opened = []
                missing = False
                for seg in parts[:-1]:
                    try:
                        nfd = os.open(seg, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=src_cur)
                    except FileNotFoundError:
                        missing = True
                        break
                    src_opened.append(nfd)
                    src_cur = nfd
                try:
                    if missing:
                        continue
                    leaf = parts[-1]
                    try:
                        lst = os.lstat(leaf, dir_fd=src_cur)
                    except FileNotFoundError:
                        continue
                    if not stat.S_ISREG(lst.st_mode):
                        continue

                    dst_cur = dst_root_fd
                    dst_opened = []
                    try:
                        for seg in parts[:-1]:
                            try:
                                os.mkdir(seg, 0o700, dir_fd=dst_cur)
                            except FileExistsError:
                                pass
                            nfd = os.open(seg, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=dst_cur)
                            dst_opened.append(nfd)
                            dst_cur = nfd
                        os.rename(leaf, leaf, src_dir_fd=src_cur, dst_dir_fd=dst_cur)
                        moved.append(rel)
                    finally:
                        for fd in reversed(dst_opened):
                            os.close(fd)
                finally:
                    for fd in reversed(src_opened):
                        os.close(fd)
        finally:
            os.close(dst_root_fd)

        if not moved:
            try:
                os.rmdir(qname, dir_fd=pfd)
            except OSError:
                pass
            qname = ""
        qpath = os.path.join(parent, qname) if qname else ""
        sys.stdout.write(json.dumps({"quarantineDir": qpath, "moved": moved}))
    finally:
        os.close(src_root_fd)
finally:
    os.close(pfd)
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

func quarantineUnsavedSandboxFiles(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, relPaths []string) (string, error) {
	if len(relPaths) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(relPaths)
	if err != nil {
		return "", err
	}
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "python3",
		Args:    []string{"-I", "-c", sandboxQuarantineScript, driveDir, string(raw)},
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return "", err
	}
	if res == nil || res.ExitCode != 0 {
		stderr := ""
		if res != nil {
			stderr = strings.TrimSpace(res.Stderr)
		}
		return "", fmt.Errorf("quarantine unsaved sandbox drive files: %s", stderr)
	}
	var payload struct {
		QuarantineDir string   `json:"quarantineDir"`
		Moved         []string `json:"moved"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &payload); err != nil {
		return "", fmt.Errorf("decode quarantine result: %w", err)
	}
	return payload.QuarantineDir, nil
}

// unsavedSandboxDrivePaths returns sorted relative paths of local files in scan whose bytes differ
// from the last synced manifest hash (i.e. brand-new or locally modified files not yet in Drive).
func unsavedSandboxDrivePaths(scan sandboxScan) []string {
	var out []string
	for rel, local := range scan.Files {
		if scan.Manifest.Files[rel] != local.SHA256 {
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

// hasUnsavedSandboxDriveFiles reports whether scan contains any local file whose content differs
// from the last synced manifest hash (i.e. new or locally modified files not yet flushed to Drive).
func hasUnsavedSandboxDriveFiles(scan sandboxScan) bool {
	return len(unsavedSandboxDrivePaths(scan)) > 0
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

// ClearDisallowedSandboxDrive purges mirrored captain files and sync metadata from driveDir when
// its sync manifest binds a captain that the thread is no longer permitted to mirror (e.g. after
// captain visibility/editor tightening or demotion, TON-274). Any unsaved local files (new or
// modified relative to `.ton618-sync.json`) are first moved atomically (`O_NOFOLLOW`) into a
// sibling `.drive-unsaved-<ts>-<rand>` quarantine directory so local work is preserved while clean
// mirrored private Drive files and future sync access are removed (YM-253-2). Standalone threads
// without a captain sync manifest are left untouched and an absent driveDir is never created.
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
	scan, exists, err := scanSandboxDriveIfPresent(ctx, execTarget, driveDir)
	if err != nil {
		return false, fmt.Errorf("scan sandbox drive before disallowed purge: %w", err)
	}
	if !exists {
		return false, nil
	}
	if unsaved := unsavedSandboxDrivePaths(scan); len(unsaved) > 0 {
		qDir, qErr := quarantineUnsavedSandboxFiles(ctx, execTarget, driveDir, unsaved)
		if qErr != nil {
			return false, fmt.Errorf("quarantine unsaved sandbox drive files: %w", qErr)
		}
		if qDir != "" {
			log.Printf("drive: quarantined %d unsaved local file(s) from %s to %s before purging disallowed mirror", len(unsaved), driveDir, qDir)
		}
	}
	if err := clearSandboxDrive(ctx, execTarget, driveDir); err != nil {
		return false, err
	}
	return true, nil
}
