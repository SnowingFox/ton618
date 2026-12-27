package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// execCheckedReader wraps a StreamProcess's stdout so reaching EOF checks proc.Wait() first.
// Any non-zero exit or broken pipe is returned as a read error before PutFile can commit.
type execCheckedReader struct {
	r    io.Reader
	wait func() error
}

func (e *execCheckedReader) Read(p []byte) (int, error) {
	if e.r == nil {
		if e.wait != nil {
			if err := e.wait(); err != nil {
				return 0, err
			}
		}
		return 0, io.EOF
	}
	n, err := e.r.Read(p)
	if errors.Is(err, io.EOF) && e.wait != nil {
		if waitErr := e.wait(); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

const (
	// SandboxDriveDirName is the folder inside a cloud sandbox's workspace root that syncs with Captain Drive.
	SandboxDriveDirName = ".drive"
	// syncManifestName records the bound captainId and last-synced sha256 per relative path inside the sandbox Drive folder.
	syncManifestName = ".ton618-sync.json"

	// MaxAutoPullFileBytes caps single-file auto-pull into a sandbox (larger files stay fetchable via `ton drive get`).
	MaxAutoPullFileBytes int64 = 50 << 20
	// MaxAutoPullTotalBytes caps total bytes auto-pulled on a single sync pass so sandbox starts stay fast.
	MaxAutoPullTotalBytes int64 = 200 << 20
)

// sandboxPyOpenRootHelper opens drive_dir using O_DIRECTORY | O_NOFOLLOW on both its parent workspace
// root and the .drive leaf so a symlinked workspace or symlinked .drive can never escape the mirror.
const sandboxPyOpenRootHelper = `
import os, stat, sys

def open_drive_root(drive_dir, create):
    drive_dir = os.path.normpath(drive_dir)
    parent, base = os.path.split(drive_dir)
    if not parent or not base or base in (".", ".."):
        raise OSError("invalid drive directory")
    pfd = os.open(parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        if create:
            try:
                os.mkdir(base, 0o755, dir_fd=pfd)
            except FileExistsError:
                pass
        return os.open(base, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=pfd)
    finally:
        os.close(pfd)

def split_rel(rel):
    if not rel or "\x00" in rel or "\\" in rel:
        raise ValueError("invalid relative path")
    parts = rel.split("/")
    for seg in parts:
        if not seg or seg in (".", ".."):
            raise ValueError("invalid path segment")
    return parts
`

const sandboxScanScript = sandboxPyOpenRootHelper + `
import hashlib, json

drive_dir = sys.argv[1]
manifest_name = sys.argv[2]
create_root = len(sys.argv) <= 3 or sys.argv[3] == "1"
max_manifest = 4 * 1024 * 1024

try:
    root_fd = open_drive_root(drive_dir, create=create_root)
except FileNotFoundError:
    if not create_root:
        sys.stdout.write(json.dumps({"exists": False, "manifestExists": False, "manifestRaw": "", "files": []}))
        sys.exit(0)
    raise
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

    files = []
    skipped = []
    def walk(cur_fd, prefix):
        for name in sorted(os.listdir(cur_fd)):
            if name == manifest_name or name == ".DS_Store" or name.startswith(".ton618-tmp-"):
                continue
            rel = f"{prefix}/{name}" if prefix else name
            if any(c in name for c in ("\x00", "\n", "\r", "/", "\\")):
                skipped.append(rel)
                continue
            try:
                st = os.lstat(name, dir_fd=cur_fd)
            except FileNotFoundError:
                continue
            except OSError:
                skipped.append(rel)
                continue
            if stat.S_ISLNK(st.st_mode):
                skipped.append(rel)
                continue
            if stat.S_ISDIR(st.st_mode):
                try:
                    sub_fd = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=cur_fd)
                except OSError:
                    skipped.append(rel)
                    continue
                try:
                    walk(sub_fd, rel)
                finally:
                    os.close(sub_fd)
            elif stat.S_ISREG(st.st_mode):
                try:
                    ffd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW, dir_fd=cur_fd)
                except OSError:
                    skipped.append(rel)
                    continue
                try:
                    if not stat.S_ISREG(os.fstat(ffd).st_mode):
                        continue
                    h = hashlib.sha256()
                    sz = 0
                    while True:
                        buf = os.read(ffd, 65536)
                        if not buf:
                            break
                        h.update(buf)
                        sz += len(buf)
                    files.append({"path": rel, "sha256": h.hexdigest(), "size": sz})
                finally:
                    os.close(ffd)

    walk(root_fd, "")
    sys.stdout.write(json.dumps({"exists": True, "manifestExists": mst is not None, "manifestRaw": manifest_raw, "files": files, "skipped": skipped}))
finally:
    os.close(root_fd)
`

const sandboxWriteScript = sandboxPyOpenRootHelper + `
import secrets

drive_dir = sys.argv[1]
rel_path = sys.argv[2]
expected_size = int(sys.argv[3])
parts = split_rel(rel_path)

cur_fd = open_drive_root(drive_dir, create=True)
try:
    for seg in parts[:-1]:
        try:
            next_fd = os.open(seg, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=cur_fd)
        except FileNotFoundError:
            try:
                os.mkdir(seg, 0o755, dir_fd=cur_fd)
            except FileExistsError:
                pass
            next_fd = os.open(seg, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=cur_fd)
        os.close(cur_fd)
        cur_fd = next_fd

    leaf = parts[-1]
    try:
        lst = os.lstat(leaf, dir_fd=cur_fd)
        if not stat.S_ISREG(lst.st_mode):
            raise OSError(f"refusing to overwrite non-regular entry: {leaf}")
    except FileNotFoundError:
        pass

    tmp = f".ton618-tmp-{os.getpid()}-{secrets.token_hex(6)}"
    tfd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=cur_fd)
    got = 0
    try:
        try:
            while True:
                buf = sys.stdin.buffer.read(65536)
                if not buf:
                    break
                view = memoryview(buf)
                written = 0
                while written < len(buf):
                    n = os.write(tfd, view[written:])
                    if n <= 0:
                        raise OSError("short write to temp file")
                    written += n
                got += len(buf)
        finally:
            os.close(tfd)
        if expected_size >= 0 and got != expected_size:
            raise OSError(f"short write: got {got} want {expected_size}")
        try:
            lst = os.lstat(leaf, dir_fd=cur_fd)
            if not stat.S_ISREG(lst.st_mode):
                raise OSError(f"refusing to overwrite non-regular entry: {leaf}")
        except FileNotFoundError:
            pass
        os.replace(tmp, leaf, src_dir_fd=cur_fd, dst_dir_fd=cur_fd)
    except Exception:
        try:
            os.unlink(tmp, dir_fd=cur_fd)
        except OSError:
            pass
        raise
finally:
    os.close(cur_fd)
`

const sandboxReadScript = sandboxPyOpenRootHelper + `
drive_dir = sys.argv[1]
rel_path = sys.argv[2]
parts = split_rel(rel_path)

cur_fd = open_drive_root(drive_dir, create=False)
try:
    for seg in parts[:-1]:
        next_fd = os.open(seg, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=cur_fd)
        os.close(cur_fd)
        cur_fd = next_fd
    ffd = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW, dir_fd=cur_fd)
    try:
        if not stat.S_ISREG(os.fstat(ffd).st_mode):
            raise OSError("refusing to read non-regular file")
        out = sys.stdout.buffer
        while True:
            buf = os.read(ffd, 65536)
            if not buf:
                break
            out.write(buf)
        out.flush()
    finally:
        os.close(ffd)
finally:
    os.close(cur_fd)
`

const sandboxDeleteCleanScript = sandboxPyOpenRootHelper + `
import hashlib, json

drive_dir = sys.argv[1]
targets = json.loads(sys.argv[2])

try:
    root_fd = open_drive_root(drive_dir, create=False)
except FileNotFoundError:
    sys.stdout.write("[]")
    sys.exit(0)

removed = []
try:
    for rel, want_sha in targets.items():
        try:
            parts = split_rel(rel)
        except ValueError:
            continue
        want_sha = str(want_sha).strip().lower()
        stack = []
        cur_fd = root_fd
        missing = False
        failed = False
        for seg in parts[:-1]:
            try:
                next_fd = os.open(seg, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=cur_fd)
            except FileNotFoundError:
                missing = True
                break
            except OSError:
                failed = True
                break
            stack.append((cur_fd, seg, next_fd))
            cur_fd = next_fd
        try:
            if missing:
                removed.append(rel)
                continue
            if failed:
                continue
            leaf = parts[-1]
            try:
                lst = os.lstat(leaf, dir_fd=cur_fd)
            except FileNotFoundError:
                removed.append(rel)
                continue
            except OSError:
                continue
            if not stat.S_ISREG(lst.st_mode):
                continue
            try:
                ffd = os.open(leaf, os.O_RDONLY | os.O_NOFOLLOW, dir_fd=cur_fd)
            except FileNotFoundError:
                removed.append(rel)
                continue
            except OSError:
                continue
            try:
                if not stat.S_ISREG(os.fstat(ffd).st_mode):
                    continue
                h = hashlib.sha256()
                while True:
                    buf = os.read(ffd, 65536)
                    if not buf:
                        break
                    h.update(buf)
                actual_sha = h.hexdigest()
            finally:
                os.close(ffd)
            if actual_sha != want_sha:
                continue
            try:
                os.unlink(leaf, dir_fd=cur_fd)
                removed.append(rel)
            except FileNotFoundError:
                removed.append(rel)
            except OSError:
                continue
        finally:
            while stack:
                parent_fd, seg, child_fd = stack.pop()
                os.close(child_fd)
                try:
                    os.rmdir(seg, dir_fd=parent_fd)
                except OSError:
                    pass
    sys.stdout.write(json.dumps(removed))
finally:
    os.close(root_fd)
`

const sandboxClearScript = sandboxPyOpenRootHelper + `
drive_dir = sys.argv[1]
try:
    root_fd = open_drive_root(drive_dir, create=False)
except FileNotFoundError:
    sys.exit(0)

def clear_dir(cur_fd):
    for name in os.listdir(cur_fd):
        try:
            st = os.lstat(name, dir_fd=cur_fd)
        except FileNotFoundError:
            continue
        if stat.S_ISDIR(st.st_mode):
            try:
                sub_fd = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=cur_fd)
            except FileNotFoundError:
                continue
            try:
                clear_dir(sub_fd)
            finally:
                os.close(sub_fd)
            try:
                os.rmdir(name, dir_fd=cur_fd)
            except FileNotFoundError:
                pass
        else:
            try:
                os.unlink(name, dir_fd=cur_fd)
            except FileNotFoundError:
                pass

try:
    clear_dir(root_fd)
finally:
    os.close(root_fd)
`

// scanSandboxDrive ensures driveDir exists (refusing symlinks) and returns every regular file's
// sha256 & size plus the parsed sync manifest.
func scanSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir string) (sandboxScan, error) {
	scan, _, err := scanSandboxDriveWithCreate(ctx, execTarget, driveDir, true)
	return scan, err
}

func scanSandboxDriveIfPresent(ctx context.Context, execTarget target.ExecutionTarget, driveDir string) (sandboxScan, bool, error) {
	return scanSandboxDriveWithCreate(ctx, execTarget, driveDir, false)
}

func scanSandboxDriveWithCreate(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, create bool) (sandboxScan, bool, error) {
	createArg := "0"
	if create {
		createArg = "1"
	}
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "python3",
		Args:    []string{"-I", "-c", sandboxScanScript, driveDir, syncManifestName, createArg},
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return sandboxScan{}, false, err
	}
	if res == nil || res.ExitCode != 0 {
		stderr := ""
		if res != nil {
			stderr = strings.TrimSpace(res.Stderr)
		}
		return sandboxScan{}, false, fmt.Errorf("scan sandbox drive: %s", stderr)
	}

	var payload struct {
		Exists         bool               `json:"exists"`
		ManifestExists bool               `json:"manifestExists"`
		ManifestRaw    string             `json:"manifestRaw"`
		Files          []sandboxLocalFile `json:"files"`
		Skipped        []string           `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &payload); err != nil {
		return sandboxScan{}, false, fmt.Errorf("decode sandbox drive scan: %w", err)
	}
	if !payload.Exists {
		return sandboxScan{Files: make(map[string]sandboxLocalFile), Manifest: newSyncManifest("")}, false, nil
	}

	manifest, corrupt := parseSyncManifestChecked(payload.ManifestRaw)
	out := sandboxScan{
		Files:           make(map[string]sandboxLocalFile, len(payload.Files)),
		Manifest:        manifest,
		ManifestExists:  payload.ManifestExists,
		ManifestCorrupt: corrupt,
		Skipped:         payload.Skipped,
	}
	for _, f := range payload.Files {
		sha := strings.ToLower(strings.TrimSpace(f.SHA256))
		if f.Size < 0 || len(sha) != 64 {
			continue
		}
		rel, err := NormalizePath(f.Path, false)
		if err != nil || rel != f.Path { // Drive has no such name
			out.Skipped = append(out.Skipped, f.Path)
		}
		if err != nil || shouldIgnoreSandboxPath(rel) {
			continue
		}
		out.Files[rel] = sandboxLocalFile{Path: rel, SHA256: sha, Size: f.Size}
	}
	return out, true, nil
}

func writeSandboxFile(ctx context.Context, execTarget target.ExecutionTarget, driveDir, relPath string, r io.Reader, expectedSize int64) error {
	proc, err := execTarget.ExecStream(ctx, target.ExecRequest{
		Command: "python3",
		Args:    []string{"-I", "-c", sandboxWriteScript, driveDir, relPath, strconv.FormatInt(expectedSize, 10)},
		Timeout: 60 * time.Second,
	})
	if err != nil {
		return err
	}
	// Drain stdout/stderr concurrently so the remote process never blocks on a full pipe.
	doneOut := make(chan struct{})
	go func() {
		defer close(doneOut)
		if proc.Stdout != nil {
			_, _ = io.Copy(io.Discard, proc.Stdout)
		}
	}()
	var stderrBuf bytes.Buffer
	doneErr := make(chan struct{})
	go func() {
		defer close(doneErr)
		if proc.Stderr != nil {
			_, _ = io.Copy(&stderrBuf, io.LimitReader(proc.Stderr, 4096))
		}
	}()

	_, copyErr := io.Copy(proc.Stdin, r)
	if copyErr != nil {
		// Cancel before closing stdin so the writer cannot see a clean EOF and commit a truncated file.
		_ = proc.Cancel()
	}
	closeErr := proc.Stdin.Close()
	waitErr := proc.Wait()
	<-doneOut
	<-doneErr
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(textcut.Whole(stderrBuf.String())); msg != "" {
			return fmt.Errorf("%w: %s", waitErr, msg)
		}
		return waitErr
	}
	return nil
}

func writeSandboxManifest(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, manifest syncManifest) error {
	if manifest.Files == nil {
		manifest.Files = make(map[string]string)
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return writeSandboxFile(ctx, execTarget, driveDir, syncManifestName, bytes.NewReader(data), int64(len(data)))
}

func removeCleanSandboxFiles(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, targets map[string]string) ([]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(targets)
	if err != nil {
		return nil, err
	}
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "python3",
		Args:    []string{"-I", "-c", sandboxDeleteCleanScript, driveDir, string(raw)},
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	if res == nil || res.ExitCode != 0 {
		stderr := ""
		if res != nil {
			stderr = strings.TrimSpace(res.Stderr)
		}
		return nil, fmt.Errorf("remove stale sandbox drive files: %s", stderr)
	}
	var removed []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &removed); err != nil {
		return nil, fmt.Errorf("decode removed sandbox drive files: %w", err)
	}
	return removed, nil
}

func clearSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir string) error {
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "python3",
		Args:    []string{"-I", "-c", sandboxClearScript, driveDir},
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return err
	}
	if res == nil || res.ExitCode != 0 {
		stderr := ""
		if res != nil {
			stderr = strings.TrimSpace(res.Stderr)
		}
		return fmt.Errorf("clear sandbox drive: %s", stderr)
	}
	return nil
}

// SyncSandboxPull copies files from Captain Drive into the sandbox's driveDir (e.g. /workspace/.drive).
// Existing local files modified since the last sync are never clobbered; clean local files that were
// deleted or renamed remotely are removed and empty subdirectories pruned.
func (s *Service) SyncSandboxPull(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID string) (int, error) {
	if !s.Ready() || execTarget == nil || strings.TrimSpace(driveDir) == "" || strings.TrimSpace(captainID) == "" {
		return 0, nil
	}
	entries, err := s.db.ListDriveEntries(ctx, captainID, "", true, "", 0)
	if err != nil {
		return 0, err
	}
	scan, err := scanSandboxDrive(ctx, execTarget, driveDir)
	if err != nil {
		return 0, err
	}
	if scan.Manifest.Files == nil {
		scan.Manifest.Files = make(map[string]string)
	}

	manifestChanged := scan.ManifestCorrupt
	// If the mirror belonged to a different captain, refuse to wipe unsaved local artifacts belonging
	// to the previous captain; only reset cleanly once all previous files were flushed.
	if scan.Manifest.CaptainID != "" && scan.Manifest.CaptainID != captainID {
		if hasUnsavedSandboxDriveFiles(scan) {
			return 0, fmt.Errorf("sandbox drive mirror has unsaved files for captain %s; flush before pulling %s", scan.Manifest.CaptainID, captainID)
		}
		log.Printf("drive sync pull %s: mirror belonged to captain %s; resetting clean mirror before pulling %s", captainID, scan.Manifest.CaptainID, captainID)
		if err := clearSandboxDrive(ctx, execTarget, driveDir); err != nil {
			return 0, err
		}
		scan.Files = make(map[string]sandboxLocalFile)
		scan.Manifest = newSyncManifest(captainID)
		manifestChanged = true
	} else if scan.Manifest.CaptainID != captainID {
		scan.Manifest.CaptainID = captainID
		manifestChanged = true
	}

	remoteFiles := make(map[string]protocol.DriveEntry, len(entries))
	for _, entry := range entries {
		if entry.Kind == protocol.DriveEntryKindFile && !shouldIgnoreSandboxPath(entry.Path) {
			remoteFiles[entry.Path] = entry
		}
	}

	// Reconcile remote deletions and renames: remove previously synced local files whose bytes are
	// still unchanged from the manifest (clean), while preserving any locally modified (dirty) file.
	staleClean := make(map[string]string)
	for rel, syncedSHA := range scan.Manifest.Files {
		if _, existsRemotely := remoteFiles[rel]; existsRemotely {
			continue
		}
		local, hasLocal := scan.Files[rel]
		if !hasLocal {
			delete(scan.Manifest.Files, rel)
			manifestChanged = true
			continue
		}
		if local.SHA256 == syncedSHA {
			staleClean[rel] = syncedSHA
		} else {
			// Local file was modified after its last sync: preserve local edits on disk and drop
			// the stale manifest hash so subsequent push can preserve it.
			delete(scan.Manifest.Files, rel)
			manifestChanged = true
		}
	}
	if len(staleClean) > 0 {
		removed, rmErr := removeCleanSandboxFiles(ctx, execTarget, driveDir, staleClean)
		if rmErr != nil {
			log.Printf("drive sync pull %s: remove stale local files: %s", captainID, errkind.Of(rmErr))
		} else {
			for _, rel := range removed {
				delete(scan.Manifest.Files, rel)
				delete(scan.Files, rel)
				manifestChanged = true
			}
		}
	}

	pulled := 0
	var totalBytes int64
	for _, entry := range entries {
		if ctx.Err() != nil {
			return pulled, ctx.Err()
		}
		if entry.Kind != protocol.DriveEntryKindFile || entry.BlobKey == "" || shouldIgnoreSandboxPath(entry.Path) {
			continue
		}
		if entry.SizeBytes > MaxAutoPullFileBytes || totalBytes+entry.SizeBytes > MaxAutoPullTotalBytes {
			continue
		}
		local, hasLocal := scan.Files[entry.Path]
		if hasLocal && local.SHA256 == entry.SHA256 {
			if scan.Manifest.Files[entry.Path] != entry.SHA256 {
				scan.Manifest.Files[entry.Path] = entry.SHA256
				manifestChanged = true
			}
			continue
		}
		// Never clobber an unpushed local modification made during the turn.
		if hasLocal {
			lastSynced := scan.Manifest.Files[entry.Path]
			if lastSynced == "" || local.SHA256 != lastSynced {
				continue
			}
		}
		rc, err := s.blobs.Get(ctx, entry.BlobKey)
		if err != nil {
			log.Printf("drive sync pull %s: open the blob of file %s: %s", captainID, entry.ID, errkind.Of(err))
			continue
		}
		wErr := writeSandboxFile(ctx, execTarget, driveDir, entry.Path, rc, entry.SizeBytes)
		_ = rc.Close()
		if wErr != nil {
			log.Printf("drive sync pull %s: write file %s to the sandbox: %s", captainID, entry.ID, errkind.Of(wErr))
			continue
		}
		scan.Manifest.Files[entry.Path] = entry.SHA256
		manifestChanged = true
		totalBytes += entry.SizeBytes
		pulled++
	}
	if manifestChanged {
		if err := writeSandboxManifest(ctx, execTarget, driveDir, scan.Manifest); err != nil {
			log.Printf("drive sync pull %s: write manifest: %s", captainID, errkind.Of(err))
		}
	}
	return pulled, nil
}

// SyncSandboxPush uploads new or modified files from the sandbox's driveDir into Captain Drive.
// Additive/update-only so concurrent crew sandboxes never delete each other's artifacts.
func (s *Service) SyncSandboxPush(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID, threadID, authorName string) (int, error) {
	if !s.Ready() || execTarget == nil || strings.TrimSpace(driveDir) == "" || strings.TrimSpace(captainID) == "" {
		return 0, nil
	}
	scan, err := scanSandboxDrive(ctx, execTarget, driveDir)
	if err != nil {
		return 0, err
	}
	if scan.Manifest.Files == nil {
		scan.Manifest.Files = make(map[string]string)
	}
	// Never publish files from a mirror bound to a different captain into captainID.
	if scan.Manifest.CaptainID != "" && scan.Manifest.CaptainID != captainID {
		log.Printf("drive sync push %s: refusing to push mirror bound to captain %s into captain %s", threadID, scan.Manifest.CaptainID, captainID)
		return 0, nil
	}
	if len(scan.Files) == 0 {
		if scan.ManifestCorrupt {
			if err := writeSandboxManifest(ctx, execTarget, driveDir, newSyncManifest(captainID)); err != nil {
				log.Printf("drive sync push %s: repair corrupt manifest: %s", captainID, errkind.Of(err))
			}
		}
		return 0, nil
	}
	entries, err := s.db.ListDriveEntries(ctx, captainID, "", true, "", 0)
	if err != nil {
		return 0, err
	}
	remoteByPath := make(map[string]protocol.DriveEntry, len(entries))
	for _, e := range entries {
		remoteByPath[e.Path] = e
	}

	pushed := 0
	manifestChanged := scan.ManifestCorrupt
	var pushErrs []error
	if scan.Manifest.CaptainID != captainID {
		scan.Manifest.CaptainID = captainID
		manifestChanged = true
	}
	for rel, local := range scan.Files {
		if ctx.Err() != nil {
			if manifestChanged {
				_ = writeSandboxManifest(context.Background(), execTarget, driveDir, scan.Manifest)
			}
			pushErrs = append(pushErrs, ctx.Err())
			return pushed, errors.Join(pushErrs...)
		}
		remote, hasRemote := remoteByPath[rel]
		if hasRemote && remote.Kind == protocol.DriveEntryKindFolder {
			if scan.Manifest.Files[rel] != local.SHA256 {
				pushErrs = append(pushErrs, fmt.Errorf("%s: %w", rel, ErrFolderInTheWay))
			}
			continue
		}
		if hasRemote && remote.SHA256 == local.SHA256 {
			if scan.Manifest.Files[rel] != local.SHA256 {
				scan.Manifest.Files[rel] = local.SHA256
				manifestChanged = true
			}
			continue
		}
		// If the local file still matches what we last synced (never modified locally), do not
		// push it back: either remote moved ahead (Pull will update it) or it was deleted from Drive.
		if scan.Manifest.Files[rel] == local.SHA256 {
			continue
		}
		if local.Size > MaxFileBytes {
			pushErrs = append(pushErrs, fmt.Errorf("%s: %w (%d bytes)", rel, ErrTooLarge, local.Size))
			continue
		}

		proc, err := execTarget.ExecStream(ctx, target.ExecRequest{
			Command: "python3",
			Args:    []string{"-I", "-c", sandboxReadScript, driveDir, rel},
			Timeout: 60 * time.Second,
		})
		if err != nil {
			log.Printf("drive sync push %s: open a sandbox file of %d bytes: %s", captainID, local.Size, errkind.Of(err))
			pushErrs = append(pushErrs, fmt.Errorf("%s: open sandbox file: %w", rel, err))
			continue
		}
		if proc.Stdin != nil {
			_ = proc.Stdin.Close()
		}
		doneErr := make(chan struct{})
		go func() {
			defer close(doneErr)
			if proc.Stderr != nil {
				_, _ = io.Copy(io.Discard, proc.Stderr)
			}
		}()

		// Wrap proc.Stdout so any non-zero exit (including symlink refusal) surfaces as a read error
		// BEFORE PutFile commits a version to Postgres.
		checkedBody := &execCheckedReader{
			r:    proc.Stdout,
			wait: proc.Wait,
		}
		saved, _, putErr := s.PutFile(ctx, PutFileInput{
			WorkspaceID:    workspaceID,
			CaptainID:      captainID,
			Path:           rel,
			ExpectedSHA256: local.SHA256,
			Author: db.DriveAuthor{
				Kind:     "agent",
				ID:       threadID,
				Name:     authorName,
				ThreadID: threadID,
			},
			Body: checkedBody,
		})
		if proc.Stdout != nil {
			_, _ = io.Copy(io.Discard, proc.Stdout)
		}
		waitErr := proc.Wait()
		<-doneErr
		if putErr != nil || waitErr != nil {
			log.Printf("drive sync push %s: a sandbox file of %d bytes: put=%s wait=%s", captainID, local.Size, errkind.Of(putErr), errkind.Of(waitErr))
			pushErrs = append(pushErrs, fmt.Errorf("%s: %w", rel, errors.Join(putErr, waitErr)))
			continue
		}
		scan.Manifest.Files[rel] = saved.SHA256
		manifestChanged = true
		pushed++
	}
	if manifestChanged {
		if err := writeSandboxManifest(ctx, execTarget, driveDir, scan.Manifest); err != nil {
			log.Printf("drive sync push %s: write manifest: %s", captainID, errkind.Of(err))
			pushErrs = append(pushErrs, fmt.Errorf("write sync manifest: %w", err))
		}
	}
	return pushed, errors.Join(pushErrs...)
}

// SyncSandboxBidirectional pushes new/modified local files from driveDir to Captain Drive,
// then pulls any newer remote files from Captain Drive back into driveDir.
func (s *Service) SyncSandboxBidirectional(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID, threadID, authorName string) (pushed int, pulled int, err error) {
	pushed, err = s.SyncSandboxPush(ctx, execTarget, driveDir, workspaceID, captainID, threadID, authorName)
	if err != nil {
		return pushed, 0, err
	}
	pulled, err = s.SyncSandboxPull(ctx, execTarget, driveDir, workspaceID, captainID)
	return pushed, pulled, err
}
