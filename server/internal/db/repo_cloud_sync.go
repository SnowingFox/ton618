package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DefaultCloudSyncRetention is how long folder copies and thread change sets stay in the server
// blob store after last use (7 days, matching git snapshots).
const DefaultCloudSyncRetention = 7 * 24 * time.Hour

var _ cloudsync.UploadStore = (*DB)(nil)

// --- Resumable 16 MB chunked upload sessions (cloud_sync_uploads) ---

const uploadSelectCols = `id, workspace_id, COALESCE(project_id, ''), COALESCE(thread_id, ''), user_id,
	kind, folder_key, manifest_hash, part_size, total_bytes, part_count, parts, status,
	blob_key, archive_sha256, summary, created_at, updated_at, expires_at`

func scanUploadSession(row pgx.Row) (cloudsync.UploadSession, error) {
	var s cloudsync.UploadSession
	var partsRaw, summaryRaw []byte
	err := row.Scan(
		&s.ID, &s.WorkspaceID, &s.ProjectID, &s.ThreadID, &s.UserID,
		&s.Kind, &s.FolderKey, &s.ManifestHash, &s.PartSize, &s.TotalBytes, &s.PartCount,
		&partsRaw, &s.Status, &s.BlobKey, &s.ArchiveSHA256, &summaryRaw,
		&s.CreatedAt, &s.UpdatedAt, &s.ExpiresAt,
	)
	if err != nil {
		return cloudsync.UploadSession{}, mapNotFound(err)
	}
	if len(partsRaw) > 0 {
		_ = json.Unmarshal(partsRaw, &s.Parts)
	}
	if s.Parts == nil {
		s.Parts = []cloudsync.PartRecord{}
	}
	if len(summaryRaw) > 0 {
		_ = json.Unmarshal(summaryRaw, &s.Summary)
	}
	return s, nil
}

