package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SandboxPreviewRow is a row of sandbox_previews (migration 072, TON-253).
type SandboxPreviewRow struct {
	ID          string
	WorkspaceID string
	ThreadID    string
	SandboxID   string
	OwnerUserID string
	Kind        protocol.SandboxPreviewKind
	Port        int
	FilePath    string
	BlobKey     string
	SizeBytes   int64
	Title       string
	Visibility  protocol.SandboxPreviewVisibility
	RevokedAt   *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const sandboxPreviewColumns = `id, workspace_id, thread_id, sandbox_id, owner_user_id, kind, port, file_path, blob_key, size_bytes, title, visibility, revoked_at, created_at, updated_at`

func scanSandboxPreview(row pgx.Row) (SandboxPreviewRow, error) {
	var r SandboxPreviewRow
	var kind, vis string
	if err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.ThreadID, &r.SandboxID, &r.OwnerUserID,
		&kind, &r.Port, &r.FilePath, &r.BlobKey, &r.SizeBytes,
		&r.Title, &vis, &r.RevokedAt, &r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return SandboxPreviewRow{}, mapNotFound(err)
	}
	r.Kind = protocol.SandboxPreviewKind(kind)
	r.Visibility = protocol.SandboxPreviewVisibility(vis)
	return r, nil
}

// CreateSandboxPreview inserts a new agent-exposed preview row.
func (d *DB) CreateSandboxPreview(ctx context.Context, r SandboxPreviewRow) (SandboxPreviewRow, error) {
	if r.Visibility == "" {
		r.Visibility = protocol.SandboxPreviewVisibilityLink
	}
	q := `INSERT INTO sandbox_previews (
			id, workspace_id, thread_id, sandbox_id, owner_user_id,
			kind, port, file_path, blob_key, size_bytes, title, visibility
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		RETURNING ` + sandboxPreviewColumns
	out, err := scanSandboxPreview(d.pool.QueryRow(ctx, q,
		r.ID, r.WorkspaceID, r.ThreadID, r.SandboxID, r.OwnerUserID,
		string(r.Kind), r.Port, r.FilePath, r.BlobKey, r.SizeBytes,
		r.Title, string(r.Visibility),
	))
	if err != nil {
		return SandboxPreviewRow{}, fmt.Errorf("create sandbox preview: %w", err)
	}
	return out, nil
}

// GetSandboxPreview fetches a preview row by its high-entropy token ID (including revoked rows so
// callers can inspect revocation state explicitly).
func (d *DB) GetSandboxPreview(ctx context.Context, id string) (SandboxPreviewRow, error) {
	q := `SELECT ` + sandboxPreviewColumns + ` FROM sandbox_previews WHERE id = $1`
	out, err := scanSandboxPreview(d.pool.QueryRow(ctx, q, id))
	if err != nil {
		return SandboxPreviewRow{}, err
	}
	return out, nil
}

// ListSandboxPreviewsByThread returns previews belonging to threadID, newest first.
func (d *DB) ListSandboxPreviewsByThread(ctx context.Context, threadID string, includeRevoked bool) ([]SandboxPreviewRow, error) {
	q := `SELECT ` + sandboxPreviewColumns + ` FROM sandbox_previews WHERE thread_id = $1`
	if !includeRevoked {
		q += ` AND revoked_at IS NULL`
	}
	q += ` ORDER BY created_at DESC`
	rows, err := d.pool.Query(ctx, q, threadID)
	if err != nil {
		return nil, fmt.Errorf("list sandbox previews: %w", err)
	}
	defer rows.Close()
	out := []SandboxPreviewRow{}
	for rows.Next() {
		r, err := scanSandboxPreview(rows)
		if err != nil {
			return nil, fmt.Errorf("scan sandbox preview: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RevokeSandboxPreview marks a preview revoked (idempotent) and returns the updated row.
func (d *DB) RevokeSandboxPreview(ctx context.Context, id string) (SandboxPreviewRow, error) {
	q := `UPDATE sandbox_previews
		SET revoked_at = COALESCE(revoked_at, NOW()), updated_at = NOW()
		WHERE id = $1
		RETURNING ` + sandboxPreviewColumns
	out, err := scanSandboxPreview(d.pool.QueryRow(ctx, q, id))
	if err != nil {
		return SandboxPreviewRow{}, err
	}
	return out, nil
}

// UpdateSandboxPreviewSandboxID updates active port previews of threadID to point at sandboxID
// after a sandbox wake/recreate.
func (d *DB) UpdateSandboxPreviewSandboxID(ctx context.Context, threadID, sandboxID string) error {
	_, err := d.pool.Exec(ctx,
		`UPDATE sandbox_previews
		 SET sandbox_id = $2, updated_at = NOW()
		 WHERE thread_id = $1 AND kind = 'port' AND revoked_at IS NULL AND sandbox_id <> $2`,
		threadID, sandboxID,
	)
	if err != nil {
		return fmt.Errorf("update sandbox preview sandbox_id: %w", err)
	}
	return nil
}

// CountSandboxPreviewsByBlobKey counts non-revoked rows still referencing blobKey.
func (d *DB) CountSandboxPreviewsByBlobKey(ctx context.Context, blobKey string) (int, error) {
	var n int
	if err := d.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM sandbox_previews WHERE blob_key = $1 AND revoked_at IS NULL`,
		blobKey,
	).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
