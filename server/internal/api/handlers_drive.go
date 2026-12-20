package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const driveMultipartOverhead int64 = 1 << 20

func (s *Server) broadcastDriveUpdated(workspaceID, captainID string) {
	if s.realtimeHub == nil || workspaceID == "" || captainID == "" {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        protocol.DriveUpdatedEvent,
		ThreadID:    captainID,
		TS:          time.Now().UTC().Format(time.RFC3339Nano),
	})
}

func (s *Server) effectiveDriveCallerThread(ctx context.Context, threadID string) (protocol.Thread, bool) {
	if s.db == nil || strings.TrimSpace(threadID) == "" {
		return protocol.Thread{}, false
	}
	own, err := s.db.GetThread(ctx, threadID)
	if err != nil {
		return protocol.Thread{}, false
	}
	if strings.TrimSpace(own.ParentThreadID) != "" {
		parent, ok := s.sideThreadParent(ctx, own)
		if !ok {
			return protocol.Thread{}, false
		}
		return parent, true
	}
	return own, true
}

func (s *Server) turnThreadOwnsCaptainDrive(r *http.Request, bot protocol.Thread) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn || p.ThreadID == "" || s.db == nil {
		return false
	}
	own, ok := s.effectiveDriveCallerThread(r.Context(), p.ThreadID)
	if !ok {
		return false
	}
	if own.ID == bot.ID {
		return true
	}
	if own.CaptainID != bot.ID && own.IntegrationBotID != bot.ID {
		return false
	}
	return drive.CanShareCaptainDrive(own, bot)
}

// loadDriveBot loads captain {captainId} (UUID or TH-n code) and enforces Drive access rules:
//   - humans: canAccessThread for reads; canWriteThread for writes;
//   - turn tokens: own captain, integration thread, or crew of that captain whose readers are a
//     subset of the captain's readers (drive.CanShareCaptainDrive). A private captain's Drive can
//     never be read or written from a thread with wider visibility (TON-239).
func (s *Server) loadDriveBot(w http.ResponseWriter, r *http.Request, write bool) (protocol.Thread, bool) {
	if s.drive == nil || !s.drive.Ready() || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "drive_unavailable", "Drive storage is not configured")
		return protocol.Thread{}, false
	}
	ref := strings.TrimSpace(chi.URLParam(r, "captainId"))
	if ref == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "captainId is required")
		return protocol.Thread{}, false
	}
	wsID := s.callerWorkspaceID(r)
	bot, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, ref)
	if err != nil {
		handleDBError(w, err, "captain not found")
		return protocol.Thread{}, false
	}
	p := auth.FromContext(r.Context())
	if !bot.IsCaptain || !s.inCallerWorkspace(p, bot.WorkspaceID) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return protocol.Thread{}, false
	}
	if p.Kind == auth.PrincipalTurn {
		owns := s.turnThreadOwnsCaptainDrive(r, bot)
		if write {
			if !owns {
				s.auditDenied(r, p, "turn token writing captain drive "+bot.ID)
				writeError(w, http.StatusForbidden, "forbidden", "agents may only write to their own captain's Drive")
				return protocol.Thread{}, false
			}
			return bot, true
		}
		if owns {
			return bot, true
		}
		own, ok := s.effectiveDriveCallerThread(r.Context(), p.ThreadID)
		if !ok || !drive.CanShareCaptainDrive(own, bot) || !s.canAccessThread(p, bot) {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return protocol.Thread{}, false
		}
		return bot, true
	}
	if !s.canAccessThread(p, bot) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return protocol.Thread{}, false
	}
	if write && !s.canWriteThread(r.Context(), writerPrincipal(r), bot) {
		// Allow local-owner agent CLI calls acting on behalf of an eligible crew thread of this captain.
		if acting, ok := s.actingThread(r); ok && (acting.ID == bot.ID || ((acting.CaptainID == bot.ID || acting.IntegrationBotID == bot.ID) && drive.CanShareCaptainDrive(acting, bot))) {
			return bot, true
		}
		writeReadOnly(w)
		return protocol.Thread{}, false
	}
	return bot, true
}

