package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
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
	// syncManifestName records last-synced sha256 per relative path inside the sandbox Drive folder.
	syncManifestName = ".ton618-sync.json"

	// MaxAutoPullFileBytes caps single-file auto-pull into a sandbox (larger files stay fetchable via `ton drive get`).
	MaxAutoPullFileBytes int64 = 50 << 20
	// MaxAutoPullTotalBytes caps total bytes auto-pulled on a single sync pass so sandbox starts stay fast.
	MaxAutoPullTotalBytes int64 = 200 << 20
)

type sandboxLocalFile struct {
	Path   string
	SHA256 string
	Size   int64
}

type sandboxScan struct {
	Files    map[string]sandboxLocalFile
	Manifest map[string]string
}

func shouldIgnoreSandboxPath(rel string) bool {
	if rel == "" || rel == syncManifestName {
		return true
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == syncManifestName || seg == ".DS_Store" || strings.HasPrefix(seg, ".ton618-tmp-") {
			return true
		}
	}
	return false
}

// scanSandboxDrive ensures driveDir exists and returns every regular file's sha256 & size plus the sync manifest.
func scanSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir string) (sandboxScan, error) {
	qDir := target.ShellQuote(driveDir)
	qManifest := target.ShellQuote(syncManifestName)
	script := fmt.Sprintf(`set -eu
dir=%s
mkdir -p "$dir"
if [ -f "$dir/"%s ]; then
  echo "__TON_MANIFEST_BEGIN__"
  cat "$dir/"%s
  echo ""
  echo "__TON_MANIFEST_END__"
fi
echo "__TON_FILES_BEGIN__"
cd "$dir"
find . -type f ! -name %s ! -name '.DS_Store' ! -name '.ton618-tmp-*' -print | while IFS= read -r f; do
  rel="${f#./}"
  [ -n "$rel" ] || continue
  sz=$(wc -c < "$f" | tr -d ' ')
  sum=$({ sha256sum "$f" || shasum -a 256 "$f" || openssl dgst -sha256 -r "$f"; } 2>/dev/null | awk 'NR==1{print $1}')
  [ -n "$sum" ] || continue
  printf '%%s\t%%s\t%%s\n' "$sum" "$sz" "$rel"
done
echo "__TON_FILES_END__"`, qDir, qManifest, qManifest, qManifest)

	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return sandboxScan{}, err
	}
	if res == nil || res.ExitCode != 0 {
		stderr := ""
		if res != nil {
			stderr = strings.TrimSpace(res.Stderr)
		}
		return sandboxScan{}, fmt.Errorf("scan sandbox drive: %s", stderr)
	}

	out := sandboxScan{
		Files:    make(map[string]sandboxLocalFile),
		Manifest: make(map[string]string),
	}

	if _, rest, ok := strings.Cut(res.Stdout, "__TON_MANIFEST_BEGIN__\n"); ok {
		if raw, _, ok := strings.Cut(rest, "\n__TON_MANIFEST_END__"); ok {
			_ = json.Unmarshal([]byte(strings.TrimSpace(raw)), &out.Manifest)
		}
	}

	if _, rest, ok := strings.Cut(res.Stdout, "__TON_FILES_BEGIN__\n"); ok {
		body, _, _ := strings.Cut(rest, "__TON_FILES_END__")
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) != 3 {
				continue
			}
			sha := strings.ToLower(strings.TrimSpace(parts[0]))
			sz, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
			if err != nil || sz < 0 || len(sha) != 64 {
				continue
			}
			rel, err := NormalizePath(parts[2], false)
			if err != nil || shouldIgnoreSandboxPath(rel) {
				continue
			}
			out.Files[rel] = sandboxLocalFile{Path: rel, SHA256: sha, Size: sz}
		}
	}
	return out, nil
}

func writeSandboxFile(ctx context.Context, execTarget target.ExecutionTarget, fullPath string, r io.Reader, expectedSize int64) error {
	parent := path.Dir(fullPath)
	tmpFile := path.Join(parent, ".ton618-tmp-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	// Verify byte count before atomically replacing target; clean up temp file on any mismatch or error.
	script := `set -eu
mkdir -p "$1"
trap 'rm -f "$2"' EXIT
cat > "$2"
if [ "$4" -ge 0 ]; then
  got=$(wc -c < "$2" | tr -d ' ')
  if [ "$got" -ne "$4" ]; then
    echo "short write: got $got want $4" >&2
    exit 1
  fi
fi
mv -f "$2" "$3"
trap - EXIT`
	proc, err := execTarget.ExecStream(ctx, target.ExecRequest{
		Command: "/bin/sh",
		Args:    []string{"-c", script, "sh", parent, tmpFile, fullPath, strconv.FormatInt(expectedSize, 10)},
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
		// Cancel before closing stdin so `cat` cannot see a clean EOF and commit a truncated file.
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
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			return fmt.Errorf("%w: %s", waitErr, msg)
		}
		return waitErr
	}
	return nil
}

func writeSandboxManifest(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, manifest map[string]string) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return writeSandboxFile(ctx, execTarget, path.Join(driveDir, syncManifestName), bytes.NewReader(data), int64(len(data)))
}

