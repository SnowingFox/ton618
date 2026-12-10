package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ConnectorAccountRow mirrors a connector_accounts row. The stored secret is read separately
// (GetConnectorAccountSecret) so listing never touches it.
type ConnectorAccountRow struct {
	ID            string
	WorkspaceID   string
	Connector     string
	AccountLabel  string
	Source        string
	OwnerUserID   string
	Status        string
	Scopes        []string
	Metadata      map[string]any
	HasSecret     bool
	LastCheckedAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// PermissionGrantRow mirrors a permission_grants row. AccountID is "" when the grant applies
// to any account of the connector.
type PermissionGrantRow struct {
	ID            string
	WorkspaceID   string
	Connector     string
	AccountID     string
	PrincipalType string
	PrincipalID   string
	Resource      string
	Actions       []string
	ExpiresAt     *time.Time
	CreatedBy     string
	CreatedAt     time.Time
}

const connectorAccountColumns = `id, workspace_id, connector, account_label, source, owner_user_id, status,
	scopes, metadata, secret_enc IS NOT NULL, last_checked_at, created_at, updated_at`

func scanConnectorAccount(row pgx.Row) (ConnectorAccountRow, error) {
	var a ConnectorAccountRow
	var scopes, metadata []byte
	if err := row.Scan(&a.ID, &a.WorkspaceID, &a.Connector, &a.AccountLabel, &a.Source, &a.OwnerUserID, &a.Status,
		&scopes, &metadata, &a.HasSecret, &a.LastCheckedAt, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return ConnectorAccountRow{}, err
	}
	a.Scopes = []string{}
	_ = json.Unmarshal(scopes, &a.Scopes)
	a.Metadata = map[string]any{}
	_ = json.Unmarshal(metadata, &a.Metadata)
	if a.LastCheckedAt != nil {
		t := a.LastCheckedAt.UTC()
		a.LastCheckedAt = &t
	}
	a.CreatedAt, a.UpdatedAt = a.CreatedAt.UTC(), a.UpdatedAt.UTC()
	return a, nil
}

// UpsertConnectorAccount inserts or refreshes the account identified by (workspace,
// connector, label): source, status, scopes, metadata and last_checked_at are replaced.
func (d *DB) UpsertConnectorAccount(ctx context.Context, a ConnectorAccountRow) (ConnectorAccountRow, error) {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.Status == "" {
		a.Status = "connected"
	}
	scopes := a.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	metadata := a.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return ConnectorAccountRow{}, fmt.Errorf("marshal account scopes: %w", err)
	}
	metaJSON, err := json.Marshal(metadata)
	if err != nil {
		return ConnectorAccountRow{}, fmt.Errorf("marshal account metadata: %w", err)
	}
	now := time.Now().UTC()
	checked := a.LastCheckedAt
	if checked == nil {
		checked = &now
	}
	row, err := scanConnectorAccount(d.pool.QueryRow(ctx, `
		INSERT INTO connector_accounts (
			id, workspace_id, connector, account_label, source, owner_user_id, status, scopes, metadata,
			last_checked_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
		ON CONFLICT (workspace_id, connector, account_label) DO UPDATE SET
			source = EXCLUDED.source,
			status = EXCLUDED.status,
			scopes = EXCLUDED.scopes,
			metadata = EXCLUDED.metadata,
			last_checked_at = EXCLUDED.last_checked_at,
			updated_at = EXCLUDED.updated_at
		RETURNING `+connectorAccountColumns,
		a.ID, a.WorkspaceID, a.Connector, a.AccountLabel, a.Source, a.OwnerUserID, a.Status, scopesJSON, metaJSON,
		checked.UTC(), now))
	if err != nil {
		return ConnectorAccountRow{}, fmt.Errorf("upsert connector account: %w", err)
	}
	return row, nil
}

