package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The workspace cloud target (TON-203): one hidden execution target per workspace that threads
// "in the cloud" point at. It never changes when a thread's sandbox ends, so a thread keeps its
// target across sandboxes; the turn coordinator resolves the live sandbox's node at turn start.
// Its node row ("cloud-<workspace>") is a placeholder that is never connected (the foreign key
// on execution_targets.node_id needs one); sandbox daemons register as "sandbox-<id>".

// CloudTargetID is the id of a workspace's cloud target.
func CloudTargetID(workspaceID string) string {
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = DefaultWorkspaceID
	}
	return "tgt-cloud-" + workspaceID
}

// CloudPlaceholderNodeID is the never-connected node row the cloud target references.
func CloudPlaceholderNodeID(workspaceID string) string {
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = DefaultWorkspaceID
	}
	return "cloud-" + workspaceID
}

// IsCloudTargetID reports whether id names a workspace cloud target.
func IsCloudTargetID(id string) bool { return strings.HasPrefix(strings.TrimSpace(id), "tgt-cloud-") }

// EnsureCloudTarget returns the workspace's cloud target, creating it (and its placeholder node
// row) on first use.
func (d *DB) EnsureCloudTarget(ctx context.Context, workspaceID string) (protocol.ExecutionTarget, error) {
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = DefaultWorkspaceID
	}
	id := CloudTargetID(workspaceID)
	if t, err := d.GetTarget(ctx, id); err == nil {
		return t, nil
	}
	nodeID := CloudPlaceholderNodeID(workspaceID)
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("ensure cloud target: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version, capabilities, kind,
			owner_user_id, last_seen_at, created_at, updated_at)
		VALUES ($1, $2, 'Cloud', '', 'linux', '', FALSE, 'offline', '', '[]'::jsonb, 'cloud', '', NOW(), NOW(), NOW())
		ON CONFLICT (id) DO NOTHING`, nodeID, workspaceID); err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("ensure cloud node: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status, default_cwd,
			harnesses, env, error, is_default, created_at, updated_at)
		VALUES ($1, $2, $3, 'Cloud', $4, 'online', '', '[]'::jsonb, '{}'::jsonb, '', FALSE, NOW(), NOW())
		ON CONFLICT (id) DO NOTHING`, id, workspaceID, nodeID, string(protocol.TargetKindCloud)); err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("ensure cloud target: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("ensure cloud target: %w", err)
	}
	return d.GetTarget(ctx, id)
}

// SetTurnSandboxRequestID records the cloud sandbox request id (req_…) a turn ran in or failed to
// start, so a reload shows it.
func (d *DB) SetTurnSandboxRequestID(ctx context.Context, turnID, requestID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE turns SET sandbox_request_id = $2, updated_at = NOW() WHERE id = $1`, turnID, requestID)
	return err
}

// SetTurnSetupStatus stores the Setup environment block a cloud turn ran (TON-209; nil clears).
func (d *DB) SetTurnSetupStatus(ctx context.Context, turnID string, st *protocol.ThreadCheckoutStatus) error {
	var raw []byte
	if st != nil {
		b, err := json.Marshal(st)
		if err != nil {
			return err
		}
		raw = b
	}
	_, err := d.pool.Exec(ctx, `UPDATE turns SET setup_status = $2 WHERE id = $1`, turnID, raw)
	return err
}

// TurnSandboxRequestIDs returns the request ids recorded on turns of a thread (turn id → req id).
func (d *DB) TurnSandboxRequestIDs(ctx context.Context, threadID string) (map[string]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, sandbox_request_id FROM turns WHERE thread_id = $1 AND sandbox_request_id <> ''`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, req string
		if err := rows.Scan(&id, &req); err != nil {
			return nil, err
		}
		out[id] = req
	}
	return out, rows.Err()
}

// CloudReconcileLockID is the Postgres advisory lock one cloud reconcile pass holds, so server
// generations sharing a database (a hot reload's draining peer, a second replica) never drive
// the same sandboxes twice.
const CloudReconcileLockID int64 = 618000203

// WithCloudReconcileLock runs fn while holding the reconcile lock; ran is false (fn skipped)
// when another server holds it. The lock is a session lock on a dedicated connection, released
// when fn returns.
func (d *DB) WithCloudReconcileLock(ctx context.Context, fn func(context.Context)) (ran bool, err error) {
	return d.asOnlyServer(ctx, CloudReconcileLockID, fn)
}

// asOnlyServer is WithCloudReconcileLock for any lock.
func (d *DB) asOnlyServer(ctx context.Context, lockID int64, fn func(context.Context)) (ran bool, err error) {
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockID).Scan(&got); err != nil {
		return false, err
	}
	if !got {
		return false, nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, lockID)
	}()
	fn(ctx)
	return true, nil
}

// CloudThreadsAtCwd returns the threads on a workspace's cloud target whose worktree or cwd is
// path (most recently active first): target routes on the shared cloud target find the thread,
// and so its sandbox, from the directory they ask about.
func (d *DB) CloudThreadsAtCwd(ctx context.Context, workspaceID, path string) ([]protocol.Thread, error) {
	return d.ThreadsAtCwd(ctx, workspaceID, CloudTargetID(workspaceID), path)
}

// ThreadsAtCwd is CloudThreadsAtCwd for any target.
func (d *DB) ThreadsAtCwd(ctx context.Context, workspaceID, targetID, path string) ([]protocol.Thread, error) {
	path = strings.TrimRight(strings.TrimSpace(path), "/")
	if path == "" {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+threadSelectCols+`
		FROM threads
		WHERE workspace_id = $1 AND target_id = $2 AND (parent_thread_id IS NULL OR parent_thread_id = '') AND (worktree_path = $3 OR cwd = $3)
		ORDER BY last_activity_at DESC
		LIMIT 20`, workspaceID, targetID, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetWorkspaceCloudDefaultSize is the workspace's default cloud sandbox size ("" = deployment's).
func (d *DB) GetWorkspaceCloudDefaultSize(ctx context.Context, workspaceID string) (string, error) {
	var size string
	err := d.pool.QueryRow(ctx, `SELECT cloud_default_size FROM workspaces WHERE id = $1`, workspaceID).Scan(&size)
	return size, mapNotFound(err)
}

// SetWorkspaceCloudDefaultSize stores the workspace's default cloud sandbox size (TON-209).
func (d *DB) SetWorkspaceCloudDefaultSize(ctx context.Context, workspaceID, size string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE workspaces SET cloud_default_size = $2, updated_at = NOW() WHERE id = $1`, workspaceID, size)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetWorkspaceCrewPerSandbox is how many crew threads may work in one cloud sandbox (0 = nobody has set it).
func (d *DB) GetWorkspaceCrewPerSandbox(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(cloud_crew_per_sandbox, 0) FROM workspaces WHERE id = $1`, workspaceID).Scan(&n)
	return n, mapNotFound(err)
}

// SetWorkspaceCrewPerSandbox stores it (0 = unset).
func (d *DB) SetWorkspaceCrewPerSandbox(ctx context.Context, workspaceID string, n int) error {
	tag, err := d.pool.Exec(ctx, `UPDATE workspaces SET cloud_crew_per_sandbox = NULLIF($2::int, 0), updated_at = NOW() WHERE id = $1`, workspaceID, n)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}
