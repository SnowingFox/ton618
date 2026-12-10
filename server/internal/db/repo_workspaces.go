package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func formatTS(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func formatOptionalTS(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// --- Workspaces ---

func (d *DB) CreateWorkspace(ctx context.Context, ws protocol.Workspace) (protocol.Workspace, error) {
	if ws.ID == "" {
		ws.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	var createdAt, updatedAt time.Time
	err := d.pool.QueryRow(ctx, `
		INSERT INTO workspaces (id, slug, name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4)
		RETURNING id, slug, name, created_at, updated_at
	`, ws.ID, ws.Slug, ws.Name, now).Scan(&ws.ID, &ws.Slug, &ws.Name, &createdAt, &updatedAt)
	if err != nil {
		return protocol.Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	ws.CreatedAt = formatTS(createdAt)
	ws.UpdatedAt = formatTS(updatedAt)
	return ws, nil
}

func (d *DB) GetWorkspace(ctx context.Context, id string) (protocol.Workspace, error) {
	var ws protocol.Workspace
	var createdAt, updatedAt time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT id, slug, name, created_at, updated_at
		FROM workspaces WHERE id = $1
	`, id).Scan(&ws.ID, &ws.Slug, &ws.Name, &createdAt, &updatedAt)
	if err != nil {
		return protocol.Workspace{}, mapNotFound(err)
	}
	ws.CreatedAt = formatTS(createdAt)
	ws.UpdatedAt = formatTS(updatedAt)
	return ws, nil
}

func (d *DB) GetWorkspaceBySlug(ctx context.Context, slug string) (protocol.Workspace, error) {
	var ws protocol.Workspace
	var createdAt, updatedAt time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT id, slug, name, created_at, updated_at
		FROM workspaces WHERE slug = $1
	`, slug).Scan(&ws.ID, &ws.Slug, &ws.Name, &createdAt, &updatedAt)
	if err != nil {
		return protocol.Workspace{}, mapNotFound(err)
	}
	ws.CreatedAt = formatTS(createdAt)
	ws.UpdatedAt = formatTS(updatedAt)
	return ws, nil
}

func (d *DB) ListWorkspaces(ctx context.Context) ([]protocol.Workspace, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, slug, name, created_at, updated_at
		FROM workspaces ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Workspace, 0)
	for rows.Next() {
		var ws protocol.Workspace
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&ws.ID, &ws.Slug, &ws.Name, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan workspace: %w", err)
		}
		ws.CreatedAt = formatTS(createdAt)
		ws.UpdatedAt = formatTS(updatedAt)
		out = append(out, ws)
	}
	return out, rows.Err()
}

// --- Users ---

func (d *DB) CreateUser(ctx context.Context, u protocol.User) (protocol.User, error) {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.WorkspaceID == "" {
		u.WorkspaceID = DefaultWorkspaceID
	}
	if u.Role == "" {
		u.Role = "member"
	}
	now := time.Now().UTC()
	var createdAt time.Time
	err := d.pool.QueryRow(ctx, `
		INSERT INTO users (id, workspace_id, email, name, role, avatar_url, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		RETURNING id, workspace_id, email, name, role, avatar_url, created_at
	`, u.ID, u.WorkspaceID, u.Email, u.Name, u.Role, u.AvatarURL, now).Scan(
		&u.ID, &u.WorkspaceID, &u.Email, &u.Name, &u.Role, &u.AvatarURL, &createdAt,
	)
	if err != nil {
		return protocol.User{}, fmt.Errorf("create user: %w", err)
	}
	u.CreatedAt = formatTS(createdAt)
	return u, nil
}

func (d *DB) GetUser(ctx context.Context, id string) (protocol.User, error) {
	var u protocol.User
	var createdAt time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, email, name, role, avatar_url, created_at
		FROM users WHERE id = $1
	`, id).Scan(&u.ID, &u.WorkspaceID, &u.Email, &u.Name, &u.Role, &u.AvatarURL, &createdAt)
	if err != nil {
		return protocol.User{}, mapNotFound(err)
	}
	u.CreatedAt = formatTS(createdAt)
	return u, nil
}

func (d *DB) GetUserByEmail(ctx context.Context, workspaceID, email string) (protocol.User, error) {
	var u protocol.User
	var createdAt time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, email, name, role, avatar_url, created_at
		FROM users WHERE workspace_id = $1 AND email = $2
	`, workspaceID, email).Scan(&u.ID, &u.WorkspaceID, &u.Email, &u.Name, &u.Role, &u.AvatarURL, &createdAt)
	if err != nil {
		return protocol.User{}, mapNotFound(err)
	}
	u.CreatedAt = formatTS(createdAt)
	return u, nil
}

