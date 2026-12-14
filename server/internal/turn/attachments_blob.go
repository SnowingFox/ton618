package turn

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// UploadedAttachmentStore is optionally satisfied by *db.DB to resolve blob-backed attachments
// when launching turns, steers, or side questions.
type UploadedAttachmentStore interface {
	GetUploadedAttachment(ctx context.Context, id string) (protocol.UploadedAttachment, error)
}

// SetBlobStore wires the blob store used to hydrate uploaded composer attachments for harnesses.
func (c *Coordinator) SetBlobStore(blobs blobstore.Store) {
	c.cfgMu.Lock()
	c.blobs = blobs
	c.cfgMu.Unlock()
}

func (c *Coordinator) blobStore() blobstore.Store {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.blobs
}

func safePathSegment(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return "file"
	}
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

// hydrateAttachmentsForHarness returns an ephemeral copy of atts ready for harness execution:
//   - Blob-backed images have their bytes read from blobstore into an inline data URL (never persisted).
//   - Blob-backed files are streamed directly onto execTarget (zero full-file RAM buffering) so the
//     agent receives a real @<path> it can inspect.
func (c *Coordinator) hydrateAttachmentsForHarness(
	ctx context.Context,
	thread protocol.Thread,
	execTarget target.ExecutionTarget,
	atts []protocol.TurnAttachment,
) ([]protocol.TurnAttachment, error) {
	if len(atts) == 0 {
		return atts, nil
	}
	hasBlob := false
	for _, att := range atts {
		if strings.TrimSpace(att.BlobID) != "" {
			hasBlob = true
			break
		}
	}
	if !hasBlob {
		return atts, nil
	}
	blobs := c.blobStore()
	attStore, ok := c.store.(UploadedAttachmentStore)
	if blobs == nil || !ok {
		return atts, nil
	}

	out := append([]protocol.TurnAttachment(nil), atts...)
	for i := range out {
		blobID := strings.TrimSpace(out[i].BlobID)
		if blobID == "" {
			continue
		}
		row, err := attStore.GetUploadedAttachment(ctx, blobID)
		if err != nil {
			if out[i].Kind == "image" {
				return nil, fmt.Errorf("load uploaded image attachment %s: %w", out[i].Name, err)
			}
			continue
		}
		// Defense in depth: never read a blob outside the thread's workspace.
		if thread.WorkspaceID != "" && row.WorkspaceID != "" && row.WorkspaceID != thread.WorkspaceID {
			if out[i].Kind == "image" {
				return nil, fmt.Errorf("attachment %s does not belong to thread workspace", out[i].Name)
			}
			continue
		}

		kind := strings.ToLower(strings.TrimSpace(out[i].Kind))
		if kind == "image" && !strings.HasPrefix(strings.TrimSpace(out[i].DataURL), "data:") {
			rc, err := blobs.Get(ctx, row.BlobKey)
			if err != nil {
				return nil, fmt.Errorf("read uploaded image %s: %w", out[i].Name, err)
			}
			raw, readErr := io.ReadAll(io.LimitReader(rc, harness.MaxImageAttachmentBytes+1))
			_ = rc.Close()
			if readErr != nil {
				return nil, fmt.Errorf("read uploaded image %s: %w", out[i].Name, readErr)
			}
			if int64(len(raw)) > harness.MaxImageAttachmentBytes {
				return nil, fmt.Errorf("image %s exceeds maximum size of 10 MB", out[i].Name)
			}
			mimeType := strings.TrimSpace(row.MimeType)
			if mimeType == "" {
				mimeType = strings.TrimSpace(out[i].MimeType)
			}
			if mimeType == "" {
				mimeType = "image/png"
			}
			out[i].MimeType = mimeType
			out[i].DataURL = "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw)
			continue
		}

		if kind == "file" && strings.TrimSpace(out[i].Path) == "" && execTarget != nil {
			materializedPath, matErr := materializeBlobOnTarget(ctx, blobs, row, thread.ID, execTarget)
			if matErr != nil {
				log.Printf("attachments: failed to materialize %s on target %s: %v", row.ID, execTarget.Kind(), matErr)
				continue
			}
			if materializedPath != "" {
				out[i].Path = materializedPath
			}
		}
	}
	return out, nil
}

