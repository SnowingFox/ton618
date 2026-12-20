package turn

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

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

// ThreadAttachmentStore is optionally satisfied by *db.DB: it resolves an attachment the thread
// already stored (by the id a compact /api/threads/{id}/attachments/{attId} URL carries) to its
// uploaded blob, or to the inline data URL an older turn kept.
type ThreadAttachmentStore interface {
	GetThreadUploadedAttachment(ctx context.Context, threadID, attachmentID string) (protocol.UploadedAttachment, error)
	GetThreadAttachmentDataURL(ctx context.Context, threadID, attachmentID string) (string, string, error)
}

// attachmentURLIDs extracts the ids a server attachment URL carries: the uploaded blob id of
// /api/attachments/{id}, or the thread and attachment ids of
// /api/threads/{threadId}/attachments/{attId}. An absolute URL (the client prefixes its API base)
// is accepted too. ok is false for anything else (blob:, data:, external URLs).
func attachmentURLIDs(raw string) (blobID, threadID, attID string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "data:") || strings.HasPrefix(strings.ToLower(raw), "blob:") {
		return "", "", "", false
	}
	path := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		path = u.Path
	}
	idx := strings.Index(path, "/api/")
	if idx < 0 {
		return "", "", "", false
	}
	parts := strings.Split(strings.Trim(path[idx+len("/api/"):], "/"), "/")
	unesc := func(v string) string {
		if out, err := url.PathUnescape(v); err == nil {
			return out
		}
		return v
	}
	switch {
	case len(parts) == 2 && parts[0] == "attachments" && parts[1] != "" && parts[1] != "upload":
		return unesc(parts[1]), "", "", true
	case len(parts) == 4 && parts[0] == "threads" && parts[2] == "attachments" && parts[1] != "" && parts[3] != "":
		return "", unesc(parts[1]), unesc(parts[3]), true
	}
	return "", "", "", false
}

// needsHydration reports whether an attachment refers to bytes the server must load: an
// uploaded blob, or (for images) any non-inline reference such as a compact attachment URL.
func needsHydration(att protocol.TurnAttachment) bool {
	if strings.TrimSpace(att.BlobID) != "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(att.Kind), "image") && harness.IsImageReference(att)
}