func (s *Server) driveAuthorFromRequest(r *http.Request) db.DriveAuthor {
	p := auth.FromContext(r.Context())
	if acting, isAgent := s.actingThread(r); isAgent {
		name := strings.TrimSpace(acting.Code)
		if name == "" {
			name = strings.TrimSpace(acting.Title)
		}
		if name == "" {
			name = acting.ID
		}
		return db.DriveAuthor{
			Kind:     "agent",
			ID:       acting.ID,
			Name:     name,
			ThreadID: acting.ID,
		}
	}
	if p.Kind == auth.PrincipalTurn && p.ThreadID != "" {
		name := p.ThreadID
		if s.db != nil {
			if th, err := s.db.GetThread(r.Context(), p.ThreadID); err == nil {
				if strings.TrimSpace(th.Code) != "" {
					name = strings.TrimSpace(th.Code)
				} else if strings.TrimSpace(th.Title) != "" {
					name = strings.TrimSpace(th.Title)
				}
			}
		}
		return db.DriveAuthor{
			Kind:     "agent",
			ID:       p.ThreadID,
			Name:     name,
			ThreadID: p.ThreadID,
		}
	}
	uid := s.callerUserID(r)
	name := ""
	if uid != "" && s.db != nil {
		if u, err := s.db.GetUser(r.Context(), uid); err == nil {
			name = strings.TrimSpace(u.Name)
			if name == "" {
				name = strings.TrimSpace(u.Email)
			}
		}
	}
	return db.DriveAuthor{
		Kind: "user",
		ID:   uid,
		Name: name,
	}
}

func (s *Server) cleanupOrphanDriveBlobs(ctx context.Context, blobKeys []string) {
	if len(blobKeys) == 0 {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if s.drive != nil && s.drive.Ready() {
		s.drive.CleanupOrphanBlobs(cleanCtx, blobKeys)
		return
	}
	if s.db == nil || s.blobs == nil {
		return
	}
	for _, k := range blobKeys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if _, err := s.db.DeleteOrphanDriveBlobWithLock(cleanCtx, k, func(delCtx context.Context) error {
			err := s.blobs.Delete(delCtx, k)
			if errors.Is(err, blobstore.ErrNotFound) {
				return nil
			}
			return err
		}); err != nil {
			log.Printf("drive: cleanup orphan blob %s: %v", k, err)
		}
	}
}

func writeDriveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, drive.ErrStorageUnavailable):
		writeError(w, http.StatusServiceUnavailable, "drive_unavailable", err.Error())
	case errors.Is(err, drive.ErrInvalidPath), errors.Is(err, db.ErrDriveInvalidPath):
		writeError(w, http.StatusBadRequest, "invalid_path", err.Error())
	case errors.Is(err, drive.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", err.Error())
	case errors.Is(err, drive.ErrQuotaExceeded), errors.Is(err, db.ErrDriveQuotaExceeded):
		writeError(w, http.StatusRequestEntityTooLarge, "quota_exceeded", "Workspace Drive storage quota exceeded")
	case errors.Is(err, db.ErrNotFound), errors.Is(err, blobstore.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "drive entry not found")
	case errors.Is(err, db.ErrDrivePathConflict):
		writeError(w, http.StatusConflict, "path_conflict", err.Error())
	case errors.Is(err, db.ErrDriveAlreadyExists):
		writeError(w, http.StatusConflict, "already_exists", err.Error())
	case errors.Is(err, db.ErrDriveDirNotEmpty):
		writeError(w, http.StatusConflict, "dir_not_empty", "folder is not empty; pass recursive=true to delete it")
	default:
		writeError(w, http.StatusInternalServerError, "drive_error", err.Error())
	}
}

// handleGetDriveSummary returns Overview stats and recent files for a captain's Drive.
// Route: GET /api/drive/{captainId}/summary
func (s *Server) handleGetDriveSummary(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, false)
	if !ok {
		return
	}
	summary, err := s.drive.Summary(r.Context(), bot.WorkspaceID, bot.ID)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// handleListDriveEntries lists entries in a Drive folder (or recursively / filtered).
// Route: GET /api/drive/{captainId}/entries?path=&recursive=&q=&limit=
func (s *Server) handleListDriveEntries(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, false)
	if !ok {
		return
	}
	q := r.URL.Query()
	rawPath := q.Get("path")
	recursive := q.Get("recursive") == "true" || q.Get("recursive") == "1"
	search := q.Get("q")
	limit := 0
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	res, err := s.drive.ListEntries(r.Context(), bot.WorkspaceID, bot.ID, rawPath, recursive, search, limit)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleStatDriveEntry returns metadata and version history for one Drive path.
// Route: GET /api/drive/{captainId}/stat?path=
func (s *Server) handleStatDriveEntry(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, false)
	if !ok {
		return
	}
	stat, err := s.drive.Stat(r.Context(), bot.ID, r.URL.Query().Get("path"))
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stat)
}

