package api

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const cloudSyncSweepInterval = time.Hour

// prepareCloudHandoff records an explicit user-initiated handoff intent on a thread moving to
// (or created in) Cloud. Never called for turn tokens or background jobs; verifies the caller
// owns/may use the source device before recording anything.
func (s *Server) prepareCloudHandoff(ctx context.Context, r *http.Request, sourceThread, cloudThread protocol.Thread, explicitCarry bool) {
	if s.db == nil || !explicitCarry || !isCloudTargetID(cloudThread.TargetID) {
		return
	}
	p := auth.FromContext(ctx)
	if p.Kind == auth.PrincipalTurn {
		return // turn tokens never initiate device folder/overlay uploads
	}
	var proj *protocol.Project
	if strings.TrimSpace(cloudThread.ProjectID) != "" {
		if pr, err := s.db.GetProject(ctx, cloudThread.ProjectID); err == nil && pr.WorkspaceID == cloudThread.WorkspaceID {
			proj = &pr
		}
	}
	if proj == nil {
		return
	}

	sourceTargetID := strings.TrimSpace(sourceThread.TargetID)
	if sourceTargetID == "" || isCloudTargetID(sourceTargetID) {
		sourceTargetID = strings.TrimSpace(proj.TargetID)
	}
	if sourceTargetID == "" || isCloudTargetID(sourceTargetID) {
		return
	}
	sourceTgt, err := s.db.GetTarget(ctx, sourceTargetID)
	if err != nil || sourceTgt.MachineID != "" || !s.targetUsableBy(ctx, p, sourceTgt) {
		return
	}

	sourcePath := strings.TrimSpace(sourceThread.WorktreePath)
	if sourcePath == "" {
		sourcePath = strings.TrimSpace(sourceThread.Cwd)
	}
	if sourcePath == "" {
		sourcePath = s.projectCwdOnTarget(ctx, *proj, sourceTargetID)
	}
	if sourcePath == "" {
		return
	}

	mode := "folder"
	if strings.TrimSpace(proj.RepoURL) != "" {
		mode = "git_overlay"
	}

	row, err := s.db.GetCloudThreadSync(ctx, cloudThread.ID)
	if err != nil {
		row = db.CloudThreadSyncRow{
			ThreadID:    cloudThread.ID,
			WorkspaceID: cloudThread.WorkspaceID,
			ProjectID:   proj.ID,
		}
	}
	row.ProjectID = proj.ID
	row.Mode = mode
	row.HandoffPending = true
	row.HandoffRequestedBy = s.callerUserID(r)
	row.HandoffSourceTargetID = sourceTargetID
	row.HandoffSourceDeviceName = strings.TrimSpace(sourceTgt.Name)
	row.HandoffSourcePath = sourcePath
	row.HandoffSourceBranch = strings.TrimSpace(sourceThread.Branch)
	if row.FolderName == "" {
		row.FolderName = db.FolderNameFromPath(sourcePath, proj.Name)
	}
	if _, err := s.db.UpsertCloudThreadSync(ctx, row); err != nil {
		log.Printf("cloud sync: record handoff for thread %s: %v", cloudThread.ID, err)
	}
}

// returnCloudThreadToDevice ends the sandbox of a thread that moved to a device (its files were
// saved before the move, saveBeforeLeavingCloud), then applies folder changes file-by-file to the
// destination device.
func (s *Server) returnCloudThreadToDevice(ctx context.Context, r *http.Request, updated protocol.Thread) {
	s.endCloudSandbox(ctx, updated.ID, protocol.CloudEndMoved)
	if s.coordinator != nil {
		actx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if _, _, err := s.coordinator.ApplyCloudChangesToDevice(actx, updated, s.callerUserID(r), updated.TargetID, updated.Cwd); err != nil {
			log.Printf("cloud sync: apply back to device for thread %s: %v", updated.ID, err)
		}
		cancel()
	}
}

