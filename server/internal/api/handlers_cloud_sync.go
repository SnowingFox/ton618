package api

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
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

// returnCloudThreadToDevice captures the live sandbox's latest change set synchronously before
// ending the sandbox (skipping duplicate SaveWork in EndThread for sync-managed threads so it
// never runs against the device's updated Cwd or races with ApplyCloudChangesToDevice), then
// applies folder changes file-by-file to the destination device.
func (s *Server) returnCloudThreadToDevice(ctx context.Context, r *http.Request, before, updated protocol.Thread) {
	capturedSync := false
	if s.coordinator != nil && s.cloud != nil && s.db != nil {
		if live, err := s.db.GetLiveThreadSandbox(ctx, updated.ID); err == nil && live.State == protocol.CloudSandboxRunning {
			workdir := strings.TrimSpace(before.WorktreePath)
			if workdir == "" {
				workdir = strings.TrimSpace(before.Cwd)
			}
			cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			handled, cerr := s.coordinator.CaptureCloudChanges(cctx, sandbox.NodeIDFor(live.ID), before, workdir)
			cancel()
			capturedSync = handled
			if cerr != nil {
				log.Printf("cloud sync: capture before move off cloud for thread %s: %v", updated.ID, cerr)
			}
		}
	}
	if capturedSync && s.cloud != nil {
		go s.cloud.EndThreadNoSave(context.WithoutCancel(ctx), updated.ID, protocol.CloudEndMoved)
	} else {
		preMoveCwd := firstNonEmptyString(strings.TrimSpace(before.WorktreePath), strings.TrimSpace(before.Cwd))
		s.endCloudSandboxWithCwd(ctx, updated.ID, protocol.CloudEndMoved, preMoveCwd)
	}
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
	if row.ChangesetBlobKey == "" || (row.ExpiresAt != nil && !row.ExpiresAt.After(time.Now().UTC())) {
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

	limits := cloudsync.Policy()
	switch row.Mode {
	case "folder":
		if row.BaseBlobKey == "" {
			writeError(w, http.StatusNotFound, "not_found", "baseline folder archive is no longer available")
			return
		}
		origRC, err := s.blobs.Get(r.Context(), row.BaseBlobKey)
		if err != nil {
			if errors.Is(err, blobstore.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "baseline folder archive not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read baseline archive")
			return
		}
		defer origRC.Close()
		chgRC, err := s.blobs.Get(r.Context(), row.ChangesetBlobKey)
		if err != nil {
			if errors.Is(err, blobstore.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "cloud changes not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read cloud changes")
			return
		}
		defer chgRC.Close()

		var buf bytes.Buffer
		if format == "patch" {
			if err := cloudsync.Patch(&buf, origRC, chgRC, limits); err != nil {
				writeError(w, http.StatusInternalServerError, "patch_failed", "failed to build patch: "+err.Error())
				return
			}
			setDownloadHeaders("text/x-diff; charset=utf-8", "patch")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(buf.Bytes())
			return
		}
		if err := cloudsync.Zip(&buf, origRC, chgRC, limits); err != nil {
			writeError(w, http.StatusInternalServerError, "zip_failed", "failed to build changes archive: "+err.Error())
			return
		}
		setDownloadHeaders("application/zip", "zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
		return

	case "git_overlay":
		// ChangesetBlobKey stores the self-contained unified diff captured from the sandbox.
		rc, err := s.blobs.Get(r.Context(), row.ChangesetBlobKey)
		if err != nil {
			if errors.Is(err, blobstore.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "cloud changes not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read cloud changes")
			return
		}
		defer rc.Close()
		patchBytes, err := io.ReadAll(io.LimitReader(rc, limits.WireLimit()))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "blob_read_failed", "failed to read patch")
			return
		}
		if format == "patch" {
			setDownloadHeaders("text/x-diff; charset=utf-8", "patch")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(patchBytes)
			return
		}
		var zbuf bytes.Buffer
		zw := zip.NewWriter(&zbuf)
		f, err := zw.Create("changes.patch")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "zip_failed", "failed to create zip")
			return
		}
		if _, err := f.Write(patchBytes); err != nil {
			writeError(w, http.StatusInternalServerError, "zip_failed", "failed to write patch")
			return
		}
		if err := zw.Close(); err != nil {
			writeError(w, http.StatusInternalServerError, "zip_failed", "failed to close zip")
			return
		}
		setDownloadHeaders("application/zip", "zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zbuf.Bytes())
		return

	default:
		writeError(w, http.StatusNotFound, "not_found", "no cloud changes available for this thread")
	}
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
		active, err := s.db.ActiveCloudSyncBlobKeys(ctx)
		if err != nil {
			return copies + uploads + threads, fmt.Errorf("list active cloud sync blobs: %w", err)
		}
		activeUploadPrefixes := map[string]bool{}
		rows, qerr := s.db.Pool().Query(ctx, `SELECT id FROM cloud_sync_uploads WHERE status = 'uploading'`)
		if qerr != nil {
			return copies + uploads + threads, fmt.Errorf("list active cloud sync uploads: %w", qerr)
		}
		for rows.Next() {
			var id string
			if serr := rows.Scan(&id); serr != nil {
				rows.Close()
				return copies + uploads + threads, fmt.Errorf("scan active cloud sync upload: %w", serr)
			}
			if id != "" {
				activeUploadPrefixes["cloud-sync/uploads/"+id+"/"] = true
			}
		}
		if rerr := rows.Err(); rerr != nil {
			rows.Close()
			return copies + uploads + threads, fmt.Errorf("iterate active cloud sync uploads: %w", rerr)
		}
		rows.Close()
		for _, k := range keys {
			if active[k] {
				continue
			}
			protected := false
			for pref := range activeUploadPrefixes {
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
