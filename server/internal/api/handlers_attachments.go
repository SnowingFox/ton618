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
	"os"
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

// handleUploadAttachment streams a multipart file upload to a constant-RAM spool, validates size
// and MIME before touching remote storage, deduplicates under a workspace-scoped content-addressed
// sha256 key with immutable cache headers, and records ownership in uploaded_attachments.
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
		partFileName  string
		partHeaderCT  string
		sniffedMIME   string
		spoolFile     *os.File
		writtenBytes  int64
		digestHex     string
		attID         = "att-" + uuid.NewString()
	)
	defer func() {
		if spoolFile != nil {
			name := spoolFile.Name()
			_ = spoolFile.Close()
			_ = os.Remove(name)
		}
	}()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
				return
			}
			if r.Context().Err() != nil {
				return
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

		if spoolFile != nil {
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

		if len(head) > 0 {
			sniffedMIME = http.DetectContentType(head)
		}
		partHeaderCT = part.Header.Get("Content-Type")
		partFileName = part.FileName()

		tmp, tmpErr := os.CreateTemp("", "ton618-upload-*")
		if tmpErr != nil {
			_ = part.Close()
			writeError(w, http.StatusInternalServerError, "blob_store_failed", "failed to prepare upload buffer")
			return
		}
		spoolFile = tmp

		hasher := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.MultiReader(bytes.NewReader(head), limited))
		_ = part.Close()

		if copyErr != nil {
			var maxErr *http.MaxBytesError
			if errors.As(copyErr, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
				return
			}
			if r.Context().Err() != nil {
				return
			}
			writeError(w, http.StatusBadRequest, "upload_read_failed", "could not read uploaded file")
			return
		}
		if n > MaxUploadedAttachmentBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "file exceeds the 95 MB upload limit")
			return
		}

		writtenBytes = n
		digestHex = hex.EncodeToString(hasher.Sum(nil))
	}

	if spoolFile == nil {
		writeError(w, http.StatusBadRequest, "missing_file", "multipart field \"file\" is required")
		return
	}

	partMIME := partHeaderCT
	if declaredMIME != "" {
		partMIME = declaredMIME
	}
	finalMIME := normalizeUploadMIME(partMIME, sniffedMIME)

	rawName := declaredName
	if rawName == "" {
		rawName = partFileName
	}
	finalName := sanitizeAttachmentFilename(rawName)

	kind, kindErr := inferAttachmentKind(requestedKind, finalMIME, writtenBytes)
	if kindErr != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", kindErr.Error())
		return
	}

	// Content-addressed workspace-scoped key: deduplicates repeated uploads within the workspace
	// (0 Class A PUTs when already stored) and attaches immutable Cache-Control on S3/R2.
	blobKey := blobstore.ContentKey("attachments/"+wsID, digestHex)
	putBlob := func(ctx context.Context) error {
		if _, err := spoolFile.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_, err := s.blobs.Put(ctx, blobKey, spoolFile,
			blobstore.WithContentType(finalMIME),
			blobstore.WithCacheControl(blobstore.ImmutableCacheControl),
			blobstore.WithContentLength(writtenBytes),
			blobstore.WithSHA256(digestHex),
		)
		return err
	}

	existed, existsErr := s.blobs.Exists(r.Context(), blobKey)
	if existsErr != nil || !existed {
		if err := putBlob(r.Context()); err != nil {
			if r.Context().Err() != nil {
				return
			}
			writeError(w, http.StatusInternalServerError, "blob_store_failed", "failed to store uploaded file")
			return
		}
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
		if !existed {
			s.deleteBlobIfUnreferenced(context.Background(), blobKey)
		}
		handleDBError(w, err, "failed to record uploaded attachment")
		return
	}

	// Close the narrow race where a concurrent draft deletion removed blobKey between our Exists
	// check and CreateUploadedAttachment: only re-check when our new row is the sole reference.
	if existed {
		if refs, cntErr := s.db.CountUploadedAttachmentsByBlobKey(r.Context(), blobKey); cntErr == nil && refs <= 1 {
			if ok, err := s.blobs.Exists(r.Context(), blobKey); err != nil || !ok {
				if healErr := putBlob(r.Context()); healErr != nil {
					_ = s.db.DeleteUploadedAttachment(context.Background(), rec.ID)
					writeError(w, http.StatusInternalServerError, "blob_store_failed", "failed to store uploaded file")
					return
				}
			}
		}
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

// deleteBlobIfUnreferenced deletes blobKey from s.blobs only when zero uploaded_attachments rows
// still reference it, keeping shared content-addressed bytes alive for deduplicated uploads.
func (s *Server) deleteBlobIfUnreferenced(ctx context.Context, blobKey string) error {
	if s.blobs == nil || strings.TrimSpace(blobKey) == "" {
		return nil
	}
	if s.db != nil {
		refs, err := s.db.CountUploadedAttachmentsByBlobKey(ctx, blobKey)
		if err != nil {
			return err
		}
		if refs > 0 {
			return nil
		}
	}
	if err := s.blobs.Delete(ctx, blobKey); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
		return err
	}
	return nil
}