// GET /api/threads/{id}/cloud-changes
// Visibility: only people who can read the thread; turn tokens may read only their own thread.
func (s *Server) handleGetThreadCloudChanges(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn && p.ThreadID != th.ID {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	out := protocol.ThreadCloudChanges{ThreadID: th.ID}
	row, err := s.db.GetCloudThreadSync(r.Context(), th.ID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeJSON(w, http.StatusOK, out)
			return
		}
		handleDBError(w, err, "could not load cloud changes")
		return
	}
	out.Mode = row.Mode
	out.FolderName = row.FolderName
	out.SourceDeviceName = firstNonEmpty(row.BaseSourceDeviceName, row.HandoffSourceDeviceName)
	out.PendingReturnTargetID = row.PendingReturnTargetID
	if row.BaseUploadedAt != nil {
		out.BaseUploadedAt = row.BaseUploadedAt.UTC().Format(time.RFC3339)
	}
	if row.ExpiresAt != nil {
		out.ExpiresAt = row.ExpiresAt.UTC().Format(time.RFC3339)
	}
	expired := row.ExpiresAt != nil && !row.ExpiresAt.After(time.Now().UTC())
	if !expired && row.ChangesetBlobKey != "" {
		out.HasChanges = true
		out.ChangesetBytes = row.ChangesetBytes
		if row.ChangesetAt != nil {
			out.ChangesetAt = row.ChangesetAt.UTC().Format(time.RFC3339)
		}
		out.Summary = toProtocolSummary(row.ChangesetSummary)
		if s.blobs != nil {
			if row.Mode == "folder" {
				okChg, _ := s.blobs.Exists(r.Context(), row.ChangesetBlobKey)
				okBase, _ := s.blobs.Exists(r.Context(), row.BaseBlobKey)
				out.Downloadable = okChg && okBase
			} else if row.Mode == "git_overlay" {
				okChg, _ := s.blobs.Exists(r.Context(), row.ChangesetBlobKey)
				out.Downloadable = okChg
			}
		}
		out.PendingApply = row.Mode == "folder" && row.ChangesetAppliedAt == nil
	}
	if !expired && row.WorkspaceBlobKey != "" && s.blobs != nil {
		if ok, _ := s.blobs.Exists(r.Context(), row.WorkspaceBlobKey); ok {
			out.HasChanges, out.Downloadable = true, true
			out.Workspace = toProtocolSummary(row.WorkspaceSummary)
			if row.WorkspaceAt != nil {
				out.WorkspaceAt = row.WorkspaceAt.UTC().Format(time.RFC3339)
			}
		}
	}
	if row.ChangesetApplyResult != nil {
		out.LastApply = row.ChangesetApplyResult
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/threads/{id}/cloud-changes/download?format=zip|patch
// Works while the device is offline and after the sandbox ended.
// Enforces thread read visibility; turn tokens can only download their own thread's changes.
func (s *Server) handleDownloadThreadCloudChanges(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn && p.ThreadID != th.ID {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	if s.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "cloud sync storage is not configured")
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "zip"
	}
	if format != "zip" && format != "patch" {
		writeError(w, http.StatusBadRequest, "validation_error", "format must be zip or patch")
		return
	}
	row, err := s.db.GetCloudThreadSync(r.Context(), th.ID)
	if err != nil {
		handleDBError(w, err, "no cloud changes available for this thread")
		return
	}
	if (row.ChangesetBlobKey == "" && row.WorkspaceBlobKey == "") || (row.ExpiresAt != nil && !row.ExpiresAt.After(time.Now().UTC())) {
		writeError(w, http.StatusNotFound, "not_found", "no cloud changes available for this thread")
		return
	}

	nameStem := sanitizeDownloadStem(firstNonEmpty(row.FolderName, th.Code, th.ID))
	setDownloadHeaders := func(contentType, ext string) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("Cache-Control", "private, no-store")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": nameStem + "-changes." + ext}); cd != "" {
			w.Header().Set("Content-Disposition", cd)
		} else {
			w.Header().Set("Content-Disposition", "attachment")
		}
	}

	serveSpooled := func(contentType, ext, errCode, errPrefix string, build func(dst *os.File) error) {
		tmp, err := os.CreateTemp("", "ton618-cloud-dl-*")
		if err != nil {
			writeError(w, http.StatusInternalServerError, errCode, errPrefix+": could not allocate spool file")
			return
		}
		defer func() {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}()
		if err := build(tmp); err != nil {
			writeError(w, http.StatusInternalServerError, errCode, errPrefix+": "+err.Error())
			return
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			writeError(w, http.StatusInternalServerError, errCode, errPrefix+": could not rewind spool file")
			return
		}
		setDownloadHeaders(contentType, ext)
		http.ServeContent(w, r, "", time.Time{}, tmp)
	}

	limits := cloudsync.Policy()
	var closers []io.Closer
	defer func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}()
	// open streams a stored archive; ok = false after it wrote the error. No key = no archive.
	open := func(key, what string) (rc io.Reader, ok bool) {
		if key == "" {
			return nil, true
		}
		f, err := s.blobs.Get(r.Context(), key)
		if errors.Is(err, blobstore.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", what+" not found")
			return nil, false
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read "+what)
			return nil, false
		}
		closers = append(closers, f)
		return f, true
	}
	folder := row.Mode == "folder" && row.ChangesetBlobKey != ""
	if folder && row.BaseBlobKey == "" {
		writeError(w, http.StatusNotFound, "not_found", "baseline folder archive is no longer available")
		return
	}
	var base io.Reader
	if folder {
		if base, ok = open(row.BaseBlobKey, "baseline folder archive"); !ok {
			return
		}
	}
	// A folder's change set, or the self-contained diff of a thread that carried git work.
	changes, ok := open(row.ChangesetBlobKey, "cloud changes")
	if !ok {
		return
	}
	// Files saved from the sandbox outside the project (TON-362).
	workspace, ok := open(row.WorkspaceBlobKey, "saved files")
	if !ok {
		return
	}
	if format == "patch" {
		serveSpooled("text/x-diff; charset=utf-8", "patch", "patch_failed", "failed to build patch", func(dst *os.File) error {
			switch {
			case folder:
				if err := cloudsync.Patch(dst, base, changes, limits); err != nil {
					return err
				}
			case changes != nil:
				if _, err := io.Copy(dst, io.LimitReader(changes, limits.WireLimit())); err != nil {
					return err
				}
			}
			if workspace == nil {
				return nil
			}
			return cloudsync.WorkspacePatch(dst, workspace, limits)
		})
		return
	}
	serveSpooled("application/zip", "zip", "zip_failed", "failed to build changes archive", func(dst *os.File) error {
		if folder || changes == nil {
			return cloudsync.ZipAll(dst, base, changes, workspace, limits)
		}
		zw := zip.NewWriter(dst)
		f, err := zw.Create("changes.patch")
		if err == nil {
			_, err = io.Copy(f, io.LimitReader(changes, limits.WireLimit()))
		}
		if err == nil {
			err = cloudsync.ZipWorkspace(zw, workspace, limits)
		}
		return errors.Join(err, zw.Close())
	})
}

