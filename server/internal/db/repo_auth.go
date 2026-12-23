package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// APIKeyRow is an api_keys row. SecretHash is the sha256 hex of the full secret; the secret
// itself is never stored. MemberRole and PlanRPM are filled only by GetAPIKeyBySecretHash (the
// creating user's current workspace_members role in the key's workspace, "" when they are no
// longer a member, and the workspace plan's default rate limit).
type APIKeyRow struct {
	ID           string
	WorkspaceID  string
	UserID       string
	Name         string
	Prefix       string
	SecretHash   string
	Scopes       []string
	Kind         string // user | service
	RateLimitRPM int    // 0 = plan default
	LastUsedAt   *time.Time
	ExpiresAt    *time.Time
	RevokedAt    *time.Time
	CreatedAt    time.Time

	// MemberRole is workspace_members.role of (WorkspaceID, UserID); "" = not a member. Never
	// users.role: that is the user's role in their own personal workspace (always owner).
	MemberRole string
	PlanRPM    int
	// UserIsMock is the key creator's users.is_mock (GetAPIKeyBySecretHash only).
	UserIsMock bool
}

// NodeTokenRow is a node_tokens row: a daemon credential bound to one node id (and, for
// machines, to one machine instance generation).
type NodeTokenRow struct {
	ID          string
	WorkspaceID string
	NodeID      string
	Kind        string // machine | device | pool
	MachineID   string
	Generation  int64
	SecretHash  string
	Label       string
	LastUsedAt  *time.Time
	ExpiresAt   *time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
}

const apiKeyColumns = `k.id, k.workspace_id, k.user_id, k.name, k.prefix, k.secret_hash, k.scopes, k.kind,
	k.rate_limit_rpm, k.last_used_at, k.expires_at, k.revoked_at, k.created_at`

