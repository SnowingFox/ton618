package db

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Per-thread sandboxes (migration 023): every cloud thread runs on its own machine
// (machines.thread_id). These queries move threads onto their own sandbox and give the
// machines overview the thread each sandbox runs.

// ThreadInfos returns title, project, archived flag, last activity and checkpoint expiry of
// the given threads, keyed by id (unknown ids are left out).
func (d *DB) ThreadInfos(ctx context.Context, ids []string) (map[string]machines.ThreadInfo, error) {
	out := map[string]machines.ThreadInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, title, COALESCE(project_id, ''), archived, last_activity_at, checkpoint_expires_at
		FROM threads WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("thread infos: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var info machines.ThreadInfo
		var expires *time.Time
		if err := rows.Scan(&info.ID, &info.Title, &info.ProjectID, &info.Archived, &info.LastActivityAt, &expires); err != nil {
			return nil, err
		}
		info.LastActivityAt = info.LastActivityAt.UTC()
		info.CheckpointExpiresAt = utcPtr(expires)
		out[info.ID] = info
	}
	return out, rows.Err()
}

// MoveThreadToSandbox points a thread at its own sandbox (target and machine id). When the
// target changes, the worktree path and harness session of the previous runtime are cleared:
// they lived on the other machine's disk.
func (d *DB) MoveThreadToSandbox(ctx context.Context, threadID, targetID, machineID string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE threads SET
			worktree_path = CASE WHEN target_id <> $2 THEN '' ELSE worktree_path END,
			harness_session_id = CASE WHEN target_id <> $2 THEN '' ELSE harness_session_id END,
			resume_session_at = CASE WHEN target_id <> $2 THEN '' ELSE resume_session_at END,
			target_id = $2, machine_id = $3, updated_at = NOW()
		WHERE id = $1`, threadID, targetID, machineID)
	if err != nil {
		return fmt.Errorf("move thread to sandbox: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
