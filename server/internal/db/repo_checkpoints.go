package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Checkpoint statuses (machine_checkpoints.status).
const (
	CheckpointPending    = machines.CheckpointStatusPending
	CheckpointCommitted  = machines.CheckpointStatusCommitted
	CheckpointFailed     = machines.CheckpointStatusFailed
	CheckpointSuperseded = machines.CheckpointStatusSuperseded
	CheckpointExpired    = machines.CheckpointStatusExpired
)

const checkpointCols = `id, machine_id, thread_id, kind, generation, reason, format, manifest_key, object_key, native_ref,
	content_hash, base_commit, env_version, summary, size_bytes, file_count, status, error, expires_at, superseded_at,
	expired_at, created_at`

func scanCheckpoint(row pgx.Row) (machines.Checkpoint, error) {
	var c machines.Checkpoint
	var kind string
	var summary []byte
	if err := row.Scan(&c.ID, &c.MachineID, &c.ThreadID, &kind, &c.Generation, &c.Reason, &c.Format, &c.ManifestKey,
		&c.ObjectKey, &c.NativeRef, &c.ContentHash, &c.BaseCommit, &c.EnvVersion, &summary, &c.SizeBytes, &c.FileCount,
		&c.Status, &c.Error, &c.ExpiresAt, &c.SupersededAt, &c.ExpiredAt, &c.CreatedAt); err != nil {
		return machines.Checkpoint{}, mapNotFound(err)
	}
	c.Kind = machines.CheckpointKind(kind)
	c.CreatedAt = c.CreatedAt.UTC()
	c.ExpiresAt, c.SupersededAt, c.ExpiredAt = utcPtr(c.ExpiresAt), utcPtr(c.SupersededAt), utcPtr(c.ExpiredAt)
	if len(summary) > 2 {
		var s machines.CheckpointSummary
		if json.Unmarshal(summary, &s) == nil {
			c.Summary = &s
		}
	}
	return c, nil
}

