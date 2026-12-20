package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// lockBlobKeyTx acquires the shared transaction-scoped PostgreSQL advisory lock for blobKey.
// Attachments and Captain Drive both use this key space so concurrent deduplicated writes and
// orphan deletions never race across server replicas.
func lockBlobKeyTx(ctx context.Context, tx pgx.Tx, blobKey string) error {
	blobKey = strings.TrimSpace(blobKey)
	if blobKey == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:blob:' || $1))`, blobKey); err != nil {
		return fmt.Errorf("lock blob key: %w", err)
	}
	return nil
}

// WithBlobLock runs fn while holding the shared PostgreSQL per-blob-key advisory lock.
func (d *DB) WithBlobLock(ctx context.Context, blobKey string, fn func(ctx context.Context) error) error {
	blobKey = strings.TrimSpace(blobKey)
	if blobKey == "" || fn == nil {
		return nil
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin blob lock tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockBlobKeyTx(ctx, tx, blobKey); err != nil {
		return err
	}
	if err := fn(ctx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteOrphanBlobWithLock acquires the shared per-blob-key advisory lock, verifies no row in
// uploaded_attachments, drive_entry_versions, or drive_entries references blobKey, and invokes
// deleteBlob while still holding the lock. Returns deleted=true when deleteBlob ran and succeeded.
func (d *DB) DeleteOrphanBlobWithLock(
	ctx context.Context,
	blobKey string,
	deleteBlob func(ctx context.Context) error,
) (bool, error) {
	blobKey = strings.TrimSpace(blobKey)
	if blobKey == "" || deleteBlob == nil {
		return false, nil
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin orphan blob gc tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockBlobKeyTx(ctx, tx, blobKey); err != nil {
		return false, err
	}
	var attRefs, driveVerRefs, driveEntryRefs, previewRefs int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM uploaded_attachments WHERE blob_key = $1`, blobKey).Scan(&attRefs); err != nil {
		return false, fmt.Errorf("count attachment blob refs: %w", err)
	}
	if attRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM drive_entry_versions WHERE blob_key = $1`, blobKey).Scan(&driveVerRefs); err != nil {
		return false, fmt.Errorf("count drive version blob refs: %w", err)
	}
	if driveVerRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM drive_entries WHERE blob_key = $1`, blobKey).Scan(&driveEntryRefs); err != nil {
		return false, fmt.Errorf("count drive entry blob refs: %w", err)
	}
	if driveEntryRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM sandbox_previews WHERE blob_key = $1 AND revoked_at IS NULL`, blobKey).Scan(&previewRefs); err != nil {
		return false, fmt.Errorf("count sandbox preview blob refs: %w", err)
	}
	if previewRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := deleteBlob(ctx); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
