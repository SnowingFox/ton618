package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Checkpoint statuses (machine_checkpoints.status).
const (
	CheckpointPending   = "pending"
	CheckpointCommitted = "committed"
	CheckpointFailed    = "failed"
)

const checkpointCols = `id, machine_id, kind, generation, reason, manifest_key, native_ref, content_hash,
	size_bytes, file_count, status, error, expires_at, created_at`

func scanCheckpoint(row pgx.Row) (machines.Checkpoint, error) {
	var c machines.Checkpoint
	var kind string
	if err := row.Scan(&c.ID, &c.MachineID, &kind, &c.Generation, &c.Reason, &c.ManifestKey, &c.NativeRef, &c.ContentHash,
		&c.SizeBytes, &c.FileCount, &c.Status, &c.Error, &c.ExpiresAt, &c.CreatedAt); err != nil {
		return machines.Checkpoint{}, mapNotFound(err)
	}
	c.Kind = machines.CheckpointKind(kind)
	c.CreatedAt = c.CreatedAt.UTC()
	if c.ExpiresAt != nil {
		t := c.ExpiresAt.UTC()
		c.ExpiresAt = &t
	}
	return c, nil
}

// InsertCheckpoint records a checkpoint row (status defaults to pending).
func (d *DB) InsertCheckpoint(ctx context.Context, cp machines.Checkpoint) (machines.Checkpoint, error) {
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.Kind == "" {
		cp.Kind = machines.CheckpointPortable
	}
	if cp.Status == "" {
		cp.Status = CheckpointPending
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	out, err := scanCheckpoint(d.pool.QueryRow(ctx, `
		INSERT INTO machine_checkpoints (id, machine_id, kind, generation, reason, manifest_key, native_ref,
			content_hash, size_bytes, file_count, status, error, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING `+checkpointCols,
		cp.ID, cp.MachineID, string(cp.Kind), cp.Generation, cp.Reason, cp.ManifestKey, cp.NativeRef,
		cp.ContentHash, cp.SizeBytes, cp.FileCount, cp.Status, cp.Error, cp.ExpiresAt, cp.CreatedAt))
	if err != nil {
		return machines.Checkpoint{}, fmt.Errorf("insert checkpoint: %w", err)
	}
	return out, nil
}

// UpdateCheckpointStatus finishes a checkpoint: committed with its manifest, or failed.
func (d *DB) UpdateCheckpointStatus(ctx context.Context, id, status, errMsg string, sizeBytes int64, fileCount int, manifestKey, contentHash string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE machine_checkpoints SET status = $2, error = $3, size_bytes = $4, file_count = $5,
			manifest_key = $6, content_hash = $7
		WHERE id = $1
	`, id, status, errMsg, sizeBytes, fileCount, manifestKey, contentHash)
	if err != nil {
		return fmt.Errorf("update checkpoint status: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListCheckpoints returns a machine's checkpoints, newest first.
func (d *DB) ListCheckpoints(ctx context.Context, machineID string, limit int) ([]machines.Checkpoint, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+checkpointCols+` FROM machine_checkpoints WHERE machine_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2
	`, machineID, limit)
	if err != nil {
		return nil, fmt.Errorf("list checkpoints: %w", err)
	}
	defer rows.Close()
	out := []machines.Checkpoint{}
	for rows.Next() {
		c, err := scanCheckpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCheckpoint returns one checkpoint.
func (d *DB) GetCheckpoint(ctx context.Context, id string) (machines.Checkpoint, error) {
	return scanCheckpoint(d.pool.QueryRow(ctx, `SELECT `+checkpointCols+` FROM machine_checkpoints WHERE id = $1`, id))
}

// LatestCommittedCheckpoint returns a machine's newest committed checkpoint of kind.
func (d *DB) LatestCommittedCheckpoint(ctx context.Context, machineID string, kind machines.CheckpointKind) (machines.Checkpoint, error) {
	return scanCheckpoint(d.pool.QueryRow(ctx, `
		SELECT `+checkpointCols+` FROM machine_checkpoints
		WHERE machine_id = $1 AND kind = $2 AND status = 'committed'
		ORDER BY created_at DESC, id DESC LIMIT 1
	`, machineID, string(kind)))
}