// SyncSandboxPull copies files from Captain Drive into the sandbox's driveDir (e.g. /workspace/.drive).
// Existing local files modified since the last sync are never clobbered.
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

	pulled := 0
	var totalBytes int64
	manifestChanged := false
	for _, entry := range entries {
		if ctx.Err() != nil {
			return pulled, ctx.Err()
		}
		if entry.Kind != protocol.DriveEntryKindFile || entry.BlobKey == "" {
			continue
		}
		if entry.SizeBytes > MaxAutoPullFileBytes || totalBytes+entry.SizeBytes > MaxAutoPullTotalBytes {
			continue
		}
		local, hasLocal := scan.Files[entry.Path]
		if hasLocal && local.SHA256 == entry.SHA256 {
			if scan.Manifest[entry.Path] != entry.SHA256 {
				scan.Manifest[entry.Path] = entry.SHA256
				manifestChanged = true
			}
			continue
		}
		// Never clobber an unpushed local modification made during the turn.
		if hasLocal {
			lastSynced := scan.Manifest[entry.Path]
			if lastSynced == "" || local.SHA256 != lastSynced {
				continue
			}
		}
		rc, err := s.blobs.Get(ctx, entry.BlobKey)
		if err != nil {
			log.Printf("drive sync pull %s/%s: open blob: %v", captainID, entry.Path, err)
			continue
		}
		fullPath := path.Join(driveDir, entry.Path)
		wErr := writeSandboxFile(ctx, execTarget, fullPath, rc, entry.SizeBytes)
		_ = rc.Close()
		if wErr != nil {
			log.Printf("drive sync pull %s/%s: write sandbox: %v", captainID, entry.Path, wErr)
			continue
		}
		scan.Manifest[entry.Path] = entry.SHA256
		manifestChanged = true
		totalBytes += entry.SizeBytes
		pulled++
	}
	if manifestChanged {
		if err := writeSandboxManifest(ctx, execTarget, driveDir, scan.Manifest); err != nil {
			log.Printf("drive sync pull %s: write manifest: %v", captainID, err)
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
	if len(scan.Files) == 0 {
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
	manifestChanged := false
	for rel, local := range scan.Files {
		if ctx.Err() != nil {
			return pushed, ctx.Err()
		}
		if local.Size > MaxFileBytes {
			continue
		}
		remote, hasRemote := remoteByPath[rel]
		if hasRemote && remote.Kind == protocol.DriveEntryKindFolder {
			continue
		}
		if hasRemote && remote.SHA256 == local.SHA256 {
			if scan.Manifest[rel] != local.SHA256 {
				scan.Manifest[rel] = local.SHA256
				manifestChanged = true
			}
			continue
		}
		// If the local file still matches what we last synced (never modified locally), do not
		// push it back: either remote moved ahead (Pull will update it) or it was deleted from Drive.
		if scan.Manifest[rel] == local.SHA256 {
			continue
		}

		fullPath := path.Join(driveDir, rel)
		proc, err := execTarget.ExecStream(ctx, target.ExecRequest{
			Command: "cat",
			Args:    []string{"--", fullPath},
			Timeout: 60 * time.Second,
		})
		if err != nil {
			log.Printf("drive sync push %s/%s: open sandbox file: %v", captainID, rel, err)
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

		// Wrap proc.Stdout so any non-zero exit from `cat` surfaces as a read error BEFORE
		// PutFile commits a version to Postgres (preventing empty/truncated overwrites).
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
			log.Printf("drive sync push %s/%s: put=%v wait=%v", captainID, rel, putErr, waitErr)
			continue
		}
		scan.Manifest[rel] = saved.SHA256
		manifestChanged = true
		pushed++
	}
	if manifestChanged {
		if err := writeSandboxManifest(ctx, execTarget, driveDir, scan.Manifest); err != nil {
			log.Printf("drive sync push %s: write manifest: %v", captainID, err)
		}
	}
	return pushed, nil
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
