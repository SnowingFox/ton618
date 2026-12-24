package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- Nodes ---

const nodeColumns = `id, workspace_id, name, hostname, os, arch, embedded, kind, owner_user_id, ` + deviceAccessSQL + `, status, version, capabilities, last_seen_at, created_at, revoked_at, keep_awake`

func scanNode(row pgx.Row) (protocol.NodeInfo, error) {
	var n protocol.NodeInfo
	var status string
	var rawCaps []byte
	var lastSeenAt, createdAt time.Time
	var revokedAt *time.Time
	err := row.Scan(
		&n.ID, &n.WorkspaceID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.Embedded,
		&n.Kind, &n.OwnerUserID, &n.Access,
		&status, &n.Version, &rawCaps, &lastSeenAt, &createdAt, &revokedAt, &n.KeepAwakeOn,
	)
	if err != nil {
		return protocol.NodeInfo{}, mapNotFound(err)
	}
	n.Status = protocol.NodeStatus(status)
	_ = json.Unmarshal(rawCaps, &n.Capabilities)
	n.LastSeenAt = formatTS(lastSeenAt)
	n.CreatedAt = formatTS(createdAt)
	n.RevokedAt = formatOptionalTS(revokedAt)
	return n, nil
}

func (d *DB) UpsertNode(ctx context.Context, n protocol.NodeInfo) (protocol.NodeInfo, error) {
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	if n.WorkspaceID == "" {
		n.WorkspaceID = DefaultWorkspaceID
	}
	if n.Status == "" {
		n.Status = protocol.NodeStatusOnline
	}
	if n.Kind == "" {
		if n.Embedded {
			n.Kind = "embedded"
		} else {
			n.Kind = "daemon"
		}
	}
	if n.Access == "" {
		n.Access = "personal"
	}
	caps := n.Capabilities
	if caps == nil {
		caps = []string{}
	}
	capsJSON, err := json.Marshal(caps)
	if err != nil {
		return protocol.NodeInfo{}, fmt.Errorf("marshal node capabilities: %w", err)
	}

	now := time.Now().UTC()
	out, err := scanNode(d.pool.QueryRow(ctx, `
		INSERT INTO nodes (
			id, workspace_id, name, hostname, os, arch, embedded,
			kind, owner_user_id, access,
			status, version, capabilities, last_seen_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14, $14)
		ON CONFLICT (id) DO UPDATE SET
			name = CASE WHEN nodes.kind IN ('device','ssh') THEN nodes.name ELSE EXCLUDED.name END,
			hostname = EXCLUDED.hostname,
			os = EXCLUDED.os,
			arch = EXCLUDED.arch,
			embedded = EXCLUDED.embedded,
			kind = CASE WHEN nodes.kind IN ('device', 'ssh', 'pool', 'machine') THEN nodes.kind ELSE EXCLUDED.kind END,
			owner_user_id = CASE WHEN nodes.owner_user_id <> '' THEN nodes.owner_user_id ELSE EXCLUDED.owner_user_id END,
			status = CASE WHEN nodes.revoked_at IS NOT NULL THEN 'offline' ELSE EXCLUDED.status END,
			version = EXCLUDED.version,
			capabilities = EXCLUDED.capabilities,
			last_seen_at = EXCLUDED.last_seen_at,
			updated_at = EXCLUDED.updated_at
		RETURNING `+nodeColumns,
		n.ID, n.WorkspaceID, n.Name, n.Hostname, n.OS, n.Arch, n.Embedded,
		n.Kind, n.OwnerUserID, n.Access, string(n.Status), n.Version, capsJSON, now,
	))
	if err != nil {
		return protocol.NodeInfo{}, fmt.Errorf("upsert node: %w", err)
	}
	return out, nil
}

func (d *DB) GetNode(ctx context.Context, id string) (protocol.NodeInfo, error) {
	return scanNode(d.pool.QueryRow(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE id = $1`, id))
}

func (d *DB) ListNodes(ctx context.Context, workspaceID string) ([]protocol.NodeInfo, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+nodeColumns+`
		FROM nodes WHERE workspace_id = $1 AND revoked_at IS NULL AND kind NOT IN ('cloud', 'sandbox')
		ORDER BY embedded DESC, created_at ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.NodeInfo, 0)
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, fmt.Errorf("scan node: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SetNodeKeepAwake stores the switch of a device (TON-473) for its owner. Nobody else finds it.
func (d *DB) SetNodeKeepAwake(ctx context.Context, id, ownerUserID string, on bool) (protocol.NodeInfo, error) {
	return scanNode(d.pool.QueryRow(ctx, `
		UPDATE nodes SET keep_awake = $3, updated_at = NOW()
		WHERE id = $1 AND owner_user_id = $2 AND $2 <> '' AND revoked_at IS NULL
		RETURNING `+nodeColumns, id, ownerUserID, on))
}

func (d *DB) UpdateNodeStatus(ctx context.Context, id string, status protocol.NodeStatus) error {
	now := time.Now().UTC()
	ct, err := d.pool.Exec(ctx, `
		UPDATE nodes SET status = $2, last_seen_at = $3, updated_at = $3
		WHERE id = $1 AND revoked_at IS NULL
	`, id, string(status), now)
	if err != nil {
		return fmt.Errorf("update node status: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteNode(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM nodes WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete node: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