func (d *DB) ListUsers(ctx context.Context, workspaceID string) ([]protocol.User, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, email, name, role, avatar_url, created_at
		FROM users WHERE workspace_id = $1 ORDER BY created_at ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.User, 0)
	for rows.Next() {
		var u protocol.User
		var createdAt time.Time
		if err := rows.Scan(&u.ID, &u.WorkspaceID, &u.Email, &u.Name, &u.Role, &u.AvatarURL, &createdAt); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		u.CreatedAt = formatTS(createdAt)
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- Nodes ---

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
	caps := n.Capabilities
	if caps == nil {
		caps = []string{}
	}
	capsJSON, err := json.Marshal(caps)
	if err != nil {
		return protocol.NodeInfo{}, fmt.Errorf("marshal node capabilities: %w", err)
	}

	now := time.Now().UTC()
	var status string
	var rawCaps []byte
	var lastSeenAt, createdAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO nodes (
			id, workspace_id, name, hostname, os, arch, embedded,
			status, version, capabilities, last_seen_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $11)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			hostname = EXCLUDED.hostname,
			os = EXCLUDED.os,
			arch = EXCLUDED.arch,
			embedded = EXCLUDED.embedded,
			status = EXCLUDED.status,
			version = EXCLUDED.version,
			capabilities = EXCLUDED.capabilities,
			last_seen_at = EXCLUDED.last_seen_at,
			updated_at = EXCLUDED.updated_at
		RETURNING id, workspace_id, name, hostname, os, arch, embedded, status, version, capabilities, last_seen_at, created_at
	`, n.ID, n.WorkspaceID, n.Name, n.Hostname, n.OS, n.Arch, n.Embedded, string(n.Status), n.Version, capsJSON, now).Scan(
		&n.ID, &n.WorkspaceID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.Embedded,
		&status, &n.Version, &rawCaps, &lastSeenAt, &createdAt,
	)
	if err != nil {
		return protocol.NodeInfo{}, fmt.Errorf("upsert node: %w", err)
	}
	n.Status = protocol.NodeStatus(status)
	_ = json.Unmarshal(rawCaps, &n.Capabilities)
	n.LastSeenAt = formatTS(lastSeenAt)
	n.CreatedAt = formatTS(createdAt)
	return n, nil
}

func (d *DB) GetNode(ctx context.Context, id string) (protocol.NodeInfo, error) {
	var n protocol.NodeInfo
	var status string
	var rawCaps []byte
	var lastSeenAt, createdAt time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, name, hostname, os, arch, embedded, status, version, capabilities, last_seen_at, created_at
		FROM nodes WHERE id = $1
	`, id).Scan(
		&n.ID, &n.WorkspaceID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.Embedded,
		&status, &n.Version, &rawCaps, &lastSeenAt, &createdAt,
	)
	if err != nil {
		return protocol.NodeInfo{}, mapNotFound(err)
	}
	n.Status = protocol.NodeStatus(status)
	_ = json.Unmarshal(rawCaps, &n.Capabilities)
	n.LastSeenAt = formatTS(lastSeenAt)
	n.CreatedAt = formatTS(createdAt)
	return n, nil
}

func (d *DB) ListNodes(ctx context.Context, workspaceID string) ([]protocol.NodeInfo, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, name, hostname, os, arch, embedded, status, version, capabilities, last_seen_at, created_at
		FROM nodes WHERE workspace_id = $1 ORDER BY embedded DESC, created_at ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.NodeInfo, 0)
	for rows.Next() {
		var n protocol.NodeInfo
		var status string
		var rawCaps []byte
		var lastSeenAt, createdAt time.Time
		if err := rows.Scan(
			&n.ID, &n.WorkspaceID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.Embedded,
			&status, &n.Version, &rawCaps, &lastSeenAt, &createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan node: %w", err)
		}
		n.Status = protocol.NodeStatus(status)
		_ = json.Unmarshal(rawCaps, &n.Capabilities)
		n.LastSeenAt = formatTS(lastSeenAt)
		n.CreatedAt = formatTS(createdAt)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (d *DB) UpdateNodeStatus(ctx context.Context, id string, status protocol.NodeStatus) error {
	now := time.Now().UTC()
	ct, err := d.pool.Exec(ctx, `
		UPDATE nodes SET status = $2, last_seen_at = $3, updated_at = $3
		WHERE id = $1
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
