package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DriveOwnerUploadParams describes an auto-saved owner paste/upload written into a captain's
// `owner/YYYY-MM-DD/<name>` folder while reusing an existing content-addressed blob key (TON-239).
type DriveOwnerUploadParams struct {
	WorkspaceID string
	CaptainID   string
	// CandidatePaths are ordered canonical Drive paths (e.g. "owner/2026-12-20/shot.png",
	// "owner/2026-12-20/shot-2.png", ...) tried in order when a different file already occupies
	// the first path.
	CandidatePaths []string
	SHA256         string
	BlobKey        string
	SizeBytes      int64
	MimeType       string
	Author         DriveAuthor
	Note           string
	// WorkspaceQuotaBytes, when > 0, enforces the deduplicated workspace Drive quota atomically.
	WorkspaceQuotaBytes int64
	// EnsureBlob, when non-nil, runs inside the per-blob advisory lock (before acquiring workspace
	// quota or per-captain locks) with existingRefs equal to committed DB rows pinning BlobKey.
	EnsureBlob func(ctx context.Context, existingRefs int64) error
}

// FindDriveOwnerEntryBySHA256 looks up an existing deduplicated file under `owner/` for captainID
// so callers can skip object storage I/O and advisory locks when the content is already present.
func (d *DB) FindDriveOwnerEntryBySHA256(ctx context.Context, captainID, sha256Hex string) (protocol.DriveEntry, bool, error) {
	entry, err := scanDriveEntry(d.pool.QueryRow(ctx, `
		SELECT `+driveEntryColumns+`
		FROM drive_entries
		WHERE captain_id = $1 AND kind = 'file' AND sha256 = $2 AND path LIKE 'owner/%'
		ORDER BY created_at ASC, path ASC
		LIMIT 1
	`, captainID, sha256Hex))
	if errors.Is(err, ErrNotFound) {
		return protocol.DriveEntry{}, false, nil
	}
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}
	return entry, true, nil
}