func collectCheckpoints(rows pgx.Rows) ([]machines.Checkpoint, error) {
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

func summaryJSON(s *machines.CheckpointSummary) []byte {
	if s == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return []byte("{}")
	}
	return b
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
	if cp.Format == 0 {
		cp.Format = 1
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	out, err := scanCheckpoint(d.pool.QueryRow(ctx, `
		INSERT INTO machine_checkpoints (id, machine_id, thread_id, kind, generation, reason, format, manifest_key, object_key,
			native_ref, content_hash, base_commit, env_version, summary, size_bytes, file_count, status, error, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		RETURNING `+checkpointCols,
		cp.ID, cp.MachineID, cp.ThreadID, string(cp.Kind), cp.Generation, cp.Reason, cp.Format, cp.ManifestKey, cp.ObjectKey,
		cp.NativeRef, cp.ContentHash, cp.BaseCommit, cp.EnvVersion, summaryJSON(cp.Summary), cp.SizeBytes, cp.FileCount,
		cp.Status, cp.Error, cp.ExpiresAt, cp.CreatedAt))
	if err != nil {
		return machines.Checkpoint{}, fmt.Errorf("insert checkpoint: %w", err)
	}
	return out, nil
}

// UpdateCheckpointStatus finishes a v1 checkpoint: committed with its manifest, or failed.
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

// CommitCheckpoint marks a pending checkpoint committed with its stored object and summary, and
// supersedes every older committed checkpoint of the same thread in one transaction. It returns
// the superseded rows so the caller can delete their objects.
func (d *DB) CommitCheckpoint(ctx context.Context, cp machines.Checkpoint) (machines.Checkpoint, []machines.Checkpoint, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return machines.Checkpoint{}, nil, fmt.Errorf("commit checkpoint: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	out, err := scanCheckpoint(tx.QueryRow(ctx, `
		UPDATE machine_checkpoints SET status = 'committed', error = '', format = $2, object_key = $3, manifest_key = $4,
			content_hash = $5, base_commit = $6, env_version = $7, summary = $8, size_bytes = $9, file_count = $10
		WHERE id = $1
		RETURNING `+checkpointCols,
		cp.ID, cp.Format, cp.ObjectKey, cp.ManifestKey, cp.ContentHash, cp.BaseCommit, cp.EnvVersion, summaryJSON(cp.Summary),
		cp.SizeBytes, cp.FileCount))
	if err != nil {
		return machines.Checkpoint{}, nil, fmt.Errorf("commit checkpoint %s: %w", cp.ID, err)
	}
	var superseded []machines.Checkpoint
	if out.ThreadID != "" {
		rows, err := tx.Query(ctx, `
			UPDATE machine_checkpoints SET status = 'superseded', superseded_at = NOW()
			WHERE thread_id = $1 AND id <> $2 AND status = 'committed' AND kind = 'portable'
			RETURNING `+checkpointCols, out.ThreadID, out.ID)
		if err != nil {
			return machines.Checkpoint{}, nil, fmt.Errorf("supersede checkpoints: %w", err)
		}
		if superseded, err = collectCheckpoints(rows); err != nil {
			return machines.Checkpoint{}, nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return machines.Checkpoint{}, nil, fmt.Errorf("commit checkpoint: %w", err)
	}
	return out, superseded, nil
}

// FailCheckpoint marks a pending checkpoint failed.
func (d *DB) FailCheckpoint(ctx context.Context, id, errMsg string) error {
	_, err := d.pool.Exec(ctx, `UPDATE machine_checkpoints SET status = 'failed', error = $2 WHERE id = $1`, id, errMsg)
	if err != nil {
		return fmt.Errorf("fail checkpoint: %w", err)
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
	return collectCheckpoints(rows)
}

// ListThreadCheckpoints returns a thread's checkpoints (current, superseded, expired, failed),
// newest first. Rows of legacy machine-keyed checkpoints match on the thread's machine.
func (d *DB) ListThreadCheckpoints(ctx context.Context, threadID string, limit int) ([]machines.Checkpoint, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+checkpointCols+` FROM machine_checkpoints WHERE thread_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2
	`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list thread checkpoints: %w", err)
	}
	return collectCheckpoints(rows)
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

// LatestThreadCheckpoint returns a thread's current (committed, not expired) portable checkpoint.
func (d *DB) LatestThreadCheckpoint(ctx context.Context, threadID string) (machines.Checkpoint, error) {
	return scanCheckpoint(d.pool.QueryRow(ctx, `
		SELECT `+checkpointCols+` FROM machine_checkpoints
		WHERE thread_id = $1 AND kind = 'portable' AND status = 'committed'
		ORDER BY created_at DESC, id DESC LIMIT 1
	`, threadID))
}

// ExpiredThreadCheckpoints returns the current checkpoints of cloud threads whose last activity
// is older than cutoff, plus every checkpoint of threads deleted before deletedCutoff.
func (d *DB) ExpiredThreadCheckpoints(ctx context.Context, cutoff, deletedCutoff time.Time, limit int) ([]machines.Checkpoint, error) {
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+checkpointCols+` FROM machine_checkpoints c
		WHERE c.thread_id <> '' AND c.kind = 'portable' AND c.status IN ('committed', 'superseded', 'failed', 'pending')
			AND (
				NOT EXISTS (SELECT 1 FROM threads t WHERE t.id = c.thread_id) AND c.created_at < $2
				OR EXISTS (SELECT 1 FROM threads t WHERE t.id = c.thread_id AND t.last_activity_at < $1)
			)
		ORDER BY c.created_at LIMIT $3
	`, cutoff.UTC(), deletedCutoff.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("expired thread checkpoints: %w", err)
	}
	return collectCheckpoints(rows)
}

// SupersededCheckpoints returns superseded or failed checkpoints whose object may still exist,
// older than before (their deletion right after a commit failed or was skipped).
func (d *DB) SupersededCheckpoints(ctx context.Context, before time.Time, limit int) ([]machines.Checkpoint, error) {
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+checkpointCols+` FROM machine_checkpoints
		WHERE status IN ('superseded', 'failed') AND (object_key <> '' OR manifest_key <> '') AND created_at < $1
		ORDER BY created_at LIMIT $2
	`, before.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("superseded checkpoints: %w", err)
	}
	return collectCheckpoints(rows)
}

// MarkCheckpointExpired records that a checkpoint's stored data was deleted by retention.
// The row stays for the read-only history (status expired, keys cleared).
func (d *DB) MarkCheckpointExpired(ctx context.Context, id string, now time.Time) error {
	_, err := d.pool.Exec(ctx, `
		UPDATE machine_checkpoints SET status = 'expired', expired_at = $2, object_key = '', manifest_key = ''
		WHERE id = $1`, id, now.UTC())
	if err != nil {
		return fmt.Errorf("mark checkpoint expired: %w", err)
	}
	return nil
}

// ClearCheckpointObject records that a superseded/failed checkpoint's object was deleted.
func (d *DB) ClearCheckpointObject(ctx context.Context, id string) error {
	_, err := d.pool.Exec(ctx, `UPDATE machine_checkpoints SET object_key = '', manifest_key = '' WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("clear checkpoint object: %w", err)
	}
	return nil
}

// LiveCheckpointKeys returns every stored object/manifest key still referenced by a checkpoint
// row (the orphan sweep keeps these).
func (d *DB) LiveCheckpointKeys(ctx context.Context) (map[string]struct{}, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT object_key FROM machine_checkpoints WHERE object_key <> ''
		UNION SELECT manifest_key FROM machine_checkpoints WHERE manifest_key <> ''`)
	if err != nil {
		return nil, fmt.Errorf("live checkpoint keys: %w", err)
	}
	defer rows.Close()
	out := map[string]struct{}{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = struct{}{}
	}
	return out, rows.Err()
}

// SetThreadCheckpointExpiry records when a thread's checkpoint expires (nil clears it).
func (d *DB) SetThreadCheckpointExpiry(ctx context.Context, threadID string, at *time.Time) error {
	var v any
	if at != nil {
		v = at.UTC()
	}
	_, err := d.pool.Exec(ctx, `UPDATE threads SET checkpoint_expires_at = $2 WHERE id = $1`, threadID, v)
	if err != nil {
		return fmt.Errorf("set thread checkpoint expiry: %w", err)
	}
	return nil
}