// streamUploadedAttachment streams a stored blob to w with XSS-safe headers.
// Safe raster images are served inline; all other types (including SVG/HTML/DMG/PDF)
// are forced to Content-Disposition: attachment with application/octet-stream + sandbox CSP.
//
// Caching (TON-93 / TON-221): an upload never changes under its id, so the browser keeps it for a
// year (private: per-user, never in a shared cache). The strong ETag is the content sha256; a
// forced reload that sends it gets a 304 before the storage backend is even touched (0 S3 ops).
// On S3/R2, Range requests are served via Store.GetRange (206/416), and downloads can opt into
// short-lived presigned GET redirects (TON618_STORAGE_PRESIGN_REDIRECT=1 or ?presign=1).
func (s *Server) streamUploadedAttachment(w http.ResponseWriter, r *http.Request, row protocol.UploadedAttachment) {
	if s.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "attachment storage is not configured")
		return
	}

	mediaType := strings.ToLower(strings.TrimSpace(row.MimeType))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && parsed != "" {
		mediaType = strings.ToLower(parsed)
	}

	isInlineImage := allowedAttachmentImageMIME[mediaType]
	downloadDisposition := ""
	servedContentType := mediaType
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if isInlineImage {
		w.Header().Set("Content-Type", mediaType)
	} else {
		servedContentType = "application/octet-stream"
		w.Header().Set("Content-Type", servedContentType)
		w.Header().Set("Content-Security-Policy", "sandbox")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": sanitizeAttachmentFilename(row.Filename)}); cd != "" {
			downloadDisposition = cd
		} else {
			downloadDisposition = "attachment"
		}
		w.Header().Set("Content-Disposition", downloadDisposition)
	}
	etag, modtime := uploadedAttachmentValidators(row)
	setCacheHeaders(w, cacheImmutablePrivate, etag, modtime)
	if requestNotModified(r, etag, modtime) {
		writeNotModified(w)
		return
	}

	// Optional short-lived presigned GET redirect for S3/R2 downloads (kept opt-in for inline images
	// because default CSP img-src restricts images to 'self'; explicit ?presign=1 or
	// TON618_STORAGE_PRESIGN_REDIRECT=1 on non-image downloads offloads bandwidth straight to R2/S3).
	wantPresign := r.Method == http.MethodGet &&
		s.blobs.Info().Presignable &&
		(r.URL.Query().Get("presign") == "1" || (s.cfg.Storage.PresignRedirect && !isInlineImage))
	if wantPresign {
		signedURL, err := s.blobs.PresignGet(r.Context(), row.BlobKey, blobstore.PresignOptions{
			TTL:                s.cfg.Storage.PresignTTL,
			ContentType:        servedContentType,
			ContentDisposition: downloadDisposition,
			CacheControl:       cacheImmutablePrivate,
		})
		if err == nil && signedURL != "" {
			// Never cache a 302 containing an expiring presigned signature.
			forbidCaching(w.Header())
			w.Header().Del("Content-Disposition")
			w.Header().Del("Content-Security-Policy")
			http.Redirect(w, r, signedURL, http.StatusFound)
			return
		}
	}

	// HEAD requests check metadata without transferring object bytes.
	if r.Method == http.MethodHead {
		meta, err := s.blobs.Head(r.Context(), row.BlobKey)
		if err != nil {
			forbidCaching(w.Header())
			if errors.Is(err, blobstore.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "attachment not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to stat attachment")
			return
		}
		w.Header().Set("Accept-Ranges", "bytes")
		if meta.Size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	// Byte-range downloads on non-seekable remote stores (S3/R2) use Store.GetRange directly.
	if rngHdr := strings.TrimSpace(r.Header.Get("Range")); rngHdr != "" && s.blobs.Kind() != blobstore.DriverLocal {
		if rng, ok := blobstore.ParseHTTPRange(rngHdr); ok {
			ro, err := s.blobs.GetRange(r.Context(), row.BlobKey, rng)
			if err != nil {
				forbidCaching(w.Header())
				if errors.Is(err, blobstore.ErrNotFound) {
					writeError(w, http.StatusNotFound, "not_found", "attachment not found")
					return
				}
				if errors.Is(err, blobstore.ErrInvalidRange) {
					w.Header().Del("Content-Disposition")
					if row.SizeBytes >= 0 {
						w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", row.SizeBytes))
					}
					w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
					return
				}
				writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read attachment range")
				return
			}
			defer ro.Body.Close()
			w.Header().Set("Accept-Ranges", "bytes")
			if ro.ContentRange != "" {
				w.Header().Set("Content-Range", ro.ContentRange)
			}
			if ro.Length >= 0 {
				w.Header().Set("Content-Length", strconv.FormatInt(ro.Length, 10))
			}
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.Copy(w, ro.Body)
			return
		}
	}

	rc, err := s.blobs.Get(r.Context(), row.BlobKey)
	if err != nil {
		forbidCaching(w.Header())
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
	w.Header().Set("Accept-Ranges", "bytes")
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
	if err := s.db.DeleteUploadedAttachment(r.Context(), row.ID); err != nil && !errors.Is(err, db.ErrNotFound) {
		handleDBError(w, err, "attachment not found")
		return
	}
	if err := s.deleteBlobIfUnreferenced(r.Context(), row.BlobKey); err != nil {
		log.Printf("attachments: failed to delete unreferenced blob %s: %v", row.BlobKey, err)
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
			if err := s.db.DeleteUploadedAttachment(ctx, row.ID); err != nil && !errors.Is(err, db.ErrNotFound) {
				continue
			}
			if err := s.deleteBlobIfUnreferenced(ctx, row.BlobKey); err != nil {
				log.Printf("attachments: orphan blob delete error for %s: %v", row.BlobKey, err)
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
