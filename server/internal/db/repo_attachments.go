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

// ErrAttachmentInUse is returned when attempting to delete an attachment already bound to a thread.
var ErrAttachmentInUse = errors.New("attachment is already attached to a thread")

func scanUploadedAttachment(row pgx.Row) (protocol.UploadedAttachment, error) {
	var (
		out        protocol.UploadedAttachment
		threadID   *string
		attachedAt *time.Time
		createdAt  time.Time
	)
	err := row.Scan(
		&out.ID,
		&out.WorkspaceID,
		&out.UserID,
		&out.BlobKey,
		&out.Filename,
		&out.MimeType,
		&out.SizeBytes,
		&out.SHA256,
		&threadID,
		&attachedAt,
		&createdAt,
	)
	if err != nil {
		return protocol.UploadedAttachment{}, mapNotFound(err)
	}
	if threadID != nil {
		out.ThreadID = *threadID
	}
	if attachedAt != nil {
		out.AttachedAt = attachedAt.UTC().Format(time.RFC3339Nano)
	}
	out.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	return out, nil
}

// CreateUploadedAttachment inserts a blob-backed uploaded attachment metadata record.
func (d *DB) CreateUploadedAttachment(ctx context.Context, att protocol.UploadedAttachment) (protocol.UploadedAttachment, error) {
	if strings.TrimSpace(att.ID) == "" {
		att.ID = "att-" + uuid.NewString()
	}
	if strings.TrimSpace(att.WorkspaceID) == "" {
		att.WorkspaceID = DefaultWorkspaceID
	}
	if strings.TrimSpace(att.MimeType) == "" {
		att.MimeType = "application/octet-stream"
	}
	var threadID *string
	if strings.TrimSpace(att.ThreadID) != "" {
		t := strings.TrimSpace(att.ThreadID)
		threadID = &t
	}
	var attachedAt *time.Time
	if strings.TrimSpace(att.AttachedAt) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, att.AttachedAt); err == nil {
			u := parsed.UTC()
			attachedAt = &u
		}
	}
	createdAt := time.Now().UTC()
	if strings.TrimSpace(att.CreatedAt) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, att.CreatedAt); err == nil {
			createdAt = parsed.UTC()
		}
	}

	row := d.pool.QueryRow(ctx, `
		INSERT INTO uploaded_attachments (
			id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
	`, att.ID, att.WorkspaceID, att.UserID, att.BlobKey, att.Filename, att.MimeType, att.SizeBytes, att.SHA256, threadID, attachedAt, createdAt)
	out, err := scanUploadedAttachment(row)
	if err != nil {
		return protocol.UploadedAttachment{}, fmt.Errorf("create uploaded attachment: %w", err)
	}
	return out, nil
}