// POST /api/threads/{id}/cloud-changes/apply
// Explicitly applies a thread's saved cloud folder change set to its online device.
func (s *Server) handleApplyThreadCloudChanges(w http.ResponseWriter, r *http.Request) {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot apply cloud changes to a device")
		return
	}
	th, ok := s.loadWritableRunnableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if isCloudTargetID(th.TargetID) {
		writeError(w, http.StatusBadRequest, "validation_error", "move the thread to a device before applying cloud changes")
		return
	}
	if s.coordinator == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "coordinator unavailable")
		return
	}
	res, applied, err := s.coordinator.ApplyCloudChangesToDevice(r.Context(), th, s.callerUserID(r), th.TargetID, th.Cwd)
	if err != nil {
		writeError(w, http.StatusBadRequest, "apply_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied": applied,
		"result":  res,
	})
}

// GET /api/projects/{id}/cloud-folder-copy
// Lists active (<=7d) folder copies for this project owned by the caller.
// Turn tokens may ONLY read copies of their own thread's project (never another project's copies).
func (s *Server) handleGetProjectCloudFolderCopy(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		own, err := s.db.GetThread(r.Context(), p.ThreadID)
		if err != nil || own.ProjectID != proj.ID {
			writeError(w, http.StatusNotFound, "not_found", "project not found")
			return
		}
	}
	rows, err := s.db.ListCloudFolderCopiesByProject(r.Context(), proj.WorkspaceID, proj.ID, s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "could not list folder copies")
		return
	}
	out := make([]protocol.CloudFolderCopyInfo, 0, len(rows))
	for _, row := range rows {
		out = append(out, protocol.CloudFolderCopyInfo{
			ID:               row.ID,
			ProjectID:        row.ProjectID,
			FolderKey:        row.FolderKey,
			FolderName:       row.FolderName,
			SourceDeviceName: row.SourceDeviceName,
			ArchiveBytes:     row.ArchiveBytes,
			Summary:          toProtocolSummary(row.Summary),
			CreatedAt:        row.CreatedAt.UTC().Format(time.RFC3339),
			LastUsedAt:       row.LastUsedAt.UTC().Format(time.RFC3339),
			ExpiresAt:        row.ExpiresAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"copies": out})
}