// handleListDriveVersions lists immutable versions of a Drive file.
// Route: GET /api/drive/{captainId}/versions?path=
func (s *Server) handleListDriveVersions(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, false)
	if !ok {
		return
	}
	rawPath := r.URL.Query().Get("path")
	versions, err := s.drive.ListVersions(r.Context(), bot.ID, rawPath)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	cleanPath, _ := drive.NormalizePath(rawPath, false)
	writeJSON(w, http.StatusOK, map[string]any{
		"captainId": bot.ID,
		"path":      cleanPath,
		"versions":  versions,
	})
}

// driveWildcardPath extracts and percent-unescapes each segment of `/api/drive/{captainId}/files/*`
// exactly once from r.URL.EscapedPath(). This handles both characters JS encodeURIComponent encodes
// (`:`, `+`, `@`) AND literal `%` characters (`100% done.md` -> `100%25%20done.md`) without ever
// double-decoding.
func driveWildcardPath(r *http.Request) (string, error) {
	escaped := r.URL.EscapedPath()
	const marker = "/files/"
	idx := strings.Index(escaped, marker)
	if idx < 0 {
		return "", nil
	}
	raw := escaped[idx+len(marker):]
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, "/")
	for i, seg := range parts {
		unesc, err := url.PathUnescape(seg)
		if err != nil {
			return "", fmt.Errorf("%w: invalid percent-encoding in path", drive.ErrInvalidPath)
		}
		parts[i] = unesc
	}
	return strings.Join(parts, "/"), nil
}

// handleGetDriveFile streams a Drive file with ETag/304 revalidation and XSS-safe headers.
// Route: GET|HEAD /api/drive/{captainId}/files/*
func (s *Server) handleGetDriveFile(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, false)
	if !ok {
		return
	}
	rawPath, err := driveWildcardPath(r)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	version := 0
	if rawV := strings.TrimSpace(r.URL.Query().Get("v")); rawV != "" {
		v, err := strconv.Atoi(rawV)
		if err != nil || v <= 0 {
			writeError(w, http.StatusBadRequest, "validation_error", "v must be a positive integer")
			return
		}
		version = v
	}
	meta, err := s.drive.LookupFileMeta(r.Context(), bot.ID, rawPath, version)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	s.streamDriveFileMeta(w, r, meta)
}