// GetUploadedAttachment returns the uploaded attachment record for id.
func (d *DB) GetUploadedAttachment(ctx context.Context, id string) (protocol.UploadedAttachment, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return protocol.UploadedAttachment{}, ErrNotFound
	}
	row := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
		FROM uploaded_attachments
		WHERE id = $1
	`, id)
	return scanUploadedAttachment(row)
}

// MarkUploadedAttachmentAttached binds an uploaded attachment to threadID so orphan cleanup retains it.
func (d *DB) MarkUploadedAttachmentAttached(ctx context.Context, id, threadID string) error {
	id = strings.TrimSpace(id)
	threadID = strings.TrimSpace(threadID)
	if id == "" || threadID == "" {
		return ErrNotFound
	}
	tag, err := d.pool.Exec(ctx, `
		UPDATE uploaded_attachments
		SET thread_id = COALESCE(NULLIF(thread_id, ''), $2),
		    attached_at = COALESCE(attached_at, NOW())
		WHERE id = $1
		  AND (thread_id IS NULL OR thread_id = '' OR thread_id = $2)
	`, id, threadID)
	if err != nil {
		return fmt.Errorf("mark uploaded attachment attached: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetThreadUploadedAttachment resolves a blob-backed attachment belonging to threadID by either
// direct attachment/blob ID or by matching elem->>'id' on a turn / steer attachment inside threadID.
func (d *DB) GetThreadUploadedAttachment(ctx context.Context, threadID, attachmentID string) (protocol.UploadedAttachment, error) {
	threadID = strings.TrimSpace(threadID)
	attachmentID = strings.TrimSpace(attachmentID)
	if threadID == "" || attachmentID == "" {
		return protocol.UploadedAttachment{}, ErrNotFound
	}

	// 1. Direct lookup when attachmentID == uploaded_attachments.id bound to threadID.
	row := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
		FROM uploaded_attachments
		WHERE id = $1 AND thread_id = $2
		LIMIT 1
	`, attachmentID, threadID)
	if att, err := scanUploadedAttachment(row); err == nil {
		return att, nil
	} else if err != ErrNotFound {
		return protocol.UploadedAttachment{}, err
	}

	// 2. Lookup via blobId stored on a turn, steer block, or turn_steered event in threadID
	// (supports client-assigned attachment IDs distinct from server blobId).
	var blobID string
	err := d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'blobId', '')
		FROM turns t,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(t.attachments) = 'array' THEN t.attachments ELSE '[]'::jsonb END) AS elem
		WHERE t.thread_id = $1
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'blobId', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&blobID)
	if err == pgx.ErrNoRows {
		err = d.pool.QueryRow(ctx, `
			SELECT COALESCE(elem->>'blobId', '')
			FROM thread_blocks tb,
			     jsonb_array_elements(CASE WHEN jsonb_typeof(tb.payload->'attachments') = 'array' THEN tb.payload->'attachments' ELSE '[]'::jsonb END) AS elem
			WHERE tb.thread_id = $1
			  AND tb.kind = 'steer'
			  AND elem->>'id' = $2
			  AND COALESCE(elem->>'blobId', '') <> ''
			LIMIT 1
		`, threadID, attachmentID).Scan(&blobID)
	}
	if err == pgx.ErrNoRows {
		err = d.pool.QueryRow(ctx, `
			SELECT COALESCE(elem->>'blobId', '')
			FROM thread_events te,
			     jsonb_array_elements(CASE WHEN jsonb_typeof(te.payload->'attachments') = 'array' THEN te.payload->'attachments' ELSE '[]'::jsonb END) AS elem
			WHERE te.thread_id = $1
			  AND te.event_type = 'turn_steered'
			  AND elem->>'id' = $2
			  AND COALESCE(elem->>'blobId', '') <> ''
			LIMIT 1
		`, threadID, attachmentID).Scan(&blobID)
	}
	if err != nil {
		return protocol.UploadedAttachment{}, mapNotFound(err)
	}
	if strings.TrimSpace(blobID) == "" {
		return protocol.UploadedAttachment{}, ErrNotFound
	}
	row = d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
		FROM uploaded_attachments
		WHERE id = $1 AND thread_id = $2
		LIMIT 1
	`, blobID, threadID)
	return scanUploadedAttachment(row)
}

// DeleteUploadedAttachment deletes an uploaded attachment record by ID.
func (d *DB) DeleteUploadedAttachment(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrNotFound
	}
	tag, err := d.pool.Exec(ctx, `DELETE FROM uploaded_attachments WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete uploaded attachment: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CountUploadedAttachmentsByBlobKey returns how many uploaded_attachments rows reference blobKey.