func toProtocolSummary(s cloudsync.Summary) *protocol.CloudSyncSummary {
	return &protocol.CloudSyncSummary{
		Files:   s.Files,
		Commits: s.Commits,
		Secrets: s.Secrets,
		Bytes:   s.Bytes,
		Skipped: s.Skipped,
		Over:    s.Over,
	}
}

func sanitizeDownloadStem(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "cloud"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

// CleanupExpiredCloudSync enforces the 7-day retention sweep: removes expired folder copies,
// expired upload sessions, expired thread change sets, and deletes unreferenced blobs under
// cloud-sync/ (including blobs orphaned by project or thread cascade deletes).
func (s *Server) CleanupExpiredCloudSync(ctx context.Context, now time.Time) (int, error) {
	if s.db == nil {
		return 0, nil
	}
	copies, uploads, threads, err := s.db.DeleteExpiredCloudSync(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("delete expired cloud sync rows: %w", err)
	}
	deletedBlobs := 0
	if s.blobs != nil {
		// List blobs BEFORE querying Postgres active keys so any blob written concurrently
		// after List() is never considered for deletion, and any blob written before List()
		// already has its DB row (including pre-assigned final BlobKey on cloud_sync_uploads).
		keys, err := s.blobs.List(ctx, "cloud-sync")
		if err != nil {
			return copies + uploads + threads, fmt.Errorf("list cloud sync blobs: %w", err)
		}
		snap, err := s.db.ActiveCloudSyncSnapshot(ctx)
		if err != nil {
			return copies + uploads + threads, fmt.Errorf("list active cloud sync blobs: %w", err)
		}
		for _, k := range keys {
			if snap.BlobKeys[k] {
				continue
			}
			protected := false
			for pref := range snap.UploadPrefixes {
				if strings.HasPrefix(k, pref) {
					protected = true
					break
				}
			}
			if protected {
				continue
			}
			if derr := s.blobs.Delete(ctx, k); derr != nil && !errors.Is(derr, blobstore.ErrNotFound) {
				log.Printf("cloud sync: delete expired blob %s: %v", k, derr)
				continue
			}
			deletedBlobs++
		}
	}
	return copies + uploads + threads + deletedBlobs, nil
}

// StartCloudSyncCleanup runs periodic 7-day retention sweeps until ctx is cancelled.
func (s *Server) StartCloudSyncCleanup(ctx context.Context) {
	if s.db == nil {
		return
	}
	go func() {
		sweep := func() {
			sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if n, err := s.CleanupExpiredCloudSync(sctx, time.Now().UTC()); err != nil {
				log.Printf("cloud sync: retention sweep error: %v", err)
			} else if n > 0 {
				log.Printf("cloud sync: retention sweep cleaned %d expired record(s)/blob(s)", n)
			}
		}
		initial := time.NewTimer(3 * time.Minute)
		defer initial.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			sweep()
		}
		ticker := time.NewTicker(cloudSyncSweepInterval)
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