// ListConnectorAccounts returns the workspace's accounts, optionally for one connector, in
// creation order.
func (d *DB) ListConnectorAccounts(ctx context.Context, workspaceID, connector string) ([]ConnectorAccountRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+connectorAccountColumns+`
		FROM connector_accounts
		WHERE workspace_id = $1 AND ($2 = '' OR connector = $2)
		ORDER BY connector ASC, created_at ASC, account_label ASC
	`, workspaceID, connector)
	if err != nil {
		return nil, fmt.Errorf("list connector accounts: %w", err)
	}
	defer rows.Close()
	out := make([]ConnectorAccountRow, 0)
	for rows.Next() {
		a, err := scanConnectorAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("scan connector account: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetConnectorAccount returns one account of the workspace, or ErrNotFound.
func (d *DB) GetConnectorAccount(ctx context.Context, workspaceID, id string) (ConnectorAccountRow, error) {
	a, err := scanConnectorAccount(d.pool.QueryRow(ctx,
		`SELECT `+connectorAccountColumns+` FROM connector_accounts WHERE workspace_id = $1 AND id = $2`, workspaceID, id))
	if err != nil {
		return ConnectorAccountRow{}, mapNotFound(err)
	}
	return a, nil
}

// MarkConnectorAccountsMissing sets status on the workspace's accounts of connector+source
// whose ids are not in keep (an account the connector no longer finds).
func (d *DB) MarkConnectorAccountsMissing(ctx context.Context, workspaceID, connector, source string, keep []string, status string) error {
	if keep == nil {
		keep = []string{}
	}
	if _, err := d.pool.Exec(ctx, `
		UPDATE connector_accounts SET status = $5, last_checked_at = NOW(), updated_at = NOW()
		WHERE workspace_id = $1 AND connector = $2 AND source = $3 AND NOT (id = ANY($4)) AND status <> $5
	`, workspaceID, connector, source, keep, status); err != nil {
		return fmt.Errorf("mark connector accounts: %w", err)
	}
	return nil
}

// SetConnectorAccountSecret stores an encrypted secret (nil clears it).
func (d *DB) SetConnectorAccountSecret(ctx context.Context, workspaceID, id string, enc []byte) error {
	tag, err := d.pool.Exec(ctx, `
		UPDATE connector_accounts SET secret_enc = $3, updated_at = NOW() WHERE workspace_id = $1 AND id = $2
	`, workspaceID, id, enc)
	if err != nil {
		return fmt.Errorf("set connector account secret: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetConnectorAccountSecret returns the encrypted secret, or ErrNotFound when the account
// doesn't exist or holds none.
func (d *DB) GetConnectorAccountSecret(ctx context.Context, workspaceID, id string) ([]byte, error) {
	var enc []byte
	err := d.pool.QueryRow(ctx, `SELECT secret_enc FROM connector_accounts WHERE workspace_id = $1 AND id = $2`, workspaceID, id).Scan(&enc)
	if err != nil {
		return nil, mapNotFound(err)
	}
	if enc == nil {
		return nil, ErrNotFound
	}
	return enc, nil
}

const permissionGrantColumns = `id, workspace_id, connector, COALESCE(account_id, ''), principal_type, principal_id,
	resource, actions, expires_at, created_by, created_at`

func scanPermissionGrant(row pgx.Row) (PermissionGrantRow, error) {
	var g PermissionGrantRow
	var actions []byte
	if err := row.Scan(&g.ID, &g.WorkspaceID, &g.Connector, &g.AccountID, &g.PrincipalType, &g.PrincipalID,
		&g.Resource, &actions, &g.ExpiresAt, &g.CreatedBy, &g.CreatedAt); err != nil {
		return PermissionGrantRow{}, err
	}
	g.Actions = []string{}
	_ = json.Unmarshal(actions, &g.Actions)
	if g.ExpiresAt != nil {
		t := g.ExpiresAt.UTC()
		g.ExpiresAt = &t
	}
	g.CreatedAt = g.CreatedAt.UTC()
	return g, nil
}

// CreatePermissionGrant inserts a grant.
func (d *DB) CreatePermissionGrant(ctx context.Context, g PermissionGrantRow) (PermissionGrantRow, error) {
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	actions := g.Actions
	if actions == nil {
		actions = []string{}
	}
	actionsJSON, err := json.Marshal(actions)
	if err != nil {
		return PermissionGrantRow{}, fmt.Errorf("marshal grant actions: %w", err)
	}
	var expires *time.Time
	if g.ExpiresAt != nil {
		t := g.ExpiresAt.UTC()
		expires = &t
	}
	row, err := scanPermissionGrant(d.pool.QueryRow(ctx, `
		INSERT INTO permission_grants (
			id, workspace_id, connector, account_id, principal_type, principal_id, resource, actions,
			expires_at, created_by, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
		RETURNING `+permissionGrantColumns,
		g.ID, g.WorkspaceID, g.Connector, nullableString(g.AccountID), g.PrincipalType, g.PrincipalID, g.Resource,
		actionsJSON, expires, g.CreatedBy))
	if err != nil {
		return PermissionGrantRow{}, fmt.Errorf("create permission grant: %w", err)
	}
	return row, nil
}

// ListPermissionGrants returns the workspace's grants (expired included), optionally for one
// connector, in creation order.
func (d *DB) ListPermissionGrants(ctx context.Context, workspaceID, connector string) ([]PermissionGrantRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+permissionGrantColumns+`
		FROM permission_grants
		WHERE workspace_id = $1 AND ($2 = '' OR connector = $2)
		ORDER BY created_at ASC, id ASC
	`, workspaceID, connector)
	if err != nil {
		return nil, fmt.Errorf("list permission grants: %w", err)
	}
	defer rows.Close()
	out := make([]PermissionGrantRow, 0)
	for rows.Next() {
		g, err := scanPermissionGrant(rows)
		if err != nil {
			return nil, fmt.Errorf("scan permission grant: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeletePermissionGrant removes a grant of the workspace and returns it, or ErrNotFound.
func (d *DB) DeletePermissionGrant(ctx context.Context, workspaceID, id string) (PermissionGrantRow, error) {
	g, err := scanPermissionGrant(d.pool.QueryRow(ctx, `
		DELETE FROM permission_grants WHERE workspace_id = $1 AND id = $2
		RETURNING `+permissionGrantColumns, workspaceID, id))
	if err != nil {
		return PermissionGrantRow{}, mapNotFound(err)
	}
	return g, nil
}

// ThreadPrincipalContext returns what a thread runs under: its project, creating user and,
// when its target is a cloud machine, that machine. ErrNotFound if the thread isn't in the
// workspace.
func (d *DB) ThreadPrincipalContext(ctx context.Context, workspaceID, threadID string) (projectID, userID, machineID string, err error) {
	var p, u, m *string
	err = d.pool.QueryRow(ctx, `
		SELECT t.project_id, t.created_by_user_id, mc.id
		FROM threads t
		LEFT JOIN machines mc ON mc.target_id = t.target_id AND mc.deleted_at IS NULL
		WHERE t.workspace_id = $1 AND t.id = $2
		LIMIT 1
	`, workspaceID, threadID).Scan(&p, &u, &m)
	if err != nil {
		return "", "", "", mapNotFound(err)
	}
	return derefString(p), derefString(u), derefString(m), nil
}

// MachinePrincipalContext returns a machine's project and owner. ErrNotFound if the machine
// isn't in the workspace.
func (d *DB) MachinePrincipalContext(ctx context.Context, workspaceID, machineID string) (projectID, ownerUserID string, err error) {
	var p *string
	err = d.pool.QueryRow(ctx, `
		SELECT project_id, owner_user_id FROM machines WHERE workspace_id = $1 AND id = $2
	`, workspaceID, machineID).Scan(&p, &ownerUserID)
	if err != nil {
		return "", "", mapNotFound(err)
	}
	return derefString(p), ownerUserID, nil
}

// IsForeignKeyViolation reports whether err is a Postgres foreign-key error (e.g. a grant for
// an account id that doesn't exist).
func IsForeignKeyViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23503"
}