func (d *DB) FindActiveUpload(ctx context.Context, key cloudsync.UploadResumeKey) (*cloudsync.UploadSession, error) {
	if strings.TrimSpace(key.ManifestHash) == "" {
		return nil, nil
	}
	s, err := scanUploadSession(d.pool.QueryRow(ctx, `
		SELECT `+uploadSelectCols+`
		FROM cloud_sync_uploads
		WHERE status = 'uploading'
		  AND workspace_id = $1
		  AND COALESCE(project_id, '') = $2
		  AND folder_key = $3
		  AND user_id = $4
		  AND kind = $5
		  AND manifest_hash = $6
		  AND total_bytes = $7
		  AND part_size = $8
		  AND expires_at > NOW()
		ORDER BY created_at DESC
		LIMIT 1
	`, key.WorkspaceID, key.ProjectID, key.FolderKey, key.UserID, key.Kind, key.ManifestHash, key.TotalBytes, key.PartSize))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (d *DB) CreateUpload(ctx context.Context, s cloudsync.UploadSession) (cloudsync.UploadSession, error) {
	if s.ID == "" {
		s.ID = "csu_" + uuid.NewString()
	}
	partsJSON, _ := json.Marshal(s.Parts)
	if len(partsJSON) == 0 || string(partsJSON) == "null" {
		partsJSON = []byte("[]")
	}
	summaryJSON, _ := json.Marshal(s.Summary)
	return scanUploadSession(d.pool.QueryRow(ctx, `
		INSERT INTO cloud_sync_uploads (
			id, workspace_id, project_id, thread_id, user_id, kind, folder_key, manifest_hash,
			part_size, total_bytes, part_count, parts, status, blob_key, archive_sha256, summary,
			created_at, updated_at, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		RETURNING `+uploadSelectCols+`
	`, s.ID, s.WorkspaceID, nullableString(s.ProjectID), nullableString(s.ThreadID), s.UserID,
		s.Kind, s.FolderKey, s.ManifestHash, s.PartSize, s.TotalBytes, s.PartCount,
		partsJSON, s.Status, s.BlobKey, s.ArchiveSHA256, summaryJSON,
		s.CreatedAt.UTC(), s.UpdatedAt.UTC(), s.ExpiresAt.UTC()))
}

func (d *DB) GetUpload(ctx context.Context, id string) (cloudsync.UploadSession, error) {
	return scanUploadSession(d.pool.QueryRow(ctx, `
		SELECT `+uploadSelectCols+` FROM cloud_sync_uploads WHERE id = $1
	`, id))
}

func (d *DB) RecordUploadPart(ctx context.Context, uploadID string, part cloudsync.PartRecord) (cloudsync.UploadSession, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return cloudsync.UploadSession{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var partsRaw []byte
	var status string
	if err := tx.QueryRow(ctx, `SELECT parts, status FROM cloud_sync_uploads WHERE id = $1 FOR UPDATE`, uploadID).Scan(&partsRaw, &status); err != nil {
		return cloudsync.UploadSession{}, mapNotFound(err)
	}
	if status != "uploading" {
		return cloudsync.UploadSession{}, fmt.Errorf("upload %s is %s", uploadID, status)
	}
	var parts []cloudsync.PartRecord
	if len(partsRaw) > 0 {
		_ = json.Unmarshal(partsRaw, &parts)
	}
	replaced := false
	for i := range parts {
		if parts[i].Index == part.Index {
			parts[i] = part
			replaced = true
			break
		}
	}
	if !replaced {
		parts = append(parts, part)
		sort.Slice(parts, func(i, j int) bool { return parts[i].Index < parts[j].Index })
	}
	nextRaw, err := json.Marshal(parts)
	if err != nil {
		return cloudsync.UploadSession{}, err
	}
	updated, err := scanUploadSession(tx.QueryRow(ctx, `
		UPDATE cloud_sync_uploads
		SET parts = $2, updated_at = NOW()
		WHERE id = $1
		RETURNING `+uploadSelectCols+`
	`, uploadID, nextRaw))
	if err != nil {
		return cloudsync.UploadSession{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return cloudsync.UploadSession{}, err
	}
	return updated, nil
}

func (d *DB) CompleteUpload(ctx context.Context, uploadID, blobKey, archiveSHA256 string) (cloudsync.UploadSession, error) {
	return scanUploadSession(d.pool.QueryRow(ctx, `
		UPDATE cloud_sync_uploads
		SET status = 'complete', blob_key = $2, archive_sha256 = $3, parts = '[]'::jsonb, updated_at = NOW()
		WHERE id = $1
		RETURNING `+uploadSelectCols+`
	`, uploadID, blobKey, archiveSHA256))
}

func (d *DB) FailUpload(ctx context.Context, uploadID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sync_uploads SET status = 'failed', updated_at = NOW() WHERE id = $1`, uploadID)
	return err
}

// --- Server-retained latest folder copies (cloud_folder_copies, 7-day TTL) ---

// CloudFolderCopyRow is the latest retained folder archive per (workspace, project, folder, owner).
type CloudFolderCopyRow struct {
	ID               string
	WorkspaceID      string
	ProjectID        string
	FolderKey        string
	FolderName       string
	OwnerUserID      string
	ThreadID         string
	SourceTargetID   string
	SourceDeviceName string
	SourcePath       string
	ManifestHash     string
	BlobKey          string
	ArchiveSHA256    string
	ArchiveBytes     int64
	Summary          cloudsync.Summary
	CreatedAt        time.Time
	LastUsedAt       time.Time
	ExpiresAt        time.Time
}

const folderCopySelectCols = `id, workspace_id, project_id, folder_key, folder_name, owner_user_id,
	COALESCE(thread_id, ''), source_target_id, source_device_name, source_path,
	manifest_hash, blob_key, archive_sha256, archive_bytes, summary, created_at, last_used_at, expires_at`

func scanCloudFolderCopy(row pgx.Row) (CloudFolderCopyRow, error) {
	var r CloudFolderCopyRow
	var summaryRaw []byte
	err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.ProjectID, &r.FolderKey, &r.FolderName, &r.OwnerUserID,
		&r.ThreadID, &r.SourceTargetID, &r.SourceDeviceName, &r.SourcePath,
		&r.ManifestHash, &r.BlobKey, &r.ArchiveSHA256, &r.ArchiveBytes, &summaryRaw,
		&r.CreatedAt, &r.LastUsedAt, &r.ExpiresAt,
	)
	if err != nil {
		return CloudFolderCopyRow{}, mapNotFound(err)
	}
	if len(summaryRaw) > 0 {
		_ = json.Unmarshal(summaryRaw, &r.Summary)
	}
	return r, nil
}

// UpsertCloudFolderCopy replaces the latest copy for (workspace, project, folder_key, owner)
// and returns the saved row plus the previous blob key (if replaced, so caller may GC it when unreferenced).
func (d *DB) UpsertCloudFolderCopy(ctx context.Context, r CloudFolderCopyRow) (CloudFolderCopyRow, string, error) {
	if r.ID == "" {
		r.ID = "cfc_" + uuid.NewString()
	}
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	if r.LastUsedAt.IsZero() {
		r.LastUsedAt = now
	}
	if r.ExpiresAt.IsZero() {
		r.ExpiresAt = now.Add(DefaultCloudSyncRetention)
	}
	var prevBlob string
	_ = d.pool.QueryRow(ctx, `
		SELECT blob_key FROM cloud_folder_copies
		WHERE workspace_id = $1 AND project_id = $2 AND folder_key = $3 AND owner_user_id = $4
	`, r.WorkspaceID, r.ProjectID, r.FolderKey, r.OwnerUserID).Scan(&prevBlob)

	summaryRaw, _ := json.Marshal(r.Summary)
	saved, err := scanCloudFolderCopy(d.pool.QueryRow(ctx, `
		INSERT INTO cloud_folder_copies (
			id, workspace_id, project_id, folder_key, folder_name, owner_user_id, thread_id,
			source_target_id, source_device_name, source_path, manifest_hash, blob_key,
			archive_sha256, archive_bytes, summary, created_at, last_used_at, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		ON CONFLICT (workspace_id, project_id, folder_key, owner_user_id) DO UPDATE SET
			folder_name = EXCLUDED.folder_name,
			thread_id = EXCLUDED.thread_id,
			source_target_id = EXCLUDED.source_target_id,
			source_device_name = EXCLUDED.source_device_name,
			source_path = EXCLUDED.source_path,
			manifest_hash = EXCLUDED.manifest_hash,
			blob_key = EXCLUDED.blob_key,
			archive_sha256 = EXCLUDED.archive_sha256,
			archive_bytes = EXCLUDED.archive_bytes,
			summary = EXCLUDED.summary,
			created_at = EXCLUDED.created_at,
			last_used_at = EXCLUDED.last_used_at,
			expires_at = EXCLUDED.expires_at
		RETURNING `+folderCopySelectCols+`
	`, r.ID, r.WorkspaceID, r.ProjectID, r.FolderKey, r.FolderName, r.OwnerUserID, nullableString(r.ThreadID),
		r.SourceTargetID, r.SourceDeviceName, r.SourcePath, r.ManifestHash, r.BlobKey,
		r.ArchiveSHA256, r.ArchiveBytes, summaryRaw, r.CreatedAt.UTC(), r.LastUsedAt.UTC(), r.ExpiresAt.UTC()))
	if err != nil {
		return CloudFolderCopyRow{}, "", err
	}
	if prevBlob == saved.BlobKey {
		prevBlob = ""
	}
	return saved, prevBlob, nil
}

// GetCloudFolderCopy returns the latest non-expired folder copy for (workspace, project, folder, owner).
func (d *DB) GetCloudFolderCopy(ctx context.Context, workspaceID, projectID, folderKey, ownerUserID string) (CloudFolderCopyRow, error) {
	return scanCloudFolderCopy(d.pool.QueryRow(ctx, `
		SELECT `+folderCopySelectCols+`
		FROM cloud_folder_copies
		WHERE workspace_id = $1 AND project_id = $2 AND folder_key = $3 AND owner_user_id = $4
		  AND expires_at > NOW()
	`, workspaceID, projectID, folderKey, ownerUserID))
}

// TouchCloudFolderCopy refreshes last_used_at and extends expires_at by ttl.
func (d *DB) TouchCloudFolderCopy(ctx context.Context, id string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = DefaultCloudSyncRetention
	}
	now := time.Now().UTC()
	_, err := d.pool.Exec(ctx, `
		UPDATE cloud_folder_copies
		SET last_used_at = $2, expires_at = $3
		WHERE id = $1
	`, id, now, now.Add(ttl))
	return err
}

// ListCloudFolderCopiesByProject returns non-expired folder copies of a project visible to ownerUserID
// (empty ownerUserID matches local-mode copies only).
func (d *DB) ListCloudFolderCopiesByProject(ctx context.Context, workspaceID, projectID, ownerUserID string) ([]CloudFolderCopyRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+folderCopySelectCols+`
		FROM cloud_folder_copies
		WHERE workspace_id = $1 AND project_id = $2 AND owner_user_id = $3 AND expires_at > NOW()
		ORDER BY last_used_at DESC
	`, workspaceID, projectID, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudFolderCopyRow
	for rows.Next() {
		r, err := scanCloudFolderCopy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- Per-thread sync state (cloud_thread_sync) ---

// CloudThreadSyncRow tracks one thread's explicit device->cloud handoff, active folder baseline,
// git-imported flag, and latest cloud change set for Continue on device / Download changes.
type CloudThreadSyncRow struct {
	ThreadID                string
	WorkspaceID             string
	ProjectID               string
	Mode                    string // "" | "folder" | "git_overlay"
	GitImported             bool
	HandoffPending          bool
	HandoffRequestedBy      string
	HandoffSourceTargetID   string
	HandoffSourceDeviceName string
	HandoffSourcePath       string
	HandoffSourceBranch     string
	HandoffBlobKey          string
	HandoffSHA256           string
	HandoffSummary          cloudsync.Summary
	HandoffAt               *time.Time
	FolderCopyID            string
	FolderName              string
	BaseBlobKey             string
	BaseSHA256              string
	BaseSummary             cloudsync.Summary
	BaseUploadedAt          *time.Time
	BaseSourceTargetID      string
	BaseSourceDeviceName    string
	BaseSourcePath          string
	ChangesetBlobKey        string
	ChangesetSHA256         string
	ChangesetBytes          int64
	ChangesetSummary        cloudsync.Summary
	ChangesetAt             *time.Time
	ChangesetAppliedAt      *time.Time
	ChangesetApplyResult    *protocol.CloudApplyResult
	PendingReturnTargetID   string
	UpdatedAt               time.Time
	ExpiresAt               *time.Time
	// Files under the sandbox's workspace outside the project checkout (TON-362). Read-only
	// here: UpsertCloudThreadSync never writes them, SaveCloudWorkspace does.
	WorkspaceBlobKey string
	WorkspaceSHA256  string
	WorkspaceBytes   int64
	WorkspaceSummary cloudsync.Summary
	WorkspaceAt      *time.Time
}

const threadSyncSelectCols = `thread_id, workspace_id, COALESCE(project_id, ''), mode, git_imported,
	handoff_pending, handoff_requested_by, handoff_source_target_id, handoff_source_device_name,
	handoff_source_path, handoff_source_branch, handoff_blob_key, handoff_sha256, handoff_summary, handoff_at,
	folder_copy_id, folder_name, base_blob_key, base_sha256, base_summary, base_uploaded_at,
	base_source_target_id, base_source_device_name, base_source_path,
	changeset_blob_key, changeset_sha256, changeset_bytes, changeset_summary, changeset_at,
	changeset_applied_at, changeset_apply_result, pending_return_target_id, updated_at, expires_at,
	workspace_blob_key, workspace_sha256, workspace_bytes, workspace_summary, workspace_at`

func scanCloudThreadSync(row pgx.Row) (CloudThreadSyncRow, error) {
	var r CloudThreadSyncRow
	var hSumRaw, bSumRaw, cSumRaw, applyRaw, wSumRaw []byte
	err := row.Scan(
		&r.ThreadID, &r.WorkspaceID, &r.ProjectID, &r.Mode, &r.GitImported,
		&r.HandoffPending, &r.HandoffRequestedBy, &r.HandoffSourceTargetID, &r.HandoffSourceDeviceName,
		&r.HandoffSourcePath, &r.HandoffSourceBranch, &r.HandoffBlobKey, &r.HandoffSHA256, &hSumRaw, &r.HandoffAt,
		&r.FolderCopyID, &r.FolderName, &r.BaseBlobKey, &r.BaseSHA256, &bSumRaw, &r.BaseUploadedAt,
		&r.BaseSourceTargetID, &r.BaseSourceDeviceName, &r.BaseSourcePath,
		&r.ChangesetBlobKey, &r.ChangesetSHA256, &r.ChangesetBytes, &cSumRaw, &r.ChangesetAt,
		&r.ChangesetAppliedAt, &applyRaw, &r.PendingReturnTargetID, &r.UpdatedAt, &r.ExpiresAt,
		&r.WorkspaceBlobKey, &r.WorkspaceSHA256, &r.WorkspaceBytes, &wSumRaw, &r.WorkspaceAt,
	)
	if err != nil {
		return CloudThreadSyncRow{}, mapNotFound(err)
	}
	if len(hSumRaw) > 0 {
		_ = json.Unmarshal(hSumRaw, &r.HandoffSummary)
	}
	if len(bSumRaw) > 0 {
		_ = json.Unmarshal(bSumRaw, &r.BaseSummary)
	}
	if len(cSumRaw) > 0 {
		_ = json.Unmarshal(cSumRaw, &r.ChangesetSummary)
	}
	if len(wSumRaw) > 0 {
		_ = json.Unmarshal(wSumRaw, &r.WorkspaceSummary)
	}
	if len(applyRaw) > 0 && string(applyRaw) != "{}" && string(applyRaw) != "null" {
		var ar protocol.CloudApplyResult
		if json.Unmarshal(applyRaw, &ar) == nil && (ar.AppliedAt != "" || ar.Files > 0 || len(ar.Conflicts) > 0) {
			r.ChangesetApplyResult = &ar
		}
	}
	return r, nil
}

func (d *DB) GetCloudThreadSync(ctx context.Context, threadID string) (CloudThreadSyncRow, error) {
	return scanCloudThreadSync(d.pool.QueryRow(ctx, `
		SELECT `+threadSyncSelectCols+` FROM cloud_thread_sync WHERE thread_id = $1
	`, threadID))
}

func (d *DB) UpsertCloudThreadSync(ctx context.Context, r CloudThreadSyncRow) (CloudThreadSyncRow, error) {
	hSum, _ := json.Marshal(r.HandoffSummary)
	bSum, _ := json.Marshal(r.BaseSummary)
	cSum, _ := json.Marshal(r.ChangesetSummary)
	applyRaw := []byte("{}")
	if r.ChangesetApplyResult != nil {
		if b, err := json.Marshal(r.ChangesetApplyResult); err == nil {
			applyRaw = b
		}
	}
	return scanCloudThreadSync(d.pool.QueryRow(ctx, `
		INSERT INTO cloud_thread_sync (
			thread_id, workspace_id, project_id, mode, git_imported,
			handoff_pending, handoff_requested_by, handoff_source_target_id, handoff_source_device_name,
			handoff_source_path, handoff_source_branch, handoff_blob_key, handoff_sha256, handoff_summary, handoff_at,
			folder_copy_id, folder_name, base_blob_key, base_sha256, base_summary, base_uploaded_at,
			base_source_target_id, base_source_device_name, base_source_path,
			changeset_blob_key, changeset_sha256, changeset_bytes, changeset_summary, changeset_at,
			changeset_applied_at, changeset_apply_result, pending_return_target_id, updated_at, expires_at
		) VALUES (
			$1,$2,$3,$4,$5,
			$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,
			$16,$17,$18,$19,$20,$21,$22,$23,$24,
			$25,$26,$27,$28,$29,$30,$31,$32,NOW(),$33
		)
		ON CONFLICT (thread_id) DO UPDATE SET
			project_id = EXCLUDED.project_id,
			mode = EXCLUDED.mode,
			git_imported = EXCLUDED.git_imported,
			handoff_pending = EXCLUDED.handoff_pending,
			handoff_requested_by = EXCLUDED.handoff_requested_by,
			handoff_source_target_id = EXCLUDED.handoff_source_target_id,
			handoff_source_device_name = EXCLUDED.handoff_source_device_name,
			handoff_source_path = EXCLUDED.handoff_source_path,
			handoff_source_branch = EXCLUDED.handoff_source_branch,
			handoff_blob_key = EXCLUDED.handoff_blob_key,
			handoff_sha256 = EXCLUDED.handoff_sha256,
			handoff_summary = EXCLUDED.handoff_summary,
			handoff_at = EXCLUDED.handoff_at,
			folder_copy_id = EXCLUDED.folder_copy_id,
			folder_name = EXCLUDED.folder_name,
			base_blob_key = EXCLUDED.base_blob_key,
			base_sha256 = EXCLUDED.base_sha256,
			base_summary = EXCLUDED.base_summary,
			base_uploaded_at = EXCLUDED.base_uploaded_at,
			base_source_target_id = EXCLUDED.base_source_target_id,
			base_source_device_name = EXCLUDED.base_source_device_name,
			base_source_path = EXCLUDED.base_source_path,
			changeset_blob_key = EXCLUDED.changeset_blob_key,
			changeset_sha256 = EXCLUDED.changeset_sha256,
			changeset_bytes = EXCLUDED.changeset_bytes,
			changeset_summary = EXCLUDED.changeset_summary,
			changeset_at = EXCLUDED.changeset_at,
			changeset_applied_at = EXCLUDED.changeset_applied_at,
			changeset_apply_result = EXCLUDED.changeset_apply_result,
			pending_return_target_id = EXCLUDED.pending_return_target_id,
			updated_at = NOW(),
			expires_at = EXCLUDED.expires_at
		RETURNING `+threadSyncSelectCols+`
	`, r.ThreadID, r.WorkspaceID, nullableString(r.ProjectID), r.Mode, r.GitImported,
		r.HandoffPending, r.HandoffRequestedBy, r.HandoffSourceTargetID, r.HandoffSourceDeviceName,
		r.HandoffSourcePath, r.HandoffSourceBranch, r.HandoffBlobKey, r.HandoffSHA256, hSum, r.HandoffAt,
		r.FolderCopyID, r.FolderName, r.BaseBlobKey, r.BaseSHA256, bSum, r.BaseUploadedAt,
		r.BaseSourceTargetID, r.BaseSourceDeviceName, r.BaseSourcePath,
		r.ChangesetBlobKey, r.ChangesetSHA256, r.ChangesetBytes, cSum, r.ChangesetAt,
		r.ChangesetAppliedAt, applyRaw, r.PendingReturnTargetID, r.ExpiresAt))
}

// CloudWorkspaceSave is what SaveCloudWorkspace stores: the files under a sandbox's workspace
// that are outside the project checkout. An empty BlobKey records that there are none left.
type CloudWorkspaceSave struct {
	ThreadID, WorkspaceID, ProjectID string
	BlobKey, SHA256                  string
	Bytes                            int64
	Summary                          cloudsync.Summary
	At                               time.Time
	ExpiresAt                        time.Time
}

// SaveCloudWorkspace writes only the workspace columns (and the shared expiry) of a thread's sync
// row, so it never races a concurrent write of the folder or git state next to it.
func (d *DB) SaveCloudWorkspace(ctx context.Context, w CloudWorkspaceSave) (CloudThreadSyncRow, error) {
	sum, err := json.Marshal(w.Summary)
	if err != nil {
		return CloudThreadSyncRow{}, err
	}
	return scanCloudThreadSync(d.pool.QueryRow(ctx, `
		INSERT INTO cloud_thread_sync (thread_id, workspace_id, project_id, workspace_blob_key, workspace_sha256,
			workspace_bytes, workspace_summary, workspace_at, updated_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NOW(),$9)
		ON CONFLICT (thread_id) DO UPDATE SET
			workspace_blob_key = EXCLUDED.workspace_blob_key,
			workspace_sha256 = EXCLUDED.workspace_sha256,
			workspace_bytes = EXCLUDED.workspace_bytes,
			workspace_summary = EXCLUDED.workspace_summary,
			workspace_at = EXCLUDED.workspace_at,
			updated_at = NOW(),
			expires_at = GREATEST(cloud_thread_sync.expires_at, EXCLUDED.expires_at)
		RETURNING `+threadSyncSelectCols, w.ThreadID, w.WorkspaceID, nullableString(w.ProjectID), w.BlobKey, w.SHA256,
		w.Bytes, sum, w.At.UTC(), w.ExpiresAt.UTC()))
}

// TouchCloudThreadSync keeps a thread's saved files for ttl from now (they were just restored).
func (d *DB) TouchCloudThreadSync(ctx context.Context, threadID string, ttl time.Duration) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_thread_sync SET expires_at = GREATEST(expires_at, $2), updated_at = NOW()
		WHERE thread_id = $1 AND expires_at IS NOT NULL`, threadID, time.Now().UTC().Add(ttl))
	return err
}

// --- Retention sweep (7-day expiry & orphan blob GC) ---

// DeleteExpiredCloudSync deletes expired folder copies, upload sessions, and clears expired
// thread sync blob references at or before cutoff. Caller then deletes unreferenced blobs from
// blobstore using ActiveCloudSyncBlobKeys.
func (d *DB) DeleteExpiredCloudSync(ctx context.Context, cutoff time.Time) (copies, uploads, threads int, err error) {
	cutoff = cutoff.UTC()
	tag, err := d.pool.Exec(ctx, `DELETE FROM cloud_folder_copies WHERE expires_at <= $1`, cutoff)
	if err != nil {
		return 0, 0, 0, err
	}
	copies = int(tag.RowsAffected())

	tag, err = d.pool.Exec(ctx, `DELETE FROM cloud_sync_uploads WHERE expires_at <= $1`, cutoff)
	if err != nil {
		return copies, 0, 0, err
	}
	uploads = int(tag.RowsAffected())

	tag, err = d.pool.Exec(ctx, `
		UPDATE cloud_thread_sync
		SET handoff_blob_key = '', handoff_sha256 = '',
		    base_blob_key = '', base_sha256 = '',
		    changeset_blob_key = '', changeset_sha256 = '', changeset_bytes = 0,
		    workspace_blob_key = '', workspace_sha256 = '', workspace_bytes = 0,
		    expires_at = NULL, updated_at = NOW()
		WHERE expires_at IS NOT NULL AND expires_at <= $1
	`, cutoff)
	if err != nil {
		return copies, uploads, 0, err
	}
	threads = int(tag.RowsAffected())
	return copies, uploads, threads, nil
}

