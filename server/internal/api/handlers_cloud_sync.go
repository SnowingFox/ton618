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
	"github.com/SnowingFox/ton618/server/internal/errkind"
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

	if l, ok := s.localWorkOf(ctx, sourceThread, *proj); ok {
		if err := s.recordHandoff(ctx, r, l, cloudThread, sourceThread.Branch); err != nil {
			log.Printf("cloud sync: record handoff for thread %s: %s", cloudThread.ID, errkind.Of(err))
		}
	}
}

// recordHandoff notes on the thread that its person brings l along. A thread that was started without its code stays without.
func (s *Server) recordHandoff(ctx context.Context, r *http.Request, l localWork, cloudThread protocol.Thread, branch string) error {
	row, err := s.db.GetCloudThreadSync(ctx, cloudThread.ID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return err
	}
	if s.coordinator != nil {
		if why, err := s.coordinator.StaysWithoutCode(ctx, cloudThread); err != nil || why != "" {
			return err
		}
	}
	row.ThreadID, row.WorkspaceID, row.ProjectID = cloudThread.ID, cloudThread.WorkspaceID, l.proj.ID
	row.Mode, row.HandoffPending = l.mode, true
	row.HandoffRequestedBy = s.callerUserID(r)
	row.HandoffSourceTargetID = l.tgt.ID
	row.HandoffSourceDeviceName = strings.TrimSpace(l.tgt.Name)
	row.HandoffSourcePath = l.path
	row.HandoffSourceBranch = strings.TrimSpace(branch)
	if row.FolderName == "" {
		row.FolderName = db.FolderNameFromPath(l.path, l.proj.Name)
	}
	_, err = s.db.UpsertCloudThreadSync(ctx, row)
	return err
}

// returnCloudThreadToDevice captures the live sandbox's latest change set synchronously before
// ending the sandbox (skipping duplicate SaveWork in EndThread for sync-managed threads so it
// never runs against the device's updated Cwd or races with ApplyCloudChangesToDevice), then
// applies folder changes file-by-file to the destination device, or brings its Git work back (TON-372). When the capture
// fails, nothing is applied: what is stored is older. It returns the thread as it is then: Git work is in a worktree of its own.
func (s *Server) returnCloudThreadToDevice(ctx context.Context, r *http.Request, before, updated protocol.Thread) protocol.Thread {
	workdir := firstNonEmptyString(strings.TrimSpace(before.WorktreePath), strings.TrimSpace(before.Cwd))
	captured, notSaved := false, false
	if s.coordinator != nil && s.cloud != nil {
		live, err := s.db.GetLiveThreadSandbox(ctx, updated.ID)
		if err == nil && live.State == protocol.CloudSandboxRunning {
			cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			captured, _, err = s.coordinator.CaptureCloudChanges(cctx, sandbox.NodeIDFor(live.ID), before, workdir)
			cancel()
		}
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			log.Printf("cloud sync: capture before move off cloud for thread %s: %s", updated.ID, errkind.Of(err))
			captured, notSaved = false, true
			if err := s.coordinator.CloudWorkStays(ctx, updated); err != nil {
				log.Printf("cloud sync: thread %s: note that its work stays: %s", updated.ID, errkind.Of(err))
			}
		}
	}
	if captured {
		go s.cloud.EndThreadNoSave(context.WithoutCancel(ctx), updated.ID, protocol.CloudEndMoved)
	} else {
		s.endCloudSandboxWithCwd(ctx, updated.ID, protocol.CloudEndMoved, workdir)
	}
	if s.coordinator != nil && !notSaved {
		actx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if _, _, err := s.coordinator.ApplyCloudChangesToDevice(actx, updated, s.callerUserID(r), updated.TargetID, s.returnFolder(ctx, updated)); err != nil {
			log.Printf("cloud sync: apply back to device for thread %s: %s", updated.ID, errkind.Of(err))
		}
		cancel()
	}
	if latest, err := s.db.GetThread(ctx, updated.ID); err == nil {
		return latest
	}
	return updated
}

