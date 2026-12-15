package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// MaxUploadedAttachmentBytes is the maximum raw byte size per uploaded file (95 MiB).
	// Leaves headroom for multipart boundaries/headers under Cloudflare's 100 MB free-plan limit.
	MaxUploadedAttachmentBytes int64 = harness.MaxFileAttachmentBytes

	// maxUploadMultipartOverhead allows framing headers/boundaries above MaxUploadedAttachmentBytes.
	maxUploadMultipartOverhead int64 = 1 << 20

	// OrphanAttachmentTTL is how long an uploaded blob never attached to a turn is retained
	// before background garbage collection removes it.
	OrphanAttachmentTTL = 24 * time.Hour

	// OrphanAttachmentSweepInterval is how often the background cleaner sweeps orphaned uploads.
	OrphanAttachmentSweepInterval = 1 * time.Hour
)

type uploadAttachmentResponse struct {
	ID       string `json:"id"`
	BlobID   string `json:"blobId"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
}

func sanitizeAttachmentFilename(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	base := strings.TrimSpace(filepath.Base(raw))
	var b strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" || clean == "." || clean == ".." {
		return "attachment"
	}
	runes := []rune(clean)
	if len(runes) > 255 {
		clean = string(runes[:255])
	}
	return clean
}

func normalizeUploadMIME(raw, sniffed string) string {
	pick := func(v string) string {
		v = strings.TrimSpace(v)
		if v == "" {
			return ""
		}
		if mt, _, err := mime.ParseMediaType(v); err == nil && mt != "" {
			v = mt
		}
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "image/jpg" {
			v = "image/jpeg"
		}
		return v
	}
	mt := pick(raw)
	if mt != "" && mt != "application/octet-stream" {
		return mt
	}
	if s := pick(sniffed); s != "" {
		return s
	}
	return "application/octet-stream"
}

func inferAttachmentKind(requestedKind, mimeType string, sizeBytes int64) (string, error) {
	req := strings.ToLower(strings.TrimSpace(requestedKind))
	_, isAllowedImage := harness.AllowedImageMimeTypes[mimeType]
	if req == "image" {
		if !isAllowedImage {
			return "", fmt.Errorf("unsupported image mimeType %q (allowed: image/png, image/jpeg, image/gif, image/webp)", mimeType)
		}
		if sizeBytes > harness.MaxImageAttachmentBytes {
			return "", fmt.Errorf("image exceeds maximum size of 10 MB")
		}
		return "image", nil
	}
	if req == "file" {
		return "file", nil
	}
	if isAllowedImage && sizeBytes <= harness.MaxImageAttachmentBytes {
		return "image", nil
	}
	return "file", nil
}

// handleUploadAttachment streams a multipart file upload directly to blobstore (zero full-file
// RAM buffering, zero Base64) and records workspace/user ownership in uploaded_attachments.
//
// Route: POST /api/attachments/upload
// Limit: MaxUploadedAttachmentBytes (95 MiB per file; 10 MiB for images).
func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	if s.blobs == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "attachment upload storage is not configured")
		return
	}
	wsID := s.callerWorkspaceID(r)
	if wsID == "" {
		writeError(w, http.StatusForbidden, "workspace_required", "active workspace is required to upload attachments")
		return
	}
	callerUserID := s.callerUserID(r)

	if r.ContentLength > MaxUploadedAttachmentBytes+maxUploadMultipartOverhead {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadedAttachmentBytes+maxUploadMultipartOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", "expected multipart/form-data upload")
		return
	}

	var (
		requestedKind string
		declaredName  string
		declaredMIME  string
		stored        bool
		attID         = "att-" + uuid.NewString()
		blobKey       = fmt.Sprintf("attachments/%s/%s", wsID, attID)
		finalName     string
		finalMIME     string
		writtenBytes  int64
		digestHex     string
	)

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				if stored {
					_ = s.blobs.Delete(context.Background(), blobKey)
				}
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
				return
			}
			if r.Context().Err() != nil {
				if stored {
					_ = s.blobs.Delete(context.Background(), blobKey)
				}
				return
			}
			if stored {
				_ = s.blobs.Delete(context.Background(), blobKey)
			}
			writeError(w, http.StatusBadRequest, "invalid_multipart", "could not read upload stream")
			return
		}

		field := part.FormName()
		if field != "file" {
			valBytes, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			val := strings.TrimSpace(string(valBytes))
			switch field {
			case "kind":
				requestedKind = val
			case "name":
				declaredName = val
			case "mimeType":
				declaredMIME = val
			}
			continue
		}

		if stored {
			_ = part.Close()
			continue
		}

		// Read at most 512 bytes for MIME sniffing without buffering the whole upload in RAM.
		limited := io.LimitReader(part, MaxUploadedAttachmentBytes+1)
		head := make([]byte, 512)
		headN, headErr := io.ReadFull(limited, head)
		if headErr != nil && !errors.Is(headErr, io.EOF) && !errors.Is(headErr, io.ErrUnexpectedEOF) {
			_ = part.Close()
			var maxErr *http.MaxBytesError
			if errors.As(headErr, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
				return
			}
			if r.Context().Err() != nil {
				return
			}
			writeError(w, http.StatusBadRequest, "upload_read_failed", "could not read uploaded file")
			return
		}
		head = head[:headN]

		sniffedMIME := ""
		if len(head) > 0 {
			sniffedMIME = http.DetectContentType(head)
		}
		partMIME := part.Header.Get("Content-Type")
		if declaredMIME != "" {
			partMIME = declaredMIME
		}
		finalMIME = normalizeUploadMIME(partMIME, sniffedMIME)

		rawName := declaredName
		if rawName == "" {
			rawName = part.FileName()
		}
		finalName = sanitizeAttachmentFilename(rawName)

		hasher := sha256.New()
		stream := io.TeeReader(io.MultiReader(bytes.NewReader(head), limited), hasher)
		n, putErr := s.blobs.Put(r.Context(), blobKey, stream)
		_ = part.Close()

		if putErr != nil {
			_ = s.blobs.Delete(context.Background(), blobKey)
			var maxErr *http.MaxBytesError
			if errors.As(putErr, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
				return
			}
			if r.Context().Err() != nil {
				return
			}
			writeError(w, http.StatusInternalServerError, "blob_store_failed", "failed to store uploaded file")
			return
		}
		if n > MaxUploadedAttachmentBytes {
			_ = s.blobs.Delete(context.Background(), blobKey)
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
			return
		}

		stored = true
		writtenBytes = n
		digestHex = hex.EncodeToString(hasher.Sum(nil))
	}

	if !stored {
		writeError(w, http.StatusBadRequest, "missing_file", "multipart field \"file\" is required")
		return
	}

	kind, kindErr := inferAttachmentKind(requestedKind, finalMIME, writtenBytes)
	if kindErr != nil {
		_ = s.blobs.Delete(context.Background(), blobKey)
		writeError(w, http.StatusBadRequest, "invalid_attachment", kindErr.Error())
		return
	}

	rec, err := s.db.CreateUploadedAttachment(r.Context(), protocol.UploadedAttachment{
		ID:          attID,
		WorkspaceID: wsID,
		UserID:      callerUserID,
		BlobKey:     blobKey,
		Filename:    finalName,
		MimeType:    finalMIME,
		SizeBytes:   writtenBytes,
		SHA256:      digestHex,
	})
	if err != nil {
		_ = s.blobs.Delete(context.Background(), blobKey)
		handleDBError(w, err, "failed to record uploaded attachment")
		return
	}

	writeJSON(w, http.StatusCreated, uploadAttachmentResponse{
		ID:       rec.ID,
		BlobID:   rec.ID,
		Kind:     kind,
		Name:     rec.Filename,
		MimeType: rec.MimeType,
		Size:     rec.SizeBytes,
		URL:      "/api/attachments/" + url.PathEscape(rec.ID),
		SHA256:   rec.SHA256,
	})
}

// streamUploadedAttachment streams a stored blob to w with XSS-safe headers.
// Safe raster images are served inline; all other types (including SVG/HTML/DMG/PDF)
// are forced to Content-Disposition: attachment with application/octet-stream + sandbox CSP.
//
// Caching (TON-93): an upload never changes under its id, so the browser keeps it for a year
// (private: per-user, never in a shared cache). The strong ETag is the content sha256; a forced
// reload that sends it gets a 304 before the blob is even opened.
func (s *Server) streamUploadedAttachment(w http.ResponseWriter, r *http.Request, row protocol.UploadedAttachment) {
	if s.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "attachment storage is not configured")
		return
	}

	mediaType := strings.ToLower(strings.TrimSpace(row.MimeType))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && parsed != "" {
		mediaType = strings.ToLower(parsed)
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	if allowedAttachmentImageMIME[mediaType] {
		w.Header().Set("Content-Type", mediaType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Security-Policy", "sandbox")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": sanitizeAttachmentFilename(row.Filename)}); cd != "" {
			w.Header().Set("Content-Disposition", cd)
		} else {
			w.Header().Set("Content-Disposition", "attachment")
		}
	}
	etag, modtime := uploadedAttachmentValidators(row)
	setCacheHeaders(w, cacheImmutablePrivate, etag, modtime)
	if requestNotModified(r, etag, modtime) {
		writeNotModified(w)
		return
	}

	rc, err := s.blobs.Get(r.Context(), row.BlobKey)
	if err != nil {
		if errors.Is(err, blobstore.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "attachment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read attachment")
		return
	}
	defer rc.Close()

	// A seekable blob (LocalFS) goes through ServeContent for Range and If-Range (resuming a
	// large download); the preconditions above already answered conditional GETs.
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(noStoreOnError{w}, r, "", modtime, rs)
		return
	}
	if row.SizeBytes >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(row.SizeBytes, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

// uploadedAttachmentValidators returns the strong ETag (content sha256, or a digest of the
// immutable id for rows stored without one) and the upload time of an uploaded attachment.
func uploadedAttachmentValidators(row protocol.UploadedAttachment) (string, time.Time) {
	etag := ""
	if digest := strings.ToLower(strings.TrimSpace(row.SHA256)); isSHA256Hex(digest) {
		etag = strongETag(digest)
	} else {
		sum := sha256.Sum256([]byte("attachment\x00" + row.ID))
		etag = strongETag(hex.EncodeToString(sum[:]))
	}
	var modtime time.Time
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(row.CreatedAt)); err == nil {
		modtime = t
	}
	return etag, modtime
}

// handleGetUploadedAttachment streams an uploaded attachment after enforcing workspace,
// draft-owner, and thread-visibility access checks.
//
// Route: GET /api/attachments/{id}
func (s *Server) handleGetUploadedAttachment(w http.ResponseWriter, r *http.Request) {
	if s.db == nil || s.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "attachment storage is not configured")
		return
	}
	attID := strings.TrimSpace(chi.URLParam(r, "id"))
	if attID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "attachment id is required")
		return
	}
	wsID := s.callerWorkspaceID(r)
	callerUserID := s.callerUserID(r)
	row, err := s.db.GetUploadedAttachment(r.Context(), attID)
	if err != nil {
		handleDBError(w, err, "attachment not found")
		return
	}
	if wsID == "" || row.WorkspaceID != wsID {
		writeError(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	if row.ThreadID != "" {
		if _, ok := s.loadAccessibleThread(w, r, row.ThreadID); !ok {
			return
		}
	} else if row.UserID != "" && callerUserID != "" && row.UserID != callerUserID {
		writeError(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	s.streamUploadedAttachment(w, r, row)
}

// handleDeleteUploadedAttachment deletes an unattached draft upload belonging to the caller's workspace.
//
// Route: DELETE /api/attachments/{id}
func (s *Server) handleDeleteUploadedAttachment(w http.ResponseWriter, r *http.Request) {
	if s.db == nil || s.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "attachment storage is not configured")
		return
	}
	attID := strings.TrimSpace(chi.URLParam(r, "id"))
	if attID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "attachment id is required")
		return
	}
	wsID := s.callerWorkspaceID(r)
	callerUserID := s.callerUserID(r)
	row, err := s.db.GetUploadedAttachment(r.Context(), attID)
	if err != nil {
		handleDBError(w, err, "attachment not found")
		return
	}
	if wsID == "" || row.WorkspaceID != wsID {
		writeError(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	if row.UserID != "" && callerUserID != "" && row.UserID != callerUserID {
		writeError(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	if row.AttachedAt != "" || row.ThreadID != "" {
		writeError(w, http.StatusConflict, "attachment_in_use", "attached files cannot be deleted directly")
		return
	}
	if err := s.blobs.Delete(r.Context(), row.BlobKey); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, "blob_delete_failed", "failed to delete attachment blob")
		return
	}
	if err := s.db.DeleteUploadedAttachment(r.Context(), row.ID); err != nil && !errors.Is(err, db.ErrNotFound) {
		handleDBError(w, err, "attachment not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveUploadedAttachments verifies workspace, user, and thread ownership for every blob-backed
// attachment in atts, canonicalizes metadata from the stored upload record, and (when bindThreadID
// is non-empty) marks each blob attached to bindThreadID so orphan GC preserves it.
//
// Legacy inline dataUrl attachments (BlobID == "") pass through unchanged.
func (s *Server) resolveUploadedAttachments(
	ctx context.Context,
	r *http.Request,
	bindThreadID string,
	atts []protocol.TurnAttachment,
) ([]protocol.TurnAttachment, int, string, string) {
	if len(atts) == 0 {
		return atts, 0, "", ""
	}
	// An image whose dataUrl is a server attachment URL instead of inline bytes (a client that
	// re-sends a stored message, or one that dropped blobId) is recovered here: the blob id the
	// URL carries, or the attachment the same thread stored, becomes its blobId. Anything that
	// can't be resolved is refused with a clear message rather than reaching the base64 decoder
	// (TON-87).
	atts, status, code, msg := s.recoverAttachmentReferences(ctx, bindThreadID, atts)
	if status != 0 {
		return nil, status, code, msg
	}
	hasBlob := false
	for _, a := range atts {
		if strings.TrimSpace(a.BlobID) != "" {
			hasBlob = true
			break
		}
	}
	if !hasBlob {
		return atts, 0, "", ""
	}
	if s.db == nil || s.blobs == nil {
		return nil, http.StatusServiceUnavailable, "blobstore_unavailable", "attachment storage is not configured"
	}

	wsID := s.callerWorkspaceID(r)
	callerUserID := s.callerUserID(r)
	if wsID == "" {
		return nil, http.StatusForbidden, "workspace_required", "active workspace is required"
	}

	out := make([]protocol.TurnAttachment, len(atts))
	toBind := make([]string, 0, len(atts))
	for i, att := range atts {
		blobID := strings.TrimSpace(att.BlobID)
		if blobID == "" {
			out[i] = att
			continue
		}
		row, err := s.db.GetUploadedAttachment(ctx, blobID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return nil, http.StatusBadRequest, "invalid_attachment", "uploaded attachment not found"
			}
			return nil, http.StatusInternalServerError, "internal_error", "failed to resolve attachment"
		}
		// Never allow cross-workspace blob access or theft of another user's unattached draft.
		if row.WorkspaceID != wsID {
			return nil, http.StatusBadRequest, "invalid_attachment", "uploaded attachment not found"
		}
		if row.ThreadID == "" && row.UserID != "" && callerUserID != "" && row.UserID != callerUserID {
			return nil, http.StatusBadRequest, "invalid_attachment", "uploaded attachment not found"
		}
		if row.ThreadID != "" && bindThreadID != "" && row.ThreadID != bindThreadID {
			return nil, http.StatusForbidden, "forbidden", "attachment belongs to another thread"
		}

		kind, err := inferAttachmentKind(att.Kind, row.MimeType, row.SizeBytes)
		if err != nil {
			return nil, http.StatusBadRequest, "invalid_attachment", err.Error()
		}

		resolved := att
		if strings.TrimSpace(resolved.ID) == "" {
			resolved.ID = row.ID
		}
		resolved.BlobID = row.ID
		resolved.Kind = kind
		if strings.TrimSpace(resolved.Name) == "" {
			resolved.Name = row.Filename
		} else {
			resolved.Name = sanitizeAttachmentFilename(resolved.Name)
		}
		resolved.MimeType = row.MimeType
		sz := row.SizeBytes
		resolved.Size = &sz

		// Never persist huge inline Base64 for blob-backed attachments.
		if kind == "image" {
			if bindThreadID != "" {
				resolved.DataURL = fmt.Sprintf("/api/threads/%s/attachments/%s", url.PathEscape(bindThreadID), url.PathEscape(resolved.ID))
			} else {
				resolved.DataURL = "/api/attachments/" + url.PathEscape(row.ID)
			}
		} else {
			resolved.DataURL = ""
		}

		out[i] = resolved
		if bindThreadID != "" && row.ThreadID == "" {
			toBind = append(toBind, row.ID)
		}
	}

	for _, id := range toBind {
		if err := s.db.MarkUploadedAttachmentAttached(ctx, id, bindThreadID); err != nil {
			return nil, http.StatusInternalServerError, "internal_error", "failed to bind uploaded attachment"
		}
	}

	return out, 0, "", ""
}

// attachmentRefIDs extracts the ids a server attachment URL carries: the uploaded blob id of
// /api/attachments/{id}, or the thread and attachment ids of
// /api/threads/{threadId}/attachments/{attId} (absolute URLs accepted). ok is false otherwise.
func attachmentRefIDs(raw string) (blobID, threadID, attID string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "data:") || strings.HasPrefix(strings.ToLower(raw), "blob:") {
		return "", "", "", false
	}
	p := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		p = u.Path
	}
	idx := strings.Index(p, "/api/")
	if idx < 0 {
		return "", "", "", false
	}
	parts := strings.Split(strings.Trim(p[idx+len("/api/"):], "/"), "/")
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

// recoverAttachmentReferences gives image attachments that arrive as a URL reference (no
// blobId, dataUrl = /api/... or blob:) a blobId when the server can resolve them, or keeps a
// stored inline data URL from the same thread. Unresolvable references are refused with a
// clear error. Resolution is scoped: a /api/threads/{id}/... URL is only honored for the thread
// the message is sent to, and /api/attachments/{id} goes through the usual ownership checks.
func (s *Server) recoverAttachmentReferences(
	ctx context.Context,
	threadID string,
	atts []protocol.TurnAttachment,
) ([]protocol.TurnAttachment, int, string, string) {
	var out []protocol.TurnAttachment
	for i, att := range atts {
		if !strings.EqualFold(strings.TrimSpace(att.Kind), "image") ||
			strings.TrimSpace(att.BlobID) != "" ||
			!harness.IsAttachmentURL(att.DataURL) {
			continue
		}
		if out == nil {
			out = append([]protocol.TurnAttachment(nil), atts...)
		}
		label := strings.TrimSpace(att.Name)
		if label == "" {
			label = fmt.Sprintf("#%d", i+1)
		}
		notLoaded := fmt.Sprintf("invalid image attachment %s: %s", label, harness.ErrImageNotLoaded.Error())
		blobID, urlThreadID, attID, ok := attachmentRefIDs(att.DataURL)
		if !ok || s.db == nil {
			return nil, http.StatusBadRequest, "invalid_attachment", notLoaded
		}
		if blobID != "" {
			out[i].BlobID = blobID
			continue
		}
		if threadID == "" || urlThreadID != threadID {
			return nil, http.StatusBadRequest, "invalid_attachment", notLoaded
		}
		if row, err := s.db.GetThreadUploadedAttachment(ctx, threadID, attID); err == nil {
			out[i].BlobID = row.ID
			continue
		}
		if dataURL, _, err := s.db.GetThreadAttachmentDataURL(ctx, threadID, attID); err == nil &&
			strings.HasPrefix(strings.TrimSpace(dataURL), "data:") {
			out[i].DataURL = dataURL
			continue
		}
		return nil, http.StatusBadRequest, "invalid_attachment", notLoaded
	}
	if out == nil {
		return atts, 0, "", ""
	}
	return out, 0, "", ""
}

// CleanupOrphanAttachments removes unattached uploads older than ttl from both blobstore and DB.
// Returns the number of cleaned records.
func (s *Server) CleanupOrphanAttachments(ctx context.Context, ttl time.Duration) (int, error) {
	if s.db == nil || s.blobs == nil {
		return 0, nil
	}
	if ttl <= 0 {
		ttl = OrphanAttachmentTTL
	}
	cutoff := time.Now().UTC().Add(-ttl)
	total := 0
	for {
		orphans, err := s.db.ListOrphanUploadedAttachments(ctx, cutoff, 100)
		if err != nil {
			return total, err
		}
		if len(orphans) == 0 {
			return total, nil
		}
		progressed := 0
		for _, row := range orphans {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			if err := s.blobs.Delete(ctx, row.BlobKey); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
				continue
			}
			if err := s.db.DeleteUploadedAttachment(ctx, row.ID); err != nil && !errors.Is(err, db.ErrNotFound) {
				continue
			}
			total++
			progressed++
		}
		if progressed == 0 {
			return total, nil
		}
	}
}

// StartAttachmentCleanup runs periodic garbage collection for orphaned uploaded attachments until ctx is cancelled.
func (s *Server) StartAttachmentCleanup(ctx context.Context) {
	if s.db == nil || s.blobs == nil {
		return
	}
	go func() {
		sweep := func() {
			sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if n, err := s.CleanupOrphanAttachments(sweepCtx, OrphanAttachmentTTL); err != nil {
				log.Printf("attachments: orphan cleanup error: %v", err)
			} else if n > 0 {
				log.Printf("attachments: cleaned %d orphaned upload(s)", n)
			}
		}
		// Run a first sweep shortly after boot, then hourly.
		initial := time.NewTimer(2 * time.Minute)
		defer initial.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			sweep()
		}
		ticker := time.NewTicker(OrphanAttachmentSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}