func (s *Server) streamDriveFileMeta(w http.ResponseWriter, r *http.Request, meta drive.FileMeta) {
	download := r.URL.Query().Get("download") == "1" || r.URL.Query().Get("download") == "true"

	mediaType := strings.ToLower(strings.TrimSpace(meta.MimeType))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && parsed != "" {
		mediaType = strings.ToLower(parsed)
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	safeName := drive.SanitizeFilename(meta.Name)
	servedContentType := "application/octet-stream"
	servedDisposition := ""
	isAttachment := false
	switch {
	case download:
		isAttachment = true
		w.Header().Set("Content-Type", servedContentType)
		w.Header().Set("Content-Security-Policy", "sandbox")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": safeName}); cd != "" {
			servedDisposition = cd
		} else {
			servedDisposition = "attachment"
		}
		w.Header().Set("Content-Disposition", servedDisposition)
	case drive.SafeRasterImageMIMEs[mediaType]:
		servedContentType = mediaType
		w.Header().Set("Content-Type", mediaType)
	case mediaType == "image/svg+xml":
		servedContentType = "image/svg+xml"
		w.Header().Set("Content-Type", servedContentType)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	case mediaType == "application/pdf":
		servedContentType = "application/pdf"
		w.Header().Set("Content-Type", servedContentType)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; object-src 'self'")
		if cd := mime.FormatMediaType("inline", map[string]string{"filename": safeName}); cd != "" {
			servedDisposition = cd
			w.Header().Set("Content-Disposition", cd)
		}
	case drive.IsPreviewableTextMIME(mediaType):
		// Never serve HTML or active script types inline as text/html.
		servedContentType = "text/plain; charset=utf-8"
		w.Header().Set("Content-Type", servedContentType)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	default:
		isAttachment = true
		w.Header().Set("Content-Type", servedContentType)
		w.Header().Set("Content-Security-Policy", "sandbox")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": safeName}); cd != "" {
			servedDisposition = cd
		} else {
			servedDisposition = "attachment"
		}
		w.Header().Set("Content-Disposition", servedDisposition)
	}

	etag := ""
	if isSHA256Hex(meta.SHA256) {
		etag = strongETag(meta.SHA256)
	}
	// Plain ?v=N is NOT immutable across delete + recreate at the same path (version resets to 1).
	// Only grant 1-year immutable caching when the request pins both version AND a verified sha256.
	cc := cacheRevalidatePrivate
	if reqSHA := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sha"))); meta.Pinned && reqSHA != "" && isSHA256Hex(meta.SHA256) && reqSHA == meta.SHA256 {
		cc = cacheImmutablePrivate
	}
	setCacheHeaders(w, cc, etag, meta.ModTime)
	if requestNotModified(r, etag, meta.ModTime) {
		writeNotModified(w)
		return
	}

	// Optional operator-enabled short-lived presigned GET redirect for S3/R2 downloads (TON-221).
	// Never presign active/scriptable inline types (e.g. SVG, PDF, HTML) because S3/R2 presigned
	// responses cannot carry our Content-Security-Policy sandbox header: only attachment downloads
	// and safe raster images (when ?presign=1 is explicitly requested) may redirect.
	canPresignInline := drive.SafeRasterImageMIMEs[mediaType] && r.URL.Query().Get("presign") == "1"
	wantPresign := r.Method == http.MethodGet &&
		s.cfg.Storage.PresignRedirect &&
		s.drive.StorageInfo().Presignable &&
		(isAttachment || canPresignInline)
	if wantPresign {
		signedURL, err := s.drive.PresignBlob(r.Context(), meta.BlobKey, blobstore.PresignOptions{
			TTL:                s.cfg.Storage.PresignTTL,
			ContentType:        servedContentType,
			ContentDisposition: servedDisposition,
			CacheControl:       cc,
		})
		if err == nil && signedURL != "" {
			forbidCaching(w.Header())
			w.Header().Del("Content-Disposition")
			w.Header().Del("Content-Security-Policy")
			http.Redirect(w, r, signedURL, http.StatusFound)
			return
		}
	}

	// HEAD requests verify presence without transferring object bytes from S3/R2.
	if r.Method == http.MethodHead {
		objMeta, err := s.drive.HeadBlob(r.Context(), meta.BlobKey)
		if err != nil {
			forbidCaching(w.Header())
			writeDriveError(w, err)
			return
		}
		w.Header().Set("Accept-Ranges", "bytes")
		if objMeta.Size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(objMeta.Size, 10))
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	// Byte-range reads on non-seekable remote stores (S3/R2) use Store.GetRange directly.
	// Honor If-Range (RFC 9110 §13.1.5) so a resumed download never splices two versions, and
	// emit 206 Partial Content ONLY when upstream actually returned a validated Content-Range.
	if rngHdr := strings.TrimSpace(r.Header.Get("Range")); rngHdr != "" &&
		s.drive.StorageKind() != blobstore.DriverLocal &&
		ifRangeMatches(r, etag, meta.ModTime) {
		if rng, ok := blobstore.ParseHTTPRange(rngHdr); ok {
			ro, err := s.drive.OpenBlobRange(r.Context(), meta.BlobKey, rng)
			if err != nil {
				forbidCaching(w.Header())
				if errors.Is(err, blobstore.ErrInvalidRange) {
					w.Header().Del("Content-Disposition")
					if meta.SizeBytes >= 0 {
						w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", meta.SizeBytes))
					}
					w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
					return
				}
				writeDriveError(w, err)
				return
			}
			defer ro.Body.Close()
			w.Header().Set("Accept-Ranges", "bytes")
			if ro.ContentRange != "" {
				w.Header().Set("Content-Range", ro.ContentRange)
				if ro.Length >= 0 {
					w.Header().Set("Content-Length", strconv.FormatInt(ro.Length, 10))
				}
				w.WriteHeader(http.StatusPartialContent)
			} else {
				if ro.Length >= 0 {
					w.Header().Set("Content-Length", strconv.FormatInt(ro.Length, 10))
				} else if meta.SizeBytes >= 0 {
					w.Header().Set("Content-Length", strconv.FormatInt(meta.SizeBytes, 10))
				}
				w.WriteHeader(http.StatusOK)
			}
			_, _ = io.Copy(w, ro.Body)
			return
		}
	}

	rc, err := s.drive.OpenBlob(r.Context(), meta.BlobKey)
	if err != nil {
		forbidCaching(w.Header())
		writeDriveError(w, err)
		return
	}
	defer rc.Close()

	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(noStoreOnError{w}, r, "", meta.ModTime, rs)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	if meta.SizeBytes >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(meta.SizeBytes, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

// ifRangeMatches evaluates RFC 9110 §13.1.5 If-Range. Returns true when If-Range is absent or
// matches the current representation (strong ETag match, or exact HTTP-date match to Last-Modified).
// When false, Range must be ignored and the full 200 OK representation served instead.
func ifRangeMatches(r *http.Request, etag string, modtime time.Time) bool {
	ir := strings.TrimSpace(r.Header.Get("If-Range"))
	if ir == "" {
		return true
	}
	if strings.HasPrefix(ir, `"`) || strings.HasPrefix(ir, "W/") {
		if strings.HasPrefix(ir, "W/") || etag == "" || strings.HasPrefix(etag, "W/") {
			return false
		}
		return ir == etag
	}
	if modtime.IsZero() || modtime.Unix() <= 0 {
		return false
	}
	t, err := http.ParseTime(ir)
	if err != nil {
		return false
	}
	return modtime.UTC().Truncate(time.Second).Equal(t.UTC())
}

// handleUploadDriveFile streams a multipart file upload into a captain's Drive (up to 100 MiB).
// Route: POST /api/drive/{captainId}/upload
func (s *Server) handleUploadDriveFile(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, true)
	if !ok {
		return
	}
	if r.ContentLength > drive.MaxFileBytes+driveMultipartOverhead {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", drive.ErrTooLarge.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, drive.MaxFileBytes+driveMultipartOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", "expected multipart/form-data upload")
		return
	}

	var (
		targetPath   = strings.TrimSpace(r.URL.Query().Get("path"))
		declaredMIME = strings.TrimSpace(r.URL.Query().Get("mimeType"))
		note         = strings.TrimSpace(r.URL.Query().Get("note"))
		partFileName string
		partHeaderCT string
		spoolPath    string
	)
	defer func() {
		if spoolPath != "" {
			_ = os.Remove(spoolPath)
		}
	}()
	author := s.driveAuthorFromRequest(r)

	// Read every multipart part in any order (RFC 7578 allows trailing `path`/`note` fields after `file`).
	// The file payload is spooled to disk (constant RAM, capped at MaxFileBytes) and committed once all fields are known.
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", drive.ErrTooLarge.Error())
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
			case "path":
				targetPath = val
			case "mimeType":
				declaredMIME = val
			case "note":
				note = val
			}
			continue
		}

		if spoolPath != "" {
			_ = part.Close()
			continue
		}

		partFileName = drive.SanitizeFilename(part.FileName())
		partHeaderCT = strings.TrimSpace(part.Header.Get("Content-Type"))

		tmp, err := os.CreateTemp("", "ton618-drive-mp-*")
		if err != nil {
			_ = part.Close()
			writeError(w, http.StatusInternalServerError, "drive_error", "could not spool upload")
			return
		}
		spoolPath = tmp.Name()
		n, copyErr := io.Copy(tmp, io.LimitReader(part, drive.MaxFileBytes+1))
		closeErr := tmp.Close()
		_ = part.Close()
		if copyErr != nil {
			var maxErr *http.MaxBytesError
			if errors.As(copyErr, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", drive.ErrTooLarge.Error())
				return
			}
			if r.Context().Err() != nil {
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_multipart", "could not read uploaded file")
			return
		}
		if closeErr != nil {
			writeError(w, http.StatusInternalServerError, "drive_error", "failed to finish upload spool")
			return
		}
		if n > drive.MaxFileBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", drive.ErrTooLarge.Error())
			return
		}
	}

	if spoolPath == "" {
		writeError(w, http.StatusBadRequest, "missing_file", "multipart field \"file\" is required")
		return
	}

	destPath := targetPath
	if destPath == "" {
		destPath = partFileName
	} else if strings.HasSuffix(destPath, "/") {
		destPath = destPath + partFileName
	}
	partMIME := declaredMIME
	if partMIME == "" {
		partMIME = partHeaderCT
	}

	f, err := os.Open(spoolPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "drive_error", "could not open spooled upload")
		return
	}
	defer f.Close()

	entry, unchanged, putErr := s.drive.PutFile(r.Context(), drive.PutFileInput{
		WorkspaceID:  bot.WorkspaceID,
		CaptainID:    bot.ID,
		Path:         destPath,
		DeclaredMIME: partMIME,
		Author:       author,
		Note:         note,
		Body:         f,
	})
	if putErr != nil {
		if r.Context().Err() != nil {
			return
		}
		writeDriveError(w, putErr)
		return
	}
	status := http.StatusCreated
	if unchanged || entry.Version > 1 {
		status = http.StatusOK
	}
	writeJSON(w, status, protocol.DriveUploadResponse{Entry: entry, Unchanged: unchanged})
}