func materializeBlobOnTarget(
	ctx context.Context,
	blobs blobstore.Store,
	row protocol.UploadedAttachment,
	threadID string,
	execTarget target.ExecutionTarget,
) (string, error) {
	rc, err := blobs.Get(ctx, row.BlobKey)
	if err != nil {
		return "", err
	}
	defer rc.Close()

	baseName := safePathSegment(filepath.Base(strings.ReplaceAll(row.Filename, "\\", "/")))
	shortID := safePathSegment(row.ID)
	if len(shortID) > 16 {
		shortID = shortID[:16]
	}
	fileName := shortID + "-" + baseName
	threadSeg := safePathSegment(threadID)

	if execTarget.Kind() == string(protocol.TargetKindLocal) {
		dir := filepath.Join(os.TempDir(), "ton618-attachments", threadSeg)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		dstPath := filepath.Join(dir, fileName)
		tmp, err := os.CreateTemp(dir, ".tmp-*")
		if err != nil {
			return "", err
		}
		_, copyErr := io.Copy(tmp, rc)
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmp.Name())
			if copyErr != nil {
				return "", copyErr
			}
			return "", closeErr
		}
		if err := os.Rename(tmp.Name(), dstPath); err != nil {
			_ = os.Remove(tmp.Name())
			return "", err
		}
		return dstPath, nil
	}

	remoteDir := "/tmp/ton618-attachments/" + threadSeg
	remotePath := remoteDir + "/" + fileName
	cmd := fmt.Sprintf("mkdir -p %s && cat > %s", target.ShellQuote(remoteDir), target.ShellQuote(remotePath))
	proc, err := execTarget.ExecStream(ctx, target.ExecRequest{
		Command: "sh",
		Args:    []string{"-c", cmd},
	})
	if err != nil {
		return "", err
	}
	if proc == nil || proc.Stdin == nil {
		return "", fmt.Errorf("target %s does not support streaming stdin", execTarget.Kind())
	}
	_, copyErr := io.Copy(proc.Stdin, rc)
	closeErr := proc.Stdin.Close()
	if proc.Stdout != nil {
		_, _ = io.Copy(io.Discard, proc.Stdout)
		_ = proc.Stdout.Close()
	}
	if proc.Stderr != nil {
		_, _ = io.Copy(io.Discard, proc.Stderr)
		_ = proc.Stderr.Close()
	}
	waitErr := proc.Wait()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if waitErr != nil {
		return "", waitErr
	}
	return remotePath, nil
}

// compactBlobAttachmentsForEvent ensures ephemeral hydrated base64 image data on blob-backed
// attachments never leaks into persisted thread_events/thread_blocks or WebSocket broadcasts.
func compactBlobAttachmentsForEvent(threadID string, atts []protocol.TurnAttachment) []protocol.TurnAttachment {
	if len(atts) == 0 {
		return atts
	}
	needsCopy := false
	for _, a := range atts {
		if strings.TrimSpace(a.BlobID) != "" && strings.HasPrefix(strings.TrimSpace(a.DataURL), "data:") {
			needsCopy = true
			break
		}
	}
	if !needsCopy {
		return atts
	}
	out := append([]protocol.TurnAttachment(nil), atts...)
	escapedThread := url.PathEscape(threadID)
	for i := range out {
		if strings.TrimSpace(out[i].BlobID) == "" || !strings.HasPrefix(strings.TrimSpace(out[i].DataURL), "data:") {
			continue
		}
		if out[i].Kind == "image" && out[i].ID != "" {
			out[i].DataURL = fmt.Sprintf("/api/threads/%s/attachments/%s", escapedThread, url.PathEscape(out[i].ID))
		} else {
			out[i].DataURL = ""
		}
	}
	return out
}
