package db

import (
	"context"
	"fmt"
	"strings"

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