// handlePutDriveFile streams a raw request body directly into a Drive path.
// Route: PUT /api/drive/{captainId}/files/*
func (s *Server) handlePutDriveFile(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, true)
	if !ok {
		return
	}
	if r.ContentLength > drive.MaxFileBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", drive.ErrTooLarge.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, drive.MaxFileBytes+1)
	rawPath, err := driveWildcardPath(r)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	declaredMIME := strings.TrimSpace(r.URL.Query().Get("mimeType"))
	if declaredMIME == "" {
		declaredMIME = strings.TrimSpace(r.Header.Get("Content-Type"))
	}
	note := strings.TrimSpace(r.URL.Query().Get("note"))

	entry, unchanged, err := s.drive.PutFile(r.Context(), drive.PutFileInput{
		WorkspaceID:  bot.WorkspaceID,
		CaptainID:    bot.ID,
		Path:         rawPath,
		DeclaredMIME: declaredMIME,
		Author:       s.driveAuthorFromRequest(r),
		Note:         note,
		Body:         r.Body,
	})
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", drive.ErrTooLarge.Error())
			return
		}
		writeDriveError(w, err)
		return
	}
	status := http.StatusCreated
	if unchanged || entry.Version > 1 {
		status = http.StatusOK
	}
	writeJSON(w, status, protocol.DriveUploadResponse{Entry: entry, Unchanged: unchanged})
}