func scanAPIKey(row pgx.Row, extra ...any) (APIKeyRow, error) {
	var k APIKeyRow
	var scopes []byte
	dest := append([]any{&k.ID, &k.WorkspaceID, &k.UserID, &k.Name, &k.Prefix, &k.SecretHash, &scopes, &k.Kind,
		&k.RateLimitRPM, &k.LastUsedAt, &k.ExpiresAt, &k.RevokedAt, &k.CreatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return APIKeyRow{}, mapNotFound(err)
	}
	if len(scopes) > 0 {
		if err := json.Unmarshal(scopes, &k.Scopes); err != nil {
			return APIKeyRow{}, fmt.Errorf("decode api key scopes: %w", err)
		}
	}
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	k.CreatedAt = k.CreatedAt.UTC()
	k.LastUsedAt, k.ExpiresAt, k.RevokedAt = utcPtr(k.LastUsedAt), utcPtr(k.ExpiresAt), utcPtr(k.RevokedAt)
	return k, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// CreateAPIKey inserts an API key row and returns it as stored.
func (d *DB) CreateAPIKey(ctx context.Context, k APIKeyRow) (APIKeyRow, error) {
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	scopes, err := json.Marshal(k.Scopes)
	if err != nil {
		return APIKeyRow{}, err
	}
	if k.CreatedAt.IsZero() {
		k.CreatedAt = time.Now().UTC()
	}
	row := d.pool.QueryRow(ctx, `
		INSERT INTO api_keys AS k (id, workspace_id, user_id, name, prefix, secret_hash, scopes, kind, rate_limit_rpm, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+apiKeyColumns,
		k.ID, k.WorkspaceID, k.UserID, k.Name, k.Prefix, k.SecretHash, scopes, k.Kind, k.RateLimitRPM, k.ExpiresAt, k.CreatedAt)
	out, err := scanAPIKey(row)
	if err != nil {
		return APIKeyRow{}, fmt.Errorf("create api key: %w", err)
	}
	return out, nil
}

// GetAPIKeyBySecretHash looks a key up by secret hash, with the creating user's membership role
// in the key's workspace and the workspace plan's API rate limit. Revoked and expired keys are
// returned too; callers decide.
func (d *DB) GetAPIKeyBySecretHash(ctx context.Context, secretHash string) (APIKeyRow, error) {
	row := d.pool.QueryRow(ctx, `
		SELECT `+apiKeyColumns+`, COALESCE(m.role, ''), COALESCE(p.api_rpm, 0), COALESCE(u.is_mock, FALSE)
		FROM api_keys k
		LEFT JOIN users u ON u.id = k.user_id
		LEFT JOIN workspace_members m ON m.workspace_id = k.workspace_id AND m.user_id = k.user_id
		LEFT JOIN billing_accounts a ON a.workspace_id = k.workspace_id
		LEFT JOIN billing_plans p ON p.id = a.plan_id
		WHERE k.secret_hash = $1`, secretHash)
	var role string
	var rpm int
	var mock bool
	k, err := scanAPIKey(row, &role, &rpm, &mock)
	if err != nil {
		return APIKeyRow{}, err
	}
	k.MemberRole, k.PlanRPM, k.UserIsMock = role, rpm, mock
	return k, nil
}

// GetAPIKey returns one key of a workspace.
func (d *DB) GetAPIKey(ctx context.Context, workspaceID, id string) (APIKeyRow, error) {
	return scanAPIKey(d.pool.QueryRow(ctx, `SELECT `+apiKeyColumns+` FROM api_keys k WHERE k.workspace_id = $1 AND k.id = $2`, workspaceID, id))
}

// ListAPIKeys returns a workspace's keys, newest first (revoked ones included).
func (d *DB) ListAPIKeys(ctx context.Context, workspaceID string) ([]APIKeyRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+apiKeyColumns+` FROM api_keys k WHERE k.workspace_id = $1 ORDER BY k.created_at DESC, k.id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()
	out := []APIKeyRow{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// RevokeAPIKey marks a key revoked (idempotent: an already revoked key keeps its time).
func (d *DB) RevokeAPIKey(ctx context.Context, workspaceID, id string, at time.Time) (APIKeyRow, error) {
	return scanAPIKey(d.pool.QueryRow(ctx, `
		UPDATE api_keys AS k SET revoked_at = COALESCE(k.revoked_at, $3)
		WHERE k.workspace_id = $1 AND k.id = $2
		RETURNING `+apiKeyColumns, workspaceID, id, at.UTC()))
}

// TouchAPIKey records a use of a key.
func (d *DB) TouchAPIKey(ctx context.Context, id string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE api_keys SET last_used_at = $2 WHERE id = $1`, id, at.UTC())
	return err
}

const nodeTokenColumns = `id, workspace_id, node_id, kind, machine_id, generation, secret_hash, label,
	last_used_at, expires_at, revoked_at, created_at`

func scanNodeToken(row pgx.Row) (NodeTokenRow, error) {
	var t NodeTokenRow
	if err := row.Scan(&t.ID, &t.WorkspaceID, &t.NodeID, &t.Kind, &t.MachineID, &t.Generation, &t.SecretHash, &t.Label,
		&t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt); err != nil {
		return NodeTokenRow{}, mapNotFound(err)
	}
	t.CreatedAt = t.CreatedAt.UTC()
	t.LastUsedAt, t.ExpiresAt, t.RevokedAt = utcPtr(t.LastUsedAt), utcPtr(t.ExpiresAt), utcPtr(t.RevokedAt)
	return t, nil
}

// CreateNodeToken inserts a node token row.
func (d *DB) CreateNodeToken(ctx context.Context, t NodeTokenRow) (NodeTokenRow, error) {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	out, err := scanNodeToken(d.pool.QueryRow(ctx, `
		INSERT INTO node_tokens (id, workspace_id, node_id, kind, machine_id, generation, secret_hash, label, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING `+nodeTokenColumns,
		t.ID, t.WorkspaceID, t.NodeID, t.Kind, t.MachineID, t.Generation, t.SecretHash, t.Label, t.ExpiresAt, t.CreatedAt))
	if err != nil {
		return NodeTokenRow{}, fmt.Errorf("create node token: %w", err)
	}
	return out, nil
}

// GetNodeTokenBySecretHash looks a node token up by secret hash (revoked/expired included).
func (d *DB) GetNodeTokenBySecretHash(ctx context.Context, secretHash string) (NodeTokenRow, error) {
	return scanNodeToken(d.pool.QueryRow(ctx, `SELECT `+nodeTokenColumns+` FROM node_tokens WHERE secret_hash = $1`, secretHash))
}

// RevokeNodeTokens revokes every live token of a node and returns how many it revoked.
func (d *DB) RevokeNodeTokens(ctx context.Context, nodeID string, at time.Time) (int64, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE node_tokens SET revoked_at = $2 WHERE node_id = $1 AND revoked_at IS NULL`, nodeID, at.UTC())
	if err != nil {
		return 0, fmt.Errorf("revoke node tokens: %w", err)
	}
	return tag.RowsAffected(), nil
}

// CountLiveNodeTokens returns how many tokens can still register as nodeID.
func (d *DB) CountLiveNodeTokens(ctx context.Context, nodeID string, at time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM node_tokens
		WHERE node_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $2)`, nodeID, at.UTC()).Scan(&n)
	return n, err
}

// NodeTokenIdleTTL is how long a device or pool node token lives without being used
// (TON-123). TouchNodeToken slides it; machine tokens keep the fixed expiry they were minted with.
const NodeTokenIdleTTL = 30 * 24 * time.Hour

// RenewNodeTokens slides the idle expiry of nodeID's live device/pool tokens to
// at + NodeTokenIdleTTL: the node is connected and in use (TON-123), so its token must not
// lapse under a long-lived socket.
func (d *DB) RenewNodeTokens(ctx context.Context, nodeID string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `
		UPDATE node_tokens SET expires_at = $2
		WHERE node_id = $1 AND revoked_at IS NULL AND kind IN ('device', 'pool')
			AND (expires_at IS NULL OR expires_at > $3)`, nodeID, at.UTC().Add(NodeTokenIdleTTL), at.UTC())
	return err
}

// TouchNodeToken records a use of a node token and, for device and pool tokens, slides its
// expiry to at + NodeTokenIdleTTL (a token that was never given one gets one now). A device's
// older tokens stop working here (TON-367): pairing again leaves the earlier token valid until
// the new one has arrived and is in use, so a lost reply doesn't cost the computer its proof.
func (d *DB) TouchNodeToken(ctx context.Context, id string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `
		WITH used AS (
			UPDATE node_tokens SET last_used_at = $2,
				expires_at = CASE WHEN kind IN ('device', 'pool') THEN $3 ELSE expires_at END
			WHERE id = $1 AND revoked_at IS NULL
			RETURNING id, node_id, kind, created_at
		)
		UPDATE node_tokens t SET revoked_at = $2 FROM used
		WHERE used.kind = 'device' AND t.kind = 'device' AND t.node_id = used.node_id AND t.id <> used.id
			AND (t.created_at, t.id) < (used.created_at, used.id) AND t.revoked_at IS NULL`, id, at.UTC(), at.UTC().Add(NodeTokenIdleTTL))
	return err
}