// UpsertDriveOwnerUpload saves an owner attachment into a captain's `owner/` Drive folder:
//   - deduplicates by sha256 across all existing files under `owner/` in captainID (returns
//     deduped=true with the existing entry without touching storage or creating a duplicate);
//   - otherwise picks the first unoccupied path from CandidatePaths, creates parent folders, and
//     inserts drive_entries + drive_entry_versions referencing BlobKey directly (zero byte copy).
func (d *DB) UpsertDriveOwnerUpload(ctx context.Context, in DriveOwnerUploadParams) (protocol.DriveEntry, bool, error) {
	if strings.TrimSpace(in.CaptainID) == "" || strings.TrimSpace(in.WorkspaceID) == "" {
		return protocol.DriveEntry{}, false, fmt.Errorf("%w: workspace and captain are required", ErrDriveInvalidPath)
	}
	if strings.TrimSpace(in.SHA256) == "" || strings.TrimSpace(in.BlobKey) == "" {
		return protocol.DriveEntry{}, false, fmt.Errorf("%w: sha256 and blob key are required", ErrDriveInvalidPath)
	}
	if len(in.CandidatePaths) == 0 {
		return protocol.DriveEntry{}, false, fmt.Errorf("%w: candidate path is required", ErrDriveInvalidPath)
	}
	for _, cand := range in.CandidatePaths {
		if err := validateDrivePath(cand); err != nil {
			return protocol.DriveEntry{}, false, err
		}
	}
	if in.Author.Kind == "" {
		in.Author.Kind = "user"
	}
	if in.MimeType == "" {
		in.MimeType = "application/octet-stream"
	}
	now := time.Now().UTC()

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Lock order matches UpsertDriveFile: blob -> quota -> owner_upload -> rows.
	// Verify blob presence while holding ONLY the per-blob lock (before acquiring workspace-wide
	// quota or captain advisory locks) so even a rare concurrent-GC miss never blocks unrelated
	// uploads in the workspace or captain (TON-266).
	if err := lockBlobKeyTx(ctx, tx, in.BlobKey); err != nil {
		return protocol.DriveEntry{}, false, err
	}
	if in.EnsureBlob != nil {
		attRefs, driveRefs, err := countSharedBlobRefsTx(ctx, tx, in.BlobKey)
		if err != nil {
			return protocol.DriveEntry{}, false, err
		}
		if err := in.EnsureBlob(ctx, attRefs+driveRefs); err != nil {
			return protocol.DriveEntry{}, false, err
		}
	}
	if in.WorkspaceQuotaBytes > 0 && in.SizeBytes > 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:drive_quota:' || $1))`, in.WorkspaceID); err != nil {
			return protocol.DriveEntry{}, false, fmt.Errorf("lock drive quota: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:drive_owner_upload:' || $1))`, in.CaptainID); err != nil {
		return protocol.DriveEntry{}, false, fmt.Errorf("lock drive owner upload: %w", err)
	}

	// 1. Dedupe by sha256 across all existing files under `owner/` in this captain's Drive.
	existing, err := scanDriveEntry(tx.QueryRow(ctx, `
		SELECT `+driveEntryColumns+`
		FROM drive_entries
		WHERE captain_id = $1 AND kind = 'file' AND sha256 = $2 AND path LIKE 'owner/%'
		ORDER BY created_at ASC, path ASC
		LIMIT 1
	`, in.CaptainID, in.SHA256))
	if err == nil {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return protocol.DriveEntry{}, false, commitErr
		}
		return existing, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return protocol.DriveEntry{}, false, err
	}

	// 2. Enforce deduplicated workspace Drive quota inside the workspace quota lock.
	if in.WorkspaceQuotaBytes > 0 && in.SizeBytes > 0 {
		var alreadyHeld bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM drive_entry_versions WHERE workspace_id = $1 AND sha256 = $2
			)
		`, in.WorkspaceID, in.SHA256).Scan(&alreadyHeld); err != nil {
			return protocol.DriveEntry{}, false, err
		}
		if !alreadyHeld {
			var used int64
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(size_bytes), 0)
				FROM (
					SELECT DISTINCT ON (sha256) sha256, size_bytes
					FROM drive_entry_versions
					WHERE workspace_id = $1 AND sha256 <> ''
					ORDER BY sha256, size_bytes DESC
				) dedup
			`, in.WorkspaceID).Scan(&used); err != nil {
				return protocol.DriveEntry{}, false, err
			}
			if used+in.SizeBytes > in.WorkspaceQuotaBytes {
				return protocol.DriveEntry{}, false, fmt.Errorf("%w: %d + %d exceeds %d bytes", ErrDriveQuotaExceeded, used, in.SizeBytes, in.WorkspaceQuotaBytes)
			}
		}
	}

	// 4. Pick the first unoccupied candidate path so distinct files with the same name never clobber.
	chosenPath := ""
	for _, cand := range in.CandidatePaths {
		var existingID string
		qErr := tx.QueryRow(ctx, `SELECT id FROM drive_entries WHERE captain_id = $1 AND path = $2`, in.CaptainID, cand).Scan(&existingID)
		if errors.Is(qErr, pgx.ErrNoRows) {
			chosenPath = cand
			break
		}
		if qErr != nil {
			return protocol.DriveEntry{}, false, qErr
		}
	}
	if chosenPath == "" {
		// All deterministic candidates collided; add a short random suffix under the same folder.
		parent, _ := driveParentAndName(in.CandidatePaths[0])
		shaPart := in.SHA256
		if len(shaPart) > 8 {
			shaPart = shaPart[:8]
		}
		chosenPath = parent + "/" + uuid.NewString()[:8] + "-" + shaPart
		if err := validateDrivePath(chosenPath); err != nil {
			return protocol.DriveEntry{}, false, err
		}
	}

	if err := ensureDriveAncestorsTx(ctx, tx, in.WorkspaceID, protocol.DriveScopeCaptain, in.CaptainID, chosenPath, in.Author, now); err != nil {
		return protocol.DriveEntry{}, false, err
	}

	parent, name := driveParentAndName(chosenPath)
	entryID := "drv-" + uuid.NewString()
	saved, err := scanDriveEntry(tx.QueryRow(ctx, `
		INSERT INTO drive_entries (
			id, workspace_id, scope, captain_id, path, parent_path, name, kind,
			sha256, blob_key, size_bytes, mime_type, version,
			author_kind, author_id, author_name, thread_id, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, 'file',
			$8, $9, $10, $11, 1,
			$12, $13, $14, $15, $16, $16
		)
		RETURNING `+driveEntryColumns,
		entryID, in.WorkspaceID, string(protocol.DriveScopeCaptain), in.CaptainID, chosenPath, parent, name,
		in.SHA256, in.BlobKey, in.SizeBytes, in.MimeType,
		in.Author.Kind, in.Author.ID, in.Author.Name, in.Author.ThreadID, now))
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO drive_entry_versions (
			id, entry_id, workspace_id, captain_id, version,
			sha256, blob_key, size_bytes, mime_type,
			author_kind, author_id, author_name, thread_id, note, created_at
		) VALUES ($1, $2, $3, $4, 1, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	`, "drvv-"+uuid.NewString(), saved.ID, saved.WorkspaceID, saved.CaptainID,
		saved.SHA256, saved.BlobKey, saved.SizeBytes, saved.MimeType,
		in.Author.Kind, in.Author.ID, in.Author.Name, in.Author.ThreadID, strings.TrimSpace(in.Note), now)
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.DriveEntry{}, false, err
	}
	return saved, false, nil
}