// resolveAttachmentBlob finds the uploaded blob behind att: its BlobID, else the id the compact
// URL in DataURL carries (resolved within threadID, so another thread's attachments are never
// reachable). It also returns a stored inline data URL for images an older turn kept inline.
func (c *Coordinator) resolveAttachmentBlob(
	ctx context.Context,
	threadID string,
	att protocol.TurnAttachment,
) (row protocol.UploadedAttachment, inlineDataURL string, err error) {
	attStore, hasUploads := c.store.(UploadedAttachmentStore)
	if blobID := strings.TrimSpace(att.BlobID); blobID != "" && hasUploads {
		row, err = attStore.GetUploadedAttachment(ctx, blobID)
		if err == nil {
			return row, "", nil
		}
	}
	urlBlobID, urlThreadID, urlAttID, isURL := attachmentURLIDs(att.DataURL)
	if isURL && urlBlobID != "" && hasUploads {
		if r, e := attStore.GetUploadedAttachment(ctx, urlBlobID); e == nil {
			return r, "", nil
		}
	}
	threadStore, hasThread := c.store.(ThreadAttachmentStore)
	if hasThread && threadID != "" {
		// A compact URL from this thread: look the attachment up by its id (never trust a
		// different thread id in the URL). Fall back to the attachment's own id.
		lookupIDs := []string{}
		if isURL && urlAttID != "" && (urlThreadID == "" || urlThreadID == threadID) {
			lookupIDs = append(lookupIDs, urlAttID)
		}
		if id := strings.TrimSpace(att.ID); id != "" && (len(lookupIDs) == 0 || lookupIDs[0] != id) {
			lookupIDs = append(lookupIDs, id)
		}
		for _, id := range lookupIDs {
			if r, e := threadStore.GetThreadUploadedAttachment(ctx, threadID, id); e == nil {
				return r, "", nil
			}
			if dataURL, _, e := threadStore.GetThreadAttachmentDataURL(ctx, threadID, id); e == nil &&
				strings.HasPrefix(strings.TrimSpace(dataURL), "data:") {
				return protocol.UploadedAttachment{}, dataURL, nil
			}
		}
	}
	if err == nil {
		err = errors.New("attachment not found")
	}
	return protocol.UploadedAttachment{}, "", err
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

// attachmentBlobAllowedForTurn enforces workspace, thread, and draft-owner isolation on a
// blob-backed attachment before hydrating its bytes for a harness (defense in depth, TON-239).
func attachmentBlobAllowedForTurn(thread protocol.Thread, senderUserID string, row protocol.UploadedAttachment) bool {
	if thread.WorkspaceID != "" && row.WorkspaceID != "" && row.WorkspaceID != thread.WorkspaceID {
		return false
	}
	if row.ThreadID != "" {
		return thread.ID == "" || row.ThreadID == thread.ID
	}
	// Unattached draft blob: only the uploader may hydrate it.
	if row.UserID != "" {
		actor := strings.TrimSpace(senderUserID)
		if actor == "" {
			actor = strings.TrimSpace(thread.CreatedByUserID)
		}
		return actor != "" && row.UserID == actor
	}
	return true
}

// hydrateAttachmentsForHarness returns an ephemeral copy of atts ready for harness execution along
// with an idempotent cleanup function that removes any staged file attachments on execTarget:
//   - Blob-backed images have their bytes read from blobstore into an inline data URL (never persisted).
//   - Blob-backed files are streamed directly onto execTarget (zero full-file RAM buffering, never
//     leaked into server /tmp for remote targets) so the agent receives a real @<path> it can inspect.
func (c *Coordinator) hydrateAttachmentsForHarness(
	ctx context.Context,
	thread protocol.Thread,
	senderUserID string,
	execTarget target.ExecutionTarget,
	atts []protocol.TurnAttachment,
) ([]protocol.TurnAttachment, func(context.Context), error) {
	noop := func(context.Context) {}
	if len(atts) == 0 {
		return atts, noop, nil
	}
	needs := false
	for _, att := range atts {
		if needsHydration(att) {
			needs = true
			break
		}
	}
	if !needs {
		return atts, noop, nil
	}
	blobs := c.blobStore()

	var cleanups []func(context.Context)
	runCleanups := func(cctx context.Context) {
		for i := len(cleanups) - 1; i >= 0; i-- {
			if cleanups[i] != nil {
				cleanups[i](cctx)
			}
		}
	}

	out := append([]protocol.TurnAttachment(nil), atts...)
	for i := range out {
		if !needsHydration(out[i]) {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(out[i].Kind))
		isImage := kind == "image"
		label := strings.TrimSpace(out[i].Name)
		if label == "" {
			label = strings.TrimSpace(out[i].ID)
		}

		row, inline, err := c.resolveAttachmentBlob(ctx, thread.ID, out[i])
		if err != nil {
			if isImage {
				runCleanups(context.Background())
				return nil, noop, fmt.Errorf("invalid image attachment %s: %w", label, harness.ErrImageNotLoaded)
			}
			continue
		}
		if inline != "" {
			// An older turn kept this image inline: reuse its stored bytes.
			out[i].DataURL = inline
			continue
		}
		// Defense in depth: never read a blob outside the thread's workspace, belonging to another
		// thread, or uploaded as another user's unattached draft.
		if !attachmentBlobAllowedForTurn(thread, senderUserID, row) {
			runCleanups(context.Background())
			if isImage {
				return nil, noop, fmt.Errorf("invalid image attachment %s: %w", label, harness.ErrImageNotLoaded)
			}
			return nil, noop, fmt.Errorf("invalid attachment %s: attachment not accessible", label)
		}
		out[i].BlobID = row.ID
		if blobs == nil {
			if isImage {
				runCleanups(context.Background())
				return nil, noop, fmt.Errorf("invalid image attachment %s: %w", label, harness.ErrImageNotLoaded)
			}
			continue
		}

		if isImage {
			rc, err := blobs.Get(ctx, row.BlobKey)
			if err != nil {
				runCleanups(context.Background())
				return nil, noop, fmt.Errorf("invalid image attachment %s: %w", label, harness.ErrImageNotLoaded)
			}
			raw, readErr := io.ReadAll(io.LimitReader(rc, harness.MaxImageAttachmentBytes+1))
			_ = rc.Close()
			if readErr != nil || len(raw) == 0 {
				runCleanups(context.Background())
				return nil, noop, fmt.Errorf("invalid image attachment %s: %w", label, harness.ErrImageNotLoaded)
			}
			if int64(len(raw)) > harness.MaxImageAttachmentBytes {
				runCleanups(context.Background())
				return nil, noop, fmt.Errorf("image %s exceeds maximum size of 10 MB", label)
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
			materializedPath, cleanup, matErr := materializeBlobOnTarget(ctx, blobs, row, thread.ID, execTarget)
			if matErr != nil {
				log.Printf("attachments: failed to materialize %s on target %s: %v", row.ID, execTarget.Kind(), matErr)
				continue
			}
			if cleanup != nil {
				cleanups = append(cleanups, cleanup)
			}
			if materializedPath != "" {
				out[i].Path = materializedPath
			}
		}
	}

	if len(cleanups) == 0 {
		return out, noop, nil
	}
	var once sync.Once
	return out, func(cctx context.Context) {
		once.Do(func() {
			runCleanups(cctx)
		})
	}, nil
}

// hydrateForThread loads threadID and hydrates atts for it (see hydrateAttachmentsForHarness).
// execTarget may be nil: images are still inlined, files are left as references.
func (c *Coordinator) hydrateForThread(
	ctx context.Context,
	threadID string,
	senderUserID string,
	execTarget target.ExecutionTarget,
	atts []protocol.TurnAttachment,
) ([]protocol.TurnAttachment, func(context.Context), error) {
	if len(atts) == 0 {
		return atts, func(context.Context) {}, nil
	}
	thr, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		thr = protocol.Thread{ID: threadID}
	}
	return c.hydrateAttachmentsForHarness(ctx, thr, senderUserID, execTarget, atts)
}

func materializeBlobOnTarget(
	ctx context.Context,
	blobs blobstore.Store,
	row protocol.UploadedAttachment,
	threadID string,
	execTarget target.ExecutionTarget,
) (string, func(context.Context), error) {
	rc, err := blobs.Get(ctx, row.BlobKey)
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()

	baseName := safePathSegment(filepath.Base(strings.ReplaceAll(row.Filename, "\\", "/")))
	shortID := safePathSegment(row.ID)
	if len(shortID) > 16 {
		shortID = shortID[:16]
	}
	fileName := shortID + "-" + baseName
	threadSeg := safePathSegment(threadID)
	stageSeg := "stage-" + uuid.NewString()[:8]

	var threadDir, stageDir string
	if target.IsHostLocal(execTarget) {
		rootDir := filepath.Join(os.TempDir(), "ton618-attachments")
		if err := os.MkdirAll(rootDir, 0o700); err != nil {
			return "", nil, err
		}
		_ = os.Chmod(rootDir, 0o700)
		threadDir = filepath.Join(rootDir, threadSeg)
		if err := os.MkdirAll(threadDir, 0o700); err != nil {
			return "", nil, err
		}
		_ = os.Chmod(threadDir, 0o700)
		stageDir = filepath.Join(threadDir, stageSeg)
	} else {
		threadDir = "/tmp/ton618-attachments/" + threadSeg
		stageDir = threadDir + "/" + stageSeg
	}

	dstPath, err := target.WriteFileStream(ctx, execTarget, stageDir, fileName, rc)
	if err != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = target.RemoveDir(cleanCtx, execTarget, stageDir, threadDir)
		cancel()
		return "", nil, err
	}
	var once sync.Once
	cleanup := func(cleanCtx context.Context) {
		once.Do(func() {
			if err := target.RemoveDir(cleanCtx, execTarget, stageDir, threadDir); err != nil {
				log.Printf("attachments: cleanup staged dir %s on target %s: %v", stageDir, execTarget.Kind(), err)
			}
		})
	}
	return dstPath, cleanup, nil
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