// returnFolder is where the project is on the device that a thread's cloud work goes back to, "" when it isn't there yet. A
// workstream may name the device's default folder instead, and nothing may be written there.
func (s *Server) returnFolder(ctx context.Context, th protocol.Thread) string {
	if th.IsCaptain {
		th.Cwd, th.WorktreePath, th.BotHome = "", "", ""
		return s.storedProjectFolder(ctx, th)
	}
	return th.Cwd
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
	if row.Mode == "git_overlay" && row.GitImported {
		out.Carried = true
		if row.HandoffAt != nil {
			out.SavedAt = row.HandoffAt.UTC().Format(time.RFC3339)
		}
	}
	mine := s.ownsSandbox(auth.FromContext(r.Context()), th.CreatedByUserID)
	if out.NotSaved = notSavedNow(row); out.NotSaved != "" && !mine {
		out.NotSaved = "it couldn't be saved" // the reason can name files
	}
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
		if out.Summary = toProtocolSummary(row.ChangesetSummary); !mine {
			out.Summary.Skipped, out.Summary.SkippedCount = nil, 0
		}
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
		out.PendingApply = row.Mode == "folder" && row.ChangesetAppliedAt == nil && row.ChangesetSummary.NotNewest == ""
	}
	if row.ChangesetApplyResult != nil {
		out.LastApply = applyResult(row.ChangesetApplyResult, mine)
	}
	writeJSON(w, http.StatusOK, out)
}

// applyResult is what came back to a device, with the names of conflicts only for the person whose work it is.
func applyResult(res *protocol.CloudApplyResult, mine bool) *protocol.CloudApplyResult {
	if res == nil {
		return nil
	}
	out := *res
	if out.Conflicts, out.ConflictsCount = nil, 0; mine {
		out.Conflicts, out.ConflictsCount = res.Conflicts[:min(len(res.Conflicts), protocol.MaxCloudFileNames)], len(res.Conflicts)
	}
	return &out
}

// notSavedNow is why the thread's newest work isn't stored ("" = it is, or a save of it runs at the moment).
func notSavedNow(row db.CloudThreadSyncRow) string {
	why := row.HandoffSummary.NotNewest
	if row.Mode == "folder" {
		why = row.ChangesetSummary.NotNewest
	}
	if why == cloudsync.AllUndone || (why == cloudsync.NotFinished && time.Since(row.UpdatedAt) < 2*time.Minute) {
		return ""
	}
	return why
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

		if format == "patch" {
			serveSpooled("text/x-diff; charset=utf-8", "patch", "patch_failed", "failed to build patch", func(dst *os.File) error {
				return cloudsync.Patch(dst, origRC, chgRC, limits)
			})
			return
		}
		serveSpooled("application/zip", "zip", "zip_failed", "failed to build changes archive", func(dst *os.File) error {
			return cloudsync.Zip(dst, origRC, chgRC, limits)
		})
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
		if format == "patch" {
			serveSpooled("text/x-diff; charset=utf-8", "patch", "blob_read_failed", "failed to read patch", func(dst *os.File) error {
				_, copyErr := io.Copy(dst, io.LimitReader(rc, limits.WireLimit()))
				return copyErr
			})
			return
		}
		serveSpooled("application/zip", "zip", "zip_failed", "failed to create zip", func(dst *os.File) error {
			zw := zip.NewWriter(dst)
			f, err := zw.Create("changes.patch")
			if err != nil {
				_ = zw.Close()
				return err
			}
			if _, err := io.Copy(f, io.LimitReader(rc, limits.WireLimit())); err != nil {
				_ = zw.Close()
				return err
			}
			return zw.Close()
		})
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
	res, applied, err := s.coordinator.ApplyCloudChangesToDevice(r.Context(), th, s.callerUserID(r), th.TargetID, s.returnFolder(r.Context(), th))
	if err != nil {
		writeError(w, http.StatusBadRequest, "apply_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied": applied,
		"result":  applyResult(res, true), // whoever brings it to their own device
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
		Skipped: s.Skipped[:min(len(s.Skipped), protocol.MaxCloudFileNames)], SkippedCount: len(s.Skipped),
		Over: s.Over,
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
				log.Printf("cloud sync: delete expired blob %s: %s", k, errkind.Of(derr))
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
				log.Printf("cloud sync: retention sweep error: %s", errkind.Of(err))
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