// Used before deleting a content-addressed blob from storage so deduplicated attachments keep
// their shared bytes intact while any row still references the key.
func (d *DB) CountUploadedAttachmentsByBlobKey(ctx context.Context, blobKey string) (int64, error) {
	blobKey = strings.TrimSpace(blobKey)
	if blobKey == "" {
		return 0, nil
	}
	var count int64
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM uploaded_attachments WHERE blob_key = $1`, blobKey).Scan(&count); err != nil {
		return 0, fmt.Errorf("count uploaded attachments by blob key: %w", err)
	}
	return count, nil
}

// CreateUploadedAttachmentWithBlobLock serializes inserts and deletions per blob_key using a
// transaction-scoped PostgreSQL advisory lock. Inside the lock it invokes ensureBlob (with the
// current DB reference count) before inserting att, closing the race where a concurrent deletion
// removes a shared content-addressed object right before a deduplicated upload commits.
func (d *DB) CreateUploadedAttachmentWithBlobLock(
	ctx context.Context,
	att protocol.UploadedAttachment,
	ensureBlob func(ctx context.Context, existingRefs int64) error,
) (protocol.UploadedAttachment, error) {
	if strings.TrimSpace(att.ID) == "" {
		att.ID = "att-" + uuid.NewString()
	}
	if strings.TrimSpace(att.WorkspaceID) == "" {
		att.WorkspaceID = DefaultWorkspaceID
	}
	if strings.TrimSpace(att.MimeType) == "" {
		att.MimeType = "application/octet-stream"
	}
	var threadID *string
	if strings.TrimSpace(att.ThreadID) != "" {
		t := strings.TrimSpace(att.ThreadID)
		threadID = &t
	}
	var attachedAt *time.Time
	if strings.TrimSpace(att.AttachedAt) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, att.AttachedAt); err == nil {
			u := parsed.UTC()
			attachedAt = &u
		}
	}
	createdAt := time.Now().UTC()
	if strings.TrimSpace(att.CreatedAt) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, att.CreatedAt); err == nil {
			createdAt = parsed.UTC()
		}
	}

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.UploadedAttachment{}, fmt.Errorf("begin attachment create tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:blob:' || $1))`, att.BlobKey); err != nil {
		return protocol.UploadedAttachment{}, fmt.Errorf("lock blob key: %w", err)
	}

	var existingRefs int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM uploaded_attachments WHERE blob_key = $1`, att.BlobKey).Scan(&existingRefs); err != nil {
		return protocol.UploadedAttachment{}, fmt.Errorf("count blob references: %w", err)
	}
	if ensureBlob != nil {
		if err := ensureBlob(ctx, existingRefs); err != nil {
			return protocol.UploadedAttachment{}, err
		}
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO uploaded_attachments (
			id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
	`, att.ID, att.WorkspaceID, att.UserID, att.BlobKey, att.Filename, att.MimeType, att.SizeBytes, att.SHA256, threadID, attachedAt, createdAt)
	out, err := scanUploadedAttachment(row)
	if err != nil {
		return protocol.UploadedAttachment{}, fmt.Errorf("create uploaded attachment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.UploadedAttachment{}, fmt.Errorf("commit uploaded attachment: %w", err)
	}
	return out, nil
}

// DeleteUnattachedUploadedAttachmentWithBlobLock acquires the per-blob_key advisory lock, verifies
// the attachment row is still unattached, deletes the underlying blob via deleteBlob BEFORE
// removing the DB row when this row is the sole remaining reference (so transient S3/R2 errors
// keep the DB row intact for retry instead of leaking remote blobs), and commits the row deletion.
func (d *DB) DeleteUnattachedUploadedAttachmentWithBlobLock(
	ctx context.Context,
	id string,
	blobKey string,
	deleteBlob func(ctx context.Context) error,
) error {
	id = strings.TrimSpace(id)
	blobKey = strings.TrimSpace(blobKey)
	if id == "" || blobKey == "" {
		return ErrNotFound
	}

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin attachment delete tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:blob:' || $1))`, blobKey); err != nil {
		return fmt.Errorf("lock blob key: %w", err)
	}

	var (
		actualKey  string
		threadID   *string
		attachedAt *time.Time
	)
	if err := tx.QueryRow(ctx, `
		SELECT blob_key, thread_id, attached_at
		FROM uploaded_attachments
		WHERE id = $1
		FOR UPDATE
	`, id).Scan(&actualKey, &threadID, &attachedAt); err != nil {
		return mapNotFound(err)
	}
	if attachedAt != nil || (threadID != nil && strings.TrimSpace(*threadID) != "") {
		return ErrAttachmentInUse
	}
	if actualKey != blobKey {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:blob:' || $1))`, actualKey); err != nil {
			return fmt.Errorf("lock actual blob key: %w", err)
		}
	}

	var refs int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM uploaded_attachments WHERE blob_key = $1`, actualKey).Scan(&refs); err != nil {
		return fmt.Errorf("count blob references: %w", err)
	}
	if refs <= 1 && deleteBlob != nil {
		if err := deleteBlob(ctx); err != nil {
			return err
		}
	}

	tag, err := tx.Exec(ctx, `DELETE FROM uploaded_attachments WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete uploaded attachment: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit attachment delete: %w", err)
	}
	return nil
}

// ListOrphanUploadedAttachments returns unattached uploads created before olderThan, oldest first.
func (d *DB) ListOrphanUploadedAttachments(ctx context.Context, olderThan time.Time, limit int) ([]protocol.UploadedAttachment, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, user_id, blob_key, filename, mime_type, size_bytes, sha256, thread_id, attached_at, created_at
		FROM uploaded_attachments
		WHERE attached_at IS NULL AND created_at < $1
		ORDER BY created_at ASC
		LIMIT $2
	`, olderThan.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list orphan uploaded attachments: %w", err)
	}
	defer rows.Close()

	var out []protocol.UploadedAttachment
	for rows.Next() {
		att, err := scanUploadedAttachment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, att)
	}
	return out, rows.Err()
}
