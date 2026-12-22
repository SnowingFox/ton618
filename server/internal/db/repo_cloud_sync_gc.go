package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// CloudSyncActiveSnapshot holds a single REPEATABLE READ view of every active cloud-sync blob key
// and active upload prefix referenced by Postgres. Retention GC must treat any error fetching this
// snapshot as fatal to the sweep so a partial scan can never delete live blobs (TON-279).
type CloudSyncActiveSnapshot struct {
	BlobKeys       map[string]bool
	UploadPrefixes map[string]bool
}

type cloudSyncRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

type cloudSyncQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (cloudSyncRows, error)
}

type pgxCloudSyncQuerier struct {
	tx pgx.Tx
}

func (q pgxCloudSyncQuerier) Query(ctx context.Context, sql string, args ...any) (cloudSyncRows, error) {
	return q.tx.Query(ctx, sql, args...)
}

// ActiveCloudSyncSnapshot returns every blob key and active-upload prefix still referenced by a
// non-expired folder copy, active upload session (including part keys), or thread sync record,
// read consistently inside one REPEATABLE READ read-only transaction.
func (d *DB) ActiveCloudSyncSnapshot(ctx context.Context) (CloudSyncActiveSnapshot, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("begin active cloud sync snapshot tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	snap, err := activeCloudSyncSnapshot(ctx, pgxCloudSyncQuerier{tx: tx})
	if err != nil {
		return CloudSyncActiveSnapshot{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("commit active cloud sync snapshot tx: %w", err)
	}
	return snap, nil
}

// ActiveCloudSyncBlobKeys returns every blob key still referenced by a non-expired folder copy,
// active upload session (including part keys), or thread sync record.
func (d *DB) ActiveCloudSyncBlobKeys(ctx context.Context) (map[string]bool, error) {
	snap, err := d.ActiveCloudSyncSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return snap.BlobKeys, nil
}

func activeCloudSyncSnapshot(ctx context.Context, q cloudSyncQuerier) (CloudSyncActiveSnapshot, error) {
	snap := CloudSyncActiveSnapshot{
		BlobKeys:       map[string]bool{},
		UploadPrefixes: map[string]bool{},
	}
	addKey := func(k string) {
		if k = strings.TrimSpace(k); k != "" {
			snap.BlobKeys[k] = true
		}
	}

	rows, err := q.Query(ctx, `SELECT blob_key FROM cloud_folder_copies WHERE blob_key <> ''`)
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("query cloud_folder_copies blob keys: %w", err)
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return CloudSyncActiveSnapshot{}, fmt.Errorf("scan cloud_folder_copies blob key: %w", err)
		}
		addKey(k)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("iterate cloud_folder_copies blob keys: %w", err)
	}

	rows, err = q.Query(ctx, `
		SELECT handoff_blob_key, base_blob_key, changeset_blob_key, workspace_blob_key
		FROM cloud_thread_sync
		WHERE handoff_blob_key <> '' OR base_blob_key <> '' OR changeset_blob_key <> '' OR workspace_blob_key <> ''
	`)
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("query cloud_thread_sync blob keys: %w", err)
	}
	for rows.Next() {
		var h, b, c, w string
		if err := rows.Scan(&h, &b, &c, &w); err != nil {
			rows.Close()
			return CloudSyncActiveSnapshot{}, fmt.Errorf("scan cloud_thread_sync blob keys: %w", err)
		}
		addKey(h)
		addKey(b)
		addKey(c)
		addKey(w)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("iterate cloud_thread_sync blob keys: %w", err)
	}

	rows, err = q.Query(ctx, `
		SELECT id, status, blob_key, parts
		FROM cloud_sync_uploads
		WHERE status = 'uploading' OR blob_key <> ''
	`)
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("query cloud_sync_uploads blob keys: %w", err)
	}
	for rows.Next() {
		var id, status, bk string
		var partsRaw []byte
		if err := rows.Scan(&id, &status, &bk, &partsRaw); err != nil {
			rows.Close()
			return CloudSyncActiveSnapshot{}, fmt.Errorf("scan cloud_sync_uploads blob keys: %w", err)
		}
		if status == "uploading" && strings.TrimSpace(id) != "" {
			snap.UploadPrefixes["cloud-sync/uploads/"+strings.TrimSpace(id)+"/"] = true
		}
		addKey(bk)
		var parts []cloudsync.PartRecord
		if len(partsRaw) > 0 && json.Unmarshal(partsRaw, &parts) == nil {
			for _, p := range parts {
				addKey(p.BlobKey)
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return CloudSyncActiveSnapshot{}, fmt.Errorf("iterate cloud_sync_uploads blob keys: %w", err)
	}

	return snap, nil
}