// handleCreateDriveFolder creates a folder (and any missing ancestor folders) in a captain's Drive.
// Route: POST /api/drive/{captainId}/folders
func (s *Server) handleCreateDriveFolder(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, true)
	if !ok {
		return
	}
	var in struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	entry, err := s.drive.CreateFolder(r.Context(), bot.WorkspaceID, bot.ID, in.Path, s.driveAuthorFromRequest(r))
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

// handleMoveDriveEntry moves or renames a Drive file or folder.
// Route: POST /api/drive/{captainId}/move
func (s *Server) handleMoveDriveEntry(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, true)
	if !ok {
		return
	}
	var in struct {
		From      string `json:"from"`
		To        string `json:"to"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	entry, err := s.drive.Move(r.Context(), bot.WorkspaceID, bot.ID, in.From, in.To, in.Overwrite, s.driveAuthorFromRequest(r))
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// handleRestoreDriveVersion restores a historical file revision as a new latest version.
// Route: POST /api/drive/{captainId}/restore
func (s *Server) handleRestoreDriveVersion(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, true)
	if !ok {
		return
	}
	var in struct {
		Path    string `json:"path"`
		Version int    `json:"version"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	entry, err := s.drive.RestoreVersion(r.Context(), bot.WorkspaceID, bot.ID, in.Path, in.Version, s.driveAuthorFromRequest(r))
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// handleDeleteDriveEntry removes a file or folder from a captain's Drive.
// Route: DELETE /api/drive/{captainId}/files/*
func (s *Server) handleDeleteDriveEntry(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, true)
	if !ok {
		return
	}
	rawPath, err := driveWildcardPath(r)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		rawPath = strings.TrimSpace(r.URL.Query().Get("path"))
	}
	recursive := r.URL.Query().Get("recursive") == "true" || r.URL.Query().Get("recursive") == "1"
	deleted, err := s.drive.Delete(r.Context(), bot.WorkspaceID, bot.ID, rawPath, recursive)
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.DriveDeleteResponse{Deleted: deleted})
}
